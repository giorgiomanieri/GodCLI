package composer

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/store"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fakeTree builds an account folder and a project with commands, skills, a
// plugin and Codex prompts.
func fakeTree(t *testing.T) (claudeDir, codexDir, project, home string) {
	root := t.TempDir()
	claudeDir, codexDir = filepath.Join(root, "claude"), filepath.Join(root, "codex")
	project, home = filepath.Join(root, "proj"), filepath.Join(root, "home")
	write(t, filepath.Join(claudeDir, "commands", "deploy.md"), "---\ndescription: Deploy the app\nargument-hint: <env>\n---\nDeploy to $1\n")
	write(t, filepath.Join(claudeDir, "commands", "tools", "lint.md"), "# Run the linter\n\nnpm run lint\n")
	write(t, filepath.Join(claudeDir, "commands", "bad name.md"), "ignored")
	write(t, filepath.Join(claudeDir, "skills", "pdf", "SKILL.md"), "---\nname: pdf\ndescription: >\n  Read and write\n  PDF files\n---\nbody")
	write(t, filepath.Join(claudeDir, "skills", "nofile", "README.md"), "no SKILL.md")
	write(t, filepath.Join(project, ".claude", "commands", "test.md"), "---\ndescription: \"Run the tests\"\n---\nRun $ARGUMENTS")
	write(t, filepath.Join(project, ".claude", "commands", "deploy.md"), "Project deploy wins")
	write(t, filepath.Join(project, ".claude", "skills", "release", "SKILL.md"), "---\ndescription: Cut a release\n---\n")
	plugin := filepath.Join(root, "plugins", "cache", "mkt", "helper", "1.0.0")
	write(t, filepath.Join(plugin, ".claude-plugin", "plugin.json"), `{"name":"helper"}`)
	write(t, filepath.Join(plugin, "commands", "fix.md"), "---\ndescription: Fix it\n---\n")
	write(t, filepath.Join(plugin, "skills", "review", "SKILL.md"), "---\ndescription: Review code\n---\n")
	write(t, filepath.Join(claudeDir, "plugins", "installed_plugins.json"),
		`{"version":2,"plugins":{"helper@mkt":[{"installPath":`+jsonString(plugin)+`}],"off@mkt":[{"installPath":`+jsonString(plugin)+`}]}}`)
	write(t, filepath.Join(claudeDir, "settings.json"), `{"enabledPlugins":{"helper@mkt":true,"off@mkt":false}}`)
	write(t, filepath.Join(codexDir, "prompts", "explain.md"), "---\ndescription: Explain a file\n---\nExplain $FILE")
	write(t, filepath.Join(codexDir, "skills", "docs", "SKILL.md"), "---\ndescription: Write docs\n---\n")
	write(t, filepath.Join(home, ".agents", "skills", "shared", "SKILL.md"), "---\ndescription: Shared skill\n---\n")
	write(t, filepath.Join(project, ".agents", "skills", "local", "SKILL.md"), "---\ndescription: Project skill\n---\n")
	return
}

func jsonString(s string) string { return `"` + strings.ReplaceAll(s, `\`, `\\`) + `"` }

func TestCommands(t *testing.T) {
	claudeDir, codexDir, project, home := fakeTree(t)
	index := func(list []Command) map[string]Command {
		m := map[string]Command{}
		for _, c := range list {
			m[c.Name] = c
		}
		return m
	}
	claude := index(Commands("claude", Sources{AccountDir: claudeDir, Project: project, Home: home}))
	codex := index(Commands("codex", Sources{AccountDir: codexDir, Project: project, Home: home}))
	cases := []struct {
		name string
		list map[string]Command
		cmd  string
		kind string
		desc string
		args bool
		gone bool
	}{
		{name: "built-in clear", list: claude, cmd: "/clear", kind: "builtin"},
		{name: "built-in compact takes text", list: claude, cmd: "/compact", kind: "builtin", args: true},
		{name: "terminal-only dialog left out", list: claude, cmd: "/config", gone: true},
		{name: "project command", list: claude, cmd: "/test", kind: "project", desc: "Run the tests", args: true},
		{name: "project wins over user", list: claude, cmd: "/deploy", kind: "project", desc: "Project deploy wins"},
		{name: "nested user command by file name", list: claude, cmd: "/lint", kind: "user", desc: "Run the linter"},
		{name: "bad file name skipped", list: claude, cmd: "/bad name", gone: true},
		{name: "user skill, folded description", list: claude, cmd: "/pdf", kind: "skill", desc: "Read and write PDF files", args: true},
		{name: "folder without SKILL.md skipped", list: claude, cmd: "/nofile", gone: true},
		{name: "project skill", list: claude, cmd: "/release", kind: "skill", desc: "Cut a release", args: true},
		{name: "plugin command", list: claude, cmd: "/helper:fix", kind: "plugin", desc: "Fix it"},
		{name: "plugin skill", list: claude, cmd: "/helper:review", kind: "plugin", desc: "Review code", args: true},
		{name: "codex built-in", list: codex, cmd: "/compact", kind: "builtin"},
		{name: "codex has no context command", list: codex, cmd: "/context", gone: true},
		{name: "codex prompt", list: codex, cmd: "/prompts:explain", kind: "prompt", desc: "Explain a file", args: true},
		{name: "codex account skill", list: codex, cmd: "$docs", kind: "skill", args: true},
		{name: "codex home skill", list: codex, cmd: "$shared", kind: "skill", args: true},
		{name: "codex project skill", list: codex, cmd: "$local", kind: "skill", args: true},
		{name: "claude commands are not codex's", list: codex, cmd: "/test", gone: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := c.list[c.cmd]
			if c.gone {
				if ok {
					t.Fatalf("%s listed: %+v", c.cmd, got)
				}
				return
			}
			if !ok {
				t.Fatalf("%s missing", c.cmd)
			}
			if got.Kind != c.kind || (c.desc != "" && got.Description != c.desc) || got.Args != c.args {
				t.Fatalf("%+v", got)
			}
		})
	}
	if list := Commands("claude", Sources{}); len(list) != len(claudeBuiltins) {
		t.Fatalf("no folders: %d commands", len(list))
	}
}

func TestStartModes(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s := &Store{DB: db}
	ctx := context.Background()
	if err := s.SetMode(ctx, "claude", "", ModePlan); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMode(ctx, "codex", "x", ModePlan); err == nil {
		t.Fatal("codex accepted plan mode")
	}
	if err := s.SetMode(ctx, "claude", "old", ModeBypass); err != nil {
		t.Fatal(err)
	}
	s.Started(ctx, "claude", "fresh", ModePlan)
	s.Started(ctx, "claude", "plain", "")
	cases := []struct {
		name, provider, id string
		resume             bool
		want               string
	}{
		{"new session takes the choice for new ones", "claude", "n1", false, ModePlan},
		{"resume keeps its own", "claude", "old", true, ModeBypass},
		{"a started session remembers its mode", "claude", "fresh", true, ModePlan},
		{"resume without a choice is the default", "claude", "plain", true, ""},
		{"another agent is untouched", "codex", "n2", false, ""},
	}
	for _, c := range cases {
		if got := s.StartMode(ctx, c.provider, c.id, c.resume); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
