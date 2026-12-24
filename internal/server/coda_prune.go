package server

import (
	"slices"
	"time"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/coda"
)

// How long a queue file is left alone before it may be deleted: a day, and a week for one of a
// session GodCLI does not know (another program's, or one not indexed yet).
const (
	orphanAfter  = 24 * time.Hour
	unknownAfter = 7 * 24 * time.Hour
)

// prune deletes the files nobody needs any more: of sessions not running that are archived or
// unknown, or that have nothing put off and nothing waiting for the person. What a file calls
// "in progress" does not count: a session that does not run is doing nothing.
func (cr *codaRoutes) prune(project string, known map[string]catalog.Session) {
	// Without the sessions, or what runs, every file would look like an orphan.
	if cr.live == nil || len(known) == 0 {
		return
	}
	running := map[string]bool{}
	for _, a := range cr.live() {
		running[a.SessionID] = true
	}
	coda.Prune(project, func(e coda.Entry, age time.Duration) bool {
		if running[e.SessionID] || age < orphanAfter {
			return false
		}
		s, ok := known[e.SessionID]
		if !ok {
			return age >= unknownAfter
		}
		return s.Archived || len(e.Waiting) == 0 && !slices.ContainsFunc(e.Tasks, func(t coda.Task) bool { return t.State != coda.Running })
	})
}
