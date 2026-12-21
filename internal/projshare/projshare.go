// Package projshare keeps a project's conversations inside the project folder, in
// .godcli/sessions, so that another GodCLI with the same folder (a Dropbox, OneDrive or
// Google Drive folder synced on two computers) sees them and can go on with them.
//
// Each session is two files there: <provider>/<id>.jsonl, a copy of its transcript, and
// <provider>/<id>.json, its manifest (the project folder on the computer that wrote it, the
// copy's SHA-256, the name, favourite mark, trash and parent the user gave the session).
// Paths inside a transcript name the project folder of the computer that wrote it: a copy
// brought here has them changed to this computer's folder.
//
// Every round compares three things per session: the local transcript, the shared copy, and
// what this computer last synced (table share_sessions). Only the side that changed is
// copied; when both changed and neither contains the other, nothing is lost: the shared
// version comes here as a new session, named after the other computer, and this one's
// version goes to the shared folder.
package projshare

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/sidebar"
	"github.com/giorgiomanieri/godcli/internal/transcript"
)

// Dir is where a project keeps its shared sessions, under the project folder.
const Dir = ".godcli/sessions"

// maxTranscript bounds the transcripts copied either way.
const maxTranscript = 512 << 20

// Catalog is what projshare needs of catalog.Catalog.
type Catalog interface {
	Projects(ctx context.Context) ([]catalog.Project, error)
	ProjectTranscripts(ctx context.Context, folder string) ([]catalog.Transcript, error)
	IndexFile(ctx context.Context, path string) error
	SetSession(ctx context.Context, provider, id string, p catalog.SessionPatch) (catalog.Session, error)
}

// Nests is what projshare needs of sidebar.Store.
type Nests interface {
	Nests(ctx context.Context) ([]sidebar.Nest, error)
	SetParent(ctx context.Context, child, parent sidebar.Ref) error
	Unnest(ctx context.Context, child sidebar.Ref) error
}

// Service syncs the projects that share their sessions.
type Service struct {
	DB   *sql.DB
	Cat  Catalog
	Side Nests
	// Running reports a session open in a terminal here: its transcript is not replaced.
	Running func(provider, id string) bool
	// Busy: the session is mid-turn, its agent may be writing; a copy to the cloud waits for it.
	Busy func(provider, id string) bool
	// BusyWait: how long a copy waits for the agents to finish (10 minutes when zero).
	BusyWait time.Duration
	// ClaudeProjects and CodexSessions are where a session new to this computer is written
	// (the active account's folders).
	ClaudeProjects func(ctx context.Context) string
	CodexSessions  func(ctx context.Context) string
	// Machine names this computer in the manifests it writes.
	Machine string
	// AssetsDir is GodCLI's folder of chat attachments on this computer ("" : attachments not shared).
	AssetsDir string
	// AgentDirs are the folders holding each agent's global instructions ("claude", "codex").
	AgentDirs func() map[string]string

	mu   sync.Mutex
	last map[string]Report
}

// Report is what one sync of a project did.
type Report struct {
	At        time.Time `json:"at"`
	Exported  int       `json:"exported"`
	Imported  int       `json:"imported"`
	Conflicts int       `json:"conflicts"`
	// Waiting are shared copies not complete yet (the cloud still syncing them) or sessions open here.
	Waiting int `json:"waiting"`
	// Memory is how many files of Claude's memory of the project moved.
	Memory int      `json:"memory"`
	Errors []string `json:"errors,omitempty"`
}

// Status is a project's sharing as the interface shows it.
type Status struct {
	Path    string `json:"path"`
	Enabled bool   `json:"enabled"`
	// Found: the project folder already holds shared sessions (from this or another computer).
	Found bool    `json:"found"`
	Count int     `json:"count"`
	Last  *Report `json:"last,omitempty"`
	// AssetsAlways: chat attachments go into the project folder without asking.
	AssetsAlways bool `json:"assetsAlways"`
}

// Ref names a session in a manifest.
type Ref struct {
	Provider string `json:"provider"`
	ID       string `json:"id"`
}

// Meta is what the user chose for a session.
type Meta struct {
	Title    string `json:"title,omitempty"`
	Pinned   bool   `json:"pinned,omitempty"`
	Archived bool   `json:"archived,omitempty"`
	Parent   *Ref   `json:"parent,omitempty"`
}

func (m Meta) sha() string {
	b, _ := json.Marshal(m)
	return hashOf(b)
}

// Manifest describes one shared session.
type Manifest struct {
	Version  int    `json:"version"`
	Provider string `json:"provider"`
	ID       string `json:"id"`
	// Root is the project folder on the computer that wrote the copy.
	Root string `json:"root"`
	// Rel is, for Codex, the rollout's path under its sessions folder (YYYY/MM/DD/rollout-….jsonl).
	Rel     string `json:"rel,omitempty"`
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
	Meta    Meta   `json:"meta"`
	MetaSHA string `json:"metaSha"`
	Machine string `json:"machine"`
	Updated string `json:"updatedAt"`
	// Assets is the attachments folder of the computer that wrote the copy.
	Assets string `json:"assets,omitempty"`
}

var errNoCloudRoot = errors.New("choose the cloud folder first")

var (
	validID  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{7,99}$`)
	codexRel = regexp.MustCompile(`^\d{4}/\d{2}/\d{2}/rollout-[A-Za-z0-9._-]+\.jsonl$`)
	nonAlnum = regexp.MustCompile(`[^a-zA-Z0-9]`)
)

func validProvider(p string) bool { return p == "claude" || p == "codex" }

func hashOf(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// ---- which projects share ----

// sharedDir is the folder of a project's shared sessions.
func sharedDir(project string) string { return filepath.Join(project, filepath.FromSlash(Dir)) }

// Enabled says whether project shares its sessions: as the user chose here, else when its
// folder already holds shared sessions (put there by another computer), lies in the cloud
// folder chosen in the settings, or every project shares.
func (s *Service) Enabled(ctx context.Context, project string) bool {
	var mode string
	if err := s.DB.QueryRowContext(ctx, "SELECT mode FROM share_projects WHERE path = ?", cleanPath(project)).Scan(&mode); err == nil {
		return mode == "on"
	}
	if info, err := os.Stat(sharedDir(project)); err == nil && info.IsDir() {
		return true
	}
	root := s.CloudRoot(ctx)
	return root != "" && inside(root, project) || s.ShareAll(ctx)
}

// ShareAll says whether every project shares its sessions unless turned off by hand.
func (s *Service) ShareAll(ctx context.Context) bool {
	var v string
	_ = s.DB.QueryRowContext(ctx, "SELECT value FROM share_config WHERE key = 'shareAll'").Scan(&v)
	return v == "1"
}

// SetShareAll makes every project share its sessions (a project turned off by hand stays off).
func (s *Service) SetShareAll(ctx context.Context, on bool) error {
	if !on {
		_, err := s.DB.ExecContext(ctx, "DELETE FROM share_config WHERE key = 'shareAll'")
		return err
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO share_config (key, value) VALUES ('shareAll', '1')
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`)
	return err
}

// CloudRoot is the cloud folder whose projects share their sessions by themselves ("" for none).
func (s *Service) CloudRoot(ctx context.Context) string {
	var v string
	_ = s.DB.QueryRowContext(ctx, "SELECT value FROM share_config WHERE key = 'cloudRoot'").Scan(&v)
	return v
}

// SetCloudRoot chooses the cloud folder ("" for none).
func (s *Service) SetCloudRoot(ctx context.Context, root string) error {
	root = cleanPath(root)
	if root == "" {
		_, err := s.DB.ExecContext(ctx, "DELETE FROM share_config WHERE key = 'cloudRoot'")
		return err
	}
	if !filepath.IsAbs(root) {
		return errors.New("the cloud folder must be an absolute path")
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return errors.New("the cloud folder cannot be read")
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO share_config (key, value) VALUES ('cloudRoot', ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, root)
	return err
}

// inside says whether path is root or lies under it (letter case ignored, as on Windows and macOS).
func inside(root, path string) bool {
	r := strings.ToLower(filepath.Clean(root))
	p := strings.ToLower(filepath.Clean(path))
	if p == r {
		return true
	}
	if !strings.HasSuffix(r, string(filepath.Separator)) {
		r += string(filepath.Separator)
	}
	return strings.HasPrefix(p, r)
}

// SetEnabled turns sharing on or off for project; on, it syncs at once. A project outside the
// cloud folder is first copied into it, and goes on there (CopyToCloud): Status.Path is the copy.
func (s *Service) SetEnabled(ctx context.Context, project string, on bool) (Status, error) {
	return s.SetEnabledCopy(ctx, project, on, false)
}

// SetEnabledCopy is SetEnabled; all copies to the cloud also what git ignores (builds, node_modules).
func (s *Service) SetEnabledCopy(ctx context.Context, project string, on, all bool) (Status, error) {
	project = cleanPath(project)
	if !filepath.IsAbs(project) {
		return Status{}, errors.New("the project must be an absolute path")
	}
	if info, err := os.Stat(project); err != nil || !info.IsDir() {
		return Status{}, errors.New("the project folder cannot be read")
	}
	if on {
		if err := s.waitIdle(ctx, project); err != nil {
			return Status{}, err
		}
		s.mu.Lock()
		to, err := s.copyToCloud(ctx, project, s.CloudRoot(ctx), all)
		s.mu.Unlock()
		if err != nil {
			return Status{}, &CopyError{Err: err}
		}
		project = to
	}
	mode := "off"
	if on {
		mode = "on"
	}
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO share_projects (path, mode, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(path) DO UPDATE SET mode = excluded.mode, updated_at = excluded.updated_at`, project, mode, time.Now().Unix()); err != nil {
		return Status{}, err
	}
	if on {
		if _, err := s.SyncProject(ctx, project); err != nil {
			return s.Status(ctx, project), err
		}
	}
	return s.Status(ctx, project), nil
}

// Status is project's sharing now.
func (s *Service) Status(ctx context.Context, project string) Status {
	project = cleanPath(project)
	st := Status{Path: project, Enabled: s.Enabled(ctx, project), AssetsAlways: s.AssetsAlways(ctx, project)}
	if info, err := os.Stat(sharedDir(project)); err == nil && info.IsDir() {
		st.Found = true
		st.Count = len(readManifests(sharedDir(project)))
	}
	s.mu.Lock()
	if r, ok := s.last[project]; ok {
		st.Last = &r
	}
	s.mu.Unlock()
	return st
}

// AssetsAlways says whether the project's chat attachments are copied into it without asking.
func (s *Service) AssetsAlways(ctx context.Context, project string) bool {
	var v string
	_ = s.DB.QueryRowContext(ctx, "SELECT assets FROM share_projects WHERE path = ?", cleanPath(project)).Scan(&v)
	return v == "always"
}

// SetAssetsAlways chooses whether a shared project's attachments are copied without asking.
func (s *Service) SetAssetsAlways(ctx context.Context, project string, always bool) error {
	project = cleanPath(project)
	if !s.Enabled(ctx, project) {
		return errors.New("the project is not shared")
	}
	v := "ask"
	if always {
		v = "always"
	}
	// A shared project with no row of its own (cloud folder, share all) gets one, shared.
	_, err := s.DB.ExecContext(ctx, `INSERT INTO share_projects (path, mode, updated_at, assets) VALUES (?, 'on', ?, ?)
		ON CONFLICT(path) DO UPDATE SET assets = excluded.assets, updated_at = excluded.updated_at`, project, time.Now().Unix(), v)
	return err
}

// SharedProjects lists the known projects that share their sessions.
func (s *Service) SharedProjects(ctx context.Context) []string {
	list, err := s.Cat.Projects(ctx)
	if err != nil {
		return nil
	}
	var out []string
	for _, p := range list {
		if s.Enabled(ctx, p.Path) {
			out = append(out, p.Path)
		}
	}
	return out
}

// Run syncs every sharing project now and then every interval until ctx ends.
func (s *Service) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		for _, p := range s.SharedProjects(ctx) {
			if ctx.Err() != nil {
				return
			}
			if r, err := s.SyncProject(ctx, p); err != nil {
				slog.Warn("project sharing", "project", p, "err", err)
			} else if r.Exported+r.Imported+r.Conflicts > 0 {
				slog.Info("project sharing", "project", p, "exported", r.Exported, "imported", r.Imported, "conflicts", r.Conflicts)
			}
		}
		if s.ShareGlobal(ctx) {
			if _, err := s.SyncGlobal(ctx); err != nil {
				slog.Warn("global instructions sharing", "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func cleanPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return p
	}
	return filepath.Clean(p)
}

// ---- one sync ----

type key struct{ provider, id string }

type state struct {
	sharedSHA  string
	localSize  int64
	localMtime int64
	metaSHA    string
}

type local struct {
	catalog.Transcript
	size, mtime int64
	meta        Meta
}

// SyncProject brings the project's shared folder and this computer's sessions up to date with each other.
func (s *Service) SyncProject(ctx context.Context, project string) (Report, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	project = cleanPath(project)
	rep := Report{At: time.Now()}
	defer func() {
		if s.last == nil {
			s.last = map[string]Report{}
		}
		s.last[project] = rep
	}()
	dir := sharedDir(project)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return rep, err
	}
	// Conversations are private: never into the project's git repository by mistake.
	if _, err := os.Stat(filepath.Join(dir, ".gitignore")); err != nil {
		_ = os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("*\n"), 0o644)
	}
	shared := readManifests(dir)

	parents := map[key]*Ref{}
	if s.Side != nil {
		if nests, err := s.Side.Nests(ctx); err == nil {
			for _, n := range nests {
				parents[key{n.Provider, n.ID}] = &Ref{Provider: n.Parent.Provider, ID: n.Parent.ID}
			}
		}
	}
	list, err := s.Cat.ProjectTranscripts(ctx, project)
	if err != nil {
		return rep, err
	}
	locals := map[key]*local{}
	for _, t := range list {
		info, err := os.Stat(t.Path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		l := &local{Transcript: t, size: info.Size(), mtime: info.ModTime().UnixNano()}
		l.meta = Meta{Title: t.CustomTitle, Pinned: t.Pinned, Archived: t.Archived, Parent: parents[key{t.Provider, t.ID}]}
		locals[key{t.Provider, t.ID}] = l
	}
	states := s.loadStates(ctx, project)

	keys := map[key]bool{}
	for k := range locals {
		keys[k] = true
	}
	for k := range shared {
		keys[k] = true
	}
	ordered := make([]key, 0, len(keys))
	for k := range keys {
		ordered = append(ordered, k)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].provider+ordered[i].id < ordered[j].provider+ordered[j].id })

	// Metadata waits for the transcripts: a parent may come in this same round.
	var applyMeta []key
	for _, k := range ordered {
		if ctx.Err() != nil {
			return rep, ctx.Err()
		}
		l, hasL := locals[k]
		m, hasS := shared[k]
		r, hasR := states[k]
		var err error
		switch {
		case hasL && !hasS:
			err = s.export(ctx, project, dir, l, &rep)
		case !hasL && hasS:
			if hasR {
				continue // deleted here: neither brought back nor deleted for the others
			}
			var imported bool
			imported, err = s.importNew(ctx, project, dir, m, locals, &rep)
			if imported {
				applyMeta = append(applyMeta, k)
			}
		default:
			err = s.both(ctx, project, dir, l, m, r, hasR, &rep, &applyMeta)
		}
		if err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("%s %s: %v", k.provider, k.id, err))
		}
	}
	// Claude's memory of the project goes with its conversations.
	if n, err := s.syncMemory(ctx, project); err != nil {
		rep.Errors = append(rep.Errors, "memory: "+err.Error())
	} else {
		rep.Memory = n
	}
	// The metadata of the sessions brought here, now that all of them are.
	if len(applyMeta) > 0 {
		shared = readManifests(dir)
		known := map[key]bool{}
		if list, err := s.Cat.ProjectTranscripts(ctx, project); err == nil {
			for _, t := range list {
				known[key{t.Provider, t.ID}] = true
			}
		}
		for _, k := range applyMeta {
			if m, ok := shared[k]; ok {
				s.applyMeta(ctx, project, m, known)
			}
		}
	}
	return rep, nil
}

// both handles a session found here and in the shared folder.
func (s *Service) both(ctx context.Context, project, dir string, l *local, m Manifest, r state, hasR bool, rep *Report, applyMeta *[]key) error {
	k := key{l.Provider, l.ID}
	localChanged := !hasR || r.localSize != l.size || r.localMtime != l.mtime
	sharedChanged := !hasR || r.sharedSHA != m.SHA256
	// The metadata: the side that changed since the last sync wins; both, this computer.
	localMeta := l.meta.sha()
	metaFromShared := localMeta != m.MetaSHA && hasR && r.metaSHA == localMeta && r.metaSHA != m.MetaSHA
	switch {
	case !localChanged && !sharedChanged:
		if localMeta == m.MetaSHA {
			if r.metaSHA != localMeta {
				s.saveState(ctx, project, k, state{r.sharedSHA, r.localSize, r.localMtime, localMeta})
			}
			return nil
		}
		if metaFromShared {
			*applyMeta = append(*applyMeta, k)
			return nil
		}
		return s.writeManifest(ctx, project, dir, l, m, r)
	case localChanged && !sharedChanged:
		if metaFromShared {
			*applyMeta = append(*applyMeta, k)
		}
		return s.export(ctx, project, dir, l, rep)
	case !localChanged && sharedChanged:
		if s.Running != nil && s.Running(l.Provider, l.ID) {
			rep.Waiting++
			return nil
		}
		data, ok := readShared(dir, m)
		if !ok {
			rep.Waiting++
			return nil
		}
		if err := s.writeLocal(ctx, project, l.Path, m, data, true); err != nil {
			return err
		}
		rep.Imported++
		if localMeta != m.MetaSHA && (!hasR || r.metaSHA == localMeta) {
			*applyMeta = append(*applyMeta, k)
		}
		return nil
	}
	// Both changed (or never synced here): compare the conversations themselves.
	data, ok := readShared(dir, m)
	if !ok {
		rep.Waiting++
		return nil
	}
	mine, _, err := readLocal(l.Path)
	if err != nil {
		return err
	}
	theirs := replacePath(data, m.Root, project)
	switch {
	case bytes.Equal(mine, theirs):
		if localMeta != m.MetaSHA {
			return s.writeManifest(ctx, project, dir, l, m, state{m.SHA256, l.size, l.mtime, r.metaSHA})
		}
		s.saveState(ctx, project, k, state{m.SHA256, l.size, l.mtime, localMeta})
		return nil
	case bytes.HasPrefix(mine, theirs):
		return s.export(ctx, project, dir, l, rep)
	case bytes.HasPrefix(theirs, mine):
		if s.Running != nil && s.Running(l.Provider, l.ID) {
			rep.Waiting++
			return nil
		}
		if err := s.writeLocal(ctx, project, l.Path, m, data, true); err != nil {
			return err
		}
		rep.Imported++
		if !hasR && localMeta != m.MetaSHA && l.meta == (Meta{}) {
			*applyMeta = append(*applyMeta, k)
		}
		return nil
	}
	// Two different continuations: theirs becomes a session of its own here, ours the shared one.
	if err := s.forkTheirs(ctx, project, m, theirs); err != nil {
		return err
	}
	rep.Conflicts++
	return s.export(ctx, project, dir, l, rep)
}

// export writes the local transcript and its manifest to the shared folder.
func (s *Service) export(ctx context.Context, project, dir string, l *local, rep *Report) error {
	data, info, err := readLocal(l.Path)
	if err != nil {
		return err
	}
	m := Manifest{Version: 1, Provider: l.Provider, ID: l.ID, Root: project, SHA256: hashOf(data), Size: int64(len(data)),
		Meta: l.meta, MetaSHA: l.meta.sha(), Machine: s.Machine, Updated: time.Now().UTC().Format(time.RFC3339), Assets: s.AssetsDir}
	if l.Provider == "codex" {
		if rel, err := filepath.Rel(transcript.CodexSessionsRoot(l.Path), l.Path); err == nil && codexRel.MatchString(filepath.ToSlash(rel)) {
			m.Rel = filepath.ToSlash(rel)
		}
	}
	base := filepath.Join(dir, l.Provider, l.ID)
	if err := writeAtomic(base+".jsonl", data); err != nil {
		return err
	}
	if err := writeJSON(base+".json", m); err != nil {
		return err
	}
	s.saveState(ctx, project, key{l.Provider, l.ID}, state{m.SHA256, info.Size(), info.ModTime().UnixNano(), m.MetaSHA})
	rep.Exported++
	return nil
}

// writeManifest rewrites only the manifest, with this computer's metadata.
func (s *Service) writeManifest(ctx context.Context, project, dir string, l *local, m Manifest, r state) error {
	m.Meta = l.meta
	m.MetaSHA = l.meta.sha()
	m.Machine = s.Machine
	m.Updated = time.Now().UTC().Format(time.RFC3339)
	if err := writeJSON(filepath.Join(dir, l.Provider, l.ID+".json"), m); err != nil {
		return err
	}
	r.metaSHA = m.MetaSHA
	if r.sharedSHA == "" {
		r.sharedSHA = m.SHA256
	}
	s.saveState(ctx, project, key{l.Provider, l.ID}, r)
	return nil
}

// importNew brings a shared session that this computer never had.
func (s *Service) importNew(ctx context.Context, project, dir string, m Manifest, locals map[key]*local, rep *Report) (bool, error) {
	data, ok := readShared(dir, m)
	if !ok {
		rep.Waiting++
		return false, nil
	}
	target, err := s.newPath(ctx, project, m.Provider, m.ID, m.Rel, locals)
	if err != nil {
		return false, err
	}
	if err := s.writeLocal(ctx, project, target, m, data, false); err != nil {
		return false, err
	}
	rep.Imported++
	return true, nil
}

// writeLocal writes the shared copy, with this computer's project folder, at path, and records it.
func (s *Service) writeLocal(ctx context.Context, project, path string, m Manifest, data []byte, replace bool) error {
	if !replace {
		if _, err := os.Stat(path); err == nil {
			return fmt.Errorf("%s exists already", filepath.Base(path))
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	out := replacePath(data, m.Root, project)
	if m.Assets != "" && s.AssetsDir != "" {
		s.receiveAssets(project)
		out = replacePath(out, m.Assets, s.AssetsDir)
	}
	if err := writeAtomic(path, out); err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if err := s.Cat.IndexFile(ctx, path); err != nil {
		return err
	}
	k := key{m.Provider, m.ID}
	prev := s.loadStates(ctx, project)[k]
	s.saveState(ctx, project, k, state{m.SHA256, info.Size(), info.ModTime().UnixNano(), prev.metaSHA})
	return nil
}

// newPath is where a session new to this computer goes: beside the project's other Claude
// sessions (Claude finds a session by its project folder), or in Codex's dated folders.
func (s *Service) newPath(ctx context.Context, project, provider, id, rel string, locals map[key]*local) (string, error) {
	if provider == "claude" {
		for _, l := range locals {
			if l.Provider == "claude" {
				return filepath.Join(filepath.Dir(l.Path), id+".jsonl"), nil
			}
		}
		root := ""
		if s.ClaudeProjects != nil {
			root = s.ClaudeProjects(ctx)
		}
		if root == "" {
			return "", errors.New("no Claude projects folder")
		}
		return filepath.Join(root, nonAlnum.ReplaceAllString(project, "-"), id+".jsonl"), nil
	}
	root := ""
	if s.CodexSessions != nil {
		root = s.CodexSessions(ctx)
	}
	if root == "" {
		return "", errors.New("no Codex sessions folder")
	}
	if rel != "" && codexRel.MatchString(rel) {
		return filepath.Join(root, filepath.FromSlash(rel)), nil
	}
	now := time.Now()
	return filepath.Join(root, now.Format("2006"), now.Format("01"), now.Format("02"), "rollout-"+now.Format("2006-01-02T15-04-05")+"-"+id+".jsonl"), nil
}

// forkTheirs keeps the other computer's continuation as a new session here.
func (s *Service) forkTheirs(ctx context.Context, project string, m Manifest, theirs []byte) error {
	tmp, err := os.CreateTemp("", "godcli-share-*.jsonl")
	if err != nil {
		return err
	}
	tmp.Close()
	defer os.Remove(tmp.Name())
	if err := os.WriteFile(tmp.Name(), theirs, 0o600); err != nil {
		return err
	}
	var id, dst string
	locals := map[key]*local{}
	if list, err := s.Cat.ProjectTranscripts(ctx, project); err == nil {
		for i := range list {
			locals[key{list[i].Provider, list[i].ID}] = &local{Transcript: list[i]}
		}
	}
	if m.Provider == "claude" {
		id = transcript.NewUUID()
		if dst, err = s.newPath(ctx, project, "claude", id, "", locals); err != nil {
			return err
		}
		err = transcript.ClaudeFork(tmp.Name(), dst, id, "")
	} else {
		id = transcript.NewUUIDv7(time.Now())
		if dst, err = s.newPath(ctx, project, "codex", id, "", locals); err != nil {
			return err
		}
		err = transcript.CodexFork(tmp.Name(), dst, id, "")
	}
	if err != nil {
		return err
	}
	if err := s.Cat.IndexFile(ctx, dst); err != nil {
		return err
	}
	machine := m.Machine
	if machine == "" {
		machine = "?"
	}
	title := strings.TrimSpace(m.Meta.Title)
	if title == "" {
		title = id[:8]
	}
	title += " (" + machine + ")"
	_, err = s.Cat.SetSession(ctx, m.Provider, id, catalog.SessionPatch{Title: &title})
	return err
}

// applyMeta gives a session here what the shared manifest says the user chose for it.
func (s *Service) applyMeta(ctx context.Context, project string, m Manifest, known map[key]bool) {
	k := key{m.Provider, m.ID}
	title, pinned, archived := m.Meta.Title, m.Meta.Pinned, m.Meta.Archived
	if _, err := s.Cat.SetSession(ctx, m.Provider, m.ID, catalog.SessionPatch{Title: &title, Pinned: &pinned, Archived: &archived}); err != nil {
		return
	}
	done := true
	if s.Side != nil {
		child := sidebar.Ref{Provider: m.Provider, ID: m.ID}
		switch {
		case m.Meta.Parent == nil:
			_ = s.Side.Unnest(ctx, child)
		case known[key{m.Meta.Parent.Provider, m.Meta.Parent.ID}]:
			_ = s.Side.SetParent(ctx, child, sidebar.Ref{Provider: m.Meta.Parent.Provider, ID: m.Meta.Parent.ID})
		default:
			done = false // the parent is not here yet: try again next round
		}
	}
	if done {
		r := s.loadStates(ctx, project)[k]
		r.metaSHA = m.MetaSHA
		s.saveState(ctx, project, k, r)
	}
}

// ---- state ----

func (s *Service) loadStates(ctx context.Context, project string) map[key]state {
	out := map[key]state{}
	rows, err := s.DB.QueryContext(ctx, "SELECT provider, session_id, shared_sha, local_size, local_mtime, meta_sha FROM share_sessions WHERE project = ?", project)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var k key
		var st state
		if rows.Scan(&k.provider, &k.id, &st.sharedSHA, &st.localSize, &st.localMtime, &st.metaSHA) == nil {
			out[k] = st
		}
	}
	return out
}

func (s *Service) saveState(ctx context.Context, project string, k key, st state) {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO share_sessions (project, provider, session_id, shared_sha, local_size, local_mtime, meta_sha, synced_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(project, provider, session_id) DO UPDATE SET shared_sha = excluded.shared_sha, local_size = excluded.local_size,
		local_mtime = excluded.local_mtime, meta_sha = excluded.meta_sha, synced_at = excluded.synced_at`,
		project, k.provider, k.id, st.sharedSHA, st.localSize, st.localMtime, st.metaSHA, time.Now().Unix())
	if err != nil {
		slog.Warn("project sharing state", "err", err)
	}
}

// ---- files ----

// readManifests reads the valid manifests of a shared folder.
func readManifests(dir string) map[key]Manifest {
	out := map[key]Manifest{}
	for _, p := range []string{"claude", "codex"} {
		entries, _ := os.ReadDir(filepath.Join(dir, p))
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || !strings.HasSuffix(name, ".json") {
				continue
			}
			id := strings.TrimSuffix(name, ".json")
			if !validID.MatchString(id) {
				continue
			}
			b, err := os.ReadFile(filepath.Join(dir, p, name))
			if err != nil || len(b) > 1<<20 {
				continue
			}
			var m Manifest
			if json.Unmarshal(b, &m) != nil || m.Provider != p || m.ID != id || !validProvider(m.Provider) || m.SHA256 == "" || !filepath.IsAbs(m.Root) && !strings.HasPrefix(m.Root, "/") {
				continue
			}
			if m.Rel != "" && !codexRel.MatchString(m.Rel) {
				m.Rel = ""
			}
			out[key{p, id}] = m
		}
	}
	return out
}

// readShared reads a shared transcript; false while it does not match its manifest yet.
func readShared(dir string, m Manifest) ([]byte, bool) {
	p := filepath.Join(dir, m.Provider, m.ID+".jsonl")
	info, err := os.Stat(p)
	if err != nil || info.Size() != m.Size || info.Size() > maxTranscript {
		return nil, false
	}
	b, err := os.ReadFile(p)
	if err != nil || hashOf(b) != m.SHA256 {
		return nil, false
	}
	return b, true
}

// readLocal reads a transcript up to its last complete line, with the file's state before reading.
func readLocal(path string) ([]byte, os.FileInfo, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if info.Size() > maxTranscript {
		return nil, nil, errors.New("transcript too large to share")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	if i := bytes.LastIndexByte(b, '\n'); i >= 0 {
		b = b[:i+1]
	} else {
		b = nil
	}
	return b, info, nil
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, append(b, '\n'))
}

// writeAtomic replaces path through a temporary file in the same folder.
func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".godcli-*.tmp")
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}

// ---- paths inside transcripts ----

// replacePath changes the folder from into to wherever a transcript names it (as JSON writes
// it, and with forward slashes), only where the whole folder name matches.
func replacePath(data []byte, from, to string) []byte {
	from, to = strings.TrimRight(from, `/\`), strings.TrimRight(to, `/\`)
	if from == "" || to == "" || from == to {
		return data
	}
	type pair struct{ a, b string }
	var pairs []pair
	seen := map[string]bool{}
	add := func(a, b string) {
		if a != b && a != "" && !seen[a] {
			seen[a] = true
			pairs = append(pairs, pair{a, b})
		}
	}
	add(jsonInner(from), jsonInner(to))
	add(strings.ReplaceAll(from, `\`, "/"), strings.ReplaceAll(to, `\`, "/"))
	for _, p := range pairs {
		data = replaceWhole(data, []byte(p.a), []byte(p.b))
	}
	return data
}

func jsonInner(s string) string {
	b, _ := json.Marshal(s)
	return string(b[1 : len(b)-1])
}

// replaceWhole replaces old by new where old is not followed by more of a file name.
func replaceWhole(data, old, new []byte) []byte {
	if !bytes.Contains(data, old) {
		return data
	}
	var out bytes.Buffer
	out.Grow(len(data))
	for {
		i := bytes.Index(data, old)
		if i < 0 {
			out.Write(data)
			return out.Bytes()
		}
		end := i + len(old)
		if end < len(data) && nameByte(data[end]) {
			out.Write(data[:end])
			data = data[end:]
			continue
		}
		out.Write(data[:i])
		out.Write(new)
		data = data[end:]
	}
}

func nameByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_' || c == ' ' || c >= 0x80
}
