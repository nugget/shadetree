package requestlog

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"
	"time"
)

func TestRequestLogger(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	base := slog.New(slog.NewJSONHandler(&buf, nil)).With("component", "test")
	if Logger(t.Context(), base) != base {
		t.Fatal("changed the injected logger outside a request")
	}
	const route = "GET /items/{id}"
	ctx, id := Start(t.Context(), base, route)
	first, cancel := WithTimeout(ctx, time.Minute)
	defer cancel()
	second, release := WithTimeout(first, time.Hour)
	defer release()
	parent, _ := first.Deadline()
	if end, ok := second.Deadline(); !ok || !end.Equal(parent) {
		t.Fatal("extended the parent deadline")
	}
	cancel()
	if second.Err() != context.Canceled || ctx.Err() != nil {
		t.Fatal("did not preserve cancellation boundaries")
	}
	for _, current := range []context.Context{ctx, first, second} {
		buf.Reset()
		Logger(current, base).WarnContext(current, "test")
		var event map[string]any
		if err := json.Unmarshal(buf.Bytes(), &event); err != nil || event["component"] != "test" ||
			event["request_id"] != id || id == "" || event["route"] != route || event["elapsed_ms"] == nil {
			t.Fatalf("missing request fields: %v", event)
		}
		if current == ctx && event["budget_ms"] != nil {
			t.Fatal("child timer leaked to parent")
		}
		if current != ctx {
			if ms, ok := event["budget_ms"].(float64); !ok || ms > 60_000 || ms < 0 || event["budget_elapsed_ms"] == nil {
				t.Fatalf("incorrect budget: %v", event)
			}
		}
	}
}
