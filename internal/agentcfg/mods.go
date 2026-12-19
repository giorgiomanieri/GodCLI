package agentcfg

import (
	"context"
	"encoding/json"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Mod is an installed Claude Code plugin that ships a hooks module, so it
// changes Claude's interface or behaviour.
type Mod struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Marketplace string `json:"marketplace"`
	Version     string `json:"version"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
	Scope       string `json:"scope"`
}

var pluginID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}@[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$`)

var toggleScopes = map[string]bool{"user": true, "project": true, "local": true}

func text(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

// Mods lists the mods of the active Claude account (claude plugin list --json).
func (s *Service) Mods(ctx context.Context) ([]Mod, error) {
	acc := s.Active(ctx, "claude")
	out, err := s.RunCLI(ctx, "claude", EnvFor(acc), "plugin", "list", "--json")
	if err != nil {
		return nil, err
	}
	var plugins []map[string]any
	if json.Unmarshal(out, &plugins) != nil {
		return nil, errf(502, "MODS_UNREADABLE", "Claude Code gave an unreadable plugin list")
	}
	mods := []Mod{}
	for _, p := range plugins {
		id := text(p["id"])
		dir := text(p["readFromFolder"])
		if dir == "" {
			dir = text(p["installPath"])
		}
		if !pluginID.MatchString(id) || dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		hooks, err := readObjectFile(filepath.Join(dir, "hooks", "hooks.json"))
		if err != nil {
			continue
		}
		var modules []any
		if json.Unmarshal(hooks.get("modules"), &modules) != nil || len(modules) == 0 {
			continue
		}
		var manifest map[string]any
		if data, err := readFile(filepath.Join(dir, ".claude-plugin", "plugin.json")); err == nil && data != nil {
			_ = json.Unmarshal(data, &manifest)
		}
		at := strings.LastIndex(id, "@")
		m := Mod{ID: id, Name: text(manifest["displayName"]), Marketplace: id[at+1:], Version: text(p["version"]),
			Description: text(manifest["description"]), Scope: text(p["scope"])}
		m.Enabled, _ = p["enabled"].(bool)
		if m.Name == "" {
			m.Name = id[:at]
		}
		if m.Description == "" {
			var d string
			_ = json.Unmarshal(hooks.get("description"), &d)
			m.Description = d
		}
		mods = append(mods, m)
	}
	sort.Slice(mods, func(i, j int) bool { return strings.ToLower(mods[i].Name) < strings.ToLower(mods[j].Name) })
	return mods, nil
}

// SetModEnabled turns a mod on or off with claude plugin enable/disable.
func (s *Service) SetModEnabled(ctx context.Context, id string, on bool) ([]Mod, error) {
	if !pluginID.MatchString(id) {
		return nil, errf(400, "MOD_INVALID", "invalid mod id")
	}
	mods, err := s.Mods(ctx)
	if err != nil {
		return nil, err
	}
	var mod *Mod
	for i := range mods {
		if mods[i].ID == id {
			mod = &mods[i]
		}
	}
	if mod == nil {
		return nil, errf(404, "MOD_NOT_FOUND", "this mod is not installed")
	}
	if mod.Enabled != on {
		args := []string{"plugin", "disable", id}
		if on {
			args[1] = "enable"
		}
		if toggleScopes[mod.Scope] {
			args = append(args, "--scope", mod.Scope)
		}
		if _, err := s.RunCLI(ctx, "claude", EnvFor(s.Active(ctx, "claude")), args...); err != nil {
			return nil, err
		}
	}
	return s.Mods(ctx)
}
