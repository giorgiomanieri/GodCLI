package server

import (
	"errors"
	"net/http"

	"github.com/giorgiomanieri/godcli/internal/chat"
)

// registerChatTools registers the chat session tools' routes. Export needs none: the
// interface reads the whole transcript with GET /api/sessions/{provider}/{id}/messages?limit=-1.
func registerChatTools(mux *http.ServeMux, a *authRoutes, d Deps) {
	if d.Chat == nil {
		return
	}
	ct := &chatToolRoutes{bg: d.Chat}
	mux.Handle("POST /api/chat/background", a.RequireUser(http.HandlerFunc(ct.background)))
}

// backgrounder is the part of the chat service the tools use.
type backgrounder interface {
	SendToBackground(provider, sessionID string) error
}

type chatToolRoutes struct {
	bg backgrounder
}

// background moves the session's running Bash command or agent to the background (Ctrl+B in Claude Code).
func (ct *chatToolRoutes) background(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Provider  string `json:"provider"`
		SessionID string `json:"sessionId"`
	}
	if !readJSON(w, r, &body, 4096) {
		return
	}
	if body.Provider == "" || body.SessionID == "" {
		writeError(w, http.StatusBadRequest, "provider and sessionId are required")
		return
	}
	err := ct.bg.SendToBackground(body.Provider, body.SessionID)
	switch {
	case errors.Is(err, chat.ErrNoBackground):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, chat.ErrNotRunning):
		writeError(w, http.StatusConflict, err.Error())
	case err != nil:
		writeError(w, http.StatusInternalServerError, "could not reach the session's terminal")
	default:
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}
