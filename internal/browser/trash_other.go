//go:build !windows

package browser

import "os"

// toTrash deletes a folder: there is no Recycle Bin to use here.
func toTrash(path string) error { return os.RemoveAll(path) }
