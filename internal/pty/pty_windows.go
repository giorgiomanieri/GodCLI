//go:build windows

package pty

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// closeDrainTimeout bounds how long Close waits for ClosePseudoConsole, which
// blocks while conhost still has output that nobody reads.
const closeDrainTimeout = 2 * time.Second

// Terminal is a program running in a Windows pseudo console (ConPTY).
//
// Read and Write are safe to call from one goroutine each, concurrently with
// Resize, Wait, Kill and Close. Read returns io.EOF once the program has
// exited and its last output has been read.
type Terminal struct {
	in  *os.File // our end of the console's input
	out *os.File // our end of the console's output

	process windows.Handle
	pid     int

	mu      sync.Mutex // guards console and closed
	console windows.Handle
	closed  bool

	consoleOnce sync.Once
	consoleDone chan struct{} // closed when ClosePseudoConsole has returned

	done     chan struct{} // closed when the process has exited
	exitCode int
	waitErr  error
}

// Start runs opts.Command in a new pseudo console of opts.Cols by opts.Rows
// cells. The environment is TerminalEnv(opts.Env).
func Start(opts Options) (*Terminal, error) {
	if opts.Command == "" {
		return nil, errors.New("pty: empty command")
	}
	path := opts.Command
	if !strings.ContainsAny(path, `\/:`) {
		p, err := exec.LookPath(path)
		if err != nil {
			return nil, fmt.Errorf("pty: %w", err)
		}
		path = p
	}
	cmdLine, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{path}, opts.Args...)))
	if err != nil {
		return nil, fmt.Errorf("pty: command line: %w", err)
	}
	var dir *uint16
	if opts.Dir != "" {
		if dir, err = windows.UTF16PtrFromString(opts.Dir); err != nil {
			return nil, fmt.Errorf("pty: dir: %w", err)
		}
	}
	envBlock, err := makeEnvBlock(TerminalEnv(opts.Env))
	if err != nil {
		return nil, err
	}

	// Two anonymous pipes: the console reads inR and writes outW; we keep inW
	// and outR. The console duplicates its ends, so ours close after creation.
	var inR, inW, outR, outW windows.Handle
	if err := windows.CreatePipe(&inR, &inW, nil, 0); err != nil {
		return nil, fmt.Errorf("pty: input pipe: %w", err)
	}
	if err := windows.CreatePipe(&outR, &outW, nil, 0); err != nil {
		windows.CloseHandle(inR)
		windows.CloseHandle(inW)
		return nil, fmt.Errorf("pty: output pipe: %w", err)
	}
	cols, rows := size(opts.Cols, opts.Rows)
	var console windows.Handle
	err = windows.CreatePseudoConsole(coord(cols, rows), inR, outW, 0, &console)
	windows.CloseHandle(inR)
	windows.CloseHandle(outW)
	if err != nil {
		windows.CloseHandle(inW)
		windows.CloseHandle(outR)
		return nil, fmt.Errorf("pty: CreatePseudoConsole: %w", err)
	}
	t := &Terminal{
		in:          os.NewFile(uintptr(inW), "pty-in"),
		out:         os.NewFile(uintptr(outR), "pty-out"),
		console:     console,
		consoleDone: make(chan struct{}),
		done:        make(chan struct{}),
	}

	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		t.release()
		return nil, fmt.Errorf("pty: attribute list: %w", err)
	}
	defer attrs.Delete()
	// The attribute's value is the console handle itself, not a pointer to it.
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE,
		*(*unsafe.Pointer)(unsafe.Pointer(&console)), unsafe.Sizeof(console)); err != nil {
		t.release()
		return nil, fmt.Errorf("pty: attach console: %w", err)
	}
	var si windows.StartupInfoEx
	si.Cb = uint32(unsafe.Sizeof(si))
	// Zero std handles stop the child from inheriting ours instead of the console's.
	si.Flags = windows.STARTF_USESTDHANDLES
	si.ProcThreadAttributeList = attrs.List()
	var pi windows.ProcessInformation
	err = windows.CreateProcess(nil, cmdLine, nil, nil, false,
		windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_UNICODE_ENVIRONMENT,
		&envBlock[0], dir, &si.StartupInfo, &pi)
	if err != nil {
		t.release()
		return nil, fmt.Errorf("pty: start %s: %w", opts.Command, err)
	}
	windows.CloseHandle(pi.Thread)
	t.process = pi.Process
	t.pid = int(pi.ProcessId)
	go t.wait()
	return t, nil
}

func coord(cols, rows uint16) windows.Coord {
	return windows.Coord{X: int16(min(cols, 0x7fff)), Y: int16(min(rows, 0x7fff))}
}

// wait records the exit code, then closes the console: ConPTY keeps its output
// pipe open after the program exits, so without this Read would never end.
func (t *Terminal) wait() {
	_, err := windows.WaitForSingleObject(t.process, windows.INFINITE)
	var code uint32
	if err == nil {
		err = windows.GetExitCodeProcess(t.process, &code)
	}
	t.exitCode, t.waitErr = int(code), err
	if err != nil {
		t.exitCode = -1
	}
	close(t.done)
	t.closeConsole()
}

// closeConsole calls ClosePseudoConsole once. It may block until the remaining
// output is read, so callers that must not block run it in a goroutine.
func (t *Terminal) closeConsole() {
	t.consoleOnce.Do(func() {
		t.mu.Lock()
		c := t.console
		t.console = 0
		t.mu.Unlock()
		if c != 0 {
			windows.ClosePseudoConsole(c)
		}
		close(t.consoleDone)
	})
}

// Read reads the terminal's output, VT sequences included.
func (t *Terminal) Read(p []byte) (int, error) { return t.out.Read(p) }

// Write sends p to the program as typed input.
func (t *Terminal) Write(p []byte) (int, error) { return t.in.Write(p) }

// Resize changes the terminal size in cells. Both must be at least 1.
func (t *Terminal) Resize(cols, rows uint16) error {
	if cols == 0 || rows == 0 {
		return fmt.Errorf("pty: invalid size %dx%d", cols, rows)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || t.console == 0 {
		return ErrClosed
	}
	if err := windows.ResizePseudoConsole(t.console, coord(cols, rows)); err != nil {
		return fmt.Errorf("pty: resize: %w", err)
	}
	return nil
}

// Wait blocks until the program exits and returns its exit code.
func (t *Terminal) Wait() (int, error) {
	<-t.done
	return t.exitCode, t.waitErr
}

// Kill terminates the program with exit code 1, and those it left in its console. Killing a program that has
// already exited is not an error.
func (t *Terminal) Kill() error {
	select {
	case <-t.done:
		return nil
	default:
	}
	host := consoleHost(t.process)
	var hostHandle windows.Handle
	if host != 0 {
		hostHandle, _ = windows.OpenProcess(windows.SYNCHRONIZE, false, host)
	}
	if err := windows.TerminateProcess(t.process, 1); err != nil {
		if hostHandle != 0 {
			windows.CloseHandle(hostHandle)
		}
		select {
		case <-t.done: // exited meanwhile
			return nil
		default:
		}
		return fmt.Errorf("pty: kill: %w", err)
	}
	if hostHandle != 0 {
		go endLeftovers(host, hostHandle)
	}
	return nil
}

// Close kills the program if it still runs, closes the console and releases
// every handle. Output not yet read is lost. Calling Close again returns
// ErrClosed.
func (t *Terminal) Close() error {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return ErrClosed
	}
	t.closed = true
	t.mu.Unlock()

	err := t.Kill()
	<-t.done
	// wait() is closing the console; it blocks while output is unread, so
	// give it a moment, then close our read end to let it finish.
	select {
	case <-t.consoleDone:
	case <-time.After(closeDrainTimeout):
	}
	t.release()
	<-t.consoleDone
	return err
}

// release closes the pipes and the process handle. Start uses it on failure,
// before wait() runs, so it closes the console too.
func (t *Terminal) release() {
	t.in.Close()
	t.out.Close()
	if t.process == 0 {
		t.closeConsole()
	} else {
		windows.CloseHandle(t.process)
	}
}

// Pid returns the program's process id.
func (t *Terminal) Pid() int { return t.pid }

// makeEnvBlock encodes env as the UTF-16 block CreateProcess takes:
// "k=v\0k=v\0\0".
func makeEnvBlock(env []string) ([]uint16, error) {
	n := 1
	for _, kv := range env {
		if strings.IndexByte(kv, 0) >= 0 {
			return nil, fmt.Errorf("pty: NUL in environment entry %q", envKey(kv))
		}
		n += len(kv) + 1
	}
	block := make([]uint16, 0, n) // n is exact for ASCII; non-BMP runes grow it
	for _, kv := range env {
		for _, r := range kv {
			block = utf16.AppendRune(block, r)
		}
		block = append(block, 0)
	}
	if len(env) == 0 {
		block = append(block, 0)
	}
	return append(block, 0), nil
}
