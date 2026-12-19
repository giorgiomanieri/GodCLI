// Package safepath tells where a path really is, links followed: on Windows
// also junctions and mount points, which filepath.EvalSymlinks does not
// resolve (since Go 1.23 it leaves them as they are), and with the long names
// in place of 8.3 short ones ("GIT~1").
package safepath

import (
	"os"
	"path/filepath"
)

// Existing is the deepest part of p that exists (p itself when it does), and
// the names below it that do not exist yet.
func Existing(p string) (string, []string) {
	var rest []string
	for {
		if _, err := os.Lstat(p); err == nil {
			return p, rest
		}
		parent := filepath.Dir(p)
		if parent == p {
			return "", nil
		}
		rest = append([]string{filepath.Base(p)}, rest...)
		p = parent
	}
}

// RealPrefix is where p would really be: its deepest existing part resolved
// with Real, and the missing names joined below it.
func RealPrefix(p string) (string, error) {
	have, rest := Existing(p)
	if have == "" {
		return "", os.ErrNotExist
	}
	real, err := Real(have)
	if err != nil {
		return "", err
	}
	return filepath.Join(append([]string{real}, rest...)...), nil
}
