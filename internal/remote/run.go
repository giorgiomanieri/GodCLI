// Package remote makes GodCLI reachable from the user's phone through a
// Cloudflare tunnel of their own domain.
package remote

import (
	"bytes"
	"context"
	"os/exec"
	"regexp"
	"sync"
	"time"
)

// result is what a command printed and how it ended (-1 while it still runs).
type result struct {
	exitCode int
	output   string
	url      string
}

// lockedBuffer collects a command's output while it runs.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	on  func(string)
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	b.buf.Write(p)
	s := b.buf.String()
	b.mu.Unlock()
	if b.on != nil {
		b.on(s)
	}
	return len(p), nil
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// runCommand runs a command with its output collected. With until, it returns
// as soon as the output matches (a page the person must open); the command
// goes on until it ends or its timeout.
func runCommand(name string, args []string, env []string, timeout time.Duration, until *regexp.Regexp) (result, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	cmd := exec.CommandContext(ctx, name, args...)
	hideWindow(cmd)
	if env != nil {
		cmd.Env = env
	}
	found := make(chan string, 1)
	out := &lockedBuffer{}
	if until != nil {
		var once sync.Once
		out.on = func(s string) {
			if m := until.FindString(s); m != "" {
				once.Do(func() { found <- m })
			}
		}
	}
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		cancel()
		return result{}, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait(); cancel() }()
	select {
	case u := <-found:
		return result{exitCode: -1, output: out.String(), url: u}, nil
	case err := <-done:
		code := 0
		if err != nil {
			code = 1
			if ee, ok := err.(*exec.ExitError); ok {
				code = ee.ExitCode()
			}
		}
		if until != nil {
			select {
			case u := <-found:
				return result{exitCode: code, output: out.String(), url: u}, nil
			default:
			}
		}
		return result{exitCode: code, output: out.String()}, nil
	}
}
