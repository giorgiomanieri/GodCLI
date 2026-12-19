package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/chat"
)

type fakeBackgrounder struct {
	err error
	got []string
}

func (f *fakeBackgrounder) SendToBackground(provider, sessionID string) error {
	f.got = append(f.got, provider+"/"+sessionID)
	return f.err
}

func TestChatBackgroundRoute(t *testing.T) {
	cases := []struct {
		name   string
		body   string
		err    error
		status int
		calls  int
	}{
		{"a running session", `{"provider":"claude","sessionId":"s1"}`, nil, http.StatusOK, 1},
		{"an agent without the key", `{"provider":"codex","sessionId":"s1"}`, chat.ErrNoBackground, http.StatusBadRequest, 1},
		{"a session that does not run", `{"provider":"claude","sessionId":"s1"}`, chat.ErrNotRunning, http.StatusConflict, 1},
		{"a terminal that fails", `{"provider":"claude","sessionId":"s1"}`, errors.New("broken pipe"), http.StatusInternalServerError, 1},
		{"no session", `{"provider":"claude"}`, nil, http.StatusBadRequest, 0},
		{"not JSON", `nope`, nil, http.StatusBadRequest, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeBackgrounder{err: c.err}
			ct := &chatToolRoutes{bg: f}
			req := httptest.NewRequest("POST", "/api/chat/background", strings.NewReader(c.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			ct.background(rec, req)
			if rec.Code != c.status {
				t.Fatalf("status %d, want %d: %s", rec.Code, c.status, rec.Body.String())
			}
			if len(f.got) != c.calls {
				t.Fatalf("calls %v, want %d", f.got, c.calls)
			}
		})
	}
}
