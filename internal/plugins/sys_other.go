//go:build !windows

package plugins

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

// hideWindow puts a plugin's programs in their own process group, so killTree reaches them all.
func hideWindow(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

// killTree ends a process and its process group.
func killTree(p *os.Process) {
	if p == nil {
		return
	}
	_ = syscall.Kill(-p.Pid, syscall.SIGKILL)
	_ = p.Kill()
}

// toRecycleBin moves a folder into <DataDir>/trash: there is no Recycle Bin here.
func toRecycleBin(path, trashDir string) error {
	if err := os.MkdirAll(trashDir, 0o700); err != nil {
		return err
	}
	return os.Rename(path, filepath.Join(trashDir, filepath.Base(path)+"-"+strconv.FormatInt(time.Now().UnixNano(), 36)))
}
