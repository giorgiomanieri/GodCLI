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
	"time"

	"github.com/giorgiomanieri/godcli/internal/transcript"
)

// Roots are the folders the CLIs write their transcripts to.
type Roots struct {
	ClaudeProjects string // ~/.claude/projects
	CodexSessions  string // ~/.codex/sessions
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
}

// Project is a folder the sessions ran in.
type Project struct {
	Path         string `json:"path"`
	Name         string `json:"name"`
	Sessions     int    `json:"sessionCount"`
	LastActivity string `json:"lastActivity"`
}

// Catalog is the index of sessions and the cache of opened transcripts.
type Catalog struct {
	db    *sql.DB
	roots Roots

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
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (c *Catalog) walk() []found {
	var out []found
	add := func(path string, provider transcript.Provider) {
		info, err := os.Stat(path)
		if err == nil && info.Mode().IsRegular() {
			out = append(out, found{path: path, provider: provider, mtime: info.ModTime().UnixNano(), size: info.Size()})
		}
	}
	// Claude: <projects>/<encoded folder>/<session>.jsonl. Subagent transcripts
	// live deeper (<session>/subagents/) and belong to their session.
	if dirs, err := os.ReadDir(c.roots.ClaudeProjects); err == nil {
		for _, d := range dirs {
			if !d.IsDir() {
				continue
			}
			entries, err := os.ReadDir(filepath.Join(c.roots.ClaudeProjects, d.Name()))
			if err != nil {
				continue
			}
			for _, e := range entries {
				if !e.IsDir() && strings.HasSuffix(e.Name(), ".jsonl") {
					add(filepath.Join(c.roots.ClaudeProjects, d.Name(), e.Name()), transcript.ProviderClaude)
				}
			}
		}
	}
	// Codex: <sessions>/YYYY/MM/DD/rollout-*.jsonl.
	_ = filepath.WalkDir(c.roots.CodexSessions, func(path string, d fs.DirEntry, err error) error {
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

// Projects lists the folders sessions ran in, most recently active first.
func (c *Catalog) Projects(ctx context.Context) ([]Project, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT cwd, COUNT(DISTINCT provider || session_id), MAX(last_ts) FROM transcripts
		WHERE subagent = 0 AND cwd != '' GROUP BY cwd ORDER BY MAX(last_ts) DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Project{}
	for rows.Next() {
		var p Project
		if err := rows.Scan(&p.Path, &p.Sessions, &p.LastActivity); err != nil {
			return nil, err
		}
		p.Name = filepath.Base(p.Path)
		out = append(out, p)
	}
	return out, rows.Err()
}

// Sessions lists the sessions of one project folder, most recent first.
func (c *Catalog) Sessions(ctx context.Context, project string, limit int) ([]Session, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := c.db.QueryContext(ctx, `SELECT provider, session_id, title, cwd, model, first_ts, MAX(last_ts) FROM transcripts
		WHERE cwd = ? AND subagent = 0 GROUP BY provider, session_id ORDER BY MAX(last_ts) DESC LIMIT ?`, project, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		var s Session
		if err := rows.Scan(&s.Provider, &s.ID, &s.Title, &s.Cwd, &s.Model, &s.FirstMessage, &s.LastActivity); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var names map[string]string
	for i := range out {
		if out[i].Provider != string(transcript.ProviderCodex) {
			continue
		}
		if names == nil {
			names = c.codexThreadNames()
		}
		if n := names[out[i].ID]; n != "" {
			out[i].Title = n
		}
	}
	return out, nil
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
