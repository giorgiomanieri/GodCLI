package agentcfg

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

// The context of a folder: what Claude and Codex read before the first message of a session
// there. The global instructions (CLAUDE.md, AGENTS.md of the agents' folders), the folder's own
// (CLAUDE.md, CLAUDE.local.md, .claude/CLAUDE.md, AGENTS.md) and Claude's memory of the project.
// Each can be read and changed; memory notes can be added; a file can be attached: it is copied
// into <folder>/.godcli/context/ and the folder's CLAUDE.md and AGENTS.md point at it.

// ContextFile is one file of a folder's context.
type ContextFile struct {
	Path   string `json:"path"`
	Name   string `json:"name"`
	Scope  string `json:"scope"` // global, project, memory, attached
	Agent  string `json:"agent"` // claude, codex, both
	Exists bool   `json:"exists"`
	Text   string `json:"text"`
	Size   int64  `json:"size"`
}

// Context is the context of one folder.
type Context struct {
	Dir       string        `json:"dir"`
	MemoryDir string        `json:"memoryDir"`
	Files     []ContextFile `json:"files"`
}

const (
	maxContextText = 1 << 20 // larger files are listed without their text
	// AttachDir is where attached files go, inside the folder.
	AttachDir = ".godcli/context"
)

var (
	// ErrNotContext: the path is not one of the folder's context files.
	ErrNotContext = errors.New("not a context file of this folder")
	// ErrNoFolder: the folder does not exist.
	ErrNoFolder = errors.New("folder not found")
	// ErrBadName: an empty or unusable file name.
	ErrBadName = errors.New("invalid file name")
)

var nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)

// ProjectMemoryDir is the folder of Claude's memory of a project: in the account that already has
// one for it, else in the active account.
func (s *Service) ProjectMemoryDir(ctx context.Context, dir string) string {
	enc := nonAlnum.ReplaceAllString(dir, "-")
	active := s.Active(ctx, "claude").Dir
	cand := []string{active}
	for _, p := range s.Profiles("claude") {
		if !sameDir(p.Dir, active) {
			cand = append(cand, p.Dir)
		}
	}
	for _, c := range cand {
		m := filepath.Join(c, "projects", enc, "memory")
		if info, err := os.Stat(m); err == nil && info.IsDir() {
			return m
		}
	}
	return filepath.Join(active, "projects", enc, "memory")
}

// FolderContext lists the context of dir.
func (s *Service) FolderContext(ctx context.Context, dir string) (Context, error) {
	dir = filepath.Clean(dir)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return Context{}, ErrNoFolder
	}
	out := Context{Dir: dir, MemoryDir: s.ProjectMemoryDir(ctx, dir)}
	add := func(path, scope, agent string, always bool) {
		f := ContextFile{Path: path, Name: filepath.Base(path), Scope: scope, Agent: agent}
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			f.Exists, f.Size = true, info.Size()
			if info.Size() <= maxContextText {
				b, _ := os.ReadFile(path)
				f.Text = string(b)
			}
		} else if !always {
			return
		}
		if scope != "global" {
			if rel, err := filepath.Rel(dir, path); err == nil && scope != "memory" {
				f.Name = filepath.ToSlash(rel)
			}
		}
		out.Files = append(out.Files, f)
	}
	add(filepath.Join(s.Dirs.ClaudeDir, "CLAUDE.md"), "global", "claude", true)
	add(filepath.Join(s.Active(ctx, "codex").Dir, "AGENTS.md"), "global", "codex", true)
	add(filepath.Join(dir, "CLAUDE.md"), "project", "claude", true)
	add(filepath.Join(dir, "CLAUDE.local.md"), "project", "claude", false)
	add(filepath.Join(dir, ".claude", "CLAUDE.md"), "project", "claude", false)
	add(filepath.Join(dir, "AGENTS.md"), "project", "codex", true)
	for _, name := range listFiles(out.MemoryDir, ".md") {
		add(filepath.Join(out.MemoryDir, name), "memory", "claude", false)
	}
	for _, name := range listFiles(filepath.Join(dir, filepath.FromSlash(AttachDir)), "") {
		add(filepath.Join(dir, filepath.FromSlash(AttachDir), name), "attached", "both", false)
	}
	return out, nil
}

func listFiles(dir, ext string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		n := e.Name()
		if !e.Type().IsRegular() || strings.HasPrefix(n, ".") || (ext != "" && !strings.EqualFold(filepath.Ext(n), ext)) {
			continue
		}
		out = append(out, n)
	}
	return out
}

// SaveContextFile writes one of dir's context files (an existing one, or one the list offers).
func (s *Service) SaveContextFile(ctx context.Context, dir, path, text string) error {
	c, err := s.FolderContext(ctx, dir)
	if err != nil {
		return err
	}
	for _, f := range c.Files {
		if sameDir(f.Path, path) {
			return writeAtomic(f.Path, []byte(text))
		}
	}
	return ErrNotContext
}

// AddMemoryNote writes a new note in Claude's memory of dir and lists it in MEMORY.md.
func (s *Service) AddMemoryNote(ctx context.Context, dir, name, text string) (string, error) {
	c, err := s.FolderContext(ctx, dir)
	if err != nil {
		return "", err
	}
	name = cleanName(name)
	if name == "" {
		return "", ErrBadName
	}
	if !strings.EqualFold(filepath.Ext(name), ".md") {
		name += ".md"
	}
	path := uniquePath(filepath.Join(c.MemoryDir, name))
	if err := writeAtomic(path, []byte(text)); err != nil {
		return "", err
	}
	if !strings.EqualFold(filepath.Base(path), "MEMORY.md") {
		index := filepath.Join(c.MemoryDir, "MEMORY.md")
		old, _ := os.ReadFile(index)
		base := filepath.Base(path)
		line := "- [" + strings.TrimSuffix(base, filepath.Ext(base)) + "](" + base + ")"
		_ = writeAtomic(index, append([]byte(strings.TrimRight(string(old), "\n")+"\n"), line+"\n"...))
	}
	return path, nil
}

// DeleteContextFile removes a memory note or an attached file (never the instructions files).
func (s *Service) DeleteContextFile(ctx context.Context, dir, path string) error {
	c, err := s.FolderContext(ctx, dir)
	if err != nil {
		return err
	}
	for _, f := range c.Files {
		if sameDir(f.Path, path) && (f.Scope == "memory" || f.Scope == "attached") {
			if err := os.Remove(f.Path); err != nil {
				return err
			}
			if f.Scope == "attached" {
				ref := AttachDir + "/" + f.Name[strings.LastIndex(f.Name, "/")+1:]
				for _, ins := range []string{"CLAUDE.md", "AGENTS.md"} {
					p := filepath.Join(c.Dir, ins)
					if b, err := os.ReadFile(p); err == nil {
						var keep []string
						for _, l := range strings.Split(string(b), "\n") {
							if !strings.Contains(l, ref) {
								keep = append(keep, l)
							}
						}
						_ = writeAtomic(p, []byte(strings.Join(keep, "\n")))
					}
				}
			}
			return nil
		}
	}
	return ErrNotContext
}

// AttachContextFile copies a file into <dir>/.godcli/context/ and points the folder's CLAUDE.md
// (an @ import) and AGENTS.md (a line asking to read it) at it. A large file is not imported: it
// would fill every session's context, so both are told to read only the parts they need.
func (s *Service) AttachContextFile(ctx context.Context, dir, name string, data io.Reader) (string, error) {
	if _, err := s.FolderContext(ctx, dir); err != nil {
		return "", err
	}
	name = cleanName(name)
	if name == "" {
		return "", ErrBadName
	}
	path := uniquePath(filepath.Join(dir, filepath.FromSlash(AttachDir), name))
	size, err := writeNew(path, data)
	if err != nil {
		return "", err
	}
	ref := AttachDir + "/" + filepath.Base(path)
	claude, codex := "@"+ref, "- Read also "+ref
	if size > maxContextText {
		claude = "- Large file, read only the parts you need: " + ref
		codex = claude
	}
	appendLine(filepath.Join(dir, "CLAUDE.md"), claude)
	appendLine(filepath.Join(dir, "AGENTS.md"), codex)
	return path, nil
}

// writeNew writes a file that is not there yet; nothing stays of one that fails.
func writeNew(path string, data io.Reader) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return 0, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	size, err := io.Copy(f, data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path)
	}
	return size, err
}

func appendLine(path, line string) {
	old, _ := os.ReadFile(path)
	text := strings.TrimRight(string(old), "\n")
	if text != "" {
		text += "\n"
	}
	_ = writeAtomic(path, []byte(text+line+"\n"))
}

// cleanName keeps a plain file name: no folders, no characters Windows refuses.
func cleanName(name string) string {
	name = filepath.Base(strings.ReplaceAll(strings.TrimSpace(name), "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"/\|?*`, r) || unicode.IsControl(r) {
			return '-'
		}
		return r
	}, name)
	name = strings.Trim(name, ". ")
	if name == "" || name == "." || name == ".." {
		return ""
	}
	return name
}

func uniquePath(p string) string {
	if _, err := os.Stat(p); err != nil {
		return p
	}
	ext := filepath.Ext(p)
	base := strings.TrimSuffix(p, ext)
	for i := 2; ; i++ {
		q := base + " (" + itoa(i) + ")" + ext
		if _, err := os.Stat(q); err != nil {
			return q
		}
	}
}

func itoa(i int) string {
	if i < 10 {
		return string(rune('0' + i))
	}
	return itoa(i/10) + string(rune('0'+i%10))
}
