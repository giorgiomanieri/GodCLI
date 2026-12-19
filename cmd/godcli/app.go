package main

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/desktop"
	"github.com/giorgiomanieri/godcli/internal/notify"
	"github.com/giorgiomanieri/godcli/internal/settings"
	"github.com/giorgiomanieri/godcli/internal/update"
)

// desktopApp is GodCLI's window, with its tray icon on Windows.
type desktopApp struct {
	url       string        // the window's first page
	launchURL func() string // a fresh signed-in address, for the browser
	hidden    bool          // start in the tray
	dataDir   string
	ctx       context.Context
	settings  *settings.Store
	desk      *desktop.Service
	updater   *update.Service
	bus       *chat.Bus
	done      chan struct{} // closed when the window has gone

	mu   sync.Mutex
	note notify.Note // the notification on screen: a click opens its session
}

func (a *desktopApp) prefs() settings.Settings { return a.settings.Owner(context.Background()) }

func (a *desktopApp) closeToTray() bool { return a.prefs().Desktop.CloseToTray }

// hiddenNotice says, the first time only, that GodCLI is still in the tray.
func (a *desktopApp) hiddenNotice() {
	mark := filepath.Join(a.dataDir, "tray-notice")
	if _, err := os.Stat(mark); err == nil {
		return
	}
	_ = os.WriteFile(mark, []byte(time.Now().UTC().Format(time.RFC3339)), 0o600)
	a.balloon("GodCLI è ancora aperto", "Lo trovi nell'area di notifica, vicino all'orologio. Per chiuderlo scegli Esci dal menu dell'icona.")
}

// setNote remembers the notification a click would open (none for the others).
func (a *desktopApp) setNote(n notify.Note) {
	a.mu.Lock()
	a.note = n
	a.mu.Unlock()
}

// notificationClicked opens the session of the notification on the window's page.
func (a *desktopApp) notificationClicked() {
	a.mu.Lock()
	n := a.note
	a.mu.Unlock()
	if n.SessionID == "" {
		return
	}
	a.bus.ToLocal(chat.Event{"type": "open_session", "provider": n.Provider, "sessionId": n.SessionID})
}

func (a *desktopApp) toggleStartWithWindows() {
	on := !a.desk.StartWithWindows()
	if err := a.desk.SetStartWithWindows(on); err != nil {
		slog.Warn("start with Windows not changed", "error", err)
		return
	}
	_, _ = a.settings.UpdateOwner(context.Background(), map[string]any{"desktop": map[string]any{"startWithWindows": on}})
}

// checkForUpdates is the tray's "Check for updates": it says how it went.
func (a *desktopApp) checkForUpdates() {
	ctx, cancel := context.WithTimeout(a.ctx, 10*time.Minute)
	defer cancel()
	st := a.updater.Check(ctx)
	switch {
	case !st.Enabled:
		a.balloon("Aggiornamenti", "Questa versione di sviluppo non si aggiorna da sola.")
	case st.State == "ready":
		a.balloon("Aggiornamento pronto", "GodCLI "+st.Latest+" si installa al prossimo avvio, o subito dall'interfaccia.")
	case st.State == "error":
		a.balloon("Aggiornamento non riuscito", st.Error)
	default:
		a.balloon("GodCLI è aggiornato", "Versione "+st.Current+".")
	}
}

// openBrowser opens a web address in the computer's browser.
func openBrowser(u string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	case "darwin":
		cmd = exec.Command("open", u)
	default:
		cmd = exec.Command("xdg-open", u)
	}
	if err := cmd.Start(); err != nil {
		slog.Warn("browser not opened", "error", err)
		return
	}
	go cmd.Wait()
}
