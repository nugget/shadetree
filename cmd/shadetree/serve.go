package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/nugget/shadetree/internal/account"
	"github.com/nugget/shadetree/internal/api"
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

// serve runs `serve`: it migrates the Shadetree database, then serves until
// ctx is canceled. The loopback address from [config.LoadServe] answers the
// pages, the health check, and the API under /api/. The API listen address,
// when set, answers only the API, so the pages, which have no sign-in, never
// leave loopback. Listening happens after migration, so the logged addresses
// are only reachable once the schema is current.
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
	records := store.New(pool)
	pages, err := web.New(records, web.Options{Garage: serveCfg.GarageName, Location: cfg.Location}, logger)
	if err != nil {
		return fmt.Errorf("build pages: %w", err)
	}
	apiHandler, err := api.New(account.New(pool, account.Options{}), records, logger)
	if err != nil {
		return fmt.Errorf("build API: %w", err)
	}
	loopback, apiOnly := routes(pages, apiHandler)

	var listenConfig net.ListenConfig
	listener, err := listenConfig.Listen(ctx, "tcp", serveCfg.Listen)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	servers := []server{{listener: listener, handler: loopback}}
	if serveCfg.APIListen != "" {
		apiListener, err := listenConfig.Listen(ctx, "tcp", serveCfg.APIListen)
		if err != nil {
			return errors.Join(fmt.Errorf("listen for the API: %w", err), listener.Close())
		}
		servers = append(servers, server{listener: apiListener, handler: apiOnly})
		logger.InfoContext(ctx, "serving API", "address", "http://"+apiListener.Addr().String())
	}
	logger.InfoContext(ctx, "serving", "address", "http://"+listener.Addr().String())
	return runServers(ctx, logger, shutdownTimeout, servers...)
}

// routes returns the handlers for serve's two listeners. loopback answers
// the pages, the health check, and the API under /api/. apiOnly answers the
// API alone, whatever the request's path or Host header, because the pages
// have no sign-in and must never be served anywhere but loopback.
func routes(pages, apiHandler http.Handler) (loopback, apiOnly http.Handler) {
	mux := http.NewServeMux()
	mux.Handle("/api/", apiHandler)
	mux.Handle("/", pages)
	return mux, apiHandler
}

// server is one listener and the handler that answers on it.
type server struct {
	listener net.Listener
	handler  http.Handler
}

// runServers runs [runServer] for each server until ctx is canceled or any
// of them stops, then shuts all of them down, and returns their errors
// joined: nil after a clean shutdown of every one.
func runServers(ctx context.Context, logger *slog.Logger, grace time.Duration, servers ...server) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan error, len(servers))
	for _, s := range servers {
		go func() {
			err := runServer(ctx, s.listener, s.handler, logger, grace)
			cancel()
			results <- err
		}()
	}
	var errs []error
	for range servers {
		if err := <-results; err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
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
