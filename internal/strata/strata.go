// Package strata makes Strata's own agent (the DeepSeek Harness of Strata Desktop, on the
// local Strata server) a GodCLI chat agent. Each turn runs `dsh headless --json`, resuming
// the Harness session; GodCLI turns the run events into chat messages and keeps them as a
// mirror transcript, like Cursor's and OpenCode's.
package strata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/gitcli"
	"github.com/giorgiomanieri/godcli/internal/localagent"
	"github.com/giorgiomanieri/godcli/internal/transcript"
)

// Name is the provider name.
const Name = "strata"

// MaxTurn bounds one turn.
var MaxTurn = 4 * time.Hour

// Provider runs Strata turns and keeps their transcripts.
type Provider struct {
	cat *catalog.Catalog
	mu  sync.Mutex // one writer per transcript
}

// New returns the provider; cat gives where mirrors live and indexes them.
func New(cat *catalog.Catalog) *Provider { return &Provider{cat: cat} }

// log is where GodCLI keeps a session's messages (the mirror is rewritten from it).
func (p *Provider) log(id string) string {
	m := p.cat.MirrorPath(Name, id)
	if m == "" {
		return ""
	}
	return strings.TrimSuffix(m, ".jsonl") + ".msgs"
}

func (p *Provider) load(id string) []transcript.Message {
	path := p.log(id)
	if path == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []transcript.Message
	for _, line := range strings.Split(string(raw), "\n") {
		var m transcript.Message
		if json.Unmarshal([]byte(line), &m) == nil && m.ID != "" {
			out = append(out, m)
		}
	}
	return out
}

// save writes the messages and the mirror, and indexes it.
func (p *Provider) save(ctx context.Context, id, cwd, model string, msgs []transcript.Message) {
	p.mu.Lock()
	defer p.mu.Unlock()
	path, target := p.log(id), p.cat.MirrorPath(Name, id)
	if path == "" || target == "" || len(msgs) == 0 {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	var b strings.Builder
	for _, m := range msgs {
		line, _ := json.Marshal(m)
		b.Write(line)
		b.WriteByte('\n')
	}
	_ = os.WriteFile(path, []byte(b.String()), 0o644)
	title := "Strata"
	for _, m := range msgs {
		if m.Kind == transcript.KindText && m.Role == "user" {
			title = strings.TrimSpace(m.Content)
			break
		}
	}
	if r := []rune(title); len(r) > 80 {
		title = string(r[:80]) + "…"
	}
	h := transcript.MirrorHeader{Provider: transcript.ProviderStrata, SessionID: id, Cwd: cwd, Title: title, Model: model,
		FirstTimestamp: msgs[0].Timestamp, LastTimestamp: msgs[len(msgs)-1].Timestamp}
	if wrote, err := transcript.WriteMirror(target, h, msgs); err == nil && wrote {
		_ = p.cat.IndexFile(ctx, target)
	}
}

// RunTurn sends t.Text to the session (a new one when t.SessionID is empty).
func (p *Provider) RunTurn(ctx context.Context, t chat.Turn, ev chat.TurnEvents) error {
	// A model picked in the composer is a saved configuration: the server loads it first.
	if t.Model != "" {
		ev.Activity("Caricamento del modello")
		if err := EnsureProfile(ctx, t.Model, 15*time.Minute); err != nil {
			return fmt.Errorf("Strata: %w", err)
		}
		ev.Activity("")
	}
	h, err := localagent.Prepare(ctx, true, nil)
	if err != nil {
		return err
	}
	defer h.Close()
	ctx, cancel := context.WithTimeout(ctx, MaxTurn)
	defer cancel()
	args := append([]string{}, h.Args...)
	args = append(args, "--json")
	if t.SessionID != "" {
		args = append(args, "--session-id", t.SessionID)
	}
	args = append(args, "-")
	cmd := exec.CommandContext(ctx, h.Node, args...)
	gitcli.HideWindow(cmd)
	cmd.Dir, cmd.Env = t.Cwd, h.Env
	cmd.Stdin = strings.NewReader(t.Text)
	var stderr tail
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("Strata does not start: %w", err)
	}

	id := t.SessionID
	var msgs []transcript.Message
	if id != "" {
		msgs = p.load(id)
	}
	seq := len(msgs)
	now := func() string { return time.Now().UTC().Format(time.RFC3339Nano) }
	add := func(m transcript.Message) {
		seq++
		m.ID = id + ":" + strconv.Itoa(seq)
		m.Timestamp = now()
		m.SessionID, m.Provider = id, transcript.ProviderStrata
		msgs = append(msgs, m)
	}
	user := transcript.Message{Kind: transcript.KindText, Role: "user", Content: t.Text}
	if id != "" {
		add(user)
	}
	failed := ""
	localagent.ReadEvents(out, func(e localagent.Event) {
		switch e.Type {
		case "session":
			if id == "" && e.SessionID != "" {
				id = e.SessionID
				add(user)
				// The prompt is on disk before the session is announced: the chat
				// loads it then, and later polls only send what came after it.
				p.save(ctx, id, t.Cwd, h.Model, msgs)
				ev.Started(id)
				return
			}
		case "thinking":
			add(transcript.Message{Kind: transcript.KindThinking, Content: e.Text})
		case "tool_call":
			ev.Activity(e.Tool)
			add(transcript.Message{Kind: transcript.KindToolUse, ToolName: e.Tool, ToolID: e.CallID, ToolInput: e.Input})
		case "tool_result":
			add(transcript.Message{Kind: transcript.KindToolResult, ToolID: e.CallID,
				ToolResult: &transcript.ToolResult{Content: localagent.ResultText(e.Result), IsError: e.Status != "" && e.Status != "completed"}})
		case "text":
			ev.Text(e.Text)
			add(transcript.Message{Kind: transcript.KindText, Role: "assistant", Content: e.Text, Model: h.Model})
		case "error":
			failed = e.Text
		default:
			return
		}
		if id != "" {
			p.save(ctx, id, t.Cwd, h.Model, msgs)
		}
	})
	err = cmd.Wait()
	if id != "" {
		p.save(context.Background(), id, t.Cwd, h.Model, msgs)
	}
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return nil
		}
		msg := failed
		if msg == "" {
			msg = stderr.last()
		}
		return fmt.Errorf("Strata: %s", msg)
	}
	if id == "" {
		return errors.New("Strata did not start a session")
	}
	return nil
}

// tail keeps the end of what a process writes on stderr.
type tail struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tail) Write(b []byte) (int, error) {
	t.mu.Lock()
	t.buf = append(t.buf, b...)
	if len(t.buf) > 8192 {
		t.buf = t.buf[len(t.buf)-8192:]
	}
	t.mu.Unlock()
	return len(b), nil
}

func (t *tail) last() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	lines := strings.Split(strings.TrimSpace(string(t.buf)), "\n")
	if len(lines) > 3 {
		lines = lines[len(lines)-3:]
	}
	return strings.Join(lines, " ")
}
