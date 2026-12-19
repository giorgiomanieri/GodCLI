package server

import (
	"context"
	"net/http"

	"github.com/giorgiomanieri/godcli/internal/phones"
	"github.com/giorgiomanieri/godcli/internal/tailscale"
)

// registerTailscale registers the routes of the Tailscale block (remote access
// over Tailscale, docs/TAILSCALE.md). Tailscale leads to a loopback listener of
// its own, behind the same phone gate as the Cloudflare tunnel.
func registerTailscale(mux *http.ServeMux, a *authRoutes, d Deps) {
	if d.Remote == nil || d.Remote.Phones == nil || d.DataDir == "" {
		return
	}
	ctx := d.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	svc := tailscale.New(d.DataDir)
	// The same chain server.New returns, the mux complete by the time a request comes.
	svc.Attach(ctx, tailscaleGate(d.Remote.Phones, secure(sameOrigin(mux))))
	(&tailscaleRoutes{auth: a, svc: svc, phones: d.Remote.Phones}).register(mux)
}

// tailscaleService is what the routes use of tailscale.Service; tests replace it.
type tailscaleService interface {
	Status() tailscale.Status
	Enable() (tailscale.Status, error)
	Disable() (tailscale.Status, error)
}

type tailscaleRoutes struct {
	auth   *authRoutes
	svc    tailscaleService
	phones *phones.Service
}

func (tr *tailscaleRoutes) register(mux *http.ServeMux) {
	// Settings of this computer: through a gate they do not exist (also a phone's GET).
	user := func(h http.HandlerFunc) http.Handler {
		return tr.auth.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if fromTunnel(r) {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			h(w, r)
		}))
	}
	mux.Handle("GET /api/remote/tailscale", user(func(w http.ResponseWriter, r *http.Request) { writeJSON(w, http.StatusOK, tr.svc.Status()) }))
	mux.Handle("POST /api/remote/tailscale/enable", user(tr.action(tr.svc.Enable)))
	mux.Handle("POST /api/remote/tailscale/disable", user(tr.action(tr.svc.Disable)))
	mux.Handle("POST /api/remote/tailscale/pairing", user(tr.pairing))
}

func writeTailscaleErr(w http.ResponseWriter, err error) {
	if e, ok := tailscale.AsError(err); ok {
		writeCoded(w, e.Status, e.Code, e.Message)
		return
	}
	writeErr(w, err)
}

func (tr *tailscaleRoutes) action(do func() (tailscale.Status, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		st, err := do()
		if err != nil {
			writeTailscaleErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, st)
	}
}

// pairing is the QR code's link with Tailscale's address of this computer.
func (tr *tailscaleRoutes) pairing(w http.ResponseWriter, r *http.Request) {
	st := tr.svc.Status()
	if st.State != "on" || st.Hostname == "" {
		writeTailscaleErr(w, tailscale.ErrNotOn)
		return
	}
	u, _ := UserFrom(r.Context())
	uri, expires, err := tr.phones.CreatePairingAt(u.ID, st.Hostname)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"uri": uri, "expiresAt": expires.UnixMilli()})
}
