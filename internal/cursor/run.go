package cursor

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/procutil"
)

// ErrNotInstalled means cursor-agent is not on the PATH.
var ErrNotInstalled = errors.New("Cursor Agent non è installato: https://cursor.com/cli")

// MaxTurn bounds one turn.
var MaxTurn = 4 * time.Hour

var trustPrompt = regexp.MustCompile(`(?i)workspace trust required|do you trust the contents of this directory|working with untrusted contents|pass --trust,\s*--yolo,\s*or -f`)

var ansi = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]|\x1b\\][^\x07\x1b]*(\x07|\x1b\\\\)")

// RunTurn runs one "cursor-agent -p" turn (chat.TurnProvider). When Cursor asks
// to trust the folder, the turn is run once more with --trust: the user chose the
// folder in GodCLI.
func (p *Provider) RunTurn(ctx context.Context, t chat.Turn, ev chat.TurnEvents) error {
	bin, err := p.lookPath(Binary)
	if err != nil {
		return ErrNotInstalled
	}
	ctx, cancel := context.WithTimeout(ctx, MaxTurn)
	defer cancel()
	sawTrust, err := p.runOnce(ctx, bin, t, ev, false)
	if err != nil && sawTrust && ctx.Err() == nil {
		_, err = p.runOnce(ctx, bin, t, ev, true)
	}
	return err
}

// Args are the cursor-agent arguments of a turn.
func Args(t chat.Turn, trust bool, shim bool) []string {
	var args []string
	if t.SessionID != "" {
		args = append(args, "--resume="+t.SessionID)
	}
	prompt := t.Text
	if shim {
		prompt = procutil.FlattenForShim(prompt)
	}
	args = append(args, "-p", prompt)
	if t.Model != "" && t.Model != "auto" {
		args = append(args, "--model", t.Model)
	}
	args = append(args, "--output-format", "stream-json")
	if trust {
		args = append(args, "--trust")
	}
	return args
}

type streamEvent struct {
	Type      string `json:"type"`
	Subtype   string `json:"subtype"`
	SessionID string `json:"session_id"`
	Result    string `json:"result"`
	IsError   bool   `json:"is_error"`
	Message   struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"message"`
	ToolCall map[string]json.RawMessage `json:"tool_call"`
}

func (p *Provider) runOnce(ctx context.Context, bin string, t chat.Turn, ev chat.TurnEvents, trust bool) (bool, error) {
	if ctx.Err() != nil {
		return false, nil
	}
	cmd := procutil.Command(ctx, bin, Args(t, trust, runtime.GOOS == "windows" && procutil.IsShim(bin))...)
	cmd.Dir = t.Cwd
	cmd.Stdin = nil
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return false, err
	}
	var stderr tailBuffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return false, fmt.Errorf("Cursor non parte: %w", err)
	}
	var (
		mu       sync.Mutex
		id       = t.SessionID
		sawTrust bool
		failed   string
	)
	if id != "" {
		ev.Started(id)
	}
	stopSync := make(chan struct{})
	syncDone := make(chan struct{})
	go func() {
		defer close(syncDone)
		tick := time.NewTicker(1500 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stopSync:
				return
			case <-tick.C:
				mu.Lock()
				cur := id
				mu.Unlock()
				if cur != "" {
					p.SyncOne(context.Background(), cur, t.Cwd)
				}
			}
		}
	}()
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 256<<10), 32<<20)
	var text strings.Builder
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var e streamEvent
		if line[0] != '{' || json.Unmarshal(line, &e) != nil {
			if trustPrompt.Match(line) {
				sawTrust = true
			}
			continue
		}
		switch e.Type {
		case "system":
			if e.Subtype == "init" && e.SessionID != "" && validID(e.SessionID) {
				mu.Lock()
				isNew := id == ""
				if isNew {
					id = e.SessionID
				}
				mu.Unlock()
				if isNew {
					p.record(e.SessionID, t.Cwd)
					ev.Started(e.SessionID)
				}
			}
		case "assistant":
			text.Reset()
			for _, c := range e.Message.Content {
				if c.Type == "text" || c.Type == "" {
					text.WriteString(c.Text)
				}
			}
			if text.Len() > 0 {
				ev.Text(text.String())
			}
			ev.Activity("")
		case "tool_call":
			if e.Subtype == "started" {
				ev.Activity(toolName(e.ToolCall))
			}
		case "result":
			if e.Result != "" {
				ev.Text(e.Result)
			}
			if e.IsError || (e.Subtype != "" && e.Subtype != "success") {
				failed = firstOf(e.Result, e.Subtype)
			}
		}
	}
	err = cmd.Wait()
	close(stopSync)
	<-syncDone
	mu.Lock()
	cur := id
	mu.Unlock()
	if cur != "" {
		p.SyncOne(context.Background(), cur, t.Cwd)
	}
	if trustPrompt.MatchString(stderr.String()) {
		sawTrust = true
	}
	if ctx.Err() != nil {
		return sawTrust, nil // stopped by the user (or too long)
	}
	if failed != "" {
		return sawTrust, fmt.Errorf("Cursor: %s", failed)
	}
	if err != nil {
		msg := strings.TrimSpace(ansi.ReplaceAllString(stderr.String(), ""))
		if msg == "" {
			msg = err.Error()
		}
		return sawTrust, fmt.Errorf("Cursor: %s", msg)
	}
	return sawTrust, nil
}

// toolName is the tool of a tool_call event: its only key, "shellToolCall" -> "shell".
func toolName(call map[string]json.RawMessage) string {
	for k := range call {
		return strings.TrimSuffix(k, "ToolCall")
	}
	return ""
}

// tailBuffer keeps the last 8 KB written to it.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if len(b.buf) > 8<<10 {
		b.buf = b.buf[len(b.buf)-8<<10:]
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}

var _ io.Writer = (*tailBuffer)(nil)
