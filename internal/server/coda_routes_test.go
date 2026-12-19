package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/coda"
)

func TestCodaPanelRoute(t *testing.T) {
	project := t.TempDir()
	empty := t.TempDir()
	dir := coda.Dir(project)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "s1.json"), []byte(`{"nome":"Front","compiti":[{"id":"c1","testo":"menu","stato":"inCorso"}],"attesa":["rivedi"]}`), 0o644)
	os.WriteFile(filepath.Join(dir, coda.ProjectFile), []byte(`{"utente":["scegli"]}`), 0o644)
	cr := &codaRoutes{
		projects: func(context.Context) ([]catalog.Project, error) {
			return []catalog.Project{{Path: project}, {Path: empty}, {Path: filepath.Join(project, "gone")}}, nil
		},
		sessionsOf: func(context.Context, string) ([]catalog.Session, error) {
			return []catalog.Session{{Provider: "claude", ID: "s1", Title: "Front end", Archived: true}}, nil
		},
		watcher: coda.NewWatcher(nil),
	}
	cases := []struct {
		name    string
		project string
		status  int
		entries int
		user    int
	}{
		{"a project with a queue", project, http.StatusOK, 1, 1},
		{"a project without one", empty, http.StatusOK, 0, 0},
		{"a folder GodCLI does not know", t.TempDir(), http.StatusNotFound, 0, 0},
		{"a known folder that no longer exists", filepath.Join(project, "gone"), http.StatusNotFound, 0, 0},
		{"its queue folder itself", dir, http.StatusNotFound, 0, 0},
		{"no project", "", http.StatusNotFound, 0, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			cr.get(rec, httptest.NewRequest("GET", "/api/coda?project="+url.QueryEscape(c.project), nil))
			if rec.Code != c.status {
				t.Fatalf("status %d, want %d: %s", rec.Code, c.status, rec.Body.String())
			}
			if c.status != http.StatusOK {
				return
			}
			var out codaPanel
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
			if len(out.Entries) != c.entries || len(out.User) != c.user || out.Later == nil {
				t.Fatalf("panel: %+v", out)
			}
			if c.entries > 0 {
				e := out.Entries[0]
				if e.Provider != "claude" || e.Title != "Front end" || !e.Archived || len(e.Tasks) != 1 || len(e.Waiting) != 1 {
					t.Fatalf("entry: %+v", e)
				}
			}
		})
	}
	// The projects read are watched (the unknown ones are not).
	if n := cr.watcher.Watching(); n != 2 {
		t.Fatalf("watching %d projects, want 2", n)
	}
}

type fakeCodaSender struct{ sent []chat.SendRequest }

func (f *fakeCodaSender) Send(_ context.Context, r chat.SendRequest) (string, string, error) {
	f.sent = append(f.sent, r)
	return r.SessionID, "", nil
}

func TestCodaTaskRoute(t *testing.T) {
	project := t.TempDir()
	dir := coda.Dir(project)
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "s1.json"), []byte(`{"compiti":[{"id":"c1","testo":"menu nuovo","stato":"inCorso"}]}`), 0o644)
	os.WriteFile(filepath.Join(dir, "s2.json"), []byte(`{"compiti":[{"id":"c1","testo":"x","stato":"inCorso"}]}`), 0o644)
	sender := &fakeCodaSender{}
	cr := &codaRoutes{
		projects: func(context.Context) ([]catalog.Project, error) { return []catalog.Project{{Path: project}}, nil },
		sessionsOf: func(context.Context, string) ([]catalog.Session, error) {
			return []catalog.Session{{Provider: "codex", ID: "s1"}}, nil
		},
		sender: sender,
	}
	pj, _ := json.Marshal(project)
	other, _ := json.Marshal(t.TempDir())
	cases := []struct {
		name   string
		body   string
		status int
		sent   string
	}{
		{"pause", `{"projectPath":` + string(pj) + `,"sessionId":"s1","taskId":"c1","action":"pause"}`, 200, "[GodCLI queue] pause task c1: «menu nuovo»"},
		{"resume", `{"projectPath":` + string(pj) + `,"sessionId":"s1","taskId":"c1","action":"resume"}`, 200, "[GodCLI queue] resume task c1: «menu nuovo»"},
		{"unknown project", `{"projectPath":` + string(other) + `,"sessionId":"s1","taskId":"c1","action":"pause"}`, 404, ""},
		{"unknown action", `{"projectPath":` + string(pj) + `,"sessionId":"s1","taskId":"c1","action":"stop"}`, 400, ""},
		{"a session the catalog does not know", `{"projectPath":` + string(pj) + `,"sessionId":"s2","taskId":"c1","action":"pause"}`, 404, ""},
		{"a task the file does not list", `{"projectPath":` + string(pj) + `,"sessionId":"s1","taskId":"c9","action":"pause"}`, 404, ""},
		{"a path as the session", `{"projectPath":` + string(pj) + `,"sessionId":"../s1","taskId":"c1","action":"pause"}`, 404, ""},
		{"an unknown field", `{"projectPath":` + string(pj) + `,"sessionId":"s1","taskId":"c1","action":"pause","x":1}`, 400, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sender.sent = nil
			req := httptest.NewRequest("POST", "/api/coda/task", strings.NewReader(c.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			cr.task(rec, req)
			if rec.Code != c.status {
				t.Fatalf("status %d, want %d: %s", rec.Code, c.status, rec.Body.String())
			}
			if c.sent == "" {
				if len(sender.sent) != 0 {
					t.Fatalf("sent %+v", sender.sent)
				}
				return
			}
			if len(sender.sent) != 1 || sender.sent[0].Text != c.sent || sender.sent[0].Provider != "codex" || sender.sent[0].Cwd != project {
				t.Fatalf("sent %+v", sender.sent)
			}
		})
	}
}
