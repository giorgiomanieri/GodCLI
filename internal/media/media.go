// Package media tells whether a sound or a picture can be read, before it goes to an agent's model:
// one a model's API refuses stays in the conversation, and every later turn fails on it.
package media

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"image"
	_ "image/gif"  // formats DecodeConfig knows
	_ "image/jpeg" //
	_ "image/png"  //
	"regexp"
	"strings"
)

// PlayableAudio reports whether data holds sound. An MP3 needs a frame and a WAV some samples; of
// another format only an empty file is known to be bad.
func PlayableAudio(data []byte, mime string) bool {
	switch kind, _, _ := strings.Cut(strings.ToLower(mime), ";"); strings.TrimSpace(kind) {
	case "audio/mpeg", "audio/mp3":
		return MP3Frames(data) > 0
	case "audio/wav", "audio/x-wav", "audio/wave":
		return wavSamples(data) > 0
	}
	return len(data) > 0
}

// ReadablePicture reports whether the header of a picture can be read; a format unknown here passes.
func ReadablePicture(data []byte, mime string) bool {
	switch kind, _, _ := strings.Cut(strings.ToLower(mime), ";"); strings.TrimSpace(kind) {
	case "image/png", "image/jpeg", "image/jpg", "image/gif":
		c, _, err := image.DecodeConfig(bytes.NewReader(data))
		return err == nil && c.Width > 0 && c.Height > 0
	}
	return len(data) > 0
}

var (
	bitrates1 = [16]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320}
	bitrates2 = [16]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160}
	rates     = [3]int{44100, 48000, 32000}
)

// MP3Frames counts the whole MPEG layer III frames of data.
func MP3Frames(data []byte) int {
	if len(data) >= 10 && string(data[:3]) == "ID3" {
		size := int(data[6]&0x7f)<<21 | int(data[7]&0x7f)<<14 | int(data[8]&0x7f)<<7 | int(data[9]&0x7f)
		data = data[min(len(data), 10+size):]
	}
	n := 0
	for i := 0; i+4 <= len(data); {
		size := frameSize(data[i:])
		if size == 0 || i+size > len(data) {
			i++
			continue
		}
		// Four bytes can look like a frame by chance: another must follow, or the end.
		if next := i + size; next+4 <= len(data) && frameSize(data[next:]) == 0 && string(data[next:next+3]) != "TAG" {
			i++
			continue
		}
		n++
		i += size
	}
	return n
}

func frameSize(h []byte) int {
	version, layer, bitrate, rate := h[1]>>3&3, h[1]>>1&3, h[2]>>4, h[2]>>2&3
	if h[0] != 0xff || h[1]&0xe0 != 0xe0 || version == 1 || layer != 1 || bitrate == 0 || bitrate == 15 || rate == 3 {
		return 0
	}
	padding := int(h[2] >> 1 & 1)
	if version == 3 {
		return 144000*bitrates1[bitrate]/rates[rate] + padding
	}
	hz := rates[rate] / 2
	if version == 0 {
		hz /= 2
	}
	return 72000*bitrates2[bitrate]/hz + padding
}

func wavSamples(data []byte) int {
	if len(data) < 12 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return 0
	}
	for i := 12; i+8 <= len(data); {
		size := int(binary.LittleEndian.Uint32(data[i+4:]))
		if string(data[i:i+4]) == "data" {
			return min(size, len(data)-i-8)
		}
		i += 8 + size + size&1
	}
	return 0
}

var (
	// An attachment as a Codex rollout holds it for its model. Base64 has no quotes or braces, and
	// text that quotes one has its own quotes escaped.
	attachmentRE = regexp.MustCompile(`\{[^{}]*"(?:audio_url|image_url)":\s*"data:([a-zA-Z0-9.+/-]+)(?:;[^",]*)?;base64,([^"]*)"[^{}]*\}`)
	soundRE      = regexp.MustCompile(`"type":\s*"input_audio"`)
	pictureRE    = regexp.MustCompile(`"type":\s*"input_image"`)
)

// DropUnreadable replaces the attachments of a rollout line that no model can read with a line of
// text, and returns how many there were. The rest of the line stays as it is, byte for byte.
func DropUnreadable(line []byte) ([]byte, int) {
	if !bytes.Contains(line, []byte(";base64,")) {
		return line, 0
	}
	n := 0
	out := attachmentRE.ReplaceAllFunc(line, func(item []byte) []byte {
		m := attachmentRE.FindSubmatch(item)
		what := ""
		data, err := base64.StdEncoding.DecodeString(string(m[2]))
		switch {
		case soundRE.Match(item) && (err != nil || !PlayableAudio(data, string(m[1]))):
			what = "a sound"
		case pictureRE.Match(item) && (err != nil || !ReadablePicture(data, string(m[1]))):
			what = "a picture"
		default:
			return item
		}
		n++
		return []byte(`{"type":"input_text","text":"[GodCLI removed ` + what + ` that could not be read]"}`)
	})
	return out, n
}
