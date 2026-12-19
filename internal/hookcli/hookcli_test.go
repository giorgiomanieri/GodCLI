package hookcli

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestNotAGodCLITerminalPrintsNothing(t *testing.T) {
	var out bytes.Buffer
	Run(strings.NewReader(`{"hook_event_name":"PermissionRequest"}`), &out, env(nil))
	if out.Len() != 0 {
		t.Fatal("printed without a server")
	}
}

func TestDecisionIsPrintedAndTokenSent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Header.Get(TokenHeader) != "secret" || r.URL.Path != "/api/hooks/PermissionRequest" || !strings.Contains(string(body), `"godcli_terminal_id":"t1"`) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Write([]byte(`{"hookSpecificOutput":{"decision":{"behavior":"allow"}}}`))
	}))
	defer srv.Close()
	var out bytes.Buffer
	Run(strings.NewReader(`{"hook_event_name":"PermissionRequest","tool_name":"Bash"}`), &out,
		env(map[string]string{EnvURL: srv.URL, EnvToken: "secret", EnvTerminalID: "t1"}))
	if !strings.Contains(out.String(), "allow") {
		t.Fatalf("output: %q", out.String())
	}
}

func TestServerErrorsPrintNothing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer srv.Close()
	var out bytes.Buffer
	Run(strings.NewReader(`{"hook_event_name":"Stop"}`), &out, env(map[string]string{EnvURL: srv.URL, EnvToken: "x"}))
	if out.Len() != 0 {
		t.Fatal("printed on a server error")
	}
}
