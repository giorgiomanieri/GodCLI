package agentcfg

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Claude import: what a Claude folder on this computer holds besides the conversations (the
// global instructions, Claude's memory of each project, custom agents, commands and skills)
// brought into the account GodCLI starts Claude with. Nothing is ever overwritten: a file that
// differs keeps the target's version, a memory note that differs comes beside it as
// "<name> (importato).md", and the memory index (MEMORY.md) gets the lines it lacks.

// ClaudeImportCategories are the parts of a Claude import, in the order they are shown.
var ClaudeImportCategories = []string{"instructions", "memories", "agents", "commands", "skills"}

// maxImportFile bounds one file copied by a Claude import.
const maxImportFile = 4 << 20

// ClaudeImportCount is one category of a Claude import: what the source has, and what is new.
type ClaudeImportCount struct {
	ID    string `json:"id"`
	Found int    `json:"found"`
	New   int    `json:"new"`
	// Projects is, for memories, how many projects the found notes belong to.
	Projects int `json:"projects,omitempty"`
}

// ClaudeImportSource is a Claude folder that can be imported into the active account.
type ClaudeImportSource struct {
	Name       string              `json:"name"`
	Dir        string              `json:"dir"`
	Default    bool                `json:"default"`
	Categories []ClaudeImportCount `json:"categories"`
}

// ClaudeImportReport is a preview (Applied false) or what an import did.
type ClaudeImportReport struct {
	From       string              `json:"from"`
	To         string              `json:"to"`
	Categories []ClaudeImportCount `json:"categories"`
	Applied    bool                `json:"applied"`
}

var (
	// ErrSameAccount: the source is the account Claude already starts with.
	ErrSameAccount = errors.New("the source is the active account")
	// ErrUnknownAccount: no Claude account has that folder.
	ErrUnknownAccount = errors.New("unknown Claude account")
)

// ClaudeImportSources are the Claude accounts other than the active one, each with what it would bring.
func (s *Service) ClaudeImportSources(ctx context.Context) (string, []ClaudeImportSource) {
	active := s.Active(ctx, "claude")
	out := []ClaudeImportSource{}
	for _, a := range s.Profiles("claude") {
		if sameDir(a.Dir, active.Dir) {
			continue
		}
		if info, err := os.Stat(a.Dir); err != nil || !info.IsDir() {
			continue
		}
		cats := claudeImport(a.Dir, active.Dir, nil, false)
		out = append(out, ClaudeImportSource{Name: a.Name, Dir: a.Dir, Default: a.Default, Categories: cats})
	}
	return active.Dir, out
}

// ClaudeImport brings the chosen categories of the account whose folder is from into the active
// account; with apply false it only counts.
func (s *Service) ClaudeImport(ctx context.Context, from string, categories []string, apply bool) (ClaudeImportReport, error) {
	active := s.Active(ctx, "claude")
	var src string
	for _, a := range s.Profiles("claude") {
		if sameDir(a.Dir, from) {
			src = a.Dir
		}
	}
	switch {
	case src == "":
		return ClaudeImportReport{}, ErrUnknownAccount
	case sameDir(src, active.Dir):
		return ClaudeImportReport{}, ErrSameAccount
	}
	want := map[string]bool{}
	for _, c := range categories {
		want[c] = true
	}
	if len(categories) == 0 {
		for _, c := range ClaudeImportCategories {
			want[c] = true
		}
	}
	cats := claudeImport(src, active.Dir, want, apply)
	return ClaudeImportReport{From: src, To: active.Dir, Categories: cats, Applied: apply}, nil
}

func sameDir(a, b string) bool {
	return a != "" && b != "" && strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

// claudeImport counts, and with apply copies, each category from src into dst. want nil means
// count all, copy none.
func claudeImport(src, dst string, want map[string]bool, apply bool) []ClaudeImportCount {
	out := make([]ClaudeImportCount, 0, len(ClaudeImportCategories))
	for _, id := range ClaudeImportCategories {
		doIt := apply && want[id]
		var c ClaudeImportCount
		switch id {
		case "instructions":
			c = importInstructions(src, dst, doIt)
		case "memories":
			c = importMemories(src, dst, doIt)
		default:
			c = importTree(filepath.Join(src, id), filepath.Join(dst, id), doIt)
		}
		c.ID = id
		out = append(out, c)
	}
	return out
}

// importInstructions brings CLAUDE.md: copied when the target has none, added at its end when
// the target has another text that neither holds it nor imports it with @.
func importInstructions(src, dst string, apply bool) ClaudeImportCount {
	var c ClaudeImportCount
	from := filepath.Join(src, "CLAUDE.md")
	data, err := readSmall(from)
	if err != nil || len(bytes.TrimSpace(data)) == 0 {
		return c
	}
	c.Found = 1
	to := filepath.Join(dst, "CLAUDE.md")
	have, err := os.ReadFile(to)
	switch {
	case err != nil:
		c.New = 1
		if apply {
			_ = writeAtomic(to, data)
		}
	case bytes.Contains(have, bytes.TrimSpace(data)) || importsFile(have, from):
		// already there
	default:
		c.New = 1
		if apply {
			add := append([]byte("\n\n<!-- importato da "+from+" -->\n"), data...)
			_ = writeAtomic(to, append(bytes.TrimRight(have, "\n"), add...))
		}
	}
	return c
}

// importsFile says whether a CLAUDE.md pulls in path with an @ line (@~/.claude/CLAUDE.md or @<path>).
func importsFile(text []byte, path string) bool {
	home, _ := os.UserHomeDir()
	for _, line := range strings.Split(string(text), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "@") {
			continue
		}
		p := strings.TrimPrefix(line, "@")
		if strings.HasPrefix(p, "~") && home != "" {
			p = filepath.Join(home, p[1:])
		}
		if sameDir(p, path) {
			return true
		}
	}
	return false
}

// importMemories brings projects/<folder>/memory/*.md: a note missing here is copied, one that
// differs comes beside as "<name> (importato).md", MEMORY.md gets the lines it lacks.
func importMemories(src, dst string, apply bool) ClaudeImportCount {
	var c ClaudeImportCount
	dirs, _ := filepath.Glob(filepath.Join(src, "projects", "*", "memory"))
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		project := filepath.Base(filepath.Dir(dir))
		target := filepath.Join(dst, "projects", project, "memory")
		counted := false
		for _, e := range entries {
			name := e.Name()
			if !e.Type().IsRegular() || !strings.EqualFold(filepath.Ext(name), ".md") {
				continue
			}
			data, err := readSmall(filepath.Join(dir, name))
			if err != nil {
				continue
			}
			c.Found++
			if !counted {
				c.Projects++
				counted = true
			}
			to := filepath.Join(target, name)
			have, err := os.ReadFile(to)
			switch {
			case err != nil:
				c.New++
				if apply {
					_ = writeAtomic(to, data)
				}
			case bytes.Equal(have, data):
			case strings.EqualFold(name, "MEMORY.md"):
				merged, added := mergeLines(have, data)
				if added > 0 {
					c.New++
					if apply {
						_ = writeAtomic(to, merged)
					}
				}
			default:
				copyName := strings.TrimSuffix(name, filepath.Ext(name)) + " (importato).md"
				if old, err := os.ReadFile(filepath.Join(target, copyName)); err == nil && bytes.Equal(old, data) {
					continue
				}
				c.New++
				if apply {
					_ = writeAtomic(filepath.Join(target, copyName), data)
				}
			}
		}
	}
	return c
}

// mergeLines adds to have the non-empty lines of add it lacks, in add's order.
func mergeLines(have, add []byte) ([]byte, int) {
	seen := map[string]bool{}
	for _, l := range strings.Split(string(have), "\n") {
		seen[strings.TrimSpace(l)] = true
	}
	out := bytes.TrimRight(have, "\n")
	n := 0
	for _, l := range strings.Split(string(add), "\n") {
		t := strings.TrimSpace(l)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(append(out, '\n'), l...)
		n++
	}
	return append(out, '\n'), n
}

// importTree copies the files of src missing under dst (agents, commands, skills); a file
// that differs keeps the target's version.
func importTree(src, dst string, apply bool) ClaudeImportCount {
	var c ClaudeImportCount
	_ = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != src && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return nil
		}
		c.Found++
		to := filepath.Join(dst, rel)
		if _, err := os.Stat(to); err == nil {
			return nil
		}
		data, err := readSmall(p)
		if err != nil {
			return nil
		}
		c.New++
		if apply {
			_ = writeAtomic(to, data)
		}
		return nil
	})
	return c
}

func readSmall(p string) ([]byte, error) {
	info, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	if info.Size() > maxImportFile {
		return nil, errors.New("too large")
	}
	return os.ReadFile(p)
}
