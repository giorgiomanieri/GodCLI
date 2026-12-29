package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/coda"
	"github.com/giorgiomanieri/godcli/internal/transcript"
)

func TestDeliveredMessagesLeaveTheQueue(t *testing.T) {
	sent := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	a := chat.SessionActivity{Provider: "claude", SessionID: "s1", State: "working",
		Sent: []string{"usa i subagenti", "<pasted_content> nota", "poi i test"}, SentAt: []time.Time{sent, sent.Add(2 * time.Hour), sent.Add(2 * time.Hour)}}
	// The turn went on so long that the delivered message is no longer in the page read.
	got := liveTasks(t.TempDir(), a, []transcript.Message{
		{Role: "assistant", Timestamp: "2026-01-01T11:00:00.000Z"},
		{Role: "user", Content: "<pasted_content> nota"},
	})
	if len(got) != 1 || got[0].Text != "poi i test" {
		t.Fatalf("tasks: %+v", got)
	}
}

// A message of another session has a header when sent, and none in the note its chat shows.
func TestDeliveredSessionMessagesLeaveTheQueue(t *testing.T) {
	const header = "[Message from another GodCLI session (codex c1), not typed by the user]\n"
	a := chat.SessionActivity{Provider: "claude", SessionID: "s1", State: "working", Sent: []string{header + "arrivato", header + "in attesa"}}
	got := liveTasks(t.TempDir(), a, []transcript.Message{{Kind: transcript.KindTaskNotification, Status: "agent", Role: "user", Content: "arrivato"}})
	if len(got) != 1 || got[0].Text != "in attesa" {
		t.Fatalf("tasks: %+v", got)
	}
}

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
