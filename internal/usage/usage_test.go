package usage

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeToken is the access token of the test credentials; it must never leave the package.
const fakeToken = "sk-ant-oat01-FAKE-TEST-TOKEN-do-not-leak"

var testNow = time.Date(2026, 12, 19, 15, 0, 0, 0, time.UTC)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newTestService(t *testing.T) *Service {
	t.Helper()
	root := t.TempDir()
	s := New(filepath.Join(root, "claude"), filepath.Join(root, "codex"))
	s.Now = func() time.Time { return testNow }
	s.Getenv = func(string) string { return "" }
	s.UsageURL = "http://127.0.0.1:1/never" // no test may reach a real endpoint
	return s
}

func TestParseCodexRateLimits(t *testing.T) {
	at := testNow.Add(-10 * time.Minute)
	resetFuture := testNow.Add(2 * time.Hour).Unix()
	resetPast := testNow.Add(-time.Minute).Unix()
	cases := []struct {
		name    string
		raw     string
		ok      bool
		windows []Window
		plan    string
	}{
		{
			name: "resets_at in seconds",
			raw:  fmt.Sprintf(`{"primary":{"used_percent":42.5,"window_minutes":300,"resets_at":%d},"secondary":{"used_percent":12,"window_minutes":10080,"resets_at":%d},"plan_type":"plus"}`, resetFuture, resetFuture+86400),
			ok:   true, plan: "plus",
			windows: []Window{
				{ID: "primary", Kind: "session", UsedPercent: 42.5, WindowMinutes: 300, ResetsAt: time.Unix(resetFuture, 0).UTC().Format(time.RFC3339)},
				{ID: "secondary", Kind: "weekly", UsedPercent: 12, WindowMinutes: 10080, ResetsAt: time.Unix(resetFuture+86400, 0).UTC().Format(time.RFC3339)},
			},
		},
		{
			name:    "older resets_in_seconds, counted from the event",
			raw:     `{"primary":{"used_percent":5,"window_minutes":299,"resets_in_seconds":3600}}`,
			ok:      true,
			windows: []Window{{ID: "primary", Kind: "session", UsedPercent: 5, WindowMinutes: 299, ResetsAt: at.Add(time.Hour).UTC().Format(time.RFC3339)}},
		},
		{
			name:    "a reset already past shows 0%",
			raw:     fmt.Sprintf(`{"secondary":{"used_percent":80,"window_minutes":10080,"resets_at":%d}}`, resetPast),
			ok:      true,
			windows: []Window{{ID: "secondary", Kind: "weekly", UsedPercent: 0, WindowMinutes: 10080, ResetsAt: time.Unix(resetPast, 0).UTC().Format(time.RFC3339), Passed: true}},
		},
		{
			name:    "percent over 100 is clamped, RFC 3339 reset",
			raw:     `{"primary":{"used_percent":130,"window_minutes":300,"resets_at":"2026-12-19T18:00:00Z"}}`,
			ok:      true,
			windows: []Window{{ID: "primary", Kind: "session", UsedPercent: 100, WindowMinutes: 300, ResetsAt: "2026-12-19T18:00:00Z"}},
		},
		{name: "no windows", raw: `{"primary":null,"secondary":null}`},
		{name: "not JSON", raw: `nope`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			l, ok := parseCodexRateLimits([]byte(c.raw), at, testNow)
			if ok != c.ok {
				t.Fatalf("ok = %v, want %v", ok, c.ok)
			}
			if !ok {
				return
			}
			if l.Plan != c.plan || l.Status != StatusOK {
				t.Errorf("plan %q status %q", l.Plan, l.Status)
			}
			got, _ := json.Marshal(l.Windows)
			want, _ := json.Marshal(c.windows)
			if string(got) != string(want) {
				t.Errorf("windows\n got %s\nwant %s", got, want)
			}
		})
	}
}

// codexCount is one token_count row with the session's running total.
func codexCount(ts string, in, cached, out int64, rate string) string {
	if rate == "" {
		rate = "null"
	}
	return fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":%d,"cached_input_tokens":%d,"output_tokens":%d,"total_tokens":%d},"last_token_usage":{"input_tokens":1,"cached_input_tokens":0,"output_tokens":1,"total_tokens":2}},"rate_limits":%s}}`+"\n",
		ts, in, cached, out, in+out, rate)
}

func TestCodexReport(t *testing.T) {
	s := newTestService(t)
	writeFile(t, filepath.Join(s.CodexDir, "auth.json"), `{}`)
	reset := testNow.Add(3 * time.Hour).Unix()
	older := `{"primary":{"used_percent":10,"window_minutes":300,"resets_at":1}}`
	newer := fmt.Sprintf(`{"primary":{"used_percent":33,"window_minutes":300,"resets_at":%d},"secondary":{"used_percent":7,"window_minutes":10080,"resets_at":%d},"plan_type":"pro"}`, reset, reset+86400)
	a := `{"timestamp":"2026-12-18T09:00:00Z","type":"session_meta","payload":{"id":"a"}}` + "\n" +
		`{"timestamp":"2026-12-18T09:00:01Z","type":"turn_context","payload":{"model":"gpt-5-codex"}}` + "\n" +
		codexCount("2026-12-18T09:00:05Z", 1000, 400, 100, older) +
		codexCount("2026-12-18T09:00:06Z", 1000, 400, 100, "") + // written again: no new response
		codexCount("2026-12-19T10:00:00Z", 3000, 1400, 300, newer) +
		`not json` + "\n"
	writeFile(t, filepath.Join(s.CodexDir, "sessions", "2026", "12", "18", "rollout-a.jsonl"), a)
	// A fork copies the first response (same time and total), then adds its own.
	b := `{"timestamp":"2026-12-19T11:00:00Z","type":"turn_context","payload":{"model":"gpt-5"}}` + "\n" +
		codexCount("2026-12-18T09:00:05Z", 1000, 400, 100, "") +
		codexCount("2026-12-19T11:00:05Z", 1500, 400, 200, "")
	writeFile(t, filepath.Join(s.CodexDir, "archived_sessions", "rollout-b.jsonl"), b)
	// An old file outside the window is not even read.
	old := filepath.Join(s.CodexDir, "sessions", "2026", "01", "01", "rollout-old.jsonl")
	writeFile(t, old, codexCount("2026-01-01T09:00:00Z", 999999, 0, 0, ""))
	_ = os.Chtimes(old, testNow.AddDate(0, -6, 0), testNow.AddDate(0, -6, 0))

	rep := s.Report(ProviderCodex, 30, time.UTC)
	if !rep.SignedIn || rep.Limits.Status != StatusOK || rep.Limits.Plan != "pro" || len(rep.Limits.Windows) != 2 {
		t.Fatalf("limits = %+v", rep.Limits)
	}
	if w := rep.Limits.Windows[0]; w.Kind != "session" || w.UsedPercent != 33 {
		t.Errorf("newest snapshot not used: %+v", w)
	}
	h := rep.History
	if len(h.Daily) != 30 || h.Daily[29].Date != "2026-12-19" || h.Daily[28].Date != "2026-12-18" {
		t.Fatalf("days = %d, last %v", len(h.Daily), h.Daily[len(h.Daily)-1])
	}
	want18 := Tokens{Input: 600, Output: 100, CacheRead: 400}
	want19 := Tokens{Input: 1000 + 500, Output: 200 + 100, CacheRead: 1000}
	if h.Daily[28].Tokens != want18 || h.Daily[29].Tokens != want19 {
		t.Errorf("days: 18 = %+v, 19 = %+v", h.Daily[28].Tokens, h.Daily[29].Tokens)
	}
	if h.Messages != 3 || h.Sessions != 2 {
		t.Errorf("messages %d sessions %d", h.Messages, h.Sessions)
	}
	if len(h.Models) != 2 || h.Models[0].Model != "gpt-5-codex" || h.Models[1].Model != "gpt-5" {
		t.Errorf("models = %+v", h.Models)
	}
}

func TestCodexLimitStatuses(t *testing.T) {
	cases := []struct {
		name   string
		signed bool
		want   string
	}{{"not signed in", false, StatusSignedOut}, {"signed in, no session yet", true, StatusNoData}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newTestService(t)
			if c.signed {
				writeFile(t, filepath.Join(s.CodexDir, "auth.json"), `{}`)
			}
			rep := s.Report(ProviderCodex, 30, time.UTC)
			if rep.Limits.Status != c.want || rep.SignedIn != c.signed {
				t.Errorf("status %q signedIn %v", rep.Limits.Status, rep.SignedIn)
			}
		})
	}
}

func claudeRow(ts, id, model string, in, out, cw, cr int) string {
	return fmt.Sprintf(`{"type":"assistant","timestamp":%q,"requestId":"req_%s","message":{"id":%q,"model":%q,"role":"assistant","content":[{"type":"text","text":"x"}],"usage":{"input_tokens":%d,"output_tokens":%d,"cache_creation_input_tokens":%d,"cache_read_input_tokens":%d}}}`+"\n",
		ts, id, id, model, in, out, cw, cr)
}

func TestClaudeHistory(t *testing.T) {
	cases := []struct {
		name     string
		loc      *time.Location
		lastDay  Tokens
		messages int
	}{
		{"UTC days", time.UTC, Tokens{Input: 10 + 5, Output: 20 + 7, CacheWrite: 30, CacheRead: 40}, 3},
		// 23:30 UTC on the 18th is already the 19th at UTC+2.
		{"a zone east of UTC", time.FixedZone("UTC+2", 2*3600), Tokens{Input: 10 + 5 + 100, Output: 20 + 7 + 1, CacheWrite: 30, CacheRead: 40}, 3},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newTestService(t)
			p := filepath.Join(s.ClaudeDir, "projects", "D--work-app")
			main := `{"type":"user","timestamp":"2026-12-19T09:00:00Z","message":{"role":"user","content":"hi with \"usage\" and \"assistant\" words"}}` + "\n" +
				claudeRow("2026-12-19T09:00:01Z", "msg_1", "claude-opus-5-5", 10, 20, 30, 40) +
				claudeRow("2026-12-19T09:00:01Z", "msg_1", "claude-opus-5-5", 10, 20, 30, 40) + // second content block, same response
				claudeRow("2026-12-19T09:00:02Z", "msg_s", "<synthetic>", 999, 999, 0, 0) +
				claudeRow("2026-12-18T23:30:00Z", "msg_0", "claude-haiku-5-5", 100, 1, 0, 0) +
				claudeRow("2026-10-01T10:00:00Z", "msg_old", "claude-opus-5-5", 5000, 0, 0, 0) // outside the 30 days
			writeFile(t, filepath.Join(p, "s1.jsonl"), main)
			// A subagent's transcript, in the session's folder, counts too; a resumed copy does not double.
			writeFile(t, filepath.Join(p, "s1", "subagents", "agent-1.jsonl"), claudeRow("2026-12-19T09:05:00Z", "msg_2", "claude-sonnet-5-5", 5, 7, 0, 0))
			writeFile(t, filepath.Join(p, "s2.jsonl"), claudeRow("2026-12-19T09:00:01Z", "msg_1", "claude-opus-5-5", 10, 20, 30, 40))
			rep := s.Report(ProviderClaude, 30, c.loc)
			h := rep.History
			if got := h.Daily[29].Tokens; got != c.lastDay {
				t.Errorf("today = %+v, want %+v", got, c.lastDay)
			}
			if h.Messages != c.messages {
				t.Errorf("messages = %d, want %d", h.Messages, c.messages)
			}
			if h.Models[0].Model != "claude-haiku-5-5" || len(h.Models) != 3 {
				t.Errorf("models = %+v", h.Models)
			}
			for _, m := range h.Models {
				if m.Model == "<synthetic>" {
					t.Error("synthetic rows counted")
				}
			}
			if rep.Limits.Status != StatusSignedOut || rep.SignedIn {
				t.Errorf("no credentials: status %q", rep.Limits.Status)
			}
		})
	}
}

// writeCreds writes a credentials file like Claude Code's.
func writeCreds(t *testing.T, s *Service, expiresAt time.Time) {
	writeFile(t, filepath.Join(s.ClaudeDir, ".credentials.json"), fmt.Sprintf(
		`{"claudeAiOauth":{"accessToken":%q,"refreshToken":"rt-FAKE","expiresAt":%d,"subscriptionType":"max","rateLimitTier":"default_claude_max_20x"}}`,
		fakeToken, expiresAt.UnixMilli()))
}

func TestClaudeLimits(t *testing.T) {
	keyed := `{"five_hour":{"utilization":37.0,"resets_at":"2026-12-19T17:00:00.123+00:00"},"seven_day":{"utilization":61.5,"resets_at":"2026-12-22T08:00:00Z"},"seven_day_opus":{"utilization":12,"resets_at":null},"seven_day_oauth_apps":null}`
	list := `{"limits":[{"kind":"weekly_scoped","percent":9,"resets_at":"2026-12-22T08:00:00Z","scope":{"model":{"display_name":"Opus"}}},{"kind":"session","percent":50,"severity":"normal","resets_at":"2026-12-19T17:00:00Z"},{"kind":"weekly_all","percent":20}]}`
	cases := []struct {
		name     string
		creds    bool
		expired  bool
		setupEnv bool
		status   int
		body     string
		retry    string
		want     string
		windows  string // kinds and percents, "session:37 weekly:61.5 weekly/Opus:12"
		requests int32
	}{
		{name: "keyed answer", creds: true, status: 200, body: keyed, want: StatusOK, windows: "session:37 weekly:61.5 weekly/Opus:12", requests: 1},
		{name: "list answer", creds: true, status: 200, body: list, want: StatusOK, windows: "session:50 weekly:20 weekly/Opus:9", requests: 1},
		{name: "rate limited", creds: true, status: 429, retry: "120", want: StatusRateLimited, requests: 1},
		{name: "token refused", creds: true, status: 401, want: StatusRefused, requests: 1},
		{name: "server error", creds: true, status: 503, want: StatusError, requests: 1},
		{name: "not signed in", want: StatusSignedOut},
		{name: "setup token", setupEnv: true, want: StatusSetupToken},
		{name: "expired token", creds: true, expired: true, want: StatusExpired},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var logs bytes.Buffer
			log.SetOutput(&logs)
			defer log.SetOutput(os.Stderr)
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				if r.Header.Get("Authorization") != "Bearer "+fakeToken || r.Header.Get("anthropic-beta") != "oauth-2025-04-20" {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if c.retry != "" {
					w.Header().Set("Retry-After", c.retry)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(c.body))
			}))
			defer srv.Close()
			s := newTestService(t)
			s.UsageURL = srv.URL
			if c.creds {
				exp := testNow.Add(time.Hour)
				if c.expired {
					exp = testNow.Add(-time.Hour)
				}
				writeCreds(t, s, exp)
			}
			if c.setupEnv {
				s.Getenv = func(k string) string {
					if k == "CLAUDE_CODE_OAUTH_TOKEN" {
						return "sk-ant-oat01-setup"
					}
					return ""
				}
			}
			rep := s.Report(ProviderClaude, 30, time.UTC)
			// A second call within the minute is answered from the cache.
			rep2 := s.Report(ProviderClaude, 30, time.UTC)
			if rep.Limits.Status != c.want || rep2.Limits.Status != c.want {
				t.Fatalf("status %q then %q, want %q", rep.Limits.Status, rep2.Limits.Status, c.want)
			}
			if got := hits.Load(); got != c.requests {
				t.Errorf("endpoint called %d times, want %d", got, c.requests)
			}
			if c.windows != "" {
				var parts []string
				for _, w := range rep.Limits.Windows {
					k := w.Kind
					if w.Model != "" {
						k += "/" + w.Model
					}
					parts = append(parts, fmt.Sprintf("%s:%g", k, w.UsedPercent))
				}
				if got := strings.Join(parts, " "); got != c.windows {
					t.Errorf("windows %q, want %q", got, c.windows)
				}
				if rep.Limits.Plan != "max" {
					t.Errorf("plan %q", rep.Limits.Plan)
				}
			}
			if c.want == StatusRateLimited && rep.Limits.RetryAt != testNow.Add(2*time.Minute).Format(time.RFC3339) {
				t.Errorf("retryAt %q", rep.Limits.RetryAt)
			}
			out, _ := json.Marshal([]Report{rep, rep2})
			for _, secret := range []string{fakeToken, "rt-FAKE", "sk-ant-oat01-setup"} {
				if bytes.Contains(out, []byte(secret)) || strings.Contains(logs.String(), secret) {
					t.Fatalf("a token reached the answer or the log")
				}
			}
		})
	}
}

// TestClaudeLimitsCache checks the minute of cache, the stale reading kept after a failure and a
// new sign-in dropping the old account's reading.
func TestClaudeLimitsCache(t *testing.T) {
	var status atomic.Int32
	status.Store(200)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(int(status.Load()))
		_, _ = w.Write([]byte(`{"five_hour":{"utilization":10,"resets_at":"2026-12-19T17:00:00Z"}}`))
	}))
	defer srv.Close()
	s := newTestService(t)
	s.UsageURL = srv.URL
	now := testNow
	s.Now = func() time.Time { return now }
	writeCreds(t, s, testNow.Add(24*time.Hour))

	if l := s.claudeLimits(); l.Status != StatusOK || l.Stale {
		t.Fatalf("first: %+v", l)
	}
	now = now.Add(30 * time.Second)
	s.claudeLimits()
	if hits.Load() != 1 {
		t.Fatalf("asked again within the minute")
	}
	now = now.Add(31 * time.Second)
	status.Store(429)
	l := s.claudeLimits()
	if hits.Load() != 2 || l.Status != StatusOK || !l.Stale || l.StaleReason != StatusRateLimited || len(l.Windows) != 1 {
		t.Fatalf("after a 429: hits %d, %+v", hits.Load(), l)
	}
	// The backoff (5 minutes, no Retry-After) holds even after the minute.
	now = now.Add(2 * time.Minute)
	s.claudeLimits()
	if hits.Load() != 2 {
		t.Fatalf("asked during the backoff")
	}
	// A new token (renewed, or another account): the old reading goes, the wait asked for stays.
	writeFile(t, filepath.Join(s.ClaudeDir, ".credentials.json"), `{"claudeAiOauth":{"accessToken":"other-FAKE","expiresAt":9999999999999}}`)
	status.Store(200)
	if l := s.claudeLimits(); hits.Load() != 2 || l.Status != StatusRateLimited || len(l.Windows) != 0 || l.CallsLastHour != 2 || l.LastCallStatus != 429 {
		t.Fatalf("new token during the backoff: hits %d %+v", hits.Load(), l)
	}
	now = now.Add(4 * time.Minute)
	if l := s.claudeLimits(); l.Stale || l.Status != StatusOK || hits.Load() != 3 || l.CallsLastHour != 3 {
		t.Fatalf("new token after the backoff: hits %d %+v", hits.Load(), l)
	}
	// Requests older than an hour are not counted.
	now = now.Add(61 * time.Minute)
	if l := s.claudeLimits(); l.CallsLastHour != 1 || l.LastCallStatus != 200 {
		t.Fatalf("calls of the last hour: %+v", l)
	}
}

// When the token on disk expires (the CLI did not run for a few hours), the last reading of that
// token stays on screen marked stale, nothing is asked with it, and the renewed token reads afresh.
func TestClaudeLimitsExpiredKeepsLastReading(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"five_hour":{"utilization":37.0,"resets_at":"2026-12-19T17:00:00Z"}}`))
	}))
	defer srv.Close()
	s := newTestService(t)
	s.UsageURL = srv.URL
	writeCreds(t, s, testNow.Add(time.Hour))
	if l := s.ClaudeLimits(); l.Status != StatusOK || l.Stale || len(l.Windows) != 1 {
		t.Fatalf("first reading %+v", l)
	}
	writeCreds(t, s, testNow.Add(-time.Minute))
	l := s.ClaudeLimits()
	if l.Status != StatusOK || !l.Stale || l.StaleReason != StatusExpired || len(l.Windows) != 1 || l.Plan != "max" {
		t.Fatalf("expired token: %+v", l)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("endpoint called %d times with an expired token, want 1 in all", got)
	}
	// The CLI renews the token: another token, read again even within the cache minute.
	writeFile(t, filepath.Join(s.ClaudeDir, ".credentials.json"), fmt.Sprintf(
		`{"claudeAiOauth":{"accessToken":%q,"expiresAt":%d,"subscriptionType":"max"}}`, fakeToken, testNow.Add(8*time.Hour).UnixMilli()))
	if l := s.ClaudeLimits(); l.Status != StatusOK || l.Stale {
		t.Fatalf("same token renewed: %+v", l)
	}
	writeFile(t, filepath.Join(s.ClaudeDir, ".credentials.json"), fmt.Sprintf(
		`{"claudeAiOauth":{"accessToken":"renewed-FAKE","expiresAt":%d,"subscriptionType":"max"}}`, testNow.Add(8*time.Hour).UnixMilli()))
	if l := s.ClaudeLimits(); l.Status != StatusOK || l.Stale {
		t.Fatalf("renewed token: %+v", l)
	}
	if got := hits.Load(); got != 2 {
		t.Fatalf("endpoint called %d times, want 2", got)
	}
}

func TestRetryAfter(t *testing.T) {
	cases := []struct {
		h    string
		want time.Duration
	}{
		{"", 0}, {"0", 0}, {"-5", 0}, {"90", 90 * time.Second},
		{testNow.Add(3 * time.Minute).Format(http.TimeFormat), 3 * time.Minute},
		{testNow.Add(-time.Minute).Format(http.TimeFormat), 0}, {"soon", 0},
	}
	for _, c := range cases {
		if got := retryAfter(c.h, testNow); got != c.want {
			t.Errorf("retryAfter(%q) = %v, want %v", c.h, got, c.want)
		}
	}
}

func TestEndpointFromEnv(t *testing.T) {
	cases := []struct{ v, want string }{
		{"", ClaudeUsageURL},
		{"http://127.0.0.1:3150/usage", "http://127.0.0.1:3150/usage"},
		{"http://localhost:9/x", "http://localhost:9/x"},
		{"http://[::1]:9/x", "http://[::1]:9/x"},
		{"https://evil.example/usage", ClaudeUsageURL},
		{"http://127.0.0.1.evil.example/usage", ClaudeUsageURL},
		{"file:///etc/passwd", ClaudeUsageURL},
	}
	for _, c := range cases {
		got := EndpointFromEnv(func(k string) string {
			if k == TestURLEnv {
				return c.v
			}
			return ""
		})
		if got != c.want {
			t.Errorf("%q: %q, want %q", c.v, got, c.want)
		}
	}
}

func TestLimitsFollowTheActiveAccount(t *testing.T) {
	s := newTestService(t)
	other := t.TempDir()
	writeFile(t, filepath.Join(s.ClaudeDir, ".credentials.json"), `{"claudeAiOauth":{"accessToken":"default-FAKE","expiresAt":9999999999999}}`)
	s.Accounts = func() (string, []string) { return other, []string{s.ClaudeDir, other} }
	if l := s.ClaudeLimits(); l.Status != StatusSignedOut {
		t.Fatalf("the active account has no sign-in, got %+v", l)
	}
}
