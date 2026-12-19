//go:build !windows

package safepath

import "path/filepath"

// Real is where an existing path really is, links followed.
func Real(p string) (string, error) {
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", err
	}
	return filepath.Abs(r)
}
