package agentcfg

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestStrataFind(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"qwen4-35b-a3b"}]}`))
		case "/props":
			_, _ = w.Write([]byte(`{"default_generation_settings":{"n_ctx":131072}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv("STRATA_URL", srv.URL+"/")
	got, err := strataFind(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	env := got.env()
	if env["ANTHROPIC_BASE_URL"] != srv.URL || env["ANTHROPIC_MODEL"] != "qwen4-35b-a3b" || env["CLAUDE_CODE_MAX_CONTEXT_TOKENS"] != "131072" ||
		env["CLAUDE_CODE_MAX_OUTPUT_TOKENS"] != "16384" || env["CLAUDE_CODE_SIMPLE"] != "" {
		t.Fatalf("env = %v", env)
	}
}

func TestStrataDown(t *testing.T) {
	t.Setenv("STRATA_URL", "http://127.0.0.1:1")
	if _, err := strataFind(context.Background()); !errors.Is(err, ErrStrataDown) {
		t.Fatalf("err = %v", err)
	}
}
