package extras

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/giorgiomanieri/godcli/internal/transcript"
)

// fakeCLI acts as claude or codex: it reads the prompt on stdin and answers
// in the CLI's JSON lines.
func fakeCLI(mode string) {
	prompt, _ := io.ReadAll(os.Stdin)
	wd, _ := os.Getwd()
	args := strings.Join(os.Args[1:], " ")
	switch mode {
	case "claude":
		if !strings.Contains(args, "--tools Read,Grep,Glob") || !strings.Contains(args, "--no-session-persistence") {
			fmt.Println(`{"type":"result","is_error":true,"result":"not read-only"}`)
			return
		}
		fmt.Println(`{"type":"system","subtype":"init"}`)
		fmt.Println(`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"Ciao "}}}`)
		ok := strings.Contains(string(prompt), "## Domanda") && strings.Contains(string(prompt), "contesto precedente")
		fmt.Printf("{\"type\":\"stream_event\",\"event\":{\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"%v %v\"}}}\n", ok, strings.Contains(wd, "side-project"))
		fmt.Println(`{"type":"assistant","message":{"content":[{"type":"text","text":"Ciao duplicate"}]}}`)
		fmt.Println(`{"type":"result","is_error":false,"result":"Ciao full"}`)
	case "codex":
		if !strings.Contains(args, "--sandbox read-only") || !strings.Contains(args, "--ephemeral") {
			fmt.Println(`{"type":"error","message":"not read-only"}`)
			return
		}
		fmt.Println(`{"type":"thread.started"}`)
		fmt.Println(`{"type":"item.completed","item":{"type":"reasoning","text":"hidden"}}`)
		fmt.Println(`{"type":"item.completed","item":{"type":"agent_message","text":"Risposta codex"}}`)
	case "fail":
		fmt.Fprintln(os.Stderr, "boom: not logged in")
		os.Exit(3)
	case "slow":
		time.Sleep(10 * time.Second)
	}
}

func newSide(t *testing.T, mode string) (*Side, string) {
	t.Helper()
	db := openDB(t)
	cwd := t.TempDir() + string(os.PathSeparator) + "side-project"
	os.MkdirAll(cwd, 0o755)
	addSession(t, db, "claude", "s1", cwd)
	addSession(t, db, "codex", "c1", cwd)
	addSession(t, db, "claude", "gone", cwd+"-missing")
	exe, _ := os.Executable()
	t.Setenv("GODCLI_FAKE_CLI", mode)
	tr := &fakeTranscripts{msgs: []transcript.Message{text("user", "contesto precedente"), text("assistant", "ok")}}
	return &Side{Sessions: &Sessions{DB: db, Transcripts: tr}, LookPath: func(string) (string, error) { return exe, nil }}, cwd
}

func TestSideClaudeStreamsReadOnly(t *testing.T) {
	s, _ := newSide(t, "claude")
	var pieces []string
	answer, err := s.Ask(context.Background(), "claude", "s1", "Cosa sta facendo?", func(p string) { pieces = append(pieces, p) })
	if err != nil {
		t.Fatal(err)
	}
	if answer != "Ciao true true" || len(pieces) != 2 {
		t.Fatalf("answer %q pieces %q", answer, pieces)
	}
}

func TestSideCodex(t *testing.T) {
	s, _ := newSide(t, "codex")
	answer, err := s.Ask(context.Background(), "codex", "c1", "domanda", nil)
	if err != nil || answer != "Risposta codex" {
		t.Fatalf("%q %v", answer, err)
	}
}

func TestSideFailuresAndRefusals(t *testing.T) {
	s, _ := newSide(t, "fail")
	if _, err := s.Ask(context.Background(), "claude", "s1", "x", nil); err == nil || !strings.Contains(err.Error(), "not logged in") {
		t.Fatalf("failure: %v", err)
	}
	cases := []struct{ provider, id, q string }{
		{"claude", "s1", "  "},
		{"claude", "s1", strings.Repeat("x", MaxQuestion+1)},
		{"claude", "../s1", "x"},
		{"gemini", "s1", "x"},
		{"claude", "unknown", "x"},
		{"claude", "gone", "x"},
	}
	for _, c := range cases {
		if _, err := s.Ask(context.Background(), c.provider, c.id, c.q, nil); err == nil {
			t.Fatalf("%+v accepted", c)
		}
	}
	s.LookPath = func(string) (string, error) { return "", os.ErrNotExist }
	if _, err := s.Ask(context.Background(), "claude", "s1", "x", nil); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Fatalf("no CLI: %v", err)
	}
}

func TestSideTimeoutAndLimit(t *testing.T) {
	s, _ := newSide(t, "slow")
	s.Timeout = 300 * time.Millisecond
	start := time.Now()
	if _, err := s.Ask(context.Background(), "claude", "s1", "x", nil); err == nil || !strings.Contains(err.Error(), "too long") {
		t.Fatalf("timeout: %v", err)
	}
	if time.Since(start) > 8*time.Second {
		t.Fatal("the process was not stopped")
	}
	s.init()
	for i := 0; i < MaxSideRunning; i++ {
		s.sem <- struct{}{}
	}
	if _, err := s.Ask(context.Background(), "claude", "s1", "x", nil); err != ErrSideBusy {
		t.Fatalf("limit: %v", err)
	}
}

func TestSideParser(t *testing.T) {
	p := &sideParser{provider: "claude"}
	p.line([]byte(`{"type":"assistant","message":{"content":[{"type":"text","text":"solo assistant"}]}}`))
	p.line([]byte(`{"type":"result","result":"ignored"}`))
	if p.text.String() != "solo assistant" {
		t.Fatalf("assistant only: %q", p.text.String())
	}
	p = &sideParser{provider: "claude"}
	p.line([]byte(`{"type":"result","is_error":true,"result":"rate limited"}`))
	if p.err != "rate limited" {
		t.Fatalf("error: %q", p.err)
	}
	p = &sideParser{provider: "codex"}
	p.line([]byte(`{"type":"turn.failed","error":{"message":"quota"}}`))
	p.line([]byte(`{"msg":{"type":"agent_message","message":"old format"}}`))
	p.line([]byte(`garbage`))
	if p.err != "quota" || p.text.String() != "old format" {
		t.Fatalf("codex: %q %q", p.err, p.text.String())
	}
	if !strings.Contains(SidePrompt("claude", "C:\\p", nil, "q"), "non ha ancora messaggi") {
		t.Fatal("prompt without context")
	}
}
