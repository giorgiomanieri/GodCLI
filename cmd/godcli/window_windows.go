package main

import (
	"log/slog"

	webview2 "github.com/jchv/go-webview2"
)

// openWindow shows the interface in a WebView2 window and returns when it closes.
func openWindow(url string) {
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title:  "GodCLI",
			Width:  1400,
			Height: 900,
			Center: true,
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
