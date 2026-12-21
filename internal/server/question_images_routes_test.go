package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/auth"
	"github.com/giorgiomanieri/godcli/internal/store"
)

func TestQuestionImages(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	svc := auth.New(db)
	u, err := svc.Register(context.Background(), "owner", "a long password")
	if err != nil {
		t.Fatal(err)
	}
	tok, err := svc.OpenSession(context.Background(), u.ID, "test")
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	png := []byte("\x89PNG\r\n\x1a\nfake")
	inText := write("shown.png", png)
	inQuestion := write("asked.jpg", png)
	unnamed := write("secret.png", png)
	write("note.txt", []byte("text"))
	big := filepath.Join(dir, "big.png")
	if f, err := os.Create(big); err == nil {
		f.Truncate(maxQuestionImage + 1)
		f.Close()
	}
	folder := filepath.Join(dir, "folder.png")
	os.Mkdir(folder, 0o700)
	link := filepath.Join(dir, "link.png")
	hasLink := os.Symlink(filepath.Join(dir, "note.txt"), link) == nil

	// The transcript names one image in prose (with the other slash), the
	// large one, the folder and the link; the waiting question names another.
	transcript := filepath.Join(dir, "session.jsonl")
	lines := []string{
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Ecco ` + jsonEscape(filepath.ToSlash(inText)) + ` e ` + jsonEscape(big) + `"}]}}`,
		`not json`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"` + jsonEscape(folder) + ` ` + jsonEscape(link) + `"}]}}`,
	}
	os.WriteFile(transcript, []byte(strings.Join(lines, "\n")+"\n"), 0o600)

	q := &questionImages{
		transcript: func(_ context.Context, provider, sessionID string) string {
			if provider == "claude" && sessionID == "s1" {
				return transcript
			}
			return ""
		},
		pending: func(provider, sessionID string) []any {
			if sessionID != "s1" {
				return nil
			}
			return []any{map[string]any{"questions": []any{map[string]any{"question": "Va bene `" + inQuestion + "`?"}}}}
		},
	}
	mux := http.NewServeMux()
	a := &authRoutes{svc: svc}
	a.register(mux)
	q.auth = a
	q.register(mux)
	h := secure(sameOrigin(mux))

	query := func(session, path string) string {
		return "/api/question-images?" + url.Values{"provider": {"claude"}, "sessionId": {session}, "path": {path}}.Encode()
	}
	cases := []struct {
		name, path string
		cookie     bool
		status     int
		kind       string
	}{
		{name: "needs a session", path: query("s1", inText), status: http.StatusUnauthorized},
		{name: "path required", path: "/api/question-images?provider=claude&sessionId=s1", cookie: true, status: http.StatusBadRequest},
		{name: "not an image type", path: query("s1", filepath.Join(dir, "note.txt")), cookie: true, status: http.StatusBadRequest},
		{name: "svg is not served", path: query("s1", filepath.Join(dir, "a.svg")), cookie: true, status: http.StatusBadRequest},
		{name: "named in the transcript", path: query("s1", inText), cookie: true, status: http.StatusOK, kind: "image/png"},
		{name: "named by the waiting question", path: query("s1", inQuestion), cookie: true, status: http.StatusOK, kind: "image/jpeg"},
		{name: "a file the session never named", path: query("s1", unnamed), cookie: true, status: http.StatusNotFound},
		{name: "another session", path: query("s2", inText), cookie: true, status: http.StatusNotFound},
		{name: "relative path", path: query("s1", "shown.png"), cookie: true, status: http.StatusNotFound},
		{name: "network share", path: query("s1", `\\host\share\shown.png`), cookie: true, status: http.StatusNotFound},
		{name: "too large", path: query("s1", big), cookie: true, status: http.StatusNotFound},
		{name: "a folder", path: query("s1", folder), cookie: true, status: http.StatusNotFound},
		{name: "missing file", path: query("s1", filepath.Join(dir, "gone.png")), cookie: true, status: http.StatusNotFound},
	}
	if hasLink {
		cases = append(cases, struct {
			name, path string
			cookie     bool
			status     int
			kind       string
		}{name: "link to a text file", path: query("s1", link), cookie: true, status: http.StatusNotFound})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, c.path, nil)
			if c.cookie {
				req.AddCookie(&http.Cookie{Name: SessionCookie, Value: tok})
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != c.status {
				t.Fatalf("status %d, want %d: %s", rec.Code, c.status, strings.TrimSpace(rec.Body.String()))
			}
			if c.kind != "" {
				if got := rec.Header().Get("Content-Type"); got != c.kind {
					t.Errorf("content type %q, want %q", got, c.kind)
				}
				if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Body.String() != string(png) {
					t.Errorf("headers %v body %q", rec.Header(), rec.Body.String())
				}
			}
		})
	}
}

// jsonEscape writes s as the inside of a JSON string.
func jsonEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s)
}

func TestMentionsPath(t *testing.T) {
	cases := []struct {
		name, text, path string
		want             bool
	}{
		{"whole path", "see /a/b.png now", "/a/b.png", true},
		{"in backticks", "see `/a/b.png`?", "/a/b.png", true},
		{"tail of a longer path", "see /x/a/b.png", "/a/b.png", false},
		{"start of a longer name", "see /a/b.pngx", "/a/b.png", false},
		{"followed by a dot", "see /a/b.png.", "/a/b.png", true},
		{"later whole mention", "/x/a/b.png and /a/b.png", "/a/b.png", true},
		{"empty", "anything", "", false},
	}
	for _, c := range cases {
		if got := mentionsPath(c.text, c.path); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestSessionPrompt(t *testing.T) {
	// No valid session: only the image rule. A session: the queue rules first.
	if got := sessionPrompt(t.TempDir(), "", ""); got != QuestionImagesPrompt {
		t.Errorf("without a session: %q", got)
	}
	got := sessionPrompt(t.TempDir(), "0123456789abcdef", "")
	if !strings.HasPrefix(got, "# Work queue\n") || !strings.HasSuffix(got, "\n\n"+QuestionImagesPrompt) {
		t.Errorf("with a session: %q", got)
	}
	if !strings.Contains(got, "\n\n"+OpenSessionsPrompt) {
		t.Errorf("no word on opening other sessions: %q", got)
	}
	if got := sessionPrompt(t.TempDir(), "0123456789abcdef", "Prove"); !strings.Contains(got, `You are the session "Prove"`) {
		t.Errorf("named: %q", got)
	}
}
