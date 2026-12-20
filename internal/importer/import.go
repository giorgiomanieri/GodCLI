package importer

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/giorgiomanieri/godcli/internal/extras"
	"github.com/giorgiomanieri/godcli/internal/settings"
)

// Categories that can be imported, in the order they are shown.
const (
	CatTitles     = "titles"
	CatPins       = "pins"
	CatArchived   = "archived"
	CatProjects   = "projects"
	CatAppearance = "appearance"
	CatLanguage   = "language"
	CatScheduled  = "scheduled"
	CatWebhooks   = "webhooks"
	CatVoice      = "voice"
)

// Categories lists them all.
var Categories = []string{CatTitles, CatPins, CatArchived, CatProjects, CatAppearance, CatLanguage, CatScheduled, CatWebhooks, CatVoice}

// What is only listed, with the reason it is not imported.
const (
	ListAPIKeys = "apiKeys"
	ListPlugins = "plugins"
	ListModels  = "models"
)

const (
	maxRows      = 100000
	maxTitle     = 200
	maxIDChars   = 200
	maxHookName  = 80
	maxVoiceText = 200
	maxVoiceKey  = 1000
	maxNames     = 50
)

// Count is what a category holds: found in the source, new for GodCLI (or imported).
type Count struct {
	ID    string `json:"id"`
	Found int    `json:"found"`
	New   int    `json:"new"`
}

// Listed is something shown only as a list: it cannot be brought over.
type Listed struct {
	ID     string   `json:"id"`
	Count  int      `json:"count"`
	Names  []string `json:"names,omitempty"`
	Reason string   `json:"reason"`
}

// VoiceInfo describes the voice settings found, never the key.
type VoiceInfo struct {
	Host     string `json:"host"`
	HasKey   bool   `json:"hasKey"`
	STTModel string `json:"sttModel,omitempty"`
	TTSModel string `json:"ttsModel,omitempty"`
	TTSVoice string `json:"ttsVoice,omitempty"`
}

// Report is the answer of a preview (Applied false: nothing written) and of an import.
type Report struct {
	Source     Source     `json:"source"`
	Categories []Count    `json:"categories"`
	ListOnly   []Listed   `json:"listOnly"`
	Language   string     `json:"language,omitempty"`
	Voice      *VoiceInfo `json:"voice,omitempty"`
	Applied    bool       `json:"applied"`
}

type srcSession struct {
	appID, provider, id, title, project string
	archived                            bool
}

type srcProject struct {
	path, name        string
	starred, archived bool
}

type srcScheduled struct {
	id, session, text string
	due               time.Time
}

type srcHook struct{ label, url string }

// data is what was read from the source.
type data struct {
	sessions  []srcSession
	byApp     map[string]int
	pinned    []string // app session ids, most recent pin first
	projects  []srcProject
	used      map[string]bool // project folders that have sessions
	scheduled []srcScheduled
	hooks     []srcHook
	prefs     map[string]string
	apiKeys   int
	models    int
	env       map[string]string

	listPlugins []string
}

// Preview says what an import would bring, writing nothing.
func (s *Service) Preview(ctx context.Context, userID int64, path string) (Report, error) {
	return s.run(ctx, userID, path, Categories, false)
}

// Import brings the chosen categories over, in one transaction. Running it again
// adds nothing twice: GodCLI's own choices are kept, and each scheduled message
// and webhook is remembered once imported.
func (s *Service) Import(ctx context.Context, userID int64, path string, cats []string) (Report, error) {
	if len(cats) == 0 || len(cats) > len(Categories) {
		return Report{}, ErrCategory
	}
	var list []string
	for _, c := range Categories {
		if slices.Contains(cats, c) {
			list = append(list, c)
		}
	}
	for _, c := range cats {
		if !slices.Contains(Categories, c) {
			return Report{}, ErrCategory
		}
	}
	return s.run(ctx, userID, path, list, true)
}

func (s *Service) run(ctx context.Context, userID int64, path string, cats []string, apply bool) (Report, error) {
	if !s.mu.TryLock() {
		return Report{}, ErrBusy
	}
	defer s.mu.Unlock()
	src, err := s.Resolve(path)
	if err != nil {
		return Report{}, err
	}
	sdb, cleanup, err := s.open(&src)
	if err != nil {
		return Report{}, err
	}
	d, err := read(ctx, sdb)
	cleanup()
	if err != nil {
		return Report{}, ErrUnreadable
	}
	d.env = src.env
	d.listPlugins = s.plugins()

	rep := Report{Source: src, Categories: []Count{}, ListOnly: d.listOnly(), Applied: apply}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return Report{}, err
	}
	defer tx.Rollback()
	w := &writer{tx: tx, ctx: ctx, user: userID, now: s.Now()}
	for _, c := range cats {
		var n Count
		switch c {
		case CatTitles:
			n, err = w.titles(d)
		case CatPins:
			n, err = w.pins(d)
		case CatArchived:
			n, err = w.archived(d)
		case CatProjects:
			n, err = w.added(d)
		case CatAppearance:
			n, err = w.appearance(d)
		case CatLanguage:
			n, rep.Language = language(d)
		case CatScheduled:
			n, err = w.scheduledMessages(d)
		case CatWebhooks:
			n, err = w.webhooks(d)
		case CatVoice:
			n, rep.Voice, err = w.voice(d)
		}
		if err != nil {
			return Report{}, err
		}
		n.ID = c
		rep.Categories = append(rep.Categories, n)
	}
	if err := w.exec("DELETE FROM session_prefs WHERE title = '' AND pinned_at IS NULL AND archived_at IS NULL"); err != nil {
		return Report{}, err
	}
	if err := w.exec("DELETE FROM project_prefs WHERE name = '' AND pinned_at IS NULL AND archived_at IS NULL"); err != nil {
		return Report{}, err
	}
	if apply {
		if err := tx.Commit(); err != nil {
			return Report{}, err
		}
	}
	return rep, nil
}

// ---- reading the source ----

func columns(ctx context.Context, db *sql.DB, table string) map[string]bool {
	out := map[string]bool{}
	rows, err := db.QueryContext(ctx, "SELECT name FROM pragma_table_info(?)", table)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil {
			out[n] = true
		}
	}
	return out
}

func cleanPath(p string) string {
	p = strings.TrimSpace(p)
	if !localAbs(p) {
		return ""
	}
	return filepath.Clean(p)
}

func read(ctx context.Context, db *sql.DB) (*data, error) {
	d := &data{byApp: map[string]int{}, used: map[string]bool{}, prefs: map[string]string{}}
	str := func(v sql.NullString) string { return strings.TrimSpace(v.String) }

	if sc := columns(ctx, db, "sessions"); sc["session_id"] {
		pick := func(col, alt string) string {
			if sc[col] {
				return col
			}
			return alt
		}
		q := "SELECT session_id, " + pick("provider", "'claude'") + ", " + pick("provider_session_id", "NULL") + ", " +
			pick("custom_name", "NULL") + ", " + pick("project_path", "NULL") + ", " + pick("moved_to_project_path", "NULL") + ", " +
			pick("isArchived", "0") + " FROM sessions LIMIT ?"
		rows, err := db.QueryContext(ctx, q, maxRows)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var app string
			var prov, pid, name, proj, moved sql.NullString
			var arch sql.NullInt64
			if err := rows.Scan(&app, &prov, &pid, &name, &proj, &moved, &arch); err != nil {
				rows.Close()
				return nil, err
			}
			ss := srcSession{appID: app, provider: str(prov), id: str(pid), title: str(name), archived: arch.Int64 != 0}
			if ss.id == "" {
				ss.id = app
			}
			if p := cleanPath(str(moved)); p != "" {
				ss.project = p
			} else {
				ss.project = cleanPath(str(proj))
			}
			if ss.project != "" {
				d.used[strings.ToLower(ss.project)] = true
			}
			d.byApp[app] = len(d.sessions)
			d.sessions = append(d.sessions, ss)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}

	if columns(ctx, db, "session_pins")["session_id"] {
		rows, err := db.QueryContext(ctx, "SELECT session_id FROM session_pins ORDER BY pin_id DESC LIMIT ?", maxRows)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				d.pinned = append(d.pinned, id)
			}
		}
		rows.Close()
	}

	if pc := columns(ctx, db, "projects"); pc["project_path"] {
		pick := func(col string) string {
			if pc[col] {
				return col
			}
			return "NULL"
		}
		rows, err := db.QueryContext(ctx, "SELECT project_path, "+pick("custom_project_name")+", "+pick("isStarred")+", "+pick("isArchived")+" FROM projects LIMIT ?", maxRows)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var path string
			var name sql.NullString
			var star, arch sql.NullInt64
			if err := rows.Scan(&path, &name, &star, &arch); err != nil {
				rows.Close()
				return nil, err
			}
			if p := cleanPath(path); p != "" {
				d.projects = append(d.projects, srcProject{path: p, name: str(name), starred: star.Int64 != 0, archived: arch.Int64 != 0})
			}
		}
		rows.Close()
	}

	if mc := columns(ctx, db, "scheduled_messages"); mc["scheduled_for"] && mc["content"] {
		rows, err := db.QueryContext(ctx, "SELECT id, session_id, content, scheduled_for FROM scheduled_messages WHERE status = 'pending' LIMIT ?", maxRows)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id, sess, text, at sql.NullString
			if rows.Scan(&id, &sess, &text, &at) != nil {
				continue
			}
			if due, ok := parseTime(at.String); ok && id.String != "" {
				d.scheduled = append(d.scheduled, srcScheduled{id: id.String, session: sess.String, text: text.String, due: due})
			}
		}
		rows.Close()
	}

	if columns(ctx, db, "notification_channel_endpoints")["metadata_json"] {
		rows, err := db.QueryContext(ctx, "SELECT label, metadata_json FROM notification_channel_endpoints WHERE channel = 'webhook' LIMIT 100")
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var label, meta sql.NullString
			if rows.Scan(&label, &meta) != nil {
				continue
			}
			var m struct {
				URL string `json:"url"`
			}
			if json.Unmarshal([]byte(meta.String), &m) == nil && m.URL != "" {
				d.hooks = append(d.hooks, srcHook{label: str(label), url: strings.TrimSpace(m.URL)})
			}
		}
		rows.Close()
	}

	if columns(ctx, db, "user_preferences")["preference_key"] {
		rows, err := db.QueryContext(ctx, `SELECT preference_key, preference_value FROM user_preferences
			WHERE user_id = (SELECT MIN(user_id) FROM user_preferences) LIMIT 200`)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var k, v string
			if rows.Scan(&k, &v) == nil {
				d.prefs[k] = v
			}
		}
		rows.Close()
	}

	if columns(ctx, db, "api_keys")["api_key"] {
		_ = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM api_keys").Scan(&d.apiKeys)
	}
	if columns(ctx, db, "provider_models")["model_id"] {
		_ = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM provider_models").Scan(&d.models)
	}
	return d, nil
}

// parseTime reads SQLite's DATETIME text (UTC) and ISO times.
func parseTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999", "2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05Z07:00"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

var pluginName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// plugins are the names in ~/.claude-code-ui/plugins.json, shared by CodeCLI and CloudCLI.
func (s *Service) plugins() []string {
	if s.Home == "" {
		return nil
	}
	p := filepath.Join(s.Home, ".claude-code-ui", "plugins.json")
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > 1<<20 {
		return nil
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	var out []string
	for k := range m {
		if pluginName.MatchString(k) {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	if len(out) > maxNames {
		out = out[:maxNames]
	}
	return out
}

func (d *data) listOnly() []Listed {
	out := []Listed{}
	if d.apiKeys > 0 {
		out = append(out, Listed{ID: ListAPIKeys, Count: d.apiKeys, Reason: "notPortable"})
	}
	if len(d.listPlugins) > 0 {
		out = append(out, Listed{ID: ListPlugins, Count: len(d.listPlugins), Names: d.listPlugins, Reason: "reinstall"})
	}
	if d.models > 0 {
		out = append(out, Listed{ID: ListModels, Count: d.models, Reason: "noLibrary"})
	}
	return out
}

// ---- writing into GodCLI ----

type writer struct {
	tx   *sql.Tx
	ctx  context.Context
	user int64
	now  time.Time
}

func (w *writer) exec(q string, args ...any) error {
	_, err := w.tx.ExecContext(w.ctx, q, args...)
	return err
}

func (w *writer) changed(q string, args ...any) (int, error) {
	res, err := w.tx.ExecContext(w.ctx, q, args...)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

var providers = []string{"claude", "codex", "cursor", "opencode", "strata", "ollama", "api"}

// key is the GodCLI session of a source session, "" when GodCLI has no such agent.
func (s srcSession) ok() bool {
	return slices.Contains(providers, s.provider) && s.id != "" && len(s.id) <= maxIDChars && !strings.ContainsAny(s.id, "/\\\x00")
}

// cleanTitle keeps one line of at most 200 characters, as the catalog does.
func cleanTitle(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > maxTitle {
		s = strings.TrimSpace(string(r[:maxTitle]))
	}
	return s
}

func (w *writer) sessionRow(s srcSession) error {
	return w.exec("INSERT INTO session_prefs (provider, session_id) VALUES (?, ?) ON CONFLICT DO NOTHING", s.provider, s.id)
}

func (w *writer) projectRow(path string) error {
	return w.exec("INSERT INTO project_prefs (path) VALUES (?) ON CONFLICT DO NOTHING", path)
}

// titles: the names given to sessions and projects, where GodCLI has none.
func (w *writer) titles(d *data) (Count, error) {
	var c Count
	for _, s := range d.sessions {
		t := cleanTitle(s.title)
		if t == "" || !s.ok() {
			continue
		}
		c.Found++
		if err := w.sessionRow(s); err != nil {
			return c, err
		}
		n, err := w.changed("UPDATE session_prefs SET title = ? WHERE provider = ? AND session_id = ? AND title = ''", t, s.provider, s.id)
		if err != nil {
			return c, err
		}
		c.New += n
	}
	for _, p := range d.projects {
		t := cleanTitle(p.name)
		if t == "" {
			continue
		}
		c.Found++
		if err := w.projectRow(p.path); err != nil {
			return c, err
		}
		n, err := w.changed("UPDATE project_prefs SET name = ? WHERE path = ? AND name = ''", t, p.path)
		if err != nil {
			return c, err
		}
		c.New += n
	}
	return c, nil
}

// pins: pinned sessions (most recent pin on top) and starred projects.
func (w *writer) pins(d *data) (Count, error) {
	var c Count
	base := w.now.UnixMilli()
	for i, app := range d.pinned {
		idx, ok := d.byApp[app]
		if !ok || !d.sessions[idx].ok() {
			continue
		}
		s := d.sessions[idx]
		c.Found++
		if err := w.sessionRow(s); err != nil {
			return c, err
		}
		n, err := w.changed("UPDATE session_prefs SET pinned_at = ? WHERE provider = ? AND session_id = ? AND pinned_at IS NULL", base-int64(i), s.provider, s.id)
		if err != nil {
			return c, err
		}
		c.New += n
	}
	for _, p := range d.projects {
		if !p.starred {
			continue
		}
		c.Found++
		if err := w.projectRow(p.path); err != nil {
			return c, err
		}
		n, err := w.changed("UPDATE project_prefs SET pinned_at = ? WHERE path = ? AND pinned_at IS NULL", base, p.path)
		if err != nil {
			return c, err
		}
		c.New += n
	}
	return c, nil
}

// archived: archived sessions and projects.
func (w *writer) archived(d *data) (Count, error) {
	var c Count
	now := w.now.UnixMilli()
	for _, s := range d.sessions {
		if !s.archived || !s.ok() {
			continue
		}
		c.Found++
		if err := w.sessionRow(s); err != nil {
			return c, err
		}
		n, err := w.changed("UPDATE session_prefs SET archived_at = ? WHERE provider = ? AND session_id = ? AND archived_at IS NULL", now, s.provider, s.id)
		if err != nil {
			return c, err
		}
		c.New += n
	}
	for _, p := range d.projects {
		if !p.archived {
			continue
		}
		c.Found++
		if err := w.projectRow(p.path); err != nil {
			return c, err
		}
		n, err := w.changed("UPDATE project_prefs SET archived_at = ? WHERE path = ? AND archived_at IS NULL", now, p.path)
		if err != nil {
			return c, err
		}
		c.New += n
	}
	return c, nil
}

// added: projects of the source with no session, whose folder exists: added by hand.
func (w *writer) added(d *data) (Count, error) {
	var c Count
	for _, p := range d.projects {
		if d.used[strings.ToLower(p.path)] {
			continue
		}
		if fi, err := os.Stat(p.path); err != nil || !fi.IsDir() {
			continue
		}
		c.Found++
		var one int
		err := w.tx.QueryRowContext(w.ctx, "SELECT 1 FROM transcripts WHERE cwd = ? LIMIT 1", p.path).Scan(&one)
		if err == nil {
			continue // GodCLI already shows it, with its sessions
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return c, err
		}
		n, err := w.changed("INSERT INTO more_added_projects (path, added_at) VALUES (?, ?) ON CONFLICT DO NOTHING", p.path, w.now.UnixMilli())
		if err != nil {
			return c, err
		}
		c.New += n
	}
	return c, nil
}

func jsonString(raw string) string {
	var s string
	if json.Unmarshal([]byte(raw), &s) != nil {
		return ""
	}
	return strings.TrimSpace(s)
}

var (
	paletteMap = map[string]string{"avorio": "ivory", "grafite": "graphite", "salvia": "sage", "notte": "night"}
	uiFontMap  = map[string]string{"Inter": "inter", "IBM Plex Sans": "plex-sans", "Sistema": "system"}
	monoMap    = map[string]string{"JetBrains Mono": "jetbrains", "IBM Plex Mono": "plex-mono", "Cascadia Code": "cascadia", "Consolas": "consolas"}
	accentRe   = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
)

// appearancePatch turns CodeCLI's appearance (and CloudCLI's theme) into GodCLI's.
func appearancePatch(prefs map[string]string) map[string]any {
	patch := map[string]any{}
	switch t := jsonString(prefs["theme"]); t {
	case "light", "dark":
		patch["theme"] = t
	}
	var a struct {
		Palette string  `json:"palette"`
		Accent  *string `json:"accent"`
		Fonts   struct {
			UI struct {
				Family string  `json:"family"`
				Size   float64 `json:"size"`
			} `json:"ui"`
			Terminal struct {
				Family string `json:"family"`
			} `json:"terminal"`
		} `json:"fonts"`
	}
	if raw, ok := prefs["appearance"]; ok && json.Unmarshal([]byte(raw), &a) == nil {
		if p, ok := paletteMap[a.Palette]; ok {
			patch["palette"] = p
		}
		if a.Accent != nil && accentRe.MatchString(*a.Accent) {
			patch["accent"] = strings.ToLower(*a.Accent)
		}
		if f, ok := uiFontMap[a.Fonts.UI.Family]; ok {
			patch["uiFont"] = f
		}
		if f, ok := monoMap[a.Fonts.Terminal.Family]; ok {
			patch["monoFont"] = f
		}
		if sz := a.Fonts.UI.Size; sz >= 13 && sz <= 18 && sz == float64(int(sz)) {
			patch["textSize"] = sz
		}
	}
	return patch
}

// appearance: theme, palette, accent, fonts and text size.
func (w *writer) appearance(d *data) (Count, error) {
	patch := appearancePatch(d.prefs)
	c := Count{Found: len(patch)}
	if len(patch) == 0 {
		return c, nil
	}
	cur := settings.Default()
	var raw string
	err := w.tx.QueryRowContext(w.ctx, "SELECT data FROM user_settings WHERE user_id = ?", w.user).Scan(&raw)
	if err == nil {
		cur = settings.Parse([]byte(raw))
	} else if !errors.Is(err, sql.ErrNoRows) {
		return c, err
	}
	next := settings.Merge(cur, map[string]any{"appearance": patch})
	a, b := cur.Appearance, next.Appearance
	for _, diff := range []bool{a.Theme != b.Theme, a.Palette != b.Palette, a.Accent != b.Accent, a.UIFont != b.UIFont, a.MonoFont != b.MonoFont, a.TextSize != b.TextSize} {
		if diff {
			c.New++
		}
	}
	if c.New == 0 {
		return c, nil
	}
	out, _ := json.Marshal(next)
	return c, w.exec(`INSERT INTO user_settings (user_id, data, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(user_id) DO UPDATE SET data = excluded.data, updated_at = excluded.updated_at`, w.user, string(out), w.now.Unix())
}

var langs = []string{"it", "en", "fr", "es", "de"}

// language is kept by the browser in GodCLI: the interface sets it from the answer.
func language(d *data) (Count, string) {
	raw, ok := d.prefs["userLanguage"]
	if !ok {
		return Count{}, ""
	}
	l := strings.ToLower(jsonString(raw))
	if len(l) >= 2 {
		l = l[:2]
	}
	if !slices.Contains(langs, l) {
		return Count{Found: 1}, ""
	}
	return Count{Found: 1, New: 1}, l
}

func (w *writer) imported(cat, item string) (bool, error) {
	var one int
	err := w.tx.QueryRowContext(w.ctx, "SELECT 1 FROM importer_ledger WHERE category = ? AND item = ?", cat, item).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (w *writer) remember(cat, item string) error {
	return w.exec("INSERT INTO importer_ledger (category, item, imported_at) VALUES (?, ?, ?) ON CONFLICT DO NOTHING", cat, item, w.now.Unix())
}

// scheduledMessages: messages still to send, for Claude and Codex sessions, due within a year.
func (w *writer) scheduledMessages(d *data) (Count, error) {
	var c Count
	var pending int
	if err := w.tx.QueryRowContext(w.ctx, "SELECT COUNT(*) FROM extras_scheduled WHERE user_id = ? AND status = 'pending'", w.user).Scan(&pending); err != nil {
		return c, err
	}
	for _, m := range d.scheduled {
		if m.due.Before(w.now) || m.due.After(w.now.Add(extras.MaxAhead)) {
			continue
		}
		idx, ok := d.byApp[m.session]
		if !ok {
			continue
		}
		s := d.sessions[idx]
		text := strings.TrimSpace(m.text)
		if (s.provider != "claude" && s.provider != "codex") || !s.ok() || s.project == "" || text == "" || len(text) > extras.MaxText {
			continue
		}
		c.Found++
		done, err := w.imported(CatScheduled, m.id)
		if err != nil {
			return c, err
		}
		if done || pending >= extras.MaxScheduled {
			continue
		}
		if err := w.exec(`INSERT INTO extras_scheduled (user_id, provider, session_id, cwd, text, due_at, status, created_at)
			VALUES (?, ?, ?, ?, ?, ?, 'pending', ?)`, w.user, s.provider, s.id, s.project, text, m.due.UnixMilli(), w.now.UnixMilli()); err != nil {
			return c, err
		}
		if err := w.remember(CatScheduled, m.id); err != nil {
			return c, err
		}
		pending++
		c.New++
	}
	return c, nil
}

func newSecret() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return "whsec_" + hex.EncodeToString(b)
}

// webhooks: their address and name, turned off and with a new secret (GodCLI signs differently).
func (w *writer) webhooks(d *data) (Count, error) {
	var c Count
	var have int
	if err := w.tx.QueryRowContext(w.ctx, "SELECT COUNT(*) FROM extras_webhooks WHERE user_id = ?", w.user).Scan(&have); err != nil {
		return c, err
	}
	kinds, _ := json.Marshal(extras.WebhookKinds)
	for _, h := range d.hooks {
		u, err := extras.CheckURL(h.url)
		if err != nil {
			continue
		}
		c.Found++
		addr := u.String()
		done, err := w.imported(CatWebhooks, addr)
		if err != nil {
			return c, err
		}
		var one int
		err = w.tx.QueryRowContext(w.ctx, "SELECT 1 FROM extras_webhooks WHERE user_id = ? AND url = ?", w.user, addr).Scan(&one)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return c, err
		}
		if done || err == nil || have >= extras.MaxWebhooks {
			continue
		}
		name := cleanTitle(h.label)
		if r := []rune(name); len(r) > maxHookName {
			name = strings.TrimSpace(string(r[:maxHookName]))
		}
		if name == "" {
			name = "Webhook"
		}
		if err := w.exec(`INSERT INTO extras_webhooks (user_id, name, url, secret, kinds, active, created_at) VALUES (?, ?, ?, ?, ?, 0, ?)`,
			w.user, name, addr, newSecret(), string(kinds), w.now.Unix()); err != nil {
			return c, err
		}
		if err := w.remember(CatWebhooks, addr); err != nil {
			return c, err
		}
		have++
		c.New++
	}
	return c, nil
}

func short(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n || strings.ContainsAny(s, "\r\n\x00") {
		return ""
	}
	return s
}

// voice: the voice server of CodeCLI's .env, when GodCLI has none yet.
func (w *writer) voice(d *data) (Count, *VoiceInfo, error) {
	base := strings.TrimRight(strings.TrimSpace(d.env["VOICE_API_BASE_URL"]), "/")
	if base == "" {
		return Count{}, nil, nil
	}
	u, err := extras.CheckURL(base)
	if err != nil {
		return Count{}, nil, nil
	}
	key := short(d.env["VOICE_API_KEY"], maxVoiceKey)
	info := &VoiceInfo{Host: u.Host, HasKey: key != "", STTModel: short(d.env["VOICE_STT_MODEL"], maxVoiceText),
		TTSModel: short(d.env["VOICE_TTS_MODEL"], maxVoiceText), TTSVoice: short(d.env["VOICE_TTS_VOICE"], maxVoiceText)}
	c := Count{Found: 1}
	var cur string
	err = w.tx.QueryRowContext(w.ctx, "SELECT base_url FROM extras_voice WHERE user_id = ?", w.user).Scan(&cur)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return c, info, err
	}
	if cur != "" {
		return c, info, nil // GodCLI's own voice settings stay
	}
	clean := (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: strings.TrimRight(u.Path, "/")}).String()
	err = w.exec(`INSERT INTO extras_voice (user_id, base_url, api_key, stt_model, tts_enabled, tts_model, tts_voice, tts_format, set_remote, updated_at)
		VALUES (?, ?, ?, ?, 0, ?, ?, '', 0, ?)
		ON CONFLICT(user_id) DO UPDATE SET base_url = excluded.base_url, api_key = excluded.api_key, stt_model = excluded.stt_model,
			tts_model = excluded.tts_model, tts_voice = excluded.tts_voice, set_remote = 0, updated_at = excluded.updated_at`,
		w.user, clean, key, info.STTModel, info.TTSModel, info.TTSVoice, w.now.Unix())
	if err != nil {
		return c, info, err
	}
	c.New = 1
	return c, info, nil
}
