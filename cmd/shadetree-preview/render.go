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
	"strings"
	"time"

	"github.com/nugget/shadetree/internal/preview"
)

func handler(logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	slot := make(chan struct{}, 1)
	mux.HandleFunc("POST /render/{size}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		size, err := strconv.Atoi(r.PathValue("size"))
		view := preview.View{Size: size, Page: 1}
		if r.URL.RawQuery != "" {
			value, found := strings.CutPrefix(r.URL.RawQuery, "page=")
			page, ok := preview.ParsePage(value)
			if !found || !ok || size == preview.Thumbnail {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			view.Page = page
		}
		if err != nil || !view.Valid() || strconv.Itoa(size) != r.PathValue("size") ||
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
		img, status := render(r.Context(), http.MaxBytesReader(w, r.Body, preview.MaxOriginal), view, logger)
		if status != http.StatusOK {
			if status >= 500 {
				logger.WarnContext(r.Context(), "preview generation failed", "status", status)
			}
			w.WriteHeader(status)
			return
		}
		if img.Pages > 0 {
			w.Header().Set(preview.PageHeader, strconv.Itoa(img.Page))
			w.Header().Set(preview.PagesHeader, strconv.Itoa(img.Pages))
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Content-Length", strconv.Itoa(len(img.JPEG)))
		if _, err := w.Write(img.JPEG); err != nil && r.Context().Err() == nil {
			logger.WarnContext(r.Context(), "write preview failed")
		}
	})
	return mux
}

// A fresh process bounds the lifetime of decoder state. Temporary names
// and every command option are independent of the original file name.
func render(ctx context.Context, body io.Reader, view preview.View, logger *slog.Logger) (*preview.Image, int) {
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
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var img preview.Image
	source := "original"
	if preview.IsPDF(head) {
		if view.Size != preview.Thumbnail {
			pages, status := pageCount(ctx, dir)
			if status != http.StatusOK {
				return nil, status
			}
			if view.Page > pages {
				return nil, http.StatusUnprocessableEntity
			}
			img.Page, img.Pages = view.Page, pages
			source += "[page=" + strconv.Itoa(view.Page-1) + "]"
		}
	} else if view.Page != 1 || view.Size == preview.Zoom {
		return nil, http.StatusUnprocessableEntity
	}
	args := []string{"thumbnail", source, "image.jpg[Q=85,keep=none,background=255]", strconv.Itoa(view.Size), "--fail-on", "error"}
	// Rasterize PDF pages at the requested size, even above 72 dpi.
	if !preview.IsPDF(head) {
		args = append(args, "--size", "down")
	}
	// #nosec G204 -- fixed executable, validated numeric options and fixed file names.
	cmd := exec.CommandContext(ctx, "/usr/bin/vips", args...)
	cmd.Dir = dir
	if err := cmd.Run(); err != nil {
		return nil, decoderStatus(ctx, err)
	}
	info, err := root.Stat("image.jpg")
	if err != nil || info.Size() < 1 || info.Size() > preview.MaxJPEG {
		return nil, http.StatusInternalServerError
	}
	data, err := root.ReadFile("image.jpg")
	if err != nil {
		return nil, http.StatusInternalServerError
	}
	img.JPEG = data
	return &img, http.StatusOK
}

// Use the native loader for the document count rather than trusting the
// PDF catalog or attempting to load every page into one image.
func pageCount(ctx context.Context, dir string) (int, int) {
	cmd := exec.CommandContext(ctx, "/usr/bin/vipsheader", "-f", "n-pages", "original")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return 0, decoderStatus(ctx, err)
	}
	pages, ok := preview.ParsePage(strings.TrimSpace(string(out)))
	if !ok {
		return 0, http.StatusUnprocessableEntity
	}
	return pages, http.StatusOK
}

func decoderStatus(ctx context.Context, err error) int {
	var exit *exec.ExitError
	if ctx.Err() == nil && errors.As(err, &exit) && exit.ExitCode() == 1 {
		return http.StatusUnprocessableEntity
	}
	return http.StatusServiceUnavailable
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
