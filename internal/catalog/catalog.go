// Package catalog finds the Claude and Codex sessions on this computer and
// groups them by project. What it learns from each transcript (title, folder,
// times) is kept in SQLite with the file's size and modification time, so a
// file is read again only when it changed.
package catalog

import (
	"container/list"
	"context"
	"database/sql"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/giorgiomanieri/godcli/internal/transcript"
)

// Roots are the folders the CLIs write their transcripts to.
type Roots struct {
	ClaudeProjects string // ~/.claude/projects
	CodexSessions  string // ~/.codex/sessions
	// Mirrors holds GodCLI's mirrors of the sessions kept in a database (Cursor,
	// OpenCode): <Mirrors>/<provider>/<session>.jsonl.
	Mirrors string
}

// DefaultRoots follows CLAUDE_CONFIG_DIR and CODEX_HOME like the CLIs do.
func DefaultRoots() Roots {
	home, _ := os.UserHomeDir()
	claude := os.Getenv("CLAUDE_CONFIG_DIR")
	if claude == "" {
		claude = filepath.Join(home, ".claude")
	}
	codex := os.Getenv("CODEX_HOME")
	if codex == "" {
		codex = filepath.Join(home, ".codex")
	}
	return Roots{ClaudeProjects: filepath.Join(claude, "projects"), CodexSessions: filepath.Join(codex, "sessions")}
}

// Session is one conversation as listed in the sidebar.
type Session struct {
	Provider     string `json:"provider"`
	ID           string `json:"id"`
	Title        string `json:"title"`
	Cwd          string `json:"cwd"`
	Model        string `json:"model"`
	FirstMessage string `json:"firstTimestamp"`
	LastActivity string `json:"lastActivity"`
	// CustomTitle is the title the user gave; Title already shows it when set.
	CustomTitle string `json:"customTitle"`
	Pinned      bool   `json:"pinned"`
	Archived    bool   `json:"archived"`
	// TrashedAt is when it went to the trash (Unix ms), 0 when it is not there.
	TrashedAt int64 `json:"trashedAt,omitempty"`

	pinnedAt int64
}

// Project is a folder the sessions ran in.
type Project struct {
	Path string `json:"path"`
	// Name is what to show: CustomName when set, otherwise the folder name.
	Name         string `json:"name"`
	CustomName   string `json:"customName"`
	Sessions     int    `json:"sessionCount"`
	LastActivity string `json:"lastActivity"`
	Pinned       bool   `json:"pinned"`
	Archived     bool   `json:"archived"`
	// TrashedAt is when it went to the trash (Unix ms), 0 when it is not there.
	TrashedAt int64 `json:"trashedAt,omitempty"`

	pinnedAt int64
	// added: a folder added by hand (it is listed with no sessions too).
	added bool
}

// Catalog is the index of sessions and the cache of opened transcripts.
type Catalog struct {
	db    *sql.DB
	roots Roots
	// Loose is the folder of the chats that belong to no project (Chrome's side panel): it is not
	// listed among the projects. Set before use.
	Loose string
	// Private holds folders whose sessions are GodCLI's own (the skill creator's): no projects.
	Private string
	// extra gives more roots to scan: the folders of the other accounts.
	extraMu sync.Mutex
	extra   func() []Roots

	scanMu sync.Mutex

	idxMu    sync.Mutex
	idxLRU   *list.List // of *cachedIndex, most recent first
	idxByKey map[string]*list.Element
	// MaxIndexes bounds the open transcript indexes (about 32 bytes per line each).
	MaxIndexes int

	subOnce sync.Once
	sub     *subagentState

	namesMu sync.Mutex
	names   threadNames

	searchMu    sync.Mutex  // one indexing pass at a time
	searchBusy  atomic.Bool // a background pass is running
	searchReady atomic.Bool // the first pass has finished
}

type cachedIndex struct {
	path string
	idx  *transcript.Index
}

// New returns a Catalog storing in db.
func New(db *sql.DB, roots Roots) *Catalog {
	return &Catalog{db: db, roots: roots, idxLRU: list.New(), idxByKey: map[string]*list.Element{}, MaxIndexes: 16}
}

type found struct {
	path     string
	provider transcript.Provider
	mtime    int64
	size     int64
}

// Scan brings the index up to date with the files on disk and returns how many
// transcripts it read. Unchanged files cost one stat.
func (c *Catalog) Scan(ctx context.Context) (int, error) {
	c.scanMu.Lock()
	defer c.scanMu.Unlock()

	files := c.walk()
	known := map[string][2]int64{}
	rows, err := c.db.QueryContext(ctx, "SELECT path, mtime_ns, size FROM transcripts")
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var p string
		var m, s int64
		if rows.Scan(&p, &m, &s) == nil {
			known[p] = [2]int64{m, s}
		}
	}
	rows.Close()

	var changed []found
	present := make(map[string]bool, len(files))
	for _, f := range files {
		present[f.path] = true
		if k, ok := known[f.path]; !ok || k[0] != f.mtime || k[1] != f.size {
			changed = append(changed, f)
		}
	}
	// Newest first, so the sessions in use appear before an old backlog.
	sort.Slice(changed, func(i, j int) bool { return changed[i].mtime > changed[j].mtime })

	read := 0
	for _, f := range changed {
		if ctx.Err() != nil {
			break
		}
		meta, err := transcript.ReadMeta(f.path)
		if err != nil || meta.SessionID == "" {
			continue
		}
		_, err = c.db.ExecContext(ctx, `INSERT INTO transcripts (path, provider, session_id, cwd, title, first_ts, last_ts, model, subagent, mtime_ns, size)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(path) DO UPDATE SET provider=excluded.provider, session_id=excluded.session_id, cwd=excluded.cwd, title=excluded.title,
			first_ts=excluded.first_ts, last_ts=excluded.last_ts, model=excluded.model, subagent=excluded.subagent, mtime_ns=excluded.mtime_ns, size=excluded.size`,
			f.path, string(meta.Provider), meta.SessionID, meta.Cwd, meta.Title, meta.FirstTimestamp, meta.LastTimestamp, meta.Model, boolInt(meta.Subagent), f.mtime, f.size)
		if err == nil {
			read++
		}
	}
	for p := range known {
		if !present[p] {
			_, _ = c.db.ExecContext(ctx, "DELETE FROM transcripts WHERE path = ?", p)
		}
	}
	return read, nil
}

// Run scans now and then every interval until ctx ends.
func (c *Catalog) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		_, _ = c.Scan(ctx)
		c.ImportDesktop(ctx)
		c.indexSearchInBackground(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// SetExtraRoots adds folders to scan besides the default ones (the accounts
// GodCLI keeps in profiles); f is called at each scan.
func (c *Catalog) SetExtraRoots(f func() []Roots) {
	c.extraMu.Lock()
	c.extra = f
	c.extraMu.Unlock()
}

// allRoots are the default roots, then the extra ones.
func (c *Catalog) allRoots() []Roots {
	c.extraMu.Lock()
	f := c.extra
	roots := c.roots
	c.extraMu.Unlock()
	out := []Roots{roots}
	if f != nil {
		out = append(out, f()...)
	}
	return out
}

// rootFor is the transcript folder of provider ("claude" or "codex") that holds path.
func (c *Catalog) rootFor(provider transcript.Provider, path string) string {
	var first string
	for i, r := range c.allRoots() {
		root := r.ClaudeProjects
		if provider == transcript.ProviderCodex {
			root = r.CodexSessions
		}
		if i == 0 {
			first = root
		}
		if root != "" && inside(root, path) {
			return root
		}
	}
	return first
}

func (c *Catalog) walk() []found {
	var out []found
	for _, r := range c.allRoots() {
		out = append(out, walkRoots(r)...)
	}
	return out
}

func walkRoots(roots Roots) []found {
	var out []found
	add := func(path string, provider transcript.Provider) {
		info, err := os.Stat(path)
		if err == nil && info.Mode().IsRegular() {
			out = append(out, found{path: path, provider: provider, mtime: info.ModTime().UnixNano(), size: info.Size()})
		}
	}
	// Claude: <projects>/<encoded folder>/<session>.jsonl. Subagent transcripts
	// live deeper (<session>/subagents/) and belong to their session.
	if dirs, err := os.ReadDir(roots.ClaudeProjects); roots.ClaudeProjects != "" && err == nil {
		for _, d := range dirs {
			if !d.IsDir() {
				continue
			}
			entries, err := os.ReadDir(filepath.Join(roots.ClaudeProjects, d.Name()))
			if err != nil {
				continue
			}
			for _, e := range entries {
				if !e.IsDir() && strings.HasSuffix(e.Name(), ".jsonl") {
					add(filepath.Join(roots.ClaudeProjects, d.Name(), e.Name()), transcript.ProviderClaude)
				}
			}
		}
	}
	for _, p := range []transcript.Provider{transcript.ProviderCursor, transcript.ProviderOpenCode, transcript.ProviderOllama, transcript.ProviderAPI} {
		if roots.Mirrors == "" {
			break
		}
		entries, _ := os.ReadDir(filepath.Join(roots.Mirrors, string(p)))
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".jsonl") {
				add(filepath.Join(roots.Mirrors, string(p), e.Name()), p)
			}
		}
	}
	// Codex: <sessions>/YYYY/MM/DD/rollout-*.jsonl.
	if roots.CodexSessions == "" {
		return out
	}
	_ = filepath.WalkDir(roots.CodexSessions, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() && strings.HasPrefix(d.Name(), "rollout-") && strings.HasSuffix(d.Name(), ".jsonl") {
			add(path, transcript.ProviderCodex)
		}
		return nil
	})
	return out
}

// Projects lists the folders sessions ran in that are not archived: pinned first (most recently
// pinned first), then by last activity. A folder whose sessions are all archived is left out.
func (c *Catalog) Projects(ctx context.Context) ([]Project, error) {
	all, err := c.projectRows(ctx, "")
	if err != nil {
		return nil, err
	}
	out := []Project{}
	for _, p := range all {
		if !p.Archived && (p.Sessions > 0 || p.added) {
			out = append(out, p)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Pinned != b.Pinned {
			return a.Pinned
		}
		if a.Pinned && a.pinnedAt != b.pinnedAt {
			return a.pinnedAt > b.pinnedAt
		}
		return a.LastActivity > b.LastActivity
	})
	return out, nil
}

// setAside: a session another one started, whose work is done (sidebar.Store.SetAside). A favourite,
// or one taken out from under the other, is listed all the same.
const setAside = `(sp.pinned_at IS NULL AND EXISTS (SELECT 1 FROM sidebar_auto_nested d
	JOIN more_nested_sessions n ON n.provider = d.provider AND n.session_id = d.session_id
	WHERE d.provider = t.provider AND d.session_id = t.session_id AND d.archived_at IS NOT NULL))`

// projectRows aggregates the folders (only path when it is not empty). The count and the last
// activity leave archived sessions out.
func (c *Catalog) projectRows(ctx context.Context, path string) ([]Project, error) {
	q := `SELECT t.cwd,
		COUNT(DISTINCT CASE WHEN sp.archived_at IS NULL AND NOT ` + setAside + ` AND NOT EXISTS (SELECT 1 FROM session_links l WHERE l.from_provider = t.provider AND l.from_id = t.session_id AND l.reason IN ('clear', 'account')) THEN t.provider || char(31) || t.session_id END),
		COALESCE(MAX(CASE WHEN sp.archived_at IS NULL THEN t.last_ts END), MAX(t.last_ts)),
		COALESCE(pp.name, ''), COALESCE(pp.pinned_at, 0), COALESCE(pp.archived_at, 0)
		FROM transcripts t
		LEFT JOIN session_prefs sp ON sp.provider = t.provider AND sp.session_id = t.session_id
		LEFT JOIN project_prefs pp ON pp.path = t.cwd
		WHERE t.subagent = 0 AND t.cwd != ''`
	var args []any
	if path != "" {
		q += " AND t.cwd = ?"
		args = append(args, path)
	}
	rows, err := c.db.QueryContext(ctx, q+" GROUP BY t.cwd", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Project
	for rows.Next() {
		var p Project
		if err := rows.Scan(&p.Path, &p.Sessions, &p.LastActivity, &p.CustomName, &p.pinnedAt, &p.TrashedAt); err != nil {
			return nil, err
		}
		if path == "" && c.Loose != "" && strings.EqualFold(filepath.Clean(p.Path), filepath.Clean(c.Loose)) {
			continue
		}
		if path == "" && c.Private != "" && strings.EqualFold(filepath.Dir(filepath.Clean(p.Path)), filepath.Clean(c.Private)) {
			continue
		}
		p.Pinned = p.pinnedAt != 0
		p.Archived = p.TrashedAt != 0
		p.Name = p.CustomName
		if p.Name == "" {
			p.Name = filepath.Base(p.Path)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	have := make(map[string]bool, len(out))
	for _, p := range out {
		have[p.Path] = true
	}
	added, err := c.addedProjects(ctx, path, have)
	if err != nil {
		return nil, err
	}
	return append(out, added...), nil
}

// sessionSelect reads sessions with what the user chose for them; the plain columns come from
// the session's newest transcript.
const sessionSelect = `SELECT t.provider, t.session_id, t.title, t.cwd, t.model, t.first_ts, MAX(t.last_ts),
	COALESCE(sp.title, ''), COALESCE(sp.pinned_at, 0), COALESCE(sp.archived_at, 0)
	FROM transcripts t LEFT JOIN session_prefs sp ON sp.provider = t.provider AND sp.session_id = t.session_id`

func (c *Catalog) querySessions(ctx context.Context, rest string, args ...any) ([]Session, error) {
	rows, err := c.db.QueryContext(ctx, sessionSelect+" "+rest, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		var s Session
		if err := rows.Scan(&s.Provider, &s.ID, &s.Title, &s.Cwd, &s.Model, &s.FirstMessage, &s.LastActivity, &s.CustomTitle, &s.pinnedAt, &s.TrashedAt); err != nil {
			return nil, err
		}
		s.Pinned = s.pinnedAt != 0
		s.Archived = s.TrashedAt != 0
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var names map[string]string
	for i := range out {
		s := &out[i]
		if s.CustomTitle != "" {
			s.Title = s.CustomTitle
			continue
		}
		if s.Provider != string(transcript.ProviderCodex) {
			continue
		}
		if names == nil {
			names = c.codexThreadNames()
		}
		if n := names[s.ID]; n != "" {
			s.Title = n
		}
	}
	return out, nil
}

// Sessions lists the sessions of one project folder that are not archived: pinned first (most
// recently pinned first), then by last activity.
func (c *Catalog) Sessions(ctx context.Context, project string, limit int) ([]Session, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	// A conversation cleared with /clear goes on in its new session: only that one is listed,
	// the old part stays reachable from the new one's links.
	return c.querySessions(ctx, `WHERE t.cwd = ? AND t.subagent = 0 AND sp.archived_at IS NULL AND NOT `+setAside+`
		AND NOT EXISTS (SELECT 1 FROM session_links l WHERE l.from_provider = t.provider AND l.from_id = t.session_id AND l.reason IN ('clear', 'account'))
		GROUP BY t.provider, t.session_id
		ORDER BY sp.pinned_at IS NULL, sp.pinned_at DESC, MAX(t.last_ts) DESC LIMIT ?`, project, limit)
}

// LooseSessions lists the chats that belong to no project, those in the trash too, the last used
// first.
func (c *Catalog) LooseSessions(ctx context.Context, limit int) ([]Session, error) {
	if c.Loose == "" {
		return []Session{}, nil
	}
	return c.querySessions(ctx, `WHERE t.cwd = ? COLLATE NOCASE AND t.subagent = 0
		AND NOT EXISTS (SELECT 1 FROM session_links l WHERE l.from_provider = t.provider AND l.from_id = t.session_id AND l.reason IN ('clear', 'account'))
		GROUP BY t.provider, t.session_id ORDER BY MAX(t.last_ts) DESC LIMIT ?`, c.Loose, limit)
}

// Session returns one session, set aside or not, or ErrNotFound.
func (c *Catalog) Session(ctx context.Context, provider, id string) (Session, error) {
	return c.session(ctx, provider, id)
}

// session returns one session, or ErrNotFound.
func (c *Catalog) session(ctx context.Context, provider, id string) (Session, error) {
	out, err := c.querySessions(ctx, "WHERE t.provider = ? AND t.session_id = ? AND t.subagent = 0 GROUP BY t.provider, t.session_id", provider, id)
	if err != nil {
		return Session{}, err
	}
	if len(out) == 0 {
		return Session{}, ErrNotFound
	}
	return out[0], nil
}

// IndexFile reads one transcript into the catalog now, without waiting for the
// next scan: a session just started by GodCLI has to be readable at once.
func (c *Catalog) IndexFile(ctx context.Context, path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	meta, err := transcript.ReadMeta(path)
	if err != nil {
		return err
	}
	if meta.SessionID == "" {
		return nil
	}
	_, err = c.db.ExecContext(ctx, `INSERT INTO transcripts (path, provider, session_id, cwd, title, first_ts, last_ts, model, subagent, mtime_ns, size)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(path) DO UPDATE SET provider=excluded.provider, session_id=excluded.session_id, cwd=excluded.cwd, title=excluded.title,
		first_ts=excluded.first_ts, last_ts=excluded.last_ts, model=excluded.model, subagent=excluded.subagent, mtime_ns=excluded.mtime_ns, size=excluded.size`,
		path, string(meta.Provider), meta.SessionID, meta.Cwd, meta.Title, meta.FirstTimestamp, meta.LastTimestamp, meta.Model, boolInt(meta.Subagent), info.ModTime().UnixNano(), info.Size())
	return err
}

// Transcript is a session's main transcript with what the user chose for it, for project sharing.
type Transcript struct {
	Provider    string
	ID          string
	Path        string
	CustomTitle string
	Pinned      bool
	Archived    bool
}

// ProjectTranscripts lists the Claude and Codex sessions that ran in folder, archived ones
// too, each with its newest transcript file (a session can be in several accounts' folders).
func (c *Catalog) ProjectTranscripts(ctx context.Context, folder string) ([]Transcript, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT t.provider, t.session_id, t.path, COALESCE(sp.title, ''), sp.pinned_at IS NOT NULL, sp.archived_at IS NOT NULL
		FROM transcripts t LEFT JOIN session_prefs sp ON sp.provider = t.provider AND sp.session_id = t.session_id
		WHERE t.cwd = ? COLLATE NOCASE AND t.subagent = 0 AND t.provider IN ('claude', 'codex')
		ORDER BY t.mtime_ns DESC`, folder)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	out := []Transcript{}
	for rows.Next() {
		var t Transcript
		if err := rows.Scan(&t.Provider, &t.ID, &t.Path, &t.CustomTitle, &t.Pinned, &t.Archived); err != nil {
			return nil, err
		}
		if k := t.Provider + ":" + t.ID; !seen[k] {
			seen[k] = true
			out = append(out, t)
		}
	}
	return out, rows.Err()
}

// Path returns the transcript file of a session, or "" when it is not known yet.
func (c *Catalog) Path(ctx context.Context, provider, sessionID string) string {
	var path string
	_ = c.db.QueryRowContext(ctx, "SELECT path FROM transcripts WHERE provider = ? AND session_id = ? ORDER BY last_ts DESC LIMIT 1", provider, sessionID).Scan(&path)
	return path
}

// Tail returns the newest messages of a transcript and the conversation's total,
// reading only what was appended since the last call.
func (c *Catalog) Tail(path, provider, sessionID string, limit int) (transcript.Page, error) {
	idx, err := c.index(path, transcript.Provider(provider), sessionID)
	if err != nil {
		return transcript.Page{}, err
	}
	return idx.ReadPage(limit, 0)
}

// Total returns the message count of a transcript, extending its index first.
func (c *Catalog) Total(path, provider, sessionID string) (int, error) {
	idx, err := c.index(path, transcript.Provider(provider), sessionID)
	if err != nil {
		return 0, err
	}
	return idx.Total(), nil
}

// Messages returns a page of a session's conversation; offset counts from the newest message.
func (c *Catalog) Messages(ctx context.Context, provider, sessionID string, limit, offset int) (transcript.Page, error) {
	var path string
	err := c.db.QueryRowContext(ctx, "SELECT path FROM transcripts WHERE provider = ? AND session_id = ? ORDER BY last_ts DESC LIMIT 1", provider, sessionID).Scan(&path)
	if err != nil {
		return transcript.Page{}, err
	}
	idx, err := c.index(path, transcript.Provider(provider), sessionID)
	if err != nil {
		return transcript.Page{}, err
	}
	if limit == 0 || limit > 500 {
		limit = 50
	}
	page, err := idx.ReadPage(limit, offset)
	if err == nil && provider == string(transcript.ProviderClaude) {
		c.fillAgentIDs(path, page.Messages)
	}
	return page, err
}

// index returns the open index of a transcript, extended to the end of the file.
func (c *Catalog) index(path string, provider transcript.Provider, sessionID string) (*transcript.Index, error) {
	c.idxMu.Lock()
	defer c.idxMu.Unlock()
	if el, ok := c.idxByKey[path]; ok {
		c.idxLRU.MoveToFront(el)
		idx := el.Value.(*cachedIndex).idx
		if _, err := idx.Extend(); err != nil {
			c.idxLRU.Remove(el)
			delete(c.idxByKey, path)
			return nil, err
		}
		return idx, nil
	}
	idx, err := transcript.BuildIndex(path, transcript.Options{Provider: provider, SessionID: sessionID})
	if err != nil {
		return nil, err
	}
	c.idxByKey[path] = c.idxLRU.PushFront(&cachedIndex{path: path, idx: idx})
	for c.idxLRU.Len() > c.MaxIndexes {
		last := c.idxLRU.Back()
		c.idxLRU.Remove(last)
		delete(c.idxByKey, last.Value.(*cachedIndex).path)
	}
	return idx, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// KnownFolder reports whether sessions ran in folder (archived ones too):
// the projects GodCLI knows. Case is ignored on Windows.
func (c *Catalog) KnownFolder(ctx context.Context, folder string) bool {
	var one int
	q := "SELECT 1 FROM transcripts WHERE cwd = ? LIMIT 1"
	if filepath.Separator == '\\' {
		q = "SELECT 1 FROM transcripts WHERE cwd = ? COLLATE NOCASE LIMIT 1"
	}
	if c.db.QueryRowContext(ctx, q, folder).Scan(&one) == nil {
		return true
	}
	// The same folder written with a trailing separator.
	alt := strings.TrimRight(folder, "\\/")
	if alt == folder {
		alt = folder + string(filepath.Separator)
	}
	return c.db.QueryRowContext(ctx, q, alt).Scan(&one) == nil
}
