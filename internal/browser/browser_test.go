package browser

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestParseKey(t *testing.T) {
	cases := []struct {
		in   string
		key  string
		mods int
		ok   bool
	}{
		{"Enter", "Enter", 0, true},
		{"control+a", "a", modCtrl, true},
		{"Shift+Tab", "Tab", modShift, true},
		{"Ctrl+Shift+ArrowDown", "ArrowDown", modCtrl | modShift, true},
		{"F5", "F5", 0, true},
		{"A", "A", 0, true},
		{"Control++", "+", modCtrl, true},
		{"7", "7", 0, true},
		{"", "", 0, false},
		{"Hyper+A", "", 0, false},
		{"Enterr", "", 0, false},
		{"\x01", "", 0, false},
	}
	for _, c := range cases {
		k, mods, err := parseKey(c.in)
		if (err == nil) != c.ok {
			t.Fatalf("%q: err %v", c.in, err)
		}
		if c.ok && (k.key != c.key || mods != c.mods) {
			t.Fatalf("%q: got %q %d", c.in, k.key, mods)
		}
	}
}

func TestCheckURL(t *testing.T) {
	for _, ok := range []string{"https://example.com", "http://127.0.0.1:3000/x?y=1#z"} {
		if _, err := CheckURL(ok); err != nil {
			t.Fatalf("%s refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"file:///C:/Windows/win.ini", "javascript:alert(1)", "chrome://settings", "about:blank", "data:text/html,x", "https://user:pw@example.com", "//example.com", "ftp://x", ""} {
		if _, err := CheckURL(bad); err == nil {
			t.Fatalf("%s accepted", bad)
		}
	}
}

func TestCleanProfile(t *testing.T) {
	if n, err := CleanProfile(" Work-1 "); err != nil || n != "work-1" {
		t.Fatalf("got %q %v", n, err)
	}
	for _, bad := range []string{"", "..", "a/b", `a\b`, "con", "COM1", "lpt9", "-x", "x y", strings.Repeat("a", 49), "a.b"} {
		if _, err := CleanProfile(bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
}

func TestCheckUploads(t *testing.T) {
	dir := t.TempDir()
	data := filepath.Join(dir, "data")
	os.MkdirAll(data, 0o755)
	good := filepath.Join(dir, "a.txt")
	os.WriteFile(good, []byte("hi"), 0o644)
	secret := filepath.Join(data, "godcli.db")
	os.WriteFile(secret, []byte("x"), 0o644)
	big := filepath.Join(dir, "big.bin")
	f, _ := os.Create(big)
	f.Truncate(MaxUploadSize + 1)
	f.Close()
	if out, err := CheckUploads([]string{good}, data); err != nil || len(out) != 1 {
		t.Fatalf("good file refused: %v", err)
	}
	many := make([]string, MaxUploadFiles+1)
	for i := range many {
		many[i] = good
	}
	refused := map[string][]string{
		"none":     nil,
		"relative": {"a.txt"},
		"missing":  {filepath.Join(dir, "nope")},
		"folder":   {dir},
		"too big":  {big},
		"data dir": {secret},
		"too many": many,
		"unc":      {`\\server\share\x.txt`},
	}
	for name, paths := range refused {
		if _, err := CheckUploads(paths, data); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	// A link into GodCLI's data is followed and refused.
	link := filepath.Join(dir, "link.db")
	if os.Symlink(secret, link) == nil {
		if _, err := CheckUploads([]string{link}, data); err == nil {
			t.Fatal("link into the data folder accepted")
		}
	}
}

func TestProfilesAndDelete(t *testing.T) {
	m := NewManager(t.TempDir(), nil)
	defer m.CloseAll()
	var trashed []string
	trash = func(p string) error { trashed = append(trashed, p); return os.RemoveAll(p) }
	defer func() { trash = toTrash }()
	dir, err := m.profileDir("work")
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(dir, 0o700)
	os.MkdirAll(filepath.Join(m.profileRoot(), "Not Valid"), 0o700)
	ps, err := m.Profiles()
	if err != nil || len(ps) != 1 || ps[0].Name != "work" {
		t.Fatalf("profiles %+v %v", ps, err)
	}
	if err := m.DeleteProfile("../work"); err != ErrProfileInvalid {
		t.Fatalf("traversal: %v", err)
	}
	if err := m.DeleteProfile("other"); err != ErrProfileNotFound {
		t.Fatalf("missing: %v", err)
	}
	m.starting["bx"] = "work" // a session starting on it
	if err := m.DeleteProfile("work"); err != ErrProfileInUse {
		t.Fatalf("in use: %v", err)
	}
	delete(m.starting, "bx")
	if err := m.DeleteProfile("WORK"); err != nil || len(trashed) != 1 {
		t.Fatalf("delete: %v %v", err, trashed)
	}
}

func TestLimits(t *testing.T) {
	m := NewManager(t.TempDir(), nil)
	m.Exe = "unused"
	for i := range MaxSessions {
		m.starting["b"+strings.Repeat("0", 11)+string(rune('a'+i))] = ""
	}
	if _, err := m.Create(context.Background(), "", "test"); err != ErrTooMany {
		t.Fatalf("limit: %v", err)
	}
	m.starting = map[string]string{"b1": "work"}
	if _, err := m.Create(context.Background(), "Work", "test"); err != ErrProfileInUse {
		t.Fatalf("profile in use: %v", err)
	}
	if _, err := m.Create(context.Background(), "a/b", "test"); err != ErrProfileInvalid {
		t.Fatalf("bad profile: %v", err)
	}
	m.CloseAll()
	if _, err := m.Create(context.Background(), "", "test"); err != ErrShutdown {
		t.Fatalf("after close: %v", err)
	}
}

const testPage = `<!doctype html><title>Test page</title>
<h1>Hello</h1>
<label>Name <input id="name"></label>
<select id="color"><option value="r">Red</option><option value="g">Green</option></select>
<input type="checkbox" id="agree">
<input type="file" id="file" multiple>
<button onclick="document.getElementById('out').textContent = 'Hi ' + document.getElementById('name').value + ' ' + document.getElementById('color').value + ' ' + document.getElementById('agree').checked + ' ' + document.getElementById('file').files.length">Send</button>
<button onclick="document.getElementById('out').textContent = confirm('Sure?') ? 'yes' : 'no'">Ask</button>
<a href="/two" target="_blank">Other</a>
<p id="out"></p>`

// TestLive drives the installed Chrome or Edge, headless. GODCLI_BROWSER_LIVE=1 turns it on.
func TestLive(t *testing.T) {
	if os.Getenv("GODCLI_BROWSER_LIVE") != "1" {
		t.Skip("set GODCLI_BROWSER_LIVE=1 to drive a real browser")
	}
	exe, err := Find()
	if err != nil {
		t.Skip(err)
	}
	// A home of its own (Chrome needs its usual folders there).
	home := t.TempDir()
	for _, d := range []string{"AppData/Local", "AppData/Roaming", "Desktop", "Documents", "Downloads"} {
		os.MkdirAll(filepath.Join(home, d), 0o755)
	}
	for k, v := range map[string]string{"USERPROFILE": home, "HOME": home, "LOCALAPPDATA": filepath.Join(home, "AppData", "Local"), "APPDATA": filepath.Join(home, "AppData", "Roaming")} {
		t.Setenv(k, v)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/two" {
			w.Write([]byte("<title>Two</title><p>Second page</p>"))
			return
		}
		w.Write([]byte(testPage))
	}))
	defer srv.Close()
	data := t.TempDir()
	m := NewManager(data, func() Options { return Options{} })
	m.Exe = exe
	defer m.CloseAll()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	s, err := m.Create(ctx, "", "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(data, "browser", "sessions", s.ID)); err != nil {
		t.Fatal("temporary profile not where expected:", err)
	}
	info, err := s.Navigate(ctx, srv.URL)
	if err != nil || info.Title != "Test page" {
		t.Fatalf("navigate: %+v %v", info, err)
	}
	snap, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"heading \"Hello\"", "textbox \"Name\"", "combobox", "checkbox", "file input", "button \"Send\"", "link \"Other\""} {
		if !strings.Contains(snap, want) {
			t.Fatalf("snapshot lacks %q:\n%s", want, snap)
		}
	}
	ref := ""
	for _, line := range strings.Split(snap, "\n") {
		if strings.Contains(line, "textbox \"Name\"") {
			ref = line[strings.Index(line, "[")+1 : strings.Index(line, "]")]
		}
	}
	if _, err := s.Type(ctx, Target{Ref: ref}, "Ada", false); err != nil {
		t.Fatal("type:", err)
	}
	if _, err := s.SelectOption(ctx, Target{Selector: "#color"}, []string{"Green"}); err != nil {
		t.Fatal("select:", err)
	}
	if _, err := s.FillForm(ctx, []Field{{Target: Target{Selector: "#agree"}, Value: "true"}}); err != nil {
		t.Fatal("fill:", err)
	}
	up := filepath.Join(home, "up.txt")
	os.WriteFile(up, []byte("x"), 0o644)
	files, err := CheckUploads([]string{up}, data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Upload(ctx, Target{}, files); err != nil {
		t.Fatal("upload:", err)
	}
	if _, err := s.Click(ctx, Target{Text: "Send"}, nil, nil); err != nil {
		t.Fatal("click:", err)
	}
	if _, err := s.WaitFor(ctx, "Hi Ada g true 1", "", 5*time.Second); err != nil {
		t.Fatal("wait:", err)
	}
	if _, err := s.Click(ctx, Target{Text: "Ask"}, nil, nil); err != nil {
		t.Fatal("click ask:", err)
	}
	if _, err := s.WaitFor(ctx, "no", "", 5*time.Second); err != nil {
		t.Fatal("a confirm was not refused:", err)
	}
	if _, err := s.Click(ctx, Target{Text: "Other"}, nil, nil); err != nil {
		t.Fatal("click link:", err)
	}
	tabs, err := s.Tabs(ctx, "list", 0, "")
	if err != nil || len(tabs) != 2 || !tabs[1].Active {
		t.Fatalf("the popup is not the shown tab: %+v %v", tabs, err)
	}
	if tabs, err = s.Tabs(ctx, "close", 2, ""); err != nil || len(tabs) != 1 || !tabs[0].Active {
		t.Fatalf("close tab: %+v %v", tabs, err)
	}
	if _, err := s.PressKey(ctx, "Tab"); err != nil {
		t.Fatal("key:", err)
	}
	f, err := s.Screenshot(ctx)
	if err != nil || f.Width == 0 || f.Height == 0 {
		t.Fatalf("screenshot: %v %+v", err, f.Width)
	}
	if b, err := base64.StdEncoding.DecodeString(f.Image); err != nil || len(b) < 1000 || b[0] != 0xff {
		t.Fatal("not a JPEG")
	}
	if err := s.Do(ctx, Input{Type: "click", X: 10, Y: 10}); err != nil {
		t.Fatal("panel click:", err)
	}
	if _, err := s.Frame(ctx); err != nil {
		t.Fatal("frame:", err)
	}
	if _, err := s.Navigate(ctx, "file:///C:/Windows/win.ini"); err == nil {
		t.Fatal("file URL opened")
	}
	pid := s.p.cmd.Process.Pid
	if err := m.Close(s.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.p.exited:
	case <-time.After(10 * time.Second):
		t.Fatalf("browser %d still running", pid)
	}
	if _, err := os.Stat(filepath.Join(data, "browser", "sessions", s.ID)); !os.IsNotExist(err) {
		t.Fatal("temporary profile left behind")
	}
	// A saved profile keeps its folder.
	p, err := m.Create(ctx, "keep", "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create(ctx, "keep", "test"); err != ErrProfileInUse {
		t.Fatalf("second session on one profile: %v", err)
	}
	m.Close(p.ID)
	if ps, _ := m.Profiles(); len(ps) != 1 || ps[0].Name != "keep" || ps[0].InUse {
		t.Fatalf("profiles: %+v", ps)
	}
	if runtime.GOOS == "windows" {
		// Every process of the job ended with it.
		out, _ := exec_tasklist()
		if strings.Contains(out, filepath.Join(data)) {
			t.Fatal("a browser process outlived its session")
		}
	}
}
