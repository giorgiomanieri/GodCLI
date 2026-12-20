//go:build !windows

package chat

import "os/exec"

func hideWindow(*exec.Cmd) {}
