package agentcfg

import (
	"path/filepath"
	"strings"

	"github.com/giorgiomanieri/godcli/internal/safepath"
)

// cleanAbs checks a path sent by the client: absolute, local (no UNC or
// device path), without "." or ".." segments. It returns it cleaned.
func cleanAbs(p string) (string, error) {
	if p == "" || len(p) > 1024 || strings.ContainsRune(p, 0) {
		return "", errInvalid("invalid path")
	}
	if strings.HasPrefix(p, "\\\\") || strings.HasPrefix(p, "//") {
		return "", errInvalid("network paths are not allowed")
	}
	if !filepath.IsAbs(p) || filepath.VolumeName(p) != "" && len(filepath.VolumeName(p)) != 2 {
		return "", errInvalid("the path must be absolute")
	}
	for _, seg := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." || seg == "." {
			return "", errInvalid("invalid path")
		}
	}
	return filepath.Clean(p), nil
}

// within reports whether child is root or inside it (paths already clean).
func within(root, child string) bool {
	rel, err := filepath.Rel(root, child)
	if err != nil {
		return false
	}
	return rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// realWithin resolves links and junctions in path (the part that exists)
// and reports whether it is still inside root, itself resolved.
func realWithin(root, path string) bool {
	r, err := safepath.Real(root)
	if err != nil {
		return false
	}
	real, err := safepath.RealPrefix(path)
	if err != nil {
		return false
	}
	return within(r, real)
}

// validName accepts names of profiles, MCP servers and skills: letters,
// digits, "-", "_" and ".", not starting with a dot, at most 64 characters.
func validName(s string) bool {
	if s == "" || len(s) > 64 || s[0] == '.' || s[0] == '-' {
		return false
	}
	for _, r := range s {
		if !(r == '-' || r == '_' || r == '.' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return !strings.Contains(s, "..")
}
