package server

import (
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
)

// openRoutes opens web links in the computer's own browser, for the window on
// this computer (sign-in pages, for instance). Phones open links themselves.
type openRoutes struct{ auth *authRoutes }

func (o *openRoutes) register(mux *http.ServeMux) {
	mux.Handle("POST /api/open", o.auth.RequireUser(http.HandlerFunc(o.open)))
}

func (o *openRoutes) open(w http.ResponseWriter, r *http.Request) {
	if !isLoopback(r) {
		writeError(w, http.StatusForbidden, "only on this computer")
		return
	}
	var body struct {
		URL string `json:"url"`
	}
	if !readJSON(w, r, &body, 8192) {
		return
	}
	u, err := url.Parse(body.URL)
	if err != nil || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"))) || u.Host == "" {
		writeError(w, http.StatusBadRequest, "only web addresses")
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u.String())
	case "darwin":
		cmd = exec.Command("open", u.String())
	default:
		cmd = exec.Command("xdg-open", u.String())
	}
	if err := cmd.Start(); err != nil {
		writeError(w, http.StatusInternalServerError, "could not open the browser")
		return
	}
	go cmd.Wait()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
