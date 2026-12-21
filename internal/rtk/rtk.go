// Package rtk brings rtk (github.com/rtk-ai/rtk, open-source edition, Apache-2.0) to GodCLI's
// Claude sessions: when the user turns it on, GodCLI downloads a pinned, checksummed release into
// its data folder, and a PreToolUse hook ("godcli rtk-hook") lets rtk rewrite Bash commands into
// their short-output form ("go test" -> "rtk go test"). The rewritten command calls rtk by its
// full path, so nothing has to be added to the PATH of the terminals, and turning it off works
// at once, in sessions already open.
package rtk

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Subcommand starts the hook: godcli rtk-hook <data dir>.
const Subcommand = "rtk-hook"

// The pinned release.
const (
	Version = "1.4.0"
	zipURL  = "https://github.com/rtk-ai/rtk/releases/download/v1.4.0/rtk-oss-x86_64-pc-windows-msvc.zip"
	zipSHA  = "21b784caca5ade58b7db59ef91cd57d6ba453fe16f4416d47351526b0f65ae37"
)

// FlagFile, in GodCLI's data folder, turns it on while it exists.
const FlagFile = "rtk-on"

// Exe is where rtk is kept.
func Exe(dataDir string) string { return filepath.Join(dataDir, "tools", "rtk", "rtk.exe") }

// Enabled reports whether the user turned it on.
func Enabled(dataDir string) bool {
	_, err := os.Stat(filepath.Join(dataDir, FlagFile))
	return err == nil
}

// Installed reports whether rtk is there.
func Installed(dataDir string) bool {
	_, err := os.Stat(Exe(dataDir))
	return err == nil
}

// SetEnabled turns it on (downloading rtk first when missing) or off.
func SetEnabled(ctx context.Context, dataDir string, on bool) error {
	flag := filepath.Join(dataDir, FlagFile)
	if !on {
		if err := os.Remove(flag); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if !Installed(dataDir) {
		if err := Install(ctx, dataDir, zipURL, zipSHA); err != nil {
			return err
		}
	}
	return os.WriteFile(flag, []byte("on\n"), 0o600)
}

// Install downloads the release, checks its checksum and keeps rtk.exe.
func Install(ctx context.Context, dataDir, url, sum string) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("rtk download: HTTP %d", res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return err
	}
	h := sha256.Sum256(data)
	if hex.EncodeToString(h[:]) != sum {
		return errors.New("rtk download: checksum does not match")
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	for _, f := range zr.File {
		if !strings.EqualFold(filepath.Base(f.Name), "rtk.exe") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		bin, err := io.ReadAll(io.LimitReader(rc, 128<<20))
		rc.Close()
		if err != nil {
			return err
		}
		dst := Exe(dataDir)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		tmp := dst + ".part"
		if err := os.WriteFile(tmp, bin, 0o755); err != nil {
			return err
		}
		return os.Rename(tmp, dst)
	}
	return errors.New("rtk download: rtk.exe not in the archive")
}

// Gain is rtk's own count of what it saved.
type Gain struct {
	Commands int     `json:"total_commands"`
	Input    int     `json:"total_input"`
	Saved    int     `json:"total_saved"`
	Percent  float64 `json:"avg_savings_pct"`
}

// ReadGain asks rtk for its totals.
func ReadGain(ctx context.Context, dataDir string) (Gain, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, Exe(dataDir), "gain", "--format", "json")
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return Gain{}, err
	}
	var g struct {
		Summary Gain `json:"summary"`
	}
	if err := json.Unmarshal(out, &g); err != nil {
		return Gain{}, err
	}
	return g.Summary, nil
}

// rtkWord finds rtk where the rewritten command calls it: at the start or after && || ; | (.
var rtkWord = regexp.MustCompile(`(^|&&|\|\||;|\||\()(\s*)rtk(\s)`)

// WithPath makes a rewritten command call rtk by its full path.
func WithPath(command, exe string) string {
	p := `"` + filepath.ToSlash(exe) + `"`
	return rtkWord.ReplaceAllStringFunc(command, func(m string) string {
		s := rtkWord.FindStringSubmatch(m)
		return s[1] + s[2] + p + s[3]
	})
}

// Hook answers Claude Code's PreToolUse for a Bash command, or prints nothing.
func Hook(stdin io.Reader, stdout io.Writer, dataDir string) {
	if dataDir == "" || !Enabled(dataDir) || !Installed(dataDir) {
		return
	}
	raw, err := io.ReadAll(io.LimitReader(stdin, 8<<20))
	if err != nil {
		return
	}
	var in struct {
		Tool  string         `json:"tool_name"`
		Input map[string]any `json:"tool_input"`
	}
	if json.Unmarshal(raw, &in) != nil || in.Tool != "Bash" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, Exe(dataDir), "hook", "claude")
	hideWindow(cmd)
	cmd.Stdin = bytes.NewReader(raw)
	out, err := cmd.Output()
	if err != nil || len(bytes.TrimSpace(out)) == 0 {
		// A command that already calls rtk (rtk recall, rtk gain) is not rewritten by rtk:
		// it still needs rtk's full path.
		orig, _ := in.Input["command"].(string)
		if c := WithPath(orig, Exe(dataDir)); c != orig {
			ui := map[string]any{}
			for k, v := range in.Input {
				ui[k] = v
			}
			ui["command"] = c
			b, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "PreToolUse", "updatedInput": ui}})
			stdout.Write(b)
		}
		return
	}
	var ans map[string]any
	if json.Unmarshal(out, &ans) != nil {
		return
	}
	hs, _ := ans["hookSpecificOutput"].(map[string]any)
	ui, _ := hs["updatedInput"].(map[string]any)
	c, _ := ui["command"].(string)
	if c == "" {
		return
	}
	// Only a rewrite: rtk never approves a command for the user.
	delete(hs, "permissionDecision")
	ui["command"] = WithPath(c, Exe(dataDir))
	b, _ := json.Marshal(ans)
	stdout.Write(b)
}

// HookMain is the entry point of "godcli rtk-hook <data dir>".
func HookMain() {
	dir := ""
	if len(os.Args) > 2 {
		dir = os.Args[2]
	}
	Hook(os.Stdin, os.Stdout, dir)
}
