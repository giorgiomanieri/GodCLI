// Package usage tells how much of their plan the user has used with Claude Code and Codex:
// the plan limits (the 5-hour and the weekly windows, with when they reset) and the tokens of
// the last days, counted from the transcripts the CLIs write on this computer.
//
// Codex writes its plan limits into its own session files (the rate_limits of each token_count
// event), so they are read from the newest one. Claude Code keeps them on Anthropic's side: they
// come from the OAuth usage endpoint its /usage screen calls, with the CLI's own access token,
// read from the credentials file only while the request is made and never logged or returned.
package usage

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Providers are the agents this package knows.
const (
	ProviderClaude = "claude"
	ProviderCodex  = "codex"
)

// Statuses of Limits: what the plan limits section shows.
const (
	StatusOK          = "ok"          // windows are filled
	StatusSignedOut   = "signedOut"   // the CLI is not signed in
	StatusExpired     = "expired"     // the saved access token expired (the CLI renews it only when it runs)
	StatusRefused     = "refused"     // the endpoint refused the token (401/403): run the CLI to renew it
	StatusSetupToken  = "setupToken"  // Claude Code signed in with CLAUDE_CODE_OAUTH_TOKEN: no live limits for it
	StatusNoData      = "noData"      // signed in, but nothing says the limits yet (no Codex session with them)
	StatusRateLimited = "rateLimited" // the endpoint said 429 and nothing was read before
	StatusError       = "error"       // the endpoint failed or could not be reached
)

// Tokens are the counts of one or more responses. Input excludes the cached input.
type Tokens struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheWrite int64 `json:"cacheWrite"`
	CacheRead  int64 `json:"cacheRead"`
}

// Total is every token counted.
func (t Tokens) Total() int64 { return t.Input + t.Output + t.CacheWrite + t.CacheRead }

func (t *Tokens) add(o Tokens) {
	t.Input += o.Input
	t.Output += o.Output
	t.CacheWrite += o.CacheWrite
	t.CacheRead += o.CacheRead
}

// Day is the tokens of one calendar day ("2026-12-19").
type Day struct {
	Date string `json:"date"`
	Tokens
}

// ModelShare is the tokens one model used in the period.
type ModelShare struct {
	Model    string `json:"model"`
	Messages int    `json:"messages"`
	Tokens
}

// History is the tokens of the last days, oldest day first, zero-filled.
type History struct {
	Days     int          `json:"days"`
	TimeZone string       `json:"timeZone"`
	Daily    []Day        `json:"daily"`
	Models   []ModelShare `json:"models"`
	Totals   Tokens       `json:"totals"`
	Messages int          `json:"messages"`
	Sessions int          `json:"sessions"`
}

// Window is one plan limit: how much of it is used and when it starts again.
type Window struct {
	// ID is the source's name ("five_hour", "primary"…); Kind is "session", "weekly" or "other".
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// Model is set when the limit is for one model only ("Opus").
	Model         string  `json:"model,omitempty"`
	UsedPercent   float64 `json:"usedPercent"`
	WindowMinutes int64   `json:"windowMinutes,omitempty"`
	// ResetsAt is RFC 3339, empty when unknown.
	ResetsAt string `json:"resetsAt,omitempty"`
	// Passed: the reading is older than the reset, so the window has started again since.
	Passed bool `json:"passed,omitempty"`
}

// Limits is the plan limits section of a report.
type Limits struct {
	Status  string   `json:"status"`
	Plan    string   `json:"plan,omitempty"`
	Windows []Window `json:"windows"`
	// ObservedAt is when the windows were read (RFC 3339): the endpoint's answer or the Codex event.
	ObservedAt string `json:"observedAt,omitempty"`
	// Stale: the last refresh failed and these are the windows read before it.
	Stale bool `json:"stale,omitempty"`
	// StaleReason is the status of the failed refresh (rateLimited, error, expired).
	StaleReason string `json:"staleReason,omitempty"`
	HTTPStatus  int    `json:"httpStatus,omitempty"`
	// RetryAt is when the endpoint is asked again after a 429 (RFC 3339).
	RetryAt string `json:"retryAt,omitempty"`
	// CallsLastHour is how many times GodCLI asked the endpoint in the last hour; LastCallAt and
	// LastCallStatus are its last request (0: a network error). Claude Code's own reads of the same
	// endpoint, which share its rate limit, are not counted: GodCLI cannot see them.
	CallsLastHour  int    `json:"callsLastHour,omitempty"`
	LastCallAt     string `json:"lastCallAt,omitempty"`
	LastCallStatus int    `json:"lastCallStatus,omitempty"`
}

// Report is everything the Utilizzo view shows for one agent.
type Report struct {
	Provider string  `json:"provider"`
	SignedIn bool    `json:"signedIn"`
	Limits   Limits  `json:"limits"`
	History  History `json:"history"`
}

// Service reads the usage. Its zero value is not usable: build it with New.
type Service struct {
	// ClaudeDir is CLAUDE_CONFIG_DIR or ~/.claude; CodexDir is CODEX_HOME or ~/.codex.
	ClaudeDir string
	CodexDir  string
	// UsageURL is Claude's OAuth usage endpoint (a test server in the tests).
	UsageURL string
	Client   *http.Client
	Now      func() time.Time
	// Getenv reads the environment (CLAUDE_CODE_OAUTH_TOKEN); os.Getenv by default.
	Getenv func(string) string
	// Accounts, when set, gives the folder of the Claude account GodCLI starts Claude with (its
	// plan limits are the ones shown) and the folders of every Claude account (their tokens all
	// count). Unset: ClaudeDir alone.
	Accounts func() (active string, all []string)

	filesMu sync.Mutex
	files   map[string]*parsedFile

	lim limitCache
}

// ClaudeUsageURL is the endpoint Claude Code's /usage screen reads.
const ClaudeUsageURL = "https://api.anthropic.com/api/oauth/usage"

// TestURLEnv names a URL that replaces the endpoint, for live tests of GodCLI against a fake
// server. Only a loopback URL is taken: the token must never go to another host.
const TestURLEnv = "GODCLI_CLAUDE_USAGE_URL"

// EndpointFromEnv is the endpoint to use: TestURLEnv when it is a loopback URL, else ClaudeUsageURL.
func EndpointFromEnv(getenv func(string) string) string {
	raw := getenv(TestURLEnv)
	u, err := url.Parse(raw)
	if raw == "" || err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ClaudeUsageURL
	}
	switch u.Hostname() {
	case "127.0.0.1", "localhost", "::1":
		return raw
	}
	return ClaudeUsageURL
}

// New builds a Service on the given folders.
func New(claudeDir, codexDir string) *Service {
	return &Service{
		ClaudeDir: claudeDir,
		CodexDir:  codexDir,
		UsageURL:  ClaudeUsageURL,
		Client:    &http.Client{Timeout: requestTimeout},
		Now:       time.Now,
		Getenv:    os.Getenv,
		files:     map[string]*parsedFile{},
	}
}

// DefaultDirs follows CLAUDE_CONFIG_DIR and CODEX_HOME like the CLIs do.
func DefaultDirs() (claudeDir, codexDir string) {
	home, _ := os.UserHomeDir()
	claudeDir, codexDir = filepath.Join(home, ".claude"), filepath.Join(home, ".codex")
	if v := os.Getenv("CLAUDE_CONFIG_DIR"); v != "" {
		claudeDir = filepath.Clean(v)
	}
	if v := os.Getenv("CODEX_HOME"); v != "" {
		codexDir = filepath.Clean(v)
	}
	return claudeDir, codexDir
}

// claudeDirs is the active Claude account's folder and the folders of all of them.
func (s *Service) claudeDirs() (string, []string) {
	if s.Accounts != nil {
		if active, all := s.Accounts(); active != "" {
			if len(all) == 0 {
				all = []string{active}
			}
			return active, all
		}
	}
	return s.ClaudeDir, []string{s.ClaudeDir}
}

// MaxDays bounds the history asked for.
const MaxDays = 90

// ClaudeLimits reads only Claude's plan limits (cheap: the history is not scanned), for a page
// that waits for the CLI to renew its token.
func (s *Service) ClaudeLimits() Limits {
	return s.claudeLimits()
}

// Report reads one agent's limits and its history of the last days, with the days in loc.
func (s *Service) Report(provider string, days int, loc *time.Location) Report {
	if days < 1 {
		days = 30
	}
	if days > MaxDays {
		days = MaxDays
	}
	if loc == nil {
		loc = time.Local
	}
	now := s.Now()
	from := startOfWindow(now, days, loc)
	rep := Report{Provider: provider}
	switch provider {
	case ProviderClaude:
		_, dirs := s.claudeDirs()
		roots := make([]string, 0, len(dirs))
		for _, d := range dirs {
			roots = append(roots, filepath.Join(d, "projects"))
		}
		files := s.scan(provider, roots, from)
		rep.History = aggregate(files, days, now, loc)
		rep.Limits = s.claudeLimits()
		rep.SignedIn = rep.Limits.Status != StatusSignedOut
	case ProviderCodex:
		files := s.scan(provider, []string{filepath.Join(s.CodexDir, "sessions"), filepath.Join(s.CodexDir, "archived_sessions")}, from)
		rep.History = aggregate(files, days, now, loc)
		_, err := os.Stat(filepath.Join(s.CodexDir, "auth.json"))
		rep.SignedIn = err == nil
		rep.Limits = codexLimits(files, rep.SignedIn, now)
	}
	return rep
}
