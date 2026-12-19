// Package config resolves where GodCLI keeps its data and how it listens.
package config

import (
	"fmt"
	"os"
	"path/filepath"
)

// DefaultPort is GodCLI's port: CodeCLI uses 3011, so both can run side by side.
const DefaultPort = 3021

// Config is what the process was started with.
type Config struct {
	// DataDir holds the database and everything GodCLI writes (~/.godcli).
	DataDir string
	// Addr is the address the HTTP server binds. Only this computer by default:
	// listening on the network is an explicit choice.
	Addr string
}

// Load reads the environment: GODCLI_HOME, GODCLI_PORT and GODCLI_LISTEN_LAN=1.
func Load() (Config, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Config{}, fmt.Errorf("home directory: %w", err)
	}
	dataDir := os.Getenv("GODCLI_HOME")
	if dataDir == "" {
		dataDir = filepath.Join(home, ".godcli")
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return Config{}, fmt.Errorf("data directory: %w", err)
	}
	port := DefaultPort
	if p := os.Getenv("GODCLI_PORT"); p != "" {
		if _, err := fmt.Sscanf(p, "%d", &port); err != nil || port <= 0 || port > 65535 {
			return Config{}, fmt.Errorf("GODCLI_PORT %q is not a port", p)
		}
	}
	host := "127.0.0.1"
	if os.Getenv("GODCLI_LISTEN_LAN") == "1" {
		host = "0.0.0.0"
	}
	return Config{DataDir: dataDir, Addr: fmt.Sprintf("%s:%d", host, port)}, nil
}
