package agentcfg

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// filepath.EvalSymlinks leaves junctions as they are: realWithin must see
// where one really leads.
func TestRealWithinSeesJunctions(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("junctions are a Windows thing")
	}
	root, outside := t.TempDir(), t.TempDir()
	j := filepath.Join(root, "skills")
	if err := exec.Command("cmd", "/c", "mklink", "/J", j, outside).Run(); err != nil {
		t.Skip("mklink /J:", err)
	}
	if realWithin(root, filepath.Join(j, "evil", "SKILL.md")) {
		t.Fatal("a path through a junction leading outside is inside")
	}
	if !realWithin(root, filepath.Join(root, "plain", "SKILL.md")) {
		t.Fatal("a plain path is outside")
	}
}

func TestNoBackupOfCredentialFiles(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{".claude.json", "auth.json", ".credentials.json"} {
		p := filepath.Join(dir, name)
		os.WriteFile(p, []byte(`{"token":"secret"}`), 0o600)
		if err := writeAtomic(p, []byte(`{"token":"secret","x":1}`)); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(p + ".bak"); err == nil {
			t.Errorf("%s.bak was written", name)
		}
	}
	p := filepath.Join(dir, "settings.json")
	os.WriteFile(p, []byte("{}"), 0o600)
	if err := writeAtomic(p, []byte(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p + ".bak"); string(b) != "{}" {
		t.Fatalf("settings.json.bak = %q", b)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.Contains(e.Name(), ".godcli-") {
			t.Fatalf("temporary file left: %s", e.Name())
		}
	}
}

func TestRemoveKeyTakesDottedKeys(t *testing.T) {
	d, err := parseTOML("[mcp_servers]\nweb.command = \"x\"\nweb.args = [\"a\"]\nother.command = \"y\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if !d.removeKey([]string{"mcp_servers"}, "web") {
		t.Fatal("not removed")
	}
	out := d.String()
	if strings.Contains(out, "web.") || !strings.Contains(out, "other.command") {
		t.Fatalf("after remove:\n%s", out)
	}
	if _, err := parseTOML(out); err != nil {
		t.Fatal(err)
	}
}

func TestRootKeysAreSingleSegment(t *testing.T) {
	d, err := parseTOML("model = \"a\"\nmodel_x.y = 1\nsandbox.mode = \"x\"\n\n[profiles.p]\nmodel = \"b\"\n")
	if err != nil {
		t.Fatal(err)
	}
	// At the root a dotted key is a table of its own: "sandbox" is not a value to set.
	if err := d.setKey(nil, "sandbox", "\"y\""); err == nil {
		t.Fatal("set a root key over a dotted table")
	}
	if err := d.setKey(nil, "profiles", "\"y\""); err == nil {
		t.Fatal("set a root key over a [table]")
	}
	if d.removeKey(nil, "sandbox") {
		t.Fatal("removed a dotted root table as a key")
	}
	if !d.removeKey(nil, "model") || strings.Contains(d.String(), "model = \"a\"") || !strings.Contains(d.String(), "model = \"b\"") {
		t.Fatalf("remove model:\n%s", d.String())
	}
	if _, err := parseTOML(d.String()); err != nil {
		t.Fatal(err)
	}
	// In a table, setting a key replaces its dotted keys, so the file stays valid.
	d2, _ := parseTOML("[mcp_servers.web]\nenv.A = \"1\"\n")
	if err := d2.setKey([]string{"mcp_servers", "web"}, "env", "{ B = \"2\" }"); err != nil {
		t.Fatal(err)
	}
	if _, err := parseTOML(d2.String()); err != nil || strings.Contains(d2.String(), "env.A") {
		t.Fatalf("set over dotted keys:\n%s (%v)", d2.String(), err)
	}
}
