package validate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"subfusion/internal/domain"
)

// mihomoRunner is the fixed, non-shell execution boundary around `mihomo -t`.
// It probes and caches the binary version once per path, writes each candidate
// to a 0600 temporary file, enforces the configured timeout and kills the whole
// process group on expiry so no child survives a validation run.
const (
	// successMarker is printed by mihomo after a successful `-t` parse.
	successMarker = "test is successful"
	// maxOutputBytes bounds the captured output that travels in diagnostics.
	maxOutputBytes = 8192
	// maxErrorLines bounds the number of error lines copied into hints.
	maxErrorLines = 20
	// versionProbeTimeout bounds the one-time `-v` probe.
	versionProbeTimeout = 5 * time.Second
)

// probeState caches the version result of one binary path.
type probeState struct {
	version string
	err     error
}

// Runner executes mihomo validation runs. It is safe for concurrent use.
type Runner struct {
	binaryPath string
	geodataDir string
	tempDir    string
	timeout    time.Duration
	minVersion [3]int

	mu     sync.Mutex
	probes map[string]probeState
}

// NewRunner returns a runner for one binary/geodata configuration.
func NewRunner(cfg Config) *Runner {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	minVersion := parseVersion(cfg.MinVersion)
	if minVersion == ([3]int{}) {
		minVersion = parseVersion(DefaultMinVersion)
	}
	return &Runner{
		binaryPath: strings.TrimSpace(cfg.BinaryPath),
		geodataDir: strings.TrimSpace(cfg.GeodataDir),
		tempDir:    strings.TrimSpace(cfg.TempDir),
		timeout:    timeout,
		minVersion: minVersion,
		probes:     make(map[string]probeState),
	}
}

// Check runs `mihomo -t -d <geodata> -f <temp>` on one configuration document.
// It returns the observed result and MIMO_* diagnostics. The returned error is
// reserved for context cancellation.
func (r *Runner) Check(ctx context.Context, config []byte) (MihomoResult, domain.Diagnostics) {
	result := MihomoResult{}
	if err := ctx.Err(); err != nil {
		return result, nil
	}
	if r == nil || r.binaryPath == "" {
		return result, domain.Diagnostics{mihomoDiag(codeMihomoBinary,
			"mihomo binary path is not configured",
			"configure mihomo_binary", "")}
	}
	version, versionDiags := r.probeVersion(ctx)
	if ctx.Err() != nil {
		return result, nil
	}
	result.Version = version
	if versionDiags.HasErrors() {
		return result, versionDiags
	}
	if diags := r.checkGeodata(); diags.HasErrors() {
		return result, diags
	}
	tempPath, err := r.writeTempConfig(config)
	if err != nil {
		return result, domain.Diagnostics{mihomoDiag(codeMihomoBinary,
			"cannot write the temporary validation configuration",
			"ensure the data directory temp path is writable", err.Error())}
	}
	defer os.Remove(tempPath)

	args := []string{"-t"}
	if r.geodataDir != "" {
		args = append(args, "-d", r.geodataDir)
	}
	args = append(args, "-f", tempPath)
	output, exitCode, timedOut, startErr := r.run(ctx, r.timeout, args...)
	if ctx.Err() != nil {
		return result, nil
	}
	result.ExitCode = exitCode
	result.TimedOut = timedOut
	result.Stderr = truncate(output, maxOutputBytes)

	if timedOut {
		return result, domain.Diagnostics{mihomoDiag(codeMihomoTimeout,
			fmt.Sprintf("mihomo -t did not finish within %s", r.timeout),
			"raise mihomo_timeout_ms or simplify the configuration", firstErrorLines(output))}
	}
	if startErr != nil {
		return result, domain.Diagnostics{mihomoDiag(codeMihomoBinary,
			"cannot execute the mihomo validation binary",
			"check the mihomo_binary setting and file permissions", startErr.Error())}
	}
	if exitCode == 0 && strings.Contains(output, successMarker) {
		return result, nil
	}
	diags := domain.Diagnostics{mihomoDiag(codeMihomoExit,
		fmt.Sprintf("mihomo -t rejected the configuration (exit code %d)", exitCode),
		"fix the reported configuration error", firstErrorLines(output))}
	if looksLikeGeodataFailure(output) {
		diags = append(diags, mihomoDiag(codeMihomoGeodata,
			"mihomo could not load the configured geodata",
			"provide GeoSite.dat/geoip.metadb in geodata_dir", firstErrorLines(output)))
	}
	return result, diags
}

// checkGeodata enforces the deployment contract that the geodata directory is
// pre-provisioned. mihomo would otherwise try to download GeoSite/GeoIP data
// during `-t`, making validation depend on network access.
func (r *Runner) checkGeodata() domain.Diagnostics {
	if r.geodataDir == "" {
		return nil
	}
	info, err := os.Stat(r.geodataDir)
	if err != nil || !info.IsDir() {
		return domain.Diagnostics{mihomoDiag(codeMihomoGeodata,
			"the configured mihomo geodata directory does not exist",
			"provision GeoSite.dat/geoip.metadb in the geodata directory", r.geodataDir)}
	}
	entries, err := os.ReadDir(r.geodataDir)
	if err != nil {
		return domain.Diagnostics{mihomoDiag(codeMihomoGeodata,
			"the configured mihomo geodata directory cannot be read",
			"check the geodata directory permissions", r.geodataDir)}
	}
	if len(entries) == 0 {
		return domain.Diagnostics{mihomoDiag(codeMihomoGeodata,
			"the configured mihomo geodata directory is empty",
			"provision GeoSite.dat/geoip.metadb in the geodata directory", r.geodataDir)}
	}
	return nil
}

// probeVersion executes `mihomo -v` once per binary path and enforces the
// documented minimum version.
func (r *Runner) probeVersion(ctx context.Context) (string, domain.Diagnostics) {
	r.mu.Lock()
	if state, ok := r.probes[r.binaryPath]; ok {
		r.mu.Unlock()
		if state.err != nil {
			return state.version, domain.Diagnostics{mihomoDiag(codeMihomoBinary,
				"cannot determine the mihomo version",
				"check the mihomo_binary setting", state.err.Error())}
		}
		return state.version, nil
	}
	r.mu.Unlock()

	timeout := r.timeout
	if timeout > versionProbeTimeout {
		timeout = versionProbeTimeout
	}
	output, _, timedOut, startErr := r.run(ctx, timeout, "-v")
	state := probeState{}
	var diag *domain.Diagnostic
	switch {
	case ctx.Err() != nil:
		return "", nil
	case timedOut:
		state.err = fmt.Errorf("version probe timed out")
		diag = ptrDiag(mihomoDiag(codeMihomoVersion,
			"mihomo -v did not finish in time", "check the mihomo_binary setting", ""))
	case startErr != nil:
		state.err = startErr
		diag = ptrDiag(mihomoDiag(codeMihomoBinary,
			"cannot execute the mihomo validation binary", "check the mihomo_binary setting", startErr.Error()))
	default:
		version := parseMihomoVersion(output)
		if version == "" {
			state.err = fmt.Errorf("cannot parse the mihomo version from -v output")
			diag = ptrDiag(mihomoDiag(codeMihomoVersion,
				"cannot parse the mihomo version",
				"use a mihomo v1.19.20+ build", firstErrorLines(output)))
			break
		}
		state.version = version
		if compareVersion(parseVersion(version), r.minVersion) < 0 {
			diag = ptrDiag(mihomoDiag(codeMihomoVersion,
				fmt.Sprintf("mihomo %s is older than the required v%s", version, formatVersion(r.minVersion)),
				"upgrade the mihomo validation binary", ""))
		}
	}
	r.mu.Lock()
	r.probes[r.binaryPath] = state
	r.mu.Unlock()
	if diag != nil {
		return state.version, domain.Diagnostics{*diag}
	}
	return state.version, nil
}

// writeTempConfig writes one candidate document to a unique 0600 file in the
// configured temporary directory.
func (r *Runner) writeTempConfig(data []byte) (string, error) {
	dir := r.tempDir
	if dir == "" {
		dir = os.TempDir()
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(dir, "subfusion-validate-*.yaml")
	if err != nil {
		return "", err
	}
	path := file.Name()
	cleanup := func() {
		file.Close()
		os.Remove(path)
	}
	if err := file.Chmod(0o600); err != nil {
		cleanup()
		return "", err
	}
	if _, err := file.Write(data); err != nil {
		cleanup()
		return "", err
	}
	if err := file.Close(); err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
}

// run executes the binary without a shell. On timeout the whole process group is
// killed, so helper processes cannot outlive the validation run. It returns the
// combined output, the exit code (-1 for a start failure), whether the run timed
// out and the start error.
func (r *Runner) run(ctx context.Context, timeout time.Duration, args ...string) (string, int, bool, error) {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, r.binaryPath, args...)
	cmd.Env = []string{
		"HOME=" + os.Getenv("HOME"),
		"PATH=/usr/local/bin:/usr/bin:/bin",
		"TMPDIR=" + os.TempDir(),
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
	cmd.WaitDelay = 2 * time.Second

	err := cmd.Run()
	captured := output.String()
	timedOut := errors.Is(runCtx.Err(), context.DeadlineExceeded)
	exitCode := 0
	startErr := error(nil)
	switch {
	case err == nil:
	case timedOut:
		exitCode = -1
	default:
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			// The process could not be started (missing binary, permissions).
			exitCode = -1
			startErr = err
		}
	}
	return captured, exitCode, timedOut, startErr
}

// parseMihomoVersion extracts the semantic version from `mihomo -v` output.
func parseMihomoVersion(output string) string {
	match := versionPattern.FindStringSubmatch(output)
	if len(match) < 4 {
		return ""
	}
	return match[1] + "." + match[2] + "." + match[3]
}

// versionPattern matches "v1.19.34" in the mihomo version banner.
var versionPattern = regexp.MustCompile(`v(\d+)\.(\d+)\.(\d+)`)

// parseVersion parses "1.2.3" or "v1.2.3" into a comparable tuple.
func parseVersion(version string) [3]int {
	version = strings.TrimPrefix(strings.TrimSpace(version), "v")
	parts := strings.Split(version, ".")
	var out [3]int
	for i := 0; i < len(parts) && i < 3; i++ {
		value, err := strconv.Atoi(parts[i])
		if err != nil {
			return [3]int{}
		}
		out[i] = value
	}
	return out
}

// compareVersion compares two version tuples.
func compareVersion(a, b [3]int) int {
	for i := 0; i < 3; i++ {
		if a[i] < b[i] {
			return -1
		}
		if a[i] > b[i] {
			return 1
		}
	}
	return 0
}

// formatVersion renders a version tuple as "1.2.3".
func formatVersion(version [3]int) string {
	return fmt.Sprintf("%d.%d.%d", version[0], version[1], version[2])
}

// mihomoDiag builds one MIMO_* diagnostic.
func mihomoDiag(code domain.DiagnosticCode, message, hint, detail string) domain.Diagnostic {
	if detail != "" {
		if hint != "" {
			hint += ": "
		}
		hint += detail
	}
	return domain.Diagnostic{
		Severity: domain.SeverityError,
		Code:     code,
		Scope:    domain.ScopeRender,
		Message:  message,
		Hint:     hint,
	}
}

// ptrDiag returns a pointer to one diagnostic.
func ptrDiag(diag domain.Diagnostic) *domain.Diagnostic { return &diag }

// firstErrorLines extracts up to maxErrorLines output lines that look like
// validation errors.
func firstErrorLines(output string) string {
	var lines []string
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		if !strings.Contains(lower, "error") && !strings.Contains(lower, "failed") &&
			!strings.Contains(lower, "invalid") && !strings.Contains(lower, "not found") {
			continue
		}
		lines = append(lines, line)
		if len(lines) >= maxErrorLines {
			break
		}
	}
	if len(lines) == 0 {
		return ""
	}
	joined := strings.Join(lines, " | ")
	return truncate(joined, maxOutputBytes)
}

// looksLikeGeodataFailure reports whether the mihomo output points at a geodata
// load failure.
func looksLikeGeodataFailure(output string) bool {
	lower := strings.ToLower(output)
	if !strings.Contains(lower, "geosite") && !strings.Contains(lower, "geoip") && !strings.Contains(lower, "geodata") {
		return false
	}
	for _, marker := range []string{"no such file", "not found", "failed to load", "cannot load", "cannot open", "load geodata", "missing"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// truncate bounds a string to max bytes.
func truncate(value string, max int) string {
	if len(value) <= max {
		return value
	}
	return value[:max] + "…(truncated)"
}
