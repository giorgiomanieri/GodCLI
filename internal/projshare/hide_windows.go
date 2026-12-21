//go:build windows

package projshare

import (
	"os/exec"
	"syscall"
)

// hideWindow keeps a CLI started in the background from flashing a console window.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}
