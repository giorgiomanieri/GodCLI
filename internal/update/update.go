// Package update keeps GodCLI up to date from its GitHub releases: it checks
// for a newer version, downloads it, verifies its signature and swaps the
// executable when GodCLI closes or restarts.
package update

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// Repo is where releases are published.
	Repo         = "giorgiomanieri/GodCLI"
	latestURL    = "https://api.github.com/repos/" + Repo + "/releases/latest"
	checkEvery   = 6 * time.Hour
	maxExeSize   = 256 << 20
	maxNotesSize = 4000
)

// AssetName is the executable of this platform in a release.
func AssetName() string { return "godcli-" + runtime.GOOS + "-" + runtime.GOARCH + exeSuffix() }

func exeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

// Status is what the interface shows.
type Status struct {
	Current string `json:"current"`
	Latest  string `json:"latest,omitempty"`
	Notes   string `json:"notes,omitempty"`
	URL     string `json:"url,omitempty"`
	// State: "idle", "checking", "downloading", "ready" (verified, installed at the next start), "error".
	State     string    `json:"state"`
	Error     string    `json:"error,omitempty"`
	CheckedAt time.Time `json:"checkedAt,omitzero"`
	// Enabled is false for builds without a version (development).
	Enabled bool `json:"enabled"`
}

// Service checks and prepares updates.
type Service struct {
	current string
	dir     string // where the download waits
	exe     string // the running executable
	client  *http.Client
	key     ed25519.PublicKey
	latest  string // the releases API, replaced in tests

	mu     sync.Mutex
	status Status
	ready  string // the verified new executable
}

// New returns the service for this build's version ("dev" turns updates off).
func New(version, dataDir string) *Service {
	exe, _ := os.Executable()
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	key, _ := base64.StdEncoding.DecodeString(releaseKey)
	s := &Service{current: version, dir: filepath.Join(dataDir, "update"), exe: exe,
		client: &http.Client{Timeout: 10 * time.Minute}, key: ed25519.PublicKey(key), latest: latestURL}
	s.status = Status{Current: version, State: "idle", Enabled: parse(version) != nil}
	return s
}

// parse reads "v1.2.3" or "1.2.3"; nil when it is not a version.
func parse(v string) []int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return nil
	}
	out := make([]int, 3)
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return nil
		}
		out[i] = n
	}
	return out
}

// Newer reports whether version a is newer than b.
func Newer(a, b string) bool {
	x, y := parse(a), parse(b)
	if x == nil || y == nil {
		return false
	}
	for i := range 3 {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}

// Status returns the current state.
func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

func (s *Service) set(f func(*Status)) {
	s.mu.Lock()
	f(&s.status)
	s.mu.Unlock()
}

type release struct {
	Tag     string `json:"tag_name"`
	Body    string `json:"body"`
	HTMLURL string `json:"html_url"`
	Draft   bool   `json:"draft"`
	Pre     bool   `json:"prerelease"`
	Assets  []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
		Size int64  `json:"size"`
	} `json:"assets"`
}

// Check looks for a newer release and, when there is one, downloads and
// verifies it, ready for the next start.
func (s *Service) Check(ctx context.Context) Status {
	if !s.Status().Enabled {
		return s.Status()
	}
	s.mu.Lock()
	if s.status.State == "checking" || s.status.State == "downloading" || s.status.State == "ready" {
		st := s.status
		s.mu.Unlock()
		return st
	}
	s.status.State, s.status.Error = "checking", ""
	s.mu.Unlock()
	err := s.check(ctx)
	s.set(func(st *Status) {
		st.CheckedAt = time.Now().UTC()
		if err != nil {
			st.State, st.Error = "error", err.Error()
		} else if st.State != "ready" {
			st.State = "idle"
		}
	})
	return s.Status()
}

func (s *Service) check(ctx context.Context) error {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.latest, nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "GodCLI/"+s.current)
	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("GitHub is not reachable")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil // no release yet
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub answered %d", resp.StatusCode)
	}
	var r release
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&r); err != nil {
		return fmt.Errorf("unreadable release")
	}
	if r.Draft || r.Pre || !Newer(r.Tag, s.current) {
		s.set(func(st *Status) { st.Latest = strings.TrimPrefix(r.Tag, "v") })
		return nil
	}
	notes := r.Body
	if len(notes) > maxNotesSize {
		notes = notes[:maxNotesSize] + "…"
	}
	s.set(func(st *Status) { st.Latest, st.Notes, st.URL = strings.TrimPrefix(r.Tag, "v"), notes, r.HTMLURL })
	var exeURL, sigURL string
	for _, a := range r.Assets {
		switch a.Name {
		case AssetName():
			exeURL = a.URL
		case AssetName() + ".sig":
			sigURL = a.URL
		}
	}
	if exeURL == "" || sigURL == "" {
		return fmt.Errorf("the release has no %s for this computer", AssetName())
	}
	s.set(func(st *Status) { st.State = "downloading" })
	sig, err := s.download(ctx, sigURL, 1024)
	if err != nil {
		return err
	}
	exe, err := s.download(ctx, exeURL, maxExeSize)
	if err != nil {
		return err
	}
	if err := Verify(s.key, exe, sig); err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	next := filepath.Join(s.dir, "godcli-"+strings.TrimPrefix(r.Tag, "v")+exeSuffix())
	if err := os.WriteFile(next, exe, 0o755); err != nil {
		return err
	}
	s.mu.Lock()
	s.ready = next
	s.status.State = "ready"
	s.mu.Unlock()
	return nil
}

// Only GitHub's own hosts serve the files.
func allowedHost(u string) bool {
	for _, p := range []string{"https://github.com/", "https://objects.githubusercontent.com/", "https://release-assets.githubusercontent.com/"} {
		if strings.HasPrefix(u, p) {
			return true
		}
	}
	return false
}

func (s *Service) download(ctx context.Context, url string, limit int64) ([]byte, error) {
	if !allowedHost(url) {
		return nil, fmt.Errorf("download refused: not GitHub")
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	req.Header.Set("User-Agent", "GodCLI/"+s.current)
	client := *s.client
	client.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if len(via) > 5 || !allowedHost(r.URL.String()) {
			return errors.New("redirect refused")
		}
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download answered %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, fmt.Errorf("download failed")
	}
	return data, nil
}

// Verify checks that the release key signed the file's SHA-256 (the .sig is
// the signature in base64).
func Verify(key ed25519.PublicKey, file, sig []byte) error {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
	if err != nil || len(key) != ed25519.PublicKeySize {
		return errors.New("invalid signature")
	}
	sum := sha256.Sum256(file)
	if !ed25519.Verify(key, sum[:], raw) {
		return errors.New("the update is not signed by GodCLI: refused")
	}
	return nil
}

// Install puts the verified update in place of the running executable. The
// old one is kept beside it (".old") until the next start removes it.
func (s *Service) Install() (bool, error) {
	s.mu.Lock()
	next := s.ready
	s.mu.Unlock()
	if next == "" || s.exe == "" {
		return false, nil
	}
	old := s.exe + ".old"
	_ = os.Remove(old)
	if err := os.Rename(s.exe, old); err != nil {
		return false, fmt.Errorf("cannot replace %s: %w", s.exe, err)
	}
	if err := moveFile(next, s.exe); err != nil {
		_ = os.Rename(old, s.exe)
		return false, err
	}
	s.mu.Lock()
	s.ready = ""
	s.mu.Unlock()
	return true, nil
}

func moveFile(from, to string) error {
	if err := os.Rename(from, to); err == nil {
		return nil
	}
	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	if err := os.WriteFile(to, data, 0o755); err != nil {
		return err
	}
	return os.Remove(from)
}

// Restart installs the update and starts the new executable with args; the
// caller then closes this process.
func (s *Service) Restart(args []string) error {
	installed, err := s.Install()
	if err != nil {
		return err
	}
	if !installed {
		return errors.New("no update ready")
	}
	cmd := exec.Command(s.exe, args...)
	cmd.Env = append(os.Environ(), "GODCLI_UPDATED=1")
	return cmd.Start()
}

// Cleanup removes what the previous update left.
func (s *Service) Cleanup() {
	if s.exe != "" {
		_ = os.Remove(s.exe + ".old")
	}
}

// Run checks shortly after start and then every few hours.
func (s *Service) Run(ctx context.Context) {
	if !s.Status().Enabled {
		return
	}
	t := time.NewTimer(15 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if st := s.Check(ctx); st.State == "error" {
				slog.Info("update check failed", "error", st.Error)
			}
			t.Reset(checkEvery)
		}
	}
}
