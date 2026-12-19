// Command godcli runs GodCLI: the server and, unless --server, its window.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"time"

	"github.com/giorgiomanieri/godcli/internal/config"
	"github.com/giorgiomanieri/godcli/internal/server"
	"github.com/giorgiomanieri/godcli/web"
)

func main() {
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
	listener, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           server.New(web.Files()),
		ReadHeaderTimeout: 10 * time.Second,
	}
	slog.Info("godcli listening", "addr", listener.Addr().String(), "data", cfg.DataDir)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	errs := make(chan error, 1)
	go func() { errs <- srv.Serve(listener) }()

	if !serverOnly {
		go func() {
			openWindow("http://" + listener.Addr().String())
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
	return srv.Shutdown(shutdown)
}
