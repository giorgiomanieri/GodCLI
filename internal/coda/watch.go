package coda

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

// maxWatched bounds how many projects are looked at together.
const maxWatched = 64

// Signature is a cheap fingerprint of a project's queue: the name, size and
// change time of each file the panel reads (the session files, progetto.json
// and the hidden items). It changes when any of them is written, made or
// removed; "" when the project has no usable queue folder. Only *.json files
// with a valid name directly in the folder count, as in Read.
func Signature(project string) string {
	Adopt(project)
	dir, err := safeDir(project)
	if err != nil || dir == "" {
		return ""
	}
	names, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("dir\n")
	n := 0
	for _, de := range names {
		name := de.Name()
		if de.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		if name != ProjectFile && !ValidStem(strings.TrimSuffix(name, ".json")) {
			continue
		}
		info, err := de.Info()
		if err != nil {
			continue
		}
		fmt.Fprintf(&b, "%s|%d|%d\n", name, info.Size(), info.ModTime().UnixNano())
		if n++; n >= 200 {
			break
		}
	}
	if info, err := os.Lstat(hiddenPath(dir)); err == nil {
		fmt.Fprintf(&b, "hidden|%d|%d\n", info.Size(), info.ModTime().UnixNano())
	}
	// The turn plans name what each session is doing.
	if turns, err := safeSub(project, TurnDir(project)); err == nil && turns != "" {
		list, _ := os.ReadDir(turns)
		for i, de := range list {
			if info, err := de.Info(); err == nil && i < 200 {
				fmt.Fprintf(&b, "turn|%s|%d|%d\n", de.Name(), info.Size(), info.ModTime().UnixNano())
			}
		}
	}
	return b.String()
}

// watched is one project the interface shows, with what its queue looked like.
type watched struct {
	sig   string
	until time.Time
}

// Watcher notices when the queue of a project the interface shows changes,
// so the panel reads it again at once instead of on a timer. It polls the
// folders (a few small stat calls each), only for the projects asked for in
// the last TTL, and never reads the files' content.
type Watcher struct {
	// Interval is how often the folders are looked at; TTL how long a project
	// stays watched after the interface last asked for it.
	Interval time.Duration
	TTL      time.Duration

	mu       sync.Mutex
	projects map[string]*watched
	onChange func(project string)
	now      func() time.Time
	sig      func(project string) string
}

// NewWatcher makes a watcher that calls onChange (nil: nobody) with each
// project whose queue changed.
func NewWatcher(onChange func(project string)) *Watcher {
	return &Watcher{
		Interval: 2 * time.Second,
		TTL:      2 * time.Minute,
		projects: map[string]*watched{},
		onChange: onChange,
		now:      time.Now,
		sig:      Signature,
	}
}

// Watch keeps a project watched for TTL from now. Its queue as it is now is
// the starting point: only later changes are reported. With maxWatched
// projects already watched, the one asked for longest ago makes room.
func (w *Watcher) Watch(project string) {
	if !validProject(project) {
		return
	}
	now := w.now()
	w.mu.Lock()
	if p, ok := w.projects[project]; ok {
		p.until = now.Add(w.TTL)
		w.mu.Unlock()
		return
	}
	w.mu.Unlock()
	sig := w.sig(project)
	w.mu.Lock()
	defer w.mu.Unlock()
	if p, ok := w.projects[project]; ok {
		p.until = now.Add(w.TTL)
		return
	}
	if len(w.projects) >= maxWatched {
		oldest := ""
		for k, p := range w.projects {
			if oldest == "" || p.until.Before(w.projects[oldest].until) {
				oldest = k
			}
		}
		delete(w.projects, oldest)
	}
	w.projects[project] = &watched{sig: sig, until: now.Add(w.TTL)}
}

// Watching reports how many projects are watched now (for the tests).
func (w *Watcher) Watching() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.projects)
}

// Check looks at every watched project once: it forgets those not asked
// for in TTL, and returns (and reports to onChange) those whose queue changed.
func (w *Watcher) Check() []string {
	now := w.now()
	w.mu.Lock()
	list := make([]string, 0, len(w.projects))
	for k, p := range w.projects {
		if now.After(p.until) {
			delete(w.projects, k)
			continue
		}
		list = append(list, k)
	}
	w.mu.Unlock()
	changed := []string{}
	for _, project := range list {
		sig := w.sig(project)
		w.mu.Lock()
		p, ok := w.projects[project]
		if ok && p.sig != sig {
			p.sig = sig
			changed = append(changed, project)
		}
		w.mu.Unlock()
	}
	if w.onChange != nil {
		for _, project := range changed {
			w.onChange(project)
		}
	}
	return changed
}

// Run checks the watched projects every Interval until ctx ends.
func (w *Watcher) Run(ctx context.Context) {
	t := time.NewTicker(w.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			w.Check()
		}
	}
}
