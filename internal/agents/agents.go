// Package agents tells which agent CLIs are installed, which version is the
// latest, and which models each one offers.
package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/giorgiomanieri/godcli/internal/llmapi"
	"github.com/giorgiomanieri/godcli/internal/localagent"
	"github.com/giorgiomanieri/godcli/internal/ollama"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/envpath"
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
	// InstallURL is the official page to install the CLI from.
	InstallURL string `json:"installUrl"`
	// PerTurn: the CLI runs one process per message (no terminal, no /clear, no CLI update from GodCLI).
	PerTurn bool `json:"perTurn"`
}

// Providers are the agents GodCLI knows, in the order the interface shows them.
var Providers = []string{"claude", "codex", "strata", "ollama", "api", "cursor", "opencode"}

// binaries are the programs the agents are installed as.
var binaries = map[string]string{"claude": "claude", "codex": "codex", "cursor": "cursor-agent", "opencode": "opencode"}

var installURLs = map[string]string{
	"claude":   "https://code.claude.com/docs/en/setup",
	"codex":    "https://developers.openai.com/codex/cli",
	"cursor":   "https://cursor.com/cli",
	"opencode": "https://opencode.ai/docs",
	"strata":   "https://github.com/niko1221/strata/releases/latest",
	"ollama":   "https://ollama.com/download",
	"api":      "https://api-docs.deepseek.com",
}

var claudeEfforts = []string{"low", "medium", "high", "xhigh", "max"}

// claudeModels: the versions only, so the picker always names the model it starts.
var claudeModels = []Model{
	{ID: "claude-fable-5-2", Label: "Fable 5.2", Efforts: claudeEfforts},
	{ID: "claude-opus-5-5", Label: "Opus 5.5", Efforts: claudeEfforts},
	{ID: "claude-opus-5-5[1m]", Label: "Opus 5.5 · 1M", Efforts: claudeEfforts},
	{ID: "claude-sonnet-5-5", Label: "Sonnet 5.5", Efforts: claudeEfforts},
	{ID: "claude-sonnet-5-5[1m]", Label: "Sonnet 5.5 · 1M", Efforts: claudeEfforts},
	{ID: "claude-haiku-5-5", Label: "Haiku 5.5", Efforts: []string{}},
}

// npm packages the CLIs are published as, for the latest version.
var packages = map[string]string{"claude": "@anthropic-ai/claude-code", "codex": "@openai/codex", "opencode": "opencode-ai"}

// Service caches what is slow to learn: versions for a minute, the latest releases for an hour.
type Service struct {
	// CodexHome is where Codex keeps models_cache.json and config.toml.
	CodexHome string
	lookPath  func(string) (string, error)
	client    *http.Client

	mu      sync.Mutex
	version map[string]cached
	latest  map[string]cached
	// openCodeModels caches "opencode models".
	openCodeModels cachedModels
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

// List returns every agent.
func (s *Service) List(ctx context.Context) []Agent {
	// A CLI installed after GodCLI started, or a PATH edited since, is found too.
	envpath.Refresh()
	out := make([]Agent, len(Providers))
	var wg sync.WaitGroup
	for i, p := range Providers {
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
	a := Agent{Provider: provider, InstallURL: installURLs[provider], PerTurn: provider == "cursor" || provider == "opencode" || provider == "strata" || provider == "ollama" || provider == "api"}
	a.Version = s.installedVersion(ctx, provider)
	a.Installed = a.Version != ""
	if packages[provider] != "" {
		a.Latest = s.latestVersion(ctx, provider)
	}
	// GodCLI updates only the CLIs it can update in a terminal.
	a.UpdateAvailable = !a.PerTurn && a.Installed && a.Latest != "" && newer(a.Latest, a.Version)
	switch provider {
	case "claude":
		a.Models, a.DefaultModel = claudeModels, s.claudeDefault()
	case "codex":
		a.Models, a.DefaultModel = s.codexModels()
	case "cursor":
		a.Models, a.DefaultModel = cursorModels, "auto"
	case "opencode":
		a.Models, a.DefaultModel = s.openCodeList(ctx, a.Installed)
	case "ollama":
		a.Models, a.DefaultModel = ollamaModels(ctx)
	case "api":
		for _, m := range llmapi.Models() {
			a.Models = append(a.Models, Model{ID: m.ID, Label: m.Label, Efforts: []string{}})
		}
		if a.Models == nil {
			a.Models = []Model{}
		}
		a.DefaultModel, _ = llmapi.DefaultModel()
	case "strata":
		a.Models = strataModels()
	}
	return a
}

// ollamaModels are the downloaded Ollama models; the default is the first that takes tools.
func ollamaModels(ctx context.Context) ([]Model, string) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ms, err := ollama.Models(ctx)
	if err != nil || len(ms) == 0 {
		return []Model{}, ""
	}
	out := make([]Model, 0, len(ms))
	for _, m := range ms {
		label := m.Name
		if m.Parameters != "" {
			label += " · " + m.Parameters
		}
		out = append(out, Model{ID: m.Name, Label: label, Efforts: []string{}})
	}
	def, _ := ollama.DefaultModel(ctx)
	return out, def
}

// strataModels: the model the local server has loaded, then each configuration Strata saved
// (picking one loads it before the turn).
func strataModels() []Model {
	models := []Model{{ID: "", Label: "Modello caricato", Efforts: []string{}}}
	for _, p := range localagent.Profiles() {
		label := p.Model
		if label == "" {
			label = p.ID
		}
		if p.Context > 0 {
			label += fmt.Sprintf(" · %dK", p.Context/1024)
		}
		models = append(models, Model{ID: p.ID, Label: label, Efforts: []string{}})
	}
	return models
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
	if provider == "api" {
		if n := len(llmapi.Models()); n > 0 {
			v = fmt.Sprintf("%d", n)
		}
	} else if provider == "ollama" {
		v = ollama.Version(ctx)
	} else if provider == "strata" {
		v = localagent.Version()
	} else if path, err := s.lookPath(binaries[provider]); err == nil {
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
	var models []Model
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
	// No version listed (no cache yet): the configured model, or the one Codex starts with.
	if len(models) == 0 {
		id := def
		if id == "" {
			id = "gpt-5.5"
		}
		models = append(models, Model{ID: id, Label: id, Efforts: []string{"low", "medium", "high", "xhigh"}, DefaultEffort: "medium"})
	}
	if def == "" || !hasModel(models, def) {
		def = models[0].ID
	}
	return models, def
}

func hasModel(ms []Model, id string) bool {
	for _, m := range ms {
		if m.ID == id {
			return true
		}
	}
	return false
}

// claudeAliases are the names Claude Code's settings may use, as the versions listed.
var claudeAliases = map[string]string{"fable": "claude-fable-5-2", "opus": "claude-opus-5-5", "sonnet": "claude-sonnet-5-5", "haiku": "claude-haiku-5-5"}

// claudeDefault is the model of ~/.claude/settings.json as a listed version ("opus[1m]" is
// Opus 5.5 · 1M), else Opus 5.5.
func (s *Service) claudeDefault() string {
	def := "claude-opus-5-5"
	home, err := os.UserHomeDir()
	if err != nil {
		return def
	}
	raw, err := os.ReadFile(filepath.Join(home, ".claude", "settings.json"))
	if err != nil {
		return def
	}
	var st struct {
		Model string `json:"model"`
	}
	if json.Unmarshal(raw, &st) != nil || st.Model == "" {
		return def
	}
	name, oneM := strings.CutSuffix(strings.ToLower(strings.TrimSpace(st.Model)), "[1m]")
	if v := claudeAliases[name]; v != "" {
		name = v
	}
	if oneM {
		name += "[1m]"
	}
	if hasModel(claudeModels, name) {
		return name
	}
	return def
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
