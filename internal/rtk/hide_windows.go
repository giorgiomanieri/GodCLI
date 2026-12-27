//go:build windows

package rtk

import (
	"os"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// hideWindow keeps "--version" from flashing a console window.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}

// begun is when the hook's shell started, or this process when its parent is no shell of its own
// (one that has been running for long).
func begun(now time.Time) time.Time {
	first := now
	for _, pid := range []int{os.Getpid(), os.Getppid()} {
		if t, ok := started(pid); ok && t.Before(first) && now.Sub(t) < 5*time.Minute {
			first = t
		}
	}
	return first
}

func started(pid int) (time.Time, bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return time.Time{}, false
	}
	defer windows.CloseHandle(h)
	var created, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(h, &created, &exited, &kernel, &user) != nil {
		return time.Time{}, false
	}
	return time.Unix(0, created.Nanoseconds()), true
}
