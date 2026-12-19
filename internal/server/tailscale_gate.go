package server

import (
	"net"
	"net/http"
	"strings"

	"github.com/giorgiomanieri/godcli/internal/phones"
)

// tailscaleGate is what Tailscale's address leads to: the phone gate, for
// people signed in to the user's tailnet only. A Funnel request (anyone on the
// internet) or one without tailscaled's identity header finds nothing here.
func tailscaleGate(ph *phones.Service, next http.Handler) http.Handler {
	gate := Gate(ph, next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Tailscale-Funnel-Request") != "" || r.Header.Get("Tailscale-User-Login") == "" {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Length", "0")
			w.WriteHeader(http.StatusNotFound)
			return
		}
		// The caller as tailscaled saw it (the last hop it added), never what the caller says:
		// the claim counts wrong codes by it.
		r.Header.Del("Cf-Connecting-Ip")
		if ip := lastForwarded(r); ip != "" {
			r.Header.Set("Cf-Connecting-Ip", ip)
		}
		gate.ServeHTTP(w, r)
	})
}

func lastForwarded(r *http.Request) string {
	v := r.Header.Values("X-Forwarded-For")
	if len(v) == 0 {
		return ""
	}
	parts := strings.Split(v[len(v)-1], ",")
	ip := strings.TrimSpace(parts[len(parts)-1])
	if net.ParseIP(ip) == nil {
		return ""
	}
	return ip
}
