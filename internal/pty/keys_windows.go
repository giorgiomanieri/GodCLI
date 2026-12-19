//go:build windows

package pty

import "strings"

func keyEqual(a, b string) bool { return strings.EqualFold(a, b) }
