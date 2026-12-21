package projshare

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/sidebar"
	"github.com/giorgiomanieri/godcli/internal/store"
)

// machine is one computer with GodCLI: its database, its Claude folder and its copy of the project.
type machine struct {
	svc     *Service
	cat     *catalog.Catalog
	side    *sidebar.Store
	claude  string
	project string
}

func newMachine(t *testing.T, name string) *machine {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	claude := t.TempDir()
	codex := t.TempDir()
	project := filepath.Join(t.TempDir(), "Dropbox", "shop")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	cat := catalog.New(db, catalog.Roots{ClaudeProjects: claude, CodexSessions: codex})
	side := sidebar.New(db)
	svc := &Service{DB: db, Cat: cat, Side: side, Machine: name,
		ClaudeProjects: func(context.Context) string { return claude },
		CodexSessions:  func(context.Context) string { return codex }}
	return &machine{svc: svc, cat: cat, side: side, claude: claude, project: project}
}

func line(id, cwd, uuid, parent, text string) string {
	p := "null"
	if parent != "" {
		p = `"` + parent + `"`
	}
	cwdJSON, _ := json.Marshal(cwd)
	file, _ := json.Marshal(filepath.Join(cwd, "main.go"))
	return `{"parentUuid":` + p + `,"isSidechain":false,"type":"user","message":{"role":"user","content":"` + text + ` ` + strings.Trim(string(file), `"`) + `"},"uuid":"` + uuid + `","timestamp":"2026-12-21T10:00:00Z","cwd":` + string(cwdJSON) + `,"sessionId":"` + id + `"}` + "\n"
}

// newSession writes a Claude transcript for m's project and indexes it.
func (m *machine) newSession(t *testing.T, id, text string) string {
	t.Helper()
	dir := filepath.Join(m.claude, nonAlnum.ReplaceAllString(m.project, "-"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, id+".jsonl")
	if err := os.WriteFile(p, []byte(line(id, m.project, "u1", "", text)), 0o600); err != nil {
		t.Fatal(err)
	}
	m.scan(t)
	return p
}

func (m *machine) scan(t *testing.T) {
	t.Helper()
	if _, err := m.cat.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func (m *machine) appendTo(t *testing.T, id, uuid, parent, text string) {
	t.Helper()
	p := m.path(t, id)
	f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(line(id, m.project, uuid, parent, text)); err != nil {
		t.Fatal(err)
	}
	f.Close()
	m.scan(t)
}

func (m *machine) path(t *testing.T, id string) string {
	t.Helper()
	list, err := m.cat.ProjectTranscripts(context.Background(), m.project)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range list {
		if x.ID == id {
			return x.Path
		}
	}
	return ""
}

func (m *machine) sync(t *testing.T) Report {
	t.Helper()
	r, err := m.svc.SyncProject(context.Background(), m.project)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Errors) > 0 {
		t.Fatalf("sync errors: %v", r.Errors)
	}
	return r
}

// cloud copies the shared folder from one computer's project to the other's, as Dropbox would.
func cloud(t *testing.T, from, to *machine) {
	t.Helper()
	src, dst := sharedDir(from.project), sharedDir(to.project)
	err := filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if old, err := os.ReadFile(filepath.Join(dst, rel)); err == nil && bytes.Equal(old, b) {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dst, rel)), 0o755); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

const (
	idA = "11111111-1111-4111-8111-111111111111"
	idP = "22222222-2222-4222-8222-222222222222"
)

func TestTwoComputersShareAProject(t *testing.T) {
	ctx := context.Background()
	a, b := newMachine(t, "pc-a"), newMachine(t, "pc-b")

	// On A: two sessions, one renamed, favourite and nested under the other.
	a.newSession(t, idP, "parent")
	a.newSession(t, idA, "hello")
	title := "Checkout"
	pinned := true
	if _, err := a.cat.SetSession(ctx, "claude", idA, catalog.SessionPatch{Title: &title, Pinned: &pinned}); err != nil {
		t.Fatal(err)
	}
	if err := a.side.SetParent(ctx, sidebar.Ref{Provider: "claude", ID: idA}, sidebar.Ref{Provider: "claude", ID: idP}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.svc.SetEnabled(ctx, a.project, true); err != nil {
		t.Fatal(err)
	}
	if st := a.svc.Status(ctx, a.project); !st.Enabled || st.Count != 2 {
		t.Fatalf("status after enabling: %+v", st)
	}
	if b, _ := os.ReadFile(filepath.Join(sharedDir(a.project), ".gitignore")); string(b) != "*\n" {
		t.Fatalf(".gitignore %q", b)
	}

	// B gets the folder from the cloud: sharing is on by itself, both sessions come with their choices.
	cloud(t, a, b)
	if !b.svc.Enabled(ctx, b.project) {
		t.Fatal("a folder with shared sessions should share on B too")
	}
	if r := b.sync(t); r.Imported != 2 {
		t.Fatalf("B imported %d", r.Imported)
	}
	p := b.path(t, idA)
	if p == "" || !strings.HasPrefix(p, b.claude) {
		t.Fatalf("B transcript at %q", p)
	}
	data, _ := os.ReadFile(p)
	if bytes.Contains(data, []byte(jsonInner(a.project))) || !bytes.Contains(data, []byte(jsonInner(b.project))) {
		t.Fatalf("paths not moved to B's folder: %s", data)
	}
	if !bytes.Contains(data, []byte(jsonInner(filepath.Join(b.project, "main.go")))) {
		t.Fatalf("file paths not moved: %s", data)
	}
	sessions, _ := b.cat.Sessions(ctx, b.project, 10)
	var got *catalog.Session
	for i := range sessions {
		if sessions[i].ID == idA {
			got = &sessions[i]
		}
	}
	if got == nil || got.Title != "Checkout" || !got.Pinned {
		t.Fatalf("B session: %+v", got)
	}
	nests, _ := b.side.Nests(ctx)
	if len(nests) != 1 || nests[0].ID != idA || nests[0].Parent.ID != idP {
		t.Fatalf("B nests: %+v", nests)
	}
	// Nothing changed: a second round does nothing.
	if r := b.sync(t); r.Imported+r.Exported+r.Conflicts != 0 {
		t.Fatalf("idle round: %+v", r)
	}

	// B goes on with the session; A gets the new message with its own paths.
	b.appendTo(t, idA, "u2", "u1", "from-b")
	if r := b.sync(t); r.Exported != 1 {
		t.Fatalf("B exported %d", r.Exported)
	}
	cloud(t, b, a)
	if r := a.sync(t); r.Imported != 1 {
		t.Fatalf("A imported %d", r.Imported)
	}
	data, _ = os.ReadFile(a.path(t, idA))
	if !bytes.Contains(data, []byte("from-b")) || bytes.Contains(data, []byte(jsonInner(b.project))) {
		t.Fatalf("A transcript: %s", data)
	}

	// A renames it; B takes the new name.
	title = "Checkout v2"
	if _, err := a.cat.SetSession(ctx, "claude", idA, catalog.SessionPatch{Title: &title}); err != nil {
		t.Fatal(err)
	}
	a.sync(t)
	cloud(t, a, b)
	b.sync(t)
	sessions, _ = b.cat.Sessions(ctx, b.project, 10)
	for _, s := range sessions {
		if s.ID == idA && s.Title != "Checkout v2" {
			t.Fatalf("B title %q", s.Title)
		}
	}
}

func TestBothComputersContinueTheSameSession(t *testing.T) {
	ctx := context.Background()
	a, b := newMachine(t, "pc-a"), newMachine(t, "pc-b")
	a.newSession(t, idA, "hello")
	if _, err := a.svc.SetEnabled(ctx, a.project, true); err != nil {
		t.Fatal(err)
	}
	cloud(t, a, b)
	b.sync(t)

	// Both go on before the cloud brings the other's turn.
	a.appendTo(t, idA, "u2", "u1", "only-on-a")
	b.appendTo(t, idA, "u3", "u1", "only-on-b")
	a.sync(t)
	cloud(t, a, b)
	if r := b.sync(t); r.Conflicts != 1 {
		t.Fatalf("B conflicts %d", r.Conflicts)
	}
	b.scan(t)
	b.sync(t) // the copy of A's version goes to the shared folder
	cloud(t, b, a)
	a.sync(t)

	// Each computer now has both continuations: B's in the session, A's in a session of its own.
	for _, m := range []*machine{a, b} {
		list, _ := m.cat.ProjectTranscripts(ctx, m.project)
		var all []byte
		for _, x := range list {
			d, _ := os.ReadFile(x.Path)
			all = append(all, d...)
		}
		if len(list) != 2 || !bytes.Contains(all, []byte("only-on-a")) || !bytes.Contains(all, []byte("only-on-b")) {
			t.Fatalf("%s: %d sessions, both texts kept: %v/%v", m.svc.Machine, len(list), bytes.Contains(all, []byte("only-on-a")), bytes.Contains(all, []byte("only-on-b")))
		}
	}
}

func TestHalfSyncedCopyWaits(t *testing.T) {
	ctx := context.Background()
	a, b := newMachine(t, "pc-a"), newMachine(t, "pc-b")
	a.newSession(t, idA, "hello")
	if _, err := a.svc.SetEnabled(ctx, a.project, true); err != nil {
		t.Fatal(err)
	}
	cloud(t, a, b)
	// The cloud has the manifest but only part of the transcript.
	tr := filepath.Join(sharedDir(b.project), "claude", idA+".jsonl")
	d, _ := os.ReadFile(tr)
	_ = os.WriteFile(tr, d[:len(d)/2], 0o644)
	if r := b.sync(t); r.Imported != 0 || r.Waiting != 1 {
		t.Fatalf("half copy: %+v", r)
	}
	cloud(t, a, b)
	if r := b.sync(t); r.Imported != 1 {
		t.Fatalf("whole copy: %+v", r)
	}
}

func TestSwitchedOffProjectIsLeftAlone(t *testing.T) {
	ctx := context.Background()
	a := newMachine(t, "pc-a")
	a.newSession(t, idA, "hello")
	if a.svc.Enabled(ctx, a.project) {
		t.Fatal("sharing should start off")
	}
	if _, err := a.svc.SetEnabled(ctx, a.project, true); err != nil {
		t.Fatal(err)
	}
	if _, err := a.svc.SetEnabled(ctx, a.project, false); err != nil {
		t.Fatal(err)
	}
	if a.svc.Enabled(ctx, a.project) {
		t.Fatal("off, although the folder is there")
	}
}

func TestCloudRootSharesItsProjects(t *testing.T) {
	ctx := context.Background()
	a := newMachine(t, "pc-a")
	if a.svc.Enabled(ctx, a.project) {
		t.Fatal("off before choosing a cloud folder")
	}
	if err := a.svc.SetCloudRoot(ctx, filepath.Dir(filepath.Dir(a.project))); err != nil {
		t.Fatal(err)
	}
	if !a.svc.Enabled(ctx, a.project) {
		t.Fatal("a project in the cloud folder shares by itself")
	}
	if _, err := a.svc.SetEnabled(ctx, a.project, false); err != nil {
		t.Fatal(err)
	}
	if a.svc.Enabled(ctx, a.project) {
		t.Fatal("turned off by hand wins")
	}
	if err := a.svc.SetCloudRoot(ctx, "relative"); err == nil {
		t.Fatal("relative cloud folder accepted")
	}
}

func TestShareAll(t *testing.T) {
	ctx := context.Background()
	a := newMachine(t, "pc-a")
	if err := a.svc.SetShareAll(ctx, true); err != nil {
		t.Fatal(err)
	}
	if !a.svc.Enabled(ctx, a.project) {
		t.Fatal("share all: the project should share")
	}
	if _, err := a.svc.SetEnabled(ctx, a.project, false); err != nil {
		t.Fatal(err)
	}
	if a.svc.Enabled(ctx, a.project) {
		t.Fatal("turned off by hand wins over share all")
	}
	if err := a.svc.SetShareAll(ctx, false); err != nil || a.svc.ShareAll(ctx) {
		t.Fatal("share all not turned off")
	}
}

func TestReplacePath(t *testing.T) {
	from, to := `C:\Users\a\Dropbox\shop`, `D:\Cloud\shop`
	in := `{"cwd":"C:\\Users\\a\\Dropbox\\shop","f":"C:\\Users\\a\\Dropbox\\shop\\x.go","g":"C:/Users/a/Dropbox/shop/y","h":"C:\\Users\\a\\Dropbox\\shop2"}`
	want := `{"cwd":"D:\\Cloud\\shop","f":"D:\\Cloud\\shop\\x.go","g":"D:/Cloud/shop/y","h":"C:\\Users\\a\\Dropbox\\shop2"}`
	if got := string(replacePath([]byte(in), from, to)); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if got := string(replacePath([]byte(`"/a/b"`), "/a", "/a/b")); got != `"/a/b/b"` {
		t.Fatalf("nested: %s", got)
	}
}
