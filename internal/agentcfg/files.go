// Package agentcfg reads and changes the configuration of the agent CLIs
// (Claude Code and Codex): accounts, permissions, MCP servers, skills, Code
// Mode and mods. Every write is atomic, keeps the keys it does not know, and
// leaves a .bak copy of the file the first time GodCLI changes it.
package agentcfg

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Error is a failure the interface can show, with a code it can test.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

func errf(status int, code, format string, args ...any) error {
	return &Error{Status: status, Code: code, Message: fmt.Sprintf(format, args...)}
}

// Common errors.
var (
	errNotFound = func(what string) error { return errf(404, "NOT_FOUND", "%s not found", what) }
	errInvalid  = func(format string, args ...any) error { return errf(400, "INVALID", format, args...) }
)

// maxConfigSize bounds the configuration files GodCLI reads.
const maxConfigSize = 16 << 20

var fileLocks sync.Map // path -> *sync.Mutex

// lockFile serialises the changes GodCLI makes to one file.
func lockFile(path string) func() {
	m, _ := fileLocks.LoadOrStore(strings.ToLower(filepath.Clean(path)), &sync.Mutex{})
	mu := m.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// readFile reads a configuration file; a missing file is (nil, nil).
func readFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxConfigSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxConfigSize {
		return nil, fmt.Errorf("%s is too large", filepath.Base(path))
	}
	return data, nil
}

// writeAtomic replaces path with data: a temporary file in the same folder,
// flushed, then renamed over it, so a crash never leaves half a file. The
// first time GodCLI changes an existing file, a copy is kept as path.bak.
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	perm := os.FileMode(0o600)
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return errf(409, "CONFIG_IS_LINK", "%s is a link: GodCLI does not change it", filepath.Base(path))
		}
		perm = info.Mode().Perm()
		if err := backupOnce(path); err != nil {
			return err
		}
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".godcli-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			tmp.Close()
			os.Remove(name)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	_ = os.Chmod(name, perm)
	if err := os.Rename(name, path); err != nil {
		return err
	}
	ok = true
	return nil
}

// credentialFiles hold sign-in tokens: no copy of them is ever left behind.
var credentialFiles = map[string]bool{".claude.json": true, "auth.json": true, ".credentials.json": true}

// backupOnce copies path to path.bak unless a copy is already there, or the
// file holds credentials. The copy is written whole or not at all.
func backupOnce(path string) error {
	if credentialFiles[strings.ToLower(filepath.Base(path))] {
		return nil
	}
	bak := path + ".bak"
	if _, err := os.Lstat(bak); err == nil {
		return nil
	}
	data, err := readFile(path)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(bak)+".godcli-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	if werr == nil {
		werr = tmp.Sync()
	}
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		_ = os.Chmod(name, 0o600)
		// Another copy may have appeared meanwhile: the first one stays.
		if _, err := os.Lstat(bak); err == nil {
			os.Remove(name)
			return nil
		}
		werr = os.Rename(name, bak)
	}
	if werr != nil {
		os.Remove(name)
	}
	return werr
}
