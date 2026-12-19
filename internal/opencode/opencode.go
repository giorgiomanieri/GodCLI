// Package opencode is OpenCode as a GodCLI agent: its sessions are read from
// opencode.db into mirrors the catalog lists, and a message runs one turn on an
// "opencode serve" started for it, whose permission prompts become chat cards.
package opencode

import (
	"context"
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/transcript"
)

// Name is the provider name; Binary the program.
const (
	Name   = "opencode"
	Binary = "opencode"
)

// Provider reads and runs OpenCode sessions.
type Provider struct {
	// DBPath is opencode.db.
	DBPath   string
	cat      *catalog.Catalog
	db       *sql.DB
	lookPath func(string) (string, error)

	mu      sync.Mutex
	stamp   string
	updated map[string]time.Time
}

// DefaultDBPath follows XDG_DATA_HOME like OpenCode, else ~/.local/share/opencode.
func DefaultDBPath(home string) string {
	if x := os.Getenv("XDG_DATA_HOME"); x != "" {
		return filepath.Join(x, "opencode", "opencode.db")
	}
	return filepath.Join(home, ".local", "share", "opencode", "opencode.db")
}

// New returns a Provider reading dbPath.
func New(dbPath string, db *sql.DB, cat *catalog.Catalog) *Provider {
	return &Provider{DBPath: dbPath, cat: cat, db: db, lookPath: exec.LookPath, updated: map[string]time.Time{}}
}

// SetLookPath replaces how the program is found (tests use a fake CLI).
func (p *Provider) SetLookPath(f func(string) (string, error)) { p.lookPath = f }

func (p *Provider) dbStamp() string {
	s := ""
	for _, suffix := range []string{"", "-wal"} {
		if info, err := os.Stat(p.DBPath + suffix); err == nil {
			s += info.ModTime().String() + "|" + strconv.FormatInt(info.Size(), 10) + ";"
		}
	}
	return s
}

// Sync mirrors the sessions that changed since the last call; it returns how many it wrote.
func (p *Provider) Sync(ctx context.Context) int {
	stamp := p.dbStamp()
	p.mu.Lock()
	same := stamp == "" || stamp == p.stamp
	p.mu.Unlock()
	if same {
		return 0
	}
	db, err := openReadOnly(p.DBPath)
	if err != nil {
		return 0
	}
	defer db.Close()
	list, err := ListSessions(ctx, db, time.Time{})
	if err != nil {
		return 0
	}
	wrote := 0
	for _, s := range list {
		if ctx.Err() != nil {
			return wrote
		}
		p.mu.Lock()
		prev, seen := p.updated[s.ID]
		p.mu.Unlock()
		if seen && !s.Updated.After(prev) {
			if _, err := os.Stat(p.cat.MirrorPath(Name, s.ID)); err == nil {
				continue
			}
		}
		if p.mirror(ctx, db, s) {
			wrote++
		}
	}
	p.mu.Lock()
	p.stamp = stamp
	p.mu.Unlock()
	return wrote
}

// SyncOne mirrors one session now (during a turn).
func (p *Provider) SyncOne(ctx context.Context, id string) bool {
	db, err := openReadOnly(p.DBPath)
	if err != nil {
		return false
	}
	defer db.Close()
	list, err := ListSessions(ctx, db, time.Now().Add(-48*time.Hour))
	if err != nil {
		return false
	}
	for _, s := range list {
		if s.ID == id {
			return p.mirror(ctx, db, s)
		}
	}
	return false
}

func (p *Provider) mirror(ctx context.Context, db *sql.DB, s Session) bool {
	target := p.cat.MirrorPath(Name, s.ID)
	if target == "" || s.Cwd == "" {
		return false
	}
	msgs, model, err := ReadMessages(ctx, db, s.ID)
	if err != nil {
		return false
	}
	title := s.Title
	if title == "" {
		for _, m := range msgs {
			if m.Kind == transcript.KindText && m.Role == "user" {
				title = m.Content
				break
			}
		}
	}
	if title == "" {
		title = "OpenCode"
	}
	if s.Model != "" {
		model = s.Model
	}
	h := transcript.MirrorHeader{Provider: transcript.ProviderOpenCode, SessionID: s.ID, Cwd: s.Cwd, Title: title, Model: model,
		FirstTimestamp: s.Created.UTC().Format(time.RFC3339Nano), LastTimestamp: s.Updated.UTC().Format(time.RFC3339Nano)}
	wrote, err := transcript.WriteMirror(target, h, msgs)
	if err != nil {
		return false
	}
	p.mu.Lock()
	p.updated[s.ID] = s.Updated
	p.mu.Unlock()
	if wrote {
		_ = p.cat.IndexFile(ctx, target)
	}
	return wrote
}

// Run mirrors the sessions now and then every interval, until ctx ends.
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

func (p *Provider) record(id, cwd string) {
	if p.db == nil {
		return
	}
	_, _ = p.db.Exec("INSERT INTO more_provider_sessions (provider, session_id, cwd, created_at) VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING",
		Name, id, cwd, time.Now().UnixMilli())
}
