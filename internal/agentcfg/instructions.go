package agentcfg

import (
	"os"
	"path/filepath"
	"strings"
)

// keepGlobalInstructions makes a GodCLI profile load the person's global
// CLAUDE.md: with CLAUDE_CONFIG_DIR set Claude reads the profile's own
// CLAUDE.md instead of ~/.claude/CLAUDE.md, so the profile's file imports it,
// as Claude itself suggests. Nothing changes when the import is there.
func (s *Service) keepGlobalInstructions(a Account) {
	if a.Provider != "claude" || a.Default {
		return
	}
	global := filepath.Join(s.Dirs.ClaudeDir, "CLAUDE.md")
	if info, err := os.Stat(global); err != nil || info.IsDir() {
		return
	}
	ref := "@" + filepath.ToSlash(global)
	if home := filepath.ToSlash(s.Dirs.Home); home != "" && strings.HasPrefix(ref, "@"+home+"/") {
		ref = "@~" + strings.TrimPrefix(ref, "@"+home)
	}
	path := filepath.Join(a.Dir, "CLAUDE.md")
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == ref {
			return
		}
	}
	text := string(data)
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if text != "" {
		text += "\n"
	}
	text += "<!-- GodCLI: this profile also follows the global instructions. -->\n" + ref + "\n"
	_ = writeAtomic(path, []byte(text))
}
