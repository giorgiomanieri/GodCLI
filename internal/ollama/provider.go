package ollama

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/localagent"
	"github.com/giorgiomanieri/godcli/internal/transcript"
)

// Provider runs Ollama chat turns with GodCLI's agent loop and keeps their transcripts:
// the chat messages as a mirror (like Strata's), the model's own history beside it.
type Provider struct {
	cat *catalog.Catalog
	mu  sync.Mutex
}

// New returns the provider.
func New(cat *catalog.Catalog) *Provider { return &Provider{cat: cat} }

// MaxTurn bounds one turn.
var MaxTurn = 4 * time.Hour

func (p *Provider) base(id string) string {
	m := p.cat.MirrorPath(Name, id)
	if m == "" {
		return ""
	}
	return strings.TrimSuffix(m, ".jsonl")
}

func readLines[T any](path string, ok func(T) bool) []T {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []T
	for _, line := range strings.Split(string(raw), "\n") {
		var v T
		if json.Unmarshal([]byte(line), &v) == nil && ok(v) {
			out = append(out, v)
		}
	}
	return out
}

func writeLines[T any](path string, items []T) {
	var b strings.Builder
	for _, it := range items {
		line, _ := json.Marshal(it)
		b.Write(line)
		b.WriteByte('\n')
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	_ = os.WriteFile(path, []byte(b.String()), 0o644)
}

// save writes the chat messages, the model's history and the mirror, and indexes it.
func (p *Provider) save(ctx context.Context, id, cwd, model string, msgs []transcript.Message, history []Message) {
	p.mu.Lock()
	defer p.mu.Unlock()
	base, target := p.base(id), p.cat.MirrorPath(Name, id)
	if base == "" || len(msgs) == 0 {
		return
	}
	writeLines(base+".msgs", msgs)
	if history != nil {
		writeLines(base+".history", history)
	}
	title := "Ollama"
	for _, m := range msgs {
		if m.Kind == transcript.KindText && m.Role == "user" {
			title = strings.TrimSpace(m.Content)
			break
		}
	}
	if r := []rune(title); len(r) > 80 {
		title = string(r[:80]) + "…"
	}
	h := transcript.MirrorHeader{Provider: transcript.ProviderOllama, SessionID: id, Cwd: cwd, Title: title, Model: model,
		FirstTimestamp: msgs[0].Timestamp, LastTimestamp: msgs[len(msgs)-1].Timestamp}
	if wrote, err := transcript.WriteMirror(target, h, msgs); err == nil && wrote {
		_ = p.cat.IndexFile(ctx, target)
	}
}

// DefaultModel is the model a turn uses when none was picked: the first downloaded one that
// takes tools.
func DefaultModel(ctx context.Context) (string, error) {
	ms, err := Models(ctx)
	if err != nil {
		return "", err
	}
	for _, m := range ms {
		if info, err := Show(ctx, m.Name); err == nil && info.Tools {
			return m.Name, nil
		}
	}
	if len(ms) > 0 {
		return ms[0].Name, nil
	}
	return "", errors.New("no Ollama model is downloaded: download one in Settings, Agents, Ollama")
}

// RunTurn sends t.Text to the session (a new one when t.SessionID is empty).
func (p *Provider) RunTurn(ctx context.Context, t chat.Turn, ev chat.TurnEvents) error {
	ctx, cancel := context.WithTimeout(ctx, MaxTurn)
	defer cancel()
	if err := Start(ctx); err != nil {
		return err
	}
	id := t.SessionID
	var msgs []transcript.Message
	var history []Message
	if id != "" {
		base := p.base(id)
		msgs = readLines(base+".msgs", func(m transcript.Message) bool { return m.ID != "" })
		history = readLines(base+".history", func(m Message) bool { return m.Role != "" })
	} else {
		id = "ollama-" + transcript.NewUUID()
	}
	model := t.Model
	if model == "" {
		// The model the session used last.
		for i := len(msgs) - 1; i >= 0 && model == ""; i-- {
			model = msgs[i].Model
		}
	}
	if model == "" {
		var err error
		if model, err = DefaultModel(ctx); err != nil {
			return err
		}
	}
	seq := len(msgs)
	add := func(m transcript.Message) {
		seq++
		m.ID = id + ":" + strconv.Itoa(seq)
		m.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
		m.SessionID, m.Provider = id, transcript.ProviderOllama
		msgs = append(msgs, m)
	}
	add(transcript.Message{Kind: transcript.KindText, Role: "user", Content: t.Text})
	// The prompt is on disk before the session is announced (see Strata).
	p.save(ctx, id, t.Cwd, model, msgs, nil)
	if t.SessionID == "" {
		ev.Started(id)
	}
	ev.Activity("")
	_, hist, err := Run(ctx, Options{Dir: t.Cwd, Model: model, Write: true, History: history, Task: t.Text,
		Emit: func(e localagent.Event) {
			switch e.Type {
			case "thinking":
				add(transcript.Message{Kind: transcript.KindThinking, Content: e.Text})
			case "tool_call":
				ev.Activity(e.Tool)
				add(transcript.Message{Kind: transcript.KindToolUse, ToolName: e.Tool, ToolID: e.CallID, ToolInput: e.Input})
			case "tool_result":
				add(transcript.Message{Kind: transcript.KindToolResult, ToolID: e.CallID,
					ToolResult: &transcript.ToolResult{Content: localagent.ResultText(e.Result), IsError: e.Status != "completed"}})
			case "text":
				if e.Text == "" {
					return
				}
				ev.Text(e.Text)
				add(transcript.Message{Kind: transcript.KindText, Role: "assistant", Content: e.Text, Model: model})
			default:
				return
			}
			p.save(ctx, id, t.Cwd, model, msgs, nil)
		}})
	p.save(context.Background(), id, t.Cwd, model, msgs, hist)
	if err != nil && !errors.Is(ctx.Err(), context.Canceled) {
		return err
	}
	return nil
}
