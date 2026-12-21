//go:build windows

package buildcheck

import (
	"os/exec"
	"syscall"
)

// hide keeps the build from flashing a console window.
func hide(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}
