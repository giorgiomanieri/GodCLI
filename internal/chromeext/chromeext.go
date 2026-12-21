// Package chromeext holds GodCLI's Chrome extension (files/), which lets the agents work in the
// person's own Chrome, and writes it in GodCLI's data folder for Chrome to load. Beside it goes
// config.json: GodCLI's port and a secret, so the extension connects by itself, with no sign-in
// and no code, and each side can prove to the other who it is.
package chromeext

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
)

// ID is the extension's id, fixed by the "key" of its manifest.
const ID = "oeoopapljepogkodhkoomhhheljpbpdl"

// Origin is what Chrome says of a connection opened by the extension.
const Origin = "chrome-extension://" + ID

//go:embed all:files
var files embed.FS

type config struct {
	Port  int    `json:"port"`
	Token string `json:"token"`
}

// Version is the version of the files this GodCLI carries.
func Version() string {
	var m struct{ Version string }
	b, _ := files.ReadFile("files/manifest.json")
	_ = json.Unmarshal(b, &m)
	return m.Version
}

// Dir is where the extension is written.
func Dir(dataDir string) string { return filepath.Join(dataDir, "chrome-extension") }

// Installed reports whether the extension was written there.
func Installed(dataDir string) bool {
	_, err := os.Stat(filepath.Join(Dir(dataDir), "config.json"))
	return err == nil
}

// Token is the secret shared with the extension, "" when it was not written yet.
func Token(dataDir string) string {
	var c config
	b, err := os.ReadFile(filepath.Join(Dir(dataDir), "config.json"))
	if err != nil || json.Unmarshal(b, &c) != nil || len(c.Token) != 64 {
		return ""
	}
	return c.Token
}

// Install writes the extension's files (again, after an update), keeping its secret.
func Install(dataDir string, port int) error {
	dir := Dir(dataDir)
	token := Token(dataDir)
	if token == "" {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			return err
		}
		token = hex.EncodeToString(b)
	}
	err := fs.WalkDir(files, "files", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel("files", filepath.FromSlash(path))
		to := filepath.Join(dir, rel)
		if d.IsDir() {
			return os.MkdirAll(to, 0o700)
		}
		data, err := files.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(to, data, 0o600)
	})
	if err != nil {
		return err
	}
	out, _ := json.Marshal(config{Port: port, Token: token})
	return os.WriteFile(filepath.Join(dir, "config.json"), out, 0o600)
}

// Proof shows, without telling it, that a side ("server" or "extension") knows the secret.
func Proof(token, side, nonce string) string {
	m := hmac.New(sha256.New, []byte(token))
	m.Write([]byte(side + ":" + nonce))
	return hex.EncodeToString(m.Sum(nil))
}

// Nonce is a random challenge.
func Nonce() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
