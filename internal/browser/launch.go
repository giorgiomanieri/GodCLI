package browser

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// InstallURL is where to get a browser when none is installed.
const InstallURL = "https://www.google.com/chrome/"

// ErrNoBrowser: neither Chrome nor Edge is installed.
var ErrNoBrowser = &Error{Status: 503, Code: "BROWSER_NOT_FOUND", Message: "Neither Google Chrome nor Microsoft Edge is installed: install one from " + InstallURL}

// Find is the installed Chrome, else Edge ("" and ErrNoBrowser when neither is there).
func Find() (string, error) {
	for _, p := range candidates() {
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
			return p, nil
		}
	}
	if runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "microsoft-edge", "microsoft-edge-stable"} {
			if p, err := exec.LookPath(name); err == nil && filepath.IsAbs(p) {
				return p, nil
			}
		}
	}
	return "", ErrNoBrowser
}

func candidates() []string {
	switch runtime.GOOS {
	case "windows":
		var out []string
		for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA"} {
			if dir := os.Getenv(env); dir != "" && filepath.IsAbs(dir) {
				out = append(out, filepath.Join(dir, "Google", "Chrome", "Application", "chrome.exe"))
			}
		}
		for _, env := range []string{"ProgramFiles(x86)", "ProgramFiles", "LOCALAPPDATA"} {
			if dir := os.Getenv(env); dir != "" && filepath.IsAbs(dir) {
				out = append(out, filepath.Join(dir, "Microsoft", "Edge", "Application", "msedge.exe"))
			}
		}
		return out
	case "darwin":
		return []string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge"}
	}
	return nil
}

// Viewport is the size of the pages, in CSS pixels.
const (
	viewportW = 1280
	viewportH = 800
)

// process is a running browser: its program, the job holding it and the DevTools connection.
// The person's own Chrome is not GodCLI's process: only conn is set.
type process struct {
	cmd    *exec.Cmd
	job    *job
	conn   *cdpConn
	exited chan struct{}
}

// startTimeout bounds the browser's start, until DevTools answers.
const startTimeout = 30 * time.Second

// launch starts exe on the profile folder dir, DevTools on a random loopback port.
func launch(ctx context.Context, exe, dir string, visible bool) (*process, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	portFile := filepath.Join(dir, "DevToolsActivePort")
	_ = os.Remove(portFile) // left by a browser that did not close cleanly
	args := []string{
		"--user-data-dir=" + dir,
		"--remote-debugging-port=0",
		"--remote-debugging-address=127.0.0.1",
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-default-apps",
		"--disable-sync",
		"--disable-extensions",
		"--disable-features=Translate,MediaRouter",
		"--mute-audio",
		"--password-store=basic",
		fmt.Sprintf("--window-size=%d,%d", viewportW, viewportH),
	}
	if !visible {
		args = append(args, "--headless=new", "--hide-scrollbars")
	}
	args = append(args, "about:blank")
	cmd := exec.Command(exe, args...)
	prepare(cmd, visible)
	if err := cmd.Start(); err != nil {
		return nil, &Error{Status: 502, Code: "BROWSER_START_FAILED", Message: "the browser did not start: " + err.Error()}
	}
	j, err := startInJob(cmd)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, &Error{Status: 502, Code: "BROWSER_START_FAILED", Message: "the browser could not be contained: " + err.Error()}
	}
	p := &process{cmd: cmd, job: j, exited: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(p.exited)
	}()
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	url, err := waitPort(ctx, portFile, p.exited)
	if err == nil {
		p.conn, err = dialCDP(ctx, url)
	}
	if err != nil {
		p.kill()
		return nil, &Error{Status: 502, Code: "BROWSER_START_FAILED", Message: "the browser did not open DevTools: " + err.Error()}
	}
	return p, nil
}

// waitPort reads the DevTools address the browser writes in its profile folder.
func waitPort(ctx context.Context, path string, exited <-chan struct{}) (string, error) {
	t := time.NewTicker(50 * time.Millisecond)
	defer t.Stop()
	for {
		if url, ok := readPortFile(path); ok {
			return url, nil
		}
		select {
		case <-ctx.Done():
			return "", errors.New("timed out")
		case <-exited:
			return "", errors.New("it closed (is the profile open in another browser?)")
		case <-t.C:
		}
	}
}

func readPortFile(path string) (string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	var lines []string
	for sc.Scan() && len(lines) < 2 {
		lines = append(lines, strings.TrimSpace(sc.Text()))
	}
	if len(lines) < 2 {
		return "", false
	}
	port, err := strconv.Atoi(lines[0])
	if err != nil || port <= 0 || port > 65535 || !strings.HasPrefix(lines[1], "/devtools/browser/") || strings.ContainsAny(lines[1], " ?#") {
		return "", false
	}
	return "ws://127.0.0.1:" + lines[0] + lines[1], true
}

// stop closes the browser: politely first (a profile keeps its cookies), then the job ends what is left.
func (p *process) stop() {
	if p.cmd == nil {
		p.conn.close() // the person's Chrome and its tabs stay open
		return
	}
	if p.conn != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = p.conn.call(ctx, "", "Browser.close", nil, nil)
		cancel()
	}
	select {
	case <-p.exited:
	case <-time.After(5 * time.Second):
	}
	p.kill()
}

func (p *process) kill() {
	if p.conn != nil {
		p.conn.close()
	}
	p.job.close()
	select {
	case <-p.exited:
	case <-time.After(5 * time.Second):
		_ = p.cmd.Process.Kill()
	}
}
