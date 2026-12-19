//go:build !windows

package pty

func keyEqual(a, b string) bool { return a == b }
