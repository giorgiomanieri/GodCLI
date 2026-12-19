package agentcfg

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
)

// ClaudeRules are the permission rules of one Claude settings file.
type ClaudeRules struct {
	Scope       string   `json:"scope"` // user | project | local
	Path        string   `json:"path"`
	Exists      bool     `json:"exists"`
	Allow       []string `json:"allow"`
	Ask         []string `json:"ask"`
	Deny        []string `json:"deny"`
	DefaultMode string   `json:"defaultMode"`
}

// CodexPolicy is Codex's approval policy and sandbox in config.toml.
type CodexPolicy struct {
	Path           string `json:"path"`
	Exists         bool   `json:"exists"`
	ApprovalPolicy string `json:"approvalPolicy"`
	SandboxMode    string `json:"sandboxMode"`
}

// Permissions is what GET .../permissions answers.
type Permissions struct {
	Account string        `json:"account"`
	Claude  []ClaudeRules `json:"claude,omitempty"`
	Codex   *CodexPolicy  `json:"codex,omitempty"`
}

var (
	approvalPolicies = []string{"untrusted", "on-failure", "on-request", "never"}
	sandboxModes     = []string{"read-only", "workspace-write", "danger-full-access"}
	// bypassPermissions is left to the CLI itself.
	defaultModes = []string{"default", "acceptEdits", "plan", "dontAsk"}
)

func oneOf(v string, list []string) bool {
	for _, x := range list {
		if v == x {
			return true
		}
	}
	return false
}

// claudeSettingsPath is the settings file of a scope.
func (s *Service) claudeSettingsPath(ctx context.Context, scope, project string) (string, error) {
	switch scope {
	case "user":
		return filepath.Join(s.Active(ctx, "claude").Dir, "settings.json"), nil
	case "project", "local":
		p, err := s.project(ctx, project)
		if err != nil {
			return "", err
		}
		name := "settings.json"
		if scope == "local" {
			name = "settings.local.json"
		}
		return inProject(p, ".claude", name)
	}
	return "", errInvalid("unknown scope")
}

func (s *Service) codexConfigPath(ctx context.Context) string {
	return filepath.Join(s.Active(ctx, "codex").Dir, "config.toml")
}

// Permissions reads the rules: Claude's user scope, and the project's when one is given.
func (s *Service) Permissions(ctx context.Context, provider, project string) (Permissions, error) {
	if !validProvider(provider) {
		return Permissions{}, errNotFound("agent")
	}
	out := Permissions{Account: s.Active(ctx, provider).Name}
	if provider == "codex" {
		path := s.codexConfigPath(ctx)
		pol := &CodexPolicy{Path: path}
		data, err := readFile(path)
		if err != nil {
			return out, err
		}
		pol.Exists = data != nil
		doc, err := parseTOML(string(data))
		if err != nil {
			return out, errf(409, "CONFIG_INVALID", "config.toml is not valid TOML: %v", err)
		}
		t := doc.tree()
		pol.ApprovalPolicy, _ = t["approval_policy"].(string)
		pol.SandboxMode, _ = t["sandbox_mode"].(string)
		out.Codex = pol
		return out, nil
	}
	scopes := []string{"user"}
	if project != "" {
		scopes = append(scopes, "project", "local")
	}
	for _, sc := range scopes {
		path, err := s.claudeSettingsPath(ctx, sc, project)
		if err != nil {
			return out, err
		}
		r, err := readClaudeRules(path)
		if err != nil {
			return out, err
		}
		r.Scope = sc
		out.Claude = append(out.Claude, r)
	}
	return out, nil
}

func readClaudeRules(path string) (ClaudeRules, error) {
	r := ClaudeRules{Path: path, Allow: []string{}, Ask: []string{}, Deny: []string{}}
	data, err := readFile(path)
	if err != nil {
		return r, err
	}
	r.Exists = data != nil
	o, err := parseObject(data)
	if err != nil {
		return r, errf(409, "CONFIG_INVALID", "%s is not valid JSON", path)
	}
	perm := o.child("permissions")
	for k, dst := range map[string]*[]string{"allow": &r.Allow, "ask": &r.Ask, "deny": &r.Deny} {
		var list []string
		if json.Unmarshal(perm.get(k), &list) == nil && list != nil {
			*dst = list
		}
	}
	_ = json.Unmarshal(perm.get("defaultMode"), &r.DefaultMode)
	return r, nil
}

// ClaudeRulesInput replaces the rules of one scope.
type ClaudeRulesInput struct {
	Scope       string   `json:"scope"`
	Project     string   `json:"project"`
	Allow       []string `json:"allow"`
	Ask         []string `json:"ask"`
	Deny        []string `json:"deny"`
	DefaultMode *string  `json:"defaultMode"`
}

func cleanRules(list []string) ([]string, error) {
	if len(list) > 500 {
		return nil, errInvalid("too many rules")
	}
	out := []string{}
	seen := map[string]bool{}
	for _, r := range list {
		r = strings.TrimSpace(r)
		if r == "" || seen[r] {
			continue
		}
		if len(r) > 1000 || strings.ContainsAny(r, "\x00\r\n") {
			return nil, errf(400, "RULE_INVALID", "invalid rule: %.60s", r)
		}
		seen[r] = true
		out = append(out, r)
	}
	return out, nil
}

// SetClaudeRules writes allow, ask and deny (and defaultMode when given) in
// one settings file, keeping everything else in it.
func (s *Service) SetClaudeRules(ctx context.Context, in ClaudeRulesInput) (ClaudeRules, error) {
	path, err := s.claudeSettingsPath(ctx, in.Scope, in.Project)
	if err != nil {
		return ClaudeRules{}, err
	}
	lists := map[string][]string{}
	for k, v := range map[string][]string{"allow": in.Allow, "ask": in.Ask, "deny": in.Deny} {
		c, err := cleanRules(v)
		if err != nil {
			return ClaudeRules{}, err
		}
		lists[k] = c
	}
	if in.DefaultMode != nil && *in.DefaultMode != "" && !oneOf(*in.DefaultMode, defaultModes) {
		return ClaudeRules{}, errf(400, "MODE_INVALID", "unknown default mode")
	}
	err = updateObjectFile(path, func(o *object) error {
		perm := o.child("permissions")
		for _, k := range []string{"allow", "ask", "deny"} {
			if len(lists[k]) == 0 {
				perm.del(k)
			} else if err := perm.setValue(k, lists[k]); err != nil {
				return err
			}
		}
		if in.DefaultMode != nil {
			if *in.DefaultMode == "" {
				perm.del("defaultMode")
			} else {
				_ = perm.setValue("defaultMode", *in.DefaultMode)
			}
		}
		if len(perm.keys) == 0 {
			o.del("permissions")
		} else {
			o.setChild("permissions", perm)
		}
		return nil
	})
	if err != nil {
		return ClaudeRules{}, err
	}
	r, err := readClaudeRules(path)
	r.Scope = in.Scope
	return r, err
}

// SetCodexPolicy writes approval_policy and sandbox_mode ("" removes the key:
// the CLI's default) in config.toml, keeping everything else.
func (s *Service) SetCodexPolicy(ctx context.Context, approval, sandbox string) (CodexPolicy, error) {
	if approval != "" && !oneOf(approval, approvalPolicies) {
		return CodexPolicy{}, errf(400, "POLICY_INVALID", "unknown approval policy")
	}
	if sandbox != "" && !oneOf(sandbox, sandboxModes) {
		return CodexPolicy{}, errf(400, "SANDBOX_INVALID", "unknown sandbox mode")
	}
	path := s.codexConfigPath(ctx)
	err := updateTOMLFile(path, func(d *tomlDoc) error {
		for k, v := range map[string]string{"approval_policy": approval, "sandbox_mode": sandbox} {
			if v == "" {
				d.removeKey(nil, k)
			} else if err := d.setKey(nil, k, tomlString(v)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return CodexPolicy{}, err
	}
	p, err := s.Permissions(ctx, "codex", "")
	if err != nil || p.Codex == nil {
		return CodexPolicy{}, err
	}
	return *p.Codex, nil
}

// updateTOMLFile reads, changes and atomically writes a TOML file.
func updateTOMLFile(path string, change func(d *tomlDoc) error) error {
	unlock := lockFile(path)
	defer unlock()
	data, err := readFile(path)
	if err != nil {
		return err
	}
	doc, err := parseTOML(string(data))
	if err != nil {
		return errf(409, "CONFIG_INVALID", "%s is not valid TOML: GodCLI does not change it", filepath.Base(path))
	}
	if err := change(doc); err != nil {
		return err
	}
	return writeAtomic(path, []byte(doc.String()))
}
