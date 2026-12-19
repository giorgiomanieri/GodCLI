package plugins

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

var userinfoRe = regexp.MustCompile(`://[^/@\s]*@`)

// git runs git with arguments (never a shell), no prompts, only the allowed
// transport and a timeout. Its error carries the last line git printed, with
// any credentials in URLs removed.
func (s *Service) git(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, s.gitTimeout)
	defer cancel()
	full := append([]string{"-c", "core.symlinks=false", "-c", "core.hooksPath=" + os.DevNull, "-c", "protocol.file.allow=" + s.fileProtocol()}, args...)
	cmd := exec.CommandContext(ctx, s.gitBin, full...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never", "GIT_ALLOW_PROTOCOL="+s.gitProtocol, "GIT_ASKPASS=", "SSH_ASKPASS=")
	hideWindow(cmd)
	cmd.Cancel = func() error { killTree(cmd.Process); return nil }
	cmd.WaitDelay = 5 * time.Second
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	text := strings.TrimSpace(out.String())
	if err != nil {
		if ctx.Err() != nil {
			return "", errf(504, "GIT_TIMEOUT", "git %s did not finish in %s", args[0], s.gitTimeout)
		}
		last := text
		if i := strings.LastIndex(last, "\n"); i >= 0 {
			last = last[i+1:]
		}
		last = userinfoRe.ReplaceAllString(last, "://")
		if len(last) > 300 {
			last = last[:300]
		}
		if last == "" {
			last = err.Error()
		}
		return "", errf(422, "GIT_FAILED", "git %s failed: %s", args[0], last)
	}
	return text, nil
}

func (s *Service) fileProtocol() string {
	if strings.Contains(","+s.gitProtocol+",", ",file,") {
		return "always"
	}
	return "never"
}

// head is the commit the plugin's folder is at ("" when unknown).
func (s *Service) head(ctx context.Context, name string) string {
	s.mu.Lock()
	h, ok := s.heads[name]
	s.mu.Unlock()
	if ok {
		return h
	}
	h, err := s.git(ctx, s.pluginDir(name), "rev-parse", "HEAD")
	if err != nil {
		h = ""
	}
	s.mu.Lock()
	s.heads[name] = h
	s.mu.Unlock()
	return h
}
