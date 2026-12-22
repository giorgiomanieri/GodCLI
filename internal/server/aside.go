package server

import (
	"context"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/sidebar"
	"github.com/giorgiomanieri/godcli/internal/transcript"
)

// aside takes the Codex sessions a session started from its shell out of the lists when their work
// is done, and brings them back when it goes on.
type aside struct {
	mu    sync.Mutex
	store *sidebar.Store
	cat   *catalog.Catalog
	// open reports a session with a terminal in GodCLI: the person is using it, so it stays.
	open func(provider, id string) bool
	// changed tells the interface to read the lists again.
	changed func()
}

func (a *aside) sweep(ctx context.Context) {
	a.mu.Lock()
	defer a.mu.Unlock()
	list, err := a.store.AutoNested(ctx)
	if err != nil {
		return
	}
	moved := false
	for _, s := range list {
		if s.Provider != string(transcript.ProviderCodex) {
			continue
		}
		working, ok := a.cat.CodexWorking(ctx, s.ID)
		if !ok {
			continue
		}
		done := !working && !(a.open != nil && a.open(s.Provider, s.ID))
		if done != s.Archived && a.store.SetAside(ctx, s.Ref, done) == nil {
			moved = true
		}
	}
	if moved && a.changed != nil {
		a.changed()
	}
}

func (a *aside) run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		a.sweep(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
