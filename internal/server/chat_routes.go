package server

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/coder/websocket"

	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/hookcli"
)

type chatRoutes struct {
	auth *authRoutes
	svc  *chat.Service
	db   *sql.DB // where answered questions are kept (nil: not kept)
}

func (c *chatRoutes) register(mux *http.ServeMux) {
	mux.Handle("POST /api/chat/send", c.auth.RequireUser(http.HandlerFunc(c.send)))
	mux.Handle("POST /api/chat/interrupt", c.auth.RequireUser(http.HandlerFunc(c.interrupt)))
	mux.Handle("GET /api/chat/permissions", c.auth.RequireUser(http.HandlerFunc(c.permissions)))
	mux.Handle("POST /api/chat/permissions/{id}", c.auth.RequireUser(http.HandlerFunc(c.answer)))
	mux.Handle("GET /api/sessions/{provider}/{id}/questions", c.auth.RequireUser(http.HandlerFunc(c.answeredQuestions)))
	mux.Handle("POST /api/chat/questions/{id}", c.auth.RequireUser(http.HandlerFunc(c.answerQuestion)))
	mux.Handle("POST /api/chat/clear", c.auth.RequireUser(http.HandlerFunc(c.clear)))
	mux.Handle("POST /api/chat/switch", c.auth.RequireUser(http.HandlerFunc(c.switchAgent)))
	mux.Handle("GET /api/sessions/{provider}/{id}/links", c.auth.RequireUser(http.HandlerFunc(c.links)))
	mux.Handle("GET /api/events", c.auth.RequireUser(http.HandlerFunc(c.events)))
	// Claude's hooks: only from this computer, only with the token GodCLI gave its terminals.
	mux.HandleFunc("POST /api/hooks/{event}", c.hook)
}

func (c *chatRoutes) send(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Provider     string   `json:"provider"`
		SessionID    string   `json:"sessionId"`
		Cwd          string   `json:"cwd"`
		Text         string   `json:"text"`
		Images       []string `json:"images"`
		Model        string   `json:"model"`
		Effort       string   `json:"effort"`
		EffortAuto   bool     `json:"effortAuto"`
		HandoffID    string   `json:"handoffId"`
		CodeMode     *bool    `json:"codeMode"`
		SwitchModel  bool     `json:"switchModel"`
		SwitchEffort bool     `json:"switchEffort"`
		Lang         string   `json:"lang"`
	}
	if !readJSON(w, r, &body, 2<<20) {
		return
	}
	id, term, err := c.svc.Send(r.Context(), chat.SendRequest{Provider: body.Provider, SessionID: body.SessionID, Cwd: body.Cwd,
		Text: body.Text, Images: body.Images, Model: body.Model, Effort: body.Effort, EffortAuto: body.EffortAuto, HandoffID: body.HandoffID, CodeMode: body.CodeMode,
		SwitchModel: body.SwitchModel, SwitchEffort: body.SwitchEffort, Lang: body.Lang})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"provider": body.Provider, "sessionId": id, "terminalId": term})
}

func (c *chatRoutes) interrupt(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Provider  string `json:"provider"`
		SessionID string `json:"sessionId"`
	}
	if !readJSON(w, r, &body, 4096) {
		return
	}
	if err := c.svc.Interrupt(body.Provider, body.SessionID); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (c *chatRoutes) answerQuestion(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Choice *json.RawMessage `json:"choice"`
		Text   string           `json:"text"`
		Cancel bool             `json:"cancel"`
	}
	if !readJSON(w, r, &body, 16<<10) {
		return
	}
	var a chat.Answer
	a.Text, a.Cancel = body.Text, body.Cancel
	if body.Choice != nil {
		// "yes" / "no" for the trust question and to close; a number for a menu option.
		var word string
		var n int
		switch {
		case json.Unmarshal(*body.Choice, &word) == nil && word == "yes":
			a.Yes = true
		case word == "no":
			a.No = true
		case json.Unmarshal(*body.Choice, &n) == nil:
			a.Choice = &n
		default:
			writeError(w, http.StatusBadRequest, "choice must be yes, no or an option number")
			return
		}
	}
	if err := c.svc.AnswerQuestion(r.PathValue("id"), a); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (c *chatRoutes) clear(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Provider  string `json:"provider"`
		SessionID string `json:"sessionId"`
		Cwd       string `json:"cwd"`
	}
	if !readJSON(w, r, &body, 4096) {
		return
	}
	if err := c.svc.Clear(r.Context(), body.Provider, body.SessionID, body.Cwd); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (c *chatRoutes) switchAgent(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Provider   string `json:"provider"`
		SessionID  string `json:"sessionId"`
		Cwd        string `json:"cwd"`
		ToProvider string `json:"toProvider"`
		Mode       string `json:"mode"`
	}
	if !readJSON(w, r, &body, 4096) {
		return
	}
	id, text, err := c.svc.Switch(r.Context(), body.Provider, body.SessionID, body.Cwd, body.ToProvider, body.Mode)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, chat.ErrBusy) {
			status = http.StatusConflict
		}
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"handoffId": id, "handoff": text})
}

func (c *chatRoutes) links(w http.ResponseWriter, r *http.Request) {
	prev, next, err := c.svc.Links(r.Context(), r.PathValue("provider"), r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the links")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"previous": prev, "next": next})
}

func (c *chatRoutes) permissions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	writeJSON(w, http.StatusOK, c.svc.Permissions.ForSession(q.Get("provider"), q.Get("sessionId")))
}

func (c *chatRoutes) answer(w http.ResponseWriter, r *http.Request) {
	var body permissionAnswer
	if !readJSON(w, r, &body, 1<<20) {
		return
	}
	if !answerPermission(r.Context(), c.svc, c.db, r.PathValue("id"), body) {
		writeError(w, http.StatusNotFound, "the request is no longer open")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type permissionAnswer struct {
	Allow        bool            `json:"allow"`
	UpdatedInput json.RawMessage `json:"updatedInput"`
	AlwaysAllow  bool            `json:"alwaysAllow"`
	Message      string          `json:"message"`
}

// answerPermission gives the person's answer to an open request; false when it is no longer open.
func answerPermission(ctx context.Context, svc *chat.Service, db *sql.DB, id string, body permissionAnswer) bool {
	req, ok := svc.Permissions.Get(id)
	if !ok {
		return false
	}
	if req.Later {
		text := body.Message
		if body.Allow {
			text = chat.LaterAnswer(req, body.UpdatedInput)
		}
		answeredAt := time.Now()
		// Not cut by the page going away: a closed session takes a while to start.
		if err := svc.AnswerLater(context.WithoutCancel(ctx), id, text); err != nil {
			return false
		}
		if body.Allow {
			// Its card goes where the answer came, not back where the question was asked.
			req.CreatedAt = answeredAt
			saveAnswered(ctx, db, req, body.UpdatedInput)
		}
		return true
	}
	d := &chat.Decision{Behavior: "deny", Message: body.Message}
	if body.Allow {
		d = &chat.Decision{Behavior: "allow"}
		if len(body.UpdatedInput) > 0 && string(body.UpdatedInput) != "null" {
			d.UpdatedInput = body.UpdatedInput
		}
		if body.AlwaysAllow {
			d.UpdatedPermissions = chat.AlwaysAllowRules(req)
		}
	} else if d.Message == "" {
		d.Message = "Negato dall'utente da GodCLI"
	}
	if _, ok := svc.Permissions.Answer(id, d); ok && body.Allow {
		saveAnswered(ctx, db, req, body.UpdatedInput)
	}
	return true
}

// events is the live channel of one interface: it says which session it shows,
// and receives that session's new messages, every permission card and activity.
func (c *chatRoutes) events(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true, CompressionMode: websocket.CompressionContextTakeover})
	if err != nil {
		return
	}
	conn.SetReadLimit(64 << 10)
	defer conn.CloseNow()
	client, disconnect := c.svc.Bus.Connect()
	defer disconnect()
	if isLoopback(r) {
		client.SetLocal()
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	go func() {
		defer cancel()
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var msg struct {
				Type      string `json:"type"`
				Provider  string `json:"provider"`
				SessionID string `json:"sessionId"`
				// Side: the session of a chat beside the first one, which stays in view.
				Side bool `json:"side"`
			}
			if json.Unmarshal(data, &msg) == nil && msg.Type == "watch" {
				if msg.Side {
					client.WatchSide(msg.Provider, msg.SessionID)
				} else {
					client.Watch(msg.Provider, msg.SessionID)
				}
				c.svc.ShowQuestion(client, msg.Provider, msg.SessionID)
			}
		}
	}()
	ping := time.NewTicker(30 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case data, ok := <-client.Out:
			if !ok {
				conn.Close(websocket.StatusPolicyViolation, "too slow")
				return
			}
			wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
			err := conn.Write(wctx, websocket.MessageText, data)
			wcancel()
			if err != nil {
				return
			}
		case <-ping.C:
			pctx, pcancel := context.WithTimeout(ctx, 10*time.Second)
			err := conn.Ping(pctx)
			pcancel()
			if err != nil {
				return
			}
		}
	}
}

func (c *chatRoutes) hook(w http.ResponseWriter, r *http.Request) {
	token := r.Header.Get(hookcli.TokenHeader)
	if !isLoopback(r) || subtle.ConstantTimeCompare([]byte(token), []byte(c.svc.HookToken())) != 1 {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "the body must be sent as application/json")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		return
	}
	var input map[string]any
	if json.Unmarshal(raw, &input) != nil {
		writeError(w, http.StatusBadRequest, "invalid hook input")
		return
	}
	out := c.svc.HandleHook(r.Context(), r.PathValue("event"), input)
	if len(out) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(out)
}