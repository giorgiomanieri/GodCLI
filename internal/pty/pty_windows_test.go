//go:build windows

package pty

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"
)

func TestStartEcho(t *testing.T) {
	term, err := Start(Options{Command: "cmd.exe", Args: []string{"/c", "echo hello"}, Cols: 100, Rows: 30})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	if term.Pid() <= 0 {
		t.Fatalf("Pid = %d", term.Pid())
	}
	if err := term.Resize(120, 40); err != nil && err != ErrClosed {
		t.Fatalf("Resize: %v", err)
	}
	out := make(chan []byte, 1)
	go func() {
		b, _ := io.ReadAll(term) // ends with EOF once the console is closed
		out <- b
	}()
	select {
	case b := <-out:
		if !bytes.Contains(b, []byte("hello")) {
			t.Fatalf("output %q lacks hello", b)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no EOF within 10s")
	}
	code, err := term.Wait()
	if err != nil || code != 0 {
		t.Fatalf("Wait = %d, %v", code, err)
	}
}

func TestResizeAndKill(t *testing.T) {
	term, err := Start(Options{Command: "cmd.exe", Args: []string{"/k"}})
	if err != nil {
		t.Fatal(err)
	}
	h := NewHub(term, HubOptions{})
	tests := []struct {
		cols, rows uint16
		wantErr    bool
	}{{80, 24, false}, {200, 60, false}, {1, 1, false}, {0, 10, true}}
	for _, tt := range tests {
		if err := term.Resize(tt.cols, tt.rows); (err != nil) != tt.wantErr {
			t.Errorf("Resize(%d,%d) = %v", tt.cols, tt.rows, err)
		}
	}
	sub, unsub := h.Subscribe()
	defer unsub()
	if _, err := term.Write([]byte("echo marker%OS%\r")); err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	deadline := time.After(10 * time.Second)
	for !strings.Contains(got.String(), "markerWindows_NT") {
		select {
		case b := <-sub.C:
			got.Write(b)
		case <-deadline:
			t.Fatalf("no echo; got %q", got.String())
		}
	}
	if err := term.Kill(); err != nil {
		t.Fatal(err)
	}
	if code, _ := term.Wait(); code != 1 {
		t.Errorf("exit code after Kill = %d, want 1", code)
	}
	select {
	case <-h.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("hub did not see EOF after kill")
	}
	if err := term.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	if err := term.Close(); err != ErrClosed {
		t.Errorf("second Close = %v, want ErrClosed", err)
	}
	if err := term.Resize(80, 24); err != ErrClosed {
		t.Errorf("Resize after Close = %v, want ErrClosed", err)
	}
}

func TestStartErrors(t *testing.T) {
	for _, opts := range []Options{{}, {Command: "no-such-program-godcli"}} {
		if term, err := Start(opts); err == nil {
			term.Close()
			t.Errorf("Start(%+v) succeeded", opts)
		}
	}
}
