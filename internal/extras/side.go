package extras

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Side question limits.
const (
	MaxQuestion    = 8000
	SideTimeout    = 5 * time.Minute
	MaxSideRunning = 2
	maxSideOutput  = 1 << 20
)

// ErrSideBusy means too many side questions run already.
var ErrSideBusy = errors.New("too many side questions are running: wait for one to finish")

// ErrNoCLI means the provider's CLI is not on the PATH.
var ErrNoCLI = errors.New("is not installed or not on the PATH")

// Side answers questions about a session without touching it: the provider's
// CLI runs once, non-interactive, read-only, in the session's folder, with a
// summary of the conversation.
type Side struct {
	Sessions *Sessions
	// LookPath finds a CLI; tests replace it.
	LookPath func(string) (string, error)
	Timeout  time.Duration
	sem      chan struct{}
	once     sync.Once
}

func (s *Side) init() {
	s.once.Do(func() {
		s.sem = make(chan struct{}, MaxSideRunning)
		if s.LookPath == nil {
			s.LookPath = exec.LookPath
		}
		if s.Timeout == 0 {
			s.Timeout = SideTimeout
		}
	})
}

// SideArgs are the arguments each CLI runs with; the prompt goes on stdin.
func SideArgs(provider string) []string {
	if provider == "codex" {
		return []string{"exec", "--json", "--sandbox", "read-only", "--skip-git-repo-check", "--ephemeral", "--color", "never", "-"}
	}
	return []string{"-p", "--output-format", "stream-json", "--verbose", "--include-partial-messages",
		"--tools", "Read,Grep,Glob", "--permission-mode", "dontAsk", "--no-session-persistence", "--strict-mcp-config"}
}

var roleName = map[string]string{"user": "Utente", "assistant": "Agente"}

// SidePrompt is what the CLI is asked.
func SidePrompt(provider, cwd string, lines []Line, question string) string {
	var b strings.Builder
	agent := map[string]string{"claude": "Claude", "codex": "Codex"}[provider]
	fmt.Fprintf(&b, "Rispondi a una domanda a lato su una sessione di lavoro di %s nella cartella %s.\n", agent, cwd)
	b.WriteString("La sessione continua per conto suo: tu non la interrompi e non scrivi in essa. Non modificare file e non eseguire comandi che cambiano qualcosa; se serve, leggi i file del progetto. ")
	b.WriteString("Rispondi in modo breve e preciso, in Markdown, nella lingua della domanda.\n\n")
	if len(lines) > 0 {
		b.WriteString("## Ultimi messaggi della sessione\n\n")
		for _, l := range lines {
			fmt.Fprintf(&b, "[%s]\n%s\n\n", roleName[l.Role], l.Text)
		}
	} else {
		b.WriteString("(La sessione non ha ancora messaggi leggibili.)\n\n")
	}
	b.WriteString("## Domanda\n\n")
	b.WriteString(question)
	b.WriteString("\n")
	return b.String()
}

// sideEnv is GodCLI's environment without what would make the CLI think it
// runs inside another session or report to GodCLI's hooks.
func sideEnv() []string {
	var out []string
	for _, kv := range os.Environ() {
		name := strings.ToUpper(strings.SplitN(kv, "=", 2)[0])
		if name == "CLAUDECODE" || strings.HasPrefix(name, "GODCLI_HOOK") || name == "GODCLI_TERMINAL_ID" || name == "CLAUDE_CODE_ENTRYPOINT" {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// Ask runs the question and calls emit with each piece of the answer as it
// comes. It returns the whole answer.
func (s *Side) Ask(ctx context.Context, provider, sessionID, question string, emit func(string)) (string, error) {
	s.init()
	question = strings.TrimSpace(question)
	if question == "" {
		return "", ErrEmpty
	}
	if len(question) > MaxQuestion {
		return "", ErrTooLong
	}
	if !ValidSession(provider, sessionID) {
		return "", ErrNoSession
	}
	cwd, err := s.Sessions.Folder(ctx, provider, sessionID)
	if err != nil {
		return "", err
	}
	select {
	case s.sem <- struct{}{}:
		defer func() { <-s.sem }()
	default:
		return "", ErrSideBusy
	}
	path, err := s.LookPath(provider)
	if err != nil {
		return "", fmt.Errorf("%s %w", map[string]string{"claude": "Claude Code", "codex": "Codex"}[provider], ErrNoCLI)
	}
	lines := s.Sessions.Recent(ctx, provider, sessionID, 30, 3000, 40000)
	prompt := SidePrompt(provider, cwd, lines, question)

	ctx, cancel := context.WithTimeout(ctx, s.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, SideArgs(provider)...)
	hideWindow(cmd)
	cmd.Cancel = func() error { return killTree(cmd) }
	cmd.WaitDelay = 3 * time.Second
	cmd.Dir = cwd
	cmd.Env = sideEnv()
	cmd.Stdin = strings.NewReader(prompt)
	var stderr limitedBuffer
	stderr.max = 8 << 10
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("the CLI did not start: %v", err)
	}
	p := &sideParser{provider: provider, emit: emit}
	sc := bufio.NewScanner(io.LimitReader(out, maxSideOutput*4))
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		p.line(sc.Bytes())
		if p.size > maxSideOutput {
			break
		}
	}
	_, _ = io.Copy(io.Discard, out)
	werr := cmd.Wait()
	answer := p.text.String()
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		return answer, errors.New("the side question took too long and was stopped")
	case ctx.Err() != nil:
		return answer, ctx.Err()
	case p.err != "":
		return answer, errors.New(Cut(p.err, 500))
	case werr != nil && answer == "":
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = werr.Error()
		}
		return "", errors.New(Cut(lastLines(msg, 6), 500))
	}
	return answer, nil
}

func lastLines(s string, n int) string {
	l := strings.Split(s, "\n")
	if len(l) > n {
		l = l[len(l)-n:]
	}
	return strings.Join(l, "\n")
}

type limitedBuffer struct {
	bytes.Buffer
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.Len(); room > 0 {
		if len(p) > room {
			b.Buffer.Write(p[:room])
		} else {
			b.Buffer.Write(p)
		}
	}
	return len(p), nil
}

// sideParser reads the CLI's JSON lines and keeps the answer's text.
type sideParser struct {
	provider string
	emit     func(string)
	text     strings.Builder
	size     int
	deltas   bool
	err      string
}

func (p *sideParser) add(s string) {
	if s == "" {
		return
	}
	p.text.WriteString(s)
	p.size += len(s)
	if p.emit != nil {
		p.emit(s)
	}
}

func (p *sideParser) line(raw []byte) {
	var e map[string]any
	if json.Unmarshal(raw, &e) != nil {
		return
	}
	str := func(m map[string]any, k string) string { s, _ := m[k].(string); return s }
	obj := func(m map[string]any, k string) map[string]any { o, _ := m[k].(map[string]any); return o }
	if p.provider == "codex" {
		switch str(e, "type") {
		case "item.completed":
			item := obj(e, "item")
			if str(item, "type") == "agent_message" {
				if p.text.Len() > 0 {
					p.add("\n\n")
				}
				p.add(str(item, "text"))
			}
		case "error":
			p.err = str(e, "message")
		case "turn.failed":
			p.err = str(obj(e, "error"), "message")
		default:
			// Older Codex: {"msg": {"type": "agent_message", "message": "..."}}
			if msg := obj(e, "msg"); str(msg, "type") == "agent_message" {
				p.add(str(msg, "message"))
			}
		}
		return
	}
	switch str(e, "type") {
	case "stream_event":
		ev := obj(e, "event")
		if str(ev, "type") == "content_block_delta" {
			d := obj(ev, "delta")
			if str(d, "type") == "text_delta" {
				p.deltas = true
				p.add(str(d, "text"))
			}
		}
	case "assistant":
		if p.deltas {
			return
		}
		content, _ := obj(e, "message")["content"].([]any)
		for _, c := range content {
			if m, ok := c.(map[string]any); ok && str(m, "type") == "text" {
				p.add(str(m, "text"))
			}
		}
	case "result":
		if isErr, _ := e["is_error"].(bool); isErr {
			p.err = str(e, "result")
			if p.err == "" {
				p.err = "the CLI reported an error"
			}
			return
		}
		if p.text.Len() == 0 {
			p.add(str(e, "result"))
		}
	}
}
