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
	"github.com/nugget/shadetree/internal/buildinfo"
	"github.com/nugget/shadetree/internal/config"
	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/files"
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

// staleAfter is how old a temporary file in the file store must be before
// serve removes it at start. A write that a crash or a kill interrupted
// leaves one behind, and no write takes anywhere near this long, so a file
// that another process may still be writing is spared.
const staleAfter = 24 * time.Hour

// serve runs `serve`: once its configuration loads, it logs a "starting"
// event carrying the build identity, checks the file store when
// SHADETREE_DATA_DIR names one, migrates the Shadetree database, then
// serves until ctx is canceled. The loopback address from
// [config.LoadServe] answers the pages, the health check, and the API under
// /api/. The API listen address, when set, answers only the API, so the
// pages, which have no sign-in, never leave loopback. Listening happens after
// migration, so the logged addresses are only reachable once the schema is
// current.
func serve(ctx context.Context, logger *slog.Logger, getenv func(string) string) error {
	return serveWith(ctx, logger, getenv, listenTCP)
}

// serveWith is serve with its listeners opened by open, so a test can serve
// on ports it chooses rather than ones the configuration names.
func serveWith(ctx context.Context, logger *slog.Logger, getenv func(string) string, open listenFunc) error {
	started := time.Now()
	cfg, err := config.Load(getenv)
	if err != nil {
		return err
	}
	serveCfg, err := config.LoadServe(getenv)
	if err != nil {
		return err
	}
	build := buildinfo.Read()
	logger.InfoContext(ctx, "starting", "build", build)
	if serveCfg.DataDir != "" {
		if err := checkFileStore(ctx, logger, serveCfg.DataDir, started); err != nil {
			return err
		}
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
	apiHandler, err := api.New(account.New(pool, account.Options{}), records, api.Options{Build: build, StartedAt: started}, logger)
	if err != nil {
		return fmt.Errorf("build API: %w", err)
	}
	servers, err := listen(ctx, logger, open, serveCfg, pages, apiHandler)
	if err != nil {
		return err
	}
	return runServers(ctx, logger, shutdownTimeout, servers...)
}

// checkFileStore opens the file store in dir, which proves that serve can
// write there, removes the temporary files that interrupted writes left
// more than [staleAfter] before now, and closes the store, since nothing
// writes files yet. serve runs it before it touches the database, so a
// volume it can't write stops it before it migrates. Its errors name
// [config.DataDirEnv], and never the directory.
func checkFileStore(ctx context.Context, logger *slog.Logger, dir string, now time.Time) error {
	fileStore, err := files.Open(dir)
	if err != nil {
		return fmt.Errorf("%s: %w", config.DataDirEnv, err)
	}
	removed, err := fileStore.RemoveStale(now.Add(-staleAfter))
	if err != nil {
		err = fmt.Errorf("remove stale temporary files: %w", err)
	}
	if err := errors.Join(err, fileStore.Close()); err != nil {
		return fmt.Errorf("%s: %w", config.DataDirEnv, err)
	}
	logger.InfoContext(ctx, "file store checked", "stale_files_removed", removed)
	return nil
}

// listenFunc opens a TCP listener on address. serve uses [listenTCP]; tests
// substitute their own to see which listener was opened for which address.
type listenFunc func(ctx context.Context, address string) (net.Listener, error)

// listenTCP opens a TCP listener on address.
func listenTCP(ctx context.Context, address string) (net.Listener, error) {
	var listenConfig net.ListenConfig
	return listenConfig.Listen(ctx, "tcp", address)
}

// listen opens serve's listeners with open, gives each its handler, and logs
// its address. The listener on cfg.Listen answers the pages, the health
// check, and the API under /api/. The one on cfg.APIListen, when that is set,
// answers the API alone, whatever the request's path or Host header, because
// the pages have no sign-in and must never be served anywhere but loopback.
// The loopback server comes first. On failure, listen closes any listener it
// opened.
func listen(ctx context.Context, logger *slog.Logger, open listenFunc, cfg config.Serve, pages, apiHandler http.Handler) ([]server, error) {
	mux := http.NewServeMux()
	mux.Handle("/api/", apiHandler)
	mux.Handle("/", pages)
	listener, err := open(ctx, cfg.Listen)
	if err != nil {
		return nil, fmt.Errorf("listen: %w", err)
	}
	servers := []server{{listener: listener, handler: mux}}
	if cfg.APIListen != "" {
		apiListener, err := open(ctx, cfg.APIListen)
		if err != nil {
			return nil, errors.Join(fmt.Errorf("listen for the API: %w", err), listener.Close())
		}
		servers = append(servers, server{listener: apiListener, handler: apiHandler})
		logger.InfoContext(ctx, "serving API", "address", "http://"+apiListener.Addr().String())
	}
	logger.InfoContext(ctx, "serving", "address", "http://"+listener.Addr().String())
	return servers, nil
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
