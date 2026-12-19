package catalog

import (
	"path/filepath"

	"github.com/giorgiomanieri/godcli/internal/transcript"
)

// SetMirrors sets the folder of GodCLI's mirrors of Cursor and OpenCode sessions.
func (c *Catalog) SetMirrors(dir string) {
	c.extraMu.Lock()
	c.roots.Mirrors = dir
	c.extraMu.Unlock()
}

// MirrorPath is where the mirror of a Cursor or OpenCode session lives ("" when
// the provider is not mirrored or no mirror folder is set).
func (c *Catalog) MirrorPath(provider, sessionID string) string {
	c.extraMu.Lock()
	dir := c.roots.Mirrors
	c.extraMu.Unlock()
	if dir == "" || !transcript.IsMirrored(transcript.Provider(provider)) || !safeLeaf(sessionID) {
		return ""
	}
	return filepath.Join(dir, provider, sessionID+".jsonl")
}

// safeLeaf accepts ids that are a plain file name: letters, digits, - and _.
func safeLeaf(id string) bool {
	if id == "" || len(id) > 100 {
		return false
	}
	for _, r := range id {
		if !(r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return true
}
