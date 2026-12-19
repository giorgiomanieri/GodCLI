//go:build !windows

package browser

import (
	"os/exec"
	"syscall"
)

// job is the browser's process group: closing it ends the browser and what it started.
type job struct{ pid int }

func prepare(cmd *exec.Cmd, _ bool) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

func startInJob(cmd *exec.Cmd) (*job, error) { return &job{pid: cmd.Process.Pid}, nil }

func (j *job) close() {
	if j != nil && j.pid > 0 {
		_ = syscall.Kill(-j.pid, syscall.SIGKILL)
		j.pid = 0
	}
}
