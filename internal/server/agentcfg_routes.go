package server

import "net/http"

// registerAgentConfig registers the routes of the agents block (accounts, permissions, MCP, skills, Code Mode, mods, plugins).
func registerAgentConfig(mux *http.ServeMux, a *authRoutes, d Deps) {}
