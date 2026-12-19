package workspace

import (
	"context"
	"errors"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/giorgiomanieri/godcli/internal/gitcli"
)

const (
	netTimeout    = 2 * time.Minute
	commitTimeout = 2 * time.Minute
	MaxDiff       = 1 << 20
	MaxGitFiles   = 5000
	MaxPaths      = 1000
)

// GitFile is one changed file. Path is relative to the project folder.
type GitFile struct {
	Path     string `json:"path"`
	Orig     string `json:"orig,omitempty"`
	Index    string `json:"index"`    // X of git status: what is staged
	Worktree string `json:"worktree"` // Y: what is not
	// Kind: modified, added, deleted, renamed, untracked or conflicted.
	Kind     string `json:"kind"`
	Staged   bool   `json:"staged"`
	Unstaged bool   `json:"unstaged"`
}

// GitStatus is the repository's state, limited to the project folder.
type GitStatus struct {
	Repo       bool      `json:"repo"`
	GitMissing bool      `json:"gitMissing,omitempty"`
	Branch     string    `json:"branch"`
	Detached   bool      `json:"detached"`
	Head       string    `json:"head"`
	HasHead    bool      `json:"hasHead"`
	Upstream   string    `json:"upstream"`
	Ahead      int       `json:"ahead"`
	Behind     int       `json:"behind"`
	Remotes    []string  `json:"remotes"`
	Files      []GitFile `json:"files"`
	Truncated  bool      `json:"truncated"`
}

// prefix is the project folder relative to the repository's top ("sub/dir/").
func (s *Service) prefix(ctx context.Context, root string) (string, error) {
	res, err := s.Git.Run(ctx, root, gitcli.Opts{}, "rev-parse", "--show-prefix")
	if err != nil {
		return "", err
	}
	if res.Code != 0 {
		return "", ErrNotRepo
	}
	return strings.TrimRight(string(res.Stdout), "\r\n"), nil
}

// Status reads the branch, its distance from the upstream and the changed files.
func (s *Service) Status(ctx context.Context, root string) (GitStatus, error) {
	st := GitStatus{Files: []GitFile{}, Remotes: []string{}}
	if !s.Git.Available() {
		st.GitMissing = true
		return st, nil
	}
	pre, err := s.prefix(ctx, root)
	if errors.Is(err, ErrNotRepo) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	st.Repo = true
	res, err := s.Git.Must(ctx, root, gitcli.Opts{}, "status", "--porcelain=v2", "--branch", "-z", "--untracked-files=all", "--", ".")
	if err != nil {
		return st, err
	}
	st.Truncated = res.Truncated
	parseStatus(string(res.Stdout), pre, &st)
	if r, err := s.Git.Run(ctx, root, gitcli.Opts{}, "remote"); err == nil && r.Code == 0 {
		for _, l := range strings.Fields(string(r.Stdout)) {
			st.Remotes = append(st.Remotes, l)
		}
	}
	return st, nil
}

func kindOf(x, y byte) string {
	switch {
	case x == '?':
		return "untracked"
	case x == 'D' || y == 'D':
		return "deleted"
	case x == 'A':
		return "added"
	case x == 'R' || x == 'C':
		return "renamed"
	}
	return "modified"
}

func parseStatus(out, pre string, st *GitStatus) {
	recs := strings.Split(out, "\x00")
	rel := func(p string) string { return strings.TrimPrefix(p, pre) }
	for i := 0; i < len(recs); i++ {
		r := recs[i]
		if r == "" {
			continue
		}
		if strings.HasPrefix(r, "# ") {
			f := strings.Fields(r)
			if len(f) < 3 {
				continue
			}
			switch f[1] {
			case "branch.oid":
				st.HasHead = f[2] != "(initial)"
				if st.HasHead && len(f[2]) >= 7 {
					st.Head = f[2][:7]
				}
			case "branch.head":
				st.Branch = f[2]
				st.Detached = f[2] == "(detached)"
			case "branch.upstream":
				st.Upstream = f[2]
			case "branch.ab":
				if len(f) >= 4 {
					st.Ahead, _ = strconv.Atoi(strings.TrimPrefix(f[2], "+"))
					st.Behind, _ = strconv.Atoi(strings.TrimPrefix(f[3], "-"))
				}
			}
			continue
		}
		if len(st.Files) >= MaxGitFiles {
			st.Truncated = true
			continue
		}
		switch r[0] {
		case '1': // 1 XY sub mH mI mW hH hI path
			f := strings.SplitN(r, " ", 9)
			if len(f) == 9 {
				st.Files = append(st.Files, gitFile(rel(f[8]), "", f[1]))
			}
		case '2': // 2 XY sub mH mI mW hH hI Xscore path, then orig
			f := strings.SplitN(r, " ", 10)
			if len(f) == 10 {
				orig := ""
				if i+1 < len(recs) {
					i++
					orig = rel(recs[i])
				}
				st.Files = append(st.Files, gitFile(rel(f[9]), orig, f[1]))
			}
		case 'u': // u XY sub m1 m2 m3 mW h1 h2 h3 path
			f := strings.SplitN(r, " ", 11)
			if len(f) == 11 {
				g := gitFile(rel(f[10]), "", f[1])
				g.Kind, g.Staged, g.Unstaged = "conflicted", false, true
				st.Files = append(st.Files, g)
			}
		case '?':
			st.Files = append(st.Files, GitFile{Path: rel(r[2:]), Index: "?", Worktree: "?", Kind: "untracked", Unstaged: true})
		}
	}
}

func gitFile(path, orig, xy string) GitFile {
	x, y := xy[0], xy[1]
	return GitFile{Path: path, Orig: orig, Index: string(x), Worktree: string(y), Kind: kindOf(x, y), Staged: x != '.', Unstaged: y != '.'}
}

// gitPaths confines the client's paths to the project; they go to git
// relative to it (literal pathspecs).
func gitPaths(root string, paths []string) ([]string, error) {
	if len(paths) == 0 || len(paths) > MaxPaths {
		return nil, ErrBadPath
	}
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		_, c, err := resolve(root, p)
		if err != nil {
			return nil, err
		}
		if c == "" {
			c = "."
		}
		out = append(out, c)
	}
	return out, nil
}

func (s *Service) repo(ctx context.Context, root string) error {
	if !s.Git.Available() {
		return gitcli.ErrMissing
	}
	_, err := s.prefix(ctx, root)
	return err
}

// Diff is a unified diff, as git writes it.
type Diff struct {
	Diff      string `json:"diff"`
	Truncated bool   `json:"truncated"`
}

// FileDiff is the diff of one file: staged (index against HEAD), or the
// working tree against the index; an untracked file shows as all new.
func (s *Service) FileDiff(ctx context.Context, root, rel string, staged, untracked bool) (Diff, error) {
	if err := s.repo(ctx, root); err != nil {
		return Diff{}, err
	}
	ps, err := gitPaths(root, []string{rel})
	if err != nil {
		return Diff{}, err
	}
	var res gitcli.Result
	o := gitcli.Opts{Limit: MaxDiff}
	if untracked {
		res, err = s.Git.Run(ctx, root, o, "diff", "--no-index", "--no-color", "--no-ext-diff", "--", "/dev/null", ps[0])
		if err == nil && res.Code > 1 {
			err = &gitcli.Error{Code: res.Code, Message: gitcli.Clean(strings.TrimSpace(res.Stderr))}
		}
	} else {
		args := []string{"diff", "--no-color", "--no-ext-diff", "-M"}
		if staged {
			args = append(args, "--cached")
		}
		res, err = s.Git.Must(ctx, root, o, append(args, "--", ps[0])...)
	}
	if err != nil {
		return Diff{}, err
	}
	return Diff{Diff: string(res.Stdout), Truncated: res.Truncated}, nil
}

// Stage adds files (deletions too) to the index; all is every change in the project.
func (s *Service) Stage(ctx context.Context, root string, paths []string, all bool) error {
	if err := s.repo(ctx, root); err != nil {
		return err
	}
	ps := []string{"."}
	if !all {
		var err error
		if ps, err = gitPaths(root, paths); err != nil {
			return err
		}
	}
	_, err := s.Git.Must(ctx, root, gitcli.Opts{}, append([]string{"add", "-A", "--"}, ps...)...)
	return err
}

// Unstage takes files out of the index, keeping their changes.
func (s *Service) Unstage(ctx context.Context, root string, paths []string, all bool) error {
	if err := s.repo(ctx, root); err != nil {
		return err
	}
	ps := []string{"."}
	if !all {
		var err error
		if ps, err = gitPaths(root, paths); err != nil {
			return err
		}
	}
	if s.hasHead(ctx, root) {
		_, err := s.Git.Must(ctx, root, gitcli.Opts{}, append([]string{"restore", "--staged", "--"}, ps...)...)
		return err
	}
	_, err := s.Git.Must(ctx, root, gitcli.Opts{}, append([]string{"rm", "--cached", "-r", "-q", "--ignore-unmatch", "--"}, ps...)...)
	return err
}

// underAny: p is inside one of the folders in dirs.
func underAny(p string, dirs []string) bool {
	for _, d := range dirs {
		if strings.HasPrefix(p, strings.TrimSuffix(d, "/")+"/") {
			return true
		}
	}
	return false
}

func (s *Service) hasHead(ctx context.Context, root string) bool {
	res, err := s.Git.Run(ctx, root, gitcli.Opts{}, "rev-parse", "--verify", "-q", "HEAD")
	return err == nil && res.Code == 0
}

// Discard throws away the changes of files: tracked files go back to HEAD
// (staged and not), new files are removed (to the Recycle Bin when there is one).
func (s *Service) Discard(ctx context.Context, root string, paths []string) error {
	if err := s.repo(ctx, root); err != nil {
		return err
	}
	ps, err := gitPaths(root, paths)
	if err != nil {
		return err
	}
	pre, err := s.prefix(ctx, root)
	if err != nil {
		return err
	}
	// The whole project's status, so that a rename is seen with both its sides.
	res, err := s.Git.Must(ctx, root, gitcli.Opts{}, "status", "--porcelain=v2", "-z", "--untracked-files=all", "--", ".")
	if err != nil {
		return err
	}
	var all GitStatus
	parseStatus(string(res.Stdout), pre, &all)
	wanted := map[string]bool{}
	for _, p := range ps {
		wanted[p] = true
	}
	var st GitStatus
	for _, f := range all.Files {
		if wanted["."] || wanted[f.Path] || f.Orig != "" && wanted[f.Orig] || underAny(f.Path, ps) {
			st.Files = append(st.Files, f)
		}
	}
	head := s.hasHead(ctx, root)
	var restore []string
	remove := func(rel string) error {
		abs, _, err := resolve(root, rel)
		if err != nil {
			return err
		}
		if s.Trash != nil {
			if err := s.Trash(abs); err == nil {
				return nil
			}
		}
		if err := os.Remove(abs); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	for _, f := range st.Files {
		switch {
		case f.Kind == "untracked":
			if err := remove(f.Path); err != nil {
				return err
			}
		case f.Index == "A" || !head:
			if _, err := s.Git.Must(ctx, root, gitcli.Opts{}, "rm", "--cached", "-q", "-f", "--", f.Path); err != nil {
				return err
			}
			if err := remove(f.Path); err != nil {
				return err
			}
		case f.Kind == "renamed":
			if _, err := s.Git.Must(ctx, root, gitcli.Opts{}, "rm", "--cached", "-q", "-f", "--", f.Path); err != nil {
				return err
			}
			if err := remove(f.Path); err != nil {
				return err
			}
			if f.Orig != "" {
				restore = append(restore, f.Orig)
			}
		default:
			restore = append(restore, f.Path)
		}
	}
	if len(restore) > 0 {
		_, err := s.Git.Must(ctx, root, gitcli.Opts{}, append([]string{"restore", "--source=HEAD", "--staged", "--worktree", "--"}, restore...)...)
		return err
	}
	return nil
}

// Commit records the staged changes with a message (never amend). Hooks run.
func (s *Service) Commit(ctx context.Context, root, message string) (string, error) {
	message = strings.TrimSpace(message)
	if message == "" || len(message) > 20000 {
		return "", ErrBadMessage
	}
	if err := s.repo(ctx, root); err != nil {
		return "", err
	}
	if _, err := s.Git.Must(ctx, root, gitcli.Opts{Stdin: []byte(message + "\n"), Timeout: commitTimeout}, "commit", "-q", "--cleanup=strip", "-F", "-"); err != nil {
		return "", err
	}
	res, err := s.Git.Must(ctx, root, gitcli.Opts{}, "rev-parse", "--short", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(res.Stdout)), nil
}

// Commit of the history.
type Commit struct {
	Hash    string   `json:"hash"`
	Short   string   `json:"short"`
	Author  string   `json:"author"`
	Email   string   `json:"email"`
	Time    int64    `json:"time"` // ms
	Parents []string `json:"parents"`
	Subject string   `json:"subject"`
}

// History is a page of commits, newest first.
type History struct {
	Commits []Commit `json:"commits"`
	More    bool     `json:"more"`
}

// Log reads a page of the current branch's history.
func (s *Service) Log(ctx context.Context, root string, skip, limit int) (History, error) {
	if err := s.repo(ctx, root); err != nil {
		return History{}, err
	}
	h := History{Commits: []Commit{}}
	if !s.hasHead(ctx, root) {
		return h, nil
	}
	limit = min(max(limit, 1), 200)
	skip = max(skip, 0)
	res, err := s.Git.Must(ctx, root, gitcli.Opts{}, "log", "--format=%H%x1f%h%x1f%an%x1f%ae%x1f%at%x1f%P%x1f%s%x1e",
		"-n", strconv.Itoa(limit+1), "--skip="+strconv.Itoa(skip), "HEAD", "--")
	if err != nil {
		return h, err
	}
	for _, rec := range strings.Split(string(res.Stdout), "\x1e") {
		f := strings.Split(strings.TrimLeft(rec, "\r\n"), "\x1f")
		if len(f) != 7 {
			continue
		}
		if len(h.Commits) == limit {
			h.More = true
			break
		}
		at, _ := strconv.ParseInt(f[4], 10, 64)
		h.Commits = append(h.Commits, Commit{Hash: f[0], Short: f[1], Author: f[2], Email: f[3], Time: at * 1000, Parents: strings.Fields(f[5]), Subject: f[6]})
	}
	return h, nil
}

var hashRe = regexp.MustCompile(`^[0-9a-fA-F]{4,64}$`)

// CommitDetail is one commit with its whole message and its diff.
type CommitDetail struct {
	Commit
	Body      string `json:"body"`
	Diff      string `json:"diff"`
	Truncated bool   `json:"truncated"`
}

// Show reads one commit.
func (s *Service) Show(ctx context.Context, root, hash string) (CommitDetail, error) {
	if !hashRe.MatchString(hash) {
		return CommitDetail{}, ErrBadRef
	}
	if err := s.repo(ctx, root); err != nil {
		return CommitDetail{}, err
	}
	res, err := s.Git.Must(ctx, root, gitcli.Opts{Limit: 2 * MaxDiff}, "show", "--no-color", "--no-ext-diff", "-M",
		"--format=%H%x1f%h%x1f%an%x1f%ae%x1f%at%x1f%P%x1f%s%x1f%b%x1e", hash, "--")
	if err != nil {
		return CommitDetail{}, err
	}
	head, diff, _ := strings.Cut(string(res.Stdout), "\x1e")
	f := strings.SplitN(head, "\x1f", 8)
	if len(f) != 8 {
		return CommitDetail{}, ErrBadRef
	}
	at, _ := strconv.ParseInt(f[4], 10, 64)
	return CommitDetail{
		Commit:    Commit{Hash: f[0], Short: f[1], Author: f[2], Email: f[3], Time: at * 1000, Parents: strings.Fields(f[5]), Subject: f[6]},
		Body:      strings.TrimSpace(f[7]),
		Diff:      strings.TrimLeft(diff, "\r\n"),
		Truncated: res.Truncated,
	}, nil
}

// Branch is a local or remote branch.
type Branch struct {
	Name     string `json:"name"`
	Remote   bool   `json:"remote"`
	Current  bool   `json:"current"`
	Head     string `json:"head"`
	Upstream string `json:"upstream,omitempty"`
	Track    string `json:"track,omitempty"` // "ahead 1, behind 2", "gone"
	Time     int64  `json:"time"`
	Subject  string `json:"subject"`
	// Merged: a local branch already merged into the current one (it can be deleted).
	Merged bool `json:"merged"`
}

// Branches lists local branches, then remote ones.
func (s *Service) Branches(ctx context.Context, root string) ([]Branch, error) {
	if err := s.repo(ctx, root); err != nil {
		return nil, err
	}
	res, err := s.Git.Must(ctx, root, gitcli.Opts{}, "for-each-ref",
		"--format=%(refname)%1f%(refname:short)%1f%(objectname:short)%1f%(upstream:short)%1f%(upstream:track,nobracket)%1f%(HEAD)%1f%(committerdate:unix)%1f%(contents:subject)%1e",
		"refs/heads", "refs/remotes")
	if err != nil {
		return nil, err
	}
	merged := map[string]bool{}
	if s.hasHead(ctx, root) {
		if m, err := s.Git.Run(ctx, root, gitcli.Opts{}, "for-each-ref", "--merged=HEAD", "--format=%(refname:short)", "refs/heads"); err == nil && m.Code == 0 {
			for _, n := range strings.Fields(string(m.Stdout)) {
				merged[n] = true
			}
		}
	}
	out := []Branch{}
	for _, rec := range strings.Split(string(res.Stdout), "\x1e") {
		f := strings.Split(strings.TrimLeft(rec, "\r\n"), "\x1f")
		if len(f) != 8 || strings.HasSuffix(f[0], "/HEAD") {
			continue
		}
		at, _ := strconv.ParseInt(f[6], 10, 64)
		b := Branch{Name: f[1], Remote: strings.HasPrefix(f[0], "refs/remotes/"), Current: f[5] == "*", Head: f[2], Upstream: f[3], Track: f[4], Time: at * 1000, Subject: f[7]}
		b.Merged = !b.Remote && !b.Current && merged[b.Name]
		out = append(out, b)
	}
	return out, nil
}

// checkRef: a branch name git accepts, that cannot be read as an option.
func (s *Service) checkRef(ctx context.Context, root, name string) error {
	if name == "" || len(name) > 250 || strings.HasPrefix(name, "-") || strings.ContainsAny(name, " \t\r\n\x00") {
		return ErrBadRef
	}
	res, err := s.Git.Run(ctx, root, gitcli.Opts{}, "check-ref-format", "--branch", name)
	if err != nil {
		return err
	}
	if res.Code != 0 {
		return ErrBadRef
	}
	return nil
}

// Checkout switches to a branch; a remote one ("origin/x") gets a local
// branch that tracks it.
func (s *Service) Checkout(ctx context.Context, root, name string, remote bool) error {
	if err := s.repo(ctx, root); err != nil {
		return err
	}
	if err := s.checkRef(ctx, root, name); err != nil {
		return err
	}
	if remote {
		_, local, ok := strings.Cut(name, "/")
		if !ok || s.checkRef(ctx, root, local) != nil {
			return ErrBadRef
		}
		if r, err := s.Git.Run(ctx, root, gitcli.Opts{}, "rev-parse", "--verify", "-q", "refs/heads/"+local); err == nil && r.Code == 0 {
			_, err := s.Git.Must(ctx, root, gitcli.Opts{}, "switch", local)
			return err
		}
		_, err := s.Git.Must(ctx, root, gitcli.Opts{}, "switch", "-c", local, "--track", "refs/remotes/"+name)
		return err
	}
	_, err := s.Git.Must(ctx, root, gitcli.Opts{}, "switch", name)
	return err
}

// CreateBranch makes a branch from the current commit (or from) and switches to it.
func (s *Service) CreateBranch(ctx context.Context, root, name, from string) error {
	if err := s.repo(ctx, root); err != nil {
		return err
	}
	if err := s.checkRef(ctx, root, name); err != nil {
		return err
	}
	args := []string{"switch", "-c", name}
	if from != "" {
		if !hashRe.MatchString(from) && s.checkRef(ctx, root, from) != nil {
			return ErrBadRef
		}
		args = append(args, from)
	}
	_, err := s.Git.Must(ctx, root, gitcli.Opts{}, args...)
	return err
}

// DeleteBranch deletes a local branch, only if it is merged (git branch -d).
func (s *Service) DeleteBranch(ctx context.Context, root, name string) error {
	if err := s.repo(ctx, root); err != nil {
		return err
	}
	if err := s.checkRef(ctx, root, name); err != nil {
		return err
	}
	_, err := s.Git.Must(ctx, root, gitcli.Opts{}, "branch", "-d", name)
	return err
}

// Fetch updates the remote branches.
func (s *Service) Fetch(ctx context.Context, root string) error {
	if err := s.repo(ctx, root); err != nil {
		return err
	}
	_, err := s.Git.Must(ctx, root, gitcli.Opts{Timeout: netTimeout}, "fetch", "--quiet", "--prune")
	return err
}

// Pull brings in the upstream's commits, fast-forward only (never a merge or rebase).
func (s *Service) Pull(ctx context.Context, root string) error {
	if err := s.repo(ctx, root); err != nil {
		return err
	}
	_, err := s.Git.Must(ctx, root, gitcli.Opts{Timeout: netTimeout}, "pull", "--ff-only", "--quiet")
	return err
}

// Push sends the branch to its upstream, never forced. A branch without one
// is pushed to origin (or the only remote) and starts tracking it.
func (s *Service) Push(ctx context.Context, root string) error {
	st, err := s.Status(ctx, root)
	if err != nil {
		return err
	}
	if st.GitMissing {
		return gitcli.ErrMissing
	}
	if !st.Repo {
		return ErrNotRepo
	}
	if st.Detached || !st.HasHead {
		return ErrBadRef
	}
	args := []string{"push", "--quiet"}
	if st.Upstream == "" {
		remote := ""
		for _, r := range st.Remotes {
			if r == "origin" {
				remote = r
			}
		}
		if remote == "" && len(st.Remotes) == 1 {
			remote = st.Remotes[0]
		}
		if remote == "" {
			return ErrNoRemote
		}
		args = append(args, "--set-upstream", remote, "HEAD")
	}
	_, err = s.Git.Must(ctx, root, gitcli.Opts{Timeout: netTimeout}, args...)
	return err
}
