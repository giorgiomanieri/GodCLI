package main

import (
	"log/slog"
	"runtime"

	webview2 "github.com/jchv/go-webview2"
)

// openWindow shows the interface in a WebView2 window and returns when it closes.
func openWindow(url string) {
	// A Windows window belongs to the thread that made it, and only that
	// thread receives its messages: keep this goroutine on one thread, or the
	// window stops responding when Go moves the goroutine (typing froze it).
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title:  "GodCLI",
			Width:  1400,
			Height: 900,
			Center: true,
			// The icon group the build puts in the exe (tools/mkicon).
			IconId: 1,
		},
	})
	if w == nil {
		slog.Error("WebView2 is not available: open " + url + " in a browser")
		select {}
	}
	defer w.Destroy()
	w.Navigate(url)
	w.Run()
}
