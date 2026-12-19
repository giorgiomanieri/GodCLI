// Package composer serves what the message box needs beyond plain text: the
// slash commands an agent offers in a project (its own, the user's and the
// project's, skills and prompts) and the permission mode each session starts
// its CLI with.
package composer

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Command is one entry of the "/" menu.
type Command struct {
	// Name is what goes in the message box: "/compact", "/plugin:name", "$skill".
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Kind groups the menu: builtin | project | user | skill | plugin | prompt.
	Kind string `json:"kind"`
	// Plugin is the plugin a plugin command or skill comes with.
	Plugin string `json:"plugin,omitempty"`
	// Args says the command takes text after its name: picking it puts it in
	// the box instead of sending it at once.
	Args bool `json:"args,omitempty"`
}

// Limits of a scan: a folder with thousands of files is not read whole.
const (
	maxCommands  = 500
	maxDepth     = 4
	maxHeadBytes = 64 << 10
)

// Built-in commands that work when the CLI runs in GodCLI's terminal and
// whose result reaches the chat (through the transcript). Commands that only
// open a dialog in the terminal (/config, /model, /status...) are left out.
var claudeBuiltins = []Command{
	{Name: "/clear", Description: "Clear the conversation context"},
	{Name: "/compact", Description: "Summarize the conversation to free context", Args: true},
	{Name: "/context", Description: "Show how the context window is used"},
	{Name: "/cost", Description: "Show the cost and duration of the session"},
	{Name: "/init", Description: "Write a CLAUDE.md for this project"},
	{Name: "/review", Description: "Review a pull request", Args: true},
	{Name: "/security-review", Description: "Review the pending changes for security issues"},
	{Name: "/pr-comments", Description: "Get the comments of a GitHub pull request"},
}

var codexBuiltins = []Command{
	{Name: "/compact", Description: "Summarize the conversation to free context"},
	{Name: "/init", Description: "Write an AGENTS.md for this project"},
}

// Sources are the folders commands are read from.
type Sources struct {
	// AccountDir is the agent's folder for this session: CLAUDE_CONFIG_DIR or CODEX_HOME.
	AccountDir string
	// Project is the session's folder ("" when it is not known to GodCLI).
	Project string
	// Home is the user's home (Codex also reads ~/.agents/skills).
	Home string
}

// Commands lists what the "/" menu offers for an agent: built-ins first, then
// skills, then the project's and the user's commands (Codex: its prompts).
func Commands(provider string, src Sources) []Command {
	out := []Command{}
	seen := map[string]bool{}
	add := func(list ...Command) {
		for _, c := range list {
			if len(out) >= maxCommands || c.Name == "" || seen[c.Name] {
				continue
			}
			seen[c.Name] = true
			if c.Kind == "" {
				c.Kind = "builtin"
			}
			out = append(out, c)
		}
	}
	if provider == "codex" {
		add(codexBuiltins...)
		var skillDirs []string
		if src.Project != "" {
			skillDirs = append(skillDirs, filepath.Join(src.Project, ".agents", "skills"))
		}
		if src.AccountDir != "" {
			skillDirs = append(skillDirs, filepath.Join(src.AccountDir, "skills"))
		}
		if src.Home != "" {
			skillDirs = append(skillDirs, filepath.Join(src.Home, ".agents", "skills"))
		}
		for _, d := range skillDirs {
			add(skills(d, "$", "skill", "")...)
		}
		if src.AccountDir != "" {
			// Codex's custom prompts: ~/.codex/prompts/name.md is /prompts:name.
			add(markdownCommands(filepath.Join(src.AccountDir, "prompts"), "/prompts:", "prompt", "", false)...)
		}
		return out
	}
	add(claudeBuiltins...)
	if src.Project != "" {
		add(skills(filepath.Join(src.Project, ".claude", "skills"), "/", "skill", "")...)
	}
	if src.AccountDir != "" {
		add(skills(filepath.Join(src.AccountDir, "skills"), "/", "skill", "")...)
	}
	if src.Project != "" {
		add(markdownCommands(filepath.Join(src.Project, ".claude", "commands"), "/", "project", "", true)...)
	}
	if src.AccountDir != "" {
		add(markdownCommands(filepath.Join(src.AccountDir, "commands"), "/", "user", "", true)...)
		add(pluginCommands(src.AccountDir)...)
	}
	return out
}

// markdownCommands reads the .md files of a commands folder. Claude names a
// command by its file (subfolders only group them); Codex's prompts folder
// is flat.
func markdownCommands(dir, prefix, kind, plugin string, nested bool) []Command {
	var out []Command
	var walk func(d string, depth int)
	walk = func(d string, depth int) {
		entries, err := os.ReadDir(d)
		if err != nil {
			return
		}
		for _, e := range entries {
			if len(out) >= maxCommands {
				return
			}
			p := filepath.Join(d, e.Name())
			if e.IsDir() {
				if nested && depth < maxDepth && e.Type()&os.ModeSymlink == 0 && !strings.HasPrefix(e.Name(), ".") {
					walk(p, depth+1)
				}
				continue
			}
			name, ok := strings.CutSuffix(e.Name(), ".md")
			if !ok || !validName(name) {
				continue
			}
			_, desc, hint := head(p)
			out = append(out, Command{Name: prefix + name, Description: desc, Kind: kind, Plugin: plugin, Args: hint || usesArgs(p)})
		}
	}
	walk(dir, 0)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// skills reads the SKILL.md folders under dir.
func skills(dir, prefix, kind, plugin string) []Command {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []Command
	for _, e := range entries {
		if !e.IsDir() || !validName(e.Name()) || len(out) >= maxCommands {
			continue
		}
		md := filepath.Join(dir, e.Name(), "SKILL.md")
		if info, err := os.Stat(md); err != nil || !info.Mode().IsRegular() {
			continue
		}
		name, desc, _ := head(md)
		if name == "" || !validName(name) {
			name = e.Name()
		}
		out = append(out, Command{Name: prefix + name, Description: desc, Kind: kind, Plugin: plugin, Args: true})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// pluginCommands are the commands and skills of the plugins enabled in an
// account's settings.json, named "/plugin:name" as Claude names them.
func pluginCommands(accountDir string) []Command {
	var settings struct {
		EnabledPlugins map[string]bool `json:"enabledPlugins"`
	}
	if readJSON(filepath.Join(accountDir, "settings.json"), &settings) != nil || len(settings.EnabledPlugins) == 0 {
		return nil
	}
	var installed struct {
		Plugins map[string]json.RawMessage `json:"plugins"`
	}
	if readJSON(filepath.Join(accountDir, "plugins", "installed_plugins.json"), &installed) != nil {
		return nil
	}
	ids := make([]string, 0, len(settings.EnabledPlugins))
	for id, on := range settings.EnabledPlugins {
		if on {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	type install struct {
		InstallPath string `json:"installPath"`
	}
	var out []Command
	for _, id := range ids {
		raw, ok := installed.Plugins[id]
		if !ok {
			continue
		}
		var list []install
		if json.Unmarshal(raw, &list) != nil {
			var one install
			if json.Unmarshal(raw, &one) == nil {
				list = []install{one}
			}
		}
		for _, in := range list {
			if in.InstallPath == "" || !filepath.IsAbs(in.InstallPath) {
				continue
			}
			name := pluginName(in.InstallPath, id)
			if name == "" {
				break
			}
			out = append(out, markdownCommands(filepath.Join(in.InstallPath, "commands"), "/"+name+":", "plugin", name, true)...)
			out = append(out, skills(filepath.Join(in.InstallPath, "skills"), "/"+name+":", "plugin", name)...)
			break
		}
	}
	return out
}

// pluginName is the name in the plugin's manifest, else the id before "@".
func pluginName(installPath, id string) string {
	var m struct {
		Name string `json:"name"`
	}
	if readJSON(filepath.Join(installPath, ".claude-plugin", "plugin.json"), &m) == nil && validName(m.Name) {
		return m.Name
	}
	name, _, _ := strings.Cut(id, "@")
	if !validName(name) {
		return ""
	}
	return name
}

// usesArgs says a command's text takes what is typed after its name.
func usesArgs(file string) bool {
	f, err := os.Open(file)
	if err != nil {
		return false
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, maxHeadBytes))
	return argRef.Match(b)
}

// argRef finds $ARGUMENTS, $1..$9 and Codex's named $UPPER placeholders.
var argRef = regexp.MustCompile(`\$(ARGUMENTS|[1-9]|[A-Z][A-Z0-9_]*)`)

func readJSON(path string, v any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return json.NewDecoder(io.LimitReader(f, 4<<20)).Decode(v)
}

// validName accepts the names commands and skills use.
func validName(s string) bool {
	if s == "" || len(s) > 100 {
		return false
	}
	for _, r := range s {
		if !(r == '-' || r == '_' || r == '.' || r == ':' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return s[0] != '.'
}

// head reads a markdown file's front matter (name, description,
// argument-hint) and, with no description there, its first line of text.
func head(file string) (name, desc string, args bool) {
	f, err := os.Open(file)
	if err != nil {
		return "", "", false
	}
	defer f.Close()
	sc := bufio.NewScanner(io.LimitReader(f, maxHeadBytes))
	sc.Buffer(make([]byte, maxHeadBytes), maxHeadBytes)
	first := true
	inFront := false
	var key string
	var block []string
	flush := func() {
		if key == "description" && len(block) > 0 && desc == "" {
			desc = strings.Join(block, " ")
		}
		key, block = "", nil
	}
	for sc.Scan() {
		line := sc.Text()
		if first {
			first = false
			if strings.TrimSpace(strings.TrimPrefix(line, "\xef\xbb\xbf")) == "---" {
				inFront = true
				continue
			}
		}
		if inFront {
			if strings.TrimSpace(line) == "---" {
				flush()
				inFront = false
				continue
			}
			if key != "" && (strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") || strings.TrimSpace(line) == "") {
				if t := strings.TrimSpace(line); t != "" {
					block = append(block, t)
				}
				continue
			}
			flush()
			k, v, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			k, v = strings.TrimSpace(k), unquote(strings.TrimSpace(v))
			switch {
			case v == ">" || v == "|" || v == ">-" || v == "|-":
				key = k
			case k == "name":
				name = v
			case k == "description":
				desc = v
			case k == "argument-hint" && v != "":
				args = true
			}
			continue
		}
		if desc != "" {
			break
		}
		if t := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#")); t != "" {
			desc = t
			break
		}
	}
	if r := []rune(desc); len(r) > 300 {
		desc = string(r[:300]) + "…"
	}
	return name, desc, args
}

func unquote(v string) string {
	if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
		if v[0] == '"' {
			var s string
			if json.Unmarshal([]byte(v), &s) == nil {
				return s
			}
		}
		return strings.ReplaceAll(v[1:len(v)-1], "''", "'")
	}
	return v
}
