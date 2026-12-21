//go:build !windows

package buildcheck

import "os/exec"

func hide(*exec.Cmd) {}
