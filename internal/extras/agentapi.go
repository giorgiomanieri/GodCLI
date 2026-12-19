package extras

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/chat"
)

// Agent API limits.
const (
	MaxRuns     = 4
	RunTimeout  = 2 * time.Hour
	keptRuns    = 200
	startWindow = 2 * time.Minute
)

// Errors of the agent API.
var (
	ErrUnknownProject = errors.New("the project is not one GodCLI knows, or the key may not use it")
	ErrSessionBusy    = errors.New("the session is working: wait for its turn to end")
	ErrTooManyRuns    = errors.New("too many runs at once: wait for one to finish")
	ErrBadProvider    = errors.New("provider must be claude or codex")
	ErrBadOption      = errors.New("invalid model or effort")
	ErrWrongProject   = errors.New("the session belongs to another project")
)

var optionRe = regexp.MustCompile(`^[A-Za-z0-9._:\[\]-]{1,80}$`)

// Run is one message an agent sent through the API, and its outcome.
type Run struct {
	ID          string `json:"id"`
	Provider    string `json:"provider"`
	SessionID   string `json:"sessionId"`
	ProjectPath string `json:"projectPath"`
	// Status is running, done, failed or timeout.
	Status     string `json:"status"`
	Reply      string `json:"reply,omitempty"`
	Error      string `json:"error,omitempty"`
	CreatedAt  string `json:"createdAt"`
	FinishedAt string `json:"finishedAt,omitempty"`
	keyID      int64
	created    time.Time
}

// RunRequest is what POST /runs reads.
type RunRequest struct {
	ProjectPath string `json:"projectPath"`
	Provider    string `json:"provider"`
	SessionID   string `json:"sessionId"`
	Message     string `json:"message"`
	Model       string `json:"model"`
	Effort      string `json:"effort"`
}

// Runs starts and follows the agent API's runs.
type Runs struct {
	Chat     Sender
	Activity *Activity
	Sessions *Sessions
	// Projects lists the folders GodCLI knows.
	Projects func(ctx context.Context) ([]string, error)
	// Poll is how often a run's end is looked for.
	Poll time.Duration

	mu   sync.Mutex
	runs map[string]*Run
}

// NewRuns returns the runs service.
func NewRuns(sender Sender, activity *Activity, sessions *Sessions, projects func(context.Context) ([]string, error)) *Runs {
	return &Runs{Chat: sender, Activity: activity, Sessions: sessions, Projects: projects, Poll: time.Second, runs: map[string]*Run{}}
}

// KnownProject returns the folder as GodCLI knows it, when the key may use it.
func (r *Runs) KnownProject(ctx context.Context, key APIKey, path string) (string, error) {
	if path == "" || !key.Allows(path) {
		return "", ErrUnknownProject
	}
	list, err := r.Projects(ctx)
	if err != nil {
		return "", err
	}
	want := SamePathKey(path)
	for _, p := range list {
		if SamePathKey(p) == want {
			if err := LocalDir(p); err != nil {
				return "", err
			}
			return p, nil
		}
	}
	return "", ErrUnknownProject
}

// AllowedProjects lists the folders a key may use.
func (r *Runs) AllowedProjects(ctx context.Context, key APIKey) ([]string, error) {
	list, err := r.Projects(ctx)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, p := range list {
		if key.Allows(p) {
			out = append(out, p)
		}
	}
	return out, nil
}

func (r *Runs) running() int {
	n := 0
	for _, run := range r.runs {
		if run.Status == "running" {
			n++
		}
	}
	return n
}

// Start sends the message and returns the run; its end is followed in the background.
func (r *Runs) Start(ctx context.Context, key APIKey, req RunRequest) (Run, error) {
	text, err := cleanText(req.Message)
	if err != nil {
		return Run{}, err
	}
	provider := req.Provider
	if provider == "" {
		provider = "claude"
	}
	if provider != "claude" && provider != "codex" {
		return Run{}, ErrBadProvider
	}
	if (req.Model != "" && !optionRe.MatchString(req.Model)) || (req.Effort != "" && !optionRe.MatchString(req.Effort)) {
		return Run{}, ErrBadOption
	}
	project, err := r.KnownProject(ctx, key, req.ProjectPath)
	if err != nil {
		return Run{}, err
	}
	k := Key{provider, req.SessionID}
	if req.SessionID != "" {
		cwd, err := r.Sessions.Cwd(ctx, provider, req.SessionID)
		if err != nil {
			return Run{}, err
		}
		if SamePathKey(cwd) != SamePathKey(project) {
			return Run{}, ErrWrongProject
		}
		if r.Activity.Busy(k) {
			return Run{}, ErrSessionBusy
		}
	}
	id := make([]byte, 12)
	_, _ = rand.Read(id)
	run := &Run{ID: "run_" + hex.EncodeToString(id), Provider: provider, ProjectPath: project, Status: "running",
		keyID: key.ID, created: time.Now()}
	run.CreatedAt = run.created.UTC().Format(time.RFC3339)
	r.mu.Lock()
	if r.running() >= MaxRuns {
		r.mu.Unlock()
		return Run{}, ErrTooManyRuns
	}
	r.runs[run.ID] = run
	r.pruneLocked()
	r.mu.Unlock()

	before := 0
	if req.SessionID != "" {
		before = r.Activity.Turns(k)
		r.Activity.Sent(k)
	}
	sctx, cancel := context.WithTimeout(context.Background(), startWindow)
	sessionID, _, err := r.Chat.Send(sctx, chat.SendRequest{Provider: provider, SessionID: req.SessionID, Cwd: project, Text: text,
		Model: req.Model, Effort: req.Effort})
	cancel()
	if err != nil {
		r.finish(run, "failed", "", Cut(err.Error(), 500))
		return r.snapshot(run), nil
	}
	k.Session = sessionID
	if req.SessionID == "" {
		before = r.Activity.Turns(k)
		r.Activity.Sent(k)
	}
	r.mu.Lock()
	run.SessionID = sessionID
	r.mu.Unlock()
	go r.follow(run, k, before)
	return r.snapshot(run), nil
}

func (r *Runs) follow(run *Run, k Key, before int) {
	deadline := time.Now().Add(RunTimeout)
	for time.Now().Before(deadline) {
		time.Sleep(r.Poll)
		ended := r.Activity.Turns(k) > before && !r.Activity.Busy(k)
		gone := r.Chat.TerminalOf(k.Provider, k.Session) == "" && !r.Activity.Busy(k)
		if ended || gone {
			// The transcript is written a moment after the turn ends.
			time.Sleep(r.Poll)
			reply := r.Sessions.LastReply(context.Background(), k.Provider, k.Session)
			if ended {
				r.finish(run, "done", reply, "")
			} else {
				r.finish(run, "failed", reply, "the session's CLI closed before the turn ended")
			}
			return
		}
	}
	r.finish(run, "timeout", "", "no answer within two hours")
}

func (r *Runs) finish(run *Run, status, reply, msg string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run.Status, run.Reply, run.Error = status, reply, msg
	run.FinishedAt = time.Now().UTC().Format(time.RFC3339)
}

func (r *Runs) snapshot(run *Run) Run {
	r.mu.Lock()
	defer r.mu.Unlock()
	return *run
}

func (r *Runs) pruneLocked() {
	if len(r.runs) <= keptRuns {
		return
	}
	var done []*Run
	for _, run := range r.runs {
		if run.Status != "running" {
			done = append(done, run)
		}
	}
	sort.Slice(done, func(i, j int) bool { return done[i].created.Before(done[j].created) })
	for _, run := range done {
		if len(r.runs) <= keptRuns {
			break
		}
		delete(r.runs, run.ID)
	}
}

// Get returns a run started with the same key.
func (r *Runs) Get(key APIKey, id string) (Run, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run := r.runs[strings.TrimSpace(id)]
	if run == nil || run.keyID != key.ID {
		return Run{}, false
	}
	return *run, true
}

// SessionStatus is what GET /sessions/{provider}/{id} answers.
type SessionStatus struct {
	Provider    string `json:"provider"`
	SessionID   string `json:"sessionId"`
	ProjectPath string `json:"projectPath"`
	Open        bool   `json:"open"`
	Busy        bool   `json:"busy"`
	LastReply   string `json:"lastReply"`
}

// Status describes a session of a project the key may use.
func (r *Runs) Status(ctx context.Context, key APIKey, provider, id string) (SessionStatus, error) {
	cwd, err := r.Sessions.Cwd(ctx, provider, id)
	if err != nil {
		return SessionStatus{}, err
	}
	project, err := r.KnownProject(ctx, key, cwd)
	if err != nil {
		return SessionStatus{}, ErrNoSession
	}
	k := Key{provider, id}
	return SessionStatus{Provider: provider, SessionID: id, ProjectPath: project, Open: r.Chat.TerminalOf(provider, id) != "",
		Busy: r.Activity.Busy(k), LastReply: r.Sessions.LastReply(ctx, provider, id)}, nil
}
