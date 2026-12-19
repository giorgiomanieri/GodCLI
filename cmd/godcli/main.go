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
	"os/signal"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/giorgiomanieri/godcli/internal/agents"
	"github.com/giorgiomanieri/godcli/internal/auth"
	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/chat"
	"github.com/giorgiomanieri/godcli/internal/config"
	"github.com/giorgiomanieri/godcli/internal/hookcli"
	"github.com/giorgiomanieri/godcli/internal/phones"
	"github.com/giorgiomanieri/godcli/internal/remote"
	"github.com/giorgiomanieri/godcli/internal/server"
	"github.com/giorgiomanieri/godcli/internal/store"
	"github.com/giorgiomanieri/godcli/internal/terminals"
	"github.com/giorgiomanieri/godcli/internal/update"
	"github.com/giorgiomanieri/godcli/web"
)

// version is set by the release build (-ldflags "-X main.version=1.2.3");
// "dev" builds do not update themselves.
var version = "dev"

func main() {
	// "godcli hook" is what Claude Code runs for GodCLI's hooks: nothing else starts.
	if len(os.Args) > 1 && os.Args[1] == "hook" {
		hookcli.Main()
		return
	}
	serverOnly := flag.Bool("server", false, "run the server without opening the window")
	flag.Parse()

	if err := run(*serverOnly); err != nil {
		slog.Error("godcli stopped", "error", err)
		os.Exit(1)
	}
}

func run(serverOnly bool) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	db, err := store.Open(cfg.DataDir)
	if err != nil {
		return err
	}
	defer db.Close()
	authSvc := auth.New(db)
	_ = authSvc.PruneExpired(context.Background())

	cat := catalog.New(db, catalog.DefaultRoots())
	terms := terminals.NewManager()
	defer terms.CloseAll()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var restarting atomic.Bool
	updater := update.New(version, cfg.DataDir)
	updater.Cleanup()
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
	if err := os.WriteFile(settingsPath, chat.HookSettings(exe), 0o600); err != nil {
		return err
	}
	hookToken := make([]byte, 32)
	if _, err := rand.Read(hookToken); err != nil {
		return err
	}
	assetsDir := filepath.Join(cfg.DataDir, "assets")
	agentSvc := agents.New()
	chatSvc := chat.New(chat.Config{
		Catalog: cat, Terminals: terms, DB: db, CodexHome: agentSvc.CodexHome, AssetsDir: assetsDir,
		HookURL: "http://127.0.0.1:" + portOf(listener.Addr()), HookToken: hex.EncodeToString(hookToken),
		ClaudeSettings: settingsPath,
	})
	// Remote access: the tunnel leads to a listener of its own, behind the gate.
	tunnel := remote.NewTunnel(cfg.DataDir)
	phoneSvc := phones.New(db, tunnel.Hostname)
	tunnel.OnRemoved = func() { _ = phoneSvc.DisconnectAll(context.Background()) }
	vapid, err := phones.LoadVAPID(filepath.Join(cfg.DataDir, "vapid.pem"))
	if err != nil {
		return err
	}
	notifier := phones.NewNotifier(phoneSvc, vapid)
	events, leave := chatSvc.Bus.Connect()
	defer leave()
	go notifier.Run(events.Out)
	handler := server.New(server.Deps{Web: web.Files(), Auth: authSvc, Terminals: terms, Catalog: cat, Chat: chatSvc, Agents: agentSvc, AssetsDir: assetsDir,
		Remote: &server.Remote{Tunnel: tunnel, Phones: phoneSvc, Notifier: notifier, VAPID: vapid},
		Update: updater, Restart: func() { restarting.Store(true); stop() }})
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

	if !serverOnly {
		launch, err := authSvc.NewLaunchToken()
		if err != nil {
			return err
		}
		local := "http://127.0.0.1:" + portOf(listener.Addr())
		go func() {
			openWindow(local + "/api/auth/launch?t=" + launch)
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
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = srv.Shutdown(shutdown)
	tunnelSrv.Close()
	switch {
	case restarting.Load():
		// The new version starts once this one has let go of the port.
		if rerr := updater.Restart(os.Args[1:]); rerr != nil {
			slog.Error("update failed", "error", rerr)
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
	if os.Getenv("GODCLI_UPDATED") == "1" {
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
