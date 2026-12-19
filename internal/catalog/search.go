package catalog

import (
	"context"
	"database/sql"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"github.com/giorgiomanieri/godcli/internal/transcript"
)

// MaxSearchTextBytes is how much text of one session the search keeps.
const MaxSearchTextBytes = 1 << 20

// Snippet markers: the matched words of a snippet sit between them (Unicode private use area).
const (
	MarkOpen  = "\uE000"
	MarkClose = "\uE001"
)

const maxSearchWords = 16

// SearchResult is one session that matches a search.
type SearchResult struct {
	Provider     string `json:"provider"`
	ID           string `json:"id"`
	Title        string `json:"title"`
	Cwd          string `json:"cwd"`
	ProjectName  string `json:"projectName"`
	LastActivity string `json:"lastActivity"`
	Archived     bool   `json:"archived"`
	Snippet      string `json:"snippet"`
}

// SearchResults is the answer to a search.
type SearchResults struct {
	Results []SearchResult `json:"results"`
	// Indexing is true while the first index is still being built.
	Indexing bool `json:"indexing"`
}

// indexSearchInBackground starts an indexing pass unless one is running.
func (c *Catalog) indexSearchInBackground(ctx context.Context) {
	if !c.searchBusy.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer c.searchBusy.Store(false)
		_ = c.IndexSearch(ctx)
	}()
}

type searchFile struct {
	path, provider, sessionID, title string
	mtime, size                      int64
}

// IndexSearch brings the search text up to date with the catalog: it reads the transcripts that
// changed since they were indexed (subagents excluded) and drops the text of files the catalog no
// longer has. Each file is written in a short transaction of its own, so the lists stay quick.
func (c *Catalog) IndexSearch(ctx context.Context) error {
	c.searchMu.Lock()
	defer c.searchMu.Unlock()

	rows, err := c.db.QueryContext(ctx, "SELECT path, provider, session_id, title, mtime_ns, size FROM transcripts WHERE subagent = 0")
	if err != nil {
		return err
	}
	current := map[string]searchFile{}
	for rows.Next() {
		var f searchFile
		if rows.Scan(&f.path, &f.provider, &f.sessionID, &f.title, &f.mtime, &f.size) == nil {
			current[f.path] = f
		}
	}
	rows.Close()
	type known struct {
		mtime, size, doc int64
	}
	have := map[string]known{}
	rows, err = c.db.QueryContext(ctx, "SELECT path, mtime_ns, size, doc_id FROM search_files")
	if err != nil {
		return err
	}
	for rows.Next() {
		var p string
		var k known
		if rows.Scan(&p, &k.mtime, &k.size, &k.doc) == nil {
			have[p] = k
		}
	}
	rows.Close()

	for p, k := range have {
		if _, ok := current[p]; !ok {
			c.dropSearchFile(ctx, p, k.doc)
		}
	}
	var changed []searchFile
	for p, f := range current {
		if k, ok := have[p]; !ok || k.mtime != f.mtime || k.size != f.size {
			changed = append(changed, f)
		}
	}
	sort.Slice(changed, func(i, j int) bool { return changed[i].mtime > changed[j].mtime })
	names := c.codexThreadNames()
	for _, f := range changed {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		text, err := transcript.SearchText(f.path, transcript.Provider(f.provider), f.sessionID, MaxSearchTextBytes)
		if err != nil {
			continue
		}
		c.storeSearchFile(ctx, f, c.searchTitles(ctx, f.provider, f.sessionID, f.title, names), text)
	}
	if ctx.Err() == nil {
		c.searchReady.Store(true)
	}
	return ctx.Err()
}

func (c *Catalog) dropSearchFile(ctx context.Context, path string, doc int64) {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM search_text WHERE rowid = ?", doc); err != nil {
		return
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM search_files WHERE path = ?", path); err != nil {
		return
	}
	_ = tx.Commit()
}

// storeSearchFile replaces the text of one file, unless the file left the catalog meanwhile.
func (c *Catalog) storeSearchFile(ctx context.Context, f searchFile, titles, text string) {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer tx.Rollback()
	var still int
	if tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM transcripts WHERE path = ?", f.path).Scan(&still) != nil || still == 0 {
		return
	}
	var old sql.NullInt64
	_ = tx.QueryRowContext(ctx, "SELECT doc_id FROM search_files WHERE path = ?", f.path).Scan(&old)
	if old.Valid {
		if _, err := tx.ExecContext(ctx, "DELETE FROM search_text WHERE rowid = ?", old.Int64); err != nil {
			return
		}
	}
	res, err := tx.ExecContext(ctx, "INSERT INTO search_text (provider, session_id, path, title, body) VALUES (?, ?, ?, ?, ?)",
		f.provider, f.sessionID, f.path, titles, text)
	if err != nil {
		return
	}
	doc, err := res.LastInsertId()
	if err != nil {
		return
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO search_files (path, provider, session_id, mtime_ns, size, doc_id) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(path) DO UPDATE SET provider = excluded.provider, session_id = excluded.session_id,
		mtime_ns = excluded.mtime_ns, size = excluded.size, doc_id = excluded.doc_id`,
		f.path, f.provider, f.sessionID, f.mtime, f.size, doc); err != nil {
		return
	}
	_ = tx.Commit()
}

// searchTitles joins every title a session goes by: the custom one, Codex's thread name and the
// transcript's own, so a search finds it by any of them.
func (c *Catalog) searchTitles(ctx context.Context, provider, id, title string, names map[string]string) string {
	var custom string
	_ = c.db.QueryRowContext(ctx, "SELECT title FROM session_prefs WHERE provider = ? AND session_id = ?", provider, id).Scan(&custom)
	thread := ""
	if provider == string(transcript.ProviderCodex) {
		thread = names[id]
	}
	var out []string
	for _, t := range []string{custom, thread, title} {
		if t = strings.TrimSpace(t); t != "" && !contains(out, t) {
			out = append(out, t)
		}
	}
	return strings.Join(out, "\n")
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// updateSearchTitle rewrites the titles a session is found by after a rename.
func (c *Catalog) updateSearchTitle(ctx context.Context, provider, id string) {
	rows, err := c.db.QueryContext(ctx, `SELECT sf.doc_id, t.title FROM search_files sf JOIN transcripts t ON t.path = sf.path
		WHERE sf.provider = ? AND sf.session_id = ?`, provider, id)
	if err != nil {
		return
	}
	type doc struct {
		id    int64
		title string
	}
	var docs []doc
	for rows.Next() {
		var d doc
		if rows.Scan(&d.id, &d.title) == nil {
			docs = append(docs, d)
		}
	}
	rows.Close()
	var names map[string]string
	if provider == string(transcript.ProviderCodex) {
		names = c.codexThreadNames()
	}
	for _, d := range docs {
		_, _ = c.db.ExecContext(ctx, "UPDATE search_text SET title = ? WHERE rowid = ?", c.searchTitles(ctx, provider, id, d.title, names), d.id)
	}
}

// ftsQuery turns what the user typed into an FTS5 query that only says "these words, each as a
// prefix": every word is quoted, so no FTS syntax of the user's reaches the parser. col, when not
// empty, limits every word to that column.
func ftsQuery(q, col string) string {
	var parts []string
	for _, w := range strings.Fields(q) {
		if !strings.ContainsFunc(w, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
			continue
		}
		p := `"` + strings.ReplaceAll(w, `"`, `""`) + `"*`
		if col != "" {
			p = col + " : " + p
		}
		parts = append(parts, p)
		if len(parts) == maxSearchWords {
			break
		}
	}
	return strings.Join(parts, " ")
}

type searchHit struct {
	provider, id, snippet string
}

// Search finds the sessions whose titles or text hold every word of q as a prefix, accents and
// case ignored. Title matches come first, then by relevance.
func (c *Catalog) Search(ctx context.Context, q string, limit int) (SearchResults, error) {
	out := SearchResults{Results: []SearchResult{}, Indexing: !c.searchReady.Load()}
	if limit <= 0 {
		limit = 30
	}
	limit = min(limit, 100)
	all, inTitle := ftsQuery(q, ""), ftsQuery(q, "title")
	if all == "" {
		return out, nil
	}
	snippetSQL := "snippet(search_text, 4, '" + MarkOpen + "', '" + MarkClose + "', '…', 16)"
	// A session can have several files: ask for more rows than results.
	fetch := limit * 3
	var hits []searchHit
	seen := map[string]bool{}
	add := func(h searchHit) {
		if k := h.provider + "\x1f" + h.id; !seen[k] {
			seen[k] = true
			hits = append(hits, h)
		}
	}
	rows, err := c.db.QueryContext(ctx, "SELECT rowid, provider, session_id FROM search_text WHERE search_text MATCH ? ORDER BY rank LIMIT ?", inTitle, fetch)
	if err != nil {
		return out, err
	}
	var titleDocs []int64
	var titleHits []searchHit
	for rows.Next() {
		var doc int64
		var h searchHit
		if rows.Scan(&doc, &h.provider, &h.id) == nil {
			titleDocs = append(titleDocs, doc)
			titleHits = append(titleHits, h)
		}
	}
	rows.Close()
	for i, h := range titleHits {
		// The snippet shows the text around the words when the text matches too.
		_ = c.db.QueryRowContext(ctx, "SELECT "+snippetSQL+" FROM search_text WHERE search_text MATCH ? AND rowid = ?", all, titleDocs[i]).Scan(&h.snippet)
		add(h)
	}
	rows, err = c.db.QueryContext(ctx, "SELECT provider, session_id, "+snippetSQL+" FROM search_text WHERE search_text MATCH ? ORDER BY rank LIMIT ?", all, fetch)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var h searchHit
		if rows.Scan(&h.provider, &h.id, &h.snippet) == nil {
			add(h)
		}
	}
	rows.Close()

	projects := map[string]Project{}
	if ps, err := c.projectRows(ctx, ""); err == nil {
		for _, p := range ps {
			projects[p.Path] = p
		}
	}
	for _, h := range hits {
		if len(out.Results) == limit {
			break
		}
		s, err := c.session(ctx, h.provider, h.id)
		if err != nil {
			continue // gone since it was indexed
		}
		if !strings.Contains(h.snippet, MarkOpen) {
			h.snippet = ""
		}
		p, ok := projects[s.Cwd]
		name := filepath.Base(s.Cwd)
		if ok {
			name = p.Name
		}
		out.Results = append(out.Results, SearchResult{Provider: s.Provider, ID: s.ID, Title: s.Title, Cwd: s.Cwd, ProjectName: name,
			LastActivity: s.LastActivity, Archived: s.Archived || p.Archived, Snippet: h.snippet})
	}
	return out, nil
}
