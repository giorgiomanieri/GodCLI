package extras

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func fakeVoiceServer(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-test" {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/v1/models":
			w.Write([]byte(`{"data":[]}`))
		case "/v1/audio/transcriptions":
			f, h, err := r.FormFile("file")
			if err != nil || r.FormValue("model") != "whisper-1" {
				w.WriteHeader(400)
				w.Write([]byte(`{"error":{"message":"bad form"}}`))
				return
			}
			data, _ := io.ReadAll(f)
			json.NewEncoder(w).Encode(map[string]string{"text": " " + h.Filename + ":" + string(data) + " "})
		case "/v1/audio/speech":
			var body map[string]string
			json.NewDecoder(r.Body).Decode(&body)
			w.Header().Set("Content-Type", "audio/mpeg")
			w.Write([]byte("AUDIO:" + body["voice"] + ":" + body["input"]))
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestVoiceConfigNeverReturnsKey(t *testing.T) {
	v := NewVoice(openDB(t))
	ctx := context.Background()
	c, _ := v.Get(ctx, 1)
	if c.Configured || c.APIKeySet || c.STTModel != "whisper-1" {
		t.Fatalf("default: %+v", c)
	}
	base, key := "http://127.0.0.1:9/v1/", "sk-secret"
	c, err := v.Update(ctx, 1, VoicePatch{BaseURL: &base, APIKey: &key})
	if err != nil || !c.APIKeySet || c.BaseURL != "http://127.0.0.1:9/v1" {
		t.Fatalf("update: %+v %v", c, err)
	}
	data, _ := json.Marshal(c)
	if strings.Contains(string(data), "sk-secret") {
		t.Fatal("the key was returned")
	}
	empty := ""
	if c, _ := v.Update(ctx, 1, VoicePatch{APIKey: &empty}); !c.APIKeySet {
		t.Fatal("an empty key must keep the saved one")
	}
	if c, _ := v.Update(ctx, 1, VoicePatch{ClearAPIKey: true}); c.APIKeySet {
		t.Fatal("clear")
	}
	for _, bad := range []VoicePatch{
		{BaseURL: ptr("ftp://x")}, {BaseURL: ptr("http://user:pw@host")}, {BaseURL: ptr("http://169.254.169.254/latest")},
		{STTModel: ptr("a b")}, {TTSFormat: ptr("exe")}, {APIKey: ptr("has space")},
	} {
		if _, err := v.Update(ctx, 1, bad); err == nil {
			t.Fatalf("%+v accepted", bad)
		}
	}
}

func ptr[T any](v T) *T { return &v }

func TestVoiceCalls(t *testing.T) {
	srv := fakeVoiceServer(t)
	v := NewVoice(openDB(t))
	ctx := context.Background()
	if _, err := v.Transcribe(ctx, 1, "a.webm", "audio/webm", []byte("x")); err != ErrVoiceOff {
		t.Fatalf("not configured: %v", err)
	}
	v.Update(ctx, 1, VoicePatch{BaseURL: ptr(srv.URL + "/v1"), APIKey: ptr("wrong")})
	if r := v.Test(ctx, 1); r.OK || r.Status != 401 || !strings.Contains(r.Error, "API key") {
		t.Fatalf("wrong key: %+v", r)
	}
	v.Update(ctx, 1, VoicePatch{APIKey: ptr("sk-test")})
	if r := v.Test(ctx, 1); !r.OK {
		t.Fatalf("test: %+v", r)
	}
	text, err := v.Transcribe(ctx, 1, "rec.webm", "audio/webm;codecs=opus", []byte("hello"))
	if err != nil || text != "rec.webm:hello" {
		t.Fatalf("transcribe: %q %v", text, err)
	}
	if _, err := v.Transcribe(ctx, 1, "x", "audio/webm", nil); err == nil {
		t.Fatal("empty audio")
	}
	if _, err := v.Speak(ctx, 1, "ciao"); err == nil {
		t.Fatal("speech while turned off")
	}
	v.Update(ctx, 1, VoicePatch{TTSEnabled: ptr(true), TTSVoice: ptr("nova")})
	resp, err := v.Speak(ctx, 1, "ciao")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(data) != "AUDIO:nova:ciao" {
		t.Fatalf("speech: %q", data)
	}
}

func TestCheckURLAndSafeClient(t *testing.T) {
	for _, ok := range []string{"http://127.0.0.1:8000/v1", "https://api.openai.com/v1", "http://localhost:5000"} {
		if _, err := CheckURL(ok); err != nil {
			t.Fatalf("%s refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "file:///c:/x", "javascript:alert(1)", "http://a b", "http://u:p@x", "http://169.254.169.254", "http://[fe80::1]/", "http://0.0.0.0/", "//host/x"} {
		if _, err := CheckURL(bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "http://169.254.169.254/", 302) }))
	defer srv.Close()
	resp, err := SafeClient(5e9).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 302 {
		t.Fatalf("a redirect was followed: %d", resp.StatusCode)
	}
	if _, err := SafeClient(5e9).Get("http://169.254.169.254/"); err == nil {
		t.Fatal("link-local dial allowed")
	}
}
