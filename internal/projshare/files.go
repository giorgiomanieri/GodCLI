package projshare

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

// maxSmallFile bounds a memory or instructions file copied either way.
const maxSmallFile = 1 << 20

// syncFiles keeps the files of localDir that keep(name) accepts equal to those of sharedDir,
// one file at a time: the side that changed since the last round (table share_files, under
// scope) wins, a file deleted on one side is deleted on the other, and when both changed the
// shared version is kept beside this one as "<name> (cloud).<ext>". It returns how many files moved.
func (s *Service) syncFiles(ctx context.Context, scope, localDir, sharedDir string, keep func(string) bool) (int, error) {
	local := readSmallFiles(localDir, keep)
	shared := readSmallFiles(sharedDir, keep)
	states := map[string]string{}
	if rows, err := s.DB.QueryContext(ctx, "SELECT name, sha FROM share_files WHERE scope = ?", scope); err == nil {
		for rows.Next() {
			var n, h string
			if rows.Scan(&n, &h) == nil {
				states[n] = h
			}
		}
		rows.Close()
	}
	record := func(name, sha string) {
		_, _ = s.DB.ExecContext(ctx, `INSERT INTO share_files (scope, name, sha) VALUES (?, ?, ?)
			ON CONFLICT(scope, name) DO UPDATE SET sha = excluded.sha`, scope, name, sha)
	}
	forget := func(name string) {
		_, _ = s.DB.ExecContext(ctx, "DELETE FROM share_files WHERE scope = ? AND name = ?", scope, name)
	}
	names := map[string]bool{}
	for n := range local {
		names[n] = true
	}
	for n := range shared {
		names[n] = true
	}
	for n := range states {
		names[n] = true
	}
	moved := 0
	for name := range names {
		l, hasL := local[name]
		sh, hasS := shared[name]
		r, hasR := states[name]
		lsha, ssha := "", ""
		if hasL {
			lsha = hashOf(l)
		}
		if hasS {
			ssha = hashOf(sh)
		}
		switch {
		case !hasL && !hasS:
			forget(name)
		case hasL && hasS && lsha == ssha:
			if r != lsha {
				record(name, lsha)
			}
		case hasL && !hasS:
			if hasR && r == lsha { // deleted in the cloud
				if os.Remove(filepath.Join(localDir, name)) == nil {
					moved++
				}
				forget(name)
				continue
			}
			if err := writeAtomic(filepath.Join(sharedDir, name), l); err != nil {
				return moved, err
			}
			record(name, lsha)
			moved++
		case !hasL && hasS:
			if hasR && r == ssha { // deleted here
				if os.Remove(filepath.Join(sharedDir, name)) == nil {
					moved++
				}
				forget(name)
				continue
			}
			if err := writeAtomic(filepath.Join(localDir, name), sh); err != nil {
				return moved, err
			}
			record(name, ssha)
			moved++
		default: // both there, different
			switch {
			case hasR && r == ssha: // changed here
				if err := writeAtomic(filepath.Join(sharedDir, name), l); err != nil {
					return moved, err
				}
				record(name, lsha)
			case hasR && r == lsha: // changed in the cloud
				if err := writeAtomic(filepath.Join(localDir, name), sh); err != nil {
					return moved, err
				}
				record(name, ssha)
			default: // changed on both sides: keep theirs beside ours, ours goes to the cloud
				ext := filepath.Ext(name)
				copyName := strings.TrimSuffix(name, ext) + " (cloud)" + ext
				if _, err := os.Stat(filepath.Join(localDir, copyName)); err != nil {
					if err := writeAtomic(filepath.Join(localDir, copyName), sh); err != nil {
						return moved, err
					}
				}
				if err := writeAtomic(filepath.Join(sharedDir, name), l); err != nil {
					return moved, err
				}
				record(name, lsha)
			}
			moved++
		}
	}
	return moved, nil
}

// readSmallFiles reads the regular files of dir (not its subfolders) that keep accepts.
func readSmallFiles(dir string, keep func(string) bool) map[string][]byte {
	out := map[string][]byte{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || strings.HasPrefix(name, ".") || !keep(name) {
			continue
		}
		info, err := e.Info()
		if err != nil || info.Size() > maxSmallFile {
			continue
		}
		if b, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
			out[name] = b
		}
	}
	return out
}

func isMarkdown(name string) bool { return strings.EqualFold(filepath.Ext(name), ".md") }

// memoryDir is the folder of Claude's own memory for project on this computer: beside the
// project's Claude sessions, else in the active account's folder.
func (s *Service) memoryDir(ctx context.Context, project string) string {
	if list, err := s.Cat.ProjectTranscripts(ctx, project); err == nil {
		for _, t := range list {
			if t.Provider == "claude" {
				return filepath.Join(filepath.Dir(t.Path), "memory")
			}
		}
	}
	if s.ClaudeProjects == nil {
		return ""
	}
	root := s.ClaudeProjects(ctx)
	if root == "" {
		return ""
	}
	return filepath.Join(root, nonAlnum.ReplaceAllString(project, "-"), "memory")
}

// syncMemory shares Claude's memory of the project (its notes between sessions) through
// .godcli/memory/claude in the project folder.
func (s *Service) syncMemory(ctx context.Context, project string) (int, error) {
	dir := s.memoryDir(ctx, project)
	if dir == "" {
		return 0, nil
	}
	shared := filepath.Join(project, ".godcli", "memory", "claude")
	if err := os.MkdirAll(shared, 0o755); err != nil {
		return 0, err
	}
	_ = os.WriteFile(filepath.Join(project, ".godcli", "memory", ".gitignore"), []byte("*\n"), 0o644)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, err
	}
	return s.syncFiles(ctx, "mem:"+strings.ToLower(project), dir, shared, isMarkdown)
}

// ---- global instructions ----

// GlobalFiles are the instructions every project of an agent reads, by agent folder:
// CLAUDE.md in Claude's, AGENTS.md in Codex's.
var GlobalFiles = map[string]string{"claude": "CLAUDE.md", "codex": "AGENTS.md"}

// ShareGlobal says whether the global instructions follow the cloud folder.
func (s *Service) ShareGlobal(ctx context.Context) bool {
	var v string
	_ = s.DB.QueryRowContext(ctx, "SELECT value FROM share_config WHERE key = 'shareGlobal'").Scan(&v)
	return v == "1"
}

// SetShareGlobal turns the sharing of the global instructions on or off; on, it syncs at once.
func (s *Service) SetShareGlobal(ctx context.Context, on bool) error {
	if !on {
		_, err := s.DB.ExecContext(ctx, "DELETE FROM share_config WHERE key = 'shareGlobal'")
		return err
	}
	if s.CloudRoot(ctx) == "" {
		return errNoCloudRoot
	}
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO share_config (key, value) VALUES ('shareGlobal', '1')
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`); err != nil {
		return err
	}
	_, err := s.SyncGlobal(ctx)
	return err
}

// SyncGlobal keeps each agent's global instructions equal to <cloud folder>/.godcli/global/<agent>/.
func (s *Service) SyncGlobal(ctx context.Context) (int, error) {
	root := s.CloudRoot(ctx)
	if root == "" || s.AgentDirs == nil {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	moved := 0
	for agent, dir := range s.AgentDirs() {
		name, ok := GlobalFiles[agent]
		if !ok || dir == "" {
			continue
		}
		shared := filepath.Join(root, ".godcli", "global", agent)
		if err := os.MkdirAll(shared, 0o755); err != nil {
			return moved, err
		}
		n, err := s.syncFiles(ctx, "global:"+agent, dir, shared, func(f string) bool { return f == name })
		moved += n
		if err != nil {
			return moved, err
		}
	}
	return moved, nil
}
