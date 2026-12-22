// Package buildcheck checks a project's build when a Claude session ends its turn, so the agent
// does not spend a step (and a reread of the whole conversation) running the build itself: a
// Stop hook ("godcli build-check <data dir>") runs go build and go vet, or tsc, in the session's
// folder when its files changed since the last good check, and when they fail it keeps the turn
// going with the errors. It is on unless the user turns it off.
//
// Measured on GodCLI with Sonnet (three edit tasks, with and without): about 19% less spent and
// about half the time, with the same results.
package buildcheck

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Subcommand starts the hook: godcli build-check <data dir>.
const Subcommand = "build-check"

// OffFile, in GodCLI's data folder, turns the check off while it exists.
const OffFile = "build-check-off"

// maxBlocks is how many times in a row one session is kept going for the same failing build:
// past it the turn ends, so a build the agent cannot fix never holds it forever.
const maxBlocks = 3

// Enabled reports whether the check is on.
func Enabled(dataDir string) bool {
	if dataDir == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(dataDir, OffFile))
	return errors.Is(err, os.ErrNotExist)
}

// SetEnabled turns it on or off.
func SetEnabled(dataDir string, on bool) error {
	p := filepath.Join(dataDir, OffFile)
	if !on {
		return os.WriteFile(p, []byte("off\n"), 0o600)
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Check is one command of a project's build check.
type Check struct {
	Label string   // what the agent is told runs, as it would type it
	Dir   string   // where it runs
	Args  []string // the program and its arguments
	Exts  []string // the files whose change makes it run again
}

// Detect is the check for a folder: Go (go.mod there) and TypeScript (tsconfig.json with the
// project's own TypeScript installed, there or in a folder just below, as GodCLI's web/).
func Detect(cwd string) []Check {
	if cwd == "" {
		return nil
	}
	var out []Check
	if isFile(filepath.Join(cwd, "go.mod")) {
		goExts := []string{".go", ".mod", ".sum"}
		out = append(out,
			Check{Label: "go build ./...", Dir: cwd, Args: []string{"go", "build", "./..."}, Exts: goExts},
			Check{Label: "go vet ./...", Dir: cwd, Args: []string{"go", "vet", "./..."}, Exts: goExts})
	}
	dirs := []string{cwd}
	if entries, err := os.ReadDir(cwd); err == nil {
		for _, e := range entries {
			if e.IsDir() && !strings.HasPrefix(e.Name(), ".") && e.Name() != "node_modules" {
				dirs = append(dirs, filepath.Join(cwd, e.Name()))
			}
		}
	}
	for _, d := range dirs {
		tsc := filepath.Join(d, "node_modules", "typescript", "bin", "tsc")
		if !isFile(filepath.Join(d, "tsconfig.json")) || !isFile(tsc) {
			continue
		}
		label := "tsc --noEmit"
		if d != cwd {
			label += " (in " + filepath.Base(d) + ")"
		}
		out = append(out, Check{Label: label, Dir: d, Args: []string{"node", tsc, "--noEmit"}, Exts: []string{".ts", ".tsx", ".mts", ".cts", ".json"}})
	}
	return out
}

// Labels are the commands of checks, for the agent's instructions.
func Labels(checks []Check) string {
	var l []string
	for _, c := range checks {
		l = append(l, c.Label)
	}
	return strings.Join(l, ", ")
}

// Rules is the instruction to add to a session's system prompt when the check is on for its
// folder ("" when it is off or the folder has nothing to check).
func Rules(dataDir, cwd string) string {
	if !Enabled(dataDir) {
		return ""
	}
	checks := Detect(cwd)
	if len(checks) == 0 {
		return ""
	}
	return "# Build check\nGodCLI checks this project's build for you: when you end your turn, " + Labels(checks) +
		" run on their own if files changed, and when they fail you are given the errors and the turn goes on. " +
		"So do not run these commands yourself just to check that the code builds; run only the tests you need."
}

func isFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

// hookInput is what Claude Code sends a Stop hook.
type hookInput struct {
	SessionID      string `json:"session_id"`
	Cwd            string `json:"cwd"`
	StopHookActive bool   `json:"stop_hook_active"`
}

// state is kept per folder in the data folder: the signature of the files at the last good
// check, and the failures in a row per session.
type state struct {
	OK     string         `json:"ok"`
	Blocks map[string]int `json:"blocks,omitempty"`
}

func statePath(dataDir, cwd string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(cwd))))
	return filepath.Join(dataDir, "build-check", hex.EncodeToString(sum[:8])+".json")
}

func loadState(p string) state {
	var s state
	if b, err := os.ReadFile(p); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	if s.Blocks == nil {
		s.Blocks = map[string]int{}
	}
	return s
}

func saveState(p string, s state) {
	if os.MkdirAll(filepath.Dir(p), 0o700) != nil {
		return
	}
	b, _ := json.Marshal(s)
	_ = os.WriteFile(p, b, 0o600)
}

// Signature fingerprints the files the checks look at: name, size and change time of each, the
// newest first (it changes when any is written, made or removed).
func Signature(checks []Check) string {
	h := sha256.New()
	for _, c := range checks {
		exts := map[string]bool{}
		for _, e := range c.Exts {
			exts[e] = true
		}
		var lines []string
		_ = filepath.WalkDir(c.Dir, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				n := d.Name()
				if p != c.Dir && (strings.HasPrefix(n, ".") || n == "node_modules" || n == "dist" || n == "vendor" || n == "bin" || n == "obj" || n == "build") {
					return filepath.SkipDir
				}
				return nil
			}
			if !exts[strings.ToLower(filepath.Ext(p))] {
				return nil
			}
			if info, err := d.Info(); err == nil {
				lines = append(lines, fmt.Sprintf("%s|%d|%d", p, info.Size(), info.ModTime().UnixNano()))
			}
			return nil
		})
		sort.Strings(lines)
		fmt.Fprintf(h, "%s\n%s\n", c.Label, strings.Join(lines, "\n"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Run runs the checks in order and returns the output of the first that fails ("" when all pass).
func Run(ctx context.Context, checks []Check) string {
	for _, c := range checks {
		cmd := exec.CommandContext(ctx, c.Args[0], c.Args[1:]...)
		cmd.Dir = c.Dir
		hide(cmd)
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		if err := cmd.Run(); err != nil {
			text := strings.TrimSpace(out.String())
			if text == "" {
				text = err.Error()
			}
			return c.Label + " failed:\n" + trim(text)
		}
	}
	return ""
}

// trim keeps the start of a long output: the first errors are the ones to fix.
func trim(s string) string {
	lines := strings.Split(s, "\n")
	if len(lines) > 60 {
		lines = append(lines[:60], fmt.Sprintf("... (%d more lines)", len(lines)-60))
	}
	s = strings.Join(lines, "\n")
	if len(s) > 6000 {
		s = s[:6000] + " ..."
	}
	return s
}

// Decide is the hook's work: what to print for a turn that ends ("" lets it end).
func Decide(ctx context.Context, dataDir string, in hookInput) string {
	if !Enabled(dataDir) || in.Cwd == "" {
		return ""
	}
	checks := Detect(in.Cwd)
	if len(checks) == 0 {
		return ""
	}
	sp := statePath(dataDir, in.Cwd)
	st := loadState(sp)
	sig := Signature(checks)
	if sig == st.OK {
		delete(st.Blocks, in.SessionID)
		saveState(sp, st)
		return ""
	}
	failed := Run(ctx, checks)
	if failed == "" {
		st.OK = Signature(checks)
		delete(st.Blocks, in.SessionID)
		saveState(sp, st)
		return ""
	}
	if !in.StopHookActive {
		st.Blocks[in.SessionID] = 0
	}
	if st.Blocks[in.SessionID] >= maxBlocks {
		delete(st.Blocks, in.SessionID)
		saveState(sp, st)
		return ""
	}
	st.Blocks[in.SessionID]++
	saveState(sp, st)
	b, _ := json.Marshal(map[string]string{"decision": "block", "reason": "GodCLI's build check found errors; fix them before you end the turn.\n" + failed})
	return string(b)
}

// HookMain is "godcli build-check <data dir>": it reads the Stop hook's input and prints the decision.
func HookMain() {
	if len(os.Args) < 3 {
		return
	}
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
	if err != nil {
		return
	}
	var in hookInput
	if json.Unmarshal(raw, &in) != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 280*time.Second)
	defer cancel()
	if out := Decide(ctx, os.Args[2], in); out != "" {
		fmt.Print(out)
	}
}
