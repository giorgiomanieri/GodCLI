// Package envpath keeps the process PATH able to find the agent CLIs.
//
// A GodCLI started by the updater, at sign-in or by another program can get a
// PATH older than the user's: a CLI installed later, or a PATH edited since,
// would then look missing. Refresh merges the PATH Windows keeps in the
// registry (machine and user) and the folders the CLIs' installers use into
// the process PATH, so exec.LookPath and the terminals GodCLI starts find them.
package envpath

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
)

var mu sync.Mutex

// Refresh adds to PATH the folders it lacks, keeping the order of what is there.
func Refresh() {
	mu.Lock()
	defer mu.Unlock()
	cur := os.Getenv("PATH")
	reg := registryPath()
	// GODCLI_ENVPATH=noregistry leaves out the PATH kept in the registry: a test of a
	// computer with nothing installed, run on one that has things installed.
	if os.Getenv("GODCLI_ENVPATH") == "noregistry" {
		reg = nil
	}
	next := merge(cur, append(reg, knownDirs()...))
	if next != cur {
		os.Setenv("PATH", next)
	}
}

// merge appends to cur the entries of extra it does not hold (case-insensitive on Windows).
func merge(cur string, extra []string) string {
	sep := string(os.PathListSeparator)
	seen := map[string]bool{}
	var parts []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		k := key(p)
		if seen[k] {
			return
		}
		seen[k] = true
		parts = append(parts, p)
	}
	for _, p := range strings.Split(cur, sep) {
		add(p)
	}
	for _, p := range extra {
		if !filepath.IsAbs(p) {
			continue
		}
		if fi, err := os.Stat(p); err != nil || !fi.IsDir() {
			continue
		}
		add(p)
	}
	return strings.Join(parts, sep)
}

func key(p string) string {
	p = filepath.Clean(p)
	if os.PathSeparator == '\\' {
		p = strings.ToLower(p)
	}
	return p
}

// knownDirs are where the installers of Claude Code, Codex, Cursor, OpenCode,
// Node and their package managers put programs.
func knownDirs() []string {
	home, _ := os.UserHomeDir()
	var out []string
	j := func(base string, elem ...string) {
		if base != "" {
			out = append(out, filepath.Join(append([]string{base}, elem...)...))
		}
	}
	j(home, ".local", "bin")
	j(home, ".claude", "local")
	j(home, ".bun", "bin")
	j(home, ".opencode", "bin")
	j(home, ".cargo", "bin")
	j(home, "scoop", "shims")
	j(home, ".volta", "bin")
	j(os.Getenv("APPDATA"), "npm")
	j(os.Getenv("LOCALAPPDATA"), "pnpm")
	j(os.Getenv("LOCALAPPDATA"), "cursor-agent")
	j(os.Getenv("LOCALAPPDATA"), "Programs", "OpenAI", "Codex", "bin")
	j(os.Getenv("LOCALAPPDATA"), "Programs", "Git", "cmd")
	j(os.Getenv("LOCALAPPDATA"), "Microsoft", "WinGet", "Links")
	j(os.Getenv("ProgramFiles"), "nodejs")
	j(os.Getenv("ProgramFiles"), "Git", "cmd")
	if home != "" && os.PathSeparator == '/' {
		out = append(out, "/usr/local/bin", "/opt/homebrew/bin")
		j(home, ".npm-global", "bin")
	}
	return out
}
