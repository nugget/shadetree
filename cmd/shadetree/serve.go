package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nugget/shadetree/internal/api"
	"github.com/nugget/shadetree/internal/database"
	"github.com/nugget/shadetree/internal/store"
)

func serve(ctx context.Context, logger *slog.Logger, getenv func(string) string) error {
	address := getenv("SHADETREE_LISTEN")
	if address == "" {
		address = "127.0.0.1:8080"
	}
	addr, err := netip.ParseAddrPort(address)
	if err != nil || !addr.Addr().IsLoopback() {
		return errors.New("SHADETREE_LISTEN requires a loopback IP address and port")
	}
	startup, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	db, err := openArchive(startup, readerURL, getenv(readerURL))
	if err != nil {
		return err
	}
	defer db.Close()
	if err := database.RequireCurrent(startup, db); err != nil {
		return err
	}
	if err := store.CheckReader(startup, db); err != nil {
		return err
	}
	var writer *pgxpool.Pool
	if raw := getenv(writerURL); raw != "" {
		writer, err = openArchive(startup, writerURL, raw)
		if err != nil {
			return err
		}
		defer writer.Close()
		if err := database.RequireCurrent(startup, writer); err != nil {
			return err
		}
		if err := store.CheckWriter(startup, db, writer); err != nil {
			return err
		}
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(startup, "tcp", addr.String())
	if err != nil {
		return fmt.Errorf("listen on loopback: %w", err)
	}
	cancel()
	logger.InfoContext(ctx, "listening", "address", ln.Addr().String())
	return runServer(ctx, ln, api.New(db, writer, logger), logger)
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
		BaseContext:       func(net.Listener) context.Context { return ctx },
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
