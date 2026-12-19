package extras

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// API key limits.
const (
	KeyPrefix     = "gdk_"
	MaxKeys       = 20
	MaxKeyName    = 80
	KeyRatePerMin = 60
)

// Errors of the API keys.
var (
	ErrBadKey       = errors.New("invalid or disabled API key")
	ErrRateLimited  = errors.New("too many requests with this key: wait a minute")
	ErrTooManyKeys  = errors.New("too many API keys")
	ErrBadKeyName   = errors.New("the name must be 1 to 80 characters")
	ErrBadProjects  = errors.New("projects must be absolute local folders (at most 50)")
	errProjectLimit = 50
)

// APIKey is a key as the interface sees it: never the key itself.
type APIKey struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Prefix string `json:"prefix"`
	// Projects limits the key to these folders; empty: every project GodCLI knows.
	Projects   []string `json:"projects"`
	Active     bool     `json:"active"`
	CreatedAt  string   `json:"createdAt"`
	LastUsedAt string   `json:"lastUsedAt,omitempty"`
	userID     int64
}

// Keys keeps the API keys, as SHA-256 hashes (a key is 256 random bits, so a
// fast hash is enough: there is nothing to guess).
type Keys struct {
	DB  *sql.DB
	now func() time.Time

	mu      sync.Mutex
	buckets map[int64]*bucket
}

type bucket struct {
	start time.Time
	n     int
	used  time.Time
}

// NewKeys returns the API keys store.
func NewKeys(db *sql.DB) *Keys {
	return &Keys{DB: db, now: time.Now, buckets: map[int64]*bucket{}}
}

func hashKey(k string) string {
	h := sha256.Sum256([]byte(k))
	return hex.EncodeToString(h[:])
}

func cleanName(name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" || len([]rune(name)) > MaxKeyName {
		return "", ErrBadKeyName
	}
	return name, nil
}

// CleanProjects validates a list of project folders.
func CleanProjects(list []string) ([]string, error) {
	if len(list) > errProjectLimit {
		return nil, ErrBadProjects
	}
	out := []string{}
	seen := map[string]bool{}
	for _, p := range list {
		p = strings.TrimSpace(p)
		if p == "" || !filepath.IsAbs(p) || strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//") || strings.ContainsRune(p, 0) {
			return nil, ErrBadProjects
		}
		p = filepath.Clean(p)
		if k := SamePathKey(p); !seen[k] {
			seen[k] = true
			out = append(out, p)
		}
	}
	return out, nil
}

// SamePathKey is a path as compared for equality (Windows ignores case).
func SamePathKey(p string) string {
	p = filepath.Clean(p)
	if filepath.Separator == '\\' {
		return strings.ToLower(p)
	}
	return p
}

func (k *Keys) scan(rows *sql.Rows) ([]APIKey, error) {
	defer rows.Close()
	out := []APIKey{}
	for rows.Next() {
		var a APIKey
		var projects string
		var active int
		var created, used int64
		if err := rows.Scan(&a.ID, &a.userID, &a.Name, &a.Prefix, &projects, &active, &created, &used); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(projects), &a.Projects)
		if a.Projects == nil {
			a.Projects = []string{}
		}
		a.Active = active != 0
		a.CreatedAt = time.Unix(created, 0).UTC().Format(time.RFC3339)
		if used != 0 {
			a.LastUsedAt = time.Unix(used, 0).UTC().Format(time.RFC3339)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

const keyCols = `id, user_id, name, prefix, projects, active, created_at, last_used_at`

// List returns the user's keys, newest first.
func (k *Keys) List(ctx context.Context, userID int64) ([]APIKey, error) {
	rows, err := k.DB.QueryContext(ctx, `SELECT `+keyCols+` FROM extras_api_keys WHERE user_id = ? ORDER BY created_at DESC, id DESC`, userID)
	if err != nil {
		return nil, err
	}
	return k.scan(rows)
}

func (k *Keys) get(ctx context.Context, userID, id int64) (APIKey, error) {
	rows, err := k.DB.QueryContext(ctx, `SELECT `+keyCols+` FROM extras_api_keys WHERE user_id = ? AND id = ?`, userID, id)
	if err != nil {
		return APIKey{}, err
	}
	list, err := k.scan(rows)
	if err != nil {
		return APIKey{}, err
	}
	if len(list) == 0 {
		return APIKey{}, ErrNotFound
	}
	return list[0], nil
}

// Create makes a key and returns it with its secret, which is shown only now.
func (k *Keys) Create(ctx context.Context, userID int64, name string, projects []string) (APIKey, string, error) {
	name, err := cleanName(name)
	if err != nil {
		return APIKey{}, "", err
	}
	projects, err = CleanProjects(projects)
	if err != nil {
		return APIKey{}, "", err
	}
	var n int
	if err := k.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM extras_api_keys WHERE user_id = ?`, userID).Scan(&n); err != nil {
		return APIKey{}, "", err
	}
	if n >= MaxKeys {
		return APIKey{}, "", ErrTooManyKeys
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return APIKey{}, "", err
	}
	secret := KeyPrefix + base64.RawURLEncoding.EncodeToString(raw)
	data, _ := json.Marshal(projects)
	res, err := k.DB.ExecContext(ctx, `INSERT INTO extras_api_keys (user_id, name, prefix, hash, projects, active, created_at) VALUES (?, ?, ?, ?, ?, 1, ?)`,
		userID, name, secret[:len(KeyPrefix)+6], hashKey(secret), string(data), k.now().Unix())
	if err != nil {
		return APIKey{}, "", err
	}
	id, _ := res.LastInsertId()
	a, err := k.get(ctx, userID, id)
	return a, secret, err
}

// KeyPatch changes a key; nil fields stay.
type KeyPatch struct {
	Name     *string   `json:"name"`
	Active   *bool     `json:"active"`
	Projects *[]string `json:"projects"`
}

// Update changes a key's name, state or projects.
func (k *Keys) Update(ctx context.Context, userID, id int64, p KeyPatch) (APIKey, error) {
	if _, err := k.get(ctx, userID, id); err != nil {
		return APIKey{}, err
	}
	if p.Name != nil {
		name, err := cleanName(*p.Name)
		if err != nil {
			return APIKey{}, err
		}
		if _, err := k.DB.ExecContext(ctx, `UPDATE extras_api_keys SET name = ? WHERE id = ? AND user_id = ?`, name, id, userID); err != nil {
			return APIKey{}, err
		}
	}
	if p.Active != nil {
		v := 0
		if *p.Active {
			v = 1
		}
		if _, err := k.DB.ExecContext(ctx, `UPDATE extras_api_keys SET active = ? WHERE id = ? AND user_id = ?`, v, id, userID); err != nil {
			return APIKey{}, err
		}
	}
	if p.Projects != nil {
		list, err := CleanProjects(*p.Projects)
		if err != nil {
			return APIKey{}, err
		}
		data, _ := json.Marshal(list)
		if _, err := k.DB.ExecContext(ctx, `UPDATE extras_api_keys SET projects = ? WHERE id = ? AND user_id = ?`, string(data), id, userID); err != nil {
			return APIKey{}, err
		}
	}
	return k.get(ctx, userID, id)
}

// Delete removes a key for good.
func (k *Keys) Delete(ctx context.Context, userID, id int64) error {
	res, err := k.DB.ExecContext(ctx, `DELETE FROM extras_api_keys WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	k.mu.Lock()
	delete(k.buckets, id)
	k.mu.Unlock()
	return nil
}

// Authenticate finds the active key a request carries and counts the request.
func (k *Keys) Authenticate(ctx context.Context, secret string) (APIKey, error) {
	if !strings.HasPrefix(secret, KeyPrefix) || len(secret) < 20 || len(secret) > 200 {
		return APIKey{}, ErrBadKey
	}
	rows, err := k.DB.QueryContext(ctx, `SELECT `+keyCols+` FROM extras_api_keys WHERE hash = ?`, hashKey(secret))
	if err != nil {
		return APIKey{}, err
	}
	list, err := k.scan(rows)
	if err != nil {
		return APIKey{}, err
	}
	if len(list) == 0 || !list[0].Active {
		return APIKey{}, ErrBadKey
	}
	a := list[0]
	now := k.now()
	k.mu.Lock()
	b := k.buckets[a.ID]
	if b == nil || now.Sub(b.start) >= time.Minute {
		b = &bucket{start: now, used: bucketUsed(b)}
		k.buckets[a.ID] = b
	}
	b.n++
	over := b.n > KeyRatePerMin
	touch := now.Sub(b.used) > time.Minute
	if touch {
		b.used = now
	}
	k.mu.Unlock()
	if over {
		return APIKey{}, ErrRateLimited
	}
	if touch {
		_, _ = k.DB.ExecContext(ctx, `UPDATE extras_api_keys SET last_used_at = ? WHERE id = ?`, now.Unix(), a.ID)
	}
	return a, nil
}

func bucketUsed(b *bucket) time.Time {
	if b == nil {
		return time.Time{}
	}
	return b.used
}

// UserID is the owner of the key.
func (a APIKey) UserID() int64 { return a.userID }

// Allows reports whether the key may act in a project folder.
func (a APIKey) Allows(project string) bool {
	if len(a.Projects) == 0 {
		return true
	}
	want := SamePathKey(project)
	for _, p := range a.Projects {
		if SamePathKey(p) == want {
			return true
		}
	}
	return false
}
