package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// instanceKey names this user's GodCLI: one per data folder, so a test copy
// with its own GODCLI_HOME runs beside the real one.
func instanceKey(dataDir string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(dataDir))))
	return hex.EncodeToString(sum[:8])
}

func trayClassName(dataDir string) string { return "GodCLI-" + instanceKey(dataDir) }

// claimInstance takes the named mutex of this GodCLI; false when another one
// holds it (after waiting up to wait for it to close). release lets it go.
func claimInstance(dataDir string, wait time.Duration) (bool, func()) {
	name, _ := windows.UTF16PtrFromString(`Local\GodCLI-` + instanceKey(dataDir))
	deadline := time.Now().Add(wait)
	for {
		h, err := windows.CreateMutex(nil, false, name)
		if err == nil {
			return true, func() { windows.CloseHandle(h) }
		}
		if h != 0 {
			windows.CloseHandle(h)
		}
		if !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return true, func() {} // no mutex: better two than none
		}
		if time.Now().After(deadline) {
			return false, func() {}
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// findRunning is the hidden window of the GodCLI that runs, or 0.
func findRunning(dataDir string) uintptr {
	class, _ := windows.UTF16PtrFromString(trayClassName(dataDir))
	h, _, _ := pFindWindowW.Call(uintptr(unsafe.Pointer(class)), 0)
	return h
}

// showRunning asks the GodCLI that runs to show its window.
func showRunning(dataDir string) {
	h := findRunning(dataDir)
	if h == 0 {
		return
	}
	var pid uint32
	pGetWindowThreadProcessId.Call(h, uintptr(unsafe.Pointer(&pid)))
	// This process was just started by the user: it may hand the front to the other.
	pAllowSetForegroundWindow.Call(uintptr(pid))
	pPostMessageW.Call(h, wmShowWindow, 0, 0)
}

// closeRunning asks the GodCLI that runs to quit, and waits for it.
func closeRunning(dataDir string) {
	if h := findRunning(dataDir); h != 0 {
		pPostMessageW.Call(h, wmQuitApp, 0, 0)
	}
	if ok, release := claimInstance(dataDir, 20*time.Second); ok {
		release()
	}
}
