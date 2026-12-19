package server

import "net/http"

// registerExtras registers the routes of the extras block (scheduled and queued messages, side questions, voice, work queue, API keys).
func registerExtras(mux *http.ServeMux, a *authRoutes, d Deps) {}
