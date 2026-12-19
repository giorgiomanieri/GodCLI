//go:build !windows

package agentcfg

import "os/exec"

func hideWindow(*exec.Cmd) {}
