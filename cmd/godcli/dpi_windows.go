package main

import "golang.org/x/sys/windows"

// A process that does not declare DPI awareness is drawn by Windows at 96 DPI
// and then stretched like a picture on a screen set to 125% or 150%: the text
// of the whole window looks blurred. GodCLI declares itself per-monitor aware
// (v2), so WebView2 draws at the screen's real resolution and redraws when the
// window moves to a screen with another scale.

var (
	pSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	pSetProcessDPIAware            = user32.NewProc("SetProcessDPIAware")
	pGetDpiForSystem               = user32.NewProc("GetDpiForSystem")
	pSetProcessDpiAwareness        = windows.NewLazySystemDLL("shcore.dll").NewProc("SetProcessDpiAwareness")
)

const (
	dpiAwarenessPerMonitorV2 = ^uintptr(3) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2, (HANDLE)-4
	processPerMonitorAware   = 2           // PROCESS_PER_MONITOR_DPI_AWARE
	wmDpiChanged             = 0x02E0
	smCxScreen, smCyScreen   = 0, 1
)

// rect is a Win32 RECT.
type rect struct{ Left, Top, Right, Bottom int32 }

// enableDPIAwareness must run before the first window is made. It returns the
// system DPI (96 at 100%), for sizing the window in physical pixels.
func enableDPIAwareness() uint32 {
	switch {
	case pSetProcessDpiAwarenessContext.Find() == nil:
		pSetProcessDpiAwarenessContext.Call(dpiAwarenessPerMonitorV2)
	case pSetProcessDpiAwareness.Find() == nil:
		pSetProcessDpiAwareness.Call(processPerMonitorAware)
	case pSetProcessDPIAware.Find() == nil:
		pSetProcessDPIAware.Call()
	}
	if pGetDpiForSystem.Find() == nil {
		if d, _, _ := pGetDpiForSystem.Call(); d >= 96 {
			return uint32(d)
		}
	}
	return 96
}

// scaled turns a size at 100% into physical pixels, at most frac of the screen.
func scaled(v uint, dpi uint32, screen uintptr, frac float64) uint {
	s := uint(float64(v) * float64(dpi) / 96)
	if screen > 0 {
		if max := uint(float64(screen) * frac); s > max {
			s = max
		}
	}
	return s
}
