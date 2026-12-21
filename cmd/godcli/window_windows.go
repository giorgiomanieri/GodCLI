package main

import (
	"log/slog"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"

	"github.com/giorgiomanieri/godcli/internal/notify"
)

var (
	user32  = windows.NewLazySystemDLL("user32.dll")
	shell32 = windows.NewLazySystemDLL("shell32.dll")

	pRegisterClassExW         = user32.NewProc("RegisterClassExW")
	pCreateWindowExW          = user32.NewProc("CreateWindowExW")
	pDestroyWindow            = user32.NewProc("DestroyWindow")
	pDefWindowProcW           = user32.NewProc("DefWindowProcW")
	pCallWindowProcW          = user32.NewProc("CallWindowProcW")
	pSetWindowLongPtrW        = user32.NewProc("SetWindowLongPtrW")
	pGetWindowLongPtrW        = user32.NewProc("GetWindowLongPtrW")
	pSetWindowPos             = user32.NewProc("SetWindowPos")
	pShowWindow               = user32.NewProc("ShowWindow")
	pIsWindowVisible          = user32.NewProc("IsWindowVisible")
	pIsIconic                 = user32.NewProc("IsIconic")
	pSetForegroundWindow      = user32.NewProc("SetForegroundWindow")
	pGetForegroundWindow      = user32.NewProc("GetForegroundWindow")
	pPostMessageW             = user32.NewProc("PostMessageW")
	pPostQuitMessage          = user32.NewProc("PostQuitMessage")
	pGetMessageW              = user32.NewProc("GetMessageW")
	pTranslateMessage         = user32.NewProc("TranslateMessage")
	pDispatchMessageW         = user32.NewProc("DispatchMessageW")
	pCreatePopupMenu          = user32.NewProc("CreatePopupMenu")
	pAppendMenuW              = user32.NewProc("AppendMenuW")
	pSetMenuDefaultItem       = user32.NewProc("SetMenuDefaultItem")
	pTrackPopupMenu           = user32.NewProc("TrackPopupMenu")
	pDestroyMenu              = user32.NewProc("DestroyMenu")
	pGetCursorPos             = user32.NewProc("GetCursorPos")
	pLoadImageW               = user32.NewProc("LoadImageW")
	pGetSystemMetrics         = user32.NewProc("GetSystemMetrics")
	pRegisterWindowMessageW   = user32.NewProc("RegisterWindowMessageW")
	pSetWindowsHookExW        = user32.NewProc("SetWindowsHookExW")
	pUnhookWindowsHookEx      = user32.NewProc("UnhookWindowsHookEx")
	pCallNextHookEx           = user32.NewProc("CallNextHookEx")
	pGetClassNameW            = user32.NewProc("GetClassNameW")
	pFindWindowW              = user32.NewProc("FindWindowW")
	pAllowSetForegroundWindow = user32.NewProc("AllowSetForegroundWindow")
	pGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	pShellNotifyIconW         = shell32.NewProc("Shell_NotifyIconW")
)

const (
	// go-webview2 runs its Dispatch queue on WM_APP itself: GodCLI's messages come after it.
	wmApp        = 0x8000
	wmTrayIcon   = wmApp + 1 // the tray icon's events
	wmShowWindow = wmApp + 2 // another start of GodCLI asks to show the window
	wmQuitApp    = wmApp + 3 // quit (from another goroutine, or from --install/--uninstall)

	wmNull              = 0x0000
	wmClose             = 0x0010
	wmWindowPosChanging = 0x0046
	wmContextMenu       = 0x007B
	wmLButtonUp         = 0x0202
	ninSelect           = 0x0400
	ninKeySelect        = 0x0401
	ninBalloonUserClick = 0x0405

	nimAdd, nimModify, nimDelete, nimSetVersion      = 0, 1, 2, 4
	nifMessage, nifIcon, nifTip, nifInfo, nifShowTip = 0x1, 0x2, 0x4, 0x10, 0x80
	niifUser, niifNoSound, niifLargeIcon             = 0x4, 0x10, 0x20
	notifyIconVersion4                               = 4

	swHide, swShow, swRestore                  = 0, 5, 9
	swpShowWindow                              = 0x0040
	whCBT, hcbtCreateWnd                       = 5, 3
	mfString, mfChecked, mfSeparator           = 0x0, 0x8, 0x800
	tpmRightButton, tpmNoNotify, tpmReturnCmd  = 0x2, 0x80, 0x100
	imageIcon                                  = 1
	smCxIcon, smCyIcon, smCxSmIcon, smCySmIcon = 11, 12, 49, 50
	wsPopup, wsExToolWindow                    = 0x80000000, 0x80
)

// GWLP_WNDPROC is -4, GWL_EXSTYLE -20.
const (
	gwlpWndProc = ^uintptr(3)
	gwlExStyle  = ^uintptr(19)
)

const (
	offScreen                                        = -32000
	wsExNoActivate                                   = 0x08000000
	swpNoSize, swpNoMove, swpNoZOrder, swpNoActivate = 0x1, 0x2, 0x4, 0x10
	swpFrameChanged                                  = 0x20
)

type notifyIconData struct {
	CbSize           uint32
	HWnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         windows.GUID
	HBalloonIcon     uintptr
}

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type createStruct struct {
	CreateParams, Instance, Menu, Parent uintptr
	Cy, Cx, Y, X                         int32
	Style                                int32
	Name, Class                          *uint16
	ExStyle                              uint32
}

type cbtCreateWnd struct {
	Cs          *createStruct
	InsertAfter uintptr
}

type windowPos struct {
	Hwnd, InsertAfter uintptr
	X, Y, Cx, Cy      int32
	Flags             uint32
}

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      struct{ X, Y int32 }
	Private uint32
}

// One window per process: its state lives here, touched on the window's thread
// except where noted.
var ui struct {
	app            *desktopApp
	w              webview2.WebView
	tray           uintptr // hidden window that owns the tray icon and receives GodCLI's messages
	main           atomic.Uintptr
	prevProc       uintptr
	icon, bigIcon  uintptr
	taskbarCreated uintptr
	startHidden    atomic.Bool
	startX, startY int32 // where the window goes when --hidden kept it off screen
	noWebView      bool
	trayMu         sync.Mutex // Shell_NotifyIconW from any goroutine
	trayReady      atomic.Bool
}

var (
	mainProcCb = windows.NewCallback(mainProc)
	trayProcCb = windows.NewCallback(trayProc)
	cbtHookCb  = windows.NewCallback(cbtHook)
)

// ptrFrom reads a pointer Windows passed as a message parameter.
func ptrFrom(p uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&p)) }

func utf16Into(dst []uint16, s string) {
	u := windows.StringToUTF16(s)
	if len(u) > len(dst) {
		u = u[:len(dst)]
		u[len(u)-1] = 0
	}
	copy(dst, u)
}

// run shows the interface in a WebView2 window, with the tray icon, and
// returns when GodCLI quits.
func (a *desktopApp) run() {
	// A Windows window belongs to the thread that made it, and only that
	// thread receives its messages: keep this goroutine on one thread, or the
	// window stops responding when Go moves the goroutine (typing froze it).
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(a.done)
	ui.app = a
	dpi := enableDPIAwareness()

	var hinst windows.Handle
	_ = windows.GetModuleHandleEx(0, nil, &hinst)
	// The icon group the build puts in the exe (tools/mkicon).
	cx, _, _ := pGetSystemMetrics.Call(smCxSmIcon)
	cy, _, _ := pGetSystemMetrics.Call(smCySmIcon)
	ui.icon, _, _ = pLoadImageW.Call(uintptr(hinst), 1, imageIcon, cx, cy, 0)
	cx, _, _ = pGetSystemMetrics.Call(smCxIcon)
	cy, _, _ = pGetSystemMetrics.Call(smCyIcon)
	ui.bigIcon, _, _ = pLoadImageW.Call(uintptr(hinst), 1, imageIcon, cx, cy, 0)
	tb, _ := windows.UTF16PtrFromString("TaskbarCreated")
	ui.taskbarCreated, _, _ = pRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(tb)))

	class, _ := windows.UTF16PtrFromString(trayClassName(a.dataDir))
	wc := wndClassEx{WndProc: trayProcCb, Instance: uintptr(hinst), ClassName: class, Icon: ui.icon, IconSm: ui.icon}
	wc.Size = uint32(unsafe.Sizeof(wc))
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	title, _ := windows.UTF16PtrFromString("GodCLI")
	ui.tray, _, _ = pCreateWindowExW.Call(wsExToolWindow, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)),
		wsPopup, 0, 0, 0, 0, 0, 0, uintptr(hinst), 0)
	addTrayIcon()

	// The hook subclasses the window as go-webview2 creates it: closing it
	// can then hide it, and --hidden keeps it from ever showing.
	ui.startHidden.Store(a.hidden)
	hook, _, _ := pSetWindowsHookExW.Call(whCBT, cbtHookCb, 0, uintptr(windows.GetCurrentThreadId()))
	screenW, _, _ := pGetSystemMetrics.Call(smCxScreen)
	screenH, _, _ := pGetSystemMetrics.Call(smCyScreen)
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title:  "GodCLI",
			Width:  scaled(1400, dpi, screenW, 0.92),
			Height: scaled(900, dpi, screenH, 0.9),
			Center: true,
			IconId: 1,
		},
	})
	if hook != 0 {
		pUnhookWindowsHookEx.Call(hook)
	}
	if h := ui.main.Load(); h != 0 && ui.startHidden.Load() {
		pShowWindow.Call(h, swHide)
		ui.startHidden.Store(false)
		ex, _, _ := pGetWindowLongPtrW.Call(h, gwlExStyle)
		pSetWindowLongPtrW.Call(h, gwlExStyle, ex&^(wsExToolWindow|wsExNoActivate))
		pSetWindowPos.Call(h, 0, uintptr(ui.startX), uintptr(ui.startY), 0, 0, swpNoSize|swpNoZOrder|swpNoActivate|swpFrameChanged)
	}
	ui.startHidden.Store(false)

	if w == nil {
		slog.Error("WebView2 is not available: GodCLI stays in the tray and opens in the browser")
		ui.noWebView = true
		if h := ui.main.Load(); h != 0 {
			pShowWindow.Call(h, swHide)
		}
		if !a.hidden {
			openBrowser(a.launchURL())
		}
		messageLoop()
	} else {
		ui.w = w
		// A way back from any other site the window may end up on.
		if js := backLinkScript(a.url); js != "" {
			w.Init(js)
		}
		w.Navigate(a.url)
		w.Run()
	}
	removeTrayIcon()
	pDestroyWindow.Call(ui.tray)
}

// messageLoop runs the thread's messages when there is no WebView2 to do it.
func messageLoop() {
	var m winMsg
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func cbtHook(code, wparam, lparam uintptr) uintptr {
	if int32(code) == hcbtCreateWnd && ui.main.Load() == 0 && className(wparam) == "webview" {
		ui.main.Store(wparam)
		if ui.startHidden.Load() {
			// go-webview2 shows the window as it makes it: with --hidden it opens
			// off screen, without a taskbar button or the focus, and is hidden after.
			cs := (*cbtCreateWnd)(ptrFrom(lparam)).Cs
			ui.startX, ui.startY = cs.X, cs.Y
			cs.X, cs.Y = offScreen, offScreen
			cs.ExStyle |= wsExToolWindow | wsExNoActivate
		}
		ui.prevProc, _, _ = pSetWindowLongPtrW.Call(wparam, gwlpWndProc, mainProcCb)
	}
	r, _, _ := pCallNextHookEx.Call(0, code, wparam, lparam)
	return r
}

func className(h uintptr) string {
	var buf [64]uint16
	n, _, _ := pGetClassNameW.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf[:n])
}

// mainProc comes before go-webview2's own procedure for the window.
func mainProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case wmWindowPosChanging:
		if ui.startHidden.Load() {
			p := (*windowPos)(ptrFrom(lp))
			p.X, p.Y = offScreen, offScreen
			p.Flags = p.Flags&^swpNoMove | swpNoActivate
		}
	case wmDpiChanged:
		// Moved to a screen with another scale: take the size Windows suggests.
		r := (*rect)(ptrFrom(lp))
		pSetWindowPos.Call(hwnd, 0, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), swpNoZOrder|swpNoActivate)
		return 0
	case wmClose:
		if ui.app.closeToTray() {
			pShowWindow.Call(hwnd, swHide)
			go ui.app.hiddenNotice()
			return 0
		}
	}
	r, _, _ := pCallWindowProcW.Call(ui.prevProc, hwnd, msg, wp, lp)
	return r
}

func trayProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch {
	case msg == wmTrayIcon:
		switch lp & 0xFFFF {
		case ninSelect, ninKeySelect, wmLButtonUp:
			showMain()
		case wmContextMenu:
			trayMenu(hwnd)
		case ninBalloonUserClick:
			showMain()
			ui.app.notificationClicked()
		}
		return 0
	case msg == wmShowWindow:
		showMain()
		return 0
	case msg == wmQuitApp:
		quitUI()
		return 0
	case msg == ui.taskbarCreated && msg != 0:
		// Explorer restarted: the icon must be added again.
		ui.trayReady.Store(false)
		addTrayIcon()
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

func quitUI() {
	if ui.w != nil {
		ui.w.Terminate()
		return
	}
	pPostQuitMessage.Call(0)
}

func showMain() {
	h := ui.main.Load()
	if h == 0 || ui.noWebView {
		openBrowser(ui.app.launchURL())
		return
	}
	if r, _, _ := pIsIconic.Call(h); r != 0 {
		pShowWindow.Call(h, swRestore)
	} else {
		pShowWindow.Call(h, swShow)
	}
	pSetForegroundWindow.Call(h)
}

const (
	menuOpen = iota + 1
	menuBrowser
	menuStartWithWindows
	menuUpdates
	menuQuit
)

func trayMenu(hwnd uintptr) {
	menu, _, _ := pCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer pDestroyMenu.Call(menu)
	add := func(flags, id uintptr, text string) {
		var t *uint16
		if text != "" {
			t, _ = windows.UTF16PtrFromString(text)
		}
		pAppendMenuW.Call(menu, flags, id, uintptr(unsafe.Pointer(t)))
	}
	add(mfString, menuOpen, "Apri GodCLI")
	add(mfString, menuBrowser, "Apri nel browser")
	add(mfSeparator, 0, "")
	check := uintptr(mfString)
	if ui.app.desk.StartWithWindows() {
		check |= mfChecked
	}
	add(check, menuStartWithWindows, "Avvia con Windows")
	add(mfString, menuUpdates, "Cerca aggiornamenti")
	add(mfSeparator, 0, "")
	add(mfString, menuQuit, "Esci")
	pSetMenuDefaultItem.Call(menu, menuOpen, 0)

	var pt struct{ X, Y int32 }
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	// Without this the menu stays open when the user clicks elsewhere.
	pSetForegroundWindow.Call(hwnd)
	cmd, _, _ := pTrackPopupMenu.Call(menu, tpmRightButton|tpmNoNotify|tpmReturnCmd, uintptr(pt.X), uintptr(pt.Y), 0, hwnd, 0)
	pPostMessageW.Call(hwnd, wmNull, 0, 0)
	switch cmd {
	case menuOpen:
		showMain()
	case menuBrowser:
		openBrowser(ui.app.launchURL())
	case menuStartWithWindows:
		ui.app.toggleStartWithWindows()
	case menuUpdates:
		go ui.app.checkForUpdates()
	case menuQuit:
		quitUI()
	}
}

func newIconData() notifyIconData {
	n := notifyIconData{HWnd: ui.tray, UID: 1}
	n.CbSize = uint32(unsafe.Sizeof(n))
	return n
}

func addTrayIcon() {
	ui.trayMu.Lock()
	defer ui.trayMu.Unlock()
	n := newIconData()
	n.UFlags = nifMessage | nifIcon | nifTip | nifShowTip
	n.UCallbackMessage = wmTrayIcon
	n.HIcon = ui.icon
	utf16Into(n.SzTip[:], "GodCLI")
	if r, _, _ := pShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&n))); r == 0 {
		slog.Warn("tray icon not added")
		return
	}
	n.UVersion = notifyIconVersion4
	pShellNotifyIconW.Call(nimSetVersion, uintptr(unsafe.Pointer(&n)))
	ui.trayReady.Store(true)
}

func removeTrayIcon() {
	ui.trayMu.Lock()
	defer ui.trayMu.Unlock()
	if !ui.trayReady.Swap(false) {
		return
	}
	n := newIconData()
	pShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&n)))
}

// showBalloon shows a Windows notification from the tray icon; any goroutine.
func showBalloon(title, body string, sound bool) {
	ui.trayMu.Lock()
	defer ui.trayMu.Unlock()
	if !ui.trayReady.Load() {
		return
	}
	n := newIconData()
	n.UFlags = nifInfo
	utf16Into(n.SzInfoTitle[:], title)
	utf16Into(n.SzInfo[:], body)
	n.DwInfoFlags = niifUser | niifLargeIcon
	n.HBalloonIcon = ui.bigIcon
	if !sound {
		n.DwInfoFlags |= niifNoSound
	}
	if r, _, _ := pShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&n))); r == 0 {
		slog.Warn("notification not shown")
	}
}

// Notify shows a notification of the chat; a click opens its session (desktop.Tray).
func (a *desktopApp) Notify(n notify.Note, sound bool) {
	a.setNote(n)
	showBalloon(n.Title, n.Body, sound)
}

// balloon shows a notification of GodCLI itself.
func (a *desktopApp) balloon(title, body string) {
	a.setNote(notify.Note{})
	showBalloon(title, body, a.prefs().Notifications.Sound)
}

// Foreground reports whether the window is in front (desktop.Tray); any goroutine.
func (a *desktopApp) Foreground() bool {
	h := ui.main.Load()
	if h == 0 || ui.noWebView {
		return false
	}
	fg, _, _ := pGetForegroundWindow.Call()
	vis, _, _ := pIsWindowVisible.Call(h)
	min, _, _ := pIsIconic.Call(h)
	return fg == h && vis != 0 && min == 0
}

// visible reports whether the window is on screen.
func (a *desktopApp) visible() bool {
	h := ui.main.Load()
	if h == 0 || ui.noWebView {
		return false
	}
	vis, _, _ := pIsWindowVisible.Call(h)
	return vis != 0
}

// close makes the window quit, from another goroutine, and waits a moment for it.
func (a *desktopApp) close() {
	if ui.tray != 0 {
		pPostMessageW.Call(ui.tray, wmQuitApp, 0, 0)
	}
	select {
	case <-a.done:
	case <-time.After(3 * time.Second):
	}
}
