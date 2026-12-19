// Package workspace reads and changes the files of a project, searches them and
// drives git there. Every path comes from the client relative to a project
// folder known to the catalog, and is confined to it: no "..", no drive or
// stream (":"), no UNC, no link that leads outside.
package workspace

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/gitcli"
	"github.com/giorgiomanieri/godcli/internal/safepath"
)

var (
	ErrRootNotAllowed = errors.New("this folder is not one of your projects")
	ErrBadPath        = errors.New("path outside the project or not allowed")
	ErrBadName        = errors.New("name not allowed")
	ErrNotFound       = errors.New("file or folder not found")
	ErrExists         = errors.New("a file or folder with that name already exists")
	ErrConflict       = errors.New("the file changed on disk")
	ErrTooLarge       = errors.New("too large")
	ErrIsDir          = errors.New("this is a folder")
	ErrNotDir         = errors.New("not a folder")
	ErrNoTrash        = errors.New("the Recycle Bin is not available here")
	ErrNotRepo        = errors.New("not a git repository")
	ErrBadRef         = errors.New("branch or commit name not allowed")
	ErrBadMessage     = errors.New("the commit message is empty or too long")
	ErrNoRemote       = errors.New("no remote to push to")
	ErrGitDir         = errors.New("the .git folder is changed only by git")
	ErrLocked         = errors.New("the file is in use by another program: close it and save again")
)

// Service is the workspace of every known project.
type Service struct {
	roots func(context.Context) ([]string, error)
	// Git runs git; Ripgrep is rg's path ("" to search in Go); Trash moves a
	// path to the Recycle Bin (nil: not available). Tests replace them.
	Git     *gitcli.Git
	Ripgrep string
	Trash   func(path string) error

	mu      sync.Mutex
	known   []string
	knownAt time.Time
}

// New builds the service; roots lists the project folders a client may use.
func New(roots func(context.Context) ([]string, error)) *Service {
	rg, _ := exec.LookPath("rg")
	return &Service{roots: roots, Git: gitcli.Find(), Ripgrep: rg, Trash: trashFunc()}
}

func (s *Service) knownRoots(ctx context.Context) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.known != nil && time.Since(s.knownAt) < 3*time.Second {
		return s.known, nil
	}
	list, err := s.roots(ctx)
	if err != nil {
		return nil, err
	}
	s.known, s.knownAt = list, time.Now()
	return list, nil
}

func isUNC(p string) bool {
	return strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//") || strings.HasPrefix(p, `\/`) || strings.HasPrefix(p, `/\`)
}

// Root is the real folder of a known project, from the path the client sent.
func (s *Service) Root(ctx context.Context, raw string) (string, error) {
	if raw == "" || isUNC(raw) || strings.ContainsRune(raw, 0) || !filepath.IsAbs(raw) {
		return "", ErrRootNotAllowed
	}
	want := filepath.Clean(raw)
	known, err := s.knownRoots(ctx)
	if err != nil {
		return "", err
	}
	for _, k := range known {
		if k == "" || isUNC(k) || !filepath.IsAbs(k) || !samePath(filepath.Clean(k), want) {
			continue
		}
		real, err := realPath(filepath.Clean(k))
		if err != nil || isUNC(real) {
			return "", ErrNotFound
		}
		if fi, err := os.Stat(real); err != nil || !fi.IsDir() {
			return "", ErrNotFound
		}
		return real, nil
	}
	return "", ErrRootNotAllowed
}

func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// within reports whether p is root or inside it.
func within(root, p string) bool {
	root, p = filepath.Clean(root), filepath.Clean(p)
	if samePath(root, p) {
		return true
	}
	prefix := root
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	return len(p) > len(prefix) && samePath(p[:len(prefix)], prefix)
}

var reserved = map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true, "CONIN$": true, "CONOUT$": true}

func init() {
	for _, d := range "123456789" {
		reserved["COM"+string(d)] = true
		reserved["LPT"+string(d)] = true
	}
}

// isDevice: a Windows device name ("NUL", "con.txt") that opens a device, not a file.
func isDevice(seg string) bool {
	base := strings.ToUpper(strings.TrimRight(seg, ". "))
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	return reserved[strings.TrimSpace(base)]
}

// cleanRel turns the client's relative path into "a/b/c" ("" for the root).
func cleanRel(rel string) (string, error) {
	if strings.ContainsRune(rel, 0) || len(rel) > 4096 {
		return "", ErrBadPath
	}
	rel = strings.ReplaceAll(rel, `\`, "/")
	if strings.HasPrefix(rel, "/") || strings.Contains(rel, ":") {
		return "", ErrBadPath
	}
	var parts []string
	for _, p := range strings.Split(rel, "/") {
		switch {
		case p == "" || p == ".":
			continue
		case p == "..", isDevice(p):
			return "", ErrBadPath
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, "/"), nil
}

// validName: a file or folder name that can be created on every system.
func validName(name string) error {
	if name == "" || name == "." || name == ".." || len(name) > 255 || isDevice(name) {
		return ErrBadName
	}
	if strings.HasSuffix(name, " ") || strings.HasSuffix(name, ".") {
		return ErrBadName
	}
	for _, r := range name {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return ErrBadName
		}
	}
	return nil
}

// resolve confines rel to root: it returns the absolute path and the clean
// relative one. The deepest part that exists, with links followed, must be
// inside root; what does not exist yet can only be created inside it.
func resolve(root, rel string) (string, string, error) {
	c, err := cleanRel(rel)
	if err != nil {
		return "", "", err
	}
	abs := root
	if c != "" {
		abs = filepath.Join(root, filepath.FromSlash(c))
	}
	if !within(root, abs) {
		return "", "", ErrBadPath
	}
	p := abs
	for {
		if _, err := os.Lstat(p); err == nil {
			break
		}
		parent := filepath.Dir(p)
		if parent == p || !within(root, parent) {
			return "", "", ErrBadPath
		}
		p = parent
	}
	real, err := realPath(p)
	if err != nil || !within(root, real) {
		return "", "", ErrBadPath
	}
	return abs, c, nil
}

// realPath is where a path really is, links and junctions followed.
func realPath(p string) (string, error) { return safepath.Real(p) }

// shortGit is the 8.3 short name Windows gives ".git" (GIT~1, GIT~2…).
var shortGit = regexp.MustCompile(`^git~[0-9]+$`)

// isGitName reports whether a name opens the repository folder ".git": in any
// case, with the trailing dots and spaces Windows drops, without the
// characters macOS ignores in names, or as its 8.3 short name.
func isGitName(seg string) bool {
	s := strings.Map(func(r rune) rune {
		switch {
		case r >= 0x200C && r <= 0x200F, r >= 0x202A && r <= 0x202E, r >= 0x206A && r <= 0x206F, r == 0xFEFF:
			return -1
		}
		return r
	}, seg)
	s = strings.ToLower(strings.TrimRight(s, ". "))
	return s == ".git" || shortGit.MatchString(s)
}

// inGitDir reports whether a relative path ("/" or "\" between names) has a ".git" segment.
func inGitDir(rel string) bool {
	for _, seg := range strings.FieldsFunc(rel, func(r rune) bool { return r == '/' || r == '\\' }) {
		if isGitName(seg) {
			return true
		}
	}
	return false
}

// resolveWrite is resolve for a path GodCLI changes (write, create, rename,
// upload, delete): nothing inside a ".git" folder, by its name or by where it
// really is (a link, a junction or a short name leading there). Hooks and the
// repository's config live there, and git would run what they say.
func resolveWrite(root, rel string) (string, string, error) {
	abs, c, err := resolve(root, rel)
	if err != nil {
		return "", "", err
	}
	if inGitDir(c) {
		return "", "", ErrGitDir
	}
	real, err := safepath.RealPrefix(abs)
	if err != nil {
		return "", "", ErrBadPath
	}
	if !within(root, real) || inGitDir(toSlash(root, real)) {
		return "", "", ErrGitDir
	}
	return abs, c, nil
}

// toSlash is a path relative to root, with "/".
func toSlash(root, abs string) string {
	r, err := filepath.Rel(root, abs)
	if err != nil || r == "." {
		return ""
	}
	return filepath.ToSlash(r)
}
