package server

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/chromeext"
)

func TestPanelChatsAreArchivedWithTheirWindow(t *testing.T) {
	p, _ := newPanel(t)
	archived := func() []string {
		a, err := p.cat.Archived(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, s := range a.Sessions {
			ids = append(ids, s.ID)
		}
		return ids
	}
	p.chats.add("claude", panelLoose, 7)
	p.chats.windows([]int{7, 8})
	if len(archived()) != 0 {
		t.Fatal("archived while its window is open")
	}
	// It is remembered across a restart of GodCLI, and a session of no panel is left alone.
	p.chats = newPanelChats(p.chat, p.cat, p.dataDir)
	p.chats.windows([]int{8})
	if ids := archived(); !slices.Equal(ids, []string{panelLoose}) {
		t.Fatalf("archived: %v", ids)
	}
	// Chrome closed: the extension leaves and does not come back.
	no := false
	if _, err := p.cat.SetSession(context.Background(), "claude", panelLoose, catalog.SessionPatch{Archived: &no}); err != nil {
		t.Fatal(err)
	}
	p.chats.add("claude", panelLoose, 7)
	p.chats.gone(time.Hour)
	p.chats.windows([]int{7})
	if p.chats.away != nil || len(archived()) != 0 {
		t.Fatal("a returning extension did not cancel")
	}
	p.chats.gone(time.Millisecond)
	for i := 0; i < 200 && len(archived()) == 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if len(archived()) != 1 {
		t.Fatal("not archived after Chrome closed")
	}
}

func TestAPastPanelChatIsListedAndTakenBack(t *testing.T) {
	p, srv := newPanel(t)
	c, err := dialPanel(t, srv, chromeext.Token(p.dataDir))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	inTrash := func(id string) bool {
		s, err := p.cat.Session(ctx, "claude", id)
		if err != nil {
			t.Fatal(err)
		}
		return s.Archived
	}
	p.chats.add("claude", panelLoose, 7)
	p.chats.windows([]int{8})
	if !inTrash(panelLoose) {
		t.Fatal("not archived with its window")
	}
	// The chats of closed windows are listed, a project's sessions are not.
	if out, e := c.call("past", "{}"); e != "" || !strings.Contains(out, panelLoose) || !strings.Contains(out, "libera") || strings.Contains(out, panelSID) {
		t.Fatalf("past: %s %s", out, e)
	}
	if inTrash(panelLoose) != true {
		t.Fatal("listing took it back")
	}
	if out, e := c.call("open", `{"provider":"claude","sessionId":"`+panelLoose+`","window":8}`); e != "" || !strings.Contains(out, "libera") {
		t.Fatalf("open: %s %s", out, e)
	}
	if inTrash(panelLoose) {
		t.Fatal("still in the trash: it would be deleted")
	}
	// It follows its new window; a project's session shown in a panel does not.
	c.call("open", `{"provider":"claude","sessionId":"`+panelSID+`","window":8}`)
	p.chats.windows([]int{8})
	if inTrash(panelLoose) {
		t.Fatal("archived while its new window is open")
	}
	p.chats.windows([]int{9})
	if !inTrash(panelLoose) || inTrash(panelSID) {
		t.Fatalf("trash: chat %v, project's session %v", inTrash(panelLoose), inTrash(panelSID))
	}
}
