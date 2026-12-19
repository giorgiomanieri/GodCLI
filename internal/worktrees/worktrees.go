// Package worktrees manages the git worktrees of a repository: list them with
// their state, create one in the sibling folder <repo>-worktrees/<branch>,
// merge one into the main checkout and remove one. git runs through gitcli
// (arguments in an array, never a shell); every path given by a caller must be
// a worktree git itself lists.
package worktrees

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"github.com/giorgiomanieri/godcli/internal/gitcli"
)

// Error is a refusal with an HTTP status, a stable code and, for a merge
// conflict, the conflicted paths.
type Error struct {
	Status  int
	Code    string
	Message string
	Files   []string
}

func (e *Error) Error() string { return e.Message }

func fail(status int, code, msg string) *Error {
	return &Error{Status: status, Code: code, Message: msg}
}

// AsError unwraps a refusal of this package.
func AsError(err error) (*Error, bool) {
	var e *Error
	ok := errors.As(err, &e)
	return e, ok
}

// Service runs git for the worktree operations.
type Service struct{ git *gitcli.Git }

// New uses the given git (gitcli.Find() in the program).
func New(git *gitcli.Git) *Service { return &Service{git: git} }

// entry is one block of "git worktree list --porcelain".
type entry struct {
	Path, Head, Branch         string
	Detached, Locked, Prunable bool
}

// Worktree is one worktree with its state.
type Worktree struct {
	Path         string `json:"path"`
	Branch       string `json:"branch"`
	Head         string `json:"head"`
	Main         bool   `json:"isMain"`
	Current      bool   `json:"isCurrent"`
	Locked       bool   `json:"isLocked"`
	Detached     bool   `json:"isDetached"`
	Prunable     bool   `json:"isPrunable"`
	Changed      int    `json:"changedFiles"`
	Ahead        int    `json:"ahead"`
	Behind       int    `json:"behind"`
	LastSubject  string `json:"lastCommitSubject"`
	LastDate     string `json:"lastCommitDate"`
	Project      bool   `json:"linkedProject"`
	ProjArchived bool   `json:"projectArchived"`
}

// Listing is a repository's worktrees, the main checkout first.
type Listing struct {
	Root       string     `json:"root"`
	BaseBranch string     `json:"baseBranch"`
	Branches   []string   `json:"branches"`
	Worktrees  []Worktree `json:"worktrees"`
}

var branchChars = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)

// ValidBranch reports whether name is a branch name this package accepts: a
// stricter subset of git's rules (no leading "-", no "..", no hidden or .lock
// components, only letters, digits, ".", "_", "/" and "-").
func ValidBranch(name string) bool {
	if name == "" || len(name) > 200 || !branchChars.MatchString(name) {
		return false
	}
	if strings.HasPrefix(name, "-") || strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") || strings.HasSuffix(name, ".") {
		return false
	}
	if strings.Contains(name, "..") || strings.Contains(name, "//") {
		return false
	}
	for _, c := range strings.Split(name, "/") {
		if strings.HasPrefix(c, ".") || strings.HasSuffix(strings.ToLower(c), ".lock") {
			return false
		}
	}
	return true
}

var unsafeFolder = regexp.MustCompile(`[/\\:*?"<>|\s]+`)

// folderName is the branch as one folder name: "feature/login" → "feature-login".
func folderName(branch string) string {
	s := unsafeFolder.ReplaceAllString(branch, "-")
	s = strings.TrimRight(s, ".")
	return strings.Trim(s, "-")
}

// samePath compares two folders, ignoring case on Windows and following links.
func samePath(a, b string) bool {
	eq := func(x, y string) bool {
		if runtime.GOOS == "windows" {
			return strings.EqualFold(x, y)
		}
		return x == y
	}
	a, b = filepath.Clean(a), filepath.Clean(b)
	if eq(a, b) {
		return true
	}
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	return err1 == nil && err2 == nil && eq(ra, rb)
}

// SamePath is samePath for the callers (linking worktrees to projects).
func SamePath(a, b string) bool { return samePath(a, b) }

func (s *Service) must(ctx context.Context, dir string, args ...string) (string, error) {
	res, err := s.git.Must(ctx, dir, gitcli.Opts{}, args...)
	if errors.Is(err, gitcli.ErrMissing) {
		return "", fail(http.StatusServiceUnavailable, "GIT_MISSING", "git is not installed")
	}
	return string(res.Stdout), err
}

// entries lists the worktrees of the repository that holds dir; the first is the main checkout.
func (s *Service) entries(ctx context.Context, dir string) ([]entry, error) {
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return nil, fail(http.StatusBadRequest, "NOT_A_GIT_REPOSITORY", "the folder does not exist")
	}
	out, err := s.must(ctx, dir, "worktree", "list", "--porcelain")
	if err != nil {
		if e, ok := AsError(err); ok {
			return nil, e
		}
		return nil, fail(http.StatusBadRequest, "NOT_A_GIT_REPOSITORY", "Not a git repository")
	}
	list := parsePorcelain(out)
	if len(list) == 0 {
		return nil, fail(http.StatusInternalServerError, "WORKTREE_LIST_EMPTY", "git listed no worktree")
	}
	return list, nil
}

func parsePorcelain(out string) []entry {
	var list []entry
	var cur *entry
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		if line == "" {
			cur = nil
			continue
		}
		key, val, _ := strings.Cut(line, " ")
		if key == "worktree" {
			list = append(list, entry{Path: filepath.Clean(val)})
			cur = &list[len(list)-1]
			continue
		}
		if cur == nil {
			continue
		}
		switch key {
		case "HEAD":
			cur.Head = val
		case "branch":
			cur.Branch = strings.TrimPrefix(val, "refs/heads/")
		case "detached":
			cur.Detached = true
		case "locked":
			cur.Locked = true
		case "prunable":
			cur.Prunable = true
		}
	}
	return list
}

// find is the worktree at path among list; a path git does not list is refused.
func find(list []entry, path string) (int, error) {
	if path != "" && filepath.IsAbs(path) {
		for i, e := range list {
			if samePath(e.Path, path) {
				return i, nil
			}
		}
	}
	return -1, fail(http.StatusNotFound, "WORKTREE_NOT_FOUND", "Path is not a worktree of this repository")
}

// changed counts the changed and untracked files of a worktree.
func (s *Service) changed(ctx context.Context, dir string) (int, error) {
	out, err := s.must(ctx, dir, "status", "--porcelain")
	if err != nil {
		return 0, err
	}
	n := 0
	for _, l := range strings.Split(out, "\n") {
		if strings.TrimSpace(l) != "" {
			n++
		}
	}
	return n, nil
}

// List is the repository of repo with its worktrees and local branches; current marks
// the worktree at that path (may be empty).
func (s *Service) List(ctx context.Context, repo, current string) (Listing, error) {
	list, err := s.entries(ctx, repo)
	if err != nil {
		return Listing{}, err
	}
	root := list[0].Path
	base := list[0].Branch
	out := Listing{Root: root, BaseBranch: base, Branches: []string{}, Worktrees: make([]Worktree, len(list))}
	if b, err := s.must(ctx, root, "branch", "--format=%(refname:short)"); err == nil {
		for _, l := range strings.Split(b, "\n") {
			if l = strings.TrimSpace(l); l != "" {
				out.Branches = append(out.Branches, l)
			}
		}
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i, e := range list {
		out.Worktrees[i] = Worktree{Path: e.Path, Branch: e.Branch, Head: e.Head, Main: i == 0, Locked: e.Locked, Detached: e.Detached, Prunable: e.Prunable,
			Current: current != "" && samePath(e.Path, current)}
		if e.Prunable {
			continue
		}
		wg.Add(1)
		go func(w *Worktree, e entry, main bool) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			w.Changed, _ = s.changed(ctx, e.Path)
			if !main && base != "" && e.Branch != "" && e.Branch != base {
				if c, err := s.must(ctx, root, "rev-list", "--left-right", "--count", base+"..."+e.Branch); err == nil {
					if f := strings.Fields(c); len(f) == 2 {
						w.Behind, _ = strconv.Atoi(f[0])
						w.Ahead, _ = strconv.Atoi(f[1])
					}
				}
			}
			if l, err := s.must(ctx, e.Path, "log", "-1", "--format=%s%x00%cI"); err == nil {
				subj, date, _ := strings.Cut(strings.TrimRight(l, "\r\n"), "\x00")
				w.LastSubject, w.LastDate = subj, date
			}
		}(&out.Worktrees[i], e, i == 0)
	}
	wg.Wait()
	return out, nil
}

// Created is a new worktree.
type Created struct {
	Path          string `json:"path"`
	Branch        string `json:"branch"`
	CreatedBranch bool   `json:"createdBranch"`
}

// Create adds a worktree for branch in <parent of repo>/<repo>-worktrees/<branch>: an
// existing branch is checked out, a new one starts from base (the main checkout's
// branch when empty).
func (s *Service) Create(ctx context.Context, repo, branch, base string) (Created, error) {
	branch, base = strings.TrimSpace(branch), strings.TrimSpace(base)
	if !ValidBranch(branch) {
		return Created{}, fail(http.StatusBadRequest, "INVALID_BRANCH_NAME", "Invalid branch name")
	}
	if base != "" && !ValidBranch(base) {
		return Created{}, fail(http.StatusBadRequest, "INVALID_BRANCH_NAME", "Invalid base branch name")
	}
	list, err := s.entries(ctx, repo)
	if err != nil {
		return Created{}, err
	}
	for _, e := range list {
		if e.Branch == branch {
			return Created{}, &Error{Status: http.StatusConflict, Code: "BRANCH_ALREADY_CHECKED_OUT", Message: "The branch is already checked out in " + e.Path}
		}
	}
	root := list[0].Path
	folder := folderName(branch)
	if folder == "" || folder == "." || folder == ".." {
		return Created{}, fail(http.StatusBadRequest, "INVALID_WORKTREE_FOLDER_NAME", "Invalid worktree folder name")
	}
	parent := filepath.Join(filepath.Dir(root), filepath.Base(root)+"-worktrees")
	target := filepath.Join(parent, folder)
	if rel, err := filepath.Rel(parent, target); err != nil || rel != folder {
		return Created{}, fail(http.StatusBadRequest, "INVALID_WORKTREE_FOLDER_NAME", "Invalid worktree folder name")
	}
	if _, err := os.Lstat(target); err == nil {
		return Created{}, fail(http.StatusConflict, "WORKTREE_FOLDER_EXISTS", "Folder already exists: "+target)
	}
	have, err := s.must(ctx, root, "branch", "--list", branch, "--format=%(refname:short)")
	if err != nil {
		return Created{}, err
	}
	exists := strings.TrimSpace(have) == branch
	if exists {
		_, err = s.must(ctx, root, "worktree", "add", target, branch)
	} else {
		if base == "" {
			base = list[0].Branch
		}
		if base == "" {
			return Created{}, fail(http.StatusBadRequest, "WORKTREE_BASE_BRANCH_UNKNOWN", "Cannot determine a base branch (main worktree is detached)")
		}
		_, err = s.must(ctx, root, "worktree", "add", "-b", branch, target, base)
	}
	if err != nil {
		return Created{}, err
	}
	return Created{Path: target, Branch: branch, CreatedBranch: !exists}, nil
}

// MergeOpts choose how a worktree's branch goes into the main checkout.
type MergeOpts struct {
	Squash       bool
	Message      string
	RemoveAfter  bool
	DeleteBranch bool
}

// Merged is a done merge.
type Merged struct {
	Branch       string `json:"mergedBranch"`
	Target       string `json:"targetBranch"`
	Squash       bool   `json:"squash"`
	Removed      bool   `json:"removedWorktree"`
	CleanupError string `json:"cleanupError,omitempty"`
}

// Merge merges the branch of the worktree at path into the main checkout's branch,
// with a merge commit (--no-ff) or squashed. Both checkouts must be clean; on a
// conflict the merge is undone and the conflicted paths returned.
func (s *Service) Merge(ctx context.Context, repo, path string, o MergeOpts) (Merged, error) {
	list, err := s.entries(ctx, repo)
	if err != nil {
		return Merged{}, err
	}
	i, err := find(list, path)
	if err != nil {
		return Merged{}, err
	}
	src, root := list[i], list[0]
	switch {
	case i == 0:
		return Merged{}, fail(http.StatusBadRequest, "WORKTREE_MERGE_MAIN", "The main worktree cannot be merged into itself")
	case src.Detached || src.Branch == "":
		return Merged{}, fail(http.StatusBadRequest, "WORKTREE_DETACHED_HEAD", "The worktree has no branch (detached HEAD)")
	case root.Detached || root.Branch == "":
		return Merged{}, fail(http.StatusBadRequest, "WORKTREE_TARGET_DETACHED", "The main worktree has no branch (detached HEAD)")
	}
	if n, err := s.changed(ctx, src.Path); err != nil {
		return Merged{}, err
	} else if n > 0 {
		return Merged{}, fail(http.StatusConflict, "WORKTREE_SOURCE_DIRTY", "The worktree has uncommitted changes")
	}
	if n, err := s.changed(ctx, root.Path); err != nil {
		return Merged{}, err
	} else if n > 0 {
		return Merged{}, fail(http.StatusConflict, "WORKTREE_TARGET_DIRTY", "The main worktree has uncommitted changes")
	}
	msg := strings.TrimSpace(o.Message)
	if msg == "" {
		if o.Squash {
			msg = "Squash merge branch '" + src.Branch + "'"
		} else {
			msg = "Merge branch '" + src.Branch + "'"
		}
	}
	if o.Squash {
		if _, err = s.must(ctx, root.Path, "merge", "--squash", src.Branch); err == nil {
			_, err = s.must(ctx, root.Path, "commit", "-m", msg)
		}
	} else {
		_, err = s.must(ctx, root.Path, "merge", "--no-ff", "-m", msg, src.Branch)
	}
	if err != nil {
		var files []string
		if out, e := s.must(ctx, root.Path, "diff", "--name-only", "--diff-filter=U"); e == nil {
			for _, l := range strings.Split(out, "\n") {
				if l = strings.TrimSpace(l); l != "" {
					files = append(files, l)
				}
			}
		}
		if _, rerr := s.must(ctx, root.Path, "reset", "--merge"); rerr != nil {
			return Merged{}, fail(http.StatusInternalServerError, "WORKTREE_MERGE_ROLLBACK_FAILED", "The merge failed and could not be undone: "+rerr.Error())
		}
		if len(files) > 0 {
			return Merged{}, &Error{Status: http.StatusConflict, Code: "WORKTREE_MERGE_CONFLICT", Message: "The merge has conflicts and was undone", Files: files}
		}
		return Merged{}, err
	}
	out := Merged{Branch: src.Branch, Target: root.Branch, Squash: o.Squash}
	if o.RemoveAfter {
		if _, err := s.Remove(ctx, repo, src.Path, false, true); err != nil {
			out.CleanupError = err.Error()
		} else {
			out.Removed = true
		}
	}
	return out, nil
}

// Removed is a removed worktree.
type Removed struct {
	Path          string `json:"removedPath"`
	Branch        string `json:"branch"`
	BranchDeleted bool   `json:"branchDeleted"`
}

// Remove deletes the worktree at path (refused with changes unless force) and, with
// deleteBranch, its branch. The main checkout is never removed.
func (s *Service) Remove(ctx context.Context, repo, path string, force, deleteBranch bool) (Removed, error) {
	list, err := s.entries(ctx, repo)
	if err != nil {
		return Removed{}, err
	}
	i, err := find(list, path)
	if err != nil {
		return Removed{}, err
	}
	if i == 0 {
		return Removed{}, fail(http.StatusBadRequest, "WORKTREE_MAIN_NOT_REMOVABLE", "The main worktree cannot be removed")
	}
	w, root := list[i], list[0].Path
	if !force && !w.Prunable {
		if n, err := s.changed(ctx, w.Path); err != nil {
			return Removed{}, err
		} else if n > 0 {
			return Removed{}, fail(http.StatusConflict, "WORKTREE_DIRTY", "The worktree has uncommitted changes")
		}
	}
	args := []string{"worktree", "remove"}
	if force {
		args = append(args, "--force")
	}
	if w.Prunable {
		// Its folder is gone already: git only forgets it.
		args = []string{"worktree", "prune"}
	} else {
		args = append(args, w.Path)
	}
	if _, err := s.must(ctx, root, args...); err != nil {
		return Removed{}, err
	}
	out := Removed{Path: w.Path, Branch: w.Branch}
	if deleteBranch && w.Branch != "" && ValidBranch(w.Branch) {
		if _, err := s.must(ctx, root, "branch", "-D", w.Branch); err == nil {
			out.BranchDeleted = true
		}
	}
	return out, nil
}

// Find is the path, as git writes it, of the worktree of repo at path.
func (s *Service) Find(ctx context.Context, repo, path string) (string, error) {
	list, err := s.entries(ctx, repo)
	if err != nil {
		return "", err
	}
	i, err := find(list, path)
	if err != nil {
		return "", err
	}
	return list[i].Path, nil
}
