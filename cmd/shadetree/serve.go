package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/nugget/shadetree/internal/api"
	"github.com/nugget/shadetree/internal/buildinfo"
	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/preview"
	"github.com/nugget/shadetree/internal/store"
)

func listenAddress(getenv func(string) string) (netip.AddrPort, error) {
	address := getenv("SHADETREE_LISTEN")
	if address == "" {
		address = "127.0.0.1:8080"
	}
	addr, err := netip.ParseAddrPort(address)
	if err != nil || addr.Addr().Zone() != "" || (!addr.Addr().IsLoopback() && !addr.Addr().IsUnspecified()) {
		return netip.AddrPort{}, errors.New("SHADETREE_LISTEN requires a loopback or wildcard IP address and port")
	}
	return addr, nil
}

// Probe the running server through its own pool. Never send a local
// health check through an environment proxy or follow a redirect.
func health(ctx context.Context, getenv func(string) string) error {
	addr, err := listenAddress(getenv)
	if err != nil {
		return err
	}
	if addr.Addr().IsUnspecified() {
		ip := netip.IPv6Loopback()
		if addr.Addr().Is4() {
			ip = netip.MustParseAddr("127.0.0.1")
		}
		addr = netip.AddrPortFrom(ip, addr.Port())
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr.String()+"/healthz", nil)
	if err != nil {
		return fmt.Errorf("build local health check: %w", err)
	}
	transport := &http.Transport{DisableKeepAlives: true}
	resp, err := transport.RoundTrip(req)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("local health check failed: %w", ctx.Err())
		}
		return errors.New("local health check failed")
	}
	if err := resp.Body.Close(); err != nil {
		return errors.New("close health response failed")
	}
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("local health check returned HTTP %d", resp.StatusCode)
	}
	return nil
}

// Name the build before any check that can refuse startup, so a failed
// deploy's logs say which binary failed.
func serverLogger(ctx context.Context, stderr io.Writer, setting string) (*slog.Logger, error) {
	level := slog.LevelInfo
	var err error
	switch strings.ToLower(setting) {
	case "", "info":
	case "debug":
		level = slog.LevelDebug
	default:
		err = errors.New("SHADETREE_LOG_LEVEL must be info or debug")
	}
	logger := jsonLogger(stderr, level)
	logger.InfoContext(ctx, "starting", "build", buildinfo.Read(), "log_level", level.String())
	return logger, err
}

func serve(ctx context.Context, logger *slog.Logger, getenv func(string) string, autoMigrate bool) error {
	addr, err := listenAddress(getenv)
	if err != nil {
		return err
	}
	setting := getenv("SHADETREE_GUEST_ACCESS")
	if setting != "" && setting != "disabled" && setting != "enabled" {
		return errors.New("SHADETREE_GUEST_ACCESS must be enabled or disabled")
	}
	guests := setting == "enabled"
	site, err := webSite(getenv)
	if err != nil {
		return err
	}
	previews, err := preview.New(getenv("SHADETREE_PREVIEW_URL"))
	if err != nil {
		return err
	}
	timeout := 10 * time.Second
	if autoMigrate {
		timeout = time.Minute
	}
	startup, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	db, err := openArchive(startup, getenv(databaseURL))
	if err != nil {
		return err
	}
	defer db.Close()
	if err := database.CheckLogin(startup, db); err != nil {
		return err
	}
	if autoMigrate {
		if err := database.Migrate(startup, db, logger); err != nil {
			return err
		}
	}
	if err := database.RequireCurrent(startup, db); err != nil {
		return err
	}
	if err := store.CheckAccess(startup, db); err != nil {
		return err
	}
	if guests {
		ok, err := store.GuestAuthorized(startup, db)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("guest access has not been authorized for this installation")
		}
		logger.WarnContext(ctx, "guest access enabled", "unrestricted_fleet_reads", true)
	}
	var lc net.ListenConfig
	// Go's "tcp" listener can expose both families for a wildcard bind.
	network := "tcp6"
	if addr.Addr().Unmap().Is4() {
		network = "tcp4"
	}
	ln, err := lc.Listen(startup, network, addr.String())
	if err != nil {
		return fmt.Errorf("listen for HTTP: %w", err)
	}
	cancel()
	logger.InfoContext(ctx, "listening", "address", ln.Addr().String())
	return runServer(ctx, ln, api.NewWithPreviews(db, logger, site, previews, guests), logger)
}

// net/http diagnostics can include raw request details and panic values.
type serverLog struct{ logger *slog.Logger }

func (l serverLog) Write(p []byte) (int, error) {
	l.logger.Error("HTTP server error")
	return len(p), nil
}

func runServer(ctx context.Context, ln net.Listener, handler http.Handler, logger *slog.Logger) error {
	srv := &http.Server{
		Handler:           handler,
		BaseContext:       func(net.Listener) context.Context { return api.WithServerShutdown(ctx) },
		ErrorLog:          log.New(serverLog{logger}, "", 0),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	select {
	case err := <-done:
		return errors.Join(fmt.Errorf("serve API: %w", err), srv.Close())
	case <-ctx.Done():
		logger.InfoContext(ctx, "shutting down")
	}
	// The parent has canceled request work. Give active connections a
	// bounded interval to close before releasing the database pool.
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	err := srv.Shutdown(cleanup)
	if err != nil {
		err = errors.Join(fmt.Errorf("shut down API: %w", err), srv.Close())
	}
	if serveErr := <-done; !errors.Is(serveErr, http.ErrServerClosed) {
		return errors.Join(err, fmt.Errorf("serve API: %w", serveErr))
	}
	return err
}
