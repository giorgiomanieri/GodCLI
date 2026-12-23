// Package browser drives a Chrome or Edge already installed on this computer,
// for the agents (through GodCLI's browser MCP server) and for the user (the
// Browser panel). Every session has its own browser process on a profile folder
// of GodCLI's (never the user's own profile), speaks the DevTools protocol on a
// random loopback port, runs one page action at a time, closes after a while
// unused and with GodCLI; on Windows a job object ends its processes even if
// GodCLI dies.
package browser

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/safepath"
)

// MaxSessions is how many sessions may run at once.
const MaxSessions = 4

// DefaultIdle closes a session nobody has used for this long.
const DefaultIdle = 30 * time.Minute

// Options are read for each new session (Idle also by the janitor).
type Options struct {
	// Visible shows the browser's window instead of running it headless.
	Visible bool
	Idle    time.Duration
}

// Manager holds the running sessions.
type Manager struct {
	dataDir string
	opts    func() Options
	// Exe is the browser to start ("" = Find's).
	Exe string
	// Bridge reaches the person's own Chrome (the extension).
	Bridge *Bridge

	// opening is held while the person's Chrome is being reached (person.go).
	opening sync.Mutex

	mu       sync.Mutex
	sessions map[string]*Session
	starting map[string]string // session id → profile ("" for a temporary one)
	closed   bool
}

var (
	allMu sync.Mutex
	all   = map[*Manager]bool{}
)

// StopAll closes the sessions of every manager (GodCLI is closing).
func StopAll() {
	allMu.Lock()
	ms := make([]*Manager, 0, len(all))
	for m := range all {
		ms = append(ms, m)
	}
	allMu.Unlock()
	for _, m := range ms {
		m.CloseAll()
	}
}

// NewManager keeps its profiles under <dataDir>/browser. Folders of temporary
// sessions left by an earlier run are removed.
func NewManager(dataDir string, opts func() Options) *Manager {
	if opts == nil {
		opts = func() Options { return Options{} }
	}
	m := &Manager{dataDir: dataDir, Bridge: &Bridge{}, opts: opts, sessions: map[string]*Session{}, starting: map[string]string{}}
	_ = os.RemoveAll(m.tempRoot())
	allMu.Lock()
	all[m] = true
	allMu.Unlock()
	return m
}

func (m *Manager) profileRoot() string { return filepath.Join(m.dataDir, "browser", "profiles") }
func (m *Manager) tempRoot() string    { return filepath.Join(m.dataDir, "browser", "sessions") }

func (m *Manager) options() Options {
	o := m.opts()
	if o.Idle <= 0 {
		o.Idle = DefaultIdle
	}
	return o
}

var profileRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)

var reservedNames = map[string]bool{"con": true, "prn": true, "aux": true, "nul": true}

// CleanProfile is a profile name as it is kept (lower case), or ErrProfileInvalid.
func CleanProfile(name string) (string, error) {
	n := strings.ToLower(strings.TrimSpace(name))
	if !profileRE.MatchString(n) || reservedNames[n] || (len(n) == 4 && (strings.HasPrefix(n, "com") || strings.HasPrefix(n, "lpt")) && n[3] >= '0' && n[3] <= '9') {
		return "", ErrProfileInvalid
	}
	return n, nil
}

// profileDir is the folder of a profile, refused when it would lead outside the profiles folder.
func (m *Manager) profileDir(name string) (string, error) {
	root := m.profileRoot()
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	realRoot, err := safepath.Real(root)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, name)
	real, err := safepath.RealPrefix(dir)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(filepath.Dir(real), realRoot) {
		return "", ErrProfileInvalid
	}
	return dir, nil
}

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "b" + hex.EncodeToString(b)
}

// trash is toTrash (a variable for the tests, which must not fill the real Recycle Bin).
var trash = toTrash

var idRE = regexp.MustCompile(`^b[0-9a-f]{12}$`)

// ValidID reports whether id has the form of a session id.
func ValidID(id string) bool { return idRE.MatchString(id) }

// Create starts a session: on the named profile (made when missing, its sign-ins
// kept), or on a temporary one deleted when it closes. owner says who asked.
func (m *Manager) Create(ctx context.Context, profile, owner string) (*Session, error) {
	name := ""
	if profile != "" {
		var err error
		if name, err = CleanProfile(profile); err != nil {
			return nil, err
		}
	}
	exe := m.Exe
	if exe == "" {
		var err error
		if exe, err = Find(); err != nil {
			return nil, err
		}
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, ErrShutdown
	}
	if len(m.sessions)+len(m.starting) >= MaxSessions {
		m.mu.Unlock()
		return nil, ErrTooMany
	}
	if name != "" && m.profileUsedLocked(name) {
		m.mu.Unlock()
		return nil, ErrProfileInUse
	}
	id := newID()
	m.starting[id] = name
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.starting, id)
		m.mu.Unlock()
	}()

	dir := filepath.Join(m.tempRoot(), id)
	if name != "" {
		var err error
		if dir, err = m.profileDir(name); err != nil {
			return nil, err
		}
	}
	opts := m.options()
	p, err := launch(ctx, exe, dir, opts.Visible)
	if err != nil {
		if name == "" {
			removeDir(dir)
		}
		return nil, err
	}
	s := newSession(id, name, owner, opts.Visible, p, dir, name == "")
	if err := s.init(ctx); err != nil {
		s.shutdown()
		return nil, errf(502, "BROWSER_START_FAILED", "the browser did not open a page: "+err.Error())
	}
	return m.admit(id, s)
}

// CreateChrome starts a session in the person's own Chrome, where they are signed in to their
// sites: in tabs of their own window, plus the tabs the person gave.
func (m *Manager) CreateChrome(ctx context.Context, owner string) (*Session, error) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, ErrShutdown
	}
	if len(m.sessions)+len(m.starting) >= MaxSessions {
		m.mu.Unlock()
		return nil, ErrTooMany
	}
	id := newID()
	m.starting[id] = ""
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.starting, id)
		m.mu.Unlock()
	}()
	if err := m.reachChrome(ctx); err != nil {
		return nil, err
	}
	ch, err := m.Bridge.open(ctx, id, owner)
	if err != nil {
		return nil, err
	}
	s := newSession(id, "", owner, true, &process{conn: newCDP(ch)}, "", false)
	s.Chrome = true
	if err := s.init(ctx); err != nil {
		s.shutdown()
		return nil, errf(502, "BROWSER_START_FAILED", "the user's Chrome did not open a page: "+err.Error())
	}
	return m.admit(id, s)
}

// admit adds a session that has started, until its browser goes away.
func (m *Manager) admit(id string, s *Session) (*Session, error) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		s.shutdown()
		return nil, ErrShutdown
	}
	m.sessions[id] = s
	m.mu.Unlock()
	go func() {
		// The browser went away by itself (the user closed its window, a crash).
		<-s.p.conn.done
		m.mu.Lock()
		if m.sessions[id] == s {
			delete(m.sessions, id)
		}
		m.mu.Unlock()
		s.shutdown()
	}()
	return s, nil
}

func (m *Manager) profileUsedLocked(name string) bool {
	for _, s := range m.sessions {
		if s.Profile == name {
			return true
		}
	}
	for _, p := range m.starting {
		if p == name {
			return true
		}
	}
	return false
}

// Get is a running session.
func (m *Manager) Get(id string) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	if s == nil {
		return nil, ErrSessionNotFound
	}
	return s, nil
}

// List describes the running sessions, oldest first.
func (m *Manager) List() []Info {
	m.mu.Lock()
	ss := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		ss = append(ss, s)
	}
	m.mu.Unlock()
	out := make([]Info, 0, len(ss))
	for _, s := range ss {
		out = append(out, s.Info())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out
}

// Close stops one session.
func (m *Manager) Close(id string) error {
	m.mu.Lock()
	s := m.sessions[id]
	delete(m.sessions, id)
	m.mu.Unlock()
	if s == nil {
		return ErrSessionNotFound
	}
	s.shutdown()
	return nil
}

// CloseAll stops every session; with closing, none starts after it.
func (m *Manager) closeAll(closing bool) {
	m.mu.Lock()
	if closing {
		m.closed = true
	}
	ss := make([]*Session, 0, len(m.sessions))
	for id, s := range m.sessions {
		ss = append(ss, s)
		delete(m.sessions, id)
	}
	m.mu.Unlock()
	var wg sync.WaitGroup
	for _, s := range ss {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.shutdown()
		}()
	}
	wg.Wait()
}

// CloseSessions stops every session (the browser was turned off); new ones may start later.
func (m *Manager) CloseSessions() { m.closeAll(false) }

// CloseAll stops every session for good (GodCLI is closing).
func (m *Manager) CloseAll() {
	m.closeAll(true)
	allMu.Lock()
	delete(all, m)
	allMu.Unlock()
}

// Run closes the sessions unused for longer than Options.Idle, and all of them when ctx ends.
func (m *Manager) Run(ctx context.Context) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			m.CloseAll()
			return
		case <-t.C:
			m.closeIdle(time.Now())
		}
	}
}

func (m *Manager) closeIdle(now time.Time) {
	idle := m.options().Idle
	m.mu.Lock()
	var stale []string
	for id, s := range m.sessions {
		if !s.busy.Load() && now.Sub(s.LastUsed()) > idle {
			stale = append(stale, id)
		}
	}
	m.mu.Unlock()
	for _, id := range stale {
		_ = m.Close(id)
	}
}

// Profile is a saved profile folder.
type Profile struct {
	Name      string    `json:"name"`
	UpdatedAt time.Time `json:"updatedAt"`
	InUse     bool      `json:"inUse"`
}

// Profiles lists the saved profiles, by name.
func (m *Manager) Profiles() ([]Profile, error) {
	entries, err := os.ReadDir(m.profileRoot())
	if os.IsNotExist(err) {
		return []Profile{}, nil
	}
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Profile{}
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || name != strings.ToLower(name) {
			continue
		}
		if _, err := CleanProfile(name); err != nil {
			continue
		}
		p := Profile{Name: name, InUse: m.profileUsedLocked(name)}
		if info, err := e.Info(); err == nil {
			p.UpdatedAt = info.ModTime().UTC()
		}
		out = append(out, p)
	}
	return out, nil
}

// DeleteProfile moves a profile that no session uses to the Recycle Bin.
func (m *Manager) DeleteProfile(name string) error {
	n, err := CleanProfile(name)
	if err != nil {
		return err
	}
	m.mu.Lock()
	used := m.profileUsedLocked(n)
	m.mu.Unlock()
	if used {
		return ErrProfileInUse
	}
	dir, err := m.profileDir(n)
	if err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return ErrProfileNotFound
	}
	if err := trash(dir); err != nil {
		return errf(500, "TRASH_FAILED", err.Error())
	}
	return nil
}

// removeDir deletes a temporary profile, waiting a little for the browser to let go of it.
func removeDir(dir string) {
	for range 20 {
		if err := os.RemoveAll(dir); err == nil {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
}
