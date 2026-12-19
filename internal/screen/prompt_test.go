package screen

import (
	"encoding/json"
	"os"
	"testing"
)

func load(t *testing.T, name string) *Screen {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	s := New(120, 40)
	s.Write(raw)
	return s
}

func TestDump(t *testing.T) {
	if os.Getenv("DUMP") == "" {
		t.Skip()
	}
	for _, n := range []string{"claude-theme.raw", "claude-login.raw", "codex-login.raw", "codex-login-down.raw", "codex-device.raw", "codex-other.raw"} {
		s := load(t, n)
		p := Find(s)
		b, _ := json.MarshalIndent(p, "", " ")
		t.Logf("=== %s\n%s\n--- prompt\n%s", n, s.Text(), b)
	}
}

func TestPrompts(t *testing.T) {
	cases := []struct {
		file, title string
		options     int
		selected    int
		link        string
	}{
		{"claude-theme.raw", "Choose the text style that looks best with your terminal", 7, 0, ""},
		{"claude-login.raw", "Select login method:", 3, 0, ""},
		{"codex-login.raw", "Choose how you want to use Codex.", 3, 0, ""},
		{"codex-other.raw", "Sign in another way", 4, 0, ""},
		{"codex-login-down.raw", "Choose how you want to use Codex.", 3, 1, ""},
		{"codex-device.raw", "Finish signing in via your browser", 0, 0, "https://auth.openai.com/codex/device"},
	}
	for _, c := range cases {
		p := Find(load(t, c.file))
		if p == nil {
			t.Fatalf("%s: no prompt", c.file)
		}
		if p.Title != c.title || len(p.Options) != c.options || p.Selected != c.selected {
			t.Errorf("%s: title %q, %d options, selected %d", c.file, p.Title, len(p.Options), p.Selected)
		}
		if c.link != "" && (len(p.Links) == 0 || p.Links[0] != c.link) {
			t.Errorf("%s: links %v", c.file, p.Links)
		}
	}
	p := Find(load(t, "claude-theme.raw"))
	if p.Options[0].Label != "Auto (match terminal)" || p.Options[6].Label != "Light mode (ANSI colors only)" {
		t.Errorf("theme options %+v", p.Options)
	}
	dev := Find(load(t, "codex-device.raw"))
	found := false
	for _, l := range dev.Lines {
		found = found || l == "AH3T-IJNHC"
	}
	if !found {
		t.Errorf("the one-time code is not shown: %v", dev.Lines)
	}
}

func TestInputAndPlainScreens(t *testing.T) {
	s := New(80, 10)
	s.Write([]byte("Browser didn't open? Use the url below to sign in:\r\n\r\nhttps://claude.ai/oauth/authorize?code=true&client_id=abc\r\n\r\nPaste code here if prompted > "))
	p := Find(s)
	if p == nil || !p.Input || len(p.Links) != 1 {
		t.Fatalf("input prompt: %+v", p)
	}
	s = New(80, 10)
	s.Write([]byte("\x1b[2J\x1b[1;1H> hello\r\nsome output"))
	if p := Find(s); p != nil && len(p.Options) > 0 {
		t.Fatalf("a single prompt line is not a menu: %+v", p)
	}
}

func TestWrappedURL(t *testing.T) {
	s := New(20, 6)
	s.Write([]byte("Sign in at:\r\nhttps://example.com/a/very/long/path?x=1\r\nPress esc to cancel"))
	p := Find(s)
	if p == nil || len(p.Links) != 1 || p.Links[0] != "https://example.com/a/very/long/path?x=1" {
		t.Fatalf("links %+v", p)
	}
}

func TestEmulatorBasics(t *testing.T) {
	s := New(10, 3)
	s.Write([]byte("abc\x1b[2;3Hxy\x1b[1;2H\x1b[K"))
	if l := s.Lines(); l[0] != "a" || l[1] != "  xy" {
		t.Fatalf("%q", l)
	}
	s.Write([]byte("\x1b[3;1H1\n2\n3"))
	// A line feed alone keeps the column, as on a real terminal.
	if l := s.Lines(); l[0] != "1" || l[2] != "  3" {
		t.Fatalf("scroll %q", l)
	}
}
