package plugins

import (
	"os"
	"path/filepath"
	"strings"
)

// confine resolves rel ("ui/app.js") inside root and refuses anything that
// leaves it: "..", absolute, drive or UNC paths, backslashes, and links whose
// target is outside root.
func confine(root, rel string) (string, error) {
	if err := checkRel(rel); err != nil {
		return "", errf(404, "NOT_FOUND", "not found")
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", errf(404, "NOT_FOUND", "not found")
	}
	real, err := filepath.EvalSymlinks(filepath.Join(realRoot, filepath.FromSlash(rel)))
	if err != nil || !within(realRoot, real) {
		return "", errf(404, "NOT_FOUND", "not found")
	}
	return real, nil
}

// within reports whether p is root or inside it (both already resolved).
func within(root, p string) bool {
	r, err := filepath.Rel(root, p)
	if err != nil || filepath.IsAbs(r) || filepath.VolumeName(r) != "" {
		return false
	}
	return r == "." || (r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)))
}

// regularIn opens rel inside root when it is a regular file.
func regularIn(root, rel string) (*os.File, os.FileInfo, error) {
	p, err := confine(root, rel)
	if err != nil {
		return nil, nil, err
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, nil, errf(404, "NOT_FOUND", "not found")
	}
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		f.Close()
		return nil, nil, errf(404, "NOT_FOUND", "not found")
	}
	return f, fi, nil
}
