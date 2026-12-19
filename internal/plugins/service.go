package plugins

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Plugin statuses: what the tab and the list show.
const (
	StatusDisabled    = "disabled"
	StatusBuildNeeded = "build_needed"
	StatusReady       = "ready" // enabled, no server
	StatusBroken      = "broken"
)

// Service keeps the installed plugins under <DataDir>/plugins and their servers.
type Service struct {
	db       *sql.DB
	root     string // <DataDir>/plugins
	dataRoot string // <DataDir>/plugins-data
	trashDir string // <DataDir>/trash (not Windows)
	sign     *signer

	getenv       func(string) string
	checkURL     func(string) error
	trash        func(path, trashDir string) error
	backoff      func(attempt int) time.Duration
	gitBin       string
	gitProtocol  string
	gitTimeout   time.Duration
	buildTimeout time.Duration
	readyTimeout time.Duration

	mu        sync.Mutex
	ctx       context.Context
	busy      map[string]bool
	runners   map[string]*runner
	heads     map[string]string
	manifests map[string]Manifest
}

// New is the service over the database and the data folder (~/.godcli).
func New(db *sql.DB, dataDir string) *Service {
	return &Service{
		db: db, root: filepath.Join(dataDir, "plugins"), dataRoot: filepath.Join(dataDir, "plugins-data"), trashDir: filepath.Join(dataDir, "trash"),
		sign: newSigner(), getenv: os.Getenv, checkURL: checkSource, trash: toRecycleBin,
		backoff: func(a int) time.Duration { return time.Second << a },
		gitBin:  "git", gitProtocol: "https",
		gitTimeout: 2 * time.Minute, buildTimeout: 10 * time.Minute, readyTimeout: 30 * time.Second,
		ctx:  context.Background(),
		busy: map[string]bool{}, runners: map[string]*runner{}, heads: map[string]string{}, manifests: map[string]Manifest{},
	}
}

// Plugin is an installed plugin as the interface shows it.
type Plugin struct {
	Name        string     `json:"name"`
	DisplayName string     `json:"displayName"`
	Version     string     `json:"version"`
	Description string     `json:"description"`
	Source      string     `json:"source"`
	Enabled     bool       `json:"enabled"`
	HasServer   bool       `json:"hasServer"`
	Build       *BuildInfo `json:"build"`
	Status      string     `json:"status"`
	Error       string     `json:"error,omitempty"`
	InstalledAt time.Time  `json:"installedAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
}

// BuildInfo is a declared build: the exact command, and whether the user approved it for the current commit.
type BuildInfo struct {
	Command  []string `json:"command"`
	Approved bool     `json:"approved"`
}

type row struct {
	name, source, approved string
	enabled                bool
	installed, updated     int64
}

func (s *Service) pluginDir(name string) string { return filepath.Join(s.root, name) }

func (s *Service) rowOf(ctx context.Context, name string) (row, error) {
	var r row
	if !ValidName(name) {
		return r, errf(404, "PLUGIN_NOT_FOUND", "plugin not found")
	}
	err := s.db.QueryRowContext(ctx, `SELECT name, source, enabled, build_approved, installed_at, updated_at FROM more_plugins WHERE name = ?`, name).
		Scan(&r.name, &r.source, &r.enabled, &r.approved, &r.installed, &r.updated)
	if errors.Is(err, sql.ErrNoRows) {
		return r, errf(404, "PLUGIN_NOT_FOUND", "plugin not found")
	}
	if err != nil {
		return r, errf(500, "DB_ERROR", "database error")
	}
	return r, nil
}

// manifest is the plugin's manifest, read once after install or update.
func (s *Service) manifest(name string) (Manifest, error) {
	s.mu.Lock()
	m, ok := s.manifests[name]
	s.mu.Unlock()
	if ok {
		return m, nil
	}
	m, err := ReadManifest(s.pluginDir(name))
	if err != nil {
		return m, err
	}
	if m.Name != name {
		return Manifest{}, errf(422, "MANIFEST_INVALID", "manifest.json names another plugin")
	}
	s.mu.Lock()
	s.manifests[name] = m
	s.mu.Unlock()
	return m, nil
}

func (s *Service) forget(name string) {
	s.mu.Lock()
	delete(s.manifests, name)
	delete(s.heads, name)
	s.mu.Unlock()
}

// approval is what the database keeps for an approved build: a hash of the command and the commit.
func approval(argv []string, head string) string {
	b, _ := json.Marshal(argv)
	h := sha256.Sum256(append(append(b, 0), head...))
	return hex.EncodeToString(h[:])
}

func (s *Service) buildOK(ctx context.Context, r row, m Manifest) bool {
	return m.Build == nil || (r.approved != "" && r.approved == approval(m.Build.Command, s.head(ctx, r.name)))
}

func (s *Service) view(ctx context.Context, r row) Plugin {
	p := Plugin{Name: r.name, DisplayName: r.name, Source: r.source, Enabled: r.enabled,
		InstalledAt: time.UnixMilli(r.installed).UTC(), UpdatedAt: time.UnixMilli(r.updated).UTC()}
	m, err := s.manifest(r.name)
	if err != nil {
		p.Status, p.Error = StatusBroken, err.Error()
		return p
	}
	p.DisplayName, p.Version, p.Description, p.HasServer = m.DisplayName, m.Version, m.Description, m.Server != nil
	ok := s.buildOK(ctx, r, m)
	if m.Build != nil {
		p.Build = &BuildInfo{Command: m.Build.Command, Approved: ok}
	}
	switch {
	case !r.enabled:
		p.Status = StatusDisabled
	case !ok:
		p.Status = StatusBuildNeeded
	case m.Server == nil:
		p.Status = StatusReady
	default:
		s.mu.Lock()
		if run, ok := s.runners[r.name]; ok {
			p.Status, p.Error = run.state, run.err
		} else {
			p.Status = StateStopped
		}
		s.mu.Unlock()
	}
	return p
}

// List is every installed plugin, by name.
func (s *Service) List(ctx context.Context) ([]Plugin, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name, source, enabled, build_approved, installed_at, updated_at FROM more_plugins ORDER BY name`)
	if err != nil {
		return nil, errf(500, "DB_ERROR", "database error")
	}
	var all []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.name, &r.source, &r.enabled, &r.approved, &r.installed, &r.updated); err != nil {
			rows.Close()
			return nil, errf(500, "DB_ERROR", "database error")
		}
		all = append(all, r)
	}
	rows.Close()
	out := make([]Plugin, 0, len(all))
	for _, r := range all {
		out = append(out, s.view(ctx, r))
	}
	return out, nil
}

// Get is one installed plugin.
func (s *Service) Get(ctx context.Context, name string) (Plugin, error) {
	r, err := s.rowOf(ctx, name)
	if err != nil {
		return Plugin{}, err
	}
	return s.view(ctx, r), nil
}

// lock keeps two changes of the same plugin from running at once.
func (s *Service) lock(name string) (func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy[name] {
		return nil, errf(409, "PLUGIN_BUSY", "another change of this plugin is running")
	}
	s.busy[name] = true
	return func() {
		s.mu.Lock()
		delete(s.busy, name)
		s.mu.Unlock()
	}, nil
}

// Install clones an https git repository, checks its manifest and adds the plugin, disabled.
func (s *Service) Install(ctx context.Context, rawURL string) (Plugin, error) {
	rawURL = strings.TrimSpace(rawURL)
	if err := s.checkURL(rawURL); err != nil {
		return Plugin{}, err
	}
	if err := os.MkdirAll(s.root, 0o700); err != nil {
		return Plugin{}, errf(500, "IO_ERROR", "could not create the plugins folder")
	}
	tmp, err := os.MkdirTemp(s.root, ".install-")
	if err != nil {
		return Plugin{}, errf(500, "IO_ERROR", "could not create a temporary folder")
	}
	defer os.RemoveAll(tmp)
	repo := filepath.Join(tmp, "repo")
	if _, err := s.git(ctx, tmp, "clone", "--depth", "1", "--", rawURL, repo); err != nil {
		return Plugin{}, err
	}
	m, err := ReadManifest(repo)
	if err != nil {
		return Plugin{}, err
	}
	unlock, err := s.lock(m.Name)
	if err != nil {
		return Plugin{}, err
	}
	defer unlock()
	if _, err := s.rowOf(ctx, m.Name); err == nil {
		return Plugin{}, errf(409, "PLUGIN_EXISTS", "a plugin named %s is already installed", m.Name)
	}
	target := s.pluginDir(m.Name)
	if _, err := os.Lstat(target); err == nil {
		return Plugin{}, errf(409, "PLUGIN_EXISTS", "the folder of a plugin named %s already exists", m.Name)
	}
	if err := os.Rename(repo, target); err != nil {
		return Plugin{}, errf(500, "IO_ERROR", "could not move the plugin into place")
	}
	now := time.Now().UnixMilli()
	if _, err := s.db.ExecContext(ctx, `INSERT INTO more_plugins (name, source, enabled, build_approved, installed_at, updated_at) VALUES (?, ?, 0, '', ?, ?)`,
		m.Name, CleanURL(rawURL), now, now); err != nil {
		_ = os.RemoveAll(target)
		return Plugin{}, errf(500, "DB_ERROR", "database error")
	}
	s.forget(m.Name)
	return s.Get(ctx, m.Name)
}

// SetEnabled turns a plugin on (its server starts when its build is approved) or off (its server stops).
func (s *Service) SetEnabled(ctx context.Context, name string, enabled bool) (Plugin, error) {
	unlock, err := s.lock(name)
	if err != nil {
		return Plugin{}, err
	}
	defer unlock()
	if _, err := s.rowOf(ctx, name); err != nil {
		return Plugin{}, err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE more_plugins SET enabled = ?, updated_at = ? WHERE name = ?`, enabled, time.Now().UnixMilli(), name); err != nil {
		return Plugin{}, errf(500, "DB_ERROR", "database error")
	}
	if enabled {
		s.maybeStart(ctx, name)
	} else {
		s.stopRunner(name)
	}
	return s.Get(ctx, name)
}

// maybeStart starts the server of an enabled plugin whose build is approved.
func (s *Service) maybeStart(ctx context.Context, name string) {
	r, err := s.rowOf(ctx, name)
	if err != nil || !r.enabled {
		return
	}
	m, err := s.manifest(name)
	if err != nil || m.Server == nil || !s.buildOK(ctx, r, m) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() == nil {
		s.startLocked(name, m)
	}
}

// Update pulls the plugin's repository (fast-forward only). A declared build must be approved again.
func (s *Service) Update(ctx context.Context, name string) (Plugin, error) {
	unlock, err := s.lock(name)
	if err != nil {
		return Plugin{}, err
	}
	defer unlock()
	if _, err := s.rowOf(ctx, name); err != nil {
		return Plugin{}, err
	}
	dir := s.pluginDir(name)
	s.stopRunner(name)
	old, err := s.git(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return Plugin{}, err
	}
	_, pullErr := s.git(ctx, dir, "pull", "--ff-only")
	s.forget(name)
	if pullErr == nil {
		if _, err := s.manifest(name); err != nil {
			pullErr = err
			_, _ = s.git(ctx, dir, "reset", "--hard", old)
			s.forget(name)
		}
	}
	if pullErr != nil {
		s.maybeStart(ctx, name)
		return Plugin{}, pullErr
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE more_plugins SET build_approved = '', updated_at = ? WHERE name = ?`, time.Now().UnixMilli(), name); err != nil {
		return Plugin{}, errf(500, "DB_ERROR", "database error")
	}
	s.maybeStart(ctx, name)
	return s.Get(ctx, name)
}

// Uninstall stops the plugin and moves its folders to the Recycle Bin (elsewhere into <DataDir>/trash).
func (s *Service) Uninstall(ctx context.Context, name string) error {
	unlock, err := s.lock(name)
	if err != nil {
		return err
	}
	defer unlock()
	if _, err := s.rowOf(ctx, name); err != nil {
		return err
	}
	s.stopRunner(name)
	for _, dir := range []string{s.pluginDir(name), filepath.Join(s.dataRoot, name)} {
		if _, err := os.Lstat(dir); err == nil {
			if err := s.trash(dir, s.trashDir); err != nil {
				return errf(500, "TRASH_FAILED", "could not remove the plugin's folder")
			}
		}
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM more_plugins WHERE name = ?`, name); err != nil {
		return errf(500, "DB_ERROR", "database error")
	}
	s.forget(name)
	return nil
}

// BuildResult is how a confirmed build ended.
type BuildResult struct {
	OK       bool   `json:"ok"`
	ExitCode int    `json:"exitCode"`
	Output   string `json:"output"`
}

// Build runs the declared build once the user confirmed exactly that command.
// It is approved for the current commit only when it succeeds.
func (s *Service) Build(ctx context.Context, name string, argv []string) (BuildResult, error) {
	unlock, err := s.lock(name)
	if err != nil {
		return BuildResult{}, err
	}
	defer unlock()
	if _, err := s.rowOf(ctx, name); err != nil {
		return BuildResult{}, err
	}
	m, err := s.manifest(name)
	if err != nil {
		return BuildResult{}, err
	}
	if m.Build == nil {
		return BuildResult{}, errf(409, "NO_BUILD", "this plugin declares no build")
	}
	if !slices.Equal(argv, m.Build.Command) {
		return BuildResult{}, errf(409, "BUILD_CHANGED", "the build command is not the one shown: reload and confirm again")
	}
	s.stopRunner(name)
	cmd, err := s.command(name, argv)
	if err != nil {
		return BuildResult{}, err
	}
	bctx, cancel := context.WithTimeout(ctx, s.buildTimeout)
	defer cancel()
	out := &tail{max: 8 << 10}
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		return BuildResult{}, errf(422, "BUILD_FAILED", "could not start the build: %v", err)
	}
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	var werr error
	select {
	case werr = <-waited:
	case <-bctx.Done():
		killTree(cmd.Process)
		<-waited
		return BuildResult{ExitCode: -1, Output: out.String() + "\n[stopped: the build took more than " + s.buildTimeout.String() + "]"}, nil
	}
	res := BuildResult{OK: werr == nil, Output: out.String()}
	var ee *exec.ExitError
	switch {
	case werr == nil:
	case errors.As(werr, &ee):
		res.ExitCode = ee.ExitCode()
	default:
		res.ExitCode = -1
	}
	if !res.OK {
		return res, nil
	}
	s.forget(name)
	if _, err := s.db.ExecContext(ctx, `UPDATE more_plugins SET build_approved = ?, updated_at = ? WHERE name = ?`, approval(argv, s.head(ctx, name)), time.Now().UnixMilli(), name); err != nil {
		return res, errf(500, "DB_ERROR", "database error")
	}
	s.maybeStart(ctx, name)
	return res, nil
}

// StartEnabled starts the servers of the enabled plugins, and stops every
// server when ctx ends. Call it once, at startup.
func (s *Service) StartEnabled(ctx context.Context) {
	s.mu.Lock()
	s.ctx = ctx
	s.mu.Unlock()
	if entries, err := os.ReadDir(s.root); err == nil {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".install-") {
				_ = os.RemoveAll(filepath.Join(s.root, e.Name()))
			}
		}
	}
	go func() {
		<-ctx.Done()
		s.StopAll()
	}()
	list, err := s.List(ctx)
	if err != nil {
		return
	}
	for _, p := range list {
		if p.Enabled && p.HasServer {
			s.maybeStart(ctx, p.Name)
		}
	}
}
