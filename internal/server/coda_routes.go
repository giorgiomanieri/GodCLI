package server

import (
	"strings"
	"context"
	"net/http"
	"time"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/coda"
	"github.com/giorgiomanieri/godcli/internal/extras"
	"github.com/giorgiomanieri/godcli/internal/transcript"
)

// registerCoda registers the route of the work-queue panel beside the chat
// (one project's <project>/.godcli/coda, moved from .codecli, CodeCLI's folder) and
// starts the watcher that tells the interfaces when that queue changes, with
// a "coda" event. Pause, resume and hiding an item go through the extras
// routes (/api/extras/coda/task and /hide), shared with the palette's dialog.
func registerCoda(mux *http.ServeMux, a *authRoutes, d Deps) {
	if d.Catalog == nil {
		return
	}
	cat := d.Catalog
	cr := &codaRoutes{
		projects:   cat.Projects,
		sessionsOf: func(ctx context.Context, p string) ([]catalog.Session, error) { return cat.Sessions(ctx, p, 500) },
	}
	var onChange func(string)
	if d.Chat != nil {
		bus := d.Chat.Bus
		onChange = func(p string) { bus.Broadcast(chat.Event{"type": "coda", "project": p}) }
	}
	if d.Chat != nil {
		cr.sender, cr.live = d.Chat, d.Chat.Activity
		cr.messages = func(ctx context.Context, provider, sessionID string) []transcript.Message {
			page, err := cat.Messages(ctx, provider, sessionID, 80, 0)
			if err != nil {
				return nil
			}
			return page.Messages
		}
	}
	cr.watcher = coda.NewWatcher(onChange)
	if d.Ctx != nil {
		go cr.watcher.Run(d.Ctx)
	}
	mux.Handle("GET /api/coda", a.RequireUser(http.HandlerFunc(cr.get)))
	mux.Handle("POST /api/coda/task", a.RequireUser(http.HandlerFunc(cr.task)))
	mux.Handle("GET /api/turn-plan", a.RequireUser(http.HandlerFunc(cr.turnPlan)))
}

// turnPlan answers GET /api/turn-plan?project=<path>&sessionId=<id>: the steps of the
// session's running turn (coda.TurnPlan), empty when it keeps none.
func (cr *codaRoutes) turnPlan(w http.ResponseWriter, r *http.Request) {
	project, ok := cr.knownProject(r.Context(), r.URL.Query().Get("project"))
	if !ok {
		extrasCode(w, http.StatusNotFound, "PROJECT_NOT_FOUND", "project not found")
		return
	}
	steps := coda.TurnPlan(project, r.URL.Query().Get("sessionId"))
	if steps == nil {
		steps = []coda.Step{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"steps": steps})
}

type codaRoutes struct {
	// projects lists the folders GodCLI knows: the only ones whose queue is read.
	projects   func(ctx context.Context) ([]catalog.Project, error)
	sessionsOf func(ctx context.Context, project string) ([]catalog.Session, error)
	watcher    *coda.Watcher
	// sender delivers the pause and resume requests through the chat's normal send (nil: none).
	sender codaSender
	// live and messages are what GodCLI sees the sessions do (coda_live.go; nil: files only).
	live     func() []chat.SessionActivity
	messages func(ctx context.Context, provider, sessionID string) []transcript.Message
}

// codaSender is the part of the chat service the panel uses.
type codaSender interface {
	Send(ctx context.Context, r chat.SendRequest) (string, string, error)
}

// codaRow is one session of the panel: its file, and the session as the catalog knows it.
type codaRow struct {
	coda.Entry
	// Provider and Title are those of the session the file belongs to ("" when unknown).
	Provider string `json:"provider"`
	Title    string `json:"title"`
	Archived bool   `json:"archived"`
	// Asks is what waits for the person in the running session (chat.SessionActivity.Asks).
	Asks []string `json:"asks,omitempty"`
}

// codaPanel is what GET /api/coda answers: one project's queue, empty when it has none.
type codaPanel struct {
	ProjectPath string              `json:"projectPath"`
	UpdatedAt   string              `json:"updatedAt"`
	User        []string            `json:"user"`
	Later       map[string][]string `json:"later"`
	Entries     []codaRow           `json:"entries"`
	// Error says why the queue could not be read (a folder leading outside the project).
	Error string `json:"error,omitempty"`
}

// knownProject returns the project path as the catalog lists it, when it is a local folder.
func (cr *codaRoutes) knownProject(ctx context.Context, path string) (string, bool) {
	if path == "" {
		return "", false
	}
	list, err := cr.projects(ctx)
	if err != nil {
		return "", false
	}
	for _, p := range list {
		if p.Path == path {
			return p.Path, extras.LocalDir(p.Path) == nil
		}
	}
	return "", false
}

// codaName is the name a queue entry goes by: the title the user (or the session that created it)
// gave its session, else the name its file says.
func codaName(e coda.Entry, known map[string]catalog.Session) string {
	if s, ok := known[e.SessionID]; ok && strings.TrimSpace(s.CustomTitle) != "" {
		return strings.TrimSpace(s.CustomTitle)
	}
	return e.Name
}

// get answers GET /api/coda?project=<path>: the project's queue, and keeps
// it watched for a while so a change reaches the interface as an event.
func (cr *codaRoutes) get(w http.ResponseWriter, r *http.Request) {
	project, ok := cr.knownProject(r.Context(), r.URL.Query().Get("project"))
	if !ok {
		extrasCode(w, http.StatusNotFound, "PROJECT_NOT_FOUND", "project not found")
		return
	}
	if cr.watcher != nil {
		cr.watcher.Watch(project)
	}
	out := codaPanel{ProjectPath: project, User: []string{}, Later: map[string][]string{}, Entries: []codaRow{}}
	known := map[string]catalog.Session{}
	if list, err := cr.sessionsOf(r.Context(), project); err == nil {
		for _, s := range list {
			known[s.ID] = s
		}
	}
	cr.prune(project, known)
	snap, err := coda.Read(project)
	if err != nil {
		out.Error = err.Error()
	}
	if snap != nil {
		out.UpdatedAt, out.User, out.Later = snap.UpdatedAt, snap.User, snap.Later
		for _, e := range coda.Unify(snap.Entries, func(e coda.Entry) string { return codaName(e, known) }) {
			e.Name = codaName(e, known)
			row := codaRow{Entry: e}
			if s, ok := known[e.SessionID]; ok {
				row.Provider, row.Title, row.Archived = s.Provider, s.Title, s.Archived
			}
			out.Entries = append(out.Entries, row)
		}
	}
	out.Entries = cr.addLive(r.Context(), project, known, out.Entries)
	writeJSON(w, http.StatusOK, out)
}

// task answers POST /api/coda/task: it asks the session that owns a task to
// pause or resume it, with the message CodeCLI's panel sends ("[GodCLI queue]
// pause task c1: «text»"), through the chat's normal send. The session must be
// one the catalog knows in that project, and its file must list the task.
func (cr *codaRoutes) task(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ProjectPath string `json:"projectPath"`
		SessionID   string `json:"sessionId"`
		TaskID      string `json:"taskId"`
		Action      string `json:"action"`
	}
	if !readJSON(w, r, &body, 8<<10) {
		return
	}
	project, ok := cr.knownProject(r.Context(), body.ProjectPath)
	if !ok {
		extrasCode(w, http.StatusNotFound, "PROJECT_NOT_FOUND", "project not found")
		return
	}
	if body.Action != "pause" && body.Action != "resume" {
		extrasCode(w, http.StatusBadRequest, "INVALID_ACTION", "action must be pause or resume")
		return
	}
	provider := ""
	if list, err := cr.sessionsOf(r.Context(), project); err == nil {
		for _, s := range list {
			if s.ID == body.SessionID {
				provider = s.Provider
			}
		}
	}
	if provider == "" {
		extrasCode(w, http.StatusNotFound, "SESSION_NOT_FOUND", "the session that owns this task is not known")
		return
	}
	task, ok := coda.TaskOf(project, body.SessionID, body.TaskID)
	if !ok {
		extrasCode(w, http.StatusNotFound, "TASK_NOT_FOUND", "the session's queue has no task with this id")
		return
	}
	text, err := coda.Request(body.Action, task)
	if err != nil {
		extrasCode(w, http.StatusBadRequest, "INVALID_TASK", err.Error())
		return
	}
	if cr.sender == nil {
		extrasCode(w, http.StatusServiceUnavailable, "CHAT_UNAVAILABLE", "the chat is not available")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	if _, _, err := cr.sender.Send(ctx, chat.SendRequest{Provider: provider, SessionID: body.SessionID, Cwd: project, Text: text}); err != nil {
		extrasCode(w, http.StatusConflict, "SEND_FAILED", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": text})
}
