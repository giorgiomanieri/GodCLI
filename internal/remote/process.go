package remote

import (
	"bufio"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	firstRestart = time.Second
	lastRestart  = time.Minute
)

var (
	connIndex  = regexp.MustCompile(`connIndex=(\d+)`)
	connLost   = regexp.MustCompile(`Unregistered tunnel connection|Retrying connection|Serve tunnel error|Connection terminated`)
	errorLevel = regexp.MustCompile(`(?:^|\s)ERR\s`)
)

// process keeps one cloudflared running until it is stopped, restarting it
// with a growing pause when it ends by itself.
type process struct {
	mu          sync.Mutex
	cmd         *exec.Cmd
	wanted      bool
	turn        int
	restart     time.Duration
	lastError   string
	connections map[string]bool
	timer       *time.Timer
	// start is how a process is started; tests replace it.
	start func(name string, args, env []string) (*exec.Cmd, io.Reader, error)
}

func newProcess() *process {
	return &process{connections: map[string]bool{}, restart: firstRestart, start: startCloudflared}
}

func startCloudflared(name string, args, env []string) (*exec.Cmd, io.Reader, error) {
	cmd := exec.Command(name, args...)
	hideWindow(cmd)
	cmd.Env = env
	r, w := io.Pipe()
	cmd.Stdout, cmd.Stderr = w, w
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	endWithUs(cmd)
	go func() { _ = cmd.Wait(); _ = w.Close() }()
	return cmd, r, nil
}

func (p *process) readLine(line string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if m := connIndex.FindStringSubmatch(line); m != nil {
		if strings.Contains(line, "Registered tunnel connection") {
			p.connections[m[1]] = true
			p.restart = firstRestart
			p.lastError = ""
		} else if connLost.MatchString(line) {
			delete(p.connections, m[1])
		}
	}
	if len(p.connections) == 0 && errorLevel.MatchString(line) {
		s := line[errorLevel.FindStringIndex(line)[1]:]
		if len(s) > 300 {
			s = s[:300]
		}
		p.lastError = strings.TrimSpace(s)
	}
}

// Start (re)starts cloudflared with args.
func (p *process) Start(name string, args, env []string) {
	p.Stop()
	p.mu.Lock()
	p.wanted = true
	p.turn++
	turn := p.turn
	p.mu.Unlock()
	p.launch(turn, name, args, env)
}

func (p *process) launch(turn int, name string, args, env []string) {
	cmd, out, err := p.start(name, args, env)
	p.mu.Lock()
	if turn != p.turn || !p.wanted {
		p.mu.Unlock()
		if cmd != nil && cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		return
	}
	if err != nil {
		p.lastError = err.Error()
		p.scheduleLocked(turn, name, args, env)
		p.mu.Unlock()
		return
	}
	p.cmd = cmd
	p.mu.Unlock()
	go func() {
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			p.readLine(sc.Text())
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.cmd != cmd {
			return
		}
		p.cmd = nil
		p.connections = map[string]bool{}
		if p.wanted && turn == p.turn {
			p.scheduleLocked(turn, name, args, env)
		}
	}()
}

func (p *process) scheduleLocked(turn int, name string, args, env []string) {
	wait := p.restart
	p.restart = min(p.restart*2, lastRestart)
	p.timer = time.AfterFunc(wait, func() { p.launch(turn, name, args, env) })
}

// Stop ends cloudflared and its restarts.
func (p *process) Stop() {
	p.mu.Lock()
	p.wanted = false
	p.turn++
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	cmd := p.cmd
	p.cmd = nil
	p.connections = map[string]bool{}
	p.restart = firstRestart
	p.lastError = ""
	p.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

// State is "stopped", "connecting" or "connected".
func (p *process) State() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case !p.wanted:
		return "stopped"
	case len(p.connections) > 0:
		return "connected"
	}
	return "connecting"
}

func (p *process) LastError() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastError
}
