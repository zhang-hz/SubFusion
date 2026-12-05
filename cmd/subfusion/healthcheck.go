package main

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// healthcheckEnvURL selects the endpoint probed by `subfusion healthcheck`.
const healthcheckEnvURL = "SUBFUSION_HEALTH_URL"

// defaultHealthcheckURL matches the documented listener: the server binds
// 0.0.0.0:8080 and the container probes itself over loopback.
const defaultHealthcheckURL = "http://127.0.0.1:8080/healthz"

// healthcheckTimeout bounds the whole probe so a container healthcheck reports
// a stalled endpoint quickly instead of hanging.
const healthcheckTimeout = 3 * time.Second

// runHealthcheck implements `subfusion healthcheck`, the Docker HEALTHCHECK
// entrypoint: one GET to SUBFUSION_HEALTH_URL (default
// http://127.0.0.1:8080/healthz) exits 0 for a 2xx response and 1 otherwise.
// The URL value and response body are never printed: the probe URL may carry
// deployment credentials and the exit code is the only health signal Docker
// needs. It writes no files, so it also works under a read-only rootfs.
func runHealthcheck(args []string, stdout, stderr io.Writer, env []string) int {
	jsonOutput := false
	for _, arg := range args {
		switch arg {
		case "--json":
			jsonOutput = true
		default:
			return usageError(stderr, "healthcheck", "unexpected argument "+arg)
		}
	}
	target := healthcheckURL(env)
	parsed, err := url.Parse(target)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		fmt.Fprintf(stderr, "subfusion healthcheck: %s must be an absolute http(s) URL\n", healthcheckEnvURL)
		return exitFailure
	}
	client := &http.Client{Timeout: healthcheckTimeout}
	response, err := client.Get(target)
	if err != nil {
		fmt.Fprintln(stderr, "subfusion healthcheck: health endpoint is unreachable")
		return exitFailure
	}
	defer func() { _ = response.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	if response.StatusCode < 200 || response.StatusCode > 299 {
		fmt.Fprintf(stderr, "subfusion healthcheck: health endpoint returned HTTP %d\n", response.StatusCode)
		return exitFailure
	}
	if jsonOutput {
		_, _ = io.WriteString(stdout, "{\"status\":\"ok\"}\n")
	}
	return exitOK
}

// healthcheckURL returns the configured probe URL or the documented default.
func healthcheckURL(env []string) string {
	for _, entry := range env {
		key, value, ok := strings.Cut(entry, "=")
		if !ok || key != healthcheckEnvURL {
			continue
		}
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return defaultHealthcheckURL
}
