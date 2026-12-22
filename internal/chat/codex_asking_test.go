package chat

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/giorgiomanieri/godcli/internal/screen"
	"github.com/giorgiomanieri/godcli/internal/terminals"
)

// Typed into an approval request a message would be lost, and its Enter could approve it.
func TestCodexMessageWaitsForTheApproval(t *testing.T) {
	terms := terminals.NewManager()
	term, err := terms.Start(terminals.Request{Kind: terminals.Shell, Dir: os.TempDir(), Cols: 200, Rows: 30})
	if err != nil {
		t.Skip("no shell:", err)
	}
	defer terms.CloseAll()
	s := New(Config{Terminals: terms})
	k := key{"codex", "01a29d98-cac6-7562-af14-515e8fe2eb14"}
	s.running[k] = &live{terminalID: term.ID, ready: true, asking: true}
	s.byTerminal[term.ID] = k
	client, leave := s.Bus.Connect()
	defer leave()
	s.running[k].asking = false
	s.setAsking(term.ID, true)
	told := false
	for len(client.Out) > 0 {
		told = told || strings.Contains(string(<-client.Out), `"type":"attention"`)
	}
	if !told {
		t.Error("the approval was not announced")
	}
	// A chat opened after the question was asked is told of it too.
	s.askPrompt(term, k, os.TempDir(), &screen.Prompt{Title: "Run it?", Options: []screen.Option{{Label: "Yes"}, {Label: "No"}}})
	for len(client.Out) > 0 {
		<-client.Out
	}
	s.ShowQuestion(client, k.provider, k.session)
	if len(client.Out) != 1 || !strings.Contains(string(<-client.Out), "Run it?") {
		t.Error("the open question was not sent to a client that looks later")
	}
	if _, _, err := s.deliver(t.Context(), SendRequest{Provider: "codex", SessionID: k.session}, "ciao"); err != nil {
		t.Fatal(err)
	}
	if got := s.running[k].queue; len(got) != 1 || got[0] != "ciao" {
		t.Errorf("queue = %q, want the message held", got)
	}
	s.setAsking(term.ID, false)
	for range 100 {
		s.mu.Lock()
		left := len(s.running[k].queue)
		s.mu.Unlock()
		if left == 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Error("the held message was not typed after the answer")
}
