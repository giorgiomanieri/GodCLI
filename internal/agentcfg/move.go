package agentcfg

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// MoveSession moves a session's files from the account that holds them to the
// account named to, so that its next resume runs with that account's login.
// It returns the transcript's new path (the same one when nothing moved).
// The session's CLI must not be running: its files are being moved.
//
// Claude: projects/<folder>/<id>.jsonl, its projects/<folder>/<id>/ folder
// (subagents, tool results), file-history/<id>/ and todos/<id>-*.json.
// Codex: the rollout, at the same place under sessions/.
func (s *Service) MoveSession(ctx context.Context, provider, transcript, to string) (string, error) {
	if provider != "claude" && provider != "codex" {
		return "", errf(http.StatusBadRequest, "PROVIDER_INVALID", "unknown agent %q", provider)
	}
	if transcript == "" {
		return "", errf(http.StatusNotFound, "NOT_FOUND", "session not found")
	}
	var dest *Account
	for _, a := range s.Profiles(provider) {
		if a.Name == to {
			a := a
			dest = &a
		}
	}
	if dest == nil {
		return "", errf(http.StatusNotFound, "NOT_FOUND", "account not found")
	}
	from := s.ProfileOf(provider, transcript)
	if from.Name == dest.Name {
		return transcript, nil
	}
	sub := "projects"
	if provider == "codex" {
		sub = "sessions"
	}
	srcRoot := filepath.Join(from.Dir, sub)
	rel, err := filepath.Rel(srcRoot, filepath.Clean(transcript))
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return "", errf(http.StatusConflict, "SESSION_OUTSIDE_ACCOUNT", "the session's transcript is not in the folder of account %q", from.Name)
	}
	dstRoot := filepath.Join(dest.Dir, sub)
	target := filepath.Join(dstRoot, rel)
	if _, err := os.Lstat(target); err == nil {
		return "", errf(http.StatusConflict, "SESSION_EXISTS", "account %q already has this session", dest.Name)
	}

	type pair struct{ from, to string }
	moves := []pair{{transcript, target}}
	if provider == "claude" {
		id := strings.TrimSuffix(filepath.Base(transcript), filepath.Ext(transcript))
		moves = append(moves, pair{strings.TrimSuffix(transcript, filepath.Ext(transcript)), strings.TrimSuffix(target, filepath.Ext(target))})
		moves = append(moves, pair{filepath.Join(from.Dir, "file-history", id), filepath.Join(dest.Dir, "file-history", id)})
		if todos, _ := filepath.Glob(filepath.Join(from.Dir, "todos", id+"-*.json")); len(todos) > 0 {
			for _, p := range todos {
				moves = append(moves, pair{p, filepath.Join(dest.Dir, "todos", filepath.Base(p))})
			}
		}
	}
	// The transcript goes first: if it cannot move, nothing else does.
	for i, m := range moves {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if _, err := os.Lstat(m.from); err != nil {
			continue
		}
		if i > 0 {
			if _, err := os.Lstat(m.to); err == nil {
				continue // already there: kept as it is
			}
		}
		if err := movePath(m.from, m.to); err != nil {
			if i == 0 {
				return "", errf(http.StatusConflict, "SESSION_MOVE_FAILED", "the session could not be moved: %v", err)
			}
			// The conversation itself moved; a side folder left behind costs
			// only its extras (checkpoints, todos), not the session.
		}
	}
	if provider == "claude" {
		s.carryTrust(from, *dest, target)
	}
	return target, nil
}

// movePath renames from to to, creating to's folder; across volumes it copies
// then removes. A file still held by a closing process is retried for a while.
func movePath(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	var err error
	cross := false
	for i := 0; i < 20; i++ {
		if err = os.Rename(from, to); err == nil {
			return nil
		}
		var le *os.LinkError
		if errors.As(err, &le) && isCrossDevice(le.Err) {
			cross = true
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if !cross {
		return err
	}
	if err2 := copyAll(from, to); err2 != nil {
		_ = os.RemoveAll(to)
		return err
	}
	return os.RemoveAll(from)
}

func isCrossDevice(err error) bool {
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "cross-device") || strings.Contains(s, "different disk drive")
}

// copyAll copies a file or a folder, links skipped.
func copyAll(from, to string) error {
	return filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		out := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(out, 0o700)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		f, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		if _, err := io.Copy(f, in); err != nil {
			f.Close()
			return err
		}
		return f.Close()
	})
}
