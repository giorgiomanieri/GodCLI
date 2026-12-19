//go:build windows

package procutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
)

func hide(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= 0x08000000 // CREATE_NO_WINDOW
}

func setShimCmdLine(cmd *exec.Cmd, path string, args []string) {
	comspec := os.Getenv("ComSpec")
	if comspec == "" {
		comspec = filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
	}
	cmd.Path = comspec
	cmd.Args = []string{comspec}
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: comspec + " " + shimCommandLine(path, args)}
}

// KillTree ends a started command and every process it started (a shim's cmd.exe
// would otherwise leave the real program running).
func KillTree(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	kill := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "taskkill.exe"), "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
	hide(kill)
	if err := kill.Run(); err != nil {
		return cmd.Process.Kill()
	}
	return nil
}
