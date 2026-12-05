#!/usr/bin/env bash
# Single verification entry point for SubFusion.
#
# Runs the documented baseline from docs/testing.md in one pass and prints one
# PASS/FAIL line per step. Steps are independent unless noted, so the report
# covers the whole baseline even when an earlier step fails; the process exits
# non-zero if any step failed. This is the gate the single CI workflow runs.
#
# Environment:
#   MIHOMO_BIN    mihomo validation binary (default: /tmp/mihomo)
#   MIHOMO_HOME   pre-provisioned geodata directory (default: /tmp/mihomo-home)
#
# The geodata directory must already contain GeoSite.dat and geoip.metadb;
# providing it keeps `mihomo -t` offline (see scripts/mihomo-check.sh).
#
# `set -e` is intentionally not enabled: every step runs and reports its own
# result instead of stopping at the first failure.
set -uo pipefail

script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
repo_root=$(cd -- "$script_dir/.." && pwd)
cd "$repo_root" || {
	printf 'check: cannot enter repository root %s\n' "$repo_root" >&2
	exit 1
}

log_dir=$(mktemp -d "${TMPDIR:-/tmp}/subfusion-check.XXXXXX") || {
	printf 'check: cannot create a temporary log directory\n' >&2
	exit 1
}
cleanup() {
	if [[ -n ${log_dir:-} && -d $log_dir ]]; then
		rm -rf -- "$log_dir"
	fi
}
trap cleanup EXIT

passed=0
failed=0
skipped=0
results=()

pass() {
	passed=$((passed + 1))
	results+=("PASS  $1")
	printf '[PASS] %s\n' "$1"
}

fail() {
	failed=$((failed + 1))
	results+=("FAIL  $1")
	printf '[FAIL] %s\n' "$1"
}

skip() {
	skipped=$((skipped + 1))
	results+=("SKIP  $1")
	printf '[SKIP] %s\n' "$1"
}

# run_step runs one labeled command, captures its combined output and prints it
# only when the command fails. Returns the command status.
run_step() {
	local label=$1
	shift
	local log="$log_dir/step-$((passed + failed + skipped)).log"
	printf '\n== %s\n' "$label"
	if "$@" >"$log" 2>&1; then
		pass "$label"
		return 0
	fi
	printf '%s output:\n' "$label"
	cat "$log"
	fail "$label"
	return 1
}

# step_gofmt fails when gofmt lists unformatted files; the list is the evidence.
step_gofmt() {
	local out
	if ! out=$(gofmt -l . 2>&1); then
		printf '%s\n' "$out"
		return 1
	fi
	if [[ -n $out ]]; then
		printf 'gofmt reported unformatted files:\n%s\n' "$out"
		return 1
	fi
}

# step_web_static enforces the AntD-only UI contract from
# docs/architecture/web-ui.md on the production sources under web/src:
# no project stylesheets, only the official reset.css import, no inline style
# attributes and no ProComponents/Tailwind/drag-and-drop/CSS-in-JS imports.
# The scan itself lives in scripts/check-web-static.mjs: it uses only the Node.js
# standard library, excludes test sources, and blanks comments/string contents so
# `style` variables and strings are not reported as inline styles.
step_web_static() {
	local src="$repo_root/web/src"
	if [[ ! -d $src ]]; then
		printf 'web/src not found\n'
		return 1
	fi
	node "$repo_root/scripts/check-web-static.mjs" "$src"
}

printf '== repository root: %s\n' "$repo_root"

run_step "gofmt -l ." step_gofmt
run_step "go vet ./..." go vet ./...
run_step "go test ./..." go test ./...
run_step "go test -race ./..." go test -race ./...

if [[ -d $repo_root/web ]]; then
	web_ready=0
	if run_step "pnpm --dir web install --frozen-lockfile" pnpm --dir web install --frozen-lockfile; then
		web_ready=1
	fi
	if ((web_ready)); then
		run_step "pnpm --dir web typecheck" pnpm --dir web typecheck
		run_step "pnpm --dir web lint" pnpm --dir web lint
		run_step "pnpm --dir web test" pnpm --dir web test
		run_step "pnpm --dir web build" pnpm --dir web build
	else
		skip "pnpm --dir web typecheck (install failed)"
		skip "pnpm --dir web lint (install failed)"
		skip "pnpm --dir web test (install failed)"
		skip "pnpm --dir web build (install failed)"
	fi
	run_step "web static constraints (AntD-only)" step_web_static
else
	skip "web checks (web/ not present)"
fi

run_step "mihomo -t testdata/expected/inline.yaml" \
	bash "$repo_root/scripts/mihomo-check.sh" testdata/expected/inline.yaml

printf '\n== summary\n'
for result in "${results[@]}"; do
	printf '%s\n' "$result"
done
printf '\n%d passed, %d failed, %d skipped\n' "$passed" "$failed" "$skipped"
if ((failed > 0)); then
	printf 'check.sh: FAILED\n'
	exit 1
fi
printf 'check.sh: all checks passed\n'
