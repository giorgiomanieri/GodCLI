//go:build windows

package pty

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Closing the console ends every program in it, except one that was just starting: it misses the
// notice and runs on, and the console's host with it, so the output never ends. The host tells
// which programs those are: a server or an app started from the terminal with a console of its
// own, or none, has another host and is left alone.

const (
	// leftoverGrace is how long the programs of a closed console have to exit by themselves.
	leftoverGrace = 500 * time.Millisecond
	// leftoverRounds bounds the looks, one each leftoverGrace: a leftover may have started another.
	leftoverRounds = 10
)

// consoleHost is the process id of the console host of a process (0: none, or unknown).
func consoleHost(process windows.Handle) uint32 {
	var v uintptr
	if err := windows.NtQueryInformationProcess(process, windows.ProcessConsoleHostProcess, unsafe.Pointer(&v), uint32(unsafe.Sizeof(v)), nil); err != nil {
		return 0
	}
	return uint32(v &^ 3) // the two low bits are flags
}

// consoleClients are the processes whose console host is host, this one excluded.
func consoleClients(host uint32) []uint32 {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)
	var out []uint32
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if e.ProcessID == 0 || e.ProcessID == host || e.ProcessID == windows.GetCurrentProcessId() {
			continue
		}
		p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, e.ProcessID)
		if err != nil {
			continue
		}
		if consoleHost(p) == host {
			out = append(out, e.ProcessID)
		}
		windows.CloseHandle(p)
	}
	return out
}

// endLeftovers waits for the host of a console being closed to exit, ending the programs that keep
// it. It takes the handle, which also keeps the host's process id from being used again.
func endLeftovers(host uint32, handle windows.Handle) {
	defer windows.CloseHandle(handle)
	for range leftoverRounds {
		if s, err := windows.WaitForSingleObject(handle, uint32(leftoverGrace.Milliseconds())); err != nil || s == windows.WAIT_OBJECT_0 {
			return
		}
		for _, pid := range consoleClients(host) {
			p, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
			if err != nil {
				continue
			}
			if consoleHost(p) == host { // still the one seen
				_ = windows.TerminateProcess(p, 1)
			}
			windows.CloseHandle(p)
		}
	}
}
