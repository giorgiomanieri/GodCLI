package server

import (
	"errors"
	"net/http"

	"github.com/giorgiomanieri/godcli/internal/desktop"
)

// Desktop is the program on this computer (desktop.Service).
type Desktop interface {
	Info() desktop.Info
	Install() (string, error)
	Reveal(path string) error
	Relaunch(exe string)
}

// desktopRoutes: GET works everywhere but through the tunnel (the gate refuses
// it), changes only from this computer.
type desktopRoutes struct {
	auth *authRoutes
	svc  Desktop
}

func (d *desktopRoutes) register(mux *http.ServeMux) {
	mux.Handle("GET /api/desktop", d.auth.RequireUser(http.HandlerFunc(d.info)))
	mux.Handle("POST /api/desktop/install", d.auth.RequireUser(d.local(d.install)))
	mux.Handle("POST /api/desktop/reveal", d.auth.RequireUser(d.local(d.reveal)))
}

func (d *desktopRoutes) local(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fromTunnel(r) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if !isLoopback(r) {
			writeError(w, http.StatusForbidden, "only on this computer")
			return
		}
		if d.svc == nil || !d.svc.Info().Available {
			writeCoded(w, http.StatusNotFound, "DESKTOP_UNAVAILABLE", "Only in the GodCLI window on Windows.")
			return
		}
		h(w, r)
	})
}

func (d *desktopRoutes) info(w http.ResponseWriter, r *http.Request) {
	if fromTunnel(r) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if d.svc == nil {
		writeJSON(w, http.StatusOK, desktop.Info{})
		return
	}
	writeJSON(w, http.StatusOK, d.svc.Info())
}

func (d *desktopRoutes) install(w http.ResponseWriter, r *http.Request) {
	exe, err := d.svc.Install()
	switch {
	case errors.Is(err, desktop.ErrAlreadyInstalled):
		writeCoded(w, http.StatusConflict, "ALREADY_INSTALLED", "GodCLI is already installed.")
		return
	case err != nil:
		writeCoded(w, http.StatusInternalServerError, "INSTALL_FAILED", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"restarting": true})
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	go d.svc.Relaunch(exe)
}

func (d *desktopRoutes) reveal(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
	}
	if !readJSON(w, r, &body, 8192) {
		return
	}
	switch err := d.svc.Reveal(body.Path); {
	case errors.Is(err, desktop.ErrNotFound):
		writeCoded(w, http.StatusNotFound, "PATH_NOT_FOUND", "The file or folder does not exist.")
	case errors.Is(err, desktop.ErrBadPath):
		writeCoded(w, http.StatusBadRequest, "PATH_INVALID", "Not an absolute path.")
	case err != nil:
		writeError(w, http.StatusInternalServerError, "Explorer did not open")
	default:
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}
