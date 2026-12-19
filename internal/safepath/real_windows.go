package safepath

import (
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// Real is where an existing path really is: links, junctions and mount points
// followed, long names in place of short ones (the handle's final path).
func Real(p string) (string, error) {
	u, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return "", err
	}
	h, err := windows.CreateFile(u, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 512)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
		if err != nil {
			return "", err
		}
		if int(n) < len(buf) {
			s := windows.UTF16ToString(buf[:n])
			if strings.HasPrefix(s, `\\?\UNC\`) {
				return `\\` + s[8:], nil
			}
			return filepath.Clean(strings.TrimPrefix(s, `\\?\`)), nil
		}
		buf = make([]uint16, n+1)
	}
}
