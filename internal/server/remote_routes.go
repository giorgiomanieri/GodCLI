package server

import (
	"net/http"
	"strings"

	"github.com/giorgiomanieri/godcli/internal/phones"
	"github.com/giorgiomanieri/godcli/internal/remote"
)

// Remote is what remote access needs; nil turns it off.
type Remote struct {
	Tunnel   *remote.Tunnel
	Phones   *phones.Service
	Notifier *phones.Notifier
	VAPID    *phones.VAPID
}

type remoteRoutes struct {
	auth *authRoutes
	r    *Remote
}

func writeCoded(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{"error": message, "code": code})
}

// writeErr answers a service's refusal with its code, anything else as a 500.
func writeErr(w http.ResponseWriter, err error) {
	if e, ok := remote.AsError(err); ok {
		writeCoded(w, e.Status, e.Code, e.Message)
		return
	}
	if e, ok := phones.AsError(err); ok {
		writeCoded(w, e.Status, e.Code, e.Message)
		return
	}
	writeError(w, http.StatusInternalServerError, "internal error")
}

func (rr *remoteRoutes) register(mux *http.ServeMux) {
	user := func(h http.HandlerFunc) http.Handler { return rr.auth.RequireUser(rr.local(h)) }
	mux.Handle("GET /api/remote/tunnel", user(func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, rr.r.Tunnel.Status()) }))
	mux.Handle("POST /api/remote/tunnel/install", user(rr.tunnelAction(func(*http.Request) (remote.Status, error) { return rr.r.Tunnel.Install() })))
	mux.Handle("POST /api/remote/tunnel/signin", user(rr.signIn))
	mux.Handle("POST /api/remote/tunnel/address", user(rr.address))
	mux.Handle("POST /api/remote/tunnel/enable", user(rr.tunnelAction(func(*http.Request) (remote.Status, error) { return rr.r.Tunnel.Enable() })))
	mux.Handle("POST /api/remote/tunnel/disable", user(rr.tunnelAction(func(*http.Request) (remote.Status, error) { return rr.r.Tunnel.Disable() })))
	mux.Handle("DELETE /api/remote/tunnel", user(rr.tunnelAction(func(*http.Request) (remote.Status, error) { return rr.r.Tunnel.Remove() })))

	mux.Handle("GET /api/phones", user(rr.list))
	mux.Handle("POST /api/phones/pairing", user(rr.pairing))
	mux.Handle("DELETE /api/phones/{id}", user(rr.disconnect))
	mux.Handle("POST /api/phones/test", user(rr.test))

	// For the app, through the tunnel only.
	mux.HandleFunc("POST /api/phones/claim", rr.claim)
	mux.HandleFunc("GET /api/phones/self", rr.self)
	mux.HandleFunc("PUT /api/phones/push", rr.push)
}

// local keeps the settings to the computer: through the tunnel they do not exist.
// writeLocalOnly refuses a setting of this computer asked through the remote
// gate: changing remote access from a phone could cut the link it uses.
func writeLocalOnly(w http.ResponseWriter) {
	writeCoded(w, http.StatusForbidden, "REMOTE_LOCAL_ONLY", "remote access is set up on the computer")
}

func (rr *remoteRoutes) local(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if fromTunnel(r) {
			writeLocalOnly(w)
			return
		}
		h(w, r)
	}
}

func (rr *remoteRoutes) tunnelAction(do func(*http.Request) (remote.Status, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		st, err := do(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, st)
	}
}

func (rr *remoteRoutes) signIn(w http.ResponseWriter, r *http.Request) {
	var body struct {
		UseOtherDomain bool `json:"useOtherDomain"`
	}
	if r.ContentLength != 0 && !readJSON(w, r, &body, 1024) {
		return
	}
	rr.tunnelAction(func(*http.Request) (remote.Status, error) { return rr.r.Tunnel.SignIn(body.UseOtherDomain) })(w, r)
}

func (rr *remoteRoutes) address(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &body, 1024) {
		return
	}
	rr.tunnelAction(func(*http.Request) (remote.Status, error) { return rr.r.Tunnel.CreateAddress(body.Name) })(w, r)
}

func (rr *remoteRoutes) list(w http.ResponseWriter, r *http.Request) {
	u, _ := UserFrom(r.Context())
	list, err := rr.r.Phones.List(r.Context(), u.ID)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (rr *remoteRoutes) pairing(w http.ResponseWriter, r *http.Request) {
	u, _ := UserFrom(r.Context())
	uri, expires, err := rr.r.Phones.CreatePairing(u.ID)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"uri": uri, "expiresAt": expires.UnixMilli()})
}

func (rr *remoteRoutes) disconnect(w http.ResponseWriter, r *http.Request) {
	u, _ := UserFrom(r.Context())
	id := r.PathValue("id")
	if len(id) != 32 || strings.Trim(id, "0123456789abcdef") != "" {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := rr.r.Phones.Disconnect(r.Context(), u.ID, id); err != nil {
		writeErr(w, err)
		return
	}
	rr.list(w, r)
}

func (rr *remoteRoutes) test(w http.ResponseWriter, r *http.Request) {
	var m phones.Message
	m.Title = "GodCLI"
	m.Body = "Le notifiche arrivano su questo telefono."
	m.Data.Tag = "godcli:test"
	writeJSON(w, http.StatusOK, map[string]int{"sent": rr.r.Notifier.Send(r.Context(), m)})
}

func (rr *remoteRoutes) claim(w http.ResponseWriter, r *http.Request) {
	if !fromTunnel(r) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	var body struct {
		Code string `json:"code"`
		Name string `json:"name"`
	}
	if !readJSON(w, r, &body, 2048) {
		return
	}
	// Cloudflare names the device that called, and replaces what the caller says.
	address := r.Header.Get("Cf-Connecting-Ip")
	if address == "" {
		address = clientIP(r)
	}
	key, id, err := rr.r.Phones.Claim(r.Context(), body.Code, body.Name, address)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]string{"key": key, "phoneId": id}})
}

func (rr *remoteRoutes) self(w http.ResponseWriter, r *http.Request) {
	if _, ok := phoneFrom(r); !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]string{"vapidPublicKey": rr.r.VAPID.PublicKey()}})
}

func (rr *remoteRoutes) push(w http.ResponseWriter, r *http.Request) {
	p, ok := phoneFrom(r)
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	var body struct {
		Endpoint string `json:"endpoint"`
		Keys     struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
		CanDismiss bool `json:"canDismiss"`
	}
	if !readJSON(w, r, &body, 4096) {
		return
	}
	if err := rr.r.Phones.SavePush(r.Context(), p.PhoneID, body.Endpoint, body.Keys.P256dh, body.Keys.Auth, body.CanDismiss); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]bool{"saved": true}})
}
