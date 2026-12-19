package gitcli

import (
	"os/exec"
	"syscall"
)

// HideWindow keeps a console program from flashing a window.
func HideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}
