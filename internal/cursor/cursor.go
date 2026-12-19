// Package cursor is the Cursor Agent CLI (cursor-agent) as a GodCLI agent: its
// chats are read from ~/.cursor/chats into mirrors the catalog lists, and a
// message runs one "cursor-agent -p" turn.
package cursor

import (
	"bufio"
	"context"
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/transcript"
)

// Name is the provider name.
const Name = "cursor"

// Binary is the program the CLI is installed as.
const Binary = "cursor-agent"

// Provider reads and runs Cursor Agent chats.
type Provider struct {
	// Home is the user's home folder (~/.cursor is there).
	Home string
	cat  *catalog.Catalog
	db   *sql.DB
	// lookPath resolves the program; replaced in tests.
	lookPath func(string) (string, error)

	mu   sync.Mutex
	seen map[string]string // store.db path -> size and times when last mirrored
}

// New returns a Provider; home is the user's home folder.
func New(home string, db *sql.DB, cat *catalog.Catalog) *Provider {
	return &Provider{Home: home, cat: cat, db: db, lookPath: exec.LookPath, seen: map[string]string{}}
}

// SetLookPath replaces how the program is found (tests use a fake CLI).
func (p *Provider) SetLookPath(f func(string) (string, error)) { p.lookPath = f }

func (p *Provider) chatsDir() string { return filepath.Join(p.Home, ".cursor", "chats") }

// folderHash is how Cursor names a project's chats folder: md5 of the path as written.
func folderHash(cwd string) string {
	sum := md5.Sum([]byte(cwd))
	return hex.EncodeToString(sum[:])
}

// folders maps a chats folder name to the project folder it stands for.
func (p *Provider) folders(ctx context.Context) map[string]string {
	out := map[string]string{}
	add := func(cwd string) {
		cwd = strings.TrimSpace(cwd)
		if cwd == "" {
			return
		}
		for _, v := range []string{cwd, strings.TrimRight(cwd, `\/`)} {
			out[folderHash(v)] = cwd
		}
		if len(cwd) > 1 && cwd[1] == ':' {
			// The drive letter as either case.
			out[folderHash(strings.ToLower(cwd[:1])+cwd[1:])] = cwd
			out[folderHash(strings.ToUpper(cwd[:1])+cwd[1:])] = cwd
		}
	}
	if p.db != nil {
		for _, q := range []string{"SELECT DISTINCT cwd FROM transcripts", "SELECT path FROM more_added_projects", "SELECT cwd FROM more_provider_sessions"} {
			rows, err := p.db.QueryContext(ctx, q)
			if err != nil {
				continue
			}
			for rows.Next() {
				var s string
				if rows.Scan(&s) == nil {
					add(s)
				}
			}
			rows.Close()
		}
	}
	// Cursor's own project folders say which workspace they were for.
	root := filepath.Join(p.Home, ".cursor", "projects")
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && path != root && strings.Count(strings.TrimPrefix(path, root), string(filepath.Separator)) > 3 {
			return filepath.SkipDir
		}
		if !d.IsDir() && d.Name() == "worker.log" {
			if ws := workspacePath(path); ws != "" {
				add(ws)
			}
		}
		return nil
	})
	return out
}

// workspacePath reads the first "workspacePath=" line of a worker.log.
func workspacePath(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for n := 0; sc.Scan() && n < 2000; n++ {
		if _, v, ok := strings.Cut(sc.Text(), "workspacePath="); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// recorded are the sessions GodCLI started, with their folder and start time.
func (p *Provider) recorded(ctx context.Context) map[string]struct {
	cwd     string
	created time.Time
} {
	out := map[string]struct {
		cwd     string
		created time.Time
	}{}
	if p.db == nil {
		return out
	}
	rows, err := p.db.QueryContext(ctx, "SELECT session_id, cwd, created_at FROM more_provider_sessions WHERE provider = ?", Name)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, cwd string
		var at int64
		if rows.Scan(&id, &cwd, &at) == nil {
			out[id] = struct {
				cwd     string
				created time.Time
			}{cwd, time.UnixMilli(at)}
		}
	}
	return out
}

func (p *Provider) record(id, cwd string) {
	if p.db == nil {
		return
	}
	_, _ = p.db.Exec("INSERT INTO more_provider_sessions (provider, session_id, cwd, created_at) VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING",
		Name, id, cwd, time.Now().UnixMilli())
}

// Sync mirrors every chat that changed since the last call; it returns how many it wrote.
func (p *Provider) Sync(ctx context.Context) int {
	dirs, err := os.ReadDir(p.chatsDir())
	if err != nil {
		return 0
	}
	folders := p.folders(ctx)
	rec := p.recorded(ctx)
	wrote := 0
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		chats, _ := os.ReadDir(filepath.Join(p.chatsDir(), d.Name()))
		for _, c := range chats {
			if ctx.Err() != nil {
				return wrote
			}
			if !c.IsDir() || !validID(c.Name()) {
				continue
			}
			cwd := folders[d.Name()]
			created := time.Time{}
			if r, ok := rec[c.Name()]; ok {
				cwd, created = r.cwd, r.created
			}
			if cwd == "" {
				continue // a chat whose folder is unknown cannot be listed under a project
			}
			if p.mirror(ctx, filepath.Join(p.chatsDir(), d.Name(), c.Name()), c.Name(), cwd, created) {
				wrote++
			}
		}
	}
	return wrote
}

// SyncOne mirrors one chat now (during a turn).
func (p *Provider) SyncOne(ctx context.Context, id, cwd string) bool {
	if !validID(id) {
		return false
	}
	matches, _ := filepath.Glob(filepath.Join(p.chatsDir(), "*", id, "store.db"))
	if len(matches) == 0 {
		return false
	}
	created := time.Time{}
	if r, ok := p.recorded(ctx)[id]; ok {
		created = r.created
		if cwd == "" {
			cwd = r.cwd
		}
	}
	return cwd != "" && p.mirror(ctx, filepath.Dir(matches[0]), id, cwd, created)
}

// mirror writes the mirror of one chat folder when its store changed.
func (p *Provider) mirror(ctx context.Context, dir, id, cwd string, created time.Time) bool {
	store := filepath.Join(dir, "store.db")
	info, err := os.Stat(store)
	if err != nil {
		return false
	}
	last := info.ModTime()
	stamp := info.ModTime().String() + "|" + itoa(info.Size())
	if w, err := os.Stat(store + "-wal"); err == nil {
		stamp += "|" + w.ModTime().String() + "|" + itoa(w.Size())
		if w.ModTime().After(last) {
			last = w.ModTime()
		}
	}
	target := p.cat.MirrorPath(Name, id)
	if target == "" {
		return false
	}
	p.mu.Lock()
	same := p.seen[store] == stamp
	p.mu.Unlock()
	if same {
		if _, err := os.Stat(target); err == nil {
			return false
		}
	}
	if created.IsZero() {
		if di, err := os.Stat(dir); err == nil && di.ModTime().Before(last) {
			created = di.ModTime()
		} else {
			created = last
		}
	}
	chat, err := ReadStore(ctx, store, created, id)
	if err != nil {
		return false
	}
	title := chat.Title
	if title == "" {
		title = "Cursor"
	}
	h := transcript.MirrorHeader{Provider: transcript.ProviderCursor, SessionID: id, Cwd: cwd, Title: title, Model: chat.Model,
		FirstTimestamp: created.UTC().Format(time.RFC3339Nano), LastTimestamp: last.UTC().Format(time.RFC3339Nano)}
	wrote, err := transcript.WriteMirror(target, h, chat.Messages)
	if err != nil {
		return false
	}
	p.mu.Lock()
	p.seen[store] = stamp
	p.mu.Unlock()
	if wrote {
		_ = p.cat.IndexFile(ctx, target)
	}
	return wrote
}

// Run mirrors the chats now and then every interval, until ctx ends.
func (p *Provider) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		p.Sync(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// validID accepts Cursor's chat ids (uuids): letters, digits and dashes.
func validID(id string) bool {
	if id == "" || len(id) > 80 {
		return false
	}
	for _, r := range id {
		if !(r == '-' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return true
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
