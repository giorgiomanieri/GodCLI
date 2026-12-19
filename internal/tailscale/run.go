package tailscale

import (
	"context"
	"os/exec"
	"regexp"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/procutil"
)

// Result is what a command printed and how it ended (-1 while it still runs).
type Result struct {
	ExitCode int
	Output   string
	// URL is the first match of until, when the call returned on it.
	URL string
}

// Runner runs bin with args (an array, never a shell line). With until, it
// returns as soon as the output matches; the command goes on until it ends or
// its timeout.
type Runner func(bin string, args []string, timeout time.Duration, until *regexp.Regexp) (Result, error)

const maxOutput = 64 << 10

type output struct {
	mu    sync.Mutex
	buf   []byte
	until *regexp.Regexp
	found chan string
	once  sync.Once
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	if room := maxOutput - len(o.buf); room > 0 {
		o.buf = append(o.buf, p[:min(len(p), room)]...)
	}
	s := string(o.buf)
	o.mu.Unlock()
	if o.until != nil {
		if m := o.until.FindString(s); m != "" {
			o.once.Do(func() { o.found <- m })
		}
	}
	return len(p), nil
}

func (o *output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return string(o.buf)
}

// RunCommand runs the real command: hidden window, whole tree ended on timeout.
func RunCommand(bin string, args []string, timeout time.Duration, until *regexp.Regexp) (Result, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	cmd := procutil.Command(ctx, bin, args...)
	out := &output{until: until, found: make(chan string, 1)}
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		cancel()
		return Result{}, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait(); cancel() }()
	select {
	case u := <-out.found:
		return Result{ExitCode: -1, Output: out.String(), URL: u}, nil
	case err := <-done:
		code := 0
		if err != nil {
			code = 1
			if ee, ok := err.(*exec.ExitError); ok {
				code = ee.ExitCode()
			}
		}
		select {
		case u := <-out.found:
			return Result{ExitCode: code, Output: out.String(), URL: u}, nil
		default:
		}
		return Result{ExitCode: code, Output: out.String()}, nil
	}
}
