package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/giorgiomanieri/godcli/internal/extras"
)

// --- API keys ---

func (ex *extrasServices) keysList(w http.ResponseWriter, r *http.Request) {
	list, err := ex.keys.List(r.Context(), extrasUser(r))
	if err != nil {
		extrasFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": list})
}

func (ex *extrasServices) keysCreate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name     string   `json:"name"`
		Projects []string `json:"projects"`
	}
	if !readJSON(w, r, &body, 64<<10) {
		return
	}
	k, secret, err := ex.keys.Create(r.Context(), extrasUser(r), body.Name, body.Projects)
	if err != nil {
		extrasFail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"key": k, "secret": secret})
}

func (ex *extrasServices) keysUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := extrasID(w, r, "kid")
	if !ok {
		return
	}
	var p extras.KeyPatch
	if !readJSON(w, r, &p, 64<<10) {
		return
	}
	k, err := ex.keys.Update(r.Context(), extrasUser(r), id, p)
	if err != nil {
		extrasFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, k)
}

func (ex *extrasServices) keysDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := extrasID(w, r, "kid")
	if !ok {
		return
	}
	if err := ex.keys.Delete(r.Context(), extrasUser(r), id); err != nil {
		extrasFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- webhooks ---

func (ex *extrasServices) hooksList(w http.ResponseWriter, r *http.Request) {
	list, err := ex.webhooks.List(r.Context(), extrasUser(r))
	if err != nil {
		extrasFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"webhooks": list, "kinds": extras.WebhookKinds})
}

func (ex *extrasServices) hooksCreate(w http.ResponseWriter, r *http.Request) {
	var in extras.WebhookInput
	if !readJSON(w, r, &in, 16<<10) {
		return
	}
	h, secret, err := ex.webhooks.Create(r.Context(), extrasUser(r), in)
	if err != nil {
		extrasFail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"webhook": h, "secret": secret})
}

func (ex *extrasServices) hooksUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := extrasID(w, r, "wid")
	if !ok {
		return
	}
	var in extras.WebhookInput
	if !readJSON(w, r, &in, 16<<10) {
		return
	}
	h, secret, err := ex.webhooks.Update(r.Context(), extrasUser(r), id, in)
	if err != nil {
		extrasFail(w, err)
		return
	}
	out := map[string]any{"webhook": h}
	if secret != "" {
		out["secret"] = secret
	}
	writeJSON(w, http.StatusOK, out)
}

func (ex *extrasServices) hooksDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := extrasID(w, r, "wid")
	if !ok {
		return
	}
	if err := ex.webhooks.Delete(r.Context(), extrasUser(r), id); err != nil {
		extrasFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (ex *extrasServices) hooksTest(w http.ResponseWriter, r *http.Request) {
	id, ok := extrasID(w, r, "wid")
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	d, err := ex.webhooks.Test(ctx, extrasUser(r), id)
	if err != nil {
		extrasFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

// --- agent API ---

func bearer(r *http.Request) (string, error) {
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, "Bearer ") {
		return "", errNoBearer
	}
	return strings.TrimSpace(strings.TrimPrefix(h, "Bearer ")), nil
}

func (ex *extrasServices) withKey(w http.ResponseWriter, r *http.Request, h func(http.ResponseWriter, *http.Request, extras.APIKey)) {
	secret, err := bearer(r)
	if err != nil {
		w.Header().Set("WWW-Authenticate", `Bearer realm="GodCLI"`)
		extrasCode(w, http.StatusUnauthorized, "API_KEY_REQUIRED", "send the API key as Authorization: Bearer <key>")
		return
	}
	key, err := ex.keys.Authenticate(r.Context(), secret)
	if err != nil {
		if errors.Is(err, extras.ErrBadKey) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="GodCLI", error="invalid_token"`)
		}
		extrasFail(w, err)
		return
	}
	h(w, r, key)
}

func (ex *extrasServices) agentCapabilities(w http.ResponseWriter, r *http.Request, key extras.APIKey) {
	writeJSON(w, http.StatusOK, map[string]any{
		"providers": []string{"claude", "codex"}, "maxConcurrentRuns": extras.MaxRuns, "requestsPerMinute": extras.KeyRatePerMin,
		"maxMessageLength": extras.MaxText, "restrictedToProjects": len(key.Projects) > 0,
		"permissions": "the agent asks in GodCLI, as in a chat turn: nothing is approved by the API",
	})
}

func (ex *extrasServices) agentProjects(w http.ResponseWriter, r *http.Request, key extras.APIKey) {
	list, err := ex.runs.AllowedProjects(r.Context(), key)
	if err != nil {
		extrasFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"projects": list})
}

func (ex *extrasServices) agentStart(w http.ResponseWriter, r *http.Request, key extras.APIKey) {
	if ex.sender == nil {
		extrasCode(w, http.StatusServiceUnavailable, "CHAT_UNAVAILABLE", "the chat is not available")
		return
	}
	var req extras.RunRequest
	if !readJSON(w, r, &req, 1<<20) {
		return
	}
	if req.SessionID != "" && !extras.ValidSession(req.Provider, req.SessionID) {
		if req.Provider == "" {
			extrasCode(w, http.StatusBadRequest, "PROVIDER_INVALID", "a sessionId needs its provider")
			return
		}
		extrasCode(w, http.StatusNotFound, "SESSION_NOT_FOUND", "session not found")
		return
	}
	run, err := ex.runs.Start(r.Context(), key, req)
	if err != nil {
		extrasFail(w, err)
		return
	}
	status := http.StatusAccepted
	if run.Status == "failed" {
		status = http.StatusBadGateway
	}
	writeJSON(w, status, run)
}

func (ex *extrasServices) agentRun(w http.ResponseWriter, r *http.Request, key extras.APIKey) {
	run, ok := ex.runs.Get(key, r.PathValue("rid"))
	if !ok {
		extrasCode(w, http.StatusNotFound, "RUN_NOT_FOUND", "run not found")
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (ex *extrasServices) agentSession(w http.ResponseWriter, r *http.Request, key extras.APIKey) {
	k, ok := extrasKey(w, r)
	if !ok {
		return
	}
	if ex.sender == nil {
		extrasCode(w, http.StatusServiceUnavailable, "CHAT_UNAVAILABLE", "the chat is not available")
		return
	}
	st, err := ex.runs.Status(r.Context(), key, k.Provider, k.Session)
	if err != nil {
		extrasFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}
