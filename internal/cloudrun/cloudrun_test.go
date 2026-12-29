package cloudrun

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/giorgiomanieri/godcli/internal/gitcli"
	"github.com/giorgiomanieri/godcli/internal/store"
)

func run(t *testing.T, dir, name string, args ...string) string {
	t.Helper()
	c := exec.Command(name, args...)
	c.Dir = dir
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return string(out)
}

func put(t *testing.T, root, name, text string) {
	t.Helper()
	f := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

type world struct {
	s                 *Service
	project, remote   string
	sent              []string
	finished          chan Run
	sessions          int
	sendErr           error
	bash, cloudFolder string
}

// newWorld is a project, a bare repository in place of GitHub and a "cloud" that runs what it is sent.
func newWorld(t *testing.T) *world {
	bash, err := exec.LookPath("bash")
	if err != nil || strings.Contains(strings.ToLower(bash), "system32") {
		git, err := exec.LookPath("git")
		if err != nil {
			t.Skip("git is missing")
		}
		bash = filepath.Join(filepath.Dir(filepath.Dir(git)), "bin", "bash.exe")
		if _, err := os.Stat(bash); err != nil {
			t.Skip("bash is missing")
		}
	}
	root := t.TempDir()
	w := &world{project: filepath.Join(root, "game"), remote: filepath.Join(root, "remote.git"), cloudFolder: filepath.Join(root, "vm"), finished: make(chan Run, 4), bash: bash}
	for _, d := range []string{w.project, w.remote} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	run(t, w.remote, "git", "init", "-q", "--bare", "-b", "main")
	run(t, w.project, "git", "init", "-q", "-b", "main")
	put(t, w.project, "src/a.txt", "one\r\ntwo\r\n")
	put(t, w.project, "src/deep/b.txt", "b\n")
	put(t, w.project, "secret/key.txt", "not for the cloud\n")
	run(t, w.project, "git", "add", ".")
	run(t, w.project, "git", "-c", "user.name=t", "-c", "user.email=t@localhost", "commit", "-qm", "x")
	db, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	w.s = &Service{DB: db, Dir: filepath.Join(root, "cloud"), Git: gitcli.Find(), poll: 200 * time.Millisecond,
		Private:  func(context.Context, string) (bool, error) { return true, nil },
		Finished: func(r Run) { w.finished <- r },
		NewSession: func(_ context.Context, _, dir, _ string) (string, string, error) {
			w.sessions++
			if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
				return "", "", err
			}
			if _, err := os.Stat(w.cloudFolder); err != nil {
				run(t, root, "git", "clone", "-q", w.remote, w.cloudFolder)
			}
			return "session_1", "acc", nil
		},
		Send: func(_ context.Context, account, id, text string) error {
			if w.sendErr != nil {
				err := w.sendErr
				w.sendErr = nil
				return err
			}
			w.sent = append(w.sent, account+" "+id+" "+text)
			i, j := strings.Index(text, "git fetch"), strings.Index(text, " . It sends")
			if i < 0 {
				return nil
			}
			run(t, w.cloudFolder, w.bash, "-c", text[i:j])
			return nil
		},
	}
	if err := os.MkdirAll(w.s.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO cloud_projects (path, repo, files, setup) VALUES (?, ?, ?, ?)", w.project, w.remote, `["src/**"]`, "echo ready"); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *world) wait(t *testing.T) Run {
	t.Helper()
	select {
	case r := <-w.finished:
		return r
	case <-time.After(60 * time.Second):
		t.Fatal("the run never ended")
	}
	return Run{}
}

func TestRunThroughTheCloud(t *testing.T) {
	w := newWorld(t)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	put(t, w.project, "src/deep/b.txt", "changed\r\n")
	put(t, w.project, "src/a.txt", "also changed, but not named\n")
	r, err := w.s.Add(ctx, Run{Project: w.project, Command: "cat src/a.txt src/deep/b.txt; ls; echo 'it''s \"done\"'; exit 3", Changed: []string{"src/deep/b.txt"}, Provider: "claude", Session: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	// What is tested is what was there when it was asked.
	put(t, w.project, "src/deep/b.txt", "later\n")
	go w.s.Loop(ctx)
	got := w.wait(t)
	if got.ID != r.ID || got.State != Done || got.ExitCode != 3 || got.Error != "" || got.Session != "s1" {
		t.Fatalf("%+v", got)
	}
	if !strings.HasPrefix(got.Output, "one\ntwo\nchanged\n") || strings.Contains(got.Output, "secret") || !strings.Contains(got.Output, "\"done\"") {
		t.Fatalf("output: %q", got.Output)
	}
	if rep := Report(got); !strings.Contains(rep, "exit code 3") || !strings.Contains(rep, "src/deep/b.txt") {
		t.Fatal(rep)
	}
	// The second run uses the same session, and one that is gone is replaced.
	w.sendErr = errors.New("archived")
	if _, err := w.s.Add(ctx, Run{Project: w.project, Command: "echo two"}); err != nil {
		t.Fatal(err)
	}
	if got = w.wait(t); got.ExitCode != 0 || got.Output != "two\n" || w.sessions != 2 {
		t.Fatalf("%+v, %d sessions", got, w.sessions)
	}
	if _, err := w.s.Add(ctx, Run{Project: w.project, Command: "echo three"}); err != nil {
		t.Fatal(err)
	}
	if got = w.wait(t); got.Output != "three\n" || w.sessions != 2 {
		t.Fatalf("%+v, %d sessions", got, w.sessions)
	}
	// The branches of the runs do not pile up.
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		if strings.TrimSpace(run(t, w.remote, "git", "branch")) == "* main" {
			break
		}
		if time.Now().After(end) {
			t.Fatal(run(t, w.remote, "git", "branch"))
		}
	}
}

func TestSetupFails(t *testing.T) {
	w := newWorld(t)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	if _, err := w.s.DB.Exec("UPDATE cloud_projects SET setup = 'echo no; exit 7'"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.s.Add(ctx, Run{Project: w.project, Command: "echo never"}); err != nil {
		t.Fatal(err)
	}
	go w.s.Loop(ctx)
	if got := w.wait(t); got.ExitCode != 7 || got.Error == "" || strings.Contains(got.Output, "never") {
		t.Fatalf("%+v", got)
	}
}

func TestOnlyApprovedFiles(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	for _, f := range []string{"secret/key.txt", "../x", "src/../secret/key.txt", filepath.Join(w.project, "secret", "key.txt")} {
		if _, err := w.s.Add(ctx, Run{Project: w.project, Command: "x", Changed: []string{f}}); err == nil {
			t.Errorf("%s was accepted", f)
		}
	}
	put(t, w.project, "src/new.txt", "token ghp_"+strings.Repeat("a1", 15)+"\n")
	if _, err := w.s.Add(ctx, Run{Project: w.project, Command: "x", Changed: []string{"src/new.txt"}}); err == nil || !strings.Contains(err.Error(), "src/new.txt") {
		t.Errorf("a key was sent: %v", err)
	}
	if _, err := w.s.Add(ctx, Run{Project: filepath.Dir(w.project), Command: "x"}); !errors.Is(err, ErrNotConfigured) {
		t.Error(err)
	}
	if list, _ := w.s.Runs(ctx, w.project, 10); len(list) != 0 {
		t.Errorf("queued: %+v", list)
	}
}

func TestConfigure(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	p := Project{Path: w.project, Repo: "https://github.com/me/x.git", Files: []string{" src/** ", ""}}
	if err := w.s.Configure(ctx, p); err != nil {
		t.Fatal(err)
	}
	if c, ok := w.s.Config(ctx, w.project); !ok || c.Repo != "https://github.com/me/x" || len(c.Files) != 1 || c.Files[0] != "src/**" {
		t.Fatalf("%+v", c)
	}
	for _, bad := range []Project{{Repo: "https://evil.com/a/b", Files: p.Files}, {Repo: "https://github.com/a/b --x", Files: p.Files}, {Repo: p.Repo}, {Repo: p.Repo, Files: []string{"../x"}}, {Repo: p.Repo, Files: []string{":(top)x"}}, {Repo: p.Repo, Files: []string{"C:/x"}}} {
		bad.Path = w.project
		if w.s.Configure(ctx, bad) == nil {
			t.Errorf("accepted: %+v", bad)
		}
	}
	w.s.Private = func(context.Context, string) (bool, error) { return false, nil }
	if w.s.Configure(ctx, p) == nil {
		t.Error("a public repository was accepted")
	}
}

func TestCancelWaiting(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	r, err := w.s.Add(ctx, Run{Project: w.project, Command: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.s.Cancel(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := w.s.Get(ctx, r.ID); got.State != Cancelled || len(w.sent) != 0 {
		t.Fatalf("%+v %v", got, w.sent)
	}
}
