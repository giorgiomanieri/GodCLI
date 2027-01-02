// Package server serves the API and the embedded web interface.
package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"io/fs"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/giorgiomanieri/godcli/internal/agents"
	"github.com/giorgiomanieri/godcli/internal/auth"
	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/hookcli"
	"github.com/giorgiomanieri/godcli/internal/settings"
	"github.com/giorgiomanieri/godcli/internal/setup"
	"github.com/giorgiomanieri/godcli/internal/sidebar"
	"github.com/giorgiomanieri/godcli/internal/terminals"
	"github.com/giorgiomanieri/godcli/internal/update"
)

// Deps are the services the handlers use.
type Deps struct {
	Web       fs.FS
	Auth      *auth.Service
	Terminals *terminals.Manager
	Catalog   *catalog.Catalog
	Chat      *chat.Service
	Agents    *agents.Service
	// AssetsDir holds the images attached in the chat.
	AssetsDir string
	// Remote is the tunnel and the paired phones; nil without remote access.
	Remote *Remote
	// Update keeps GodCLI up to date; Restart closes it so the new version starts.
	Update  *update.Service
	Restart func()
	// Settings are the user's settings; Desktop the program on this computer (nil: not available).
	Settings *settings.Store
	Desktop  Desktop
	// DB is the database, DataDir the data folder (~/.godcli) and Ctx lives as long as
	// the server: the blocks below build their own services from them.
	DB      *sql.DB
	DataDir string
	// Setup installs what the agents need at the first start (nil: not here).
	Setup *setup.Service
	Ctx     context.Context
	// extras is the block of queued messages, for the sessions' MCP (set by New).
	extras *extrasServices
}

// New builds the HTTP handler: the API under /api and the interface everywhere else.
func New(d Deps) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "time": time.Now().UTC()})
	})
	a := &authRoutes{svc: d.Auth}
	a.register(mux)
	if d.Catalog != nil {
		cr := &catalogRoutes{auth: a, cat: d.Catalog}
		if d.Chat != nil {
			cr.running = func(provider, id string) bool { return d.Chat.TerminalOf(provider, id) != "" }
			cr.end = d.Chat.End
		}
		if d.DB != nil {
			st := sidebar.New(d.DB)
			as := &aside{store: st, cat: d.Catalog, open: cr.running}
			if d.Chat != nil {
				as.changed = func() { d.Chat.Bus.Broadcast(chat.Event{"type": "catalog_changed"}) }
			}
			cr.nest, cr.nested = st.AutoNest, as.sweep
			if d.Ctx != nil {
				go as.run(d.Ctx, 10*time.Second)
			}
		}
		cr.register(mux)
	}
	if d.Agents != nil && d.Terminals != nil {
		(&agentRoutes{auth: a, svc: d.Agents, terms: d.Terminals}).register(mux)
	}
	registerSetup(mux, a, d)
	if d.AssetsDir != "" {
		(&assetRoutes{auth: a, dir: d.AssetsDir}).register(mux)
	}
	(&openRoutes{auth: a, assets: d.AssetsDir}).register(mux)
	if d.Remote != nil {
		(&remoteRoutes{auth: a, r: d.Remote}).register(mux)
	}
	if d.Update != nil {
		(&updateRoutes{auth: a, svc: d.Update, restart: d.Restart}).register(mux)
	}
	if d.Settings != nil {
		(&settingsRoutes{auth: a, store: d.Settings}).register(mux)
	}
	(&desktopRoutes{auth: a, svc: d.Desktop}).register(mux)
	if d.Chat != nil {
		(&chatRoutes{auth: a, svc: d.Chat, db: d.DB}).register(mux)
	}
	if d.Terminals != nil {
		(&terminalRoutes{auth: a, mgr: d.Terminals, chat: d.Chat}).register(mux)
	}
	// Each block registers its routes in its own file.
	registerWorkspace(mux, a, d)
	registerAgentConfig(mux, a, d)
	d.extras = registerExtras(mux, a, d)
	registerMore(mux, a, d)
	bridge := registerBrowser(mux, a, d)
	registerPanel(mux, d, bridge)
	registerTaskmaster(mux, a, d)
	registerTailscale(mux, a, d)
	registerUsage(mux, a, d)
	registerCoda(mux, a, d)
	registerAgentSaving(mux, a, d)
	registerRowIcons(mux, a, d)
	registerSidebar(mux, a, d)
	registerComposer(mux, a, d)
	registerWorktrees(mux, a, d)
	registerChatTools(mux, a, d)
	mux.Handle("/", spa(d.Web))
	return secure(sameOrigin(mux))
}

// spa serves the built interface, and index.html for client-side routes.
func spa(web fs.FS) http.Handler {
	files := http.FileServerFS(web)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/")
		if path != "" {
			if _, err := fs.Stat(web, path); err == nil {
				if strings.HasPrefix(path, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				files.ServeHTTP(w, r)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, web, "index.html")
	})
}

// secure adds the headers every answer carries.
func secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		// No form may send the page anywhere, and no <base> may move its links.
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; connect-src 'self' ws: wss:; frame-ancestors 'none'; form-action 'none'; base-uri 'none'; object-src 'none'")
		next.ServeHTTP(w, r)
	})
}

// sameOrigin refuses requests that change something, and WebSocket upgrades,
// sent by a page of another site: with the session in a cookie, that page
// could otherwise act as the user (cross-site request forgery).
func sameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		unsafe := r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions
		upgrade := strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
		if (unsafe || upgrade) && !originMatches(r) && !fromExtension(r) {
			writeError(w, http.StatusForbidden, "cross-site request refused")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func originMatches(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		// Not a browser page (the phone app, curl): the session token is not a cookie there.
		return r.Header.Get("Sec-Fetch-Site") == "" || r.Header.Get("Sec-Fetch-Site") == "same-origin" || r.Header.Get("Sec-Fetch-Site") == "none"
	}
	host := strings.TrimPrefix(strings.TrimPrefix(origin, "http://"), "https://")
	return host == r.Host
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

// jsonRequest reports whether a request's body is declared as JSON. A page of
// another site can send a form or text/plain without asking first, never
// application/json: so a JSON route cannot be driven by a foreign form. A
// request with the hook token header is a program on this computer (a
// browser asks before sending such a header), and its route checks the token.
func jsonRequest(r *http.Request) bool {
	if r.Header.Get(hookcli.TokenHeader) != "" {
		return true
	}
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && mt == "application/json"
}

// readJSON decodes a small JSON body into v, refusing bodies over limit bytes,
// unknown fields and a Content-Type other than application/json (415).
func readJSON(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	if !jsonRequest(r) {
		writeError(w, http.StatusUnsupportedMediaType, "the body must be sent as application/json")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return false
	}
	return true
}
