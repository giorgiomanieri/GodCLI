//go:build !windows

package main

import "log/slog"

// openWindow has no native window outside Windows yet: the interface is in the browser.
func openWindow(url string) {
	slog.Info("open the interface in a browser", "url", url)
	select {}
}
