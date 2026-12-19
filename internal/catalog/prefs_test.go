package catalog

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/giorgiomanieri/godcli/internal/store"
)

func emptyCatalog(t *testing.T) (*Catalog, Roots) {
	t.Helper()
	root := t.TempDir()
	roots := Roots{ClaudeProjects: filepath.Join(root, "claude", "projects"), CodexSessions: filepath.Join(root, "codex", "sessions")}
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return New(db, roots), roots
}

// claudeSession writes a two-turn Claude transcript and returns its path.
func claudeSession(t *testing.T, roots Roots, folder, id, cwd, ts, user, answer string) string {
	t.Helper()
	path := filepath.Join(roots.ClaudeProjects, folder, id+".jsonl")
	cwdJSON := strings.ReplaceAll(cwd, `\`, `\\`)
	lines := []string{
		`{"type":"user","uuid":"u-` + id + `","parentUuid":null,"sessionId":"` + id + `","cwd":"` + cwdJSON + `","timestamp":"` + ts + `","message":{"role":"user","content":"` + user + `"}}`,
		`{"type":"assistant","uuid":"a-` + id + `","parentUuid":"u-` + id + `","sessionId":"` + id + `","cwd":"` + cwdJSON + `","timestamp":"` + ts + `","message":{"role":"assistant","id":"m-` + id + `","model":"claude-opus-4-5","content":[{"type":"text","text":"` + answer + `"},{"type":"tool_use","id":"t-` + id + `","name":"Bash","input":{"command":"ls"}}]}}`,
		`{"type":"user","uuid":"r-` + id + `","parentUuid":"a-` + id + `","sessionId":"` + id + `","cwd":"` + cwdJSON + `","timestamp":"` + ts + `","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t-` + id + `","content":"uscitasegretissima"}]}}`,
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func ids(list []Session) string {
	var out []string
	for _, s := range list {
		out = append(out, s.ID)
	}
	return strings.Join(out, ",")
}

func ptr[T any](v T) *T { return &v }

func TestPinArchiveAndRename(t *testing.T) {
	ctx := context.Background()
	c, roots := emptyCatalog(t)
	claudeSession(t, roots, "D--proj", "aaaa", `D:\proj`, "2026-12-19T09:00:00.000Z", "primo", "ok")
	claudeSession(t, roots, "D--proj", "bbbb", `D:\proj`, "2026-12-19T10:00:00.000Z", "secondo", "ok")
	claudeSession(t, roots, "D--proj", "cccc", `D:\proj`, "2026-12-19T11:00:00.000Z", "terzo", "ok")
	claudeSession(t, roots, "D--other", "dddd", `D:\other`, "2026-12-18T11:00:00.000Z", "vecchio", "ok")
	if _, err := c.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	list := func() string {
		s, err := c.Sessions(ctx, `D:\proj`, 0)
		if err != nil {
			t.Fatal(err)
		}
		return ids(s)
	}
	if got := list(); got != "cccc,bbbb,aaaa" {
		t.Fatalf("by activity: %s", got)
	}
	if _, err := c.SetSession(ctx, "claude", "aaaa", SessionPatch{Pinned: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	s, err := c.SetSession(ctx, "claude", "bbbb", SessionPatch{Pinned: ptr(true)})
	if err != nil || !s.Pinned {
		t.Fatalf("pin: %+v %v", s, err)
	}
	if got := list(); got != "bbbb,aaaa,cccc" {
		t.Fatalf("pinned first, newest pin first: %s", got)
	}
	if _, err := c.SetSession(ctx, "claude", "bbbb", SessionPatch{Pinned: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if got := list(); got != "aaaa,cccc,bbbb" {
		t.Fatalf("unpinned: %s", got)
	}
	s, err = c.SetSession(ctx, "claude", "cccc", SessionPatch{Archived: ptr(true)})
	if err != nil || !s.Archived {
		t.Fatalf("archive: %+v %v", s, err)
	}
	if got := list(); got != "aaaa,bbbb" {
		t.Fatalf("archived left out: %s", got)
	}
	arch, err := c.Archived(ctx)
	if err != nil || ids(arch.Sessions) != "cccc" || len(arch.Projects) != 0 {
		t.Fatalf("archive: %+v %v", arch, err)
	}
	projects, _ := c.Projects(ctx)
	if len(projects) != 2 || projects[0].Path != `D:\proj` || projects[0].Sessions != 2 {
		t.Fatalf("projects: %+v", projects)
	}
	if _, err := c.SetSession(ctx, "claude", "cccc", SessionPatch{Archived: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if got := list(); got != "aaaa,cccc,bbbb" {
		t.Fatalf("unarchived: %s", got)
	}

	// Rename, cut at 200 characters, and back to the transcript's title.
	orig, _ := c.session(ctx, "claude", "aaaa")
	s, err = c.SetSession(ctx, "claude", "aaaa", SessionPatch{Title: ptr("  Il mio\ntitolo  ")})
	if err != nil || s.Title != "Il mio titolo" || s.CustomTitle != "Il mio titolo" {
		t.Fatalf("rename: %+v %v", s, err)
	}
	s, _ = c.SetSession(ctx, "claude", "aaaa", SessionPatch{Title: ptr(strings.Repeat("è", 300))})
	if len([]rune(s.Title)) != MaxTitleChars {
		t.Fatalf("long title kept %d characters", len([]rune(s.Title)))
	}
	s, _ = c.SetSession(ctx, "claude", "aaaa", SessionPatch{Title: ptr("")})
	if s.Title != orig.Title || s.CustomTitle != "" || !s.Pinned {
		t.Fatalf("reset: %+v (was %+v)", s, orig)
	}
	if _, err := c.SetSession(ctx, "claude", "nope", SessionPatch{Pinned: ptr(true)}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown session: %v", err)
	}

	// Projects: pinned first, renamed, archived.
	p, err := c.SetProject(ctx, `D:\other`, ProjectPatch{Pinned: ptr(true), Name: ptr("Altro")})
	if err != nil || !p.Pinned || p.Name != "Altro" || p.CustomName != "Altro" {
		t.Fatalf("project patch: %+v %v", p, err)
	}
	projects, _ = c.Projects(ctx)
	if len(projects) != 2 || projects[0].Path != `D:\other` {
		t.Fatalf("pinned project first: %+v", projects)
	}
	p, _ = c.SetProject(ctx, `D:\other`, ProjectPatch{Name: ptr(""), Archived: ptr(true)})
	if p.Name != "other" || !p.Archived {
		t.Fatalf("project reset and archive: %+v", p)
	}
	projects, _ = c.Projects(ctx)
	arch, _ = c.Archived(ctx)
	if len(projects) != 1 || len(arch.Projects) != 1 || arch.Projects[0].Path != `D:\other` {
		t.Fatalf("archived project: %+v / %+v", projects, arch.Projects)
	}
	if _, err := c.SetProject(ctx, `D:\missing`, ProjectPatch{Pinned: ptr(true)}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown project: %v", err)
	}
}

func TestCodexCustomTitleBeatsThreadName(t *testing.T) {
	ctx := context.Background()
	c, roots := setup(t)
	c.Scan(ctx)
	var id string
	c.db.QueryRow("SELECT session_id FROM transcripts WHERE provider = 'codex'").Scan(&id)
	index := filepath.Join(filepath.Dir(roots.CodexSessions), "session_index.jsonl")
	if err := os.WriteFile(index, []byte(`{"id":"`+id+`","thread_name":"Nome del thread"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := c.session(ctx, "codex", id)
	if err != nil || s.Title != "Nome del thread" {
		t.Fatalf("thread name: %+v %v", s, err)
	}
	s, _ = c.SetSession(ctx, "codex", id, SessionPatch{Title: ptr("Mio")})
	if s.Title != "Mio" {
		t.Fatalf("custom title: %+v", s)
	}
	s, _ = c.SetSession(ctx, "codex", id, SessionPatch{Title: ptr("")})
	if s.Title != "Nome del thread" {
		t.Fatalf("after reset: %+v", s)
	}
}

func TestDeleteOnlyInsideRoots(t *testing.T) {
	ctx := context.Background()
	c, roots := emptyCatalog(t)
	path := claudeSession(t, roots, "D--proj", "aaaa", `D:\proj`, "2026-12-19T09:00:00.000Z", "ciao", "ok")
	sub := filepath.Join(filepath.Dir(path), "aaaa", "subagents", "agent-x.jsonl")
	os.MkdirAll(filepath.Dir(sub), 0o755)
	os.WriteFile(sub, []byte("{}\n"), 0o644)
	keep := claudeSession(t, roots, "D--proj", "bbbb", `D:\proj`, "2026-12-19T10:00:00.000Z", "resto", "ok")
	c.Scan(ctx)
	c.SetSession(ctx, "claude", "aaaa", SessionPatch{Pinned: ptr(true)})
	c.db.Exec("INSERT INTO session_links VALUES ('claude','zzzz','claude','aaaa','clear',1)")
	c.IndexSearch(ctx)
	if _, err := c.Messages(ctx, "claude", "aaaa", 10, 0); err != nil {
		t.Fatal(err)
	}

	if err := c.Delete(ctx, "claude", "aaaa"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{path, filepath.Join(filepath.Dir(path), "aaaa")} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s still there: %v", p, err)
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("another session's file went: %v", err)
	}
	for table, where := range map[string]string{
		"transcripts":   "session_id = 'aaaa'",
		"session_prefs": "session_id = 'aaaa'",
		"session_links": "to_id = 'aaaa'",
		"search_files":  "session_id = 'aaaa'",
		"search_text":   "session_id = 'aaaa'",
	} {
		var n int
		c.db.QueryRow("SELECT COUNT(*) FROM " + table + " WHERE " + where).Scan(&n)
		if n != 0 {
			t.Errorf("%s keeps %d rows", table, n)
		}
	}
	if err := c.Delete(ctx, "claude", "aaaa"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}

	// A transcript the catalog knows outside the roots is never touched.
	outside := filepath.Join(t.TempDir(), "eeee.jsonl")
	os.WriteFile(outside, []byte("{}\n"), 0o644)
	os.MkdirAll(filepath.Join(filepath.Dir(outside), "eeee"), 0o755)
	c.db.Exec(`INSERT INTO transcripts (path, provider, session_id, cwd, title, first_ts, last_ts, model, subagent, mtime_ns, size)
		VALUES (?, 'claude', 'eeee', 'D:\x', 't', '', '', '', 0, 0, 0)`, outside)
	if err := c.Delete(ctx, "claude", "eeee"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("file outside the roots deleted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(outside), "eeee")); err != nil {
		t.Fatalf("folder outside the roots deleted: %v", err)
	}
	if !inside(roots.ClaudeProjects, filepath.Join(roots.ClaudeProjects, "a", "b.jsonl")) ||
		inside(roots.ClaudeProjects, filepath.Join(roots.ClaudeProjects, "..", "x.jsonl")) ||
		inside(roots.ClaudeProjects, roots.ClaudeProjects) ||
		inside(roots.ClaudeProjects, roots.ClaudeProjects+"-evil"+string(filepath.Separator)+"x.jsonl") {
		t.Fatal("inside() is wrong")
	}
}

func TestSearch(t *testing.T) {
	ctx := context.Background()
	c, roots := emptyCatalog(t)
	path := claudeSession(t, roots, "D--proj", "aaaa", `D:\proj`, "2026-12-19T09:00:00.000Z", "Come attivo la modalità scura?", "Puoi farlo dalle impostazioni generali")
	claudeSession(t, roots, "D--proj", "bbbb", `D:\proj`, "2026-12-19T10:00:00.000Z", "Domanda tecnica", "Il server parla di modalità notturna e scura")
	c.Scan(ctx)
	if res, _ := c.Search(ctx, "modalita", 10); !res.Indexing {
		t.Fatal("indexing should be reported before the first pass")
	}
	if err := c.IndexSearch(ctx); err != nil {
		t.Fatal(err)
	}
	res, err := c.Search(ctx, "MODALITÀ scur", 10)
	if err != nil || res.Indexing || len(res.Results) != 2 {
		t.Fatalf("accents and prefixes: %+v %v", res, err)
	}
	res, _ = c.Search(ctx, "impostaz", 10)
	if len(res.Results) != 1 || res.Results[0].ID != "aaaa" || res.Results[0].ProjectName != "proj" ||
		!strings.Contains(res.Results[0].Snippet, MarkOpen+"impostazioni"+MarkClose) {
		t.Fatalf("snippet: %+v", res.Results)
	}
	if res, _ := c.Search(ctx, "uscitasegret", 10); len(res.Results) != 0 {
		t.Fatalf("tool output found: %+v", res.Results)
	}
	// FTS syntax typed by the user is only words.
	for _, q := range []string{`"server" OR x*`, `NEAR( a" -b :c`, `title : server`, `**`, `"`} {
		if _, err := c.Search(ctx, q, 10); err != nil {
			t.Fatalf("%q: %v", q, err)
		}
	}
	// A title match comes first, with no snippet when only the title matched.
	if _, err := c.SetSession(ctx, "claude", "aaaa", SessionPatch{Title: ptr("Zebra server")}); err != nil {
		t.Fatal(err)
	}
	res, _ = c.Search(ctx, "server", 10)
	if len(res.Results) != 2 || res.Results[0].ID != "aaaa" || res.Results[0].Snippet != "" || res.Results[0].Title != "Zebra server" ||
		!strings.Contains(res.Results[1].Snippet, MarkOpen) {
		t.Fatalf("title first: %+v", res.Results)
	}
	c.SetSession(ctx, "claude", "aaaa", SessionPatch{Archived: ptr(true)})
	res, _ = c.Search(ctx, "zebra", 10)
	if len(res.Results) != 1 || !res.Results[0].Archived {
		t.Fatalf("archived result: %+v", res.Results)
	}
	// A file that leaves the catalog leaves the search.
	os.Remove(path)
	c.Scan(ctx)
	c.IndexSearch(ctx)
	if res, _ := c.Search(ctx, "impostaz", 10); len(res.Results) != 0 {
		t.Fatalf("removed file still found: %+v", res.Results)
	}
	var n int
	c.db.QueryRow("SELECT COUNT(*) FROM search_text").Scan(&n)
	if n != 1 {
		t.Fatalf("search_text keeps %d rows", n)
	}
	// An unchanged file is not read again.
	before := 0
	c.db.QueryRow("SELECT doc_id FROM search_files").Scan(&before)
	c.IndexSearch(ctx)
	after := 0
	c.db.QueryRow("SELECT doc_id FROM search_files").Scan(&after)
	if before != after {
		t.Fatalf("unchanged file reindexed: %d → %d", before, after)
	}
}
