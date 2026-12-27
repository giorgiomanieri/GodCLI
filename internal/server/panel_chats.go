package server

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/chat"
)

// panelGone is how long the extension may stay away before Chrome counts as closed: it comes
// back within half a minute after an update of its own, or a worker Chrome stopped.
const panelGone = 90 * time.Second

// panelChats remembers which chats the side panel started, and in which window of Chrome. When
// that window closes, its chats are stopped and archived.
type panelChats struct {
	chat *chat.Service
	cat  *catalog.Catalog
	path string

	mu    sync.Mutex
	chats map[string]int // "provider id" → window
	away  *time.Timer
}

func newPanelChats(c *chat.Service, cat *catalog.Catalog, dataDir string) *panelChats {
	pc := &panelChats{chat: c, cat: cat, path: filepath.Join(dataDir, "panel_chats.json"), chats: map[string]int{}}
	if data, err := os.ReadFile(pc.path); err == nil {
		if json.Unmarshal(data, &pc.chats) != nil || pc.chats == nil {
			pc.chats = map[string]int{}
		}
	}
	return pc
}

func (pc *panelChats) save() {
	data, _ := json.Marshal(pc.chats)
	if err := os.WriteFile(pc.path, data, 0o600); err != nil {
		log.Printf("panel chats: %v", err)
	}
}

// add records a chat the panel started in window.
func (pc *panelChats) add(provider, id string, window int) {
	if id == "" || window == 0 {
		return
	}
	pc.mu.Lock()
	defer pc.mu.Unlock()
	pc.chats[provider+" "+id] = window
	pc.save()
}

// adopt gives window a chat shown in its panel: a past one leaves the trash, where it would be
// deleted for good, and goes back there when this window closes. Only the panel's own chats: a
// session of a project is never stopped because a window closed.
func (pc *panelChats) adopt(ctx context.Context, provider, id string, window int) {
	s, err := pc.cat.Session(ctx, provider, id)
	if err != nil || window == 0 || pc.cat.Loose == "" || !strings.EqualFold(filepath.Clean(s.Cwd), filepath.Clean(pc.cat.Loose)) {
		return
	}
	pc.add(provider, id, window)
	if !s.Archived {
		return
	}
	archived := false
	if _, err := pc.cat.SetSession(ctx, provider, id, catalog.SessionPatch{Archived: &archived}); err != nil {
		log.Printf("panel chats: %s %s not taken back: %v", provider, id, err)
		return
	}
	if pc.chat != nil {
		pc.chat.Bus.Broadcast(chat.Event{"type": "catalog_changed"})
	}
}

// follow records the id a chat of the panel goes on under (after /clear, or on another account).
func (pc *panelChats) follow(provider, previous, id string) {
	pc.mu.Lock()
	defer pc.mu.Unlock()
	if window, ok := pc.chats[provider+" "+previous]; ok && id != "" {
		pc.chats[provider+" "+id] = window
		pc.save()
	}
}

// windows is what the extension says is open: the chats of any other window are over.
func (pc *panelChats) windows(open []int) {
	pc.mu.Lock()
	if pc.away != nil {
		pc.away.Stop()
		pc.away = nil
	}
	pc.mu.Unlock()
	pc.close(func(window int) bool { return !slices.Contains(open, window) })
}

// gone is the extension's connection lost: unless it comes back, Chrome was closed.
func (pc *panelChats) gone(after time.Duration) {
	pc.mu.Lock()
	defer pc.mu.Unlock()
	if pc.away != nil {
		pc.away.Stop()
	}
	pc.away = time.AfterFunc(after, func() { pc.close(func(int) bool { return true }) })
}

// close stops and archives the chats of the windows that over picks.
func (pc *panelChats) close(over func(window int) bool) {
	pc.mu.Lock()
	defer pc.mu.Unlock()
	ctx, archived, done := context.Background(), true, false
	for key, window := range pc.chats {
		if !over(window) {
			continue
		}
		provider, id, _ := strings.Cut(key, " ")
		if pc.chat != nil {
			pc.chat.End(provider, id)
		}
		// A chat with no transcript yet is kept, and tried again the next time.
		if _, err := pc.cat.SetSession(ctx, provider, id, catalog.SessionPatch{Archived: &archived}); err != nil {
			log.Printf("panel chats: %s not archived: %v", key, err)
			continue
		}
		delete(pc.chats, key)
		done = true
	}
	if !done {
		return
	}
	pc.save()
	if pc.chat != nil {
		pc.chat.Bus.Broadcast(chat.Event{"type": "catalog_changed"})
	}
}
