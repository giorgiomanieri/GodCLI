package cloudrun

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/giorgiomanieri/godcli/internal/gitcli"
)

// maxSnapshot bounds what one run sends.
const maxSnapshot = 100 << 20

// metaDir holds the run's own scripts inside the snapshot.
const metaDir = ".godcli-cloud"

var (
	emailRE  = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.(?:com|it|org|net|eu|io|de|fr|es)\b`)
	secretRE = regexp.MustCompile(`BEGIN [A-Z ]*PRIVATE KEY|\bsk-[A-Za-z0-9_-]{20,}|\bgh[pousr]_[A-Za-z0-9]{20,}|\bgithub_pat_[A-Za-z0-9_]{20,}|\bAKIA[0-9A-Z]{16}\b|\bxox[abprs]-[A-Za-z0-9-]{10,}|\bAIza[A-Za-z0-9_-]{30,}`)
	homeRE   = regexp.MustCompile(`(?i)[A-Z]:[\\/]+Users[\\/]+[A-Za-z0-9]`)
)

// ValidPattern accepts a git glob relative to the repository: no absolute path, no "..", no pathspec magic.
func ValidPattern(p string) bool {
	if p == "" || len(p) > 300 || strings.HasPrefix(p, "/") || strings.HasPrefix(p, ":") || strings.HasPrefix(p, "-") || strings.ContainsAny(p, "\\\x00\r\n") || strings.Contains(p, ":/") {
		return false
	}
	for _, s := range strings.Split(p, "/") {
		if s == ".." || strings.EqualFold(s, ".git") {
			return false
		}
	}
	return true
}

func globs(files []string) []string {
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = ":(glob)" + f
	}
	return out
}

func (s *Service) git(ctx context.Context, dir string, o gitcli.Opts, args ...string) ([]byte, error) {
	if o.Timeout == 0 {
		o.Timeout = 2 * time.Minute
	}
	r, err := s.Git.Run(ctx, dir, o, args...)
	if err != nil {
		return nil, err
	}
	if r.Code != 0 {
		return nil, fmt.Errorf("git: %s", tail(strings.TrimSpace(r.Stderr), 400))
	}
	if r.Truncated {
		return nil, errors.New("the files are too many: narrow the list")
	}
	return r.Stdout, nil
}

var noMatchRE = regexp.MustCompile(`pathspec '([^']*)' did not match`)

// snapshot reads the approved files of dir's HEAD, with the working copy of those in changed and
// the overlays on top; it also tells what the overlays brought.
func (s *Service) snapshot(ctx context.Context, dir string, p Project, changed, overlays []string) (map[string][]byte, string, []string, error) {
	files := p.Files
	top, err := s.git(ctx, dir, gitcli.Opts{}, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, "", nil, err
	}
	root := filepath.FromSlash(strings.TrimSpace(string(top)))
	sha, err := s.git(ctx, root, gitcli.Opts{}, "rev-parse", "HEAD")
	if err != nil {
		return nil, "", nil, err
	}
	commit := strings.TrimSpace(string(sha))
	// git archive refuses the whole list for one pattern that matches nothing: that one is left out.
	var raw []byte
	for use := globs(files); ; {
		args := append([]string{"-c", "core.autocrlf=false", "-c", "core.eol=lf", "archive", "--format=tar", commit, "--"}, use...)
		raw, err = s.git(ctx, root, gitcli.Opts{Globs: true, Limit: maxSnapshot}, args...)
		m := noMatchRE.FindStringSubmatch(fmt.Sprint(err))
		if err == nil || m == nil {
			break
		}
		rest := slices.DeleteFunc(slices.Clone(use), func(g string) bool { return g == m[1] })
		if len(rest) == len(use) || len(rest) == 0 {
			break
		}
		use = rest
	}
	if err != nil {
		return nil, "", nil, err
	}
	out := map[string][]byte{}
	tr := tar.NewReader(bytes.NewReader(raw))
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, "", nil, err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			return nil, "", nil, err
		}
		out[h.Name] = b
	}
	if len(changed) > 0 {
		list, err := s.git(ctx, root, gitcli.Opts{Globs: true}, append([]string{"ls-files", "-z", "-c", "-o", "--exclude-standard", "--"}, globs(files)...)...)
		if err != nil {
			return nil, "", nil, err
		}
		allowed := map[string]bool{}
		for _, f := range strings.Split(string(list), "\x00") {
			allowed[f] = true
		}
		for _, c := range changed {
			rel := path.Clean(strings.ReplaceAll(c, "\\", "/"))
			if filepath.IsAbs(c) {
				if r, err := filepath.Rel(root, c); err == nil {
					rel = filepath.ToSlash(r)
				}
			}
			if !allowed[rel] {
				return nil, "", nil, fmt.Errorf("%s is not among the files the user approved for the cloud", c)
			}
			full := filepath.Join(root, filepath.FromSlash(rel))
			info, err := os.Lstat(full)
			if errors.Is(err, os.ErrNotExist) {
				delete(out, rel)
				continue
			}
			if err != nil || !info.Mode().IsRegular() {
				return nil, "", nil, fmt.Errorf("%s cannot be read", c)
			}
			b, err := os.ReadFile(full)
			if err != nil {
				return nil, "", nil, err
			}
			if bytes.IndexByte(b, 0) < 0 {
				b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
			}
			out[rel] = b
		}
	}
	var laid []string
	for _, o := range overlays {
		note, err := overlay(out, []string{root, p.Path}, o, files)
		if err != nil {
			return nil, "", nil, err
		}
		laid = append(laid, note)
	}
	if len(out) == 0 {
		return nil, "", nil, errors.New("no file matches the approved list")
	}
	if bad := private(out); len(bad) > 0 {
		return nil, "", nil, fmt.Errorf("stopped, nothing was sent: possible keys or personal data in %s", strings.Join(bad, ", "))
	}
	return out, commit, laid, nil
}

// private names the files that seem to hold keys, addresses or the user's folders.
func private(files map[string][]byte) []string {
	var bad []string
	for name, b := range files {
		if bytes.IndexByte(b, 0) >= 0 {
			continue
		}
		hit := secretRE.Match(b) || homeRE.Match(b)
		for _, m := range emailRE.FindAll(b, -1) {
			l := strings.ToLower(string(m))
			if !strings.HasPrefix(l, "git@") && !strings.HasPrefix(l, "noreply@") && !strings.Contains(l, "@example.") {
				hit = true
			}
		}
		if hit {
			bad = append(bad, name)
		}
	}
	sort.Strings(bad)
	if len(bad) > 8 {
		bad = append(bad[:8], "…")
	}
	return bad
}

func tail(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return "…" + string(r[len(r)-n:])
	}
	return s
}

// push sends files as the branch of run id, with the scripts that carry it out.
func (s *Service) push(ctx context.Context, p Project, id string, files map[string][]byte, setup, command string, minutes int) error {
	dir := filepath.Join(s.dirOf(p.Path), "push")
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if _, err := s.git(ctx, dir, gitcli.Opts{}, "init", "-q", "-b", "main"); err != nil {
			return err
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Name() != ".git" {
			if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
				return err
			}
		}
	}
	all := map[string][]byte{
		metaDir + "/setup.sh":   []byte(setup + "\n"),
		metaDir + "/command.sh": []byte(command + "\n"),
		metaDir + "/run.sh":     []byte(runScript(id, minutes)),
	}
	for n, b := range files {
		if !strings.HasPrefix(n, metaDir+"/") {
			all[n] = b
		}
	}
	for n, b := range all {
		full := filepath.Join(dir, filepath.FromSlash(n))
		if !filepath.IsLocal(filepath.FromSlash(n)) {
			return fmt.Errorf("bad path %q", n)
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(full, b, 0o644); err != nil {
			return err
		}
	}
	quiet := []string{"-c", "core.autocrlf=false", "-c", "core.safecrlf=false", "-c", "core.longpaths=true"}
	if _, err := s.git(ctx, dir, gitcli.Opts{}, append(quiet, "add", "-A", "-f", ".")...); err != nil {
		return err
	}
	if _, err := s.git(ctx, dir, gitcli.Opts{}, "-c", "user.name=GodCLI", "-c", "user.email=godcli@localhost", "-c", "commit.gpgsign=false",
		"commit", "-q", "--allow-empty", "-m", "run "+id); err != nil {
		return err
	}
	if err := s.ensureMain(ctx, p.Repo); err != nil {
		return err
	}
	_, err = s.git(ctx, dir, gitcli.Opts{Timeout: 5 * time.Minute}, "push", "-q", "-f", p.Repo, "HEAD:refs/heads/"+runBranch(id))
	return err
}

func runBranch(id string) string    { return "godcli/run-" + id }
func resultBranch(id string) string { return "claude/result-" + id }

// runScript carries out a run in the cloud and pushes its output as a branch of its own.
func runScript(id string, minutes int) string {
	return strings.NewReplacer("@ID@", id, "@RUN@", runBranch(id), "@RESULT@", resultBranch(id), "@LIMIT@", fmt.Sprint(minutes*60), "@META@", metaDir).Replace(`#!/bin/bash
# Written by GodCLI: runs one command on this branch's files and pushes its output.
top=$(git rev-parse --show-toplevel) || exit 1
cd "$top" || exit 1
w=/tmp/godcli-@ID@; o=/tmp/godcli-@ID@.out
git worktree remove --force "$w" 2>/dev/null; rm -rf "$w"
git fetch -q origin "@RUN@" && git worktree add -q --detach "$w" FETCH_HEAD || { echo "RUN @ID@: the files could not be read"; exit 1; }
cd "$w" || exit 1
t=$(date +%s); setup=0
bash @META@/setup.sh > "$o" 2>&1 || setup=$?
if [ $setup = 0 ]; then
  t=$(date +%s)
  timeout -k 20 @LIMIT@ bash @META@/command.sh > "$o" 2>&1; code=$?
else
  code=$setup
fi
s=$(( $(date +%s) - t ))
cd "$top"
tail -c 200000 "$o" > "$o.tail"
printf '{"exitCode":%d,"setup":%d,"seconds":%d,"cpus":%d}\n' "$code" "$setup" "$s" "$(nproc)" > "$o.json"
export GIT_AUTHOR_NAME=GodCLI GIT_AUTHOR_EMAIL=godcli@localhost GIT_COMMITTER_NAME=GodCLI GIT_COMMITTER_EMAIL=godcli@localhost
tree=$(printf '100644 blob %s\toutput.txt\n100644 blob %s\tresult.json\n' "$(git hash-object -w "$o.tail")" "$(git hash-object -w "$o.json")" | git mktree)
c=$(git commit-tree "$tree" -m "result @ID@")
sent=no
for i in 1 2 3 4; do git push -q -f origin "$c:refs/heads/@RESULT@" && { sent=yes; break; }; sleep $((i * 5)); done
git worktree remove --force "$w" 2>/dev/null; rm -rf "$w" "$o" "$o.tail" "$o.json"
echo "RUN @ID@: exit $code, $s s, result sent: $sent"
`)
}
