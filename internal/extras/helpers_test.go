package extras

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"sync"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/store"
	"github.com/giorgiomanieri/godcli/internal/transcript"
)

func TestMain(m *testing.M) {
	// The test binary doubles as a fake Claude or Codex CLI for the side questions.
	if mode := os.Getenv("GODCLI_FAKE_CLI"); mode != "" {
		fakeCLI(mode)
		return
	}
	os.Exit(m.Run())
}

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func addSession(t *testing.T, db *sql.DB, provider, id, cwd string) {
	t.Helper()
	_, err := db.Exec(`INSERT INTO transcripts (path, provider, session_id, cwd, title, first_ts, last_ts, model, subagent, mtime_ns, size)
		VALUES (?, ?, ?, ?, 'title', '2026-12-19T10:00:00Z', '2026-12-19T10:00:00Z', 'm', 0, 0, 0)`, cwd+"/"+id+".jsonl", provider, id, cwd)
	if err != nil {
		t.Fatal(err)
	}
}

type sent struct {
	chat.SendRequest
}

type fakeSender struct {
	mu       sync.Mutex
	sends    []sent
	fail     error
	terminal map[string]string
	newID    string
}

func (f *fakeSender) Send(_ context.Context, r chat.SendRequest) (string, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return "", "", f.fail
	}
	f.sends = append(f.sends, sent{r})
	id := r.SessionID
	if id == "" {
		id = f.newID
		if id == "" {
			id = "new-session"
		}
	}
	if f.terminal == nil {
		f.terminal = map[string]string{}
	}
	f.terminal[r.Provider+":"+id] = "t1"
	return id, "t1", nil
}

func (f *fakeSender) TerminalOf(provider, id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.terminal[provider+":"+id]
}

func (f *fakeSender) texts() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, s := range f.sends {
		out = append(out, s.Text)
	}
	return out
}

var errSend = errors.New("cannot send")

type fakeTranscripts struct{ msgs []transcript.Message }

func (f *fakeTranscripts) Path(_ context.Context, provider, id string) string { return "x/" + id }
func (f *fakeTranscripts) Tail(_, _, _ string, limit int) (transcript.Page, error) {
	m := f.msgs
	if len(m) > limit {
		m = m[len(m)-limit:]
	}
	return transcript.Page{Messages: m, Total: len(f.msgs)}, nil
}

func text(role, content string) transcript.Message {
	return transcript.Message{Kind: transcript.KindText, Role: role, Content: content}
}

func event(typ, provider, session, state string) []byte {
	return []byte(`{"type":"` + typ + `","provider":"` + provider + `","sessionId":"` + session + `","state":"` + state + `"}`)
}
