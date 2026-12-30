package chat

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/terminals"
	"github.com/giorgiomanieri/godcli/internal/transcript"
)

// pendingPrefix marks a new Codex session whose id is not known yet.
const pendingPrefix = "pending-"

// ErrStarting says a Codex session goes on starting after Send has returned
// (see SendRequest.StartBudget): it shows up in the sessions once it has an id.
var ErrStarting = errors.New("the session is still starting")

// withinBudget runs start and waits for it at most budget, and only while ctx
// lasts. Past that it returns ErrStarting and start goes on, under a context
// that is not cancelled with ctx; onLate then gets the id it ends with, if it
// succeeds. A budget of 0 waits for start in ctx, as a plain call.
func withinBudget(ctx context.Context, budget time.Duration, start func(context.Context) (string, error), onLate func(string)) (string, error) {
	if budget <= 0 {
		return start(ctx)
	}
	type result struct {
		id  string
		err error
	}
	var mu sync.Mutex
	gaveUp := false
	ch := make(chan result, 1)
	go func() {
		id, err := start(context.WithoutCancel(ctx))
		mu.Lock()
		late := gaveUp
		if !late {
			ch <- result{id, err}
		}
		mu.Unlock()
		if late && err == nil && onLate != nil {
			onLate(id)
		}
	}()
	timer := time.NewTimer(budget)
	defer timer.Stop()
	select {
	case r := <-ch:
		return r.id, r.err
	case <-timer.C:
	case <-ctx.Done():
	}
	mu.Lock()
	defer mu.Unlock()
	select {
	case r := <-ch: // it ended right as the wait did
		return r.id, r.err
	default:
	}
	gaveUp = true
	return "", ErrStarting
}

// discoverCodex waits for the rollout of a Codex session just started in this
// terminal: the newest one written after the start, in the same folder, that
// no other running session owns. Then the session is known by its real id.
func (s *Service) discoverCodex(ctx context.Context, k key, timeout time.Duration) (string, error) {
	s.mu.Lock()
	l := s.running[k]
	s.mu.Unlock()
	if l == nil {
		return "", errors.New("the session stopped")
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if path, id := s.findRollout(l.codexHome, l.cwd, l.started); id != "" {
			s.mu.Lock()
			delete(s.running, k)
			nk := key{k.provider, id}
			l.path = path
			s.running[nk] = l
			s.byTerminal[l.terminalID] = nk
			s.mu.Unlock()
			_ = s.cat.IndexFile(context.Background(), path)
			return id, nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
	return "", errors.New("Codex did not start a session: open its terminal to see why")
}

func (s *Service) findRollout(home, cwd string, since time.Time) (string, string) {
	if home == "" {
		home = s.codexHome
	}
	if home == "" {
		return "", ""
	}
	day := filepath.Join(home, "sessions")
	var best string
	var bestTime time.Time
	// Only today's and yesterday's folders (by local and UTC date) can hold it.
	for _, t := range []time.Time{since, since.UTC(), since.Add(-24 * time.Hour)} {
		dir := filepath.Join(day, t.Format("2006"), t.Format("01"), t.Format("02"))
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
				continue
			}
			info, err := e.Info()
			if err != nil || info.ModTime().Before(since.Add(-2*time.Second)) {
				continue
			}
			if info.ModTime().After(bestTime) {
				p := filepath.Join(dir, e.Name())
				if id, c := rolloutMeta(p); id != "" && sameDir(c, cwd) && !s.owned(id) {
					best, bestTime = p, info.ModTime()
				}
			}
		}
	}
	if best == "" {
		return "", ""
	}
	id, _ := rolloutMeta(best)
	return best, id
}

func (s *Service) owned(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.running[key{"codex", id}]
	return ok
}

// rolloutMeta reads the session id and folder from a rollout's first line.
func rolloutMeta(path string) (string, string) {
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 64<<10)
	line, err := r.ReadSlice('\n')
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, bufio.ErrBufferFull) {
		return "", ""
	}
	var first struct {
		Type    string `json:"type"`
		Payload struct {
			ID  string `json:"id"`
			Cwd string `json:"cwd"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &first) != nil || first.Type != "session_meta" || !validID(first.Payload.ID) {
		return "", ""
	}
	return first.Payload.ID, first.Payload.Cwd
}

func sameDir(a, b string) bool {
	clean := func(p string) string { return strings.ToLower(strings.TrimRight(filepath.Clean(p), `\/`)) }
	return a != "" && clean(a) == clean(b)
}

// scanCodexTurns reads what running Codex sessions appended to their rollout,
// for the start and end of each turn: Codex has no hooks.
func (s *Service) scanCodexTurns(ctx context.Context) {
	type job struct {
		k      key
		path   string
		offset int64
	}
	var jobs []job
	s.mu.Lock()
	for k, l := range s.running {
		if k.provider != "codex" || strings.HasPrefix(k.session, pendingPrefix) {
			continue
		}
		if l.path == "" {
			continue
		}
		jobs = append(jobs, job{k, l.path, l.codexOffset})
	}
	s.mu.Unlock()
	for _, j := range jobs {
		info, err := os.Stat(j.path)
		if err != nil || info.Size() <= j.offset {
			continue
		}
		end, events := readTurnEvents(j.path, j.offset, info.Size())
		s.setOffset(j.k, end)
		for i, e := range events {
			// A turn that ended takes its title and plan with it, unless the next one
			// already started: the file may be its own.
			if !e.started && i == len(events)-1 {
				s.endTurnPlan(j.k, nil)
			}
			switch {
			case e.started:
				s.publish(j.k, "working", "")
			case e.aborted:
				s.publish(j.k, "idle", "")
				s.endTurn(j.k, "") // no answer: a handoff waiting for it must not wait on
			default:
				s.publish(j.k, "idle", "")
				s.endTurn(j.k, e.message)
				if e.failed != "" {
					s.turnFailed(j.k, e)
				} else {
					s.turnWorked(j.k)
				}
			}
		}
	}
}

func (s *Service) setOffset(k key, off int64) {
	s.mu.Lock()
	if l := s.running[k]; l != nil {
		l.codexOffset = off
	}
	s.mu.Unlock()
}

type turnEvent struct {
	started bool
	// aborted: the turn was interrupted, so there is no answer to carry on from.
	aborted bool
	message string
	// failed is the error a turn ended with ("" when it went well); refused: the API refused the
	// conversation itself.
	failed  string
	refused bool
}

// readTurnEvents scans [from, to) of a rollout and returns where the last
// whole line ends, with the turn starts and ends found.
func readTurnEvents(path string, from, to int64) (int64, []turnEvent) {
	if to-from > 32<<20 {
		from = to - 32<<20 // a burst this large is not worth reading whole
	}
	f, err := os.Open(path)
	if err != nil {
		return from, nil
	}
	defer f.Close()
	buf := make([]byte, to-from)
	n, _ := f.ReadAt(buf, from)
	buf = buf[:n]
	last := bytes.LastIndexByte(buf, '\n')
	if last < 0 {
		return from, nil
	}
	var out []turnEvent
	for _, line := range bytes.Split(buf[:last], []byte("\n")) {
		if !bytes.Contains(line, []byte(`"task_`)) && !bytes.Contains(line, []byte(`"turn_aborted"`)) {
			continue
		}
		var e struct {
			Type    string `json:"type"`
			Payload struct {
				Type    string `json:"type"`
				Message string `json:"last_agent_message"`
				Error   json.RawMessage `json:"error"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &e) != nil || e.Type != "event_msg" {
			continue
		}
		switch e.Payload.Type {
		case "task_started":
			out = append(out, turnEvent{started: true})
		case "task_complete":
			end := turnEvent{message: e.Payload.Message}
			end.failed, end.refused = transcript.CodexFailure(e.Payload.Error)
			out = append(out, end)
		case "turn_aborted":
			out = append(out, turnEvent{aborted: true})
		}
	}
	return from + int64(last) + 1, out
}

// codexState finds the last state Codex announced on its screen
// (OSC 7501 "state=idle:app=codex", "state=blocked:...").
func codexState(screen []byte) string {
	i := bytes.LastIndex(screen, []byte("\x1b]7501;state="))
	if i < 0 {
		return ""
	}
	rest := screen[i+len("\x1b]7501;state="):]
	end := bytes.IndexFunc(rest, func(r rune) bool { return r == ':' || r == '\x07' || r == '\x1b' })
	if end < 0 {
		return ""
	}
	return string(rest[:end])
}

// waitCodexReady waits until Codex is idle, putting in the chat the questions
// it asks before (trusting the folder, signing in). Codex announces its state
// on screen (OSC 7501); older versions do not, and then a quiet screen with no
// question on it means ready.
func (s *Service) waitCodexReady(ctx context.Context, t *terminals.Terminal, k key, cwd string) bool {
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
		case <-t.Hub.Done():
		}
		close(done)
	}()
	return s.watchStartup(done, t, k, cwd, 15*time.Minute, func(raw []byte, quiet time.Duration, asking bool) bool {
		switch codexState(raw) {
		case "idle":
			return true
		case "":
			return !asking && quiet > 4*time.Second
		}
		return false
	})
}

// publicID hides the placeholder id of a Codex session not created yet.
func publicID(id string) string {
	if strings.HasPrefix(id, pendingPrefix) {
		return ""
	}
	return id
}
