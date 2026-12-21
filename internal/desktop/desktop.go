// Package desktop is what GodCLI does as a Windows program (docs/SETTINGS.md):
// installing itself for the current user, starting with Windows, showing
// files in Explorer and notifying from the tray.
package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

var (
	// ErrAlreadyInstalled: the running program is the installed copy.
	ErrAlreadyInstalled = errors.New("GodCLI is already installed")
	// ErrUnavailable: not the window on Windows (--server, or another system).
	ErrUnavailable = errors.New("only in the GodCLI window on Windows")
	// ErrNotFound: the file or folder to show does not exist.
	ErrNotFound = errors.New("the file or folder does not exist")
	// ErrBadPath: not an absolute path.
	ErrBadPath = errors.New("not an absolute path")
)

// Info is GET /api/desktop.
type Info struct {
	Available        bool   `json:"available"`
	Version          string `json:"version"`
	Installed        bool   `json:"installed"`
	InstallDir       string `json:"installDir"`
	StartWithWindows bool   `json:"startWithWindows"`
}

// ExeName is the program's name in the install folder.
const ExeName = "godcli.exe"

// Service is the program on this computer.
type Service struct {
	version   string
	available bool
	exe       string

	mu       sync.Mutex
	relaunch func(exe string)
}

// New returns the service; available is true for the window on Windows.
func New(version string, available bool) *Service {
	exe, _ := os.Executable()
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	return &Service{version: version, available: available && supported, exe: exe}
}

// Available reports whether the desktop features work here.
func (s *Service) Available() bool { return s.available }

// Exe is the running executable.
func (s *Service) Exe() string { return s.exe }

// SetRelaunch sets how GodCLI closes and starts again from another executable.
func (s *Service) SetRelaunch(f func(exe string)) {
	s.mu.Lock()
	s.relaunch = f
	s.mu.Unlock()
}

// Relaunch closes GodCLI and starts exe in its place.
func (s *Service) Relaunch(exe string) {
	s.mu.Lock()
	f := s.relaunch
	s.mu.Unlock()
	if f != nil {
		f(exe)
	}
}

// Installed reports whether the running program is the installed copy.
func (s *Service) Installed() bool {
	dir := InstallDir()
	return dir != "" && s.exe != "" && strings.EqualFold(filepath.Clean(filepath.Dir(s.exe)), filepath.Clean(dir))
}

// Info is what the interface shows.
func (s *Service) Info() Info {
	return Info{Available: s.available, Version: s.version, Installed: s.Installed(), InstallDir: InstallDir(),
		StartWithWindows: s.StartWithWindows()}
}

// PickFolder shows the system's "choose a folder" window, opened at start; "" when cancelled.
func (s *Service) PickFolder(start string) (string, error) {
	if !s.available {
		return "", ErrUnavailable
	}
	return pickFolder(start)
}

// Reveal shows a file or folder in Explorer, selected and never opened.
func (s *Service) Reveal(path string) error {
	if !s.available {
		return ErrUnavailable
	}
	// ~ is the user's folder: chat paths often start there.
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, path[1:])
		}
	}
	if path == "" || !filepath.IsAbs(path) || strings.ContainsAny(path, "\"\x00\r\n") {
		return ErrBadPath
	}
	path = filepath.Clean(path)
	if _, err := os.Stat(path); err != nil {
		return ErrNotFound
	}
	return reveal(path)
}
