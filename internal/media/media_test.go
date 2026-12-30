package media

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

// emptyMP3 is what ffmpeg writes when no sound reaches it: only a tag.
const emptyMP3 = "SUQzBAAAAAAAI1RTU0UAAAAPAAADTGF2ZjYzLjE2LjEwMAAAAAAAAAAAAAAA"

func mp3(frames int) []byte {
	frame := make([]byte, 313) // 96 kbit/s at 44.1 kHz
	frame[0], frame[1], frame[2] = 0xff, 0xfb, 0x70
	return []byte(strings.Repeat(string(frame), frames))
}

func TestPlayableAudio(t *testing.T) {
	empty, _ := base64.StdEncoding.DecodeString(emptyMP3)
	if PlayableAudio(empty, "audio/mpeg") || PlayableAudio(nil, "audio/ogg") || PlayableAudio([]byte("RIFF....WAVE"), "audio/wav") {
		t.Fatal("empty sounds pass")
	}
	if n := MP3Frames(append(empty, mp3(5)...)); n != 5 {
		t.Fatalf("frames: %d", n)
	}
}

func TestDropUnreadable(t *testing.T) {
	good := base64.StdEncoding.EncodeToString(mp3(4))
	png := "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
	quoted, _ := json.Marshal(`{"type":"input_audio","audio_url":"data:audio/mpeg;base64,` + emptyMP3 + `"}`)
	line := `{"n":12345678901234567890,"output":[{"type":"input_audio","audio_url":"data:audio/mpeg;base64,` + good + `"},` +
		`{"type":"input_audio","audio_url":"data:audio/mpeg;base64,` + emptyMP3 + `"},` +
		`{"type":"input_image","image_url":"data:image/png;base64,` + png + `","detail":"high"},` +
		`{"detail":"high","type":"input_image","image_url":"data:image/png;base64,AAAA"},{"type":"input_text","text":` + string(quoted) + `}]}`
	out, n := DropUnreadable([]byte(line))
	if n != 2 || !json.Valid(out) {
		t.Fatalf("%d %s", n, out)
	}
	for _, keep := range []string{good, png, string(quoted), "12345678901234567890"} {
		if !strings.Contains(string(out), keep) {
			t.Errorf("lost %.60s", keep)
		}
	}
	if again, n := DropUnreadable(out); n != 0 || string(again) != string(out) {
		t.Fatal("not settled")
	}
}
