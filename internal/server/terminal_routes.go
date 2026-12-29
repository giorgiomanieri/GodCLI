package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/coder/websocket"

	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/terminals"
)

type terminalRoutes struct {
	auth *authRoutes
	mgr  *terminals.Manager
	// chat gives a Claude or Codex terminal its account (nil: the CLI's own).
	chat *chat.Service
}

func (t *terminalRoutes) register(mux *http.ServeMux) {
	mux.Handle("GET /api/terminals", t.auth.RequireUser(http.HandlerFunc(t.list)))
	mux.Handle("POST /api/cloud/teleport", t.auth.RequireUser(http.HandlerFunc(t.teleport)))
	mux.Handle("POST /api/cloud/send", t.auth.RequireUser(http.HandlerFunc(t.cloudSend)))
	mux.Handle("POST /api/terminals", t.auth.RequireUser(http.HandlerFunc(t.start)))
	mux.Handle("DELETE /api/terminals/{id}", t.auth.RequireUser(http.HandlerFunc(t.kill)))
	mux.Handle("GET /api/terminals/{id}/ws", t.auth.RequireUser(http.HandlerFunc(t.attach)))
}

type terminalInfo struct {
	ID       string    `json:"id"`
	Kind     string    `json:"kind"`
	Dir      string    `json:"dir"`
	Started  time.Time `json:"started"`
	Exited   bool      `json:"exited"`
	ExitCode int       `json:"exitCode"`
}

func info(term *terminals.Terminal) terminalInfo {
	exited, code := term.Exited()
	return terminalInfo{ID: term.ID, Kind: string(term.Kind), Dir: term.Dir, Started: term.Started, Exited: exited, ExitCode: code}
}

func (t *terminalRoutes) list(w http.ResponseWriter, r *http.Request) {
	out := []terminalInfo{}
	for _, term := range t.mgr.List() {
		out = append(out, info(term))
	}
	writeJSON(w, http.StatusOK, out)
}

func (t *terminalRoutes) start(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Kind   string `json:"kind"`
		Dir    string `json:"dir"`
		Resume string `json:"resume"`
		Cols   uint16 `json:"cols"`
		Rows   uint16 `json:"rows"`
	}
	if !readJSON(w, r, &body, 4096) {
		return
	}
	req := terminals.Request{Kind: terminals.Kind(body.Kind), Dir: body.Dir, Resume: body.Resume, Cols: body.Cols, Rows: body.Rows}
	if t.chat != nil {
		req.Env = t.chat.TerminalEnv(r.Context(), body.Kind, body.Resume)
		req.Model = t.chat.SessionModel(r.Context(), body.Kind, body.Resume)
		if body.Kind == "codex" {
			req.CodexConfig = t.chat.TerminalCodexConfig(req.Env)
		}
	}
	term, err := t.mgr.Start(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if t.chat != nil && body.Resume != "" {
		t.chat.WatchTerminal(body.Kind, body.Resume, term.ID, body.Dir)
	}
	writeJSON(w, http.StatusOK, info(term))
}

func (t *terminalRoutes) kill(w http.ResponseWriter, r *http.Request) {
	if err := t.mgr.Kill(r.PathValue("id")); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// clientMessage is what a viewer sends: keystrokes, or its new size.
type clientMessage struct {
	Type string `json:"type"`
	Data string `json:"data"`
	Cols uint16 `json:"cols"`
	Rows uint16 `json:"rows"`
}

// attach streams a terminal to one viewer: the recent screen first, then live
// output as binary frames; the viewer's keystrokes and size come back as JSON.
func (t *terminalRoutes) attach(w http.ResponseWriter, r *http.Request) {
	term, err := t.mgr.Get(r.PathValue("id"))
	if errors.Is(err, terminals.ErrNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	// The origin was already checked by sameOrigin; the library check would refuse the phone app.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true, CompressionMode: websocket.CompressionContextTakeover})
	if err != nil {
		return
	}
	conn.SetReadLimit(1 << 20)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer conn.CloseNow()

	sub, unsubscribe := term.Hub.Subscribe()
	defer unsubscribe()

	go func() {
		defer cancel()
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var msg clientMessage
			if json.Unmarshal(data, &msg) != nil {
				continue
			}
			switch msg.Type {
			case "input":
				_, _ = term.Write([]byte(msg.Data))
			case "resize":
				if msg.Cols > 0 && msg.Rows > 0 && msg.Cols <= 1000 && msg.Rows <= 1000 {
					_ = term.Resize(msg.Cols, msg.Rows)
				}
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return
		case p, ok := <-sub.C:
			if !ok {
				exited, code := term.Exited()
				reason := "lagged"
				if !sub.Lagged() {
					reason = "ended"
				}
				msg, _ := json.Marshal(map[string]any{"type": "closed", "reason": reason, "exited": exited, "exitCode": code})
				_ = conn.Write(ctx, websocket.MessageText, msg)
				conn.Close(websocket.StatusNormalClosure, reason)
				return
			}
			wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
			err := conn.Write(wctx, websocket.MessageBinary, p)
			wcancel()
			if err != nil {
				return
			}
		}
	}
}
