//go:build !windows

package browser

func exec_tasklist() (string, error) { return "", nil }
