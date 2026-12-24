package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"time"

	"github.com/nugget/shadetree/internal/preview"
)

func handler(logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	slot := make(chan struct{}, 1)
	mux.HandleFunc("POST /render/{size}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var size int
		switch r.PathValue("size") {
		case strconv.Itoa(preview.Thumbnail):
			size = preview.Thumbnail
		case strconv.Itoa(preview.Detail):
			size = preview.Detail
		default:
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.URL.RawQuery != "" ||
			r.Header.Get("Content-Type") != "application/octet-stream" || r.Header.Get("Content-Encoding") != "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.ContentLength > preview.MaxOriginal {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		select {
		case slot <- struct{}{}:
			defer func() { <-slot }()
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		data, status := render(r.Context(), http.MaxBytesReader(w, r.Body, preview.MaxOriginal), size, logger)
		if status != http.StatusOK {
			if status >= 500 {
				logger.WarnContext(r.Context(), "preview generation failed", "status", status)
			}
			w.WriteHeader(status)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		if _, err := w.Write(data); err != nil && r.Context().Err() == nil {
			logger.WarnContext(r.Context(), "write preview failed")
		}
	})
	return mux
}

// A fresh process bounds the lifetime of decoder state. Temporary names
// and every command option are independent of the original file name.
func render(ctx context.Context, body io.Reader, size int, logger *slog.Logger) ([]byte, int) {
	dir, err := os.MkdirTemp("", "render-")
	if err != nil {
		return nil, http.StatusInternalServerError
	}
	defer func() {
		if err := os.RemoveAll(dir); err != nil {
			logger.ErrorContext(ctx, "remove preview workspace failed")
		}
	}()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, http.StatusInternalServerError
	}
	defer func() {
		if err := root.Close(); err != nil {
			logger.ErrorContext(ctx, "close preview workspace failed")
		}
	}()
	head, status := save(body, root)
	if status != http.StatusOK {
		return nil, status
	}
	args := []string{"thumbnail", "original", "image.jpg[Q=85,keep=none,background=255]", strconv.Itoa(size), "--fail-on", "error"}
	// Rasterize PDF page one at the requested size, even above 72 dpi.
	if !bytes.HasPrefix(head, []byte("%PDF-")) {
		args = append(args, "--size", "down")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// #nosec G204 -- fixed executable, two permitted sizes and fixed file names.
	cmd := exec.CommandContext(ctx, "/usr/bin/vips", args...)
	cmd.Dir = dir
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if ctx.Err() != nil || !errors.As(err, &exit) || exit.ExitCode() != 1 {
			return nil, http.StatusServiceUnavailable
		}
		return nil, http.StatusUnprocessableEntity
	}
	info, err := root.Stat("image.jpg")
	if err != nil || info.Size() < 1 || info.Size() > preview.MaxJPEG {
		return nil, http.StatusInternalServerError
	}
	data, err := root.ReadFile("image.jpg")
	if err != nil {
		return nil, http.StatusInternalServerError
	}
	return data, http.StatusOK
}

func save(body io.Reader, root *os.Root) ([]byte, int) {
	head, err := io.ReadAll(io.LimitReader(body, 512))
	if err != nil {
		return nil, http.StatusBadRequest
	}
	if !preview.Supported(head) {
		return nil, http.StatusUnprocessableEntity
	}
	file, err := root.OpenFile("original", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, http.StatusInternalServerError
	}
	_, copyErr := io.Copy(file, io.MultiReader(bytes.NewReader(head), body))
	if err := file.Close(); err != nil {
		return nil, http.StatusInternalServerError
	}
	var large *http.MaxBytesError
	if errors.As(copyErr, &large) {
		return nil, http.StatusRequestEntityTooLarge
	}
	if copyErr != nil {
		return nil, http.StatusInternalServerError
	}
	return head, http.StatusOK
}
