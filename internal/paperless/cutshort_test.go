package paperless

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestBodiesThatEndOnceTheirRequestEndsAreCutShort checks that a body that
// ends cleanly once its request's context is done fails with the context's
// error. net/http can deliver a body that a request's own deadline or
// cancellation cut short as one that ended, so that end can't be trusted.
func TestBodiesThatEndOnceTheirRequestEndsAreCutShort(t *testing.T) {
	t.Parallel()
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	late, stop := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer stop()
	tests := []struct {
		name string
		ctx  context.Context
		want error
	}{
		{name: "a live request", ctx: t.Context()},
		{name: "a canceled request", ctx: canceled, want: context.Canceled},
		{name: "a request past its time", ctx: late, want: context.DeadlineExceeded},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			request := httptest.NewRequestWithContext(test.ctx, http.MethodGet, "https://paperless.example.net/", nil)

			response := &http.Response{Body: io.NopCloser(strings.NewReader(`{"count":`)), ContentLength: -1, Request: request}
			body, err := readCapped(response, 1024)
			if !errors.Is(err, test.want) || (test.want == nil && string(body) != `{"count":`) {
				t.Errorf("readCapped() = %q, %v; want the body, or an error wrapping %v", body, err, test.want)
			}

			original := &Original{id: 7, body: io.NopCloser(strings.NewReader("%PDF-")), cancel: func() {}, request: request, left: 1024}
			got, err := io.ReadAll(original)
			if !errors.Is(err, test.want) || (test.want == nil && string(got) != "%PDF-") {
				t.Errorf("reading the original = %q, %v; want the bytes, or an error wrapping %v", got, err, test.want)
			}
			if test.want != nil && err != nil && !strings.Contains(err.Error(), "document 7") {
				t.Errorf("reading the original error = %v, want one that names the document", err)
			}
		})
	}
}
