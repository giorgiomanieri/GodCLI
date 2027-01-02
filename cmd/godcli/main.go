// Command godcli runs GodCLI: the server and, unless --server, its window.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/giorgiomanieri/godcli/internal/agentcfg"
	"github.com/giorgiomanieri/godcli/internal/agents"
	"github.com/giorgiomanieri/godcli/internal/auth"
	"github.com/giorgiomanieri/godcli/internal/browser"
	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/config"
	"github.com/giorgiomanieri/godcli/internal/desktop"
	"github.com/giorgiomanieri/godcli/internal/envpath"
	"github.com/giorgiomanieri/godcli/internal/hookcli"
	"github.com/giorgiomanieri/godcli/internal/rtk"
	"github.com/giorgiomanieri/godcli/internal/buildcheck"
	"github.com/giorgiomanieri/godcli/internal/mcpbrowser"
	"github.com/giorgiomanieri/godcli/internal/mcpsessions"
	"github.com/giorgiomanieri/godcli/internal/phones"
	"github.com/giorgiomanieri/godcli/internal/remote"
	"github.com/giorgiomanieri/godcli/internal/server"
	"github.com/giorgiomanieri/godcli/internal/settings"
	"github.com/giorgiomanieri/godcli/internal/setup"
	"github.com/giorgiomanieri/godcli/internal/store"
	"github.com/giorgiomanieri/godcli/internal/terminals"
	"github.com/giorgiomanieri/godcli/internal/update"
	"github.com/giorgiomanieri/godcli/web"
)

// afterRun is what is left to do once run has let go of everything: watching
// that the new version started by an update comes up.
var afterRun func()

// justUpdated is true when an update (or going back from one) started this process. The
// variable that says so is not passed on to the CLIs and terminals GodCLI starts.
var justUpdated = os.Getenv("GODCLI_UPDATED") == "1"

func init() { _ = os.Unsetenv("GODCLI_UPDATED") }

// version is set by the release build (-ldflags "-X main.version=1.2.3");
// "dev" builds do not update themselves.
var version = "dev"

func main() {
	// "godcli hook" is what Claude Code runs for GodCLI's hooks: nothing else starts.
	if len(os.Args) > 1 && os.Args[1] == "hook" {
		hookcli.Main()
		return
	}
	if len(os.Args) > 1 && os.Args[1] == rtk.Subcommand {
		rtk.HookMain()
		return
	}
	if len(os.Args) > 1 && os.Args[1] == buildcheck.Subcommand {
		buildcheck.HookMain()
		return
	}
	if len(os.Args) > 1 && os.Args[1] == mcpsessions.Subcommand {
		mcpsessions.Main()
		return
	}
	if len(os.Args) > 1 && os.Args[1] == mcpbrowser.Subcommand {
		mcpbrowser.Main()
		return
	}
	serverOnly := flag.Bool("server", false, "run the server without opening the window")
	hidden := flag.Bool("hidden", false, "start in the tray without showing the window (Windows)")
	install := flag.Bool("install", false, "install GodCLI for this Windows user and start the installed copy")
	portable := flag.Bool("portable", false, "run from this folder without installing (Windows)")
	uninstall := flag.Bool("uninstall", false, "remove the installed GodCLI (what Windows' installed apps run)")
	flag.Parse()

	var err error
	switch {
	case *install:
		err = installCmd()
	case *uninstall:
		err = uninstallCmd()
	case !*serverOnly && !*hidden && !*portable && flag.NArg() == 0 && installFirst():
	default:
		err = run(*serverOnly, *hidden)
		if afterRun != nil {
			afterRun()
		}
	}
	if err != nil {
		slog.Error("godcli stopped", "error", err)
		os.Exit(1)
	}
}

// installCmd is --install: the running GodCLI closes, this program is
// copied to the install folder and the installed copy starts.
func installCmd() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	desk := desktop.New(version, true)
	if !desk.Available() {
		return errors.New("--install works only on Windows")
	}
	if desk.Installed() {
		slog.Info("GodCLI is already installed", "dir", desktop.InstallDir())
		return nil
	}
	closeRunning(cfg.DataDir)
	exe, err := desk.Install()
	if err != nil {
		return err
	}
	slog.Info("GodCLI installed", "exe", exe)
	return startExe(exe, nil)
}

// installFirst makes the downloaded program its own installer: started from anywhere but the
// install folder, a release installs itself (or takes the place of an older installed copy) and the
// installed copy starts. False when it has to run from here: a build of a developer's, a trial with
// its own data folder, the start after an update, --portable, or an install that failed.
func installFirst() bool {
	trial := (os.Getenv("GODCLI_HOME") != "" || os.Getenv("GODCLI_PORT") != "") && os.Getenv("GODCLI_INSTALL_DIR") == ""
	desk := desktop.New(version, true)
	if version == "dev" || trial || justUpdated || !desk.Available() || desk.Installed() {
		return false
	}
	cfg, err := config.Load()
	if err != nil {
		return false
	}
	openLog(cfg.DataDir)
	if old := desktop.InstalledVersion(); old != "" && !update.Newer(version, old) {
		// The same or a newer one is installed: that one opens, or comes to the front.
		err = exec.Command(filepath.Join(desktop.InstallDir(), desktop.ExeName)).Start()
	} else {
		err = installCmd()
	}
	if err != nil {
		slog.Error("not installed: running from here", "error", err)
		return false
	}
	return true
}

// uninstallCmd is --uninstall, what Windows' installed apps run.
func uninstallCmd() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	closeRunning(cfg.DataDir)
	return desktop.Uninstall(cfg.DataDir)
}

// startExe starts exe with args, as a new GodCLI that waits for this one to let go.
func startExe(exe string, args []string) error {
	cmd := exec.Command(exe, args...)
	cmd.Env = append(os.Environ(), "GODCLI_UPDATED=1")
	return cmd.Start()
}

// restartArgs are the arguments for the next start: in the tray only when the window is hidden now.
func restartArgs(app *desktopApp) []string {
	args := slices.Clone(os.Args[1:])
	if app != nil && app.visible() {
		args = slices.DeleteFunc(args, func(a string) bool { return a == "--hidden" || a == "-hidden" })
	}
	return args
}

func run(serverOnly, hidden bool) error {
	envpath.Refresh()
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	openLog(cfg.DataDir)
	window := !serverOnly
	if window {
		// One GodCLI at a time: a second start brings the first one to the front.
		var wait time.Duration
		if justUpdated {
			wait = 20 * time.Second // the previous version is closing
		}
		first, release := claimInstance(cfg.DataDir, wait)
		if !first {
			if !hidden {
				showRunning(cfg.DataDir)
			}
			slog.Info("GodCLI is already running")
			return nil
		}
		defer release()
	}
	db, err := store.Open(cfg.DataDir)
	if err != nil {
		return err
	}
	defer db.Close()
	authSvc := auth.New(db)
	_ = authSvc.PruneExpired(context.Background())

	cat := catalog.New(db, catalog.DefaultRoots())
	cat.Loose = filepath.Join(cfg.DataDir, "chat")
	cat.Private = agentcfg.CreatorDir(cfg.DataDir)
	terms := terminals.NewManager()
	defer terms.CloseAll()
	defer browser.StopAll()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var restarting atomic.Bool
	var relaunchMu sync.Mutex
	relaunchExe := ""
	updater := update.New(version, cfg.DataDir)
	updater.Cleanup(justUpdated)
	listener, err := listen(cfg.Addr)
	if err != nil {
		return err
	}
	srv := &http.Server{
		ReadHeaderTimeout: 10 * time.Second,
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	settingsPath := filepath.Join(cfg.DataDir, "claude-hooks-settings.json")
	if err := os.WriteFile(settingsPath, chat.HookSettings(exe, cfg.DataDir), 0o600); err != nil {
		return err
	}
	hookToken := make([]byte, 32)
	if _, err := rand.Read(hookToken); err != nil {
		return err
	}
	assetsDir := filepath.Join(cfg.DataDir, "assets")
	agentSvc := agents.New()
	agentSvc.ClaudeAccounts = filepath.Join(cfg.DataDir, "accounts", "claude")
	chatSvc := chat.New(chat.Config{
		Catalog: cat, Terminals: terms, DB: db, CodexHome: agentSvc.CodexHome, AssetsDir: assetsDir,
		HookURL: "http://127.0.0.1:" + portOf(listener.Addr()), HookToken: hex.EncodeToString(hookToken),
		ClaudeSettings: settingsPath,
	})
	// The trash: what stayed there catalog.TrashDays days goes for good, checked a minute after
	// start and then every six hours. A session open in a terminal waits for the next round.
	go func() {
		running := func(provider, id string) bool { return chatSvc.TerminalOf(provider, id) != "" }
		wait := time.Minute
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			wait = 6 * time.Hour
			out, err := cat.PurgeTrash(ctx, time.Now().Add(-catalog.TrashKeep), running)
			if err != nil {
				slog.Warn("trash purge", "err", err)
			}
			if out.Sessions+out.Projects > 0 {
				slog.Info("trash purged", "sessions", out.Sessions, "projects", out.Projects, "kept", out.Kept)
			}
		}
	}()
	// Remote access: the tunnel leads to a listener of its own, behind the gate.
	tunnel := remote.NewTunnel(cfg.DataDir)
	phoneSvc := phones.New(db, tunnel.Hostname)
	tunnel.OnRemoved = func() { _ = phoneSvc.DisconnectAll(context.Background()) }
	vapid, err := phones.LoadVAPID(filepath.Join(cfg.DataDir, "vapid.pem"))
	if err != nil {
		return err
	}
	settingsStore := settings.NewStore(db)
	prefs := func() settings.Notifications { return settingsStore.Owner(context.Background()).Notifications }
	desk := desktop.New(version, window)
	desk.SetRelaunch(func(exe string) {
		relaunchMu.Lock()
		relaunchExe = exe
		relaunchMu.Unlock()
		stop()
	})
	settingsStore.OnChange = func(old, next settings.Settings) {
		if old.Desktop.StartWithWindows != next.Desktop.StartWithWindows && desk.Available() {
			if err := desk.SetStartWithWindows(next.Desktop.StartWithWindows); err != nil {
				slog.Warn("start with Windows not changed", "error", err)
			}
		}
	}
	if desk.Available() {
		desk.RefreshEntry()
		// The registry is what counts: the user may have turned it off in Windows' settings.
		if reg := desk.StartWithWindows(); settingsStore.Owner(ctx).Desktop.StartWithWindows != reg {
			_, _ = settingsStore.UpdateOwner(ctx, map[string]any{"desktop": map[string]any{"startWithWindows": reg}})
		}
	}
	notifier := phones.NewNotifier(phoneSvc, vapid)
	notifier.Prefs = prefs
	events, leave := chatSvc.Bus.Connect()
	defer leave()
	go notifier.Run(events.Out)
	// A new computer gets what the agents need by itself; GODCLI_SETUP=1 does it in a build of a
	// developer's too, GODCLI_SETUP=0 never.
	var prepare *setup.Service
	if on := os.Getenv("GODCLI_SETUP"); runtime.GOOS == "windows" && on != "0" && (on == "1" || window && version != "dev") {
		prepare = setup.New(cfg.DataDir, agentcfg.GitBashFound)
	}
	handler := server.New(server.Deps{Setup: prepare, Web: web.Files(), Auth: authSvc, Terminals: terms, Catalog: cat, Chat: chatSvc, Agents: agentSvc, AssetsDir: assetsDir,
		Remote: &server.Remote{Tunnel: tunnel, Phones: phoneSvc, Notifier: notifier, VAPID: vapid},
		Update: updater, Restart: func() { restarting.Store(true); stop() },
		Settings: settingsStore, Desktop: desk, DB: db, DataDir: cfg.DataDir, Ctx: ctx})
	srv.Handler = handler
	tunnelListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	tunnelSrv := &http.Server{Handler: server.Gate(phoneSvc, handler), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = tunnelSrv.Serve(tunnelListener) }()
	slog.Info("tunnel gate listening", "addr", tunnelListener.Addr().String())
	defer tunnelSrv.Close()
	if err := tunnel.Start(tunnelListener.Addr().(*net.TCPAddr).Port); err != nil {
		slog.Warn("tunnel did not start", "error", err)
	}
	defer tunnel.Stop()
	slog.Info("godcli listening", "addr", listener.Addr().String(), "data", cfg.DataDir)

	go updater.Run(ctx)
	go cat.Run(ctx, 30*time.Second)
	go chatSvc.Run(ctx)
	errs := make(chan error, 1)
	go func() { errs <- srv.Serve(listener) }()
	if justUpdated {
		// Up after an update: the previous version, waiting to go back, can close.
		go func() {
			select {
			case <-ctx.Done():
				return
			case <-time.After(3 * time.Second):
			}
			updater.MarkStarted()
			updater.CleanupLater(ctx)
		}()
	}

	var app *desktopApp
	if window {
		local := "http://127.0.0.1:" + portOf(listener.Addr())
		launchURL := func() string {
			t, err := authSvc.NewLaunchToken()
			if err != nil {
				return local
			}
			return local + "/api/auth/launch?t=" + t
		}
		app = &desktopApp{url: launchURL(), launchURL: launchURL, hidden: hidden, dataDir: cfg.DataDir, ctx: ctx,
			settings: settingsStore, desk: desk, updater: updater, bus: chatSvc.Bus, done: make(chan struct{})}
		if desk.Available() {
			// Windows notifications from the tray, while the window is not in front.
			dn := desktop.NewNotifier(app, prefs)
			devents, dleave := chatSvc.Bus.Connect()
			defer dleave()
			go dn.Run(devents.Out)
		}
		go func() {
			app.run()
			stop()
		}()
	}

	select {
	case err := <-errs:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
	}
	if app != nil {
		app.close()
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = srv.Shutdown(shutdown)
	tunnelSrv.Close()
	relaunchMu.Lock()
	next := relaunchExe
	relaunchMu.Unlock()
	switch {
	case next != "":
		// Installed: the installed copy starts once this one has let go of the port.
		if rerr := startExe(next, restartArgs(app)); rerr != nil {
			slog.Error("installed copy did not start", "error", rerr)
		}
	case restarting.Load():
		// The new version starts once this one has let go of the port.
		args := restartArgs(app)
		if cmd, rerr := updater.Restart(args); rerr != nil {
			slog.Error("update failed", "error", rerr)
			// Not to be left closed: the version that is installed starts again.
			if exe, xerr := os.Executable(); xerr == nil {
				afterRun = func() {
					if serr := startExe(exe, args); serr != nil {
						slog.Error("not started again", "error", serr)
					}
				}
			}
		} else {
			// This process waits, without port or window, until the new version is up; else it goes back.
			afterRun = func() {
				if werr := updater.Watch(cmd, 90*time.Second, args); werr != nil {
					slog.Error("previous version not restored", "error", werr)
				}
			}
		}
	case updater.Status().State == "ready":
		// Closed with an update waiting: the next start is the new version.
		if _, ierr := updater.Install(); ierr != nil {
			slog.Error("update not installed", "error", ierr)
		}
	}
	return err
}

// listen binds addr; right after an update the old version may still hold
// the port for a moment.
func listen(addr string) (net.Listener, error) {
	var err error
	tries := 1
	if justUpdated {
		tries = 40
	}
	for range tries {
		var l net.Listener
		if l, err = net.Listen("tcp", addr); err == nil {
			return l, nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return nil, err
}

func portOf(addr net.Addr) string {
	_, port, _ := net.SplitHostPort(addr.String())
	return port
}
