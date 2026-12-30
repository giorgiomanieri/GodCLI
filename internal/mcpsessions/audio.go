package mcpsessions

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/giorgiomanieri/godcli/internal/envpath"
	"github.com/giorgiomanieri/godcli/internal/media"
	"github.com/giorgiomanieri/godcli/internal/procutil"
)

// audioArg turns the listening tools on ("godcli mcp-sessions audio"). Only Codex gets them: it
// hands the audio of a tool's result to its model, while Claude's models take none.
const audioArg = "audio"

const (
	// maxAudio bounds what one call returns. The agent's CLI keeps it in its transcript, as base64.
	maxAudio = 4 << 20
	// maxFileSeconds of a file fit in maxAudio at the quality of encodeArgs.
	maxFileSeconds     = 300
	maxPCSeconds       = 60
	defaultPCSeconds   = 15
	pcmRate            = 48000
	pcmFrame           = 4 // 16 bits, two channels
	pcmBytesPerSecond  = pcmRate * pcmFrame
	silencePeak        = 8 // of 32767
	minSeconds         = 1 // a shorter sound gets silence after it
	codeModeForwarding = "In code mode hand it to yourself with audio(result.content[0]) and text(result.content[1]). "
)

const audioInstructions = "To HEAR sound use listen_audio_file (audio and video files, attachments too) and listen_pc_audio (what this computer is playing, such as a program you run); no other way is needed. "

// AudioTools let an agent whose model takes audio listen. They run in this process, not in GodCLI's server.
var AudioTools = []Tool{
	{
		Name: "listen_audio_file",
		Description: "Lets you hear an audio file, or the sound of a video, on this computer: speech, music, noises. It returns the sound itself, not a transcription. " +
			codeModeForwarding +
			"Use it for every audio file the user attaches or names, instead of reading the file. At most 5 minutes per call: the text says which part you got; ask for the next with start.",
		InputSchema: obj(map[string]any{
			"path":    str("The file, as an absolute path."),
			"start":   map[string]any{"type": "number", "minimum": 0, "description": "Second to start from (0 if left out)."},
			"seconds": map[string]any{"type": "number", "minimum": 1, "maximum": maxFileSeconds, "description": "How long to listen (up to 300, the default)."},
		}, "path"),
	},
	{
		Name: "listen_pc_audio",
		Description: "Records what this computer is playing now through its default output (every program together, not the microphone) and lets you hear it. " +
			codeModeForwarding +
			"It is a recording, not a live stream: the call lasts as long as it listens, so call it while the sound plays, and again to go on. " +
			"Use it only when the user asks you to listen to the computer, or to check a sound you have just started yourself.",
		InputSchema: obj(map[string]any{
			"seconds": map[string]any{"type": "number", "minimum": 1, "maximum": maxPCSeconds, "description": "How long to listen (15 if left out, 60 at most)."},
		}),
	},
}

// audioExt are the files listen_audio_file opens. Playlists are left out: they can point elsewhere.
var audioExt = map[string]string{
	".mp3": "audio/mpeg", ".wav": "audio/wav", ".ogg": "", ".oga": "", ".opus": "", ".m4a": "", ".aac": "", ".flac": "",
	".wma": "", ".aif": "", ".aiff": "", ".amr": "", ".mka": "",
	".mp4": "", ".m4v": "", ".mov": "", ".mkv": "", ".webm": "", ".avi": "",
}

func heard(data []byte, mime, note string) ToolResult {
	return ToolResult{Content: []Content{
		{Type: "audio", Data: base64.StdEncoding.EncodeToString(data), MimeType: mime},
		{Type: "text", Text: note},
	}}
}

func (s *Server) listen(ctx context.Context, tool string, args json.RawMessage) ToolResult {
	var a struct {
		Path           string
		Start, Seconds float64
	}
	if json.Unmarshal(args, &a) != nil || a.Start < 0 || a.Seconds < 0 {
		return failed("invalid arguments")
	}
	if tool == "listen_pc_audio" {
		return listenPC(ctx, a.Seconds)
	}
	return listenFile(ctx, a.Path, a.Start, a.Seconds)
}

func listenFile(ctx context.Context, path string, start, seconds float64) ToolResult {
	mime, known := audioExt[strings.ToLower(filepath.Ext(path))]
	if !known {
		return failed("Not an audio or video file GodCLI can play.")
	}
	// Not a network path: opening one signs in to the computer it names.
	if clean := filepath.ToSlash(path); !filepath.IsAbs(path) || strings.HasPrefix(clean, "//") {
		return failed("path must be an absolute path on this computer.")
	}
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return failed("There is no such file.")
	}
	if seconds == 0 || seconds > maxFileSeconds {
		seconds = maxFileSeconds
	}
	ffmpeg := findFFmpeg()
	if ffmpeg == "" {
		if mime == "" || start > 0 || st.Size() > maxAudio {
			return failed("This needs ffmpeg, which is not installed. Without it only an MP3 or WAV of up to 4 MB can be heard, from its start.")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return failed("The file could not be read.")
		}
		if !media.PlayableAudio(data, mime) {
			return failed("No sound could be read from this file.")
		}
		return heard(data, mime, "The whole file.")
	}
	ctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	// ffmpeg may drop the first packet after a seek, which is all a very short file has: it seeks
	// only to a point well before the start, and the cut is made on the decoded sound.
	seek := max(0, start-5)
	in := []string{"-protocol_whitelist", "file,pipe", "-i", path, "-map", "0:a:0"}
	if seek > 0 {
		in = append([]string{"-ss", number(seek)}, in...)
	}
	data, report, err := encode(ctx, ffmpeg, in, nil, fmt.Sprintf("atrim=start=%s:duration=%s,asetpts=PTS-STARTPTS,", number(start-seek), number(seconds)))
	total := duration(report)
	switch {
	case total > 0 && start >= total:
		return failed(fmt.Sprintf("The file is only %.1f s long.", total))
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return failed("Reading the file took too long.")
	case err != nil || !media.PlayableAudio(data, "audio/mpeg"):
		return failed("No sound could be read from this file.")
	case len(data) > maxAudio:
		return failed("That part is too long to hear at once: ask for fewer seconds.")
	}
	note := fmt.Sprintf("From second %s, for up to %s s.", number(start), number(seconds))
	if total > 0 {
		end := math.Min(total, start+seconds)
		note = fmt.Sprintf("Seconds %.1f to %.1f of %.1f.", start, end, total)
		if total-end > 0.5 {
			note += fmt.Sprintf(" The rest was not heard: go on with start=%s.", number(end))
		}
		if end-start < minSeconds {
			note += " Silence was added after it, up to 1 s."
		}
	}
	return heard(data, "audio/mpeg", note)
}

func listenPC(ctx context.Context, seconds float64) ToolResult {
	if seconds == 0 {
		seconds = defaultPCSeconds
	}
	seconds = math.Min(math.Max(seconds, 1), maxPCSeconds)
	pcm, err := recordOutput(ctx, time.Duration(seconds*float64(time.Second)))
	if err != nil {
		return failed("The computer's sound could not be recorded: " + err.Error() + ".")
	}
	if isSilent(pcm) {
		return ToolResult{Content: []Content{{Type: "text", Text: fmt.Sprintf("Silence: for %.0f s this computer played nothing on its default output.", seconds)}}}
	}
	note := fmt.Sprintf("%.0f s of what this computer played, all programs together, ended at %s.", seconds, time.Now().Format("15:04:05"))
	if ffmpeg := findFFmpeg(); ffmpeg != "" {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		in := []string{"-f", "s16le", "-ar", strconv.Itoa(pcmRate), "-ac", "2", "-i", "pipe:0"}
		if data, _, err := encode(ctx, ffmpeg, in, pcm, ""); err == nil && media.PlayableAudio(data, "audio/mpeg") && len(data) <= maxAudio {
			return heard(data, "audio/mpeg", note)
		}
	}
	if len(pcm) > maxAudio {
		return failed("Without ffmpeg at most 20 seconds can be heard at once.")
	}
	return heard(wav(pcm), "audio/wav", note)
}

func findFFmpeg() string {
	path, err := exec.LookPath("ffmpeg")
	if err != nil {
		// Codex may start this with fewer folders than the user has.
		envpath.Refresh()
		if path, err = exec.LookPath("ffmpeg"); err != nil {
			return ""
		}
	}
	return path
}

// encode runs ffmpeg on in, through filters (each ended by a comma), and returns an MP3 of minSeconds
// at least, with what ffmpeg reported. ffmpeg succeeds with no sound too: the caller checks.
func encode(ctx context.Context, ffmpeg string, in []string, stdin []byte, filters string) ([]byte, string, error) {
	args := append([]string{"-hide_banner", "-nostats"}, in...)
	args = append(args, "-af", fmt.Sprintf("%sapad=whole_dur=%d", filters, minSeconds), "-vn", "-sn", "-dn", "-map_metadata", "-1", "-ac", "2", "-ar", "44100", "-b:a", "96k", "-f", "mp3", "pipe:1")
	cmd := procutil.Command(ctx, ffmpeg, args...)
	var out, report bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &report
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	err := cmd.Run()
	return out.Bytes(), report.String(), err
}

var durationRE = regexp.MustCompile(`Duration: (\d+):(\d+):(\d+(?:\.\d+)?)`)

// duration reads a file's length from ffmpeg's report (0 when it does not say).
func duration(report string) float64 {
	m := durationRE.FindStringSubmatch(report)
	if m == nil {
		return 0
	}
	h, _ := strconv.ParseFloat(m[1], 64)
	min, _ := strconv.ParseFloat(m[2], 64)
	sec, _ := strconv.ParseFloat(m[3], 64)
	return h*3600 + min*60 + sec
}

func number(f float64) string { return strconv.FormatFloat(math.Round(f*1000)/1000, 'f', -1, 64) }

func isSilent(pcm []byte) bool {
	for i := 0; i+1 < len(pcm); i += 2 {
		if v := int16(binary.LittleEndian.Uint16(pcm[i:])); v > silencePeak || v < -silencePeak {
			return false
		}
	}
	return true
}

// wav puts a header before 16-bit stereo samples.
func wav(pcm []byte) []byte {
	var b bytes.Buffer
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(36+len(pcm)))
	b.WriteString("WAVEfmt ")
	binary.Write(&b, binary.LittleEndian, struct {
		Size            uint32
		Format, Chans   uint16
		Rate, ByteRate  uint32
		Block, BitsEach uint16
	}{16, 1, 2, pcmRate, pcmBytesPerSecond, pcmFrame, 16})
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(len(pcm)))
	b.Write(pcm)
	return b.Bytes()
}
