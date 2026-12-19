package server

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/giorgiomanieri/godcli/internal/phones"
)

// PhoneCookie carries a paired phone's key, through the tunnel only.
const PhoneCookie = "godcli_phone"

type phoneKey struct{}

// phoneFrom is the paired phone a request came from through the tunnel.
func phoneFrom(r *http.Request) (phones.Identity, bool) {
	p, ok := r.Context().Value(phoneKey{}).(phones.Identity)
	return p, ok
}

type tunnelKey struct{}

// fromTunnel reports whether a request came from outside this computer: through
// a gate (the Cloudflare tunnel's or Tailscale's), or with the headers tailscaled
// adds to what "tailscale serve" passes on. Those reach the main listener only
// if the user pointed serve at it by hand; from loopback, they are still never local.
func fromTunnel(r *http.Request) bool {
	if v, _ := r.Context().Value(tunnelKey{}).(bool); v {
		return true
	}
	for _, h := range tailscaleHeaders {
		if r.Header.Get(h) != "" {
			return true
		}
	}
	return false
}

// tailscaleHeaders are set by tailscaled on the requests "tailscale serve" passes on.
var tailscaleHeaders = []string{"Tailscale-User-Login", "Tailscale-User-Name", "Tailscale-User-Profile-Pic", "Tailscale-Funnel-Request", "Tailscale-Headers-Info"}

const claimPath = "/api/phones/claim"

// Only for programs on this computer, or for its own window.
var internalPaths = []string{"/api/hooks", "/api/open", "/api/auth/launch", "/api/auth/register", "/api/auth/login", "/api/agents", "/api/desktop", "/api/extras/apikeys", "/api/extras/webhooks", "/api/extras/agent"}

func init() { internalPaths = append(internalPaths, WorkspaceLocalOnly...) }

// phoneAccountPath reports whether a path is about an agent's saved accounts,
// the one part of /api/agents a phone uses: it sees the computer's accounts,
// switches, adds, signs in (in a terminal on the computer) and removes them,
// and moves a session to another account. Permissions, MCP servers, skills,
// mods, hooks and the CLI update stay on the computer.
func phoneAccountPath(path string) bool {
	segs := strings.Split(strings.TrimPrefix(path, "/api/agents/"), "/")
	if !strings.HasPrefix(path, "/api/agents/") || (segs[0] != "claude" && segs[0] != "codex") {
		return false
	}
	switch {
	case len(segs) >= 2 && len(segs) <= 4 && segs[1] == "accounts":
		return true
	case len(segs) == 4 && segs[1] == "sessions" && segs[3] == "account":
		return true
	}
	return false
}

// Changed only from the computer: a phone may read them, not change them.
var managedPaths = []string{"/api/remote", "/api/phones", "/api/update", "/api/browser/settings", "/api/browser/profiles"}

// Deleted only from the computer.
var deleteOnlyLocal = []string{"/api/sessions"}

// What the app itself changes among those.
var appPaths = []string{claimPath, "/api/phones/push"}

func isUnder(path string, parents []string) bool {
	for _, p := range parents {
		if path == p || strings.HasPrefix(path, p+"/") {
			return true
		}
	}
	return false
}

// cleanPath is the path as the most lenient route would read it; "" when it
// could also be read as another one.
func cleanPath(raw string) string {
	if raw == "" || raw[0] != '/' {
		return ""
	}
	segs := strings.Split(raw, "/")
	for i, s := range segs {
		d, err := url.PathUnescape(s)
		if err != nil || d == "." || d == ".." || strings.ContainsAny(d, "\\\x00") || (strings.Contains(d, "/") && i > 0) {
			return ""
		}
		segs[i] = d
	}
	p := strings.ToLower(strings.Join(segs, "/"))
	for strings.Contains(p, "//") {
		p = strings.ReplaceAll(p, "//", "/")
	}
	if len(p) > 1 {
		p = strings.TrimSuffix(p, "/")
	}
	return p
}

// Gate is the server only the Cloudflare tunnel (and, behind tailscaleGate, Tailscale) reaches. Paired phones go on
// to the same handler as the window; to anyone else nothing seems to be here.
func Gate(ph *phones.Service, next http.Handler) http.Handler {
	notFound := func(w http.ResponseWriter) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("CDN-Cache-Control", "no-store")
		w.Header().Set("Content-Length", "0")
		w.WriteHeader(http.StatusNotFound)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := cleanPath(r.URL.EscapedPath())
		if path == "" || r.URL.RawQuery != "" && strings.Contains(r.URL.RawQuery, "\x00") {
			notFound(w)
			return
		}
		ctx := context.WithValue(r.Context(), tunnelKey{}, true)
		// Cloudflare's cache would otherwise keep answers that look like files.
		w.Header().Set("CDN-Cache-Control", "no-store")
		// The one way in without a key, exactly as the app writes it.
		if r.Method == http.MethodPost && r.URL.Path == claimPath && r.URL.RawQuery == "" {
			next.ServeHTTP(w, r.WithContext(ctx))
			return
		}
		key := ""
		if c, err := r.Cookie(PhoneCookie); err == nil {
			key = c.Value
		}
		phone, ok := ph.FindByKey(r.Context(), key)
		if !ok || (isUnder(path, internalPaths) && !phoneAccountPath(path)) {
			notFound(w)
			return
		}
		change := r.Method != http.MethodGet && r.Method != http.MethodHead
		if change && isUnder(path, managedPaths) && !isUnder(path, appPaths) {
			notFound(w)
			return
		}
		// Deleting a session for good is done only from the computer.
		if r.Method == http.MethodDelete && isUnder(path, deleteOnlyLocal) {
			notFound(w)
			return
		}
		// The phone's own session ends with its access, also mid-stream.
		reqCtx, cancel := context.WithCancel(context.WithValue(ctx, phoneKey{}, phone))
		defer cancel()
		untrack := ph.Track(phone.PhoneID, cancel)
		defer untrack()
		next.ServeHTTP(w, r.WithContext(reqCtx))
	})
}
