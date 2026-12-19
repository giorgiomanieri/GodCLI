//go:build !windows

package main

import (
	"log/slog"
	"time"

	"github.com/giorgiomanieri/godcli/internal/notify"
)

// run has no native window outside Windows yet: the interface is in the browser.
func (a *desktopApp) run() {
	slog.Info("open the interface in a browser", "url", a.url)
	<-a.ctx.Done()
	close(a.done)
}

func (a *desktopApp) close()                       {}
func (a *desktopApp) visible() bool                { return true }
func (a *desktopApp) balloon(string, string)       {}
func (a *desktopApp) Foreground() bool             { return false }
func (a *desktopApp) Notify(n notify.Note, _ bool) { a.setNote(n) }

func claimInstance(string, time.Duration) (bool, func()) { return true, func() {} }
func showRunning(string)                                 {}
func closeRunning(string)                                {}
