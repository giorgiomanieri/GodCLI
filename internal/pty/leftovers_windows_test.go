//go:build windows

package pty

import (
	"os/exec"
	"slices"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// The programs of a terminal are told from those with a console of their own, and ended.
func TestLeftoversOfAConsole(t *testing.T) {
	term, err := Start(Options{Command: "cmd.exe", Args: []string{"/c", "ping -n 60 127.0.0.1"}})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	NewHub(term, HubOptions{})
	other := exec.Command("ping", "-n", "60", "127.0.0.1")
	other.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	defer other.Process.Kill()

	var host uint32
	var clients []uint32
	for i := 0; i < 100 && len(clients) < 2; i++ { // cmd and its ping
		time.Sleep(50 * time.Millisecond)
		if host = consoleHost(term.process); host != 0 {
			clients = consoleClients(host)
		}
	}
	if len(clients) != 2 || !slices.Contains(clients, uint32(term.Pid())) || slices.Contains(clients, uint32(other.Process.Pid)) {
		t.Fatalf("host %d, clients %v, other %d", host, clients, other.Process.Pid)
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, host)
	if err != nil {
		t.Fatal(err)
	}
	endLeftovers(host, h)
	if left := consoleClients(host); len(left) != 0 {
		t.Fatalf("left: %v", left)
	}
	p, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(other.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(p)
	if s, _ := windows.WaitForSingleObject(p, 0); s == windows.WAIT_OBJECT_0 {
		t.Fatal("a program outside the terminal was ended")
	}
}
