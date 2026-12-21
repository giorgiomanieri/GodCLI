package projshare

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSharingCopiesTheProjectToTheCloud(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	ctx := context.Background()
	a := newMachine(t, "pc-a")
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", a.project}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	write(t, filepath.Join(a.project, "main.go"), "package main")
	write(t, filepath.Join(a.project, ".gitignore"), "/build/\n")
	write(t, filepath.Join(a.project, "build", "big.bin"), "rebuildable")
	write(t, filepath.Join(a.project, "notes.txt"), "not committed yet")
	git("init", "-q")
	git("add", "main.go", ".gitignore")
	git("-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "-m", "first")
	a.newSession(t, idA, "hello")

	root := filepath.Join(t.TempDir(), "Nextcloud")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := a.svc.SetCloudRoot(ctx, root); err != nil {
		t.Fatal(err)
	}
	st, err := a.svc.SetEnabled(ctx, a.project, true)
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(root, "shop")
	if !strings.EqualFold(st.Path, dest) || !st.Enabled {
		t.Fatalf("status %+v", st)
	}
	for _, f := range []string{"main.go", ".gitignore", "notes.txt", filepath.Join(".git", "HEAD")} {
		if _, err := os.Stat(filepath.Join(dest, f)); err != nil {
			t.Errorf("%s not copied", f)
		}
	}
	if _, err := os.Stat(filepath.Join(dest, "build")); err == nil {
		t.Error("an ignored folder was copied")
	}
	if read(filepath.Join(a.project, "build", "big.bin")) != "rebuildable" || read(filepath.Join(a.project, "main.go")) != "package main" {
		t.Error("the original folder changed")
	}
	// The session goes on in the copy, and its conversation is shared there.
	a.scan(t)
	list, _ := a.cat.ProjectTranscripts(ctx, dest)
	if len(list) != 1 || list[0].ID != idA {
		t.Fatalf("sessions of the copy: %+v", list)
	}
	if !strings.Contains(read(list[0].Path), strings.Trim(jsonInner(filepath.Join(dest, "main.go")), `"`)) {
		t.Error("the transcript still names the old folder")
	}
	if _, err := os.Stat(filepath.Join(dest, ".godcli", "sessions", "claude", idA+".jsonl")); err != nil {
		t.Error("conversation not shared in the copy")
	}
	if !a.svc.Enabled(ctx, dest) {
		t.Error("the copy does not share")
	}
	// Sharing it again copies nothing more: it is in the cloud already.
	if st2, err := a.svc.SetEnabled(ctx, dest, true); err != nil || !strings.EqualFold(st2.Path, dest) {
		t.Fatalf("again: %+v %v", st2, err)
	}
	if _, err := os.Stat(dest + " (2)"); err == nil {
		t.Error("copied twice")
	}
}

func TestCopyAllTakesIgnoredFiles(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	ctx := context.Background()
	a := newMachine(t, "pc-a")
	write(t, filepath.Join(a.project, ".gitignore"), "/build/\n")
	write(t, filepath.Join(a.project, "build", "big.bin"), "rebuildable")
	if out, err := exec.Command("git", "-C", a.project, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	a.newSession(t, idA, "hello")
	root := t.TempDir()
	if err := a.svc.SetCloudRoot(ctx, root); err != nil {
		t.Fatal(err)
	}
	st, err := a.svc.SetEnabledCopy(ctx, a.project, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if read(filepath.Join(st.Path, "build", "big.bin")) != "rebuildable" {
		t.Error("an ignored file was left out")
	}
}

func TestCopyWaitsForTheAgents(t *testing.T) {
	ctx := context.Background()
	a := newMachine(t, "pc-a")
	a.newSession(t, idA, "hello")
	a.svc.Running = func(string, string) bool { return true }
	var calls atomic.Int32
	a.svc.Busy = func(string, string) bool { return calls.Add(1) < 3 }
	root := t.TempDir()
	if err := a.svc.SetCloudRoot(ctx, root); err != nil {
		t.Fatal(err)
	}
	st, err := a.svc.SetEnabled(ctx, a.project, true)
	if err != nil || !strings.HasPrefix(st.Path, root) {
		t.Fatalf("st %v err %v", st.Path, err)
	}
	if calls.Load() < 3 {
		t.Fatal("did not wait for the agent")
	}
}

func TestBusyProjectIsNotCopied(t *testing.T) {
	ctx := context.Background()
	a := newMachine(t, "pc-a")
	a.newSession(t, idA, "hello")
	a.svc.Running = func(string, string) bool { return true } // open but at rest: copied
	a.svc.Busy = func(string, string) bool { return true }
	a.svc.BusyWait = 50 * time.Millisecond
	root := t.TempDir()
	if err := a.svc.SetCloudRoot(ctx, root); err != nil {
		t.Fatal(err)
	}
	if _, err := a.svc.SetEnabled(ctx, a.project, true); !errors.Is(err, ErrProjectRunning) {
		t.Fatalf("err %v", err)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Fatal("copied while running")
	}
}
