package gitcli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// script writes an executable shell script that leaves a marker file when run.
func script(t *testing.T, path, marker string) string {
	t.Helper()
	body := "#!/bin/sh\necho ran > '" + filepath.ToSlash(marker) + "'\nexit 1\n"
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return filepath.ToSlash(path)
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// A repository's own config and hooks must not make GodCLI's git run a
// program: hooks, core.fsmonitor and core.sshCommand from .git/config are
// ignored; the user's global ssh command is still used for the network.
func TestRepositoryConfigCannotRunPrograms(t *testing.T) {
	g := Find()
	if !g.Available() {
		t.Skip("git not installed")
	}
	tmp := t.TempDir()
	marks := filepath.Join(tmp, "marks")
	os.MkdirAll(marks, 0o755)
	globalSSH := script(t, filepath.Join(tmp, "bin", "global-ssh"), filepath.Join(marks, "global-ssh"))
	global := filepath.Join(tmp, "gitconfig")
	os.WriteFile(global, []byte("[user]\n\tname = Test\n\temail = test@example.com\n[core]\n\tsshCommand = "+globalSSH+"\n"), 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, k := range []string{"GIT_SSH_COMMAND", "GIT_SSH", "GIT_DIR", "GIT_WORK_TREE"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	ctx := context.Background()
	repo := filepath.Join(tmp, "repo")
	os.MkdirAll(repo, 0o755)
	if _, err := g.Must(ctx, repo, Opts{}, "init", "-q"); err != nil {
		t.Fatal(err)
	}
	script(t, filepath.Join(repo, ".git", "hooks", "pre-commit"), filepath.Join(marks, "pre-commit"))
	script(t, filepath.Join(repo, ".git", "hooks", "post-commit"), filepath.Join(marks, "post-commit"))
	fsmon := script(t, filepath.Join(tmp, "bin", "fsmonitor"), filepath.Join(marks, "fsmonitor"))
	localSSH := script(t, filepath.Join(tmp, "bin", "local-ssh"), filepath.Join(marks, "local-ssh"))
	for _, kv := range [][2]string{{"core.fsmonitor", fsmon}, {"core.sshCommand", localSSH}, {"remote.origin.url", "ssh://git@example.invalid/x.git"}} {
		if _, err := g.Must(ctx, repo, Opts{}, "config", kv[0], kv[1]); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a"), 0o644)
	if _, err := g.Must(ctx, repo, Opts{}, "status", "--porcelain"); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Must(ctx, repo, Opts{}, "add", "a.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Must(ctx, repo, Opts{}, "commit", "-q", "-m", "x"); err != nil {
		t.Fatalf("commit: %v", err)
	}
	g.Run(ctx, repo, Opts{Timeout: 30 * time.Second}, "fetch", "origin")
	for _, m := range []string{"pre-commit", "post-commit", "fsmonitor", "local-ssh"} {
		if exists(filepath.Join(marks, m)) {
			t.Errorf("%s ran", m)
		}
	}
	if !exists(filepath.Join(marks, "global-ssh")) {
		t.Error("the user's global ssh command was not used for fetch")
	}
}
