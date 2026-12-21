package projshare

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// CopyError: the project could not be copied into the cloud folder.
type CopyError struct{ Err error }

func (e *CopyError) Error() string { return e.Err.Error() }
func (e *CopyError) Unwrap() error { return e.Err }

// ErrProjectRunning: an agent of the project kept working for longer than the copy waits.
var ErrProjectRunning = errors.New("an agent of the project is still working")

// busyIn: a session of the project is mid-turn.
func (s *Service) busyIn(ctx context.Context, project string) bool {
	if s.Busy == nil {
		return false
	}
	list, err := s.Cat.ProjectTranscripts(ctx, project)
	if err != nil {
		return false
	}
	for _, t := range list {
		if s.Busy(t.Provider, t.ID) {
			return true
		}
	}
	return false
}

// waitIdle waits until no agent of the project is writing (open sessions at rest are fine).
func (s *Service) waitIdle(ctx context.Context, project string) error {
	limit := s.BusyWait
	if limit == 0 {
		limit = 10 * time.Minute
	}
	deadline := time.Now().Add(limit)
	for s.busyIn(ctx, project) {
		if time.Now().After(deadline) {
			return ErrProjectRunning
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return nil
}

// CopyToCloud copies the project folder into the cloud folder root, beside the others, and moves
// GodCLI's project there: its sessions, Claude's memory, names and settings follow the copy, as
// when a folder is renamed. The original folder stays where it is, untouched. In a git repository
// what git ignores (builds, node_modules) is left out: it can be rebuilt, and the cloud would sync
// it on every computer. It answers the copy's path (the project's own when it is in root already).
func (s *Service) CopyToCloud(ctx context.Context, project, root string) (string, error) {
	return s.copyToCloud(ctx, project, root, false)
}

// copyToCloud is CopyToCloud; all copies every file, also what git ignores.
func (s *Service) copyToCloud(ctx context.Context, project, root string, all bool) (string, error) {
	project = cleanPath(project)
	if root == "" || inside(root, project) {
		return project, nil
	}
	// A drive or the home folder is not a project to copy (the original is never changed, so
	// other system folders may be copied).
	if home, _ := os.UserHomeDir(); filepath.Dir(project) == project || strings.EqualFold(project, home) {
		return "", ErrSystemFolder
	}
	if inside(project, root) {
		return "", errors.New("the cloud folder is inside the project")
	}
	if s.busyIn(ctx, project) {
		return "", ErrProjectRunning
	}
	files, err := projectFiles(ctx, project, all)
	if err != nil {
		return "", err
	}
	dest := freeFolder(filepath.Join(root, filepath.Base(project)))
	for _, rel := range files {
		if err := copyFile(filepath.Join(project, rel), filepath.Join(dest, rel)); err != nil {
			_ = os.RemoveAll(dest)
			return "", fmt.Errorf("copy %s: %w", rel, err)
		}
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return "", err
	}
	// What the project shared in its own folder goes again, from the sessions themselves.
	_, _ = s.DB.ExecContext(ctx, "DELETE FROM share_sessions WHERE "+underOrSame("project"), project, likePrefix(project))
	moveTranscripts(ctx, s.DB, project, dest)
	movePaths(ctx, s.DB, project, dest)
	return dest, nil
}

// freeFolder is p, or p (2), p (3)… when p is taken.
func freeFolder(p string) string {
	try := p
	for i := 2; ; i++ {
		if _, err := os.Lstat(try); errors.Is(err, fs.ErrNotExist) {
			return try
		}
		try = fmt.Sprintf("%s (%d)", p, i)
	}
}

// projectFiles lists the files to copy, relative to project: in a git repository its .git folder
// and the files git does not ignore, else every file. Links are left out.
func projectFiles(ctx context.Context, project string, all bool) ([]string, error) {
	var out []string
	walk := func(dir string, skip func(rel string, d fs.DirEntry) bool) error {
		return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(project, p)
			if skip != nil && skip(rel, d) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.Type().IsRegular() {
				out = append(out, rel)
			}
			return nil
		})
	}
	if info, err := os.Stat(filepath.Join(project, ".git")); err == nil && info.IsDir() && !all {
		cmd := exec.CommandContext(ctx, "git", "-C", project, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
		hideWindow(cmd)
		list, err := cmd.Output()
		if err == nil {
			if err := walk(filepath.Join(project, ".git"), nil); err != nil {
				return nil, err
			}
			for _, rel := range bytes.Split(list, []byte{0}) {
				if len(rel) == 0 {
					continue
				}
				r := filepath.FromSlash(string(rel))
				// A file deleted but still in the index, or a submodule's folder: nothing to copy.
				if info, err := os.Lstat(filepath.Join(project, r)); err == nil && info.Mode().IsRegular() {
					out = append(out, r)
				}
			}
			return out, nil
		}
	}
	err := walk(project, func(rel string, d fs.DirEntry) bool {
		return d.IsDir() && rel != "." && strings.EqualFold(rel, filepath.FromSlash(Dir))
	})
	return out, err
}

// copyFile copies a file, with its time and mode, making the folders it needs.
func copyFile(from, to string) error {
	info, err := os.Stat(from)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm()|0o200)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chtimes(to, info.ModTime(), info.ModTime())
}
