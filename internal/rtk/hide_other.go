//go:build !windows

package rtk

import (
	"os/exec"
	"time"
)

func hideWindow(*exec.Cmd) {}

func begun(now time.Time) time.Time { return now }
