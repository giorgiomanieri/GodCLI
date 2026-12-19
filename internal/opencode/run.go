package opencode

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/procutil"
)

// ErrNotInstalled means opencode is not on the PATH.
var ErrNotInstalled = errors.New("OpenCode non è installato: https://opencode.ai")

// Timeouts of a turn.
var (
	StartTimeout = 60 * time.Second
	MaxTurn      = 4 * time.Hour
)

var listening = regexp.MustCompile(`opencode server listening.*?on (https?://\S+)`)

// event is one server-sent event of OpenCode's /event stream.
type event struct {
	Type       string          `json:"type"`
	Properties json.RawMessage `json:"properties"`
}

// RunTurn starts "opencode serve" on a free loopback port with a random
// password, sends the message and follows the session's events until it is idle
// (chat.TurnProvider). Stopping aborts the session, then ends the server.
func (p *Provider) RunTurn(ctx context.Context, t chat.Turn, ev chat.TurnEvents) error {
	bin, err := p.lookPath(Binary)
	if err != nil {
		return ErrNotInstalled
	}
	ctx, cancel := context.WithTimeout(ctx, MaxTurn)
	defer cancel()
	port, err := freePort()
	if err != nil {
		return err
	}
	secret := make([]byte, 24)
	_, _ = rand.Read(secret)
	password := base64.RawURLEncoding.EncodeToString(secret)
	// The server lives past ctx: a stop first asks it to abort the session.
	procCtx, stopProc := context.WithCancel(context.Background())
	defer stopProc()
	cmd := procutil.Command(procCtx, bin, "serve", "--hostname=127.0.0.1", "--port="+strconv.Itoa(port))
	cmd.Dir = t.Cwd
	cmd.Env = append(os.Environ(), "OPENCODE_SERVER_USERNAME=opencode", "OPENCODE_SERVER_PASSWORD="+password)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr tail
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("OpenCode non parte: %w", err)
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	defer func() {
		_ = procutil.KillTree(cmd)
		select {
		case <-exited:
		case <-time.After(10 * time.Second):
		}
	}()

	base, err := waitListening(ctx, stdout, exited, port)
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return fmt.Errorf("OpenCode: %s", lastLines(msg, 3))
		}
		return err
	}
	c := &client{base: base, password: password, dir: t.Cwd, http: &http.Client{}}

	events, err := c.subscribe(ctx)
	if err != nil {
		return err
	}
	if err := waitConnected(ctx, events); err != nil {
		return err
	}
	id := t.SessionID
	if id == "" {
		var created struct {
			ID string `json:"id"`
		}
		if err := c.call(ctx, http.MethodPost, "/session", map[string]any{}, &created); err != nil {
			return err
		}
		if !validID(created.ID) {
			return errors.New("OpenCode did not create a session")
		}
		id = created.ID
		p.record(id, t.Cwd)
	}
	ev.Started(id)
	body := map[string]any{"parts": []any{map[string]string{"type": "text", "text": t.Text}}}
	if prov, model, ok := strings.Cut(t.Model, "/"); ok && prov != "" && model != "" {
		body["model"] = map[string]string{"providerID": prov, "modelID": model}
	}
	if t.Effort != "" && t.Effort != "default" {
		body["variant"] = t.Effort
	}
	if err := c.call(ctx, http.MethodPost, "/session/"+url.PathEscape(id)+"/prompt_async", body, nil); err != nil {
		return err
	}
	return p.follow(ctx, c, id, t.Cwd, events, exited, ev)
}

// follow handles the events of a turn until the session is idle again.
func (p *Provider) follow(ctx context.Context, c *client, id, cwd string, events <-chan event, exited <-chan struct{}, ev chat.TurnEvents) error {
	var (
		sawBusy  bool
		turnErr  error
		userMsgs = map[string]bool{}
		asks     = map[string]context.CancelFunc{}
		asksMu   sync.Mutex
		dirty    bool
	)
	defer func() {
		asksMu.Lock()
		for _, cancel := range asks {
			cancel()
		}
		asksMu.Unlock()
		p.SyncOne(context.Background(), id)
	}()
	tick := time.NewTicker(1500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			// Stopped: OpenCode aborts the session, then the server ends.
			actx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = c.call(actx, http.MethodPost, "/session/"+url.PathEscape(id)+"/abort", map[string]any{}, nil)
			cancel()
			return nil
		case <-exited:
			return errors.New("OpenCode si è chiuso durante il turno")
		case <-tick.C:
			if dirty {
				dirty = false
				p.SyncOne(context.Background(), id)
			}
		case e, ok := <-events:
			if !ok {
				if ctx.Err() != nil {
					continue
				}
				return errors.New("OpenCode ha chiuso il flusso degli eventi")
			}
			switch e.Type {
			case "message.updated":
				var pr struct {
					Info struct {
						ID, Role, SessionID string
					} `json:"info"`
				}
				if json.Unmarshal(e.Properties, &pr) == nil && pr.Info.Role == "user" {
					userMsgs[pr.Info.ID] = true
				}
				dirty = true
			case "message.part.updated":
				var pr struct {
					Part struct {
						SessionID string `json:"sessionID"`
						MessageID string `json:"messageID"`
						Type      string `json:"type"`
						Text      string `json:"text"`
						Tool      string `json:"tool"`
						State     struct {
							Status string `json:"status"`
						} `json:"state"`
					} `json:"part"`
				}
				if json.Unmarshal(e.Properties, &pr) != nil || pr.Part.SessionID != id {
					continue
				}
				dirty = true
				switch pr.Part.Type {
				case "tool":
					if pr.Part.State.Status == "pending" || pr.Part.State.Status == "running" {
						ev.Activity(pr.Part.Tool)
					}
				case "text":
					if !userMsgs[pr.Part.MessageID] && strings.TrimSpace(pr.Part.Text) != "" {
						ev.Text(unwrapLiteral(pr.Part.Text))
						ev.Activity("")
					}
				}
			case "permission.asked":
				var pr struct {
					ID         string          `json:"id"`
					SessionID  string          `json:"sessionID"`
					Permission string          `json:"permission"`
					Patterns   []string        `json:"patterns"`
					Always     []string        `json:"always"`
					Metadata   json.RawMessage `json:"metadata"`
				}
				if json.Unmarshal(e.Properties, &pr) != nil || pr.SessionID != id || pr.ID == "" {
					continue
				}
				actx, cancel := context.WithCancel(ctx)
				asksMu.Lock()
				asks[pr.ID] = cancel
				asksMu.Unlock()
				go func() {
					defer cancel()
					input, _ := json.Marshal(map[string]any{"permission": pr.Permission, "patterns": pr.Patterns, "metadata": pr.Metadata})
					req := chat.PermissionRequest{ToolName: pr.Permission, Input: input}
					d := ev.Permission(actx, req)
					if actx.Err() != nil {
						return // answered in OpenCode, or the turn ended
					}
					reply, body := Reply(d)
					rctx, rcancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer rcancel()
					_ = c.call(rctx, http.MethodPost, "/permission/"+url.PathEscape(pr.ID)+"/reply", map[string]any{"reply": reply, "message": body}, nil)
				}()
			case "permission.replied":
				var pr struct {
					RequestID string `json:"requestID"`
				}
				if json.Unmarshal(e.Properties, &pr) == nil {
					asksMu.Lock()
					if cancel := asks[pr.RequestID]; cancel != nil {
						cancel()
						delete(asks, pr.RequestID)
					}
					asksMu.Unlock()
				}
			case "question.asked":
				// The chat has no card for OpenCode's questions yet: the agent goes on without an answer.
				var pr struct {
					ID        string `json:"id"`
					SessionID string `json:"sessionID"`
				}
				if json.Unmarshal(e.Properties, &pr) == nil && pr.SessionID == id && pr.ID != "" {
					go func() {
						rctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
						defer cancel()
						_ = c.call(rctx, http.MethodPost, "/question/"+url.PathEscape(pr.ID)+"/reject", map[string]any{}, nil)
					}()
				}
			case "session.status":
				var pr struct {
					SessionID string `json:"sessionID"`
					Status    struct {
						Type string `json:"type"`
					} `json:"status"`
				}
				if json.Unmarshal(e.Properties, &pr) != nil || pr.SessionID != id {
					continue
				}
				switch pr.Status.Type {
				case "busy":
					sawBusy = true
				case "idle":
					if sawBusy {
						return turnErr
					}
				}
			case "session.idle":
				var pr struct {
					SessionID string `json:"sessionID"`
				}
				if json.Unmarshal(e.Properties, &pr) == nil && pr.SessionID == id && sawBusy {
					return turnErr
				}
			case "session.error":
				var pr struct {
					SessionID string `json:"sessionID"`
					Error     struct {
						Name string `json:"name"`
						Data struct {
							Message string `json:"message"`
						} `json:"data"`
					} `json:"error"`
				}
				if json.Unmarshal(e.Properties, &pr) != nil || (pr.SessionID != "" && pr.SessionID != id) {
					continue
				}
				if pr.Error.Name != "MessageAbortedError" {
					turnErr = fmt.Errorf("OpenCode: %s", firstOf(pr.Error.Data.Message, pr.Error.Name))
				}
				if !sawBusy {
					return turnErr
				}
			}
		}
	}
}

// Reply is OpenCode's answer to a permission for the chat's decision: always
// when the user allowed it for good, once, or reject (also with no answer).
func Reply(d *chat.Decision) (string, string) {
	switch {
	case d == nil:
		return "reject", ""
	case d.Behavior == "allow" && len(d.UpdatedPermissions) > 0:
		return "always", ""
	case d.Behavior == "allow":
		return "once", ""
	}
	return "reject", d.Message
}

// freePort is a free loopback port, never OpenCode's default 4096.
func freePort() (int, error) {
	for range 5 {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return 0, err
		}
		port := l.Addr().(*net.TCPAddr).Port
		l.Close()
		if port != 4096 {
			return port, nil
		}
	}
	return 0, errors.New("no free port")
}

// waitListening waits for the server's "listening on" line; the address must be the port asked, on loopback.
func waitListening(ctx context.Context, stdout io.Reader, exited <-chan struct{}, port int) (string, error) {
	found := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		sent := false
		for sc.Scan() {
			if m := listening.FindStringSubmatch(sc.Text()); m != nil && !sent {
				found <- strings.TrimRight(m[1], "/")
				sent = true
			}
		}
	}()
	timer := time.NewTimer(StartTimeout)
	defer timer.Stop()
	select {
	case base := <-found:
		u, err := url.Parse(base)
		if err != nil || u.Hostname() != "127.0.0.1" || u.Port() != strconv.Itoa(port) {
			return "", fmt.Errorf("OpenCode listens on an unexpected address")
		}
		return "http://127.0.0.1:" + strconv.Itoa(port), nil
	case <-exited:
		return "", errors.New("OpenCode si è chiuso prima di partire")
	case <-timer.C:
		return "", errors.New("OpenCode non è partito in tempo")
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func waitConnected(ctx context.Context, events <-chan event) error {
	timer := time.NewTimer(StartTimeout)
	defer timer.Stop()
	for {
		select {
		case e, ok := <-events:
			if !ok {
				return errors.New("OpenCode ha chiuso il flusso degli eventi")
			}
			if e.Type == "server.connected" {
				return nil
			}
		case <-timer.C:
			return errors.New("OpenCode non ha aperto il flusso degli eventi")
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// client talks to one "opencode serve".
type client struct {
	base, password, dir string
	http                *http.Client
}

func encodeURIComponent(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

func (c *client) request(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth("opencode", c.password)
	req.Header.Set("x-opencode-directory", encodeURIComponent(c.dir))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

func (c *client) call(ctx context.Context, method, path string, in, out any) error {
	data, err := json.Marshal(in)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	req, err := c.request(ctx, method, path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("OpenCode: %w", err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if res.StatusCode >= 300 {
		return fmt.Errorf("OpenCode: %s %s: %d %s", method, strings.Split(path, "?")[0], res.StatusCode, lastLines(string(raw), 2))
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// subscribe opens /event and sends its events on the channel until ctx ends.
func (c *client) subscribe(ctx context.Context) (<-chan event, error) {
	req, err := c.request(ctx, http.MethodGet, "/event?directory="+encodeURIComponent(c.dir), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "text/event-stream")
	res, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("OpenCode: %w", err)
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, fmt.Errorf("OpenCode: events: %d", res.StatusCode)
	}
	out := make(chan event, 256)
	go func() {
		defer close(out)
		defer res.Body.Close()
		sc := bufio.NewScanner(res.Body)
		sc.Buffer(make([]byte, 256<<10), 32<<20)
		var data []byte
		for sc.Scan() {
			line := sc.Bytes()
			if len(line) == 0 {
				if len(data) > 0 {
					var e event
					if json.Unmarshal(data, &e) == nil {
						select {
						case out <- e:
						case <-ctx.Done():
							return
						}
					}
					data = data[:0]
				}
				continue
			}
			if v, ok := bytes.CutPrefix(line, []byte("data:")); ok {
				data = append(data, bytes.TrimPrefix(v, []byte(" "))...)
			}
		}
	}()
	return out, nil
}

type tail struct {
	mu  sync.Mutex
	buf []byte
}

func (b *tail) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if len(b.buf) > 8<<10 {
		b.buf = b.buf[len(b.buf)-8<<10:]
	}
	return len(p), nil
}

func (b *tail) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " ")
}
