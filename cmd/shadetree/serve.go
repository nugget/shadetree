package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/nugget/shadetree/internal/config"
	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/store"
	"github.com/nugget/shadetree/internal/web"
)

// Server timeouts bound how long a client can hold a connection: reading a
// request's headers, reading the whole request, writing the response
// (measured from the end of the headers), and waiting idle between requests.
// shutdownTimeout is the grace that serve gives requests in progress once its
// context is canceled.
const (
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 10 * time.Second
	writeTimeout      = 30 * time.Second
	idleTimeout       = 2 * time.Minute
	shutdownTimeout   = 10 * time.Second
)

// serve runs `serve`: it migrates the Shadetree database, then serves the
// web pages on the listen address from [config.LoadServe] until ctx is
// canceled. Listening happens after migration, so the logged address is only
// reachable once the schema is current.
func serve(ctx context.Context, logger *slog.Logger, getenv func(string) string) error {
	cfg, err := config.Load(getenv)
	if err != nil {
		return err
	}
	serveCfg, err := config.LoadServe(getenv)
	if err != nil {
		return err
	}
	pool, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("open Shadetree database: %w", err)
	}
	defer pool.Close()
	if err := database.Migrate(ctx, pool, logger); err != nil {
		return err
	}
	handler, err := web.New(store.New(pool), web.Options{Garage: serveCfg.GarageName, Location: cfg.Location, PublicHost: serveCfg.PublicHost}, logger)
	if err != nil {
		return fmt.Errorf("build pages: %w", err)
	}
	var listenConfig net.ListenConfig
	listener, err := listenConfig.Listen(ctx, "tcp", serveCfg.Listen)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	logger.InfoContext(ctx, "serving", "address", "http://"+listener.Addr().String())
	return runServer(ctx, listener, handler, logger, shutdownTimeout)
}

// runServer serves handler on listener, which it closes, until ctx is
// canceled, then gives requests in progress up to grace to finish before
// closing their connections, which cancels their contexts and any database
// work. It returns nil after a clean shutdown, an error wrapping the cause if
// serving fails first, and a "shut down" error if grace runs out.
func runServer(ctx context.Context, listener net.Listener, handler http.Handler, logger *slog.Logger, grace time.Duration) error {
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	select {
	case err := <-served:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), grace)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		return errors.Join(fmt.Errorf("shut down: %w", err), server.Close())
	}
	if err := <-served; !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	logger.InfoContext(shutdownCtx, "stopped serving")
	return nil
}
