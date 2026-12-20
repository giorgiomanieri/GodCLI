package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSessionCookiePerPort(t *testing.T) {
	r := httptest.NewRequest("GET", "http://127.0.0.1:47811/", nil)
	if got := cookieName(r); got != SessionCookie+"_47811" {
		t.Fatalf("name %q", got)
	}
	w := httptest.NewRecorder()
	setSessionCookie(w, r, "tok")
	var set *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == SessionCookie+"_47811" {
			set = c
		}
	}
	if set == nil || set.Value != "tok" {
		t.Fatalf("cookies %v", w.Result().Cookies())
	}
	// Another GodCLI's cookie on the same host does not count here.
	r.AddCookie(&http.Cookie{Name: SessionCookie + "_47812", Value: "other"})
	if sessionToken(r) != "" {
		t.Fatal("read another port's cookie")
	}
	r.AddCookie(&http.Cookie{Name: SessionCookie + "_47811", Value: "mine"})
	if sessionToken(r) != "mine" {
		t.Fatal("own cookie not read")
	}
}
