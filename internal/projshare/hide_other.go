//go:build !windows

package projshare

import "os/exec"

func hideWindow(*exec.Cmd) {}
