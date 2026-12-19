package extras

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/giorgiomanieri/godcli/internal/transcript"
)

// ErrNoSession is returned for a session GodCLI does not know.
var ErrNoSession = errors.New("session not found")

var sessionIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// ValidSession reports whether provider and id can name a session.
func ValidSession(provider, id string) bool {
	return (provider == "claude" || provider == "codex") && sessionIDRe.MatchString(id) && !strings.Contains(id, "..")
}

// Transcripts reads what the block needs of the conversations.
type Transcripts interface {
	Path(ctx context.Context, provider, sessionID string) string
	Tail(path, provider, sessionID string, limit int) (transcript.Page, error)
}

// Sessions looks sessions up in the catalog's table.
type Sessions struct {
	DB *sql.DB
	// Transcripts reads the messages (the catalog); nil: no replies.
	Transcripts Transcripts
}

// Cwd returns the folder a session runs in.
func (s *Sessions) Cwd(ctx context.Context, provider, id string) (string, error) {
	if !ValidSession(provider, id) {
		return "", ErrNoSession
	}
	var cwd string
	err := s.DB.QueryRowContext(ctx, `SELECT cwd FROM transcripts WHERE provider = ? AND session_id = ? AND subagent = 0
		ORDER BY last_ts DESC LIMIT 1`, provider, id).Scan(&cwd)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNoSession
	}
	return cwd, err
}

// Folder returns a session's folder when it is a local folder that exists.
func (s *Sessions) Folder(ctx context.Context, provider, id string) (string, error) {
	cwd, err := s.Cwd(ctx, provider, id)
	if err != nil {
		return "", err
	}
	if err := LocalDir(cwd); err != nil {
		return "", err
	}
	return cwd, nil
}

// LocalDir checks that a path is an absolute folder on this computer (no network share).
func LocalDir(p string) error {
	if p == "" || !filepath.IsAbs(p) || strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//") || strings.ContainsRune(p, 0) {
		return errors.New("the project folder is not a local folder")
	}
	info, err := os.Stat(p)
	if err != nil || !info.IsDir() {
		return errors.New("the project folder does not exist")
	}
	return nil
}

// Line is one message of a conversation, as text.
type Line struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

// Recent returns the last text messages of a session, oldest first, each cut
// at perMessage characters, at most total characters in all.
func (s *Sessions) Recent(ctx context.Context, provider, id string, limit, perMessage, total int) []Line {
	if s.Transcripts == nil || !ValidSession(provider, id) {
		return nil
	}
	path := s.Transcripts.Path(ctx, provider, id)
	if path == "" {
		return nil
	}
	page, err := s.Transcripts.Tail(path, provider, id, limit*3)
	if err != nil {
		return nil
	}
	var out []Line
	used := 0
	for i := len(page.Messages) - 1; i >= 0 && len(out) < limit; i-- {
		m := page.Messages[i]
		if m.Kind != transcript.KindText || (m.Role != "user" && m.Role != "assistant") || m.IsCompactSummary {
			continue
		}
		t := Cut(strings.TrimSpace(m.Content), perMessage)
		if t == "" {
			continue
		}
		if used+len(t) > total {
			break
		}
		used += len(t)
		out = append(out, Line{Role: m.Role, Text: t})
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// LastReply is the agent's newest answer in a session.
func (s *Sessions) LastReply(ctx context.Context, provider, id string) string {
	lines := s.Recent(ctx, provider, id, 6, 100000, 400000)
	for i := len(lines) - 1; i >= 0; i-- {
		if lines[i].Role == "assistant" {
			return lines[i].Text
		}
		if lines[i].Role == "user" {
			return ""
		}
	}
	return ""
}

// Cut shortens s to at most n characters, with "…" when it cuts.
func Cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}
