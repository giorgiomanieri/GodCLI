package extras

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giorgiomanieri/godcli/internal/notify"
	"github.com/giorgiomanieri/godcli/internal/transcript"
)

func TestAPIKeys(t *testing.T) {
	k := NewKeys(openDB(t))
	ctx := context.Background()
	key, secret, err := k.Create(ctx, 1, "  my   agent ", nil)
	if err != nil || key.Name != "my agent" || !strings.HasPrefix(secret, KeyPrefix) || !strings.HasPrefix(secret, key.Prefix) {
		t.Fatalf("create: %+v %q %v", key, secret, err)
	}
	list, _ := k.List(ctx, 1)
	data, _ := json.Marshal(list)
	if strings.Contains(string(data), secret) || strings.Contains(string(data), hashKey(secret)) {
		t.Fatal("the list carries the key or its hash")
	}
	var stored string
	k.DB.QueryRow(`SELECT hash FROM extras_api_keys`).Scan(&stored)
	if stored == secret || stored != hashKey(secret) {
		t.Fatal("the key is not stored as a hash")
	}
	if a, err := k.Authenticate(ctx, secret); err != nil || a.ID != key.ID || a.UserID() != 1 {
		t.Fatalf("authenticate: %+v %v", a, err)
	}
	for _, bad := range []string{"", "gdk_short", secret + "x", strings.Replace(secret, "gdk_", "xxx_", 1)} {
		if _, err := k.Authenticate(ctx, bad); err != ErrBadKey {
			t.Fatalf("%q: %v", bad, err)
		}
	}
	k.Update(ctx, 1, key.ID, KeyPatch{Active: ptr(false)})
	if _, err := k.Authenticate(ctx, secret); err != ErrBadKey {
		t.Fatalf("disabled key: %v", err)
	}
	k.Update(ctx, 1, key.ID, KeyPatch{Active: ptr(true)})
	for i := 0; i < KeyRatePerMin-1; i++ {
		k.Authenticate(ctx, secret)
	}
	if _, err := k.Authenticate(ctx, secret); err != ErrRateLimited {
		t.Fatalf("rate limit: %v", err)
	}
	if _, err := k.Update(ctx, 2, key.ID, KeyPatch{Name: ptr("x")}); err != ErrNotFound {
		t.Fatalf("other user's key: %v", err)
	}
	if _, _, err := k.Create(ctx, 1, "", nil); err != ErrBadKeyName {
		t.Fatalf("empty name: %v", err)
	}
	for _, bad := range [][]string{{"relative"}, {`\\server\share`}, {""}} {
		if _, _, err := k.Create(ctx, 1, "x", bad); err != ErrBadProjects {
			t.Fatalf("projects %v: %v", bad, err)
		}
	}
	if err := k.Delete(ctx, 1, key.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := k.Authenticate(ctx, secret); err != ErrBadKey {
		t.Fatalf("deleted key: %v", err)
	}
}

func TestKeyAllows(t *testing.T) {
	a := APIKey{}
	if !a.Allows("C:\\x") {
		t.Fatal("an unrestricted key")
	}
	dir := t.TempDir()
	a.Projects = []string{dir}
	if !a.Allows(dir) || a.Allows(dir+"-other") {
		t.Fatal("restricted key")
	}
}

func newRuns(t *testing.T) (*Runs, *fakeSender, *Activity, string, *fakeTranscripts) {
	t.Helper()
	db := openDB(t)
	project := t.TempDir()
	other := t.TempDir()
	addSession(t, db, "claude", "s1", project)
	addSession(t, db, "claude", "elsewhere", other)
	act := NewActivity()
	f := &fakeSender{newID: "new-1"}
	tr := &fakeTranscripts{msgs: []transcript.Message{text("user", "fai x"), text("assistant", "fatto")}}
	r := NewRuns(f, act, &Sessions{DB: db, Transcripts: tr}, func(context.Context) ([]string, error) { return []string{project, other}, nil })
	r.Poll = 10 * time.Millisecond
	return r, f, act, project, tr
}

func waitRun(t *testing.T, r *Runs, key APIKey, id string) Run {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		run, _ := r.Get(key, id)
		if run.Status != "running" {
			return run
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the run did not end")
	return Run{}
}

func TestAgentRunNewAndExisting(t *testing.T) {
	r, f, act, project, _ := newRuns(t)
	ctx := context.Background()
	key := APIKey{ID: 7}
	run, err := r.Start(ctx, key, RunRequest{ProjectPath: project, Message: "ciao"})
	if err != nil || run.Status != "running" || run.SessionID != "new-1" || run.Provider != "claude" {
		t.Fatalf("start: %+v %v", run, err)
	}
	if _, ok := r.Get(APIKey{ID: 8}, run.ID); ok {
		t.Fatal("another key read the run")
	}
	act.Handle(event("activity", "claude", "new-1", "working"))
	act.Handle(event("activity", "claude", "new-1", "idle"))
	done := waitRun(t, r, key, run.ID)
	if done.Status != "done" || done.Reply != "fatto" {
		t.Fatalf("done: %+v", done)
	}
	run, err = r.Start(ctx, key, RunRequest{ProjectPath: project, SessionID: "s1", Message: "ancora"})
	if err != nil || run.SessionID != "s1" || f.sends[1].Cwd != project {
		t.Fatalf("existing: %+v %v", run, err)
	}
	act.Handle(event("activity", "claude", "s1", "working"))
	if _, err := r.Start(ctx, key, RunRequest{ProjectPath: project, SessionID: "s1", Message: "x"}); err != ErrSessionBusy {
		t.Fatalf("busy: %v", err)
	}
	act.Handle(event("activity", "claude", "s1", "idle"))
	if got := waitRun(t, r, key, run.ID); got.Status != "done" {
		t.Fatalf("existing done: %+v", got)
	}
	st, err := r.Status(ctx, key, "claude", "s1")
	if err != nil || st.Busy || st.LastReply != "fatto" || !st.Open {
		t.Fatalf("status: %+v %v", st, err)
	}
}

func TestAgentRunRefusals(t *testing.T) {
	r, f, _, project, _ := newRuns(t)
	ctx := context.Background()
	key := APIKey{ID: 1}
	cases := []struct {
		req  RunRequest
		want error
	}{
		{RunRequest{ProjectPath: t.TempDir(), Message: "x"}, ErrUnknownProject},
		{RunRequest{ProjectPath: project + "\\..\\..", Message: "x"}, ErrUnknownProject},
		{RunRequest{ProjectPath: "", Message: "x"}, ErrUnknownProject},
		{RunRequest{ProjectPath: project, Message: " "}, ErrEmpty},
		{RunRequest{ProjectPath: project, Message: "x", Provider: "gemini"}, ErrBadProvider},
		{RunRequest{ProjectPath: project, Message: "x", Model: "a; rm -rf"}, ErrBadOption},
		{RunRequest{ProjectPath: project, Message: "x", SessionID: "elsewhere"}, ErrWrongProject},
		{RunRequest{ProjectPath: project, Message: "x", SessionID: "nope"}, ErrNoSession},
	}
	for _, c := range cases {
		if _, err := r.Start(ctx, key, c.req); err != c.want {
			t.Fatalf("%+v: %v, want %v", c.req, err, c.want)
		}
	}
	restricted := APIKey{ID: 2, Projects: []string{t.TempDir()}}
	if _, err := r.Start(ctx, restricted, RunRequest{ProjectPath: project, Message: "x"}); err != ErrUnknownProject {
		t.Fatalf("restricted key: %v", err)
	}
	if _, err := r.Status(ctx, restricted, "claude", "s1"); err != ErrNoSession {
		t.Fatalf("restricted status: %v", err)
	}
	for i := 0; i < MaxRuns; i++ {
		f.newID = "n" + string(rune('a'+i))
		if _, err := r.Start(ctx, key, RunRequest{ProjectPath: project, Message: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.Start(ctx, key, RunRequest{ProjectPath: project, Message: "x"}); err != ErrTooManyRuns {
		t.Fatalf("too many: %v", err)
	}
	f.fail = errSend
	r2, f2, _, p2, _ := newRuns(t)
	f2.fail = errSend
	if run, err := r2.Start(ctx, key, RunRequest{ProjectPath: p2, Message: "x"}); err != nil || run.Status != "failed" || run.Error == "" {
		t.Fatalf("failed send: %+v %v", run, err)
	}
}

func TestWebhooksSignAndDeliver(t *testing.T) {
	var mu sync.Mutex
	var got []*http.Request
	var bodies [][]byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, r)
		bodies = append(bodies, data)
		mu.Unlock()
		if strings.Contains(r.URL.Path, "fail") {
			w.WriteHeader(500)
		}
	}))
	defer srv.Close()
	w := NewWebhooks(openDB(t))
	w.Owner = func(context.Context) (int64, error) { return 1, nil }
	ctx := context.Background()
	h, secret, err := w.Create(ctx, 1, WebhookInput{Name: ptr("ci"), URL: ptr(srv.URL + "/hook"), Kinds: &[]string{"turnDone"}})
	if err != nil || !strings.HasPrefix(secret, "whsec_") {
		t.Fatalf("create: %+v %v", h, err)
	}
	list, _ := w.List(ctx, 1)
	data, _ := json.Marshal(list)
	if strings.Contains(string(data), secret) {
		t.Fatal("the list carries the secret")
	}
	d, err := w.Test(ctx, 1, h.ID)
	if err != nil || !d.OK || d.Status != 200 {
		t.Fatalf("test: %+v %v", d, err)
	}
	mu.Lock()
	req, body := got[0], bodies[0]
	mu.Unlock()
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(req.Header.Get("X-GodCLI-Timestamp") + "."))
	mac.Write(body)
	if req.Header.Get("X-GodCLI-Signature") != "sha256="+hex.EncodeToString(mac.Sum(nil)) || req.Header.Get("X-GodCLI-Event") != "test" {
		t.Fatalf("signature: %v", req.Header)
	}
	// Only the kinds asked for.
	w.Notify(notify.Note{Kind: notify.Permission, Title: "x"})
	w.Notify(notify.Note{Kind: notify.TurnDone, Title: "Claude ha finito", SessionID: "s1"})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	if len(got) != 2 || got[1].Header.Get("X-GodCLI-Event") != "turnDone" {
		t.Fatalf("deliveries: %d", len(got))
	}
	mu.Unlock()
	h2, _, _ := w.Update(ctx, 1, h.ID, WebhookInput{URL: ptr(srv.URL + "/fail")})
	if d, _ := w.Test(ctx, 1, h2.ID); d.OK || d.Status != 500 {
		t.Fatalf("failing server: %+v", d)
	}
	list, _ = w.List(ctx, 1)
	if list[0].LastStatus != 500 || list[0].LastError == "" {
		t.Fatalf("last delivery: %+v", list[0])
	}
	if _, s, _ := w.Update(ctx, 1, h.ID, WebhookInput{RotateSecret: true}); s == "" || s == secret {
		t.Fatal("rotate")
	}
	for _, bad := range []WebhookInput{{URL: ptr("ftp://x")}, {URL: ptr(srv.URL), Kinds: &[]string{"all"}}, {URL: ptr(srv.URL), Kinds: &[]string{}}, {}} {
		if _, _, err := w.Create(ctx, 1, bad); err == nil {
			t.Fatalf("%+v accepted", bad)
		}
	}
	if err := w.Delete(ctx, 2, h.ID); err != ErrNotFound {
		t.Fatalf("other user's webhook: %v", err)
	}
}

func TestWebhooksRunReadsBusEvents(t *testing.T) {
	var mu sync.Mutex
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { mu.Lock(); n++; mu.Unlock() }))
	defer srv.Close()
	w := NewWebhooks(openDB(t))
	w.Owner = func(context.Context) (int64, error) { return 1, nil }
	w.Create(context.Background(), 1, WebhookInput{URL: ptr(srv.URL)})
	ch := make(chan []byte, 4)
	ch <- []byte(`{"type":"attention","provider":"claude","sessionId":"s1","reason":"trust"}`)
	ch <- []byte(`{"type":"permission_resolved","sessionId":"s1","id":"x"}`)
	ch <- []byte(`{"type":"messages"}`)
	close(ch)
	w.Run(ch)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		c := n
		mu.Unlock()
		if c == 1 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("deliveries: %d", n)
}
