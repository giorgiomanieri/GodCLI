package usage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"
)

// claudeEntry reads one assistant row of a Claude Code transcript; ok is false for every other
// row and for the rows the CLI writes itself (model "<synthetic>").
func claudeEntry(line []byte) (e entry, ok bool) {
	if !bytes.Contains(line, []byte(`"usage"`)) || !bytes.Contains(line, []byte(`"assistant"`)) {
		return e, false // fast path: most rows are not responses
	}
	var row struct {
		Type      string `json:"type"`
		Timestamp string `json:"timestamp"`
		RequestID string `json:"requestId"`
		Message   struct {
			ID    string `json:"id"`
			Model string `json:"model"`
			Usage *struct {
				In  float64 `json:"input_tokens"`
				Out float64 `json:"output_tokens"`
				CC  float64 `json:"cache_creation_input_tokens"`
				CR  float64 `json:"cache_read_input_tokens"`
			} `json:"usage"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &row) != nil || row.Type != "assistant" || row.Message.Usage == nil {
		return e, false
	}
	if row.Message.Model == "" || row.Message.Model == "<synthetic>" {
		return e, false
	}
	t, err := time.Parse(time.RFC3339Nano, row.Timestamp)
	if err != nil {
		return e, false
	}
	// A response with several content blocks is written once per block, with the same id.
	e.key = "c:" + row.Message.ID + ":" + row.RequestID
	if row.Message.ID == "" && row.RequestID == "" {
		e.key = "c:" + row.Timestamp
	}
	u := row.Message.Usage
	e.at, e.model = t.UnixMilli(), row.Message.Model
	e.tok = Tokens{Input: int64(u.In), Output: int64(u.Out), CacheWrite: int64(u.CC), CacheRead: int64(u.CR)}
	return e, true
}

// ── Plan limits ──────────────────────────────────────────────────────────────

// The endpoint is shared with Claude Code's /usage screen and rate-limited after a few calls:
// an answer is reused for a minute, a 429 backs off (Retry-After, else 5 minutes doubling up to a
// quarter of an hour) and a network error or a 5xx waits 30 seconds; meanwhile the last answer is shown.
const (
	limitsCacheFor = time.Minute
	transientRetry = 30 * time.Second
	backoffBase    = 5 * time.Minute
	backoffCap     = 15 * time.Minute
	requestTimeout = 8 * time.Second
)

// limitCache holds the last answer of the usage endpoint. Only a hash of the token is kept, to
// notice another sign-in.
type limitCache struct {
	mu        sync.Mutex
	tokenHash [32]byte
	last      *Limits // last good reading
	failure   *Limits // the last refresh's failure, nil when it succeeded
	next      time.Time
	fails429  int
	calls     []callRecord // GodCLI's requests of the last hour
}

// callRecord is one request to the endpoint: when, and its HTTP status (0: no answer).
type callRecord struct {
	at     time.Time
	status int
}

// record notes a request and forgets those older than an hour.
func (c *limitCache) record(now time.Time, status int) {
	keep := c.calls[:0]
	for _, r := range c.calls {
		if now.Sub(r.at) < time.Hour {
			keep = append(keep, r)
		}
	}
	c.calls = append(keep, callRecord{now, status})
}

// withCalls adds the count of the last hour's requests to l.
func (c *limitCache) withCalls(l Limits, now time.Time) Limits {
	n := 0
	for _, r := range c.calls {
		if now.Sub(r.at) < time.Hour {
			n++
		}
	}
	l.CallsLastHour = n
	if len(c.calls) > 0 {
		last := c.calls[len(c.calls)-1]
		l.LastCallAt, l.LastCallStatus = last.at.UTC().Format(time.RFC3339), last.status
	}
	return l
}

// claudeCreds is what the credentials file says; the token stays inside this package.
type claudeCreds struct {
	token   string
	expired bool
	plan    string
}

// readClaudeCreds reads <ClaudeDir>/.credentials.json at the time of the request. The status is
// StatusOK when there is a usable token, else why there is none.
func (s *Service) readClaudeCreds() (claudeCreds, string) {
	dir, _ := s.claudeDirs()
	raw, err := os.ReadFile(filepath.Join(dir, ".credentials.json"))
	if err != nil {
		if s.setupToken() {
			return claudeCreds{}, StatusSetupToken
		}
		return claudeCreds{}, StatusSignedOut
	}
	var f struct {
		OAuth *struct {
			AccessToken      string   `json:"accessToken"`
			ExpiresAt        *float64 `json:"expiresAt"`
			SubscriptionType string   `json:"subscriptionType"`
			RateLimitTier    string   `json:"rateLimitTier"`
		} `json:"claudeAiOauth"`
	}
	if json.Unmarshal(raw, &f) != nil || f.OAuth == nil || f.OAuth.AccessToken == "" {
		return claudeCreds{}, StatusSignedOut
	}
	c := claudeCreds{token: f.OAuth.AccessToken, plan: f.OAuth.SubscriptionType}
	if f.OAuth.ExpiresAt != nil && int64(*f.OAuth.ExpiresAt) < s.Now().UnixMilli() {
		c.expired = true
	}
	return c, StatusOK
}

// setupToken reports a CLAUDE_CODE_OAUTH_TOKEN sign-in (`claude setup-token`): in the
// environment or in settings.json's env. The endpoint does not answer such tokens, so it is only
// detected, never sent.
func (s *Service) setupToken() bool {
	usable := func(v string) bool { return v != "" && v != "empty" }
	if usable(s.Getenv("CLAUDE_CODE_OAUTH_TOKEN")) {
		return true
	}
	dir, _ := s.claudeDirs()
	raw, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		return false
	}
	var st struct {
		Env map[string]any `json:"env"`
	}
	if json.Unmarshal(raw, &st) != nil {
		return false
	}
	v, _ := st.Env["CLAUDE_CODE_OAUTH_TOKEN"].(string)
	return usable(v)
}

// claudeLimits answers the plan limits, from the cache when it is recent.
func (s *Service) claudeLimits() Limits {
	creds, status := s.readClaudeCreds()
	if status != StatusOK {
		return Limits{Status: status, Windows: []Window{}}
	}
	c := &s.lim
	c.mu.Lock()
	defer c.mu.Unlock()
	now := s.Now()
	hash := sha256.Sum256([]byte(creds.token))
	if creds.expired {
		// The token on disk lasts a few hours and the CLI renews it only when it runs: nothing is
		// asked with it. The last reading of the same token is shown, marked stale. The cache is
		// left as it is, so the renewed token (another hash) starts afresh.
		if hash == c.tokenHash && c.last != nil {
			l := *c.last
			l.Windows = append([]Window(nil), c.last.Windows...)
			l.Stale, l.StaleReason, l.HTTPStatus, l.RetryAt = true, StatusExpired, 0, ""
			l.Plan = creds.plan
			return l
		}
		return Limits{Status: StatusExpired, Plan: creds.plan, Windows: []Window{}}
	}
	if hash != c.tokenHash {
		// Another sign-in, or the CLI renewed the token: what was read may belong to another account.
		// A wait the endpoint asked for stays: the CLI renews its token every few hours, and asking
		// again at once only earns another 429 and a longer wait.
		c.tokenHash, c.last = hash, nil
		if c.fails429 == 0 {
			c.next, c.failure = time.Time{}, nil
		}
	}
	if now.Before(c.next) {
		return c.withCalls(c.result(creds.plan), now)
	}
	c.next = now.Add(limitsCacheFor)
	res, err := s.fetchUsage(creds.token)
	c.record(now, res.status)
	switch {
	case err != nil:
		c.next = now.Add(transientRetry)
		c.failure = &Limits{Status: StatusError}
	case res.status == http.StatusTooManyRequests:
		c.fails429++
		wait := retryAfter(res.retryAfter, now)
		if wait <= 0 {
			wait = min(backoffBase<<(c.fails429-1), backoffCap)
		}
		c.next = now.Add(wait)
		c.failure = &Limits{Status: StatusRateLimited, HTTPStatus: res.status, RetryAt: c.next.UTC().Format(time.RFC3339)}
	case res.status == http.StatusUnauthorized || res.status == http.StatusForbidden:
		c.failure = &Limits{Status: StatusRefused, HTTPStatus: res.status}
	case res.status < 200 || res.status >= 300:
		if res.status >= 500 {
			c.next = now.Add(transientRetry)
		}
		c.failure = &Limits{Status: StatusError, HTTPStatus: res.status}
	default:
		l := normalizeClaude(res.body)
		l.ObservedAt = now.UTC().Format(time.RFC3339)
		c.last, c.failure, c.fails429 = &l, nil, 0
	}
	return c.withCalls(c.result(creds.plan), now)
}

// result is the last good reading (marked stale when the last refresh failed), or the failure.
func (c *limitCache) result(plan string) Limits {
	var l Limits
	switch {
	case c.last != nil:
		l = *c.last
		l.Windows = append([]Window(nil), c.last.Windows...)
		if c.failure != nil {
			l.Stale, l.StaleReason, l.HTTPStatus, l.RetryAt = true, c.failure.Status, c.failure.HTTPStatus, c.failure.RetryAt
		}
	case c.failure != nil:
		l = *c.failure
		l.Windows = []Window{}
	default:
		l = Limits{Status: StatusError, Windows: []Window{}}
	}
	l.Plan = plan
	return l
}

type usageResponse struct {
	status     int
	retryAfter string
	body       []byte
}

// fetchUsage asks the endpoint with the CLI's token. Errors never carry the token: it is only in
// a request header, which neither the request's errors nor this package print.
func (s *Service) fetchUsage(token string) (usageResponse, error) {
	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.UsageURL, nil)
	if err != nil {
		return usageResponse{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("anthropic-beta", "oauth-2025-04-20")
	req.Header.Set("Accept", "application/json")
	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: requestTimeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return usageResponse{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return usageResponse{}, err
	}
	return usageResponse{status: resp.StatusCode, retryAfter: resp.Header.Get("Retry-After"), body: body}, nil
}

// retryAfter reads a Retry-After header (seconds or a date); 0 when absent or past.
func retryAfter(h string, now time.Time) time.Duration {
	if h == "" {
		return 0
	}
	if secs, err := strconv.ParseFloat(h, 64); err == nil {
		if secs <= 0 {
			return 0
		}
		return time.Duration(secs * float64(time.Second))
	}
	if t, err := http.ParseTime(h); err == nil && t.After(now) {
		return t.Sub(now)
	}
	return 0
}

// claudeKeyed are the windows of the endpoint's keyed answer, in the order shown.
var claudeKeyed = []struct{ key, kind, model string }{
	{"five_hour", "session", ""},
	{"seven_day", "weekly", ""},
	{"seven_day_opus", "weekly", "Opus"},
	{"seven_day_sonnet", "weekly", "Sonnet"},
	{"seven_day_oauth_apps", "weekly", "OAuth apps"},
}

// normalizeClaude maps the (unofficial) endpoint's answer, in either of its known shapes: a
// "limits" list of {kind, percent, resets_at, scope.model.display_name}, as the claude-usage plugin
// reads it, or keyed windows {five_hour: {utilization, resets_at}, seven_day: …}.
func normalizeClaude(body []byte) Limits {
	l := Limits{Status: StatusOK, Windows: []Window{}}
	var list struct {
		Limits []struct {
			Kind     string   `json:"kind"`
			Percent  *float64 `json:"percent"`
			ResetsAt string   `json:"resets_at"`
			Scope    *struct {
				Model *struct {
					DisplayName string `json:"display_name"`
				} `json:"model"`
			} `json:"scope"`
		} `json:"limits"`
	}
	if json.Unmarshal(body, &list) == nil && len(list.Limits) > 0 {
		for _, x := range list.Limits {
			if x.Kind == "" || x.Percent == nil {
				continue
			}
			w := Window{ID: x.Kind, Kind: "other", UsedPercent: clampPercent(*x.Percent), ResetsAt: normTime(x.ResetsAt)}
			switch x.Kind {
			case "session":
				w.Kind, w.WindowMinutes = "session", 300
			case "weekly_all", "weekly_scoped", "weekly":
				w.Kind, w.WindowMinutes = "weekly", 7*24*60
			}
			if x.Scope != nil && x.Scope.Model != nil {
				w.Model = x.Scope.Model.DisplayName
			}
			l.Windows = append(l.Windows, w)
		}
		sortWindows(l.Windows)
		return l
	}
	var keyed map[string]json.RawMessage
	if json.Unmarshal(body, &keyed) != nil {
		return l
	}
	for _, k := range claudeKeyed {
		var x *struct {
			Utilization *float64 `json:"utilization"`
			ResetsAt    string   `json:"resets_at"`
		}
		if json.Unmarshal(keyed[k.key], &x) != nil || x == nil || x.Utilization == nil {
			continue
		}
		w := Window{ID: k.key, Kind: k.kind, Model: k.model, UsedPercent: clampPercent(*x.Utilization), ResetsAt: normTime(x.ResetsAt)}
		if k.kind == "session" {
			w.WindowMinutes = 300
		} else {
			w.WindowMinutes = 7 * 24 * 60
		}
		l.Windows = append(l.Windows, w)
	}
	return l
}

// sortWindows puts the 5-hour window first, then the weekly ones (all models before one model).
func sortWindows(ws []Window) {
	rank := func(w Window) int {
		switch {
		case w.Kind == "session":
			return 0
		case w.Kind == "weekly" && w.Model == "":
			return 1
		case w.Kind == "weekly":
			return 2
		}
		return 3
	}
	sort.SliceStable(ws, func(i, j int) bool { return rank(ws[i]) < rank(ws[j]) })
}

func clampPercent(p float64) float64 {
	return max(0, min(100, p))
}

// normTime rewrites a time as RFC 3339 UTC; empty when it cannot be read.
func normTime(s string) string {
	if s == "" {
		return ""
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
