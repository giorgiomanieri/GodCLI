// Package agents tells which agent CLIs are installed, which version is the
// latest, and which models each one offers.
package agents

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Model is one model an agent can run, with its reasoning efforts.
type Model struct {
	ID            string   `json:"id"`
	Label         string   `json:"label"`
	Efforts       []string `json:"efforts"`
	DefaultEffort string   `json:"defaultEffort"`
}

// Agent is what the interface shows about one CLI.
type Agent struct {
	Provider        string  `json:"provider"`
	Installed       bool    `json:"installed"`
	Version         string  `json:"version"`
	Latest          string  `json:"latest"`
	UpdateAvailable bool    `json:"updateAvailable"`
	Models          []Model `json:"models"`
	DefaultModel    string  `json:"defaultModel"`
}

var claudeEfforts = []string{"low", "medium", "high", "xhigh", "max"}

// claudeModels: the aliases Claude Code resolves to the newest model, then the pinned versions.
var claudeModels = []Model{
	{ID: "", Label: "Predefinito", Efforts: claudeEfforts},
	{ID: "fable", Label: "Fable (ultimo)", Efforts: claudeEfforts},
	{ID: "opus", Label: "Opus (ultimo)", Efforts: claudeEfforts},
	{ID: "sonnet", Label: "Sonnet (ultimo)", Efforts: claudeEfforts},
	{ID: "haiku", Label: "Haiku (ultimo)", Efforts: []string{}},
	{ID: "claude-fable-5-2", Label: "Fable 5.2", Efforts: claudeEfforts},
	{ID: "claude-opus-5-5", Label: "Opus 5.5", Efforts: claudeEfforts},
	{ID: "claude-sonnet-5-5", Label: "Sonnet 5.5", Efforts: claudeEfforts},
	{ID: "claude-haiku-5-5", Label: "Haiku 5.5", Efforts: []string{}},
}

// npm packages the CLIs are published as, for the latest version.
var packages = map[string]string{"claude": "@anthropic-ai/claude-code", "codex": "@openai/codex"}

// Service caches what is slow to learn: versions for a minute, the latest releases for an hour.
type Service struct {
	// CodexHome is where Codex keeps models_cache.json and config.toml.
	CodexHome string
	lookPath  func(string) (string, error)
	client    *http.Client

	mu      sync.Mutex
	version map[string]cached
	latest  map[string]cached
}

type cached struct {
	value string
	at    time.Time
}

// New returns a Service.
func New() *Service {
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		if h, err := os.UserHomeDir(); err == nil {
			home = filepath.Join(h, ".codex")
		}
	}
	return &Service{CodexHome: home, lookPath: exec.LookPath, client: &http.Client{Timeout: 5 * time.Second},
		version: map[string]cached{}, latest: map[string]cached{}}
}

// List returns both agents.
func (s *Service) List(ctx context.Context) []Agent {
	out := make([]Agent, 2)
	var wg sync.WaitGroup
	for i, p := range []string{"claude", "codex"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i] = s.agent(ctx, p)
		}()
	}
	wg.Wait()
	return out
}

func (s *Service) agent(ctx context.Context, provider string) Agent {
	a := Agent{Provider: provider}
	a.Version = s.installedVersion(ctx, provider)
	a.Installed = a.Version != ""
	a.Latest = s.latestVersion(ctx, provider)
	a.UpdateAvailable = a.Installed && a.Latest != "" && newer(a.Latest, a.Version)
	if provider == "claude" {
		a.Models = claudeModels
	} else {
		a.Models, a.DefaultModel = s.codexModels()
	}
	return a
}

// ForgetVersion drops the cached version after an update.
func (s *Service) ForgetVersion(provider string) {
	s.mu.Lock()
	delete(s.version, provider)
	s.mu.Unlock()
}

var versionRe = regexp.MustCompile(`\d+\.\d+\.\d+`)

func (s *Service) installedVersion(ctx context.Context, provider string) string {
	s.mu.Lock()
	c, ok := s.version[provider]
	s.mu.Unlock()
	if ok && time.Since(c.at) < time.Minute {
		return c.value
	}
	v := ""
	if path, err := s.lookPath(provider); err == nil {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, path, "--version")
		hideWindow(cmd)
		if out, err := cmd.Output(); err == nil {
			v = versionRe.FindString(string(out))
		}
	}
	s.mu.Lock()
	s.version[provider] = cached{v, time.Now()}
	s.mu.Unlock()
	return v
}

func (s *Service) latestVersion(ctx context.Context, provider string) string {
	s.mu.Lock()
	c, ok := s.latest[provider]
	s.mu.Unlock()
	if ok && time.Since(c.at) < time.Hour {
		return c.value
	}
	v := ""
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://registry.npmjs.org/"+packages[provider]+"/latest", nil)
	if err == nil {
		req.Header.Set("Accept", "application/json")
		if res, err := s.client.Do(req); err == nil {
			var body struct {
				Version string `json:"version"`
			}
			if res.StatusCode == http.StatusOK && json.NewDecoder(http.MaxBytesReader(nil, res.Body, 1<<20)).Decode(&body) == nil {
				v = versionRe.FindString(body.Version)
			}
			res.Body.Close()
		}
	}
	s.mu.Lock()
	// A failure is retried after a few minutes, not an hour.
	at := time.Now()
	if v == "" {
		at = at.Add(-55 * time.Minute)
	}
	s.latest[provider] = cached{v, at}
	s.mu.Unlock()
	return v
}

// codexModels reads the list Codex itself keeps, and the model set in config.toml.
func (s *Service) codexModels() ([]Model, string) {
	models := []Model{{ID: "", Label: "Predefinito", Efforts: []string{"low", "medium", "high", "xhigh"}, DefaultEffort: "medium"}}
	data, err := os.ReadFile(filepath.Join(s.CodexHome, "models_cache.json"))
	if err == nil && len(data) < 8<<20 {
		var cache struct {
			Models []struct {
				Slug        string `json:"slug"`
				DisplayName string `json:"display_name"`
				Default     string `json:"default_reasoning_level"`
				Visibility  string `json:"visibility"`
				Efforts     []struct {
					Effort string `json:"effort"`
				} `json:"supported_reasoning_levels"`
			} `json:"models"`
		}
		if json.Unmarshal(data, &cache) == nil {
			for _, m := range cache.Models {
				if m.Slug == "" || (m.Visibility != "" && m.Visibility != "list") {
					continue
				}
				model := Model{ID: m.Slug, Label: m.DisplayName, DefaultEffort: m.Default, Efforts: []string{}}
				if model.Label == "" {
					model.Label = m.Slug
				}
				for _, e := range m.Efforts {
					model.Efforts = append(model.Efforts, e.Effort)
				}
				models = append(models, model)
			}
		}
	}
	def := ""
	if cfg, err := os.ReadFile(filepath.Join(s.CodexHome, "config.toml")); err == nil {
		for _, line := range strings.Split(string(cfg), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "[") {
				break // only the top-level key
			}
			if k, v, ok := strings.Cut(line, "="); ok && strings.TrimSpace(k) == "model" {
				def = strings.Trim(strings.TrimSpace(v), `"'`)
			}
		}
	}
	return models, def
}

// newer reports whether version a is after b (both "x.y.z").
func newer(a, b string) bool {
	pa, pb := parts(a), parts(b)
	for i := range 3 {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

func parts(v string) [3]int {
	var out [3]int
	for i, p := range strings.SplitN(v, ".", 3) {
		n := 0
		for _, r := range p {
			if r < '0' || r > '9' {
				break
			}
			n = n*10 + int(r-'0')
		}
		out[i] = n
	}
	return out
}
