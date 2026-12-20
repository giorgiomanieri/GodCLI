package catalog

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Claude Desktop keeps a record of each of its Claude Code sessions
// (claude-code-sessions/<account>/<org>/local_<id>.json): the folder it ran in,
// its title and the id of the CLI session whose transcript is in ~/.claude/projects.
// Each record is brought in once: its folder becomes a project, its title the
// session's when it has none. What the user changes afterwards stays.

type desktopRecord struct {
	CliSessionID string `json:"cliSessionId"`
	Cwd          string `json:"cwd"`
	Title        string `json:"title"`
}

const maxDesktopRecord = 4 << 20

// desktopSessionDirs are the claude-code-sessions folders of the Claude Desktop installations of this user.
func desktopSessionDirs() []string {
	home, _ := os.UserHomeDir()
	var globs []string
	switch runtime.GOOS {
	case "windows":
		local, roaming := os.Getenv("LOCALAPPDATA"), os.Getenv("APPDATA")
		if local != "" {
			globs = append(globs,
				filepath.Join(local, "Claude-Data", "*", "claude-code-sessions"),
				filepath.Join(local, "Packages", "Claude_*", "LocalCache", "Roaming", "Claude", "claude-code-sessions"))
		}
		if roaming != "" {
			globs = append(globs, filepath.Join(roaming, "Claude", "claude-code-sessions"))
		}
	case "darwin":
		globs = append(globs, filepath.Join(home, "Library", "Application Support", "Claude", "claude-code-sessions"))
	default:
		globs = append(globs, filepath.Join(home, ".config", "Claude", "claude-code-sessions"))
	}
	var out []string
	for _, g := range globs {
		m, _ := filepath.Glob(g)
		out = append(out, m...)
	}
	return out
}

func readDesktopRecords(dirs []string) []desktopRecord {
	var out []desktopRecord
	for _, d := range dirs {
		files, _ := filepath.Glob(filepath.Join(d, "*", "*", "local_*.json"))
		for _, f := range files {
			info, err := os.Stat(f)
			if err != nil || info.Size() > maxDesktopRecord {
				continue
			}
			b, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			var r desktopRecord
			if json.Unmarshal(b, &r) == nil {
				out = append(out, r)
			}
		}
	}
	return out
}

// desktopFolder is a folder worth a project: absolute, there, and not one of
// the scratch folders Claude Desktop makes for sessions without a project.
func desktopFolder(p string) bool {
	if p == "" || !filepath.IsAbs(p) {
		return false
	}
	low := strings.ToLower(filepath.ToSlash(p))
	if strings.Contains(low, "/scratch-workspaces/") || strings.Contains(low, "/claude-data/") {
		return false
	}
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

// ImportDesktop brings in the Claude Desktop records not seen yet.
func (c *Catalog) ImportDesktop(ctx context.Context) {
	c.importDesktop(ctx, readDesktopRecords(desktopSessionDirs()))
}

func (c *Catalog) importDesktop(ctx context.Context, recs []desktopRecord) (projects, titles int) {
	seen := func(key string) bool {
		var n int
		err := c.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM more_desktop_seen WHERE key = ?", key).Scan(&n)
		return err != nil || n > 0
	}
	mark := func(key string) {
		_, _ = c.db.ExecContext(ctx, "INSERT INTO more_desktop_seen (key, seen_at) VALUES (?, ?) ON CONFLICT DO NOTHING", key, time.Now().UnixMilli())
	}
	for _, r := range recs {
		if ctx.Err() != nil {
			return
		}
		if cwd := filepath.Clean(r.Cwd); desktopFolder(r.Cwd) && !seen("p:"+strings.ToLower(cwd)) {
			if _, err := c.AddProject(ctx, cwd); err == nil {
				projects++
			}
			mark("p:" + strings.ToLower(cwd))
		}
		title := strings.TrimSpace(r.Title)
		if r.CliSessionID == "" || title == "" || seen("t:"+r.CliSessionID) {
			continue
		}
		// Not indexed yet: tried again at the next scan.
		if _, err := c.session(ctx, "claude", r.CliSessionID); err != nil {
			continue
		}
		var own string
		_ = c.db.QueryRowContext(ctx, "SELECT title FROM session_prefs WHERE provider = 'claude' AND session_id = ?", r.CliSessionID).Scan(&own)
		if own == "" {
			if _, err := c.SetSession(ctx, "claude", r.CliSessionID, SessionPatch{Title: &title}); err == nil {
				titles++
			}
		}
		mark("t:" + r.CliSessionID)
	}
	if projects+titles > 0 {
		slog.Info("Claude Desktop sessions brought in", "projects", projects, "titles", titles)
	}
	return
}
