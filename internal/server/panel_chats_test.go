package server

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/giorgiomanieri/godcli/internal/catalog"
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
