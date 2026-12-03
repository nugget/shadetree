package main

import (
	"context"
	"crypto/x509"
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
	"github.com/nugget/shadetree/internal/paperless"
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
// that another process may still be writing is spared. The scanner removes
// them by the same age at each pass.
const staleAfter = 24 * time.Hour

// serve runs `serve`: once its configuration loads, it logs a "starting"
// event carrying the build identity, opens the file store when
// SHADETREE_DATA_DIR names one, migrates the Shadetree database, then
// serves until ctx is canceled. The listen address from [config.LoadServe]
// answers the pages, which need a signed-in browser, the health check, and
// the API under /api/, which needs a token. The API listen address, when
// set, answers only the API. Listening happens after migration, so the
// logged addresses are only reachable once the schema is current. Once serve listens, the paperless-ngx scanner starts, when its
// settings are set; it stops with serve, and serve waits for it before it
// closes the database.
func serve(ctx context.Context, logger *slog.Logger, getenv func(string) string) error {
	return serveWith(ctx, logger, getenv, serveDeps{listen: listenTCP, clock: systemClock{}})
}

// serveDeps are what serve takes from the world besides its settings, so
// a test can replace them.
type serveDeps struct {
	// listen opens each listener, so a test can serve on ports it chooses
	// rather than ones the configuration names.
	listen listenFunc
	// clock tells serve's start time, and the scanner's time.
	clock paperless.Clock
	// paperlessRoots are the certificate authorities that the paperless-ngx
	// client trusts, or nil for the system's.
	paperlessRoots *x509.CertPool
}

// systemClock is the real time.
type systemClock struct{}

// Now returns the current time.
func (systemClock) Now() time.Time { return time.Now() }

// After returns a channel that receives once d has passed.
func (systemClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// serveWith is serve with its dependencies given by deps.
func serveWith(ctx context.Context, logger *slog.Logger, getenv func(string) string, deps serveDeps) (err error) {
	started := deps.clock.Now()
	cfg, err := config.Load(getenv)
	if err != nil {
		return err
	}
	serveCfg, err := config.LoadServe(getenv)
	if err != nil {
		return err
	}
	client, err := paperlessClient(serveCfg.Paperless, deps.paperlessRoots)
	if err != nil {
		return err
	}
	build := buildinfo.Read()
	logger.InfoContext(ctx, "starting", "build", build)
	var fileStore *files.Store
	if serveCfg.DataDir != "" {
		if fileStore, err = openFileStore(ctx, logger, serveCfg.DataDir, started); err != nil {
			return err
		}
		// Deferred first, so it closes last, once nothing uses the store.
		defer func() {
			if closeErr := fileStore.Close(); closeErr != nil {
				err = errors.Join(err, fmt.Errorf("%s: close the file store: %w", config.DataDirEnv, closeErr))
			}
		}()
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
	// One service for both, so they share its bound on password hashing.
	accounts := account.New(pool, account.Options{})
	pages, err := web.New(records, accounts, web.Options{Garage: serveCfg.GarageName, Location: cfg.Location,
		Files: fileStore}, logger)
	if err != nil {
		return fmt.Errorf("build pages: %w", err)
	}
	apiHandler, err := api.New(accounts, records,
		api.Options{Build: build, StartedAt: started, Files: fileStore}, logger)
	if err != nil {
		return fmt.Errorf("build API: %w", err)
	}
	servers, err := listen(ctx, logger, deps.listen, serveCfg, pages, apiHandler)
	if err != nil {
		return err
	}
	stopScanner := startScanner(ctx, logger, client, records, fileStore, deps.clock)
	err = runServers(ctx, logger, shutdownTimeout, servers...)
	// The scanner writes through the pool and the file store, which the
	// deferred calls close only once it has stopped.
	stopScanner()
	return err
}

// paperlessClient returns the paperless-ngx client for settings, trusting
// roots, or nil when settings is nil and the scanner is off. Its errors
// never repeat a setting.
func paperlessClient(settings *config.Paperless, roots *x509.CertPool) (*paperless.Client, error) {
	if settings == nil {
		return nil, nil
	}
	client, err := paperless.New(paperless.Config{
		URL: settings.URL, Address: settings.Address, Token: settings.Token, Tags: settings.Tags,
	}, roots)
	if err != nil {
		return nil, fmt.Errorf("paperless-ngx scanner: %w", err)
	}
	return client, nil
}

// startScanner starts the paperless-ngx scanner, when client is set, in a
// goroutine of its own, copying into fileStore and records. It returns a
// function that stops the scanner, canceling the request in flight, and
// waits for its pass to end. When client is nil, the scanner is off: it
// logs "paperless scanner off" once and returns a function that does
// nothing.
func startScanner(ctx context.Context, logger *slog.Logger, client *paperless.Client, records *store.Store,
	fileStore *files.Store, clock paperless.Clock) (stop func()) {
	if client == nil {
		logger.InfoContext(ctx, "paperless scanner off")
		return func() {}
	}
	scanner := paperless.NewScanner(client, records, fileStore, clock, logger)
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		scanner.Run(ctx)
	}()
	return func() {
		cancel()
		<-done
	}
}

// openFileStore opens the file store in dir, which proves that serve can
// write there, and removes the temporary files that interrupted writes left
// more than [staleAfter] before now. serve runs it before it touches the
// database, so a volume it can't write stops it before it migrates. Its
// errors name [config.DataDirEnv], and never the directory. The caller
// closes the store.
func openFileStore(ctx context.Context, logger *slog.Logger, dir string, now time.Time) (*files.Store, error) {
	fileStore, err := files.Open(dir)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", config.DataDirEnv, err)
	}
	removed, err := fileStore.RemoveStale(now.Add(-staleAfter))
	if err != nil {
		err = fmt.Errorf("remove stale temporary files: %w", err)
		return nil, fmt.Errorf("%s: %w", config.DataDirEnv, errors.Join(err, fileStore.Close()))
	}
	logger.InfoContext(ctx, "file store checked", "stale_files_removed", removed)
	return fileStore, nil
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
// answers the API alone, whatever the request's path or Host header, for a
// proxy that should expose nothing else. The cfg.Listen server comes first.
// On failure, listen closes any listener it opened.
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
