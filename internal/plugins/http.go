package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"strconv"
	"strings"
)

// FrameCSP is the policy of every file of a plugin's page.
const FrameCSP = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self'; connect-src 'none'; frame-ancestors 'self'; form-action 'none'"

// MaxRPCBody is the largest request body sent on to a plugin's server.
const MaxRPCBody = 10 << 20

// FrameURL is the address the tab's frame opens: the plugin's entry page
// behind a token valid TokenLifetime.
func (s *Service) FrameURL(ctx context.Context, name string) (string, error) {
	r, err := s.rowOf(ctx, name)
	if err != nil {
		return "", err
	}
	m, err := s.manifest(name)
	if err != nil {
		return "", err
	}
	if !r.enabled {
		return "", errf(409, "PLUGIN_DISABLED", "the plugin is disabled")
	}
	if !s.buildOK(ctx, r, m) {
		return "", errf(409, "BUILD_NEEDED", "the plugin's build must be confirmed first")
	}
	segs := strings.Split(m.UI.Entry, "/")
	for i, seg := range segs {
		segs[i] = url.PathEscape(seg)
	}
	return "/api/plugins/" + name + "/ui/" + s.sign.Sign(name) + "/" + strings.Join(segs, "/"), nil
}

var contentTypes = map[string]string{
	".html": "text/html; charset=utf-8", ".htm": "text/html; charset=utf-8",
	".js": "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8",
	".css": "text/css; charset=utf-8", ".json": "application/json", ".map": "application/json",
	".svg": "image/svg+xml", ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
	".gif": "image/gif", ".webp": "image/webp", ".avif": "image/avif", ".ico": "image/x-icon",
	".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf", ".otf": "font/otf",
	".wasm": "application/wasm", ".txt": "text/plain; charset=utf-8",
}

// ServeUI serves a file of the plugin's ui folder to the frame that holds a
// valid token. It sets its own security headers over the global ones.
func (s *Service) ServeUI(w http.ResponseWriter, r *http.Request, name, token, rel string) {
	notFound := func() { http.Error(w, "not found", http.StatusNotFound) }
	if !ValidName(name) || !s.sign.Verify(name, token) {
		notFound()
		return
	}
	row, err := s.rowOf(r.Context(), name)
	if err != nil || !row.enabled {
		notFound()
		return
	}
	m, err := s.manifest(name)
	if err != nil || !s.buildOK(r.Context(), row, m) {
		notFound()
		return
	}
	uiRoot, err := confine(s.pluginDir(name), m.UI.Dir)
	if err != nil {
		notFound()
		return
	}
	f, fi, err := regularIn(uiRoot, rel)
	if err != nil {
		notFound()
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Security-Policy", FrameCSP)
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "private, no-cache")
	// The sandboxed frame has an opaque origin: module scripts need CORS to load.
	h.Set("Access-Control-Allow-Origin", "*")
	ct, ok := contentTypes[strings.ToLower(path.Ext(fi.Name()))]
	if !ok {
		ct = "application/octet-stream"
	}
	h.Set("Content-Type", ct)
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

func writeRPCError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg, "code": code})
}

// stripped are request headers a plugin's server never sees.
var stripped = []string{"Cookie", "Authorization", "Proxy-Authorization", "Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-Ip", "Referer"}

// ServeRPC sends the request on to the plugin's server at 127.0.0.1, without
// GodCLI's cookies, credentials or own headers; 502 when it is not running.
func (s *Service) ServeRPC(w http.ResponseWriter, r *http.Request, name, rel string) {
	for _, seg := range strings.Split(rel, "/") {
		if seg == "." || seg == ".." || strings.ContainsAny(seg, "\\\x00") {
			writeRPCError(w, http.StatusBadRequest, "BAD_PATH", "invalid path")
			return
		}
	}
	port := s.port(name)
	if port == 0 {
		writeRPCError(w, http.StatusBadGateway, "PLUGIN_NOT_RUNNING", "the plugin's server is not running")
		return
	}
	host := "127.0.0.1:" + strconv.Itoa(port)
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL = &url.URL{Scheme: "http", Host: host, Path: "/" + rel, RawQuery: pr.In.URL.RawQuery}
			pr.Out.Host = host
			for _, k := range stripped {
				pr.Out.Header.Del(k)
			}
			for k := range pr.Out.Header {
				if strings.HasPrefix(strings.ToLower(k), "x-godcli-") {
					pr.Out.Header.Del(k)
				}
			}
		},
		ModifyResponse: func(res *http.Response) error {
			// The answer is read by GodCLI's page: it may not set cookies there,
			// and opened directly it runs nothing on GodCLI's origin.
			res.Header.Del("Set-Cookie")
			res.Header.Del("Set-Cookie2")
			res.Header.Set("Content-Security-Policy", "default-src 'none'; sandbox; frame-ancestors 'none'")
			res.Header.Set("X-Content-Type-Options", "nosniff")
			res.Header.Set("Cache-Control", "no-store")
			for k := range res.Header {
				if strings.HasPrefix(strings.ToLower(k), "access-control-") {
					res.Header.Del(k)
				}
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				writeRPCError(w, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "the request body is larger than 10 MB")
				return
			}
			writeRPCError(w, http.StatusBadGateway, "PLUGIN_UNREACHABLE", "the plugin's server did not answer")
		},
	}
	if r.ContentLength > MaxRPCBody {
		writeRPCError(w, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "the request body is larger than 10 MB")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, MaxRPCBody)
	rp.ServeHTTP(w, r)
}
