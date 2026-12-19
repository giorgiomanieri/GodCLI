package plugins

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ManifestFile is the file at the root of every plugin.
const ManifestFile = "manifest.json"

const (
	maxManifestBytes = 64 << 10
	maxArgs          = 32
	maxArgLen        = 1024
	maxRelPath       = 200
)

var (
	nameRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	versionRe = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+-]{0,31}$`)
	programRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	segmentRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,99}$`)
)

// Manifest is a plugin's manifest.json.
type Manifest struct {
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	DisplayName string   `json:"displayName"`
	Description string   `json:"description"`
	UI          UI       `json:"ui"`
	Server      *Command `json:"server,omitempty"`
	Build       *Command `json:"build,omitempty"`
}

// UI is the folder of the plugin's page and the file the frame opens.
type UI struct {
	Dir   string `json:"dir"`
	Entry string `json:"entry"`
}

// Command is a program and its arguments, run without a shell.
type Command struct {
	Command []string `json:"command"`
}

// ValidName reports whether name can be a plugin's name.
func ValidName(name string) bool { return nameRe.MatchString(name) }

// ParseManifest reads and checks a manifest; unknown fields are refused.
func ParseManifest(data []byte) (Manifest, error) {
	var m Manifest
	if len(data) > maxManifestBytes {
		return m, errf(422, "MANIFEST_INVALID", "manifest.json is larger than %d KB", maxManifestBytes>>10)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return Manifest{}, errf(422, "MANIFEST_INVALID", "manifest.json is not valid: %v", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return Manifest{}, errf(422, "MANIFEST_INVALID", "manifest.json has data after the object")
	}
	if m.UI.Dir == "" {
		m.UI.Dir = "ui"
	}
	if m.UI.Entry == "" {
		m.UI.Entry = "index.html"
	}
	m.DisplayName = strings.TrimSpace(m.DisplayName)
	m.Description = strings.TrimSpace(m.Description)
	bad := func(format string, args ...any) (Manifest, error) {
		return Manifest{}, errf(422, "MANIFEST_INVALID", "manifest.json: "+format, args...)
	}
	switch {
	case !ValidName(m.Name):
		return bad("name must be 1-40 lowercase letters, digits or hyphens, starting with a letter or digit")
	case !versionRe.MatchString(m.Version):
		return bad("version is missing or not valid")
	case m.DisplayName == "" || utf8.RuneCountInString(m.DisplayName) > 60 || hasControl(m.DisplayName):
		return bad("displayName must be 1-60 characters")
	case utf8.RuneCountInString(m.Description) > 500 || hasControl(strings.ReplaceAll(m.Description, "\n", " ")):
		return bad("description must be at most 500 characters")
	}
	if err := checkRel(m.UI.Dir); err != nil {
		return bad("ui.dir: %v", err)
	}
	if err := checkRel(m.UI.Entry); err != nil {
		return bad("ui.entry: %v", err)
	}
	for _, c := range []struct {
		field string
		cmd   *Command
	}{{"server", m.Server}, {"build", m.Build}} {
		if c.cmd == nil {
			continue
		}
		if err := checkArgv(c.cmd.Command); err != nil {
			return bad("%s.command: %v", c.field, err)
		}
	}
	return m, nil
}

// ReadManifest reads the manifest at the root of dir: a regular file, not a link.
func ReadManifest(dir string) (Manifest, error) {
	p := filepath.Join(dir, ManifestFile)
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return Manifest{}, errf(422, "MANIFEST_MISSING", "the repository has no manifest.json at its root")
	}
	if fi.Size() > maxManifestBytes {
		return Manifest{}, errf(422, "MANIFEST_INVALID", "manifest.json is larger than %d KB", maxManifestBytes>>10)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return Manifest{}, errf(422, "MANIFEST_MISSING", "could not read manifest.json")
	}
	return ParseManifest(data)
}

// hasControl finds control characters and the ones that reorder text.
func hasControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' || (r >= '\u202a' && r <= '\u202e') || (r >= '\u2066' && r <= '\u2069') {
			return true
		}
	}
	return false
}

// checkRel accepts a relative path of plain segments separated by "/":
// no "..", no ".", no drive, no backslash, no reserved Windows names.
func checkRel(p string) error {
	if p == "" || len(p) > maxRelPath {
		return errf(422, "BAD_PATH", "must be a relative path of at most %d characters", maxRelPath)
	}
	for _, seg := range strings.Split(p, "/") {
		if !segmentRe.MatchString(seg) || strings.HasSuffix(seg, ".") || reservedName(seg) {
			return errf(422, "BAD_PATH", "%q is not a plain relative path", p)
		}
	}
	return nil
}

func reservedName(seg string) bool {
	base := strings.ToUpper(strings.SplitN(seg, ".", 2)[0])
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	return len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && base[3] >= '0' && base[3] <= '9'
}

// checkArgv: a program inside the plugin folder ("bin/server.exe", "./run")
// or a bare name looked up on PATH ("node"), then plain arguments.
func checkArgv(argv []string) error {
	if len(argv) == 0 || len(argv) > maxArgs {
		return errf(422, "BAD_COMMAND", "must have 1 to %d items", maxArgs)
	}
	for _, a := range argv {
		if len(a) > maxArgLen || strings.ContainsRune(a, 0) || !utf8.ValidString(a) {
			return errf(422, "BAD_COMMAND", "an argument is too long or not valid text")
		}
	}
	_, _, err := program(argv[0])
	return err
}

// program says whether argv[0] is a bare name for PATH (inPlugin false) or a
// path inside the plugin folder (rel, without a leading "./").
func program(p string) (rel string, inPlugin bool, err error) {
	if !strings.ContainsAny(p, "/\\") {
		if !programRe.MatchString(p) || reservedName(p) {
			return "", false, errf(422, "BAD_COMMAND", "%q is not a program name", p)
		}
		return p, false, nil
	}
	rel = strings.TrimPrefix(p, "./")
	if err := checkRel(rel); err != nil {
		return "", false, errf(422, "BAD_COMMAND", "%q must be a plain path inside the plugin folder", p)
	}
	return rel, true, nil
}
