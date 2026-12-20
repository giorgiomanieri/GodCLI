package localagent

import (
	"sort"
	"strings"
	"sync"
	"time"
)

// RunInfo is what the chat shows of a local task while and after it runs.
type RunInfo struct {
	ID        string `json:"id"`
	Provider  string `json:"provider"`
	SessionID string `json:"sessionId"`
	Task      string `json:"task"`
	Model     string `json:"model,omitempty"`
	Started   int64  `json:"started"`
	Ended     int64  `json:"ended,omitempty"`
	Steps     int    `json:"steps"`
	Tool      string `json:"tool,omitempty"`
	Last      string `json:"last,omitempty"`
	Error     string `json:"error,omitempty"`
}

var (
	runsMu sync.Mutex
	runs   = map[string]*RunInfo{}
	runSeq int
)

// keepDone is how long a finished task stays listed.
const keepDone = 15 * time.Minute

// Track starts listing a task of a session; the returned functions report progress and the end.
func Track(provider, sessionID, task, model string) (progress func(Event), done func(error)) {
	runsMu.Lock()
	runSeq++
	id := time.Now().Format("150405") + "-" + itoa(runSeq)
	r := &RunInfo{ID: id, Provider: provider, SessionID: sessionID, Task: clip(task, 300), Model: model, Started: time.Now().UnixMilli()}
	runs[id] = r
	for k, v := range runs {
		if v.Ended != 0 && time.Since(time.UnixMilli(v.Ended)) > keepDone {
			delete(runs, k)
		}
	}
	runsMu.Unlock()
	progress = func(e Event) {
		runsMu.Lock()
		defer runsMu.Unlock()
		switch e.Type {
		case "tool_call":
			r.Steps++
			r.Tool = e.Tool
		case "tool_result":
			r.Tool = ""
		case "thinking", "text":
			if t := strings.TrimSpace(e.Text); t != "" {
				r.Last = clip(t, 160)
			}
		}
	}
	done = func(err error) {
		runsMu.Lock()
		defer runsMu.Unlock()
		r.Ended, r.Tool = time.Now().UnixMilli(), ""
		if err != nil {
			r.Error = clip(err.Error(), 300)
		}
	}
	return progress, done
}

// Runs lists the tasks of a session, oldest first.
func Runs(provider, sessionID string) []RunInfo {
	runsMu.Lock()
	defer runsMu.Unlock()
	out := []RunInfo{}
	for _, r := range runs {
		if r.Provider == provider && r.SessionID == sessionID {
			out = append(out, *r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Started < out[j].Started })
	return out
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func itoa(n int) string {
	b := []byte{}
	for n > 0 || len(b) == 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
