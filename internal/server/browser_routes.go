package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/browser"
	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/mcpsessions"
)

// The browser block: GodCLI's browser MCP server ("godcli mcp-browser", package
// mcpbrowser) and the Browser panel. The contract is docs/BROWSER.md. Through the
// tunnel a phone can watch the sessions and stop them, nothing else.

const (
	browserBodyLimit = 64 << 10
	browserIdleMin   = 5
	browserIdleMax   = 240
)

type browserSettings struct {
	Enabled     bool `json:"enabled"`
	Visible     bool `json:"visible"`
	IdleMinutes int  `json:"idleMinutes"`
}

// On from the start: without it no agent has the browser tools, not even with the Chrome extension there.
var browserDefaults = browserSettings{Enabled: true, IdleMinutes: 30}

type browserRoutes struct {
	auth    *authRoutes
	db      *sql.DB
	mgr     *browser.Manager
	dataDir string
	// hookToken and sessionOf come from the chat service (nil without one: no MCP calls).
	hookToken func() string
	sessionOf func(terminalID string) (provider, sessionID string, ok bool)
	// apply puts the browser MCP server in the sessions' MCP config, or takes it out.
	apply func(enabled bool)
	find  func() (string, error)
	// port is GodCLI's own, for the Chrome extension.
	port int

	mu  sync.Mutex
	cur browserSettings
}

// registerBrowser registers the routes of the browser block (the browser MCP server and its panel).
func registerBrowser(mux *http.ServeMux, a *authRoutes, d Deps) *browser.Bridge {
	if d.DB == nil || d.DataDir == "" {
		return nil
	}
	b := newBrowserRoutes(a, d.DB, d.DataDir)
	if d.Chat != nil {
		b.hookToken = d.Chat.HookToken
		b.port = portOfURL(d.Chat.HookURL())
		b.refreshExtension()
		b.sessionOf = d.Chat.SessionOfTerminal
		if d.Ctx != nil {
			go followBus(d.Ctx, d.Chat.Bus, b.answersEnd)
		}
		if d.Catalog != nil {
			c := d.Chat
			b.apply = func(on bool) {
				mcpsessions.SetBrowser(on)
				exe, err := os.Executable()
				if err != nil {
					return
				}
				path, err := mcpsessions.WriteClaudeConfig(d.DataDir, exe)
				if err != nil {
					log.Printf("browser MCP: %v", err)
					return
				}
				c.SetMCP(chat.MCPLaunch{ClaudeConfig: path, CodexConfig: mcpsessions.CodexConfig(exe)})
			}
			if b.settings().Enabled {
				b.apply(true)
			}
		}
	}
	if d.Ctx != nil {
		go b.mgr.Run(d.Ctx)
	}
	b.register(mux)
	return b.mgr.Bridge
}

// answersEnd closes, in the person's Chrome, the tabs a session opened once its answer is over.
func (b *browserRoutes) answersEnd(events <-chan []byte) {
	for data := range events {
		var e struct {
			Type, Provider, SessionID, State string
			Closed                           bool
		}
		if json.Unmarshal(data, &e) == nil && e.Type == "activity" && (e.State == "idle" || e.Closed) {
			b.mgr.Bridge.Done(e.Provider + " " + e.SessionID)
		}
	}
}

func newBrowserRoutes(a *authRoutes, db *sql.DB, dataDir string) *browserRoutes {
	b := &browserRoutes{auth: a, db: db, dataDir: dataDir, find: browser.Find}
	b.cur = b.load(context.Background())
	b.mgr = browser.NewManager(dataDir, func() browser.Options {
		s := b.settings()
		return browser.Options{Visible: s.Visible, Idle: time.Duration(s.IdleMinutes) * time.Minute}
	})
	return b
}

func (b *browserRoutes) register(mux *http.ServeMux) {
	user := func(h http.HandlerFunc) http.Handler { return b.auth.RequireUser(h) }
	local := func(h http.HandlerFunc) http.Handler { return browserLocalOnly(b.auth.RequireUser(h)) }
	mux.Handle("GET /api/browser/settings", user(b.getSettings))
	mux.Handle("PUT /api/browser/settings", local(b.putSettings))
	mux.Handle("GET /api/browser/sessions", user(b.listSessions))
	mux.Handle("POST /api/browser/sessions", local(b.createSession))
	mux.Handle("GET /api/browser/sessions/{id}/frame", user(b.frame))
	mux.Handle("POST /api/browser/sessions/{id}/input", local(b.input))
	mux.Handle("POST /api/browser/sessions/{id}/navigate", local(b.navigate))
	mux.Handle("POST /api/browser/sessions/{id}/inspect", local(b.inspect))
	mux.Handle("DELETE /api/browser/sessions/{id}", user(b.stopSession))
	mux.Handle("GET /api/browser/profiles", user(b.listProfiles))
	mux.Handle("DELETE /api/browser/profiles/{name}", local(b.deleteProfile))
	mux.Handle("POST /api/browser/extension", local(b.installExtension))
	mux.HandleFunc("GET "+extensionPath, b.serveExtension)
	mux.HandleFunc("POST "+browserHookPath+"{tool}", b.serveMCP)
}

// browserLocalOnly answers an empty 404 through the tunnel, as the gate does for its own paths.
func browserLocalOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fromTunnel(r) {
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusNotFound)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeBrowserError(w http.ResponseWriter, err error) {
	var be *browser.Error
	if errors.As(err, &be) {
		status := be.Status
		if status < 400 || status > 599 {
			status = http.StatusBadGateway
		}
		writeJSON(w, status, map[string]string{"error": be.Message, "code": be.Code})
		return
	}
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "the browser failed", "code": "INTERNAL"})
}

func (b *browserRoutes) settings() browserSettings {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cur
}

func (b *browserRoutes) load(ctx context.Context) browserSettings {
	s := browserDefaults
	var enabled, visible int
	err := b.db.QueryRowContext(ctx, "SELECT enabled, visible, idle_minutes FROM browser_settings WHERE id = 1").Scan(&enabled, &visible, &s.IdleMinutes)
	if err != nil {
		return browserDefaults
	}
	s.Enabled, s.Visible = enabled == 1, visible == 1
	s.IdleMinutes = min(max(s.IdleMinutes, browserIdleMin), browserIdleMax)
	return s
}

type browserStatus struct {
	browserSettings
	// Browser is the program found (its name), "" when none: then InstallURL says where to get one.
	Browser    string `json:"browser"`
	InstallURL string `json:"installUrl"`
	// Local: the request comes from this computer (a phone may only watch and stop).
	Local    bool `json:"local"`
	Sessions int  `json:"sessions"`
	Max      int  `json:"maxSessions"`
	// Extension is GodCLI's extension in the person's own Chrome.
	Extension extensionStatus `json:"extension"`
}

func (b *browserRoutes) status(r *http.Request) browserStatus {
	st := browserStatus{browserSettings: b.settings(), InstallURL: browser.InstallURL, Local: !fromTunnel(r), Sessions: len(b.mgr.List()), Max: browser.MaxSessions, Extension: b.extension()}
	if exe, err := b.find(); err == nil {
		st.Browser = browserName(exe)
	}
	return st
}

func browserName(exe string) string {
	base := strings.ToLower(filepath.Base(exe))
	switch {
	case strings.Contains(base, "edge"):
		return "Microsoft Edge"
	case strings.Contains(base, "chromium"):
		return "Chromium"
	}
	return "Google Chrome"
}

func (b *browserRoutes) getSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, b.status(r))
}

func (b *browserRoutes) putSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled     *bool `json:"enabled"`
		Visible     *bool `json:"visible"`
		IdleMinutes *int  `json:"idleMinutes"`
	}
	if !readJSON(w, r, &body, browserBodyLimit) {
		return
	}
	if body.IdleMinutes != nil && (*body.IdleMinutes < browserIdleMin || *body.IdleMinutes > browserIdleMax) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the idle time is 5 to 240 minutes", "code": "IDLE_INVALID"})
		return
	}
	b.mu.Lock()
	old := b.cur
	next := old
	if body.Enabled != nil {
		next.Enabled = *body.Enabled
	}
	if body.Visible != nil {
		next.Visible = *body.Visible
	}
	if body.IdleMinutes != nil {
		next.IdleMinutes = *body.IdleMinutes
	}
	_, err := b.db.ExecContext(r.Context(), `INSERT INTO browser_settings (id, enabled, visible, idle_minutes, updated_at) VALUES (1, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET enabled = excluded.enabled, visible = excluded.visible, idle_minutes = excluded.idle_minutes, updated_at = excluded.updated_at`,
		boolInt(next.Enabled), boolInt(next.Visible), next.IdleMinutes, time.Now().UnixMilli())
	if err == nil {
		b.cur = next
	}
	b.mu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "the settings were not saved", "code": "INTERNAL"})
		return
	}
	if old.Enabled != next.Enabled {
		if b.apply != nil {
			b.apply(next.Enabled)
		}
		if !next.Enabled {
			b.mgr.CloseSessions()
		}
	}
	writeJSON(w, http.StatusOK, b.status(r))
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func (b *browserRoutes) listSessions(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"sessions": b.mgr.List()})
}

// createSession starts a session from the panel (to sign in on a profile, for instance).
func (b *browserRoutes) createSession(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ProfileName string `json:"profileName"`
		URL         string `json:"url"`
	}
	if !readJSON(w, r, &body, browserBodyLimit) {
		return
	}
	if body.URL != "" {
		if _, err := browser.CheckURL(body.URL); err != nil {
			writeBrowserError(w, err)
			return
		}
	}
	s, err := b.mgr.Create(r.Context(), body.ProfileName, "user")
	if err != nil {
		writeBrowserError(w, err)
		return
	}
	if body.URL != "" {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 35*time.Second)
		_, _ = s.Navigate(ctx, body.URL)
		cancel()
	}
	writeJSON(w, http.StatusCreated, s.Info())
}

func (b *browserRoutes) session(w http.ResponseWriter, r *http.Request) *browser.Session {
	id := r.PathValue("id")
	if !browser.ValidID(id) {
		writeBrowserError(w, browser.ErrSessionNotFound)
		return nil
	}
	s, err := b.mgr.Get(id)
	if err != nil {
		writeBrowserError(w, err)
		return nil
	}
	return s
}

func (b *browserRoutes) frame(w http.ResponseWriter, r *http.Request) {
	s := b.session(w, r)
	if s == nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	f, err := s.Frame(ctx)
	if err != nil {
		writeBrowserError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, f)
}

func (b *browserRoutes) input(w http.ResponseWriter, r *http.Request) {
	s := b.session(w, r)
	if s == nil {
		return
	}
	var in browser.Input
	if !readJSON(w, r, &in, browserBodyLimit) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := s.Do(ctx, in); err != nil {
		writeBrowserError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (b *browserRoutes) navigate(w http.ResponseWriter, r *http.Request) {
	s := b.session(w, r)
	if s == nil {
		return
	}
	var body struct {
		URL string `json:"url"`
	}
	if !readJSON(w, r, &body, browserBodyLimit) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()
	info, err := s.Navigate(ctx, body.URL)
	if err != nil {
		writeBrowserError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

// inspect is the panel's design mode: what the element at a point is, for the chat.
func (b *browserRoutes) inspect(w http.ResponseWriter, r *http.Request) {
	s := b.session(w, r)
	if s == nil {
		return
	}
	var body struct {
		X float64 `json:"x"`
		Y float64 `json:"y"`
	}
	if !readJSON(w, r, &body, browserBodyLimit) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	el, err := s.Inspect(ctx, body.X, body.Y)
	if err != nil {
		writeBrowserError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, el)
}

func (b *browserRoutes) stopSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !browser.ValidID(id) {
		writeBrowserError(w, browser.ErrSessionNotFound)
		return
	}
	if err := b.mgr.Close(id); err != nil {
		writeBrowserError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (b *browserRoutes) listProfiles(w http.ResponseWriter, _ *http.Request) {
	ps, err := b.mgr.Profiles()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "the profiles could not be read", "code": "INTERNAL"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"profiles": ps})
}

func (b *browserRoutes) deleteProfile(w http.ResponseWriter, r *http.Request) {
	if err := b.mgr.DeleteProfile(r.PathValue("name")); err != nil {
		writeBrowserError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
