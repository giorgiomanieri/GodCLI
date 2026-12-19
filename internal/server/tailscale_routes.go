package server

import "net/http"

// registerTailscale registers the routes of the Tailscale block (remote access over Tailscale).
func registerTailscale(mux *http.ServeMux, a *authRoutes, d Deps) {}
