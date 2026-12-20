package agentcfg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

// StrataModel is the model id the interface sends for a Claude session that
// runs on a local model served by Strata (Qwen, DeepSeek...).
const StrataModel = "strata"

// strataDefaultURL is where `strata launch` serves by default.
const strataDefaultURL = "http://127.0.0.1:8080"

// strataOutputCap is the reply room Strata's own Claude Code config uses: 4,096
// up to a 32K window, then an eighth of it.
const strataOutputCap = 4096

// ErrStrataDown says the local server does not answer.
var ErrStrataDown = errors.New("strata is not running")

type strataServer struct {
	url, key, model string
	context         int
}

// strataURL is the server's root (no /v1): STRATA_URL, else the default.
func strataURL() string {
	if v := strings.TrimSpace(os.Getenv("STRATA_URL")); v != "" {
		return strings.TrimRight(v, "/")
	}
	return strataDefaultURL
}

// strataFind asks the running server which model it serves and with what window.
func strataFind(ctx context.Context) (strataServer, error) {
	srv := strataServer{url: strataURL(), key: os.Getenv("STRATA_API_KEY"), context: 32768}
	if srv.key == "" {
		// A local server without a key takes any token; Claude Code needs one to skip its login.
		srv.key = "strata-local"
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	get := func(path string, out any) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.url+path, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+srv.key)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return fmt.Errorf("%s: %s", path, res.Status)
		}
		return json.NewDecoder(res.Body).Decode(out)
	}
	var models struct {
		Data []struct {
			ID      string `json:"id"`
			Context int    `json:"context_length"`
		} `json:"data"`
	}
	if err := get("/v1/models", &models); err != nil {
		return srv, fmt.Errorf("%w at %s (%v)", ErrStrataDown, srv.url, err)
	}
	if len(models.Data) == 0 || models.Data[0].ID == "" {
		return srv, fmt.Errorf("%w: no model loaded at %s", ErrStrataDown, srv.url)
	}
	srv.model = models.Data[0].ID
	if c := models.Data[0].Context; c > 0 {
		srv.context = c
		return srv, nil
	}
	var props struct {
		Settings struct {
			NCtx int `json:"n_ctx"`
		} `json:"default_generation_settings"`
	}
	if get("/props", &props) == nil && props.Settings.NCtx > 0 {
		srv.context = props.Settings.NCtx
	}
	return srv, nil
}

// env is what Strata's `connect claude-code` writes: every model alias on the
// local one, no Anthropic traffic, and the served window so compaction works.
func (srv strataServer) env() map[string]string {
	out := max(strataOutputCap, srv.context/8)
	env := map[string]string{
		"ANTHROPIC_BASE_URL":                       srv.url,
		"ANTHROPIC_AUTH_TOKEN":                     srv.key,
		"ANTHROPIC_MODEL":                          srv.model,
		"ANTHROPIC_SMALL_FAST_MODEL":               srv.model,
		"ANTHROPIC_DEFAULT_SONNET_MODEL":           srv.model,
		"ANTHROPIC_DEFAULT_OPUS_MODEL":             srv.model,
		"ANTHROPIC_DEFAULT_HAIKU_MODEL":            srv.model,
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
		"DISABLE_AUTOUPDATER":                      "1",
		"DISABLE_TELEMETRY":                        "1",
		"CLAUDE_CODE_MAX_CONTEXT_TOKENS":           fmt.Sprint(srv.context),
		"CLAUDE_CODE_MAX_OUTPUT_TOKENS":            fmt.Sprint(out),
	}
	if srv.context <= 40960 {
		// Claude Code's full prompt (15.6K tokens) does not leave room in a 32K window.
		env["CLAUDE_CODE_SIMPLE"] = "1"
	}
	return env
}

// sessionLocal says whether a session runs on Strata: chosen now, or stored
// when it first started (a resume keeps it).
func (s *Service) sessionLocal(ctx context.Context, id, model string) bool {
	if s.DB == nil || id == "" {
		return model == StrataModel
	}
	if model == StrataModel {
		_, _ = s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO agentcfg_local (session_id, created_at) VALUES (?, ?)`, id, time.Now().Unix())
		return true
	}
	var one int
	return s.DB.QueryRowContext(ctx, "SELECT 1 FROM agentcfg_local WHERE session_id = ?", id).Scan(&one) == nil
}

// StrataLocal is the running local Strata server as another client needs it: its root URL,
// key (a placeholder when it has none), the model it serves and its context window.
func StrataLocal(ctx context.Context) (url, key, model string, context int, err error) {
	srv, err := strataFind(ctx)
	return srv.url, srv.key, srv.model, srv.context, err
}
