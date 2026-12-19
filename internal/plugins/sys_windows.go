//go:build windows

package plugins

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// hideWindow keeps a plugin's programs from flashing a console window.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}

// killTree ends a process and every process it started.
func killTree(p *os.Process) {
	if p == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	tk := exec.CommandContext(ctx, "taskkill", "/T", "/F", "/PID", strconv.Itoa(p.Pid))
	hideWindow(tk)
	_ = tk.Run()
	_ = p.Kill()
}

var procSHFileOperationW = windows.NewLazySystemDLL("shell32.dll").NewProc("SHFileOperationW")

type shFileOpStruct struct {
	hwnd                  uintptr
	wFunc                 uint32
	pFrom                 *uint16
	pTo                   *uint16
	fFlags                uint16
	fAnyOperationsAborted int32
	hNameMappings         uintptr
	lpszProgressTitle     *uint16
}

// toRecycleBin moves a folder to the Windows Recycle Bin (copied from internal/agentcfg).
func toRecycleBin(path, _ string) error {
	if _, err := os.Lstat(path); err != nil {
		return err
	}
	from, err := syscall.UTF16FromString(path)
	if err != nil {
		return err
	}
	from = append(from, 0)                                 // the list ends with two NULs
	const foDelete, flags = 0x3, 0x40 | 0x10 | 0x4 | 0x400 // allow undo, no confirmation, silent, no error UI
	op := shFileOpStruct{wFunc: foDelete, pFrom: &from[0], fFlags: flags}
	r, _, _ := procSHFileOperationW.Call(uintptr(unsafe.Pointer(&op)))
	if r != 0 || op.fAnyOperationsAborted != 0 {
		return errf(500, "TRASH_FAILED", "could not move the plugin to the Recycle Bin")
	}
	return nil
}
