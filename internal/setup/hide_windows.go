package setup

import (
	"os/exec"
	"syscall"
)

// hideWindow keeps the installers from showing a console window.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}
