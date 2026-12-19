package taskmaster

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/procutil"
)

// lookPath finds the installed CLI. It is "task-master": "task-master-ai" is
// task-master's MCP server. Never npx, which would download it.
func lookPath(name string) (string, error) { return exec.LookPath(name) }

var versionText = regexp.MustCompile(`^v?[0-9][0-9A-Za-z.+-]{0,39}$`)

// cliVersion is "task-master --version", kept ten minutes.
func (s *Service) cliVersion(bin string, probe bool) string {
	s.verMu.Lock()
	defer s.verMu.Unlock()
	if s.verFor == bin && (!probe || s.now().Sub(s.verAt) < 10*time.Minute) {
		return s.ver
	}
	if !probe {
		return ""
	}
	ctx, cancel := context.WithTimeout(s.ctx, 15*time.Second)
	defer cancel()
	cmd := procutil.Command(ctx, bin, "--version")
	cmd.Env = cliEnv(nil)
	out, _ := cmd.Output()
	v := strings.TrimSpace(strings.SplitN(stripANSI(string(out)), "\n", 2)[0])
	if !versionText.MatchString(v) {
		v = ""
	}
	s.verFor, s.ver, s.verAt = bin, v, s.now()
	return v
}

// Job is one run of the CLI in a project (init or parse-prd).
type Job struct {
	ID        string     `json:"id"`
	Kind      string     `json:"kind"`
	State     string     `json:"state"`
	ExitCode  int        `json:"exitCode"`
	Output    string     `json:"output"`
	StartedAt time.Time  `json:"startedAt"`
	EndedAt   *time.Time `json:"endedAt,omitempty"`
	root      string
	mu        *sync.Mutex
	buf       *tailBuffer
}

// Job states.
const (
	JobRunning = "running"
	JobDone    = "done"
	JobFailed  = "failed"
)

// Job is the last run of the CLI in a project, if any.
func (s *Service) Job(root string) (Job, bool) {
	s.mu.Lock()
	j, ok := s.jobs[key(root)]
	s.mu.Unlock()
	if !ok {
		return Job{}, false
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	out := *j
	out.Output = j.buf.String()
	if j.EndedAt != nil {
		t := *j.EndedAt
		out.EndedAt = &t
	}
	return out, true
}

// tailBuffer keeps the last bytes written to it.
type tailBuffer struct {
	mu  sync.Mutex
	b   []byte
	cut bool
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > maxOutput {
		t.b = append([]byte(nil), t.b[len(t.b)-maxOutput:]...)
		t.cut = true
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := stripANSI(string(bytes.ToValidUTF8(t.b, []byte("?"))))
	if t.cut {
		s = "…\n" + s
	}
	return s
}

var ansi = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[@-Z\\-_]|\r`)

func stripANSI(s string) string { return ansi.ReplaceAllString(s, "") }

// cliEnv is GodCLI's environment without colours; home, when given, replaces the home folder.
func cliEnv(home map[string]string) []string {
	env := []string{}
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if _, replaced := home[strings.ToUpper(k)]; replaced {
			continue
		}
		switch strings.ToUpper(k) {
		case "FORCE_COLOR", "NO_COLOR":
			continue
		}
		env = append(env, kv)
	}
	for k, v := range home {
		env = append(env, k+"="+v)
	}
	return append(env, "NO_COLOR=1", "FORCE_COLOR=0")
}

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "j" + hex.EncodeToString(b)
}

// start runs the CLI in root in the background, one run per project.
func (s *Service) start(root, kind string, args []string, timeout time.Duration, home bool) (Job, error) {
	bin, err := s.lookPath("task-master")
	if err != nil {
		return Job{}, ErrNotInstalled
	}
	s.mu.Lock()
	if j, ok := s.jobs[key(root)]; ok {
		j.mu.Lock()
		running := j.State == JobRunning
		j.mu.Unlock()
		if running {
			s.mu.Unlock()
			return Job{}, ErrBusy
		}
	}
	j := &Job{ID: newID(), Kind: kind, State: JobRunning, StartedAt: s.now().UTC(), root: root, mu: &sync.Mutex{}, buf: &tailBuffer{}}
	s.jobs[key(root)] = j
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(s.ctx, timeout)
	var envHome map[string]string
	var tmpHome string
	if home {
		// init adds shell aliases to the user's rc files even with --yes: an
		// empty home of its own leaves the real ones as they are.
		if err := os.MkdirAll(s.scratch, 0o700); err == nil {
			if d, err := os.MkdirTemp(s.scratch, "tm-home-"); err == nil {
				tmpHome = d
				envHome = map[string]string{"HOME": d, "USERPROFILE": d}
			}
		}
	}
	cmd := procutil.Command(ctx, bin, args...)
	cmd.Dir = root
	cmd.Env = cliEnv(envHome)
	cmd.Stdout = j.buf
	cmd.Stderr = j.buf
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Start(); err != nil {
		cancel()
		if tmpHome != "" {
			os.RemoveAll(tmpHome)
		}
		s.finish(j, -1, err)
		return Job{}, &Error{500, "START_FAILED", "task-master could not start"}
	}
	go func() {
		err := cmd.Wait()
		timedOut := ctx.Err() == context.DeadlineExceeded
		cancel()
		if tmpHome != "" {
			os.RemoveAll(tmpHome)
		}
		code := 0
		if cmd.ProcessState != nil {
			code = cmd.ProcessState.ExitCode()
		}
		if timedOut {
			_, _ = j.buf.Write([]byte("\n[timed out after " + timeout.String() + "]\n"))
			if code == 0 {
				code = -1
			}
		}
		s.finish(j, code, err)
	}()
	out, _ := s.Job(root)
	return out, nil
}

func (s *Service) finish(j *Job, code int, err error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	now := s.now().UTC()
	j.EndedAt = &now
	j.ExitCode = code
	if err == nil && code == 0 {
		j.State = JobDone
	} else {
		j.State = JobFailed
	}
}

// Init runs "task-master init" in a project that does not have it yet.
func (s *Service) Init(root string) (Job, error) {
	if _, ok, err := s.initialized(root); err != nil {
		return Job{}, err
	} else if ok {
		return Job{}, ErrInitialized
	}
	return s.start(root, "init", []string{"init", "--yes", "--skip-install", "--no-aliases", "--no-git"}, 3*time.Minute, true)
}

// ParseOptions are the choices of "task-master parse-prd".
type ParseOptions struct {
	Name     string `json:"name"`
	NumTasks int    `json:"numTasks"`
	// Mode is "append" or "replace" when the list already has tasks.
	Mode     string `json:"mode"`
	Research bool   `json:"research"`
	Tag      string `json:"tag"`
}

// ParsePRD has task-master write tasks from a PRD of .taskmaster/docs.
func (s *Service) ParsePRD(root string, o ParseOptions) (Job, error) {
	if _, ok, err := s.initialized(root); err != nil {
		return Job{}, err
	} else if !ok {
		return Job{}, ErrNotInitialized
	}
	if o.NumTasks < 0 || o.NumTasks > 200 || (o.Mode != "" && o.Mode != "append" && o.Mode != "replace") {
		return Job{}, ErrOptionInvalid
	}
	if err := checkTag(o.Tag); err != nil {
		return Job{}, err
	}
	p, err := s.prdPath(root, o.Name)
	if err != nil {
		return Job{}, err
	}
	if fi, err := os.Stat(p); err != nil {
		return Job{}, ErrPRDNotFound
	} else if !fi.Mode().IsRegular() {
		return Job{}, ErrNotRegular
	}
	if o.Mode == "" {
		if b, err := s.Board(root, o.Tag); err == nil && len(b.Tasks) > 0 {
			return Job{}, ErrTasksExist
		}
	}
	args := []string{"parse-prd", "--input", filepath.Clean(p)}
	if o.NumTasks > 0 {
		args = append(args, "--num-tasks", strconv.Itoa(o.NumTasks))
	}
	switch o.Mode {
	case "append":
		args = append(args, "--append")
	case "replace":
		args = append(args, "--force")
	}
	if o.Research {
		args = append(args, "--research")
	}
	if o.Tag != "" {
		args = append(args, "--tag", o.Tag)
	}
	return s.start(root, "parse-prd", args, 15*time.Minute, false)
}
