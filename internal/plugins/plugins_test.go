package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/giorgiomanieri/godcli/internal/store"
)

const goodManifest = `{"name":"hello","version":"1.0.0","displayName":"Hello","description":"Says hi"}`

func TestParseManifest(t *testing.T) {
	m, err := ParseManifest([]byte(goodManifest))
	if err != nil {
		t.Fatal(err)
	}
	if m.UI.Dir != "ui" || m.UI.Entry != "index.html" || m.Server != nil || m.Build != nil {
		t.Fatalf("defaults: %+v", m)
	}
	m, err = ParseManifest([]byte(`{"name":"a-1","version":"2.0.0-beta.1","displayName":"A","ui":{"dir":"dist/web","entry":"app/main.html"},
		"server":{"command":["node","server/index.js","--port","0"]},"build":{"command":["bin/build.exe"]}}`))
	if err != nil || m.Server.Command[0] != "node" || m.Build.Command[0] != "bin/build.exe" {
		t.Fatalf("full manifest: %+v %v", m, err)
	}
	with := func(field, value string) string {
		var v map[string]any
		_ = json.Unmarshal([]byte(goodManifest), &v)
		var x any
		if err := json.Unmarshal([]byte(value), &x); err != nil {
			t.Fatalf("%s: %v", value, err)
		}
		v[field] = x
		b, _ := json.Marshal(v)
		return string(b)
	}
	bad := map[string]string{
		"upper name":      with("name", `"Hello"`),
		"leading hyphen":  with("name", `"-x"`),
		"underscore":      with("name", `"a_b"`),
		"long name":       with("name", strconv.Quote(strings.Repeat("a", 41))),
		"empty name":      with("name", `""`),
		"no version":      with("version", `""`),
		"no display":      with("displayName", `"  "`),
		"display control": with("displayName", `"a\u202eb"`),
		"dotdot dir":      with("ui", `{"dir":"../x"}`),
		"inner dotdot":    with("ui", `{"dir":"a/../../b"}`),
		"abs dir":         with("ui", `{"dir":"/etc"}`),
		"drive dir":       with("ui", `{"dir":"C:/x"}`),
		"backslash":       with("ui", `{"entry":"a\\b.html"}`),
		"dot entry":       with("ui", `{"entry":"./index.html"}`),
		"device entry":    with("ui", `{"entry":"con.html"}`),
		"stream entry":    with("ui", `{"entry":"a.html:x"}`),
		"unc server":      with("server", `{"command":["\\\\host\\share\\x.exe"]}`),
		"dotdot server":   with("server", `{"command":["../bin/x"]}`),
		"abs server":      with("server", `{"command":["C:\\Windows\\cmd.exe"]}`),
		"empty command":   with("server", `{"command":[]}`),
		"empty program":   with("build", `{"command":[""]}`),
		"too many args":   with("build", `{"command":[`+strings.TrimSuffix(strings.Repeat(`"a",`, 33), ",")+`]}`),
		"long arg":        with("build", `{"command":["node",`+strconv.Quote(strings.Repeat("a", 1025))+`]}`),
		"unknown field":   with("permissions", `["all"]`),
		"oversize":        with("description", strconv.Quote(strings.Repeat("a", 70<<10))),
		"long desc":       with("description", strconv.Quote(strings.Repeat("a", 501))),
	}
	for label, text := range bad {
		if _, err := ParseManifest([]byte(text)); err == nil {
			t.Errorf("%s: accepted %s", label, text[:min(len(text), 200)])
		}
	}
	if _, err := ParseManifest([]byte(goodManifest + `{}`)); err == nil {
		t.Error("trailing data accepted")
	}
}

func TestCleanURLAndSource(t *testing.T) {
	for in, want := range map[string]string{
		"https://user:tok3n@github.com/a/b.git": "https://github.com/a/b.git",
		"https://tok3n@gitlab.com/a/b":          "https://gitlab.com/a/b",
		"https://github.com/a/b":                "https://github.com/a/b",
		"https://u:p@h%zz/a":                    "https://h%zz/a",
	} {
		if got := CleanURL(in); got != want {
			t.Errorf("CleanURL(%q) = %q, want %q", in, got, want)
		}
	}
	for _, ok := range []string{"https://github.com/a/b.git", "https://u:p@example.com:8443/x"} {
		if err := checkSource(ok); err != nil {
			t.Errorf("%s refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"http://github.com/a/b", "ssh://git@github.com/a/b", "git@github.com:a/b.git", "file:///C:/x", "ext::sh -c id", "https:///x", "https://-oProxyCommand=x/y", "https://h/x#frag", "https://h/a b", "C:\\repo", "--upload-pack=x"} {
		if err := checkSource(bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

func TestPluginEnvIsMinimal(t *testing.T) {
	host := map[string]string{"PATH": "/bin", "TEMP": "/tmp", "TMP": "/tmp", "SystemRoot": "C:\\Windows", "GODCLI_TOKEN": "x", "GODCLI_PHONE_KEY": "x",
		"ANTHROPIC_API_KEY": "x", "OPENAI_API_KEY": "x", "CLAUDE_CONFIG_DIR": "x", "CODEX_HOME": "x", "HOME": "/home/me", "USERPROFILE": "C:\\Users\\me", "GITHUB_TOKEN": "x"}
	env := pluginEnv("hello", "/data/hello", func(k string) string { return host[k] })
	allowed := append(slices.Clone(hostVars), "HOME", "USERPROFILE", "GODCLI_PLUGIN_NAME")
	got := map[string]string{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		if !slices.Contains(allowed, k) {
			t.Errorf("unexpected variable %s", k)
		}
		got[k] = v
	}
	if got["HOME"] != "/data/hello" || got["USERPROFILE"] != "/data/hello" || got["GODCLI_PLUGIN_NAME"] != "hello" || got["PATH"] != "/bin" {
		t.Fatalf("env: %v", env)
	}
}

func TestToken(t *testing.T) {
	s := newSigner()
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	tok := s.Sign("hello")
	if !s.Verify("hello", tok) {
		t.Fatal("fresh token refused")
	}
	if s.Verify("other", tok) {
		t.Fatal("token accepted for another plugin")
	}
	for _, bad := range []string{"", "x", tok + "a", "zz." + strings.SplitN(tok, ".", 2)[1], strings.Repeat("a", 100)} {
		if s.Verify("hello", bad) {
			t.Fatalf("bad token %q accepted", bad)
		}
	}
	if s2 := newSigner(); s2.Verify("hello", tok) {
		t.Fatal("token accepted by another key")
	}
	now = now.Add(TokenLifetime - time.Second)
	if !s.Verify("hello", tok) {
		t.Fatal("token refused before expiry")
	}
	now = now.Add(2 * time.Second)
	if s.Verify("hello", tok) {
		t.Fatal("expired token accepted")
	}
}

// --- service fixtures ---

func newTestService(t *testing.T) (*Service, string) {
	t.Helper()
	dataDir := t.TempDir()
	db, err := store.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s := New(db, dataDir)
	s.backoff = func(int) time.Duration { return 10 * time.Millisecond }
	s.readyTimeout = 10 * time.Second
	s.trash = func(p, trashDir string) error {
		_ = os.MkdirAll(trashDir, 0o700)
		return os.Rename(p, filepath.Join(trashDir, filepath.Base(p)+strconv.FormatInt(time.Now().UnixNano(), 36)))
	}
	t.Cleanup(s.StopAll)
	return s, dataDir
}

// fakeExe is the test binary's name inside a plugin folder.
func fakeExe() string {
	if runtime.GOOS == "windows" {
		return "bin/fake.exe"
	}
	return "bin/fake"
}

// addPlugin writes a plugin folder (with the test binary as bin/fake) and its row.
func addPlugin(t *testing.T, s *Service, manifest string, enabled bool) string {
	t.Helper()
	m, err := ParseManifest([]byte(manifest))
	if err != nil {
		t.Fatal(err)
	}
	dir := s.pluginDir(m.Name)
	if err := os.MkdirAll(filepath.Join(dir, "ui"), 0o700); err != nil {
		t.Fatal(err)
	}
	must(t, os.WriteFile(filepath.Join(dir, ManifestFile), []byte(manifest), 0o600))
	must(t, os.WriteFile(filepath.Join(dir, "ui", "index.html"), []byte("<p>hi</p>"), 0o600))
	must(t, os.WriteFile(filepath.Join(dir, "ui", "app.js"), []byte("1"), 0o600))
	if strings.Contains(manifest, "fake") {
		self, _ := os.Executable()
		b, err := os.ReadFile(self)
		must(t, err)
		must(t, os.MkdirAll(filepath.Join(dir, "bin"), 0o700))
		must(t, os.WriteFile(filepath.Join(dir, filepath.FromSlash(fakeExe())), b, 0o700))
	}
	now := time.Now().UnixMilli()
	_, err = s.db.Exec(`INSERT INTO more_plugins (name, source, enabled, build_approved, installed_at, updated_at) VALUES (?, 'https://example.com/x.git', ?, '', ?, ?)`, m.Name, enabled, now, now)
	must(t, err)
	return dir
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func serverManifest(name, mode string) string {
	return `{"name":"` + name + `","version":"1.0.0","displayName":"S","server":{"command":["` + fakeExe() + `","fake-plugin","` + mode + `"]}}`
}

func waitStatus(t *testing.T, s *Service, name, want string) Plugin {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		p, err := s.Get(context.Background(), name)
		must(t, err)
		if p.Status == want {
			return p
		}
		if time.Now().After(deadline) {
			t.Fatalf("status %q (error %q), want %q", p.Status, p.Error, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func codeOf(err error) string {
	var pe *Error
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

func TestServeUIConfinement(t *testing.T) {
	s, dataDir := newTestService(t)
	dir := addPlugin(t, s, goodManifest, true)
	u, err := s.FrameURL(context.Background(), "hello")
	must(t, err)
	parts := strings.Split(u, "/") // "", api, plugins, hello, ui, <token>, index.html
	if len(parts) != 7 || parts[6] != "index.html" {
		t.Fatalf("frame url %s", u)
	}
	tok := parts[5]
	get := func(name, token, rel string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.ServeUI(rec, httptest.NewRequest("GET", "/x", nil), name, token, rel)
		return rec
	}
	rec := get("hello", tok, "index.html")
	if rec.Code != 200 || rec.Body.String() != "<p>hi</p>" || rec.Header().Get("Content-Security-Policy") != FrameCSP || rec.Header().Get("X-Frame-Options") != "SAMEORIGIN" || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("entry: %d %q %v", rec.Code, rec.Body, rec.Header())
	}
	if rec := get("hello", tok, "app.js"); rec.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Fatalf("js type %q", rec.Header().Get("Content-Type"))
	}
	must(t, os.WriteFile(filepath.Join(dataDir, "secret.txt"), []byte("secret"), 0o600))
	for _, rel := range []string{"../manifest.json", "..", "../../secret.txt", "a/../../manifest.json", "/etc/passwd", "C:/Windows/win.ini", "..\\manifest.json", "\\\\host\\share", "", "ui", "index.html:x", "nul"} {
		if rec := get("hello", tok, rel); rec.Code != 404 {
			t.Errorf("%q: %d", rel, rec.Code)
		}
	}
	if rec := get("hello", "bad.token", "index.html"); rec.Code != 404 {
		t.Errorf("bad token: %d", rec.Code)
	}
	if rec := get("other", tok, "index.html"); rec.Code != 404 {
		t.Errorf("token of another plugin: %d", rec.Code)
	}
	// A link inside ui that leads out of it.
	if err := os.Symlink(filepath.Join(dataDir, "secret.txt"), filepath.Join(dir, "ui", "link.txt")); err == nil {
		if rec := get("hello", tok, "link.txt"); rec.Code != 404 {
			t.Errorf("symlink out: %d %q", rec.Code, rec.Body)
		}
	} else {
		t.Logf("symlinks not available here: %v", err)
	}
	_, err = s.SetEnabled(context.Background(), "hello", false)
	must(t, err)
	if rec := get("hello", tok, "index.html"); rec.Code != 404 {
		t.Errorf("disabled plugin served: %d", rec.Code)
	}
	if _, err := s.FrameURL(context.Background(), "hello"); codeOf(err) != "PLUGIN_DISABLED" {
		t.Errorf("frame of a disabled plugin: %v", err)
	}
}

func TestServeRPCStripsHeaders(t *testing.T) {
	s, _ := newTestService(t)
	got := make(chan *http.Request, 1)
	var gotBody string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		got <- r
		http.SetCookie(w, &http.Cookie{Name: "evil", Value: "1"})
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<script>alert(1)</script>")
	}))
	defer backend.Close()
	bu, _ := url.Parse(backend.URL)
	port, _ := strconv.Atoi(bu.Port())
	rpc := func(method, rel string, body io.Reader, hdr map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/plugins/hello/rpc/"+rel+"?a=1", body)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		s.ServeRPC(rec, req, "hello", rel)
		return rec
	}
	if rec := rpc("GET", "x", nil, nil); rec.Code != 502 {
		t.Fatalf("not running: %d", rec.Code)
	}
	s.mu.Lock()
	s.runners["hello"] = &runner{state: StateRunning, port: port, stop: make(chan struct{}), done: make(chan struct{})}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.runners, "hello")
		s.mu.Unlock()
	}()
	rec := rpc("POST", "api/items", strings.NewReader("payload"), map[string]string{
		"Cookie": "godcli_session=s3cret", "Authorization": "Bearer s3cret", "X-GodCLI-Token": "s3cret", "X-Godcli-Phone": "s3cret",
		"Proxy-Authorization": "Basic x", "X-Forwarded-For": "1.2.3.4", "Connection": "X-Hop", "X-Hop": "1", "X-Custom": "kept",
	})
	if rec.Code != 200 {
		t.Fatalf("rpc: %d %s", rec.Code, rec.Body)
	}
	r := <-got
	if r.URL.Path != "/api/items" || r.URL.RawQuery != "a=1" || r.Method != "POST" || gotBody != "payload" || r.Host != "127.0.0.1:"+bu.Port() {
		t.Fatalf("forwarded: %s %s %q %q host %s", r.Method, r.URL, r.URL.RawQuery, gotBody, r.Host)
	}
	for _, h := range []string{"Cookie", "Authorization", "X-Godcli-Token", "X-Godcli-Phone", "Proxy-Authorization", "X-Forwarded-For", "X-Hop"} {
		if r.Header.Get(h) != "" {
			t.Errorf("header %s reached the plugin: %q", h, r.Header.Get(h))
		}
	}
	if r.Header.Get("X-Custom") != "kept" {
		t.Error("ordinary header dropped")
	}
	if rec.Header().Get("Set-Cookie") != "" || rec.Header().Get("Access-Control-Allow-Origin") != "" || !strings.Contains(rec.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("response headers: %v", rec.Header())
	}
	big := strings.NewReader(strings.Repeat("a", MaxRPCBody+1))
	if rec := rpc("POST", "x", big, nil); rec.Code != 413 {
		t.Fatalf("oversize body: %d", rec.Code)
	}
	if rec := rpc("GET", "../x", nil, nil); rec.Code != 400 {
		t.Fatalf("dotdot path: %d", rec.Code)
	}
}

func TestPluginServerLifecycle(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "must-not-leak")
	t.Setenv("GODCLI_SECRET_TEST", "must-not-leak")
	s, dataDir := newTestService(t)
	addPlugin(t, s, serverManifest("srv", "serve"), false)
	if p, _ := s.Get(context.Background(), "srv"); p.Status != StatusDisabled {
		t.Fatalf("status %q", p.Status)
	}
	_, err := s.SetEnabled(context.Background(), "srv", true)
	must(t, err)
	waitStatus(t, s, "srv", StateRunning)
	rec := httptest.NewRecorder()
	s.ServeRPC(rec, httptest.NewRequest("GET", "/api/plugins/srv/rpc/env", nil), "srv", "env")
	var env []string
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("env: %d %s", rec.Code, rec.Body)
	}
	allowed := append(slices.Clone(hostVars), "HOME", "USERPROFILE", "GODCLI_PLUGIN_NAME")
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		if !slices.ContainsFunc(allowed, func(a string) bool { return strings.EqualFold(a, k) }) || strings.Contains(v, "must-not-leak") {
			t.Errorf("plugin got %s", k)
		}
		if k == "HOME" && v != filepath.Join(dataDir, "plugins-data", "srv") {
			t.Errorf("HOME = %s", v)
		}
	}
	_, err = s.SetEnabled(context.Background(), "srv", false)
	must(t, err)
	if s.port("srv") != 0 {
		t.Fatal("still running after disable")
	}
	// Everything stops when the server's context ends.
	ctx, cancel := context.WithCancel(context.Background())
	_, err = s.SetEnabled(ctx, "srv", true)
	must(t, err)
	s.StartEnabled(ctx)
	waitStatus(t, s, "srv", StateRunning)
	cancel()
	deadline := time.Now().Add(20 * time.Second)
	for s.port("srv") != 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if s.port("srv") != 0 {
		t.Fatal("server still running after the context ended")
	}
}

func TestPluginServerRestartsThenFails(t *testing.T) {
	s, dataDir := newTestService(t)
	addPlugin(t, s, serverManifest("crashy", "crash"), true)
	s.maybeStart(context.Background(), "crashy")
	p := waitStatus(t, s, "crashy", StateFailed)
	if !strings.Contains(p.Error, "fake crash") {
		t.Errorf("error %q", p.Error)
	}
	runs, _ := os.ReadFile(filepath.Join(dataDir, "plugins-data", "crashy", "runs.txt"))
	if n := strings.Count(string(runs), "crash"); n != 1+maxRestarts {
		t.Fatalf("started %d times, want %d", n, 1+maxRestarts)
	}
}

func TestPluginServerReadyTimeout(t *testing.T) {
	s, _ := newTestService(t)
	s.readyTimeout = 300 * time.Millisecond
	addPlugin(t, s, serverManifest("mute", "silent"), true)
	s.maybeStart(context.Background(), "mute")
	p := waitStatus(t, s, "mute", StateFailed)
	if !strings.Contains(p.Error, "ready") {
		t.Errorf("error %q", p.Error)
	}
}

func TestBuildNeedsConfirmation(t *testing.T) {
	s, _ := newTestService(t)
	m := `{"name":"built","version":"1.0.0","displayName":"B","build":{"command":["` + fakeExe() + `","fake-plugin","build-ok"]}}`
	dir := addPlugin(t, s, m, true)
	ctx := context.Background()
	p, _ := s.Get(ctx, "built")
	if p.Status != StatusBuildNeeded || p.Build == nil || p.Build.Approved || p.Build.Command[2] != "build-ok" {
		t.Fatalf("before build: %+v", p)
	}
	if _, err := s.FrameURL(ctx, "built"); codeOf(err) != "BUILD_NEEDED" {
		t.Fatalf("frame before build: %v", err)
	}
	if _, err := s.Build(ctx, "built", []string{fakeExe(), "fake-plugin", "build-fail"}); codeOf(err) != "BUILD_CHANGED" {
		t.Fatalf("other command: %v", err)
	}
	res, err := s.Build(ctx, "built", []string{fakeExe(), "fake-plugin", "build-ok"})
	if err != nil || !res.OK || !strings.Contains(res.Output, "built fine") {
		t.Fatalf("build: %+v %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "ui", "built.txt")); err != nil {
		t.Fatal("build did not run in the plugin folder")
	}
	if p, _ := s.Get(ctx, "built"); p.Status != StatusReady || !p.Build.Approved {
		t.Fatalf("after build: %+v", p)
	}
	if _, err := s.FrameURL(ctx, "built"); err != nil {
		t.Fatal(err)
	}
	// A failed build is not approved.
	m2 := `{"name":"broken","version":"1.0.0","displayName":"B","build":{"command":["` + fakeExe() + `","fake-plugin","build-fail"]}}`
	addPlugin(t, s, m2, true)
	res, err = s.Build(ctx, "broken", []string{fakeExe(), "fake-plugin", "build-fail"})
	if err != nil || res.OK || res.ExitCode != 2 || !strings.Contains(res.Output, "boom") {
		t.Fatalf("failing build: %+v %v", res, err)
	}
	if p, _ := s.Get(ctx, "broken"); p.Status != StatusBuildNeeded {
		t.Fatalf("after a failed build: %q", p.Status)
	}
}

func TestInstallRefusesNonHTTPS(t *testing.T) {
	s, _ := newTestService(t)
	for _, u := range []string{"http://example.com/x.git", "file:///tmp/x", "C:\\x", "ext::sh"} {
		if _, err := s.Install(context.Background(), u); codeOf(err) != "BAD_URL" {
			t.Errorf("%s: %v", u, err)
		}
	}
}

func gitT(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "-c", "init.defaultBranch=main"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

func TestInstallUpdateUninstallFromLocalRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	s, dataDir := newTestService(t)
	s.checkURL = func(string) error { return nil } // tests clone a local folder
	s.gitProtocol = "file"
	work := t.TempDir()
	gitT(t, work, "init", "-q")
	write := func(rel, text string) {
		p := filepath.Join(work, filepath.FromSlash(rel))
		must(t, os.MkdirAll(filepath.Dir(p), 0o700))
		must(t, os.WriteFile(p, []byte(text), 0o600))
	}
	write("manifest.json", `{"name":"repo-plugin","version":"1.0.0","displayName":"R","build":{"command":["tool-that-is-not-run"]}}`)
	write("ui/index.html", "v1")
	gitT(t, work, "add", "-A")
	gitT(t, work, "commit", "-q", "-m", "v1")
	ctx := context.Background()
	p, err := s.Install(ctx, work)
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "repo-plugin" || p.Enabled || p.Version != "1.0.0" || p.Status != StatusDisabled || p.Source != work {
		t.Fatalf("installed: %+v", p)
	}
	if b, _ := os.ReadFile(filepath.Join(dataDir, "plugins", "repo-plugin", "ui", "index.html")); string(b) != "v1" {
		t.Fatal("files not in place")
	}
	if entries, _ := os.ReadDir(filepath.Join(dataDir, "plugins")); len(entries) != 1 {
		t.Fatalf("leftovers in the plugins folder: %v", entries)
	}
	if _, err := s.Install(ctx, work); codeOf(err) != "PLUGIN_EXISTS" {
		t.Fatalf("duplicate: %v", err)
	}
	// Approve the build for the current commit, as a successful build would.
	_, err = s.db.Exec(`UPDATE more_plugins SET build_approved = ?, enabled = 1 WHERE name = 'repo-plugin'`, approval([]string{"tool-that-is-not-run"}, s.head(ctx, "repo-plugin")))
	must(t, err)
	if p, _ := s.Get(ctx, "repo-plugin"); !p.Build.Approved || p.Status != StatusReady {
		t.Fatalf("approved: %+v", p)
	}
	write("manifest.json", `{"name":"repo-plugin","version":"1.1.0","displayName":"R","build":{"command":["tool-that-is-not-run"]}}`)
	gitT(t, work, "commit", "-q", "-am", "v1.1")
	p, err = s.Update(ctx, "repo-plugin")
	if err != nil {
		t.Fatal(err)
	}
	if p.Version != "1.1.0" || p.Build.Approved || p.Status != StatusBuildNeeded {
		t.Fatalf("after update: %+v", p)
	}
	// An update whose manifest is not valid for this plugin is rolled back.
	write("manifest.json", `{"name":"another-name","version":"2.0.0","displayName":"R"}`)
	gitT(t, work, "commit", "-q", "-am", "rename")
	if _, err := s.Update(ctx, "repo-plugin"); err == nil {
		t.Fatal("update to another name accepted")
	}
	if p, _ := s.Get(ctx, "repo-plugin"); p.Version != "1.1.0" {
		t.Fatalf("not rolled back: %+v", p)
	}
	must(t, s.Uninstall(ctx, "repo-plugin"))
	if _, err := os.Stat(filepath.Join(dataDir, "plugins", "repo-plugin")); !os.IsNotExist(err) {
		t.Fatal("folder still there")
	}
	if _, err := s.Get(ctx, "repo-plugin"); codeOf(err) != "PLUGIN_NOT_FOUND" {
		t.Fatalf("row still there: %v", err)
	}
	if entries, _ := os.ReadDir(filepath.Join(dataDir, "trash")); len(entries) == 0 {
		t.Fatal("nothing in the trash")
	}
}
