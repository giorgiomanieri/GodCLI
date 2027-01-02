//go:build !windows

package desktop

import "errors"

const supported = false

var errUnsupported = errors.New("only on Windows")

// InstallDir is where GodCLI installs itself; none outside Windows.
func InstallDir() string { return "" }

// InstalledVersion is "" outside Windows.
func InstalledVersion() string { return "" }

// StartWithWindows is false outside Windows.
func (s *Service) StartWithWindows() bool { return false }

// SetStartWithWindows works only on Windows.
func (s *Service) SetStartWithWindows(bool) error { return ErrUnavailable }

// Install works only on Windows.
func (s *Service) Install() (string, error) { return "", ErrUnavailable }

// RefreshEntry does nothing outside Windows.
func (s *Service) RefreshEntry() {}

// Uninstall works only on Windows.
func Uninstall(string) error { return errUnsupported }

func reveal(string) error { return ErrUnavailable }

func pickFolder(string) (string, error) { return "", ErrUnavailable }
