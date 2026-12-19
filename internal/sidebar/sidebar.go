// Package sidebar keeps what the sidebar arranges beyond the catalog: sessions nested under
// other sessions, the colour of each project folder, and which folders are git worktrees of
// another project.
//
// Nesting is stored in more_nested_sessions, the table the sessions MCP server writes when a
// session creates one nested under itself, so both kinds show the same way.
package sidebar

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// MaxDepth is how deep sessions nest by hand: a top-level session has depth 0.
const MaxDepth = 8

// Colors are the colours a project folder can take ("" is none).
var Colors = []string{"red", "orange", "yellow", "green", "teal", "blue", "purple", "pink"}

var (
	// ErrNotFound: the session is not in the catalog.
	ErrNotFound = errors.New("session not found")
	// ErrSelf: a session cannot nest under itself.
	ErrSelf = errors.New("a session cannot nest under itself")
	// ErrCycle: the parent is already nested under the session.
	ErrCycle = errors.New("the parent is nested under the session")
	// ErrTooDeep: the tree would go deeper than MaxDepth.
	ErrTooDeep = errors.New("sessions nest too deep")
	// ErrBadColor: not one of Colors.
	ErrBadColor = errors.New("unknown colour")
)

// Ref names one session.
type Ref struct {
	Provider string `json:"provider"`
	ID       string `json:"sessionId"`
}

func (r Ref) valid() bool {
	return r.Provider != "" && r.ID != "" && len(r.Provider) < 40 && len(r.ID) < 300
}

// Nest is a session shown under another.
type Nest struct {
	Ref
	Parent Ref `json:"parent"`
}

// Store reads and writes the sidebar's choices.
type Store struct{ db *sql.DB }

// New returns a Store on db (opened with store.Open, so the tables exist).
func New(db *sql.DB) *Store { return &Store{db: db} }

// Nests lists every nested session.
func (s *Store) Nests(ctx context.Context) ([]Nest, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT provider, session_id, parent_provider, parent_session_id
		FROM more_nested_sessions ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Nest{}
	for rows.Next() {
		var n Nest
		if err := rows.Scan(&n.Provider, &n.ID, &n.Parent.Provider, &n.Parent.ID); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// parents maps each nested session to its parent.
func (s *Store) parents(ctx context.Context) (map[Ref]Ref, error) {
	list, err := s.Nests(ctx)
	if err != nil {
		return nil, err
	}
	m := make(map[Ref]Ref, len(list))
	for _, n := range list {
		m[n.Ref] = n.Parent
	}
	return m, nil
}

// depthOf counts the steps from r up to a top-level session (bounded, so a broken table cannot loop).
func depthOf(parents map[Ref]Ref, r Ref) int {
	d := 0
	for p, ok := parents[r]; ok && d <= len(parents); p, ok = parents[p] {
		d++
	}
	return d
}

// descendants are the sessions under r, each with its distance from r (1 for a child).
func descendants(parents map[Ref]Ref, r Ref) map[Ref]int {
	children := map[Ref][]Ref{}
	for c, p := range parents {
		children[p] = append(children[p], c)
	}
	out := map[Ref]int{}
	level := []Ref{r}
	for d := 1; len(level) > 0 && d <= len(parents); d++ {
		var next []Ref
		for _, x := range level {
			for _, c := range children[x] {
				if _, seen := out[c]; !seen && c != r {
					out[c] = d
					next = append(next, c)
				}
			}
		}
		level = next
	}
	return out
}

// known reports whether the catalog lists the session.
func (s *Store) known(ctx context.Context, r Ref) (bool, error) {
	var one int
	err := s.db.QueryRowContext(ctx, "SELECT 1 FROM transcripts WHERE provider = ? AND session_id = ? AND subagent = 0 LIMIT 1", r.Provider, r.ID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// SetParent puts child under parent (moving it, with what is under it, when it was nested
// elsewhere). It refuses a cycle and a tree deeper than MaxDepth.
func (s *Store) SetParent(ctx context.Context, child, parent Ref) error {
	if !child.valid() || !parent.valid() {
		return ErrNotFound
	}
	if child == parent {
		return ErrSelf
	}
	for _, r := range []Ref{child, parent} {
		ok, err := s.known(ctx, r)
		if err != nil {
			return err
		}
		if !ok {
			return ErrNotFound
		}
	}
	parents, err := s.parents(ctx)
	if err != nil {
		return err
	}
	below := descendants(parents, child)
	if _, under := below[parent]; under {
		return ErrCycle
	}
	depth := depthOf(parents, parent) + 1
	for _, d := range below {
		if depth+d > MaxDepth {
			return ErrTooDeep
		}
	}
	if depth > MaxDepth {
		return ErrTooDeep
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO more_nested_sessions
		(provider, session_id, parent_provider, parent_session_id, depth, created_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (provider, session_id) DO UPDATE SET parent_provider = excluded.parent_provider,
		parent_session_id = excluded.parent_session_id, depth = excluded.depth`,
		child.Provider, child.ID, parent.Provider, parent.ID, depth, time.Now().UnixMilli()); err != nil {
		return err
	}
	if err := redepth(ctx, tx, below, depth); err != nil {
		return err
	}
	return tx.Commit()
}

// Unnest brings a session back to the top level; what is under it stays under it.
func (s *Store) Unnest(ctx context.Context, child Ref) error {
	parents, err := s.parents(ctx)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM more_nested_sessions WHERE provider = ? AND session_id = ?", child.Provider, child.ID); err != nil {
		return err
	}
	if err := redepth(ctx, tx, descendants(parents, child), 0); err != nil {
		return err
	}
	return tx.Commit()
}

// redepth writes the depth of the sessions under one at depth top (the MCP server's limit reads it).
func redepth(ctx context.Context, tx *sql.Tx, below map[Ref]int, top int) error {
	for r, d := range below {
		if _, err := tx.ExecContext(ctx, "UPDATE more_nested_sessions SET depth = ? WHERE provider = ? AND session_id = ?", top+d, r.Provider, r.ID); err != nil {
			return err
		}
	}
	return nil
}

// ValidColor reports whether c is one of Colors or "".
func ValidColor(c string) bool {
	if c == "" {
		return true
	}
	for _, x := range Colors {
		if x == c {
			return true
		}
	}
	return false
}

// SetColor colours a project folder; "" takes the colour away.
func (s *Store) SetColor(ctx context.Context, path, color string) error {
	if !ValidColor(color) {
		return ErrBadColor
	}
	if path == "" || len(path) > 4096 {
		return ErrNotFound
	}
	if color == "" {
		_, err := s.db.ExecContext(ctx, "DELETE FROM sidebar_project_colors WHERE path = ?", path)
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO sidebar_project_colors (path, color, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (path) DO UPDATE SET color = excluded.color, updated_at = excluded.updated_at`, path, color, time.Now().UnixMilli())
	return err
}

// ProjectColors maps each coloured folder to its colour.
func (s *Store) ProjectColors(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT path, color FROM sidebar_project_colors")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var p, c string
		if err := rows.Scan(&p, &c); err != nil {
			return nil, err
		}
		if ValidColor(c) {
			out[p] = c
		}
	}
	return out, rows.Err()
}

// MainRepo is the folder of the main checkout when dir is a linked git worktree ("" otherwise).
// A worktree's .git is a file "gitdir: <main>/.git/worktrees/<name>"; only that file is read,
// git itself is not run.
func MainRepo(dir string) string {
	f := filepath.Join(dir, ".git")
	info, err := os.Lstat(f)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return ""
	}
	b, err := os.ReadFile(f)
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(strings.SplitN(string(b), "\n", 2)[0])
	gitdir, ok := strings.CutPrefix(line, "gitdir:")
	if !ok {
		return ""
	}
	gitdir = strings.TrimSpace(gitdir)
	if !filepath.IsAbs(gitdir) {
		gitdir = filepath.Join(dir, gitdir)
	}
	gitdir = filepath.Clean(gitdir)
	worktrees := filepath.Dir(gitdir)
	dotGit := filepath.Dir(worktrees)
	if !strings.EqualFold(filepath.Base(worktrees), "worktrees") || !strings.EqualFold(filepath.Base(dotGit), ".git") {
		return ""
	}
	main := filepath.Dir(dotGit)
	if main == filepath.Clean(dir) {
		return ""
	}
	return main
}

// Worktrees maps each folder of paths that is a git worktree to the folder of its main checkout.
func Worktrees(paths []string) map[string]string {
	out := map[string]string{}
	for _, p := range paths {
		if m := MainRepo(p); m != "" {
			out[p] = m
		}
	}
	return out
}
