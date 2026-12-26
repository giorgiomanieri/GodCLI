package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/coda"
	"github.com/giorgiomanieri/godcli/internal/transcript"
)

func TestCodaPanelFillsWhatGodCLISees(t *testing.T) {
	project := t.TempDir()
	dir := coda.Dir(project)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "s1.json"), []byte(`{"compiti":[{"id":"c1","testo":"vecchio","stato":"inCorso"},{"id":"c2","testo":"dopo","stato":"inCoda"}]}`), 0o644)
	os.MkdirAll(coda.TurnDir(project), 0o755)
	os.WriteFile(filepath.Join(coda.TurnDir(project), "s1.json"), []byte(`{"titolo":"menu nuovo","passi":[]}`), 0o644)
	cr := &codaRoutes{
		projects:   func(context.Context) ([]catalog.Project, error) { return []catalog.Project{{Path: project}}, nil },
		sessionsOf: func(context.Context, string) ([]catalog.Session, error) { return nil, nil },
		watcher:    coda.NewWatcher(nil),
		live: func() []chat.SessionActivity {
			return []chat.SessionActivity{
				{Provider: "claude", SessionID: "s1", Cwd: project, State: "working", Sent: []string{"sistema il menu", "poi i test"}},
				{Provider: "codex", SessionID: "s2", Cwd: project, State: "waiting", Asks: []string{"shell"}},
				{Provider: "codex", SessionID: "idle", Cwd: project, State: "idle"},
				{Provider: "codex", SessionID: "elsewhere", Cwd: t.TempDir(), State: "working"},
			}
		},
		messages: func(context.Context, string, string) []transcript.Message {
			return []transcript.Message{
				{Role: "user", Content: "sistema il menu"},
				{ToolName: "TodoWrite", ToolInput: json.RawMessage(`"{\"todos\":[{\"content\":\"leggo il codice\",\"status\":\"in_progress\"}]}"`)},
			}
		},
	}
	rec := httptest.NewRecorder()
	cr.get(rec, httptest.NewRequest("GET", "/api/coda?project="+url.QueryEscape(project), nil))
	var out codaPanel
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Entries) != 2 {
		t.Fatalf("entries: %+v", out.Entries)
	}
	got := out.Entries[0].Tasks
	want := []coda.Task{
		{Text: "menu nuovo — leggo il codice", State: coda.Running},
		{Text: "poi i test", State: coda.Queued},
		{ID: "c2", Text: "dopo", State: coda.Queued},
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("tasks: %+v", got)
	}
	if e := out.Entries[1]; e.Provider != "codex" || len(e.Asks) != 1 || len(e.Tasks) == 0 {
		t.Fatalf("codex: %+v", e)
	}
}
