package localagent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Profile is a model configuration `strata launch` saved (%LOCALAPPDATA%\Strata\launch\<id>.json).
type Profile struct {
	ID    string `json:"id"`
	Model string `json:"model"`
	// Context is the window it serves, 0 when the file does not say.
	Context int `json:"context,omitempty"`
	// Active: the local server serves this configuration now (set by the caller that knows).
	Active bool `json:"active"`
}

// StrataRoot is Strata's data folder, empty when LOCALAPPDATA is not set.
func StrataRoot() string {
	if la := os.Getenv("LOCALAPPDATA"); la != "" {
		return filepath.Join(la, "Strata")
	}
	return ""
}

// Profiles lists the saved launch configurations, by id.
func Profiles() []Profile {
	root := StrataRoot()
	if root == "" {
		return nil
	}
	dir := filepath.Join(root, "launch")
	ents, _ := os.ReadDir(dir)
	var out []Profile
	for _, e := range ents {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".json") || strings.HasSuffix(n, ".choices.json") {
			continue
		}
		var f struct {
			Model string   `json:"model_name"`
			Args  []string `json:"args"`
		}
		raw, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil || json.Unmarshal(raw, &f) != nil {
			continue
		}
		p := Profile{ID: strings.TrimSuffix(n, ".json"), Model: f.Model}
		for i, a := range f.Args {
			if a == "--max-context" && i+1 < len(f.Args) {
				var c int
				if json.Unmarshal([]byte(f.Args[i+1]), &c) == nil {
					p.Context = c
				}
			}
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
