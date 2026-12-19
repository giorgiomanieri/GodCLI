//go:build !windows

package pty

// Terminal is a program running in a pseudo terminal. On this platform it
// cannot be created: Start always fails with ErrUnsupported.
type Terminal struct{}

// Start always returns ErrUnsupported on this platform.
func Start(opts Options) (*Terminal, error) { return nil, ErrUnsupported }

// Read returns ErrUnsupported.
func (t *Terminal) Read(p []byte) (int, error) { return 0, ErrUnsupported }

// Write returns ErrUnsupported.
func (t *Terminal) Write(p []byte) (int, error) { return 0, ErrUnsupported }

// Resize returns ErrUnsupported.
func (t *Terminal) Resize(cols, rows uint16) error { return ErrUnsupported }

// Wait returns ErrUnsupported.
func (t *Terminal) Wait() (int, error) { return -1, ErrUnsupported }

// Kill returns ErrUnsupported.
func (t *Terminal) Kill() error { return ErrUnsupported }

// Close returns ErrUnsupported.
func (t *Terminal) Close() error { return ErrUnsupported }

// Pid returns 0.
func (t *Terminal) Pid() int { return 0 }
