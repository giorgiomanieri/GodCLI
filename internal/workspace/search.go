package workspace

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/giorgiomanieri/godcli/internal/gitcli"
)

// Limits of the searches.
const (
	MaxFiles      = 20000
	MaxResults    = 500
	MaxPerFile    = 50
	SearchTimeout = 10 * time.Second
	maxLine       = 400
	maxSearchSize = 2 << 20
)

// skipDirs are never walked outside a git repository.
var skipDirs = map[string]bool{".git": true, "node_modules": true, ".hg": true, ".svn": true, "__pycache__": true, ".venv": true}

// FileList is every file of the project, relative, for the search by name.
type FileList struct {
	Files     []string `json:"files"`
	Truncated bool     `json:"truncated"`
}

// Files lists the project's files: in a repository what git lists (tracked
// and new, without what .gitignore leaves out), else a walk that skips the
// usual heavy folders.
func (s *Service) Files(ctx context.Context, root string) (FileList, error) {
	if list, ok := s.gitFiles(ctx, root); ok {
		return list, nil
	}
	return walkFiles(ctx, root)
}

func (s *Service) gitFiles(ctx context.Context, root string) (FileList, bool) {
	if !s.Git.Available() {
		return FileList{}, false
	}
	res, err := s.Git.Run(ctx, root, gitcli.Opts{Limit: 32 << 20}, "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--deduplicate", "--", ".")
	if err != nil || res.Code != 0 {
		return FileList{}, false
	}
	deleted := map[string]bool{}
	if d, err := s.Git.Run(ctx, root, gitcli.Opts{}, "ls-files", "-z", "--deleted", "--", "."); err == nil && d.Code == 0 {
		for _, p := range strings.Split(string(d.Stdout), "\x00") {
			deleted[p] = true
		}
	}
	out := FileList{Files: []string{}, Truncated: res.Truncated}
	for _, p := range strings.Split(string(res.Stdout), "\x00") {
		if p == "" || deleted[p] {
			continue
		}
		if len(out.Files) >= MaxFiles {
			out.Truncated = true
			break
		}
		out.Files = append(out.Files, p)
	}
	sort.Strings(out.Files)
	return out, true
}

func walkFiles(ctx context.Context, root string) (FileList, error) {
	ctx, cancel := context.WithTimeout(ctx, SearchTimeout)
	defer cancel()
	out := FileList{Files: []string{}}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if ctx.Err() != nil {
			out.Truncated = true
			return filepath.SkipAll
		}
		if d.IsDir() {
			if p != root && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if len(out.Files) >= MaxFiles {
			out.Truncated = true
			return filepath.SkipAll
		}
		out.Files = append(out.Files, toSlash(root, p))
		return nil
	})
	sort.Strings(out.Files)
	return out, err
}

// Query is a search in the content of the files.
type Query struct {
	Text          string
	CaseSensitive bool
	Regex         bool
}

// Match is one line that matches.
type Match struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Col  int    `json:"col"` // 1-based, in characters
	Text string `json:"text"`
}

// Results of a content search; Engine is "rg" or "go".
type Results struct {
	Results   []Match `json:"results"`
	Truncated bool    `json:"truncated"`
	Engine    string  `json:"engine"`
}

// Search looks for text in the project's files, with rg when installed.
// At most MaxResults matches and SearchTimeout.
func (s *Service) Search(ctx context.Context, root string, q Query) (Results, error) {
	if strings.TrimSpace(q.Text) == "" || len(q.Text) > 500 {
		return Results{}, ErrBadName
	}
	expr := q.Text
	if !q.Regex {
		expr = regexp.QuoteMeta(expr)
	}
	if !q.CaseSensitive {
		expr = "(?i)" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return Results{}, ErrBadName
	}
	ctx, cancel := context.WithTimeout(ctx, SearchTimeout)
	defer cancel()
	if s.Ripgrep != "" {
		if r, err := s.searchRg(ctx, root, q); err == nil {
			return r, nil
		}
	}
	return s.searchGo(ctx, root, re)
}

func clipLine(line string, col int) (string, int) {
	line = strings.TrimRight(line, "\r\n")
	if utf8.RuneCountInString(line) <= maxLine {
		return line, col
	}
	runes := []rune(line)
	start := 0
	if col > maxLine/2 {
		start = col - maxLine/2
	}
	end := start + maxLine
	if end > len(runes) {
		end = len(runes)
		start = max(0, end-maxLine)
	}
	return string(runes[start:end]), col - start
}

func (s *Service) searchRg(ctx context.Context, root string, q Query) (Results, error) {
	args := []string{"--json", "--max-count", "50", "--max-filesize", "2M", "--max-columns", "2000"}
	if q.CaseSensitive {
		args = append(args, "--case-sensitive")
	} else {
		args = append(args, "--ignore-case")
	}
	if !q.Regex {
		args = append(args, "--fixed-strings")
	}
	args = append(args, "--regexp", q.Text, "--", ".")
	cmd := exec.CommandContext(ctx, s.Ripgrep, args...)
	cmd.Dir = root
	cmd.WaitDelay = time.Second
	gitcli.HideWindow(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return Results{}, err
	}
	if err := cmd.Start(); err != nil {
		return Results{}, err
	}
	out := Results{Results: []Match{}, Engine: "rg"}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		var ev struct {
			Type string `json:"type"`
			Data struct {
				Path       struct{ Text string } `json:"path"`
				Lines      struct{ Text string } `json:"lines"`
				LineNumber int                   `json:"line_number"`
				Submatches []struct {
					Start int `json:"start"`
				} `json:"submatches"`
			} `json:"data"`
		}
		if json.Unmarshal(sc.Bytes(), &ev) != nil || ev.Type != "match" {
			continue
		}
		if len(out.Results) >= MaxResults {
			out.Truncated = true
			break
		}
		start := 0
		if len(ev.Data.Submatches) > 0 {
			start = ev.Data.Submatches[0].Start
		}
		line := ev.Data.Lines.Text
		col := utf8.RuneCountInString(line[:min(start, len(line))]) + 1
		text, col := clipLine(line, col)
		p := filepath.ToSlash(strings.TrimPrefix(strings.TrimPrefix(ev.Data.Path.Text, "./"), ".\\"))
		out.Results = append(out.Results, Match{Path: p, Line: ev.Data.LineNumber, Col: col, Text: text})
	}
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	_ = cmd.Wait()
	if ctx.Err() != nil {
		out.Truncated = true
	}
	sortMatches(out.Results)
	return out, nil
}

func sortMatches(m []Match) {
	sort.SliceStable(m, func(i, j int) bool {
		if m[i].Path != m[j].Path {
			return m[i].Path < m[j].Path
		}
		return m[i].Line < m[j].Line
	})
}

func (s *Service) searchGo(ctx context.Context, root string, re *regexp.Regexp) (Results, error) {
	list, err := s.Files(ctx, root)
	if err != nil && len(list.Files) == 0 {
		return Results{}, err
	}
	out := Results{Results: []Match{}, Engine: "go", Truncated: list.Truncated}
	var mu sync.Mutex
	full := false
	jobs := make(chan string)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for rel := range jobs {
				found := grepFile(root, rel, re)
				if len(found) == 0 {
					continue
				}
				mu.Lock()
				for _, m := range found {
					if len(out.Results) >= MaxResults {
						full = true
						break
					}
					out.Results = append(out.Results, m)
				}
				mu.Unlock()
			}
		}()
	}
feed:
	for _, rel := range list.Files {
		mu.Lock()
		stop := full
		mu.Unlock()
		if stop {
			break
		}
		select {
		case jobs <- rel:
		case <-ctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()
	if full || ctx.Err() != nil {
		out.Truncated = true
	}
	sortMatches(out.Results)
	return out, nil
}

func grepFile(root, rel string, re *regexp.Regexp) []Match {
	abs, _, err := resolve(root, rel)
	if err != nil {
		return nil
	}
	fi, err := os.Stat(abs)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxSearchSize {
		return nil
	}
	b, err := os.ReadFile(abs)
	if err != nil {
		return nil
	}
	head := b
	if len(head) > 8000 {
		head = head[:8000]
	}
	if bytes.IndexByte(head, 0) >= 0 || !utf8.Valid(b) {
		return nil
	}
	var found []Match
	for i, line := range strings.Split(string(b), "\n") {
		loc := re.FindStringIndex(line)
		if loc == nil {
			continue
		}
		col := utf8.RuneCountInString(line[:loc[0]]) + 1
		text, col := clipLine(line, col)
		found = append(found, Match{Path: rel, Line: i + 1, Col: col, Text: text})
		if len(found) >= MaxPerFile {
			break
		}
	}
	return found
}
