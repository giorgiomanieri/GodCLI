//go:build !windows

package workspace

import "io/fs"

func hiddenAttr(fs.FileInfo) bool { return false }

func trashFunc() func(string) error { return nil }
