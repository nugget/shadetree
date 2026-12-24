// Command shadetree-preview renders private archive previews in a separate
// container. Expose it only to Shadetree on an isolated network.
package main

import (
	"context"
	"errors"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := runme(ctx, os.Stdout, os.Stderr, os.Args[1:], os.Getenv)
	stop()
	if err != nil {
		os.Exit(1)
	}
}

func runme(ctx context.Context, _ io.Writer, stderr io.Writer, args []string, getenv func(string) string) error {
	logger := slog.New(slog.NewJSONHandler(stderr, nil))
	addr := getenv("SHADETREE_PREVIEW_LISTEN")
	if addr == "" {
		addr = "127.0.0.1:8081"
	}
	if len(args) != 0 || (addr != "127.0.0.1:8081" && addr != "0.0.0.0:8081") {
		logger.ErrorContext(ctx, "invalid renderer configuration")
		return errors.New("invalid renderer configuration")
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           handler(logger),
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ErrorLog:          log.New(io.Discard, "", 0),
		ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout:       8 * time.Second,
		WriteTimeout:      20 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    8 << 10,
	}
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServe() }()
	select {
	case err := <-done:
		logger.ErrorContext(ctx, "renderer stopped unexpectedly")
		return err
	case <-ctx.Done():
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
	defer cancel()
	err := srv.Shutdown(cleanup)
	if err != nil {
		err = errors.Join(err, srv.Close())
	}
	if serveErr := <-done; !errors.Is(serveErr, http.ErrServerClosed) {
		err = errors.Join(err, serveErr)
	}
	if err != nil {
		logger.ErrorContext(ctx, "renderer shutdown failed")
	}
	return err
}
