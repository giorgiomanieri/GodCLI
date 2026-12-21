package server

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/transcript"
)

// registerMessages registers the actions on one message of a conversation:
// fork from it (or duplicate the whole conversation) and edit-and-resend.
func registerMessages(mux *http.ServeMux, a *authRoutes, svc *chat.Service) {
	mux.Handle("POST /api/chat/fork", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Provider  string `json:"provider"`
			SessionID string `json:"sessionId"`
			AnchorID  string `json:"anchorId"`
			Cwd       string `json:"cwd"`
		}
		if !readJSON(w, r, &body, 4096) {
			return
		}
		id, err := svc.Fork(r.Context(), body.Provider, body.SessionID, body.AnchorID, body.Cwd)
		if err != nil {
			writeError(w, messageErrorStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"provider": body.Provider, "sessionId": id})
	})))
	mux.Handle("POST /api/chat/edit", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Provider  string   `json:"provider"`
			SessionID string   `json:"sessionId"`
			Cwd       string   `json:"cwd"`
			AnchorID  string   `json:"anchorId"`
			Text      string   `json:"text"`
			Images    []string `json:"images"`
			Model     string   `json:"model"`
			Effort    string   `json:"effort"`
			// Sent by the composer as for /chat/send: "Auto" effort, and two fields an edit of
			// an existing session does not use, accepted so the body is not refused.
			EffortAuto bool            `json:"effortAuto"`
			HandoffID  string          `json:"handoffId"`
			CodeMode   json.RawMessage `json:"codeMode"`
		}
		if !readJSON(w, r, &body, 2<<20) {
			return
		}
		id, term, err := svc.Edit(r.Context(), chat.EditRequest{Provider: body.Provider, SessionID: body.SessionID, Cwd: body.Cwd,
			Anchor: body.AnchorID, Text: body.Text, Images: body.Images, Model: body.Model, Effort: body.Effort, EffortAuto: body.EffortAuto})
		if err != nil {
			writeError(w, messageErrorStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"provider": body.Provider, "sessionId": id, "terminalId": term, "previousSessionId": body.SessionID})
	})))
}

// messageErrorStatus: a message gone or a busy session is a conflict, the rest a bad request.
func messageErrorStatus(err error) int {
	switch {
	case errors.Is(err, transcript.ErrAnchorNotFound), errors.Is(err, transcript.ErrNotFirstPrompt),
		errors.Is(err, transcript.ErrNoTurn), errors.Is(err, chat.ErrBusy):
		return http.StatusConflict
	}
	return http.StatusBadRequest
}
