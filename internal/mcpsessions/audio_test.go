package mcpsessions

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/media"
)

func tone(seconds float64) []byte {
	pcm := make([]byte, 0, int(seconds*pcmBytesPerSecond))
	for i := 0; i < int(seconds*pcmRate); i++ {
		v := int16(8000 * math.Sin(2*math.Pi*440*float64(i)/pcmRate))
		pcm = append(pcm, byte(v), byte(v>>8), byte(v), byte(v>>8))
	}
	return pcm
}

func listenArgs(t *testing.T, args map[string]any) ToolResult {
	t.Helper()
	raw, _ := json.Marshal(args)
	return (&Server{Audio: true}).listen(context.Background(), "listen_audio_file", raw)
}

func TestListenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.wav")
	if err := os.WriteFile(path, wav(tone(4)), 0o600); err != nil {
		t.Fatal(err)
	}
	r := listenArgs(t, map[string]any{"path": path})
	if r.IsError || len(r.Content) != 2 || r.Content[0].Type != "audio" || !strings.HasPrefix(r.Content[0].MimeType, "audio/") {
		t.Fatalf("%+v", r)
	}
	if data, err := base64.StdEncoding.DecodeString(r.Content[0].Data); err != nil || len(data) < 1000 {
		t.Fatal(len(data), err)
	}
	if findFFmpeg() == "" {
		t.Skip("no ffmpeg")
	}
	if r = listenArgs(t, map[string]any{"path": path, "start": 1, "seconds": 2}); r.IsError || !strings.Contains(r.Content[1].Text, "1.0 to 3.0 of 4.0") || !strings.Contains(r.Content[1].Text, "start=3") {
		t.Fatalf("part: %+v", r.Content[1:])
	}
	// A file of one packet: ffmpeg gave back an MP3 with no sound in it, which blocked the session for good.
	for _, seconds := range []string{"0.01", "0.08", "0.3"} {
		short := filepath.Join(t.TempDir(), "short.flac")
		if out, err := exec.Command(findFFmpeg(), "-loglevel", "error", "-f", "lavfi", "-i", "sine=sample_rate=48000:duration="+seconds, "-ac", "1", short).CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
		r := listenArgs(t, map[string]any{"path": short, "start": 0, "seconds": 1})
		if r.IsError {
			t.Fatalf("%s s: %+v", seconds, r)
		}
		data, _ := base64.StdEncoding.DecodeString(r.Content[0].Data)
		if n := media.MP3Frames(data); n < 38 {
			t.Errorf("%s s: %d frames", seconds, n)
		}
		decode := exec.Command(findFFmpeg(), "-loglevel", "error", "-f", "mp3", "-i", "pipe:0", "-f", "s16le", "-ac", "2", "pipe:1")
		decode.Stdin = bytes.NewReader(data)
		if pcm, err := decode.Output(); err != nil || isSilent(pcm) {
			t.Errorf("%s s: only silence (%v)", seconds, err)
		}
	}
	if r = listenArgs(t, map[string]any{"path": path, "start": 9}); !r.IsError || !strings.Contains(r.Content[0].Text, "4.0 s long") {
		t.Fatalf("past the end: %+v", r)
	}
}

func TestListenFileRefuses(t *testing.T) {
	dir := t.TempDir()
	broken := filepath.Join(dir, "x.mp4")
	os.WriteFile(broken, []byte("no video"), 0o600)
	for _, p := range []string{"", "a.wav", filepath.Join(dir, "none.wav"), filepath.Join(dir, "list.m3u8"), `\\host\share\a.wav`, "//host/share/a.wav", broken} {
		if r := listenArgs(t, map[string]any{"path": p}); !r.IsError {
			t.Errorf("%q: %+v", p, r)
		}
	}
}

func TestAudioToolsOnlyWhenOn(t *testing.T) {
	for _, on := range []bool{false, true} {
		s := &Server{Audio: on}
		b, _ := json.Marshal(s.handle(context.Background(), request{Method: "tools/list"}).result)
		if strings.Contains(string(b), "listen_pc_audio") != on {
			t.Errorf("on=%v: %s", on, b)
		}
		o := s.handle(context.Background(), request{Method: "tools/call", Params: json.RawMessage(`{"name":"listen_audio_file","arguments":{"path":"x"}}`)})
		if (o.err == nil) != on {
			t.Errorf("call, on=%v: %+v", on, o)
		}
	}
}

func TestIsSilent(t *testing.T) {
	if !isSilent(make([]byte, 400)) || isSilent(tone(0.1)) {
		t.Fatal("silence")
	}
}
