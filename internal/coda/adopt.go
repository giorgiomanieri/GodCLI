package coda

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Adopt moves what is left of the project's queue and turn plans in OldFolder (.codecli) into
// Folder (.godcli): the session files, progetto.json and the hidden items. A session started
// before the move still writes to the old folder; its files are moved on the next look, the newer
// copy winning. The old folders are removed once empty (a .gitignore alone counts as empty), and
// .codecli itself when nothing else is left in it, since CodeCLI may keep more there.
func Adopt(project string) {
	if !validProject(project) {
		return
	}
	old := filepath.Join(project, OldFolder)
	if info, err := os.Lstat(old); err != nil || !info.IsDir() {
		return
	}
	for _, sub := range []string{"coda", "turno"} {
		from, err := safeSub(project, filepath.Join(old, sub))
		if err != nil || from == "" {
			continue
		}
		adoptDir(project, from, sub)
	}
	removeIfEmpty(old)
}

func adoptDir(project, from, sub string) {
	entries, err := os.ReadDir(from)
	if err != nil {
		return
	}
	var to string
	for _, de := range entries {
		name := de.Name()
		src := filepath.Join(from, name)
		if de.IsDir() {
			// The hidden items: coda/nascoste/<file>.
			if sub == "coda" && name == "nascoste" {
				if inner, err := os.ReadDir(src); err == nil {
					for _, f := range inner {
						if !f.Type().IsRegular() {
							continue
						}
						if to == "" {
							if to = ensureSub(project, filepath.Join(project, Folder, sub)); to == "" {
								return
							}
						}
						dst := filepath.Join(to, "nascoste")
						if os.MkdirAll(dst, 0o755) == nil {
							moveNewer(filepath.Join(src, f.Name()), filepath.Join(dst, f.Name()))
						}
					}
				}
				removeIfEmpty(src)
			}
			continue
		}
		if !de.Type().IsRegular() || !strings.HasSuffix(name, ".json") {
			continue
		}
		if name != ProjectFile && !ValidStem(strings.TrimSuffix(name, ".json")) {
			continue
		}
		if to == "" {
			if to = ensureSub(project, filepath.Join(project, Folder, sub)); to == "" {
				return
			}
		}
		moveNewer(src, filepath.Join(to, name))
	}
	removeIfEmpty(from)
}

// moveNewer moves src to dst unless dst is newer, in which case src is dropped.
func moveNewer(src, dst string) {
	s, err := os.Stat(src)
	if err != nil {
		return
	}
	if d, err := os.Stat(dst); err == nil && !s.ModTime().After(d.ModTime()) {
		_ = os.Remove(src)
		return
	}
	if err := os.Rename(src, dst); err != nil {
		// Across volumes, or dst locked: copy, then drop the old one.
		if b, err := os.ReadFile(src); err == nil && os.WriteFile(dst, b, 0o644) == nil {
			_ = os.Remove(src)
		}
	}
}

// removeIfEmpty removes dir when it holds nothing but a .gitignore.
func removeIfEmpty(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, de := range entries {
		if de.Name() != ".gitignore" {
			return
		}
	}
	_ = os.Remove(filepath.Join(dir, ".gitignore"))
	if err := os.Remove(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return
	}
}
