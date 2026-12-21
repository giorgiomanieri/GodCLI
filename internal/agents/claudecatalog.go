package agents

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Claude Code keeps the models an account may use in <config dir>/cache/model-catalog/*-cc.json
// (the "cc" surface), refreshed from Anthropic while it runs: id, name, section ("main" for the
// models it offers first, "overflow" and "deprecated" for older ones) and, under runtime, the
// effort levels. The file is Claude Code's own cache, not a documented interface: when none is
// found or none can be read, the built-in list (claudeModels) is used.

type catalogFile struct {
	FetchedAt int64 `json:"fetchedAt"`
	Catalog   struct {
		Config struct {
			Models []struct {
				ID      string `json:"id"`
				Name    string `json:"name"`
				Section string `json:"section"`
				Runtime struct {
					EffortLevels  []string `json:"effort_levels"`
					DefaultEffort string   `json:"default_effort"`
				} `json:"runtime"`
			} `json:"models"`
		} `json:"config"`
	} `json:"catalog"`
}

// catalogFiles are the catalogs of every Claude account GodCLI knows, and of ~/.claude.
func (s *Service) catalogFiles() []string {
	var dirs []string
	if s.ClaudeAccounts != "" {
		if m, _ := filepath.Glob(filepath.Join(s.ClaudeAccounts, "*", "cache", "model-catalog")); m != nil {
			dirs = append(dirs, m...)
		}
	}
	if h, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(h, ".claude", "cache", "model-catalog"))
	}
	var out []string
	for _, d := range dirs {
		if m, _ := filepath.Glob(filepath.Join(d, "*-cc.json")); m != nil {
			out = append(out, m...)
		}
	}
	return out
}

// claudeModels are the main models of the newest catalog found, in its order; the built-in list
// when there is none.
func (s *Service) claudeModels() []Model {
	var best []Model
	var bestAt int64
	for _, p := range s.catalogFiles() {
		info, err := os.Stat(p)
		if err != nil || info.Size() > 4<<20 {
			continue
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		models, at := parseCatalog(raw)
		if len(models) > 0 && at > bestAt {
			best, bestAt = models, at
		}
	}
	if len(best) == 0 {
		return claudeModels
	}
	return best
}

// parseCatalog is the main models of a catalog file, and when it was fetched.
func parseCatalog(raw []byte) ([]Model, int64) {
	var f catalogFile
	if json.Unmarshal(raw, &f) != nil {
		return nil, 0
	}
	var out []Model
	for _, m := range f.Catalog.Config.Models {
		if m.Section != "main" || m.ID == "" || !validModelID(m.ID) {
			continue
		}
		label := m.Name
		if label == "" {
			label = m.ID
		}
		efforts := m.Runtime.EffortLevels
		if efforts == nil {
			efforts = []string{}
		}
		out = append(out, Model{ID: m.ID, Label: label, Efforts: efforts, DefaultEffort: m.Runtime.DefaultEffort})
	}
	return out, f.FetchedAt
}

// validModelID keeps what reaches the command line to the characters a model id has.
func validModelID(id string) bool {
	if len(id) > 100 {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '.' || r == '_' || r == '[' || r == ']') {
			return false
		}
	}
	return true
}
