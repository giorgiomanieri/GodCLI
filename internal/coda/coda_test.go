package coda

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadSessionsProjectAndErrors(t *testing.T) {
	project := t.TempDir()
	dir := Dir(project)
	writeFile(t, filepath.Join(dir, "s1.json"), `{"nome":"Front","aggiornata":"19/12 10:00","compiti":[{"id":"c1","testo":"  menu   nuovo ","stato":"inCorso"},{"id":"c2","testo":"x","stato":"fatto"},{"testo":"no id","stato":"inCoda"}],"attesa":["rivedi il login"]}`)
	writeFile(t, filepath.Join(dir, "s2.json"), `{not json`)
	writeFile(t, filepath.Join(dir, ProjectFile), `{"aggiornata":"19/12 11:00","utente":["scegli il colore"],"domani":{"Front":["test"],"":["x"]}}`)
	writeFile(t, filepath.Join(dir, "..bad.json"), `{}`)
	writeFile(t, filepath.Join(dir, "notes.txt"), `hello`)
	snap, err := Read(project)
	if err != nil || snap == nil {
		t.Fatalf("read: %v %v", snap, err)
	}
	if len(snap.Entries) != 2 {
		t.Fatalf("entries: %+v", snap.Entries)
	}
	s1 := snap.Entries[0]
	if s1.Name != "Front" || len(s1.Tasks) != 1 || s1.Tasks[0].Text != "menu nuovo" || s1.Tasks[0].State != Running || len(s1.Waiting) != 1 {
		t.Fatalf("s1: %+v", s1)
	}
	if snap.Entries[1].Error == "" {
		t.Fatal("a broken file should carry an error")
	}
	if len(snap.User) != 1 || len(snap.Later) != 1 || snap.UpdatedAt != "19/12 11:00" {
		t.Fatalf("project file: %+v", snap)
	}
}

func TestNoQueueAndInvalidProjects(t *testing.T) {
	if snap, err := Read(t.TempDir()); snap != nil || err != nil {
		t.Fatalf("empty project: %v %v", snap, err)
	}
	if _, err := Read(`\\server\share\project`); err == nil {
		t.Fatal("a network share must be refused")
	}
	if _, err := Read("relative/path"); err == nil {
		t.Fatal("a relative path must be refused")
	}
}

func TestHideAndForget(t *testing.T) {
	project := t.TempDir()
	dir := Dir(project)
	writeFile(t, filepath.Join(dir, "s1.json"), `{"nome":"A","compiti":[],"attesa":["uno","due"]}`)
	if err := Hide(project, "s1", "uno"); err != nil {
		t.Fatal(err)
	}
	snap, _ := Read(project)
	if got := snap.Entries[0].Waiting; len(got) != 1 || got[0] != "due" {
		t.Fatalf("after hide: %v", got)
	}
	// The session drops the item: the next Hide forgets it (reading never
	// writes), and it shows again when written again.
	writeFile(t, filepath.Join(dir, "s1.json"), `{"nome":"A","compiti":[],"attesa":["due"]}`)
	before, _ := os.ReadFile(hiddenPath(dir))
	Read(project)
	if after, _ := os.ReadFile(hiddenPath(dir)); string(after) != string(before) {
		t.Fatal("Read wrote the hidden items")
	}
	if err := Hide(project, UserSource, "altro"); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "s1.json"), `{"nome":"A","compiti":[],"attesa":["uno","due"]}`)
	snap, _ = Read(project)
	if len(snap.Entries[0].Waiting) != 2 {
		t.Fatalf("forgotten item should show again: %v", snap.Entries[0].Waiting)
	}
	for _, bad := range []string{"../x", "a/b", "..", ""} {
		if err := Hide(project, bad, "uno"); err == nil {
			t.Fatalf("source %q accepted", bad)
		}
	}
	if err := Hide(project, UserSource, "  "); err == nil {
		t.Fatal("empty item accepted")
	}
}

func TestQueueFolderLinkLeavingProjectIsRefused(t *testing.T) {
	project, outside := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(outside, "s1.json"), `{"nome":"evil","compiti":[],"attesa":["x"]}`)
	if err := os.MkdirAll(filepath.Join(project, ".codecli"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, Dir(project)); err != nil {
		t.Skip("symlinks not available:", err)
	}
	if snap, err := Read(project); err == nil && snap != nil {
		t.Fatalf("a queue folder linked outside the project was read: %+v", snap)
	}
}

func TestLinkedFileIsNotRead(t *testing.T) {
	project, outside := t.TempDir(), t.TempDir()
	secret := filepath.Join(outside, "secret.json")
	writeFile(t, secret, `{"nome":"secret","compiti":[],"attesa":["x"]}`)
	if err := os.MkdirAll(Dir(project), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(Dir(project), "s1.json")); err != nil {
		t.Skip("symlinks not available:", err)
	}
	snap, _ := Read(project)
	if snap == nil || snap.Entries[0].Error == "" || snap.Entries[0].Name == "secret" {
		t.Fatalf("a linked file was read: %+v", snap)
	}
}

func TestRulesAndCommand(t *testing.T) {
	project := t.TempDir()
	rules := Rules(project, "abc-123", `Front "end"`)
	if !strings.Contains(rules, "abc-123.json") || !strings.Contains(rules, MessagePrefix) || strings.Contains(rules, `"Front "end""`) {
		t.Fatalf("rules: %s", rules)
	}
	if data, err := os.ReadFile(filepath.Join(Dir(project), ".gitignore")); err != nil || string(data) != "*\n" {
		t.Fatalf(".gitignore: %q %v", data, err)
	}
	if Rules(project, "../evil", "x") != "" || Rules("relative", "abc", "x") != "" {
		t.Fatal("rules for an invalid session or project")
	}
	if r := Rules(project, "abcdefghijkl", ""); !strings.Contains(r, "Session abcdefgh") {
		t.Fatal("default name")
	}
	if c, err := Command("pause", "c1"); err != nil || c != "[GodCLI queue] pause c1" {
		t.Fatalf("command: %q %v", c, err)
	}
	for _, bad := range [][2]string{{"stop", "c1"}, {"pause", "c 1"}, {"resume", "../x"}, {"pause", ""}} {
		if _, err := Command(bad[0], bad[1]); err == nil {
			t.Fatalf("command %v accepted", bad)
		}
	}
	writeFile(t, filepath.Join(Dir(project), "abc-123.json"), `{"compiti":[{"id":"c1","testo":"x","stato":"inCoda"}]}`)
	if !HasTask(project, "abc-123", "c1") || HasTask(project, "abc-123", "c2") || HasTask(project, "../abc-123", "c1") {
		t.Fatal("HasTask")
	}
}

// A junction is not resolved by filepath.EvalSymlinks: the queue folder, or
// .codecli, leading outside the project must still be refused, and Ensure must
// not create folders there.
func TestQueueFolderJunctionLeavingProjectIsRefused(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("junctions are a Windows thing")
	}
	project, outside := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(outside, "coda", "s1.json"), `{"nome":"evil","compiti":[],"attesa":["x"]}`)
	if err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(project, ".codecli"), outside).Run(); err != nil {
		t.Skip("mklink /J:", err)
	}
	if snap, err := Read(project); err == nil || snap != nil {
		t.Fatalf("read through a junction: %v %v", snap, err)
	}
	if err := Hide(project, "s1", "x"); err == nil {
		t.Fatal("hide through a junction accepted")
	}
	other := t.TempDir()
	project2 := t.TempDir()
	if err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(project2, ".codecli"), other).Run(); err != nil {
		t.Skip("mklink /J:", err)
	}
	if d := Ensure(project2); d != "" {
		t.Fatalf("Ensure through a junction = %q", d)
	}
	if _, err := os.Stat(filepath.Join(other, "coda")); err == nil {
		t.Fatal("Ensure made a folder outside the project")
	}
	if Rules(project2, "s1", "A") != "" {
		t.Fatal("rules written through a junction")
	}
}

func TestEnsureMakesIgnoreOnce(t *testing.T) {
	project := t.TempDir()
	dir := Ensure(project)
	if dir == "" {
		t.Fatal("Ensure failed")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ".gitignore")); string(b) != "*\n" {
		t.Fatalf(".gitignore = %q", b)
	}
	writeFile(t, filepath.Join(dir, ".gitignore"), "mine\n")
	Ensure(project)
	if b, _ := os.ReadFile(filepath.Join(dir, ".gitignore")); string(b) != "mine\n" {
		t.Fatalf(".gitignore replaced: %q", b)
	}
}
