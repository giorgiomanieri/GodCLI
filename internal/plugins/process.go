package plugins

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Runner states, as the list shows them.
const (
	StateStarting = "starting"
	StateRunning  = "running"
	StateFailed   = "failed"
	StateStopped  = "stopped"
)

// maxRestarts is how many times a server that crashed is started again.
const maxRestarts = 3

// runner is one plugin's server and the loop that restarts it.
type runner struct {
	state string
	port  int
	err   string
	stop  chan struct{}
	done  chan struct{}
	once  sync.Once
}

// tail keeps the last bytes written to it.
type tail struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.max {
		t.buf = append([]byte(nil), t.buf[len(t.buf)-t.max:]...)
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.ToValidUTF8(string(t.buf), "")
}

// resolveProgram turns argv[0] into the program to start: a regular file
// inside the plugin folder, or a bare name found on PATH.
func resolveProgram(dir, argv0 string) (string, error) {
	rel, inPlugin, err := program(argv0)
	if err != nil {
		return "", err
	}
	if !inPlugin {
		p, err := exec.LookPath(rel)
		if err != nil {
			return "", errf(422, "PROGRAM_NOT_FOUND", "%s was not found on this computer", rel)
		}
		return p, nil
	}
	p, err := confine(dir, rel)
	if err != nil {
		return "", errf(422, "PROGRAM_NOT_FOUND", "%s is not in the plugin folder", rel)
	}
	if fi, err := os.Stat(p); err != nil || !fi.Mode().IsRegular() {
		return "", errf(422, "PROGRAM_NOT_FOUND", "%s is not in the plugin folder", rel)
	}
	return p, nil
}

// command prepares a plugin program: no shell, minimal environment, its
// folder as working directory, no window.
func (s *Service) command(name string, argv []string) (*exec.Cmd, error) {
	dir := s.pluginDir(name)
	prog, err := resolveProgram(dir, argv[0])
	if err != nil {
		return nil, err
	}
	home := filepath.Join(s.dataRoot, name)
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, errf(500, "IO_ERROR", "could not create the plugin's data folder")
	}
	cmd := exec.Command(prog, argv[1:]...)
	cmd.Dir = dir
	cmd.Env = pluginEnv(name, home, s.getenv)
	hideWindow(cmd)
	cmd.WaitDelay = 3 * time.Second
	return cmd, nil
}

// startLocked starts the server loop of a plugin unless it runs; s.mu is held.
func (s *Service) startLocked(name string, m Manifest) {
	if r, ok := s.runners[name]; ok {
		select {
		case <-r.done:
		default:
			return
		}
	}
	r := &runner{state: StateStarting, stop: make(chan struct{}), done: make(chan struct{})}
	s.runners[name] = r
	go s.supervise(r, name, m.Server.Command)
}

func (s *Service) set(r *runner, state, msg string, port int) {
	s.mu.Lock()
	r.state, r.err, r.port = state, msg, port
	s.mu.Unlock()
}

func (s *Service) supervise(r *runner, name string, argv []string) {
	defer close(r.done)
	for attempt := 0; ; attempt++ {
		err := s.runOnce(r, name, argv)
		select {
		case <-r.stop:
			s.set(r, StateStopped, "", 0)
			return
		default:
		}
		msg := "the server stopped"
		if err != nil {
			msg = err.Error()
		}
		if attempt >= maxRestarts {
			s.set(r, StateFailed, msg, 0)
			return
		}
		s.set(r, StateStarting, msg, 0)
		select {
		case <-r.stop:
			s.set(r, StateStopped, "", 0)
			return
		case <-time.After(s.backoff(attempt)):
		}
	}
}

type readyLine struct {
	Ready bool `json:"ready"`
	Port  int  `json:"port"`
}

// runOnce starts the server, waits for its ready line, then for its end.
func (s *Service) runOnce(r *runner, name string, argv []string) error {
	cmd, err := s.command(name, argv)
	if err != nil {
		return err
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		return err
	}
	logs := &tail{max: 2048}
	cmd.Stdout = pw
	cmd.Stderr = logs
	if err := cmd.Start(); err != nil {
		pr.Close()
		pw.Close()
		return fmt.Errorf("could not start the server: %w", err)
	}
	pw.Close()
	ready := make(chan int, 1)
	go func() {
		defer pr.Close()
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 0, 4096), 64<<10)
		sent := false
		for sc.Scan() {
			var l readyLine
			if !sent && json.Unmarshal(sc.Bytes(), &l) == nil && l.Ready && l.Port >= 1 && l.Port <= 65535 {
				ready <- l.Port
				sent = true
				continue
			}
			logs.Write(append(sc.Bytes(), '\n'))
		}
		_, _ = io.Copy(io.Discard, pr)
	}()
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	stopNow := func() error {
		killTree(cmd.Process)
		<-exited
		return nil
	}
	timer := time.NewTimer(s.readyTimeout)
	defer timer.Stop()
	select {
	case port := <-ready:
		s.set(r, StateRunning, "", port)
	case err := <-exited:
		return exitError("the server ended before it was ready", err, logs)
	case <-timer.C:
		killTree(cmd.Process)
		<-exited
		return fmt.Errorf("the server did not print {\"ready\":true,\"port\":N} within %s", s.readyTimeout)
	case <-r.stop:
		return stopNow()
	}
	select {
	case err := <-exited:
		return exitError("the server stopped", err, logs)
	case <-r.stop:
		return stopNow()
	}
}

func exitError(what string, err error, logs *tail) error {
	msg := what
	if err != nil {
		msg += " (" + err.Error() + ")"
	}
	if l := strings.TrimSpace(logs.String()); l != "" {
		if len(l) > 500 {
			l = l[len(l)-500:]
		}
		msg += ": " + l
	}
	return fmt.Errorf("%s", msg)
}

// stopRunner ends a plugin's server and its whole process tree, and waits for it.
func (s *Service) stopRunner(name string) {
	s.mu.Lock()
	r, ok := s.runners[name]
	delete(s.runners, name)
	s.mu.Unlock()
	if !ok {
		return
	}
	r.once.Do(func() { close(r.stop) })
	select {
	case <-r.done:
	case <-time.After(30 * time.Second):
	}
}

// StopAll ends every plugin server.
func (s *Service) StopAll() {
	s.mu.Lock()
	names := make([]string, 0, len(s.runners))
	for n := range s.runners {
		names = append(names, n)
	}
	s.mu.Unlock()
	var wg sync.WaitGroup
	for _, n := range names {
		wg.Add(1)
		go func() { defer wg.Done(); s.stopRunner(n) }()
	}
	wg.Wait()
}

// port is where a plugin's server listens on 127.0.0.1, 0 when it is not running.
func (s *Service) port(name string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, ok := s.runners[name]; ok && r.state == StateRunning {
		return r.port
	}
	return 0
}
