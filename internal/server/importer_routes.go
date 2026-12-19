package server

import "net/http"

// registerImporter registers the routes of the import block (data from CodeCLI and CloudCLI).
func registerImporter(mux *http.ServeMux, a *authRoutes, d Deps) {}
