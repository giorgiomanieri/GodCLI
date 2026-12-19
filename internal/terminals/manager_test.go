package terminals

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestOnlyKnownKindsAndValidIDs(t *testing.T) {
	m := NewManager()
	m.lookPath = func(name string) (string, error) { return "/bin/" + name, nil }
	if _, _, err := m.commandFor(Request{Kind: "rm -rf /"}); err == nil {
		t.Fatal("unknown kind accepted")
	}
	if _, _, err := m.commandFor(Request{Kind: Claude, Resume: "abc; calc.exe"}); err == nil {
		t.Fatal("session id with shell characters accepted")
	}
	cmd, args, err := m.commandFor(Request{Kind: Claude, Resume: "5c284011-4ab7-40b3"})
	if err != nil || cmd != "/bin/claude" || strings.Join(args, " ") != "--resume 5c284011-4ab7-40b3" {
		t.Fatalf("claude resume: %s %v %v", cmd, args, err)
	}
	cmd, args, _ = m.commandFor(Request{Kind: Codex, Resume: "abc"})
	if cmd != "/bin/codex" || strings.Join(args, " ") != "resume abc" {
		t.Fatalf("codex resume: %s %v", cmd, args)
	}
}

func TestMissingFolderIsRefused(t *testing.T) {
	if _, err := NewManager().Start(Request{Kind: Shell, Dir: "Z:/no/such/folder"}); err == nil {
		t.Fatal("missing folder accepted")
	}
}

func TestShellRunsAndIsShared(t *testing.T) {
	m := NewManager()
	term, err := m.Start(Request{Kind: Shell, Dir: t.TempDir(), Cols: 100, Rows: 30})
	if err != nil {
		t.Skip("no shell here: ", err)
	}
	defer m.CloseAll()
	if got, _ := m.Get(term.ID); got != term {
		t.Fatal("Get does not find the terminal")
	}
	if _, err := m.Get("nope"); !errors.Is(err, ErrNotFound) {
		t.Fatal("unknown id found")
	}
	sub, done := term.Hub.Subscribe()
	defer done()
	term.Write([]byte("echo godcli-ok\r"))
	deadline := time.After(10 * time.Second)
	var seen strings.Builder
	for !strings.Contains(seen.String(), "godcli-ok") {
		select {
		case p, ok := <-sub.C:
			if !ok {
				t.Fatal("output ended")
			}
			seen.Write(p)
		case <-deadline:
			t.Fatalf("no echo; got %q", seen.String())
		}
	}
}
