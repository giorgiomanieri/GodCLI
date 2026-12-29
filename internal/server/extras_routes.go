package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/extras"
)

// extrasServices are the services of the extras block.
type extrasServices struct {
	sessions *extras.Sessions
	activity *extras.Activity
	messages *extras.Messages
	side     *extras.Side
	voice    *extras.Voice
	keys     *extras.Keys
	runs     *extras.Runs
	webhooks *extras.Webhooks
	sender   extras.Sender
	// projects lists the folders GodCLI knows; sessionsOf the sessions of one.
	projects   func(ctx context.Context) ([]catalog.Project, error)
	sessionsOf func(ctx context.Context, project string) ([]catalog.Session, error)
}

// newExtras builds the services; sender and transcripts may be nil (tests).
func newExtras(db *sql.DB, sender extras.Sender, transcripts extras.Transcripts, cat *catalog.Catalog) *extrasServices {
	ex := &extrasServices{sender: sender}
	ex.sessions = &extras.Sessions{DB: db, Transcripts: transcripts}
	ex.activity = extras.NewActivity()
	ex.messages = extras.NewMessages(db, ex.sessions, ex.activity, sender)
	ex.activity.OnIdle = func(extras.Key) { ex.messages.Wake() }
	ex.activity.OnResumed = func(extras.Key) { ex.messages.Wake() }
	ex.activity.OnRenamed = ex.messages.Renamed
	ex.side = &extras.Side{Sessions: ex.sessions}
	ex.voice = extras.NewVoice(db)
	ex.keys = extras.NewKeys(db)
	ex.webhooks = extras.NewWebhooks(db)
	if cat != nil {
		ex.projects = cat.Projects
		ex.sessionsOf = func(ctx context.Context, p string) ([]catalog.Session, error) { return cat.Sessions(ctx, p, 500) }
	} else {
		ex.projects = func(context.Context) ([]catalog.Project, error) { return nil, nil }
		ex.sessionsOf = func(context.Context, string) ([]catalog.Session, error) { return nil, nil }
	}
	ex.runs = extras.NewRuns(sender, ex.activity, ex.sessions, func(ctx context.Context) ([]string, error) {
		list, err := ex.projects(ctx)
		out := make([]string, 0, len(list))
		for _, p := range list {
			out = append(out, p.Path)
		}
		return out, err
	})
	return ex
}

// registerExtras registers the routes of the extras block (scheduled and queued messages, side questions, voice, work queue, API keys).
func registerExtras(mux *http.ServeMux, a *authRoutes, d Deps) *extrasServices {
	if d.DB == nil {
		return nil
	}
	var sender extras.Sender
	var transcripts extras.Transcripts
	if d.Chat != nil {
		sender = d.Chat
	}
	if d.Catalog != nil {
		transcripts = d.Catalog
	}
	ex := newExtras(d.DB, sender, transcripts, d.Catalog)
	if d.Chat != nil {
		bus := d.Chat.Bus
		ex.messages.Broadcast = func(e map[string]any) { bus.Broadcast(chat.Event(e)) }
		if d.Ctx != nil {
			go followBus(d.Ctx, bus, ex.activity.Run)
			go followBus(d.Ctx, bus, ex.webhooks.Run)
			go ex.messages.Run(d.Ctx)
		}
	}
	registerExtrasWith(mux, a, ex)
	return ex
}

// followBus feeds a reader the chat's events until ctx ends, connecting again
// if the Bus drops it for being slow.
func followBus(ctx context.Context, bus *chat.Bus, run func(<-chan []byte)) {
	for ctx.Err() == nil {
		c, leave := bus.Connect()
		done := make(chan struct{})
		go func() {
			select {
			case <-ctx.Done():
				leave()
			case <-done:
			}
		}()
		run(c.Out)
		close(done)
		leave()
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
}

func registerExtrasWith(mux *http.ServeMux, a *authRoutes, ex *extrasServices) {
	user := func(h http.HandlerFunc) http.Handler { return a.RequireUser(h) }
	// Only from this computer: the tunnel never reaches these (see also gate.go).
	local := func(h http.HandlerFunc) http.Handler { return extrasLocalOnly(a.RequireUser(h)) }

	mux.Handle("GET /api/extras/sessions/{provider}/{id}/queue", user(ex.queueList))
	mux.Handle("POST /api/extras/sessions/{provider}/{id}/queue", user(ex.queueAdd))
	mux.Handle("PUT /api/extras/sessions/{provider}/{id}/queue", user(ex.queueOrder))
	mux.Handle("PATCH /api/extras/queue/{qid}", user(ex.queueEdit))
	mux.Handle("DELETE /api/extras/queue/{qid}", user(ex.queueDelete))
	mux.Handle("GET /api/extras/scheduled", user(ex.scheduledList))
	mux.Handle("POST /api/extras/scheduled", user(ex.scheduledAdd))
	mux.Handle("PATCH /api/extras/scheduled/{sid}", user(ex.scheduledEdit))
	mux.Handle("DELETE /api/extras/scheduled/{sid}", user(ex.scheduledDelete))
	mux.Handle("GET /api/extras/drafts", user(ex.draftGet))
	mux.Handle("PUT /api/extras/drafts", user(ex.draftPut))

	mux.Handle("POST /api/extras/side", user(ex.sideAsk))
	mux.Handle("GET /api/extras/voice", user(ex.voiceGet))
	mux.Handle("PUT /api/extras/voice", user(ex.voicePut))
	mux.Handle("POST /api/extras/voice/test", user(ex.voiceTest))
	mux.Handle("POST /api/extras/voice/transcribe", user(ex.voiceTranscribe))
	mux.Handle("POST /api/extras/voice/speech", user(ex.voiceSpeech))
	mux.Handle("GET /api/extras/coda", user(ex.codaList))
	mux.Handle("POST /api/extras/coda/task", user(ex.codaTask))
	mux.Handle("POST /api/extras/coda/hide", user(ex.codaHide))

	mux.Handle("GET /api/extras/apikeys", local(ex.keysList))
	mux.Handle("POST /api/extras/apikeys", local(ex.keysCreate))
	mux.Handle("PATCH /api/extras/apikeys/{kid}", local(ex.keysUpdate))
	mux.Handle("DELETE /api/extras/apikeys/{kid}", local(ex.keysDelete))
	mux.Handle("GET /api/extras/webhooks", local(ex.hooksList))
	mux.Handle("POST /api/extras/webhooks", local(ex.hooksCreate))
	mux.Handle("PATCH /api/extras/webhooks/{wid}", local(ex.hooksUpdate))
	mux.Handle("DELETE /api/extras/webhooks/{wid}", local(ex.hooksDelete))
	mux.Handle("POST /api/extras/webhooks/{wid}/test", local(ex.hooksTest))

	// The agent API: "Authorization: Bearer gdk_…", never a user session.
	agent := func(h func(http.ResponseWriter, *http.Request, extras.APIKey)) http.Handler {
		return extrasLocalOnly(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { ex.withKey(w, r, h) }))
	}
	mux.Handle("GET /api/extras/agent/capabilities", agent(ex.agentCapabilities))
	mux.Handle("GET /api/extras/agent/projects", agent(ex.agentProjects))
	mux.Handle("POST /api/extras/agent/runs", agent(ex.agentStart))
	mux.Handle("GET /api/extras/agent/runs/{rid}", agent(ex.agentRun))
	mux.Handle("GET /api/extras/agent/sessions/{provider}/{id}", agent(ex.agentSession))
}

// extrasLocalOnly hides a route from the tunnel (phones): API keys, webhooks
// and the agent API are managed and used only on this computer.
func extrasLocalOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fromTunnel(r) {
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusNotFound)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func extrasCode(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{"error": message, "code": code})
}

// extrasFail turns a service error into an answer with a code.
func extrasFail(w http.ResponseWriter, err error) {
	var pe *extras.ProviderError
	switch {
	case errors.As(err, &pe):
		extrasCode(w, http.StatusBadGateway, "VOICE_PROVIDER_ERROR", pe.Message)
		return
	case errors.Is(err, context.Canceled):
		return
	}
	table := []struct {
		err    error
		status int
		code   string
	}{
		{extras.ErrNoSession, 404, "SESSION_NOT_FOUND"},
		{extras.ErrNotFound, 404, "NOT_FOUND"},
		{extras.ErrEmpty, 400, "TEXT_EMPTY"},
		{extras.ErrTooLong, 400, "TEXT_TOO_LONG"},
		{extras.ErrQueueFull, 409, "QUEUE_FULL"},
		{extras.ErrTooMany, 409, "TOO_MANY_SCHEDULED"},
		{extras.ErrBadTime, 400, "TIME_INVALID"},
		{extras.ErrNotPending, 409, "NOT_PENDING"},
		{extras.ErrBadOrder, 400, "ORDER_INVALID"},
		{extras.ErrSideBusy, 429, "SIDE_BUSY"},
		{extras.ErrNoCLI, 503, "CLI_NOT_FOUND"},
		{extras.ErrVoiceOff, 409, "VOICE_NOT_CONFIGURED"},
		{extras.ErrBadURL, 400, "URL_INVALID"},
		{extras.ErrLocalURL, 400, "URL_NOT_ALLOWED"},
		{extras.ErrBadKey, 401, "API_KEY_INVALID"},
		{extras.ErrRateLimited, 429, "RATE_LIMITED"},
		{extras.ErrTooManyKeys, 409, "TOO_MANY_KEYS"},
		{extras.ErrBadKeyName, 400, "NAME_INVALID"},
		{extras.ErrBadProjects, 400, "PROJECTS_INVALID"},
		{extras.ErrUnknownProject, 403, "PROJECT_NOT_ALLOWED"},
		{extras.ErrSessionBusy, 409, "SESSION_BUSY"},
		{extras.ErrTooManyRuns, 429, "TOO_MANY_RUNS"},
		{extras.ErrBadProvider, 400, "PROVIDER_INVALID"},
		{extras.ErrBadOption, 400, "OPTION_INVALID"},
		{extras.ErrWrongProject, 400, "SESSION_OTHER_PROJECT"},
		{extras.ErrBadKinds, 400, "KINDS_INVALID"},
	}
	for _, t := range table {
		if errors.Is(err, t.err) {
			extrasCode(w, t.status, t.code, err.Error())
			return
		}
	}
	extrasCode(w, http.StatusBadRequest, "INVALID", err.Error())
}

func extrasUser(r *http.Request) int64 {
	u, _ := UserFrom(r.Context())
	return u.ID
}

// extrasKey reads the session named in the path.
func extrasKey(w http.ResponseWriter, r *http.Request) (extras.Key, bool) {
	k := extras.Key{Provider: r.PathValue("provider"), Session: r.PathValue("id")}
	if !extras.ValidSession(k.Provider, k.Session) {
		extrasCode(w, http.StatusNotFound, "SESSION_NOT_FOUND", "session not found")
		return k, false
	}
	return k, true
}

func extrasID(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		extrasCode(w, http.StatusNotFound, "NOT_FOUND", "not found")
		return 0, false
	}
	return id, true
}

// --- queue ---

func (ex *extrasServices) queueList(w http.ResponseWriter, r *http.Request) {
	k, ok := extrasKey(w, r)
	if !ok {
		return
	}
	items, err := ex.messages.Queue(r.Context(), extrasUser(r), k)
	if err != nil {
		extrasFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "error": ex.messages.QueueError(k), "busy": ex.activity.Busy(k)})
}

func (ex *extrasServices) queueAdd(w http.ResponseWriter, r *http.Request) {
	k, ok := extrasKey(w, r)
	if !ok {
		return
	}
	var body struct {
		Text   string   `json:"text"`
		Images []string `json:"images"`
	}
	if !readJSON(w, r, &body, 1<<20) {
		return
	}
	q, err := ex.messages.Enqueue(r.Context(), extrasUser(r), k, body.Text, body.Images)
	if err != nil {
		extrasFail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, q)
}

func (ex *extrasServices) queueOrder(w http.ResponseWriter, r *http.Request) {
	k, ok := extrasKey(w, r)
	if !ok {
		return
	}
	var body struct {
		IDs []int64 `json:"ids"`
	}
	if !readJSON(w, r, &body, 64<<10) {
		return
	}
	items, err := ex.messages.Reorder(r.Context(), extrasUser(r), k, body.IDs)
	if err != nil {
		extrasFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (ex *extrasServices) queueEdit(w http.ResponseWriter, r *http.Request) {
	id, ok := extrasID(w, r, "qid")
	if !ok {
		return
	}
	var body struct {
		Text string `json:"text"`
	}
	if !readJSON(w, r, &body, 1<<20) {
		return
	}
	q, err := ex.messages.EditQueued(r.Context(), extrasUser(r), id, body.Text)
	if err != nil {
		extrasFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, q)
}

func (ex *extrasServices) queueDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := extrasID(w, r, "qid")
	if !ok {
		return
	}
	if err := ex.messages.DeleteQueued(r.Context(), extrasUser(r), id); err != nil {
		extrasFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- scheduled ---

func (ex *extrasServices) scheduledList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	k := extras.Key{Provider: q.Get("provider"), Session: q.Get("sessionId")}
	if k.Session != "" && !extras.ValidSession(k.Provider, k.Session) {
		extrasCode(w, http.StatusNotFound, "SESSION_NOT_FOUND", "session not found")
		return
	}
	items, err := ex.messages.ScheduledFor(r.Context(), extrasUser(r), k)
	if err != nil {
		extrasFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func parseAt(w http.ResponseWriter, s string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		extrasCode(w, http.StatusBadRequest, "TIME_INVALID", "at must be an RFC 3339 time with its zone")
		return t, false
	}
	return t, true
}

func (ex *extrasServices) scheduledAdd(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Provider  string `json:"provider"`
		SessionID string `json:"sessionId"`
		Text      string `json:"text"`
		At        string `json:"at"`
	}
	if !readJSON(w, r, &body, 1<<20) {
		return
	}
	k := extras.Key{Provider: body.Provider, Session: body.SessionID}
	if !extras.ValidSession(k.Provider, k.Session) {
		extrasCode(w, http.StatusNotFound, "SESSION_NOT_FOUND", "session not found")
		return
	}
	at, ok := parseAt(w, body.At)
	if !ok {
		return
	}
	s, err := ex.messages.Schedule(r.Context(), extrasUser(r), k, body.Text, at)
	if err != nil {
		extrasFail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, s)
}

func (ex *extrasServices) scheduledEdit(w http.ResponseWriter, r *http.Request) {
	id, ok := extrasID(w, r, "sid")
	if !ok {
		return
	}
	var body struct {
		Text *string `json:"text"`
		At   *string `json:"at"`
	}
	if !readJSON(w, r, &body, 1<<20) {
		return
	}
	var at *time.Time
	if body.At != nil {
		t, ok := parseAt(w, *body.At)
		if !ok {
			return
		}
		at = &t
	}
	s, err := ex.messages.EditScheduled(r.Context(), extrasUser(r), id, body.Text, at)
	if err != nil {
		extrasFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s)
}

func (ex *extrasServices) scheduledDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := extrasID(w, r, "sid")
	if !ok {
		return
	}
	if err := ex.messages.CancelScheduled(r.Context(), extrasUser(r), id); err != nil {
		extrasFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- drafts ---

func (ex *extrasServices) draftGet(w http.ResponseWriter, r *http.Request) {
	key := r.URL.Query().Get("key")
	if key == "" || len(key) > extras.MaxDraftKey {
		extrasCode(w, http.StatusBadRequest, "INVALID", "invalid draft key")
		return
	}
	text, updated, err := ex.messages.Draft(r.Context(), extrasUser(r), key)
	if err != nil {
		extrasFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"text": text, "updatedAt": updated})
}

func (ex *extrasServices) draftPut(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Key  string `json:"key"`
		Text string `json:"text"`
	}
	if !readJSON(w, r, &body, 1<<20) {
		return
	}
	if err := ex.messages.SaveDraft(r.Context(), extrasUser(r), body.Key, body.Text); err != nil {
		extrasFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
