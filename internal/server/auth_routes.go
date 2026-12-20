package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"

	"github.com/giorgiomanieri/godcli/internal/auth"
)

// SessionCookie is the cookie that carries the session token in the browser.
const SessionCookie = "godcli_session"

type authRoutes struct{ svc *auth.Service }

type userKey struct{}

// UserFrom returns the user RequireUser put in the request context.
func UserFrom(ctx context.Context) (auth.User, bool) {
	u, ok := ctx.Value(userKey{}).(auth.User)
	return u, ok
}

func (a *authRoutes) register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/auth/status", a.status)
	mux.HandleFunc("POST /api/auth/register", a.registerUser)
	mux.HandleFunc("POST /api/auth/login", a.login)
	mux.HandleFunc("POST /api/auth/logout", a.logout)
	mux.HandleFunc("GET /api/auth/launch", a.launch)
	mux.Handle("GET /api/auth/user", a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := UserFrom(r.Context())
		writeJSON(w, http.StatusOK, map[string]any{"username": u.Username})
	})))
}

// RequireUser lets a request through only with a live session, and puts its user in the context.
func (a *authRoutes) RequireUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.user(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "login required")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, user)))
	})
}

// user is who makes a request: a paired phone through the tunnel, or the
// session's user. Through the tunnel only a phone counts.
func (a *authRoutes) user(r *http.Request) (auth.User, bool) {
	if p, ok := phoneFrom(r); ok {
		return a.svc.UserByID(r.Context(), p.UserID)
	}
	if fromTunnel(r) {
		return auth.User{}, false
	}
	return a.svc.Authenticate(r.Context(), sessionToken(r))
}

func (a *authRoutes) status(w http.ResponseWriter, r *http.Request) {
	hasUser, err := a.svc.HasUser(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	_, signedIn := a.user(r)
	writeJSON(w, http.StatusOK, map[string]bool{"needsSetup": !hasUser, "signedIn": signedIn})
}

type credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (a *authRoutes) registerUser(w http.ResponseWriter, r *http.Request) {
	var c credentials
	if !readJSON(w, r, &c, 4096) {
		return
	}
	user, err := a.svc.Register(r.Context(), c.Username, c.Password)
	switch {
	case errors.Is(err, auth.ErrUserExists):
		writeError(w, http.StatusConflict, err.Error())
		return
	case err != nil:
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	token, err := a.svc.OpenSession(r.Context(), user.ID, clientLabel(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not open a session")
		return
	}
	setSessionCookie(w, r, token)
	writeJSON(w, http.StatusOK, map[string]any{"username": user.Username, "token": token})
}

func (a *authRoutes) login(w http.ResponseWriter, r *http.Request) {
	var c credentials
	if !readJSON(w, r, &c, 4096) {
		return
	}
	token, user, err := a.svc.Login(r.Context(), clientIP(r), c.Username, c.Password, clientLabel(r))
	switch {
	case errors.Is(err, auth.ErrTooManyAttempts):
		writeError(w, http.StatusTooManyRequests, err.Error())
		return
	case errors.Is(err, auth.ErrInvalidCredentials):
		writeError(w, http.StatusUnauthorized, err.Error())
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, "login failed")
		return
	}
	setSessionCookie(w, r, token)
	writeJSON(w, http.StatusOK, map[string]any{"username": user.Username, "token": token})
}

func (a *authRoutes) logout(w http.ResponseWriter, r *http.Request) {
	if token := sessionToken(r); token != "" {
		_ = a.svc.Logout(r.Context(), token)
	}
	clearSessionCookies(w, r)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// launch trades the one-time token the window was opened with for a session cookie.
// Only from this computer: the token never leaves the process that made it.
func (a *authRoutes) launch(w http.ResponseWriter, r *http.Request) {
	if !isLoopback(r) {
		writeError(w, http.StatusForbidden, "only from this computer")
		return
	}
	token, err := a.svc.RedeemLaunchToken(r.Context(), r.URL.Query().Get("t"))
	if err != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	setSessionCookie(w, r, token)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// cookieName is the session cookie of the GodCLI this request reached. Browsers
// share cookies across ports of one host, so two GodCLIs on one computer (the
// real one and a test one) would sign each other out with a single name.
func cookieName(r *http.Request) string {
	if _, port, err := net.SplitHostPort(r.Host); err == nil && port != "" {
		return SessionCookie + "_" + port
	}
	return SessionCookie
}

func clearSessionCookies(w http.ResponseWriter, r *http.Request) {
	for _, name := range []string{cookieName(r), SessionCookie} {
		http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	}
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	defer func() {
		if cookieName(r) != SessionCookie {
			// The one name used before: drop it, it may belong to another GodCLI.
			http.SetCookie(w, &http.Cookie{Name: SessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
		}
	}()
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName(r),
		Value:    token,
		Path:     "/",
		MaxAge:   int(auth.SessionLifetime.Seconds()),
		HttpOnly: true,
		Secure:   r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
		SameSite: http.SameSiteStrictMode,
	})
}

// sessionToken reads the token from the cookie, or from "Authorization: Bearer" (phone app).
func sessionToken(r *http.Request) string {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return strings.TrimPrefix(h, "Bearer ")
	}
	if c, err := r.Cookie(cookieName(r)); err == nil && c.Value != "" {
		return c.Value
	}
	if c, err := r.Cookie(SessionCookie); err == nil {
		return c.Value
	}
	// Reached by another address than the one that signed in (a proxy, a test):
	// a GodCLI cookie of another port; a token that is not this GodCLI's is refused anyway.
	if _, port, err := net.SplitHostPort(r.Host); err != nil || port == "" {
		for _, c := range r.Cookies() {
			if strings.HasPrefix(c.Name, SessionCookie+"_") && c.Value != "" {
				return c.Value
			}
		}
	}
	return ""
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func isLoopback(r *http.Request) bool {
	ip := net.ParseIP(clientIP(r))
	return ip != nil && ip.IsLoopback() && r.Header.Get("X-Forwarded-For") == "" && !fromTunnel(r)
}

func clientLabel(r *http.Request) string {
	ua := r.UserAgent()
	if len(ua) > 120 {
		ua = ua[:120]
	}
	return ua
}
