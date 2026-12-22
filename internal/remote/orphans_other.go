//go:build !windows

package remote

import "os/exec"

func endWithUs(*exec.Cmd) {}

func endOrphans(string, int) {}
