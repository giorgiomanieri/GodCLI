package extras

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/giorgiomanieri/godcli/internal/notify"
)

func TestVoiceKeyDroppedWhenOriginChanges(t *testing.T) {
	v := NewVoice(openDB(t))
	ctx := context.Background()
	s := func(x string) *string { return &x }
	if c, err := v.Update(ctx, 1, VoicePatch{BaseURL: s("https://a.example.com/v1"), APIKey: s("sk-a")}); err != nil || !c.APIKeySet {
		t.Fatalf("first: %+v %v", c, err)
	}
	// Same scheme, host and port: the key stays.
	if c, _ := v.Update(ctx, 1, VoicePatch{BaseURL: s("https://A.example.com:443/other")}); !c.APIKeySet {
		t.Fatal("key dropped for the same origin")
	}
	for _, other := range []string{"https://b.example.com/v1", "http://a.example.com/v1", "https://a.example.com:8443/v1"} {
		v.Update(ctx, 1, VoicePatch{BaseURL: s("https://a.example.com/v1"), APIKey: s("sk-a")})
		if c, _ := v.Update(ctx, 1, VoicePatch{BaseURL: s(other)}); c.APIKeySet {
			t.Errorf("key kept when moving to %s", other)
		}
	}
	// A new key in the same request is kept.
	if c, _ := v.Update(ctx, 1, VoicePatch{BaseURL: s("https://c.example.com/v1"), APIKey: s("sk-c")}); !c.APIKeySet {
		t.Fatal("new key dropped")
	}
	if r, _ := v.load(ctx, 1); r.key != "sk-c" {
		t.Fatalf("key = %q", r.key)
	}
}

func TestVoiceFromPhoneCannotReachThisNetwork(t *testing.T) {
	v := NewVoice(openDB(t))
	remote := FromRemote(context.Background())
	for _, u := range []string{"http://127.0.0.1:8080/v1", "http://localhost/v1", "http://10.0.0.2/v1", "http://192.168.1.10/v1", "http://[::1]:9/v1", "http://169.254.169.254/latest", "http://100.64.1.1/v1", "http://[fd00::1]/v1", "http://0.0.0.0:80/"} {
		x := u
		if _, err := v.Update(remote, 1, VoicePatch{BaseURL: &x}); err == nil {
			t.Errorf("%s accepted from a phone", u)
		}
	}
	// Set up on the computer, a local provider works there but not for a phone.
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); w.Write([]byte(`{"data":[]}`)) }))
	defer srv.Close()
	base := srv.URL
	if _, err := v.Update(context.Background(), 1, VoicePatch{BaseURL: &base}); err != nil {
		t.Fatal(err)
	}
	if r := v.Test(context.Background(), 1); !r.OK {
		t.Fatalf("local test: %+v", r)
	}
	if r := v.Test(remote, 1); r.OK || hits.Load() != 1 {
		t.Fatalf("a phone reached the local provider: %+v (hits %d)", r, hits.Load())
	}
	if _, err := v.Speak(remote, 1, "x"); err == nil {
		t.Fatal("speak from a phone reached the local provider")
	}
}

func TestVoiceNeverReturnsProviderBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/json/models":
			w.WriteHeader(400)
			w.Write([]byte(`{"error":{"message":"` + strings.Repeat("m", 500) + `"},"secret":"internal-data"}`))
		case "/html/audio/speech":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("<html>internal-data</html>"))
		case "/html/audio/transcriptions":
			w.Write([]byte("internal-data"))
		default:
			w.WriteHeader(500)
			w.Write([]byte("<html>internal-data</html>"))
		}
	}))
	defer srv.Close()
	v := NewVoice(openDB(t))
	ctx := context.Background()
	on := true
	set := func(p string) {
		u := srv.URL + p
		if _, err := v.Update(ctx, 1, VoicePatch{BaseURL: &u, TTSEnabled: &on}); err != nil {
			t.Fatal(err)
		}
	}
	set("/raw")
	if r := v.Test(ctx, 1); r.OK || r.Status != 500 || strings.Contains(r.Error, "internal-data") {
		t.Fatalf("raw body: %+v", r)
	}
	set("/json")
	if r := v.Test(ctx, 1); strings.Contains(r.Error, "internal-data") || !strings.Contains(r.Error, "mmm") || utf8.RuneCountInString(r.Error) > 300 {
		t.Fatalf("json error: %d %q", len(r.Error), r.Error)
	}
	set("/html")
	if _, err := v.Speak(ctx, 1, "hello"); err == nil || strings.Contains(err.Error(), "internal-data") {
		t.Fatalf("speak passed a page on: %v", err)
	}
	text, err := v.Transcribe(ctx, 1, "a.webm", "audio/webm", []byte("x"))
	if err == nil || strings.Contains(text, "internal-data") || strings.Contains(err.Error(), "internal-data") {
		t.Fatalf("transcribe: %q %v", text, err)
	}
}

func TestPublicURLCheck(t *testing.T) {
	ctx := context.Background()
	if _, err := CheckPublicURL(ctx, "https://203.0.113.5/v1"); err != nil {
		t.Fatalf("public address refused: %v", err)
	}
	if _, err := CheckPublicURL(ctx, "http://127.0.0.1/v1"); !errors.Is(err, ErrLocalURL) {
		t.Fatalf("loopback: %v", err)
	}
}

// Webhooks get the notifications of their owner's sessions only.
func TestWebhooksOnlyForTheOwner(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer srv.Close()
	w := NewWebhooks(openDB(t))
	w.Owner = func(context.Context) (int64, error) { return 1, nil }
	ctx := context.Background()
	u := srv.URL
	if _, _, err := w.Create(ctx, 2, WebhookInput{Name: ptr("other"), URL: &u, Kinds: &[]string{"turnDone"}}); err != nil {
		t.Fatal(err)
	}
	w.Notify(notify.Note{Kind: notify.TurnDone, Title: "x"})
	time.Sleep(300 * time.Millisecond)
	if hits.Load() != 0 {
		t.Fatal("another user's webhook got the owner's notification")
	}
	if _, _, err := w.Create(ctx, 1, WebhookInput{Name: ptr("mine"), URL: &u, Kinds: &[]string{"turnDone"}}); err != nil {
		t.Fatal(err)
	}
	w.Notify(notify.Note{Kind: notify.TurnDone, Title: "x"})
	deadline := time.Now().Add(3 * time.Second)
	for hits.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if hits.Load() != 1 {
		t.Fatalf("owner's webhook: %d deliveries", hits.Load())
	}
}
