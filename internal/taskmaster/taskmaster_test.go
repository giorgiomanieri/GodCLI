package taskmaster

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// A file as task-master writes it (JSON.stringify with two spaces), with fields GodCLI does not know.
const tagged = `{
  "master": {
    "tasks": [
      {
        "id": 1,
        "title": "Setup <repo> & CI",
        "description": "Init",
        "details": "",
        "testStrategy": "",
        "priority": "high",
        "dependencies": [],
        "status": "done",
        "subtasks": [],
        "complexity": 3
      },
      {
        "id": 2,
        "title": "Login",
        "description": "Accesso",
        "details": "JWT",
        "testStrategy": "e2e",
        "priority": "medium",
        "dependencies": [
          1
        ],
        "status": "pending",
        "subtasks": [
          {
            "id": 1,
            "title": "Form",
            "description": "",
            "dependencies": [],
            "details": "",
            "status": "pending"
          },
          {
            "id": 2,
            "title": "API",
            "description": "",
            "dependencies": [
              1
            ],
            "details": "",
            "status": "pending"
          }
        ]
      },
      {
        "id": 3,
        "title": "Docs",
        "description": "",
        "priority": "low",
        "dependencies": [],
        "status": "pending",
        "subtasks": []
      }
    ],
    "metadata": {
      "created": "2026-01-01T00:00:00.000Z",
      "updated": "2026-01-01T00:00:00.000Z",
      "description": "Tasks for master context"
    }
  },
  "feature-x": {
    "tasks": [],
    "metadata": {
      "created": "2026-01-01T00:00:00.000Z"
    }
  }
}`

func project(t *testing.T, content string) (string, *Service) {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".taskmaster", "tasks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if content != "" {
		if err := os.WriteFile(filepath.Join(root, ".taskmaster", "tasks", "tasks.json"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s := New(context.Background(), t.TempDir())
	s.now = func() time.Time { return time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC) }
	return root, s
}

func readTasks(t *testing.T, root string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, ".taskmaster", "tasks", "tasks.json"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func code(err error) string {
	if e, ok := AsError(err); ok {
		return e.Code
	}
	if err == nil {
		return ""
	}
	return err.Error()
}

func ptr[T any](v T) *T { return &v }

func TestBoardReadsTaggedFile(t *testing.T) {
	root, s := project(t, tagged)
	b, err := s.Board(root, "")
	if err != nil {
		t.Fatal(err)
	}
	if !b.Exists || b.Tag != "master" || len(b.Tasks) != 3 || len(b.Tags) != 2 || b.Tags[0].Done != 1 {
		t.Fatalf("board = %+v", b)
	}
	login := b.Tasks[1]
	if login.ID != "2" || login.Dependencies[0] != "1" || len(login.Subtasks) != 2 || login.Subtasks[1].ID != "2.2" || login.Subtasks[1].Dependencies[0] != "2.1" {
		t.Fatalf("login = %+v", login)
	}
	// Task 2 is ready (1 is done) and has the higher priority.
	if b.Next != "2" {
		t.Fatalf("next = %q", b.Next)
	}
	if _, err := s.Board(root, "nope"); code(err) != "TAG_NOT_FOUND" {
		t.Fatalf("missing tag: %v", err)
	}
	if _, err := s.Board(root, "../x"); code(err) != "TAG_INVALID" {
		t.Fatalf("bad tag: %v", err)
	}
	if b, err := s.Board(root, "feature-x"); err != nil || len(b.Tasks) != 0 {
		t.Fatalf("feature-x: %+v %v", b, err)
	}
}

func TestCurrentTagFromState(t *testing.T) {
	root, s := project(t, tagged)
	os.WriteFile(filepath.Join(root, ".taskmaster", "state.json"), []byte(`{"currentTag":"feature-x"}`), 0o644)
	if b, _ := s.Board(root, ""); b.Tag != "feature-x" {
		t.Fatalf("tag = %q", b.Tag)
	}
}

func TestUpdateChangesOnlyTheField(t *testing.T) {
	root, s := project(t, tagged)
	b, err := s.Update(root, "", "3", Patch{Status: ptr("in-progress")})
	if err != nil {
		t.Fatal(err)
	}
	if b.Tasks[2].Status != "in-progress" {
		t.Fatalf("status = %q", b.Tasks[2].Status)
	}
	want := strings.Replace(tagged, "\"status\": \"pending\",\n        \"subtasks\": []\n      }\n    ],", "\"status\": \"in-progress\",\n        \"subtasks\": []\n      }\n    ],", 1)
	want = strings.Replace(want, "\"updated\": \"2026-01-01T00:00:00.000Z\"", "\"updated\": \"2026-12-19T10:00:00Z\"", 1)
	if got := readTasks(t, root); got != want {
		t.Fatalf("file changed beyond the status:\n%s", got)
	}
}

func TestDoneTakesSubtasksAlong(t *testing.T) {
	root, s := project(t, tagged)
	b, err := s.Update(root, "", "2", Patch{Status: ptr("done")})
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range b.Tasks[1].Subtasks {
		if st.Status != "done" {
			t.Fatalf("subtask %s = %s", st.ID, st.Status)
		}
	}
}

func TestSubtaskEditAndDependencies(t *testing.T) {
	root, s := project(t, tagged)
	b, err := s.Update(root, "", "2.1", Patch{Title: ptr("  Form di accesso  "), Dependencies: &[]string{"2.2", "1"}})
	if err != nil {
		t.Fatal(err)
	}
	st := b.Tasks[1].Subtasks[0]
	if st.Title != "Form di accesso" || strings.Join(st.Dependencies, ",") != "2.2,1" {
		t.Fatalf("subtask = %+v", st)
	}
	// A sibling is a number, another task its full id.
	if f := readTasks(t, root); !strings.Contains(f, "\"dependencies\": [\n              2,\n              \"1\"\n            ]") {
		t.Fatalf("dependencies not written as task-master does:\n%s", f)
	}
}

func TestNextPrefersSubtasksOfTaskInProgress(t *testing.T) {
	root, s := project(t, tagged)
	if _, err := s.Update(root, "", "2", Patch{Status: ptr("in-progress")}); err != nil {
		t.Fatal(err)
	}
	b, _ := s.Board(root, "")
	if b.Next != "2.1" {
		t.Fatalf("next = %q", b.Next)
	}
	s.Update(root, "", "2.1", Patch{Status: ptr("done")})
	if b, _ := s.Board(root, ""); b.Next != "2.2" {
		t.Fatalf("next after 2.1 = %q", b.Next)
	}
}

func TestUpdateRefusals(t *testing.T) {
	root, s := project(t, tagged)
	long := strings.Repeat("x", maxTitle+1)
	cases := []struct {
		id   string
		p    Patch
		code string
	}{
		{"3", Patch{Status: ptr("maybe")}, "STATUS_INVALID"},
		{"3", Patch{Priority: ptr("urgent")}, "PRIORITY_INVALID"},
		{"3", Patch{Title: ptr("   ")}, "TITLE_REQUIRED"},
		{"3", Patch{Title: &long}, "FIELD_INVALID"},
		{"3", Patch{Title: ptr("a\x00b")}, "FIELD_INVALID"},
		{"3", Patch{Dependencies: &[]string{"3"}}, "DEPENDENCY_INVALID"},
		{"3", Patch{Dependencies: &[]string{"99"}}, "DEPENDENCY_INVALID"},
		{"99", Patch{Status: ptr("done")}, "TASK_NOT_FOUND"},
		{"2.9", Patch{Status: ptr("done")}, "TASK_NOT_FOUND"},
		{"2.1.1", Patch{Status: ptr("done")}, "TASK_NOT_FOUND"},
		{".1", Patch{Status: ptr("done")}, "TASK_NOT_FOUND"},
	}
	before := readTasks(t, root)
	for _, c := range cases {
		if _, err := s.Update(root, "", c.id, c.p); code(err) != c.code {
			t.Errorf("%s %+v: %v, want %s", c.id, c.p, err, c.code)
		}
	}
	if readTasks(t, root) != before {
		t.Fatal("a refused change wrote the file")
	}
}

func TestInvalidFileIsNotOverwritten(t *testing.T) {
	root, s := project(t, "{ not json")
	if _, err := s.Board(root, ""); code(err) != "TASKS_INVALID" {
		t.Fatalf("board: %v", err)
	}
	if _, err := s.Update(root, "", "1", Patch{Status: ptr("done")}); code(err) != "TASKS_INVALID" {
		t.Fatalf("update: %v", err)
	}
	if _, _, err := s.Create(root, "", NewTask{Title: "x"}); code(err) != "TASKS_INVALID" {
		t.Fatalf("create: %v", err)
	}
	if readTasks(t, root) != "{ not json" {
		t.Fatal("an invalid file was replaced")
	}
}

func TestLegacyShapesStayLegacy(t *testing.T) {
	for _, content := range []string{
		"{\n  \"tasks\": [\n    {\n      \"id\": 1,\n      \"title\": \"A\",\n      \"status\": \"pending\"\n    }\n  ]\n}\n",
		"[\n  {\n    \"id\": 1,\n    \"title\": \"A\",\n    \"status\": \"pending\"\n  }\n]",
	} {
		root, s := project(t, content)
		if _, err := s.Update(root, "", "1", Patch{Status: ptr("done")}); err != nil {
			t.Fatal(err)
		}
		if got, want := readTasks(t, root), strings.Replace(content, "pending", "done", 1); got != want {
			t.Fatalf("got\n%s\nwant\n%s", got, want)
		}
	}
}

func TestCreate(t *testing.T) {
	root, s := project(t, tagged)
	b, id, err := s.Create(root, "", NewTask{Title: "Deploy", Dependencies: []string{"2", "3"}, Priority: "critical"})
	if err != nil || id != "4" || b.Tasks[3].Priority != "critical" || b.Tasks[3].Status != "pending" {
		t.Fatalf("create: %v %q %+v", err, id, b.Tasks)
	}
	_, id, err = s.Create(root, "", NewTask{Title: "Step", ParentID: "2", Dependencies: []string{"2.2"}})
	if err != nil || id != "2.3" {
		t.Fatalf("subtask: %v %q", err, id)
	}
	if _, _, err := s.Create(root, "", NewTask{Title: "x", ParentID: "42"}); code(err) != "TASK_NOT_FOUND" {
		t.Fatalf("missing parent: %v", err)
	}
	if _, _, err := s.Create(root, "", NewTask{Title: ""}); code(err) != "TITLE_REQUIRED" {
		t.Fatalf("empty title: %v", err)
	}
}

func TestCreateMakesTheFile(t *testing.T) {
	root, s := project(t, "")
	b, _ := s.Board(root, "")
	if b.Exists || len(b.Tasks) != 0 {
		t.Fatalf("empty board = %+v", b)
	}
	if _, err := s.Update(root, "", "1", Patch{Status: ptr("done")}); code(err) != "TASKS_NOT_FOUND" {
		t.Fatalf("update without file: %v", err)
	}
	b, id, err := s.Create(root, "", NewTask{Title: "Primo"})
	if err != nil || id != "1" || !b.Exists || b.Tag != "master" {
		t.Fatalf("create: %v %q %+v", err, id, b)
	}
	if f := readTasks(t, root); !strings.HasPrefix(f, "{\n  \"master\": {\n    \"tasks\": [") {
		t.Fatalf("new file:\n%s", f)
	}
	// Without .taskmaster the project is not set up.
	bare := t.TempDir()
	if _, _, err := s.Create(bare, "", NewTask{Title: "x"}); code(err) != "NOT_INITIALIZED" {
		t.Fatalf("not initialized: %v", err)
	}
}

func link(t *testing.T, target, at string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		if err := exec.Command("cmd", "/c", "mklink", "/J", at, target).Run(); err != nil {
			t.Skip("mklink /J:", err)
		}
		return
	}
	if err := os.Symlink(target, at); err != nil {
		t.Skip("symlink:", err)
	}
}

func TestTaskmasterFolderLeadingOutsideIsRefused(t *testing.T) {
	outside := t.TempDir()
	os.MkdirAll(filepath.Join(outside, "tasks"), 0o755)
	os.WriteFile(filepath.Join(outside, "tasks", "tasks.json"), []byte(tagged), 0o644)
	os.MkdirAll(filepath.Join(outside, "docs"), 0o755)
	os.WriteFile(filepath.Join(outside, "docs", "prd.txt"), []byte("secret"), 0o644)
	root := t.TempDir()
	link(t, outside, filepath.Join(root, ".taskmaster"))
	s := New(context.Background(), t.TempDir())
	if _, err := s.Board(root, ""); code(err) != "PATH_INVALID" {
		t.Fatalf("board: %v", err)
	}
	if _, err := s.Update(root, "", "3", Patch{Status: ptr("done")}); code(err) != "PATH_INVALID" {
		t.Fatalf("update: %v", err)
	}
	if _, err := s.ReadPRD(root, "prd.txt"); code(err) != "PATH_INVALID" {
		t.Fatalf("read prd: %v", err)
	}
	if _, err := s.WritePRD(root, "prd.txt", "x"); code(err) != "PATH_INVALID" {
		t.Fatalf("write prd: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(outside, "tasks", "tasks.json")); string(b) != tagged {
		t.Fatal("the file outside the project changed")
	}
}

func TestPRDNames(t *testing.T) {
	root, s := project(t, "")
	for _, bad := range []string{"", "../prd.txt", "a/b.md", "a\\b.md", "prd.exe", "con.txt", "NUL.md", "com1.txt", ".hidden.md", "a..b.md", "prd.txt ", "prd.txt:stream"} {
		if _, err := s.WritePRD(root, bad, "x"); code(err) != "PRD_NAME_INVALID" {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if _, err := s.WritePRD(root, "prd.txt", strings.Repeat("x", maxPRD+1)); code(err) != "TOO_LARGE" {
		t.Fatalf("large: %v", err)
	}
	if _, err := s.WritePRD(root, "My PRD_v2.md", "# PRD\n"); err != nil {
		t.Fatal(err)
	}
	if text, err := s.ReadPRD(root, "My PRD_v2.md"); err != nil || text != "# PRD\n" {
		t.Fatalf("read: %q %v", text, err)
	}
	if _, err := s.ReadPRD(root, "missing.md"); code(err) != "PRD_NOT_FOUND" {
		t.Fatalf("missing: %v", err)
	}
	st, _ := s.Status(root, false)
	if len(st.PRDs) != 1 || st.PRDs[0].Name != "My PRD_v2.md" {
		t.Fatalf("prds = %+v", st.PRDs)
	}
	bare := t.TempDir()
	if _, err := s.WritePRD(bare, "prd.txt", "x"); code(err) != "NOT_INITIALIZED" {
		t.Fatalf("not initialized: %v", err)
	}
}

// TestMain lets the test binary act as task-master behind a shim (GODCLI_TM_FAKE names its log).
func TestMain(m *testing.M) {
	if log := os.Getenv("GODCLI_TM_FAKE"); log != "" {
		cwd, _ := os.Getwd()
		home, _ := os.UserHomeDir()
		b, _ := json.Marshal(map[string]any{"args": os.Args[1:], "cwd": cwd, "home": home})
		os.WriteFile(log, b, 0o644)
		if len(os.Args) > 1 && os.Args[1] == "init" {
			os.Mkdir(".taskmaster", 0o755)
		}
		if len(os.Args) > 1 && os.Args[1] == "slow" {
			time.Sleep(2 * time.Second)
		}
		os.Stdout.WriteString("\x1b[32mok\x1b[0m\r\n")
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type fakeRun struct {
	Args []string `json:"args"`
	Cwd  string   `json:"cwd"`
	Home string   `json:"home"`
}

// fakeCLI is a task-master installed as npm does it: a shim that passes its arguments on.
func fakeCLI(t *testing.T) (string, func() fakeRun) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "npm global")
	os.MkdirAll(dir, 0o755)
	log := filepath.Join(dir, "log.json")
	t.Setenv("GODCLI_TM_FAKE", log)
	bin := filepath.Join(dir, "task-master")
	script := "#!/bin/sh\nexec \"" + exe + "\" \"$@\"\n"
	if runtime.GOOS == "windows" {
		bin += ".cmd"
		script = "@ECHO off\r\nSETLOCAL\r\n\"" + exe + "\" %*\r\n"
	}
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, func() fakeRun {
		var r fakeRun
		b, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		json.Unmarshal(b, &r)
		os.Remove(log)
		return r
	}
}

func wait(t *testing.T, s *Service, root string) Job {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if j, ok := s.Job(root); ok && j.State != JobRunning {
			return j
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the job did not end")
	return Job{}
}

func TestInitAndParseRunTheInstalledCLI(t *testing.T) {
	bin, last := fakeCLI(t)
	root := filepath.Join(t.TempDir(), "my project & co")
	os.MkdirAll(root, 0o755)
	s := New(context.Background(), t.TempDir())
	s.lookPath = func(string) (string, error) { return bin, nil }

	if _, err := s.ParsePRD(root, ParseOptions{Name: "prd.txt"}); code(err) != "NOT_INITIALIZED" {
		t.Fatalf("parse before init: %v", err)
	}
	if _, err := s.Init(root); err != nil {
		t.Fatal(err)
	}
	j := wait(t, s, root)
	if j.State != JobDone || !strings.Contains(j.Output, "ok") || strings.ContainsAny(j.Output, "\x1b\r") {
		t.Fatalf("init job = %+v", j)
	}
	r := last()
	if strings.Join(r.Args, " ") != "init --yes --skip-install --no-aliases --no-git" || !strings.EqualFold(r.Cwd, root) {
		t.Fatalf("init ran as %+v", r)
	}
	// init has a home of its own: the user's shell files stay as they are.
	if real, _ := os.UserHomeDir(); strings.EqualFold(r.Home, real) || r.Home == "" {
		t.Fatalf("init ran with home %q", r.Home)
	}
	if _, err := os.Stat(r.Home); !os.IsNotExist(err) {
		t.Fatalf("init's home was left behind: %v", err)
	}
	if _, err := s.Init(root); code(err) != "ALREADY_INITIALIZED" {
		t.Fatalf("second init: %v", err)
	}

	if _, err := s.ParsePRD(root, ParseOptions{Name: "prd.txt"}); code(err) != "PRD_NOT_FOUND" {
		t.Fatalf("missing prd: %v", err)
	}
	if _, err := s.WritePRD(root, "prd 1.txt", "Build a todo app"); err != nil {
		t.Fatal(err)
	}
	for _, o := range []ParseOptions{{Name: "prd 1.txt", NumTasks: -1}, {Name: "prd 1.txt", NumTasks: 201}, {Name: "prd 1.txt", Mode: "wipe"}, {Name: "prd 1.txt", Tag: "a b"}, {Name: "../prd 1.txt"}} {
		if _, err := s.ParsePRD(root, o); err == nil {
			t.Errorf("%+v accepted", o)
		}
	}
	if _, err := s.ParsePRD(root, ParseOptions{Name: "prd 1.txt", NumTasks: 12, Research: true, Tag: "master"}); err != nil {
		t.Fatal(err)
	}
	if j := wait(t, s, root); j.State != JobDone || j.Kind != "parse-prd" {
		t.Fatalf("parse job = %+v", j)
	}
	prd := filepath.Join(root, ".taskmaster", "docs", "prd 1.txt")
	r = last()
	if len(r.Args) != 8 || r.Args[0] != "parse-prd" || r.Args[1] != "--input" || !strings.EqualFold(r.Args[2], prd) || strings.Join(r.Args[3:], " ") != "--num-tasks 12 --research --tag master" {
		t.Fatalf("parse ran as %q", r.Args)
	}
	// With tasks in the list the user chooses: append or replace.
	s.Create(root, "", NewTask{Title: "x"})
	if _, err := s.ParsePRD(root, ParseOptions{Name: "prd 1.txt"}); code(err) != "TASKS_EXIST" {
		t.Fatalf("tasks exist: %v", err)
	}
	if _, err := s.ParsePRD(root, ParseOptions{Name: "prd 1.txt", Mode: "replace"}); err != nil {
		t.Fatal(err)
	}
	wait(t, s, root)
	if r = last(); r.Args[len(r.Args)-1] != "--force" {
		t.Fatalf("replace ran as %q", r.Args)
	}
}

func TestOneRunPerProject(t *testing.T) {
	bin, _ := fakeCLI(t)
	root := t.TempDir()
	s := New(context.Background(), t.TempDir())
	s.lookPath = func(string) (string, error) { return bin, nil }
	if _, err := s.start(root, "slow", []string{"slow"}, time.Minute, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Init(root); code(err) != "JOB_RUNNING" {
		t.Fatalf("second run: %v", err)
	}
	wait(t, s, root)
}

func TestNotInstalled(t *testing.T) {
	root := t.TempDir()
	s := New(context.Background(), t.TempDir())
	s.lookPath = func(string) (string, error) { return "", errors.New("not found") }
	if _, err := s.Init(root); code(err) != "NOT_INSTALLED" {
		t.Fatalf("init: %v", err)
	}
	st, err := s.Status(root, true)
	if err != nil || st.Installed || st.Initialized || st.InstallCommand != InstallCommand {
		t.Fatalf("status = %+v %v", st, err)
	}
}

func TestTimeoutEndsTheRun(t *testing.T) {
	bin, _ := fakeCLI(t)
	root := t.TempDir()
	s := New(context.Background(), t.TempDir())
	s.lookPath = func(string) (string, error) { return bin, nil }
	if _, err := s.start(root, "slow", []string{"slow"}, 300*time.Millisecond, false); err != nil {
		t.Fatal(err)
	}
	if j := wait(t, s, root); j.State != JobFailed || !strings.Contains(j.Output, "timed out") {
		t.Fatalf("job = %+v", j)
	}
}
