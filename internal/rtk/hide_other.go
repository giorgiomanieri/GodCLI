//go:build !windows

package rtk

import "os/exec"

func hideWindow(*exec.Cmd) {}
