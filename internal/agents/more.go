package agents

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/giorgiomanieri/godcli/internal/procutil"
)

// cursorModels are the models Cursor Agent offers ("auto" lets Cursor choose); the
// CLI has no command that lists them.
var cursorModels = []Model{
	{ID: "auto", Label: "Auto", Efforts: []string{}},
	{ID: "composer-2.5", Label: "Composer 2.5", Efforts: []string{}},
	{ID: "composer-2.5-fast", Label: "Composer 2.5 Fast", Efforts: []string{}},
	{ID: "claude-fable-5", Label: "Claude Fable 5", Efforts: []string{}},
	{ID: "claude-opus-5", Label: "Claude Opus 5", Efforts: []string{}},
	{ID: "claude-sonnet-5", Label: "Claude Sonnet 5", Efforts: []string{}},
	{ID: "gpt-5.6-sol", Label: "GPT-5.6 Sol", Efforts: []string{}},
	{ID: "gpt-5.6-terra", Label: "GPT-5.6 Terra", Efforts: []string{}},
	{ID: "gpt-5.6-luna", Label: "GPT-5.6 Luna", Efforts: []string{}},
	{ID: "gpt-5.5", Label: "GPT-5.5", Efforts: []string{}},
	{ID: "gemini-3.1-pro", Label: "Gemini 3.1 Pro", Efforts: []string{}},
	{ID: "grok-4.5", Label: "Grok 4.5", Efforts: []string{}},
	{ID: "kimi-k2.5", Label: "Kimi K2.5", Efforts: []string{}},
}

// openCodeFallback is offered when "opencode models" cannot be read.
var openCodeFallback = []Model{
	{ID: "", Label: "Predefinito", Efforts: []string{}},
	{ID: "opencode/gpt-5.6-terra", Label: "gpt-5.6-terra (opencode)", Efforts: []string{}},
	{ID: "anthropic/claude-opus-5-5", Label: "claude-opus-5-5 (anthropic)", Efforts: []string{}},
	{ID: "openai/gpt-5.5", Label: "gpt-5.5 (openai)", Efforts: []string{}},
}

type cachedModels struct {
	models []Model
	at     time.Time
}

var openCodeModelLine = regexp.MustCompile(`(?i)^[a-z0-9][a-z0-9._-]*/[a-z0-9][a-z0-9._/:+-]*$`)

// ParseOpenCodeModels reads the "provider/model" lines "opencode models" prints.
func ParseOpenCodeModels(out string) []Model {
	models := []Model{{ID: "", Label: "Predefinito", Efforts: []string{}}}
	seen := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if !openCodeModelLine.MatchString(line) || seen[line] || len(models) > 500 {
			continue
		}
		seen[line] = true
		prov, name, _ := strings.Cut(line, "/")
		models = append(models, Model{ID: line, Label: name + " (" + prov + ")", Efforts: []string{}})
	}
	return models
}

// openCodeList runs "opencode models" (cached five minutes, thirty seconds when empty).
func (s *Service) openCodeList(ctx context.Context, installed bool) ([]Model, string) {
	if !installed {
		return openCodeFallback, ""
	}
	s.mu.Lock()
	c := s.openCodeModels
	s.mu.Unlock()
	ttl := 5 * time.Minute
	if len(c.models) <= 1 {
		ttl = 30 * time.Second
	}
	if c.models != nil && time.Since(c.at) < ttl {
		return c.models, ""
	}
	models := openCodeFallback
	if path, err := s.lookPath(binaries["opencode"]); err == nil {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if out, err := procutil.Command(ctx, path, "models").Output(); err == nil {
			if m := ParseOpenCodeModels(string(out)); len(m) > 1 {
				models = m
			}
		}
	}
	s.mu.Lock()
	if len(models) > 1 || s.openCodeModels.models == nil {
		s.openCodeModels = cachedModels{models, time.Now()}
	}
	s.mu.Unlock()
	return models, ""
}
