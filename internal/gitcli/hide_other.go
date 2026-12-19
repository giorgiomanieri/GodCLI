//go:build !windows

package gitcli

import "os/exec"

// HideWindow does nothing outside Windows.
func HideWindow(*exec.Cmd) {}
