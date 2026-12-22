package agentcfg

import (
	"archive/zip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/store"
)

type fixture struct {
	s       *Service
	home    string
	project string
	known   map[string]bool
	calls   [][]string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	data := filepath.Join(root, "data")
	project := filepath.Join(root, "proj")
	for _, d := range []string{home, data, project} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	f := &fixture{home: home, project: project, known: map[string]bool{project: true}}
	f.s = &Service{DB: db, Dirs: Dirs{Home: home, DataDir: data, ClaudeDir: filepath.Join(home, ".claude"), ClaudeJSON: filepath.Join(home, ".claude.json"),
		CodexDir: filepath.Join(home, ".codex")},
		ProjectKnown: func(_ context.Context, p string) bool { return f.known[p] },
		Trash:        os.RemoveAll,
		RunCLI: func(_ context.Context, provider string, env []string, args ...string) ([]byte, error) {
			f.calls = append(f.calls, append([]string{provider}, args...))
			return nil, errors.New("no CLI in tests")
		}}
	return f
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	if err == nil {
		return ""
	}
	return "other:" + err.Error()
}

const sampleTOML = `# my settings
model = "gpt-5" # the model
approval_policy = 'on-request'

[mcp_servers.docs]
command = "npx"
args = [
  "-y", # the package
  "docs-server",
]
env = { "API_KEY" = "sk-secret-123", PLAIN = "x" }

[mcp_servers.docs.extra]
note = """
two
lines"""

[mcp_servers.figma]
url = "https://mcp.figma.com/mcp?token=abc"
http_headers = { Authorization = "Bearer zzz" }
enabled = false

[projects.'C:\work']
trust_level = "trusted"
`

func TestTOMLReadAndEdit(t *testing.T) {
	d, err := parseTOML(sampleTOML)
	if err != nil {
		t.Fatal(err)
	}
	tree := d.tree()
	if tree["model"] != "gpt-5" || tree["approval_policy"] != "on-request" {
		t.Fatalf("root keys: %v", tree)
	}
	docs := strMap(strMap(tree["mcp_servers"])["docs"])
	if got := strList(docs["args"]); len(got) != 2 || got[1] != "docs-server" {
		t.Fatalf("args: %v", got)
	}
	if strMap(docs["env"])["API_KEY"] != "sk-secret-123" || strMap(strMap(docs["extra"]))["note"] != "two\nlines" {
		t.Fatalf("docs: %v", docs)
	}
	if strMap(strMap(tree["projects"])["C:\\work"])["trust_level"] != "trusted" {
		t.Fatalf("literal key: %v", tree["projects"])
	}
	// Edits keep comments and the other keys.
	if err := d.setKey(nil, "sandbox_mode", tomlString("read-only")); err != nil {
		t.Fatal(err)
	}
	d.setKey(nil, "approval_policy", tomlString("never"))
	if !d.removeTables([]string{"mcp_servers", "docs"}) {
		t.Fatal("docs not removed")
	}
	d.appendTable([]string{"mcp_servers", "new"}, []string{"command = " + tomlString("C:\\tools\\a \"b\".exe")})
	out := d.String()
	for _, want := range []string{"# my settings", "model = \"gpt-5\" # the model", "sandbox_mode = \"read-only\"", "approval_policy = \"never\"", "[mcp_servers.figma]", "trust_level = \"trusted\"", "[mcp_servers.new]"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "docs-server") || strings.Contains(out, "two") {
		t.Fatalf("docs left behind:\n%s", out)
	}
	again, err := parseTOML(out)
	if err != nil {
		t.Fatal(err)
	}
	if got := strMap(strMap(again.tree()["mcp_servers"])["new"])["command"]; got != "C:\\tools\\a \"b\".exe" {
		t.Fatalf("string round trip: %q", got)
	}
	for _, bad := range []string{"a = ", "[x", "a = \"open", "a = [1, 2", "= 1"} {
		if _, err := parseTOML(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	// A key added to an empty root before a table leaves the table intact.
	d2, _ := parseTOML("[t]\nx = 1\n")
	d2.setKey(nil, "k", "true")
	if d2.String() != "k = true\n\n[t]\nx = 1\n" {
		t.Fatalf("insert at top: %q", d2.String())
	}
}

func TestClaudeRulesKeepOtherKeysAndBackupOnce(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	path := filepath.Join(f.home, ".claude", "settings.json")
	writeFile(t, path, `{"theme":"dark","permissions":{"allow":["Bash(ls)"],"additionalDirectories":["D:/x"]},"env":{"A":"1"},"zeta":[1,2]}`)
	r, err := f.s.SetClaudeRules(ctx, ClaudeRulesInput{Scope: "user", Allow: []string{"Read", " Read ", ""}, Deny: []string{"Bash(rm:*)"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Allow) != 1 || r.Allow[0] != "Read" || len(r.Deny) != 1 || len(r.Ask) != 0 {
		t.Fatalf("rules: %+v", r)
	}
	got := readText(t, path)
	var doc map[string]any
	if err := json.Unmarshal([]byte(got), &doc); err != nil {
		t.Fatal(err)
	}
	perm := doc["permissions"].(map[string]any)
	if doc["theme"] != "dark" || doc["zeta"] == nil || perm["additionalDirectories"] == nil || perm["ask"] != nil {
		t.Fatalf("keys lost: %s", got)
	}
	if strings.Index(got, "theme") > strings.Index(got, "zeta") {
		t.Fatalf("order changed: %s", got)
	}
	bak := readText(t, path+".bak")
	if !strings.Contains(bak, "Bash(ls)") {
		t.Fatalf("backup: %s", bak)
	}
	f.s.SetClaudeRules(ctx, ClaudeRulesInput{Scope: "user", Allow: []string{"Write"}})
	if readText(t, path+".bak") != bak {
		t.Fatal("backup overwritten")
	}
	// Refusals.
	if _, err := f.s.SetClaudeRules(ctx, ClaudeRulesInput{Scope: "user", Allow: []string{"a\nb"}}); code(err) != "RULE_INVALID" {
		t.Fatalf("newline rule: %v", err)
	}
	mode := "bypassPermissions"
	if _, err := f.s.SetClaudeRules(ctx, ClaudeRulesInput{Scope: "user", DefaultMode: &mode}); code(err) != "MODE_INVALID" {
		t.Fatalf("bypass: %v", err)
	}
	if _, err := f.s.SetClaudeRules(ctx, ClaudeRulesInput{Scope: "project", Project: filepath.Join(f.home, "other")}); code(err) != "PROJECT_NOT_FOUND" {
		t.Fatalf("unknown folder: %v", err)
	}
	os.MkdirAll(filepath.Join(f.home, "other"), 0o700)
	if _, err := f.s.SetClaudeRules(ctx, ClaudeRulesInput{Scope: "project", Project: filepath.Join(f.home, "other")}); code(err) != "PROJECT_UNKNOWN" {
		t.Fatalf("not a project: %v", err)
	}
	if _, err := f.s.SetClaudeRules(ctx, ClaudeRulesInput{Scope: "project", Project: f.project + "/../proj"}); code(err) != "INVALID" {
		t.Fatalf("dot dot: %v", err)
	}
	if _, err := f.s.SetClaudeRules(ctx, ClaudeRulesInput{Scope: "project", Project: "\\\\server\\share"}); code(err) != "INVALID" {
		t.Fatalf("UNC: %v", err)
	}
	if _, err := f.s.SetClaudeRules(ctx, ClaudeRulesInput{Scope: "project", Project: f.project, Ask: []string{"WebFetch"}}); err != nil {
		t.Fatal(err)
	}
	p, _ := f.s.Permissions(ctx, "claude", f.project)
	if len(p.Claude) != 3 || p.Claude[1].Scope != "project" || p.Claude[1].Ask[0] != "WebFetch" {
		t.Fatalf("permissions: %+v", p)
	}
	// A file that is not JSON is left alone.
	writeFile(t, path, "{broken")
	if _, err := f.s.SetClaudeRules(ctx, ClaudeRulesInput{Scope: "user"}); code(err) != "CONFIG_INVALID" || readText(t, path) != "{broken" {
		t.Fatalf("broken file: %v", err)
	}
}

func TestCodexPolicy(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	path := filepath.Join(f.home, ".codex", "config.toml")
	writeFile(t, path, sampleTOML)
	pol, err := f.s.SetCodexPolicy(ctx, "never", "workspace-write")
	if err != nil {
		t.Fatal(err)
	}
	if pol.ApprovalPolicy != "never" || pol.SandboxMode != "workspace-write" {
		t.Fatalf("policy: %+v", pol)
	}
	pol, _ = f.s.SetCodexPolicy(ctx, "", "read-only")
	if pol.ApprovalPolicy != "" || strings.Contains(readText(t, path), "approval_policy") {
		t.Fatal("approval_policy not removed")
	}
	if !strings.Contains(readText(t, path), "# my settings") || readText(t, path+".bak") != sampleTOML {
		t.Fatal("comments or backup lost")
	}
	if _, err := f.s.SetCodexPolicy(ctx, "always", ""); code(err) != "POLICY_INVALID" {
		t.Fatal(err)
	}
	if _, err := f.s.SetCodexPolicy(ctx, "", "yolo"); code(err) != "SANDBOX_INVALID" {
		t.Fatal(err)
	}
	// No file yet: created.
	f2 := newFixture(t)
	if _, err := f2.s.SetCodexPolicy(ctx, "on-request", ""); err != nil {
		t.Fatal(err)
	}
	if got := readText(t, filepath.Join(f2.home, ".codex", "config.toml")); got != "approval_policy = \"on-request\"\n" {
		t.Fatalf("new file: %q", got)
	}
}

func TestMCPClaude(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	writeFile(t, f.s.Dirs.ClaudeJSON, `{"numStartups":3,"mcpServers":{"old":{"type":"stdio","command":"node","args":["s.js","--api-key","SECRET1","--token=SECRET2"],"env":{"TOKEN":"SECRET3"}}},"projects":{}}`)
	list, err := f.s.MCP(ctx, "claude", "")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), "SECRET") {
		t.Fatalf("secret shown: %s", raw)
	}
	if len(list.Servers) != 1 || list.Servers[0].Args[2] != masked || list.Servers[0].Env[0].Value != masked || list.Servers[0].CanToggle {
		t.Fatalf("list: %s", raw)
	}
	in := MCPInput{Scope: "user", Name: "web", Transport: "http", URL: "https://example.com/mcp", Headers: map[string]string{"Authorization": "Bearer X"}}
	if err := f.s.AddMCP(ctx, "claude", in); err != nil {
		t.Fatal(err)
	}
	if err := f.s.AddMCP(ctx, "claude", in); code(err) != "MCP_EXISTS" {
		t.Fatalf("duplicate: %v", err)
	}
	got := readText(t, f.s.Dirs.ClaudeJSON)
	if !strings.Contains(got, "numStartups") || !strings.Contains(got, "\"web\"") || !strings.Contains(got, "Bearer X") {
		t.Fatalf("file: %s", got)
	}
	for _, bad := range []MCPInput{
		{Scope: "user", Name: "a b", Transport: "stdio", Command: "x"},
		{Scope: "user", Name: "x", Transport: "stdio"},
		{Scope: "user", Name: "x", Transport: "http", URL: "file:///etc/passwd"},
		{Scope: "user", Name: "x", Transport: "stdio", Command: "x", Env: map[string]string{"BAD KEY": "1"}},
		{Scope: "user", Name: "x", Transport: "http", URL: "https://a", Headers: map[string]string{"X": "a\r\nb"}},
		{Scope: "user", Name: "x", Transport: "ws", URL: "https://a"},
	} {
		if err := f.s.AddMCP(ctx, "claude", bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if err := f.s.AddMCP(ctx, "claude", MCPInput{Scope: "project", Project: filepath.Join(f.home), Name: "p", Transport: "stdio", Command: "x"}); code(err) != "PROJECT_UNKNOWN" {
		t.Fatalf("unknown project: %v", err)
	}
	if err := f.s.AddMCP(ctx, "claude", MCPInput{Scope: "project", Project: f.project, Name: "p", Transport: "stdio", Command: "x", Args: []string{"a"}}); err != nil {
		t.Fatal(err)
	}
	list, _ = f.s.MCP(ctx, "claude", f.project)
	if len(list.Servers) != 3 || list.Servers[2].Scope != "project" {
		t.Fatalf("with project: %+v", list.Servers)
	}
	if err := f.s.RemoveMCP(ctx, "claude", "user", "", "old"); err != nil {
		t.Fatal(err)
	}
	if err := f.s.RemoveMCP(ctx, "claude", "user", "", "old"); code(err) != "NOT_FOUND" {
		t.Fatal(err)
	}
	if err := f.s.SetMCPEnabled(ctx, "claude", "web", false); code(err) != "MCP_NO_TOGGLE" {
		t.Fatal(err)
	}
}

func TestMCPCodex(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	path := filepath.Join(f.home, ".codex", "config.toml")
	writeFile(t, path, sampleTOML)
	list, err := f.s.MCP(ctx, "codex", "")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), "sk-secret") || strings.Contains(string(raw), "zzz") || strings.Contains(string(raw), "abc") {
		t.Fatalf("secret shown: %s", raw)
	}
	if len(list.Servers) != 2 || list.Servers[1].Enabled || !list.Servers[1].CanToggle || list.Servers[1].Transport != "http" {
		t.Fatalf("servers: %s", raw)
	}
	if err := f.s.SetMCPEnabled(ctx, "codex", "figma", true); err != nil {
		t.Fatal(err)
	}
	if err := f.s.SetMCPEnabled(ctx, "codex", "docs", false); err != nil {
		t.Fatal(err)
	}
	if err := f.s.AddMCP(ctx, "codex", MCPInput{Name: "local", Transport: "stdio", Command: "uvx", Args: []string{"tool"}, Env: map[string]string{"K": "v"}}); err != nil {
		t.Fatal(err)
	}
	if err := f.s.AddMCP(ctx, "codex", MCPInput{Name: "s", Transport: "sse", URL: "https://a"}); code(err) != "MCP_TRANSPORT_INVALID" {
		t.Fatal(err)
	}
	if err := f.s.AddMCP(ctx, "codex", MCPInput{Name: "docs", Transport: "stdio", Command: "x"}); code(err) != "MCP_EXISTS" {
		t.Fatal(err)
	}
	if err := f.s.RemoveMCP(ctx, "codex", "user", "", "docs"); err != nil {
		t.Fatal(err)
	}
	list, _ = f.s.MCP(ctx, "codex", "")
	names := []string{}
	for _, s := range list.Servers {
		names = append(names, s.Name)
		if s.Name == "figma" && !s.Enabled {
			t.Fatal("figma still off")
		}
	}
	if strings.Join(names, ",") != "figma,local" {
		t.Fatalf("names: %v", names)
	}
	out := readText(t, path)
	if !strings.Contains(out, "trust_level") || strings.Contains(out, "docs-server") || !strings.Contains(out, "env = { K = \"v\" }") {
		t.Fatalf("file:\n%s", out)
	}
}

func TestSkills(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	writeFile(t, filepath.Join(f.home, ".claude", "skills", "pdf", "SKILL.md"), "---\nname: pdf\ndescription: >\n  Reads PDF\n  files.\n---\n# PDF\n")
	writeFile(t, filepath.Join(f.project, ".claude", "skills", "local", "SKILL.md"), "---\nname: local\ndescription: \"Project skill\"\n---\n")
	plugin := filepath.Join(f.home, "plugdir")
	writeFile(t, filepath.Join(plugin, "skills", "plug", "SKILL.md"), "---\ndescription: From a plugin\n---\n")
	pj, _ := json.Marshal(map[string]any{"version": 2, "plugins": map[string]any{"tools@market": []any{map[string]any{"scope": "user", "installPath": plugin}}}})
	writeFile(t, filepath.Join(f.home, ".claude", "plugins", "installed_plugins.json"), string(pj))
	writeFile(t, filepath.Join(f.home, ".claude", "skills", "nomd", "README.md"), "x")
	list, err := f.s.Skills(ctx, "claude", f.project)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || list[0].Scope != "project" || list[1].Description != "Reads PDF files." || list[2].Plugin != "tools@market" || list[2].Deletable {
		t.Fatalf("skills: %+v", list)
	}
	_, content, err := f.s.SkillContent(ctx, "claude", "plugin", "tools@market", "plug", "")
	if err != nil || !strings.Contains(content, "From a plugin") {
		t.Fatalf("content: %v %q", err, content)
	}
	if _, _, err := f.s.SkillContent(ctx, "claude", "user", "", "../x", ""); code(err) != "NOT_FOUND" {
		t.Fatal(err)
	}
	if err := f.s.DeleteSkill(ctx, "claude", "plugin", "plug", ""); code(err) != "NOT_FOUND" {
		t.Fatalf("plugin delete: %v", err)
	}
	if err := f.s.DeleteSkill(ctx, "claude", "user", "pdf", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(f.home, ".claude", "skills", "pdf")); !os.IsNotExist(err) {
		t.Fatal("skill not deleted")
	}
	// Install from a folder inside the home folder; outside it is refused.
	src := filepath.Join(f.home, "src", "my-skill")
	writeFile(t, filepath.Join(src, "SKILL.md"), "---\nname: writer\ndescription: Writes\n---\n")
	writeFile(t, filepath.Join(src, "ref", "a.txt"), "a")
	sk, err := f.s.InstallSkillFolder(ctx, "claude", "user", "", src)
	if err != nil || sk.Name != "writer" {
		t.Fatalf("install: %v %+v", err, sk)
	}
	if readText(t, filepath.Join(f.home, ".claude", "skills", "writer", "ref", "a.txt")) != "a" {
		t.Fatal("files not copied")
	}
	if _, err := f.s.InstallSkillFolder(ctx, "claude", "user", "", src); code(err) != "SKILL_EXISTS" {
		t.Fatal(err)
	}
	outside := filepath.Join(filepath.Dir(f.home), "elsewhere")
	writeFile(t, filepath.Join(outside, "SKILL.md"), "---\nname: x\n---\n")
	if _, err := f.s.InstallSkillFolder(ctx, "claude", "user", "", outside); code(err) != "PATH_OUTSIDE" {
		t.Fatalf("outside: %v", err)
	}
	if _, err := f.s.InstallSkillFolder(ctx, "codex", "project", f.project, filepath.Join(f.home, "src")); code(err) != "SKILL_MISSING" {
		t.Fatalf("no SKILL.md: %v", err)
	}
	if _, err := f.s.InstallSkillFolder(ctx, "codex", "project", f.project, src); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(f.project, ".agents", "skills", "writer", "SKILL.md")); err != nil {
		t.Fatal("codex project skill missing")
	}
}

func makeZip(t *testing.T, entries map[string]string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "s.zip")
	out, _ := os.Create(p)
	zw := zip.NewWriter(out)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	zw.Close()
	out.Close()
	return p
}

func TestSkillZip(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	good := makeZip(t, map[string]string{"zipped/SKILL.md": "---\nname: zipped\ndescription: From a zip\n---\n", "zipped/scripts/run.py": "print(1)"})
	sk, err := f.s.InstallSkillZip(ctx, "claude", "user", "", good, "zipped.zip")
	if err != nil || sk.Name != "zipped" || sk.Scope != "user" {
		t.Fatalf("zip: %v %+v", err, sk)
	}
	if readText(t, filepath.Join(f.home, ".claude", "skills", "zipped", "scripts", "run.py")) != "print(1)" {
		t.Fatal("not extracted")
	}
	flat := makeZip(t, map[string]string{"SKILL.md": "---\ndescription: no name\n---\n"})
	if sk, err := f.s.InstallSkillZip(ctx, "codex", "user", "", flat, "flat-one.zip"); err != nil || sk.Name != "flat-one" {
		t.Fatalf("flat: %v %+v", err, sk)
	}
	for name, entries := range map[string]map[string]string{
		"dotdot":   {"SKILL.md": "x", "../evil.txt": "x"},
		"absolute": {"SKILL.md": "x", "/evil.txt": "x"},
		"drive":    {"SKILL.md": "x", "C:/evil.txt": "x"},
		"backdots": {"SKILL.md": "x", "a\\..\\..\\evil.txt": "x"},
		"nomd":     {"a/readme.md": "x"},
		"twotops":  {"a/SKILL.md": "x", "b/SKILL.md": "x"},
	} {
		z := makeZip(t, entries)
		if _, err := f.s.InstallSkillZip(ctx, "claude", "user", "", z, name+".zip"); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := os.Stat(filepath.Join(f.home, ".claude", "evil.txt")); err == nil {
		t.Fatal("zip slip wrote outside")
	}
	// A link inside the archive is refused.
	p := filepath.Join(t.TempDir(), "link.zip")
	out, _ := os.Create(p)
	zw := zip.NewWriter(out)
	w, _ := zw.Create("SKILL.md")
	w.Write([]byte("x"))
	hdr := &zip.FileHeader{Name: "link"}
	hdr.SetMode(os.ModeSymlink | 0o777)
	w, _ = zw.CreateHeader(hdr)
	w.Write([]byte("../../etc"))
	zw.Close()
	out.Close()
	if _, err := f.s.InstallSkillZip(ctx, "claude", "user", "", p, "link.zip"); code(err) != "ZIP_UNSAFE" {
		t.Fatalf("link: %v", err)
	}
	bad := filepath.Join(t.TempDir(), "bad.zip")
	writeFile(t, bad, "not a zip")
	if _, err := f.s.InstallSkillZip(ctx, "claude", "user", "", bad, "bad.zip"); code(err) != "ZIP_INVALID" {
		t.Fatal(err)
	}
}

func jwt(claims map[string]any) string {
	b, _ := json.Marshal(claims)
	return "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString(b) + ".sig"
}

func TestAccounts(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	writeFile(t, filepath.Join(f.home, ".claude", ".credentials.json"), `{"claudeAiOauth":{"accessToken":"TOKEN-A","refreshToken":"TOKEN-B","subscriptionType":"max"}}`)
	writeFile(t, f.s.Dirs.ClaudeJSON, `{"oauthAccount":{"emailAddress":"me@example.com","organizationName":"Me"}}`)
	list, err := f.s.Accounts(ctx, "claude")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), "TOKEN") {
		t.Fatalf("token shown: %s", raw)
	}
	if len(list) != 1 || !list[0].Default || !list[0].Active || !list[0].SignedIn || list[0].Plan != "max" || list[0].Email != "me@example.com" {
		t.Fatalf("default: %s", raw)
	}
	for _, bad := range []string{"", "Work", "default", "active", "a/b", "..", "-x", strings.Repeat("a", 33)} {
		if _, err := f.s.AddAccount("claude", bad); code(err) != "ACCOUNT_NAME_INVALID" {
			t.Errorf("name %q: %v", bad, err)
		}
	}
	work, err := f.s.AddAccount("codex", "work")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.AddAccount("codex", "work"); code(err) != "ACCOUNT_EXISTS" {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(work.Dir, "auth.json"), `{"OPENAI_API_KEY":null,"tokens":{"id_token":"`+jwt(map[string]any{"email": "w@example.com", "https://api.openai.com/auth": map[string]any{"chatgpt_plan_type": "pro"}})+`","access_token":"SECRET-ACCESS"}}`)
	if err := f.s.SetActive(ctx, "codex", "work"); err != nil {
		t.Fatal(err)
	}
	list, _ = f.s.Accounts(ctx, "codex")
	raw, _ = json.Marshal(list)
	if strings.Contains(string(raw), "SECRET") || strings.Contains(string(raw), "eyJ") {
		t.Fatalf("token shown: %s", raw)
	}
	if len(list) != 2 || list[0].Active || !list[1].Active || list[1].Email != "w@example.com" || list[1].Plan != "pro" {
		t.Fatalf("codex: %s", raw)
	}
	if got := EnvFor(list[1]); len(got) != 1 || got[0] != "CODEX_HOME="+work.Dir {
		t.Fatalf("env: %v", got)
	}
	if EnvFor(list[0]) != nil {
		t.Fatal("default account changes the environment")
	}
	launch := f.s.Launch(ctx, chat.LaunchRequest{Provider: "codex", SessionID: "pending-x"})
	if launch.CodexHome != work.Dir || len(launch.Env) != 1 {
		t.Fatalf("launch: %+v", launch)
	}
	inProfile := filepath.Join(work.Dir, "sessions", "2026", "12", "19", "rollout-x.jsonl")
	if f.s.ProfileOf("codex", inProfile).Name != "work" || f.s.ProfileOf("codex", filepath.Join(f.home, ".codex", "sessions", "x.jsonl")).Name != DefaultAccount {
		t.Fatal("ProfileOf")
	}
	if roots := f.s.ExtraRoots(); len(roots) != 1 || roots[0].CodexSessions != filepath.Join(work.Dir, "sessions") {
		t.Fatalf("roots: %+v", roots)
	}
	if err := f.s.RemoveAccount(ctx, "codex", DefaultAccount); code(err) != "ACCOUNT_DEFAULT" {
		t.Fatal(err)
	}
	if err := f.s.RemoveAccount(ctx, "codex", "../data"); code(err) != "NOT_FOUND" {
		t.Fatal(err)
	}
	f.s.InUse = func(p, dir string) bool { return dir == work.Dir }
	if err := f.s.RemoveAccount(ctx, "codex", "work"); code(err) != "ACCOUNT_IN_USE" {
		t.Fatal(err)
	}
	f.s.InUse = nil
	if err := f.s.RemoveAccount(ctx, "codex", "work"); err != nil {
		t.Fatal(err)
	}
	if f.s.Active(ctx, "codex").Name != DefaultAccount {
		t.Fatal("active account not reset")
	}
	if err := f.s.SetActive(ctx, "codex", "work"); code(err) != "NOT_FOUND" {
		t.Fatal(err)
	}
}

func TestCodeMode(t *testing.T) {
	t.Setenv(CodeModeEnv, "")
	f := newFixture(t)
	ctx := context.Background()
	cm, _ := f.s.CodeMode(ctx, "")
	if cm.Enabled || cm.GeneralSet {
		t.Fatalf("start: %+v", cm)
	}
	// Claude's own settings decide until GodCLI has a choice; that file is never written.
	settings := filepath.Join(f.home, ".claude", "settings.json")
	writeFile(t, settings, `{"env":{"`+CodeModeEnv+`":"1"}}`)
	if cm, _ = f.s.CodeMode(ctx, ""); !cm.Enabled || cm.GeneralSet {
		t.Fatalf("from settings: %+v", cm)
	}
	l := f.s.Launch(ctx, chat.LaunchRequest{Provider: "claude", SessionID: "s-1"})
	if l.SettingsEnv[CodeModeEnv] != "1" || l.Env != nil {
		t.Fatalf("launch: %+v", l)
	}
	// The general switch changes new sessions, not the ones already started.
	if _, err := f.s.SetCodeMode(ctx, "", false); err != nil {
		t.Fatal(err)
	}
	if l := f.s.Launch(ctx, chat.LaunchRequest{Provider: "claude", SessionID: "s-1", Resume: true}); l.SettingsEnv[CodeModeEnv] != "1" {
		t.Fatal("session lost its mode")
	}
	if l := f.s.Launch(ctx, chat.LaunchRequest{Provider: "claude", SessionID: "s-2"}); l.SettingsEnv[CodeModeEnv] != "0" {
		t.Fatal("new session ignores the general switch")
	}
	on := true
	if l := f.s.Launch(ctx, chat.LaunchRequest{Provider: "claude", SessionID: "s-3", CodeMode: &on}); l.SettingsEnv[CodeModeEnv] != "1" {
		t.Fatal("choice for a new session ignored")
	}
	// Only the session's own switch turns it off.
	cm, _ = f.s.SetCodeMode(ctx, "s-1", false)
	if cm.Enabled || cm.Session == nil || *cm.Session {
		t.Fatalf("session switch: %+v", cm)
	}
	if l := f.s.Launch(ctx, chat.LaunchRequest{Provider: "claude", SessionID: "s-1", Resume: true}); l.SettingsEnv[CodeModeEnv] != "0" {
		t.Fatal("session switch ignored")
	}
	if _, err := f.s.SetCodeMode(ctx, "bad id!", true); code(err) != "INVALID" {
		t.Fatal(err)
	}
	if readText(t, settings) != `{"env":{"`+CodeModeEnv+`":"1"}}` {
		t.Fatal("the user's settings.json was written")
	}
}

func TestMods(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	modDir := filepath.Join(f.home, "mods", "theme")
	writeFile(t, filepath.Join(modDir, "hooks", "hooks.json"), `{"description":"A theme","modules":[{"path":"m.js"}]}`)
	writeFile(t, filepath.Join(modDir, ".claude-plugin", "plugin.json"), `{"displayName":"Nice theme"}`)
	plain := filepath.Join(f.home, "mods", "plain")
	writeFile(t, filepath.Join(plain, "hooks", "hooks.json"), `{"hooks":{}}`)
	skills := filepath.Join(f.home, "mods", "council") // skills only, no hooks folder
	writeFile(t, filepath.Join(skills, ".claude-plugin", "plugin.json"), `{"description":"Second opinions"}`)
	enabled := false
	f.s.RunCLI = func(_ context.Context, provider string, env []string, args ...string) ([]byte, error) {
		f.calls = append(f.calls, append([]string{provider}, args...))
		if args[1] == "list" {
			list := []map[string]any{
				{"id": "theme@mods", "version": "1.0.0", "scope": "user", "enabled": enabled, "installPath": modDir},
				{"id": "plain@mods", "enabled": true, "installPath": plain},
				{"id": "council@market", "scope": "user", "enabled": true, "installPath": skills},
				{"id": "inside@builtin", "enabled": true},
				{"id": "bad id", "installPath": modDir},
			}
			return json.Marshal(list)
		}
		enabled = args[1] == "enable"
		return nil, nil
	}
	mods, err := f.s.Mods(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(mods) != 3 || mods[0].Name != "council" || mods[0].Description != "Second opinions" || !mods[0].Enabled || mods[0].Interface ||
		mods[1].Name != "Nice theme" || mods[1].Description != "A theme" || mods[1].Enabled || !mods[1].Interface ||
		mods[2].Name != "plain" || mods[2].Interface {
		t.Fatalf("mods: %+v", mods)
	}
	mods, err = f.s.SetModEnabled(ctx, "theme@mods", true)
	if err != nil || !mods[1].Enabled {
		t.Fatalf("enable: %v %+v", err, mods)
	}
	last := f.calls[len(f.calls)-2]
	if strings.Join(last, " ") != "claude plugin enable theme@mods --scope user" {
		t.Fatalf("command: %v", last)
	}
	if _, err := f.s.SetModEnabled(ctx, "theme@mods; rm -rf", true); code(err) != "MOD_INVALID" {
		t.Fatal(err)
	}
	if _, err := f.s.SetModEnabled(ctx, "other@mods", true); code(err) != "MOD_NOT_FOUND" {
		t.Fatal(err)
	}
}

func TestHooksStatus(t *testing.T) {
	f := newFixture(t)
	exe := filepath.Join(f.home, "godcli.exe")
	writeFile(t, exe, "x")
	f.s.HookSettings = filepath.Join(f.home, "hooks.json")
	if st := f.s.Hooks(); st.Present {
		t.Fatal("present without a file")
	}
	writeFile(t, f.s.HookSettings, string(chat.HookSettings(exe)))
	st := f.s.Hooks()
	a, _ := os.Stat(st.Program)
	b, _ := os.Stat(exe)
	if !st.Present || !st.Valid || !st.ProgramFound || len(st.Events) < 5 || a == nil || !os.SameFile(a, b) {
		t.Fatalf("hooks: %+v", st)
	}
}

func TestConfine(t *testing.T) {
	for _, bad := range []string{"", "relative/x", "C:", "\\\\srv\\share\\x", "//srv/share", "C:\\a\\..\\b", "C:\\a\\.\\b", "C:\\a\x00b"} {
		if _, err := cleanAbs(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if !within(`C:\a`, `C:\a\b`) || within(`C:\a`, `C:\ab`) || within(`C:\a`, `C:\a\..\b`) {
		t.Fatal("within")
	}
}
