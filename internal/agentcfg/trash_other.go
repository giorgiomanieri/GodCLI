//go:build !windows

package agentcfg

import "os"

// toTrash deletes a file or folder (the interface asks first): there is no
// Recycle Bin to use here.
func toTrash(path string) error { return os.RemoveAll(path) }

// TrashName says where deleted things go.
const TrashName = "delete"
