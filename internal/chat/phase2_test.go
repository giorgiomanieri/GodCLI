package chat

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/giorgiomanieri/godcli/internal/store"
)

func TestReadTurnEvents(t *testing.T) {
	p := filepath.Join(t.TempDir(), "r.jsonl")
	data := `{"type":"session_meta","payload":{"id":"abc-1","cwd":"D:\\Work"}}
{"type":"event_msg","payload":{"type":"task_started"}}
{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":"fatto"}}
{"type":"event_msg","payload":{"type":"task_star`
	os.WriteFile(p, []byte(data), 0o600)
	end, events := readTurnEvents(p, 0, int64(len(data)))
	if len(events) != 2 || !events[0].started || events[1].message != "fatto" {
		t.Fatalf("events %+v", events)
	}
	if end != int64(strings.LastIndex(data, "\n")+1) {
		t.Fatalf("a partial line was consumed: end %d", end)
	}
	if id, cwd := rolloutMeta(p); id != "abc-1" || !sameDir(cwd, "d:/work/") {
		t.Fatalf("meta %q %q", id, cwd)
	}
}

func TestFindRolloutPicksTheNewSessionInTheFolder(t *testing.T) {
	home := t.TempDir()
	now := time.Now()
	dir := filepath.Join(home, "sessions", now.Format("2006"), now.Format("01"), now.Format("02"))
	os.MkdirAll(dir, 0o700)
	write := func(name, id, cwd string) {
		os.WriteFile(filepath.Join(dir, name), []byte(`{"type":"session_meta","payload":{"id":"`+id+`","cwd":"`+cwd+`"}}`+"\n"), 0o600)
	}
	write("a.jsonl", "other-folder", "C:/elsewhere")
	write("b.jsonl", "mine-1", "C:/proj")
	s := New(Config{CodexHome: home})
	if _, id := s.findRollout("", "C:\\proj", now.Add(-time.Second)); id != "mine-1" {
		t.Fatalf("found %q", id)
	}
	s.running[key{"codex", "mine-1"}] = &live{}
	if _, id := s.findRollout("", "C:/proj", now.Add(-time.Second)); id != "" {
		t.Fatalf("a session already running was taken again: %q", id)
	}
}

func TestImagesMustBeUploads(t *testing.T) {
	assets := t.TempDir()
	img := filepath.Join(assets, "1.png")
	os.WriteFile(img, []byte("x"), 0o600)
	s := New(Config{AssetsDir: assets})
	if got, err := s.imagePaths([]string{img}); err != nil || len(got) != 1 {
		t.Fatalf("upload refused: %v", err)
	}
	outside := filepath.Join(t.TempDir(), "secret.png")
	os.WriteFile(outside, []byte("x"), 0o600)
	for _, p := range []string{outside, filepath.Join(assets, "..", filepath.Base(outside)), filepath.Join(assets, "missing.png")} {
		if _, err := s.imagePaths([]string{p}); err == nil {
			t.Fatalf("accepted %s", p)
		}
	}
}

func TestClearRekeysAndLinks(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := New(Config{DB: db})
	s.byTerminal["t1"] = key{"claude", "old-1"}
	s.running[key{"claude", "old-1"}] = &live{terminalID: "t1", ready: true}
	client, done := s.Bus.Connect()
	defer done()
	s.HandleHook(context.Background(), "SessionStart", map[string]any{"godcli_terminal_id": "t1", "session_id": "new-2", "source": "clear"})
	select {
	case data := <-client.Out:
		if !strings.Contains(string(data), `"previousSessionId":"old-1"`) || !strings.Contains(string(data), `"reason":"clear"`) {
			t.Fatalf("event %s", data)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no session_started")
	}
	prev, _, err := s.Links(context.Background(), "claude", "new-2")
	if err != nil || len(prev) != 1 || prev[0].SessionID != "old-1" || prev[0].Reason != "clear" {
		t.Fatalf("links %+v %v", prev, err)
	}
	_, next, _ := s.Links(context.Background(), "claude", "old-1")
	if len(next) != 1 || next[0].SessionID != "new-2" {
		t.Fatalf("next %+v", next)
	}
}

func TestStopHookEndsTheTurnWithTheLastMessage(t *testing.T) {
	s := New(Config{})
	k := key{"claude", "s1"}
	s.byTerminal["t1"] = k
	s.running[k] = &live{terminalID: "t1", ready: true}
	ch, cancel := s.waitTurn(k)
	defer cancel()
	s.HandleHook(context.Background(), "UserPromptSubmit", map[string]any{"godcli_terminal_id": "t1", "session_id": "s1"})
	if !s.busy(k) {
		t.Fatal("not busy during a turn")
	}
	s.HandleHook(context.Background(), "Stop", map[string]any{"godcli_terminal_id": "t1", "session_id": "s1", "last_assistant_message": "consegne"})
	if got := <-ch; got != "consegne" || s.busy(k) {
		t.Fatalf("got %q", got)
	}
}

func TestHandoffIsPrependedOnce(t *testing.T) {
	s := New(Config{})
	s.handoffs["h1"] = &handoff{text: "HANDOFF", from: key{"claude", "a"}, created: time.Now()}
	// No terminals manager: deliver fails after the handoff is read, so it must stay for a retry.
	func() {
		defer func() { recover() }()
		s.Send(context.Background(), SendRequest{Provider: "codex", Cwd: t.TempDir(), Text: "ciao", HandoffID: "h1"})
	}()
	if s.handoffs["h1"] == nil {
		t.Fatal("a failed send used up the handoff")
	}
	if _, _, err := s.Send(context.Background(), SendRequest{Provider: "codex", Text: "x", HandoffID: "missing"}); err == nil {
		t.Fatal("unknown handoff accepted")
	}
}

func TestCodexState(t *testing.T) {
	screen := []byte("x\x1b]7501;state=blocked:app=codex:kind=permission:id=startup/trust\x07 y \x1b]7501;state=idle:app=codex\x07")
	if got := codexState(screen); got != "idle" {
		t.Fatalf("got %q", got)
	}
	if got := codexState(screen[:60]); got != "blocked" {
		t.Fatalf("got %q", got)
	}
	if codexState([]byte("plain")) != "" {
		t.Fatal("state from nothing")
	}
}

func TestTrustQuestionIsRecognised(t *testing.T) {
	claude := []byte("\x1b[2J\x1b[1mTrust this folder?\x1b[0m C:\\x\r\n\x1b[36m❯\x1b[0m No, exit   Yes, I trust this folder\r\n enter to confirm")
	if !asksTrust(claude) {
		t.Fatal("Claude's question not seen")
	}
	if got := selected(claude); got != "No, exit" {
		t.Fatalf("selected %q", got)
	}
	moved := append(claude, []byte("\x1b[3;1H  No, exit\r\n\x1b[36m❯\x1b[0m Yes, I trust this folder")...)
	if got := selected(moved); !trustOption.MatchString(got) {
		t.Fatalf("selected after down %q", got)
	}
	codex := []byte("› Ask Codex\r\nTrust this folder?\r\n› 1. Trust and continue\r\n  2. Back\x1b]7501;state=blocked:app=codex:kind=permission:id=startup/trust\x07")
	if !asksTrust(codex) || !trustOption.MatchString(selected(codex)) {
		t.Fatalf("Codex question: %v %q", asksTrust(codex), selected(codex))
	}
	if asksTrust([]byte("hello \x1b]7501;state=idle:app=codex\x07")) {
		t.Fatal("idle screen taken for a question")
	}
}

// The real bytes Claude Code 2.1 draws for the question.
func TestClaudeTrustScreenAsDrawn(t *testing.T) {
	raw := []byte("\x1b[?25l\x1b[38;2;255;193;7m\r\n────\x1b[1m\x1b[3;2HTrust\x1b[1Cthis\x1b[1Cfolder?\x1b[m\x1b[1m\x1b[5;2HC:\\x\x1b[22m\x1b[7;2HFiles\x1b[1Chere\x1b[1Ccan\x1b[1Crun\x1b[1Ccode.\x1b[9;2H❯\x1b[1CNo,\x1b[1Cexit\x1b[m\x1b[10;4HYes,\x1b[1CI\x1b[1Ctrust\x1b[1Cthis\x1b[1Cfolder\x1b[12;2Henter\x1b[1Cto\x1b[1Cconfirm")
	if !asksTrust(raw) {
		t.Fatal("question not seen")
	}
	if got := selected(raw); got != "No, exit" {
		t.Fatalf("selected %q", got)
	}
	down := append(raw, []byte("\x1b[9;2H \x1b[1CNo,\x1b[1Cexit\x1b[10;2H❯\x1b[1CYes,\x1b[1CI\x1b[1Ctrust\x1b[1Cthis\x1b[1Cfolder")...)
	if got := selected(down); !trustOption.MatchString(got) {
		t.Fatalf("after down %q", got)
	}
}
