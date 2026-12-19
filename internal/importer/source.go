// Package importer brings a user's things from CodeCLI and CloudCLI into
// GodCLI (docs/IMPORT.md). The sources are only read: their database is copied
// into a temporary folder and the copy is opened, so not even SQLite touches
// the original files.
package importer

import (
	"bufio"
	"bytes"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/safepath"
)

// Kinds of source.
const (
	KindCodeCLI  = "codecli"
	KindCloudCLI = "cloudcli"
)

const (
	maxSourceBytes = 1 << 30
	maxEnvBytes    = 64 << 10
	maxPathChars   = 1024
)

// Errors of the sources; the routes turn them into codes.
var (
	ErrPath       = errors.New("the path must be an absolute path on this computer")
	ErrNotFound   = errors.New("no CodeCLI or CloudCLI database there")
	ErrInvalid    = errors.New("this is not a CodeCLI or CloudCLI database")
	ErrTooLarge   = errors.New("the database is larger than 1 GB")
	ErrUnreadable = errors.New("the database could not be read: close CodeCLI or CloudCLI and try again")
	ErrOwnData    = errors.New("this is GodCLI's own data folder")
	ErrBusy       = errors.New("an import is already running")
	ErrCategory   = errors.New("unknown or empty list of categories")
)

// Source is a CodeCLI or CloudCLI installation found on this computer.
type Source struct {
	// Path is the folder (or file) the user chose, or the standard folder.
	Path string `json:"path"`
	Kind string `json:"kind"`
	// Database is the database file really read, EnvFile the .env next to an installation.
	Database   string `json:"database"`
	EnvFile    string `json:"envFile,omitempty"`
	Size       int64  `json:"size"`
	ModifiedAt string `json:"modifiedAt"`
	Standard   bool   `json:"standard"`

	env map[string]string
}

// Service finds the sources and imports from them into GodCLI's database.
type Service struct {
	DB      *sql.DB
	DataDir string
	// Home is the user's home folder; AppData %APPDATA% (npm's global packages), may be empty.
	Home    string
	AppData string
	Now     func() time.Time

	mu sync.Mutex
}

// New returns the service for GodCLI's database and data folder, and removes
// the temporary copies a crash may have left.
func New(db *sql.DB, dataDir string) *Service {
	home, _ := os.UserHomeDir()
	s := &Service{DB: db, DataDir: dataDir, Home: home, AppData: os.Getenv("APPDATA"), Now: time.Now}
	if old, _ := filepath.Glob(filepath.Join(dataDir, "import-*")); len(old) > 0 {
		for _, p := range old {
			if info, err := os.Lstat(p); err == nil && info.IsDir() {
				_ = os.RemoveAll(p)
			}
		}
	}
	return s
}

// standard are the places CodeCLI and CloudCLI keep their data by default.
func (s *Service) standard() []string {
	var out []string
	if s.Home != "" {
		out = append(out, filepath.Join(s.Home, ".codecli"), filepath.Join(s.Home, ".cloudcli"))
	}
	if s.AppData != "" {
		// Old CloudCLI kept auth.db in server/database inside its npm package.
		npm := filepath.Join(s.AppData, "npm", "node_modules")
		out = append(out, filepath.Join(npm, "@siteboon", "claude-code-ui"), filepath.Join(npm, "@cloudcli-ai", "cloudcli"))
	}
	return out
}

// Detect lists the installations found in the standard places, one per database.
func (s *Service) Detect() []Source {
	out := []Source{}
	seen := map[string]bool{}
	for _, p := range s.standard() {
		src, err := s.Resolve(p)
		if err != nil {
			continue
		}
		key := strings.ToLower(src.Database)
		if seen[key] {
			continue
		}
		db, cleanup, err := s.open(&src)
		if err != nil {
			continue
		}
		db.Close()
		cleanup()
		seen[key] = true
		src.Standard = true
		out = append(out, src)
	}
	return out
}

// inside reports whether p is root or lies inside it (both clean and absolute).
func inside(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func localAbs(p string) bool {
	if p == "" || len(p) > maxPathChars || strings.ContainsRune(p, 0) || !filepath.IsAbs(p) {
		return false
	}
	return !strings.HasPrefix(p, `\\`) && !strings.HasPrefix(p, "//")
}

// real is where p really is, refused when it is not on this computer or is GodCLI's data.
func (s *Service) real(p string) (string, error) {
	if !localAbs(p) {
		return "", ErrPath
	}
	r, err := safepath.Real(filepath.Clean(p))
	if err != nil {
		return "", ErrNotFound
	}
	if !localAbs(r) {
		return "", ErrPath
	}
	if s.DataDir != "" {
		own, err := safepath.RealPrefix(s.DataDir)
		if err == nil && inside(own, r) {
			return "", ErrOwnData
		}
	}
	return r, nil
}

// Resolve checks a folder or database file the user chose: an installation
// folder (with .env and server/database/auth.db), a data folder (auth.db) or
// the database itself.
func (s *Service) Resolve(p string) (Source, error) {
	p = strings.Trim(strings.TrimSpace(p), `"`)
	r, err := s.real(p)
	if err != nil {
		return Source{}, err
	}
	info, err := os.Stat(r)
	if err != nil {
		return Source{}, ErrNotFound
	}
	src := Source{Path: p}
	var candidates []string
	if info.IsDir() {
		envPath := filepath.Join(r, ".env")
		if fi, err := os.Lstat(envPath); err == nil && fi.Mode().IsRegular() {
			src.EnvFile = envPath
			src.env = readEnv(envPath)
			if dbp := src.env["DATABASE_PATH"]; dbp != "" {
				if !filepath.IsAbs(dbp) {
					dbp = filepath.Join(r, dbp)
				}
				candidates = append(candidates, dbp)
			}
		}
		candidates = append(candidates, filepath.Join(r, "auth.db"), filepath.Join(r, "server", "database", "auth.db"))
	} else {
		candidates = []string{r}
	}
	for _, c := range candidates {
		cr, err := s.real(c)
		if errors.Is(err, ErrOwnData) || errors.Is(err, ErrPath) {
			return Source{}, err
		}
		if err != nil {
			continue
		}
		fi, err := os.Stat(cr)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		if fi.Size() > maxSourceBytes {
			return Source{}, ErrTooLarge
		}
		if !sqliteHeader(cr) {
			if !info.IsDir() {
				return Source{}, ErrInvalid
			}
			continue
		}
		src.Database, src.Size = cr, fi.Size()
		src.ModifiedAt = fi.ModTime().UTC().Format(time.RFC3339)
		return src, nil
	}
	return Source{}, ErrNotFound
}

func sqliteHeader(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 16)
	if _, err := io.ReadFull(f, head); err != nil {
		return false
	}
	return string(head) == "SQLite format 3\x00"
}

// readEnv reads KEY=VALUE lines of a .env file (at most 64 KB).
func readEnv(p string) map[string]string {
	out := map[string]string{}
	f, err := os.Open(p)
	if err != nil {
		return out
	}
	defer f.Close()
	data, _ := io.ReadAll(io.LimitReader(f, maxEnvBytes))
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(strings.TrimPrefix(k, "export "))
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
			v = v[1 : len(v)-1]
		}
		if _, dup := out[k]; !dup {
			out[k] = v
		}
	}
	return out
}

// copyFile copies src (opened read-only) to dst, at most maxSourceBytes.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(in, maxSourceBytes+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > maxSourceBytes {
		err = ErrTooLarge
	}
	return err
}

// open copies the source's database (with its -wal and -journal, when there)
// into a temporary folder of GodCLI's data and opens the copy. It also tells
// CodeCLI from CloudCLI by their tables.
func (s *Service) open(src *Source) (*sql.DB, func(), error) {
	if err := os.MkdirAll(s.DataDir, 0o700); err != nil {
		return nil, nil, err
	}
	dir, err := os.MkdirTemp(s.DataDir, "import-")
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	fail := func(err error) (*sql.DB, func(), error) {
		cleanup()
		return nil, nil, err
	}
	copyPath := filepath.Join(dir, "source.db")
	if err := copyFile(src.Database, copyPath); err != nil {
		if errors.Is(err, ErrTooLarge) {
			return fail(err)
		}
		return fail(ErrUnreadable)
	}
	for _, suffix := range []string{"-wal", "-journal"} {
		side := src.Database + suffix
		if fi, err := os.Lstat(side); err == nil && fi.Mode().IsRegular() {
			if err := copyFile(side, copyPath+suffix); err != nil {
				return fail(ErrUnreadable)
			}
		}
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(copyPath)+"?_pragma=busy_timeout(2000)")
	if err != nil {
		return fail(ErrUnreadable)
	}
	db.SetMaxOpenConns(1)
	tables := map[string]bool{}
	rows, err := db.Query("SELECT name FROM sqlite_master WHERE type = 'table'")
	if err != nil {
		db.Close()
		return fail(ErrUnreadable)
	}
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil {
			tables[n] = true
		}
	}
	rows.Close()
	if rows.Err() != nil {
		db.Close()
		return fail(ErrUnreadable)
	}
	if !tables["users"] || !(tables["sessions"] || tables["projects"] || tables["user_preferences"]) {
		db.Close()
		return fail(ErrInvalid)
	}
	src.Kind = KindCloudCLI
	if tables["paired_phones"] || tables["session_handoffs"] {
		src.Kind = KindCodeCLI
	}
	return db, func() { db.Close(); cleanup() }, nil
}
