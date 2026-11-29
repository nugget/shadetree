package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/nugget/shadetree/internal/config"
)

// healthCheckTimeout bounds `health` from start to finish. It is longer than
// the 2-second database check behind GET /healthz, so the server always
// answers in time, and shorter than the 5-second timeout the deployment stack
// gives each health check.
const healthCheckTimeout = 4 * time.Second

// health runs `health`: it asks the server that `serve` runs on
// SHADETREE_LISTEN for GET /healthz and succeeds only when the answer is 200,
// writing "ok" to output. It loads serve's settings through
// [config.LoadServe], so it checks the address serve listens on and refuses
// any setting that serve would refuse, but uses only the listen address.
func health(ctx context.Context, output io.Writer, getenv func(string) string) error {
	cfg, err := config.LoadServe(getenv)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, healthCheckTimeout)
	defer cancel()
	url := "http://" + cfg.Listen + "/healthz"
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("health check: %w", err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return fmt.Errorf("health check: %w", err)
	}
	status := response.StatusCode
	answer := response.Status
	if err := response.Body.Close(); err != nil {
		return fmt.Errorf("health check: close response: %w", err)
	}
	if status != http.StatusOK {
		return errors.New("health check: " + url + " answered " + answer)
	}
	if _, err := fmt.Fprintln(output, "ok"); err != nil {
		return fmt.Errorf("write health: %w", err)
	}
	return nil
}
