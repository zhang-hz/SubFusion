#!/usr/bin/env bash
# Real HTTP end-to-end smoke test for SubFusion.
#
# Builds the real binary, starts `subfusion serve` on a random loopback port with
# a throw-away data directory and drives the documented HTTP surface with curl:
#
#   login + session cookie + CSRF
#   unauthenticated 401 / missing-CSRF 403
#   runtime settings (mihomo binary, geodata dir, public base URL)
#   two inline sources from testdata/fixtures
#   native routing from testdata/fixtures
#   inline profile -> refresh -> subscription -> `mihomo -t`
#   conditional subscription request (ETag -> 304)
#   provider profile -> main config with proxy-providers -> provider URL 200
#   second refresh invalidates the previous provider URL (404)
#   disabled profile: subscription/refresh 409, then re-enable and serve again
#
# Everything lives in a `mktemp -d` directory; the server process is stopped by
# the EXIT trap. No external network and no real airport subscription is needed:
# sources are inline fixtures and all HTTP endpoints are the local server.
#
# Usage:
#   bash scripts/e2e-smoke.sh
#
# Environment:
#   MIHOMO_BIN     mihomo validation binary (default: /tmp/mihomo)
#   MIHOMO_HOME    pre-provisioned geodata directory (default: /tmp/mihomo-home)
#   E2E_KEEP_TMP   set to 1 to keep the temporary directory (logs, generated YAML)
#
# The geodata directory must already contain GeoSite.dat and geoip.metadb so the
# `mihomo -t` runs stay offline (same contract as scripts/mihomo-check.sh).
set -euo pipefail

umask 077

script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
repo_root=$(cd -- "$script_dir/.." && pwd)

mihomo_bin="${MIHOMO_BIN:-/tmp/mihomo}"
mihomo_home="${MIHOMO_HOME:-/tmp/mihomo-home}"

usage() {
	cat <<'EOF'
usage: bash scripts/e2e-smoke.sh

Build the SubFusion binary, start a throw-away `serve` instance on a random
loopback port and verify the documented HTTP flows end to end.

Environment:
  MIHOMO_BIN     mihomo validation binary (default: /tmp/mihomo)
  MIHOMO_HOME    pre-provisioned geodata directory (default: /tmp/mihomo-home)
  E2E_KEEP_TMP   set to 1 to keep the temporary directory (logs, generated YAML)
EOF
}

case "${1:-}" in
-h | --help)
	usage
	exit 0
	;;
esac
if (($# > 0)); then
	usage >&2
	exit 2
fi

die() {
	printf 'e2e-smoke: %s\n' "$*" >&2
	exit 1
}

for tool in go curl python3; do
	command -v "$tool" >/dev/null 2>&1 || die "required tool not found: $tool"
done
[[ -x $mihomo_bin ]] || die "mihomo binary is not executable: $mihomo_bin (set MIHOMO_BIN)"
[[ -d $mihomo_home ]] || die "geodata directory not found: $mihomo_home (set MIHOMO_HOME)"
[[ -n $(ls -A "$mihomo_home") ]] || die "geodata directory is empty: $mihomo_home"
for fixture in vpn1.yaml vpn2.yaml native-routing.yaml; do
	[[ -f $repo_root/testdata/fixtures/$fixture ]] ||
		die "fixture not found: testdata/fixtures/$fixture"
done

tmp=$(mktemp -d "${TMPDIR:-/tmp}/subfusion-e2e.XXXXXX") || die "cannot create a temporary directory"

# Runtime state, deliberately empty until each phase fills it in.
server_pid=""
http_status=""
session_token=""
csrf_token=""
sub_token=""
admin_password=""
checks=0

cleanup() {
	set +e
	if [[ -n $server_pid ]] && kill -0 "$server_pid" 2>/dev/null; then
		kill "$server_pid" 2>/dev/null
		for _ in $(seq 1 100); do
			kill -0 "$server_pid" 2>/dev/null || break
			sleep 0.05
		done
		kill -9 "$server_pid" 2>/dev/null
		wait "$server_pid" 2>/dev/null
	fi
	if [[ -d $tmp ]]; then
		if [[ ${E2E_KEEP_TMP:-0} == 1 ]]; then
			printf 'e2e-smoke: kept temporary directory %s\n' "$tmp" >&2
		else
			rm -rf -- "$tmp"
		fi
	fi
}
trap 'exit_status=$?; cleanup; exit "$exit_status"' EXIT
trap 'exit 130' INT TERM

step() {
	printf '\n== %s\n' "$1"
}

pass() {
	checks=$((checks + 1))
	printf '[PASS] %s\n' "$1"
}

# redact_secrets holds every value that must never be printed: the generated
# password, the session/CSRF tokens and the subscription token. It is rebuilt
# before any diagnostic output so a response body can never leak a value the
# script has not parsed into a variable yet.
redact_secrets=()

# discover_token_values prints token-like values found in the last response so
# fail() can redact them even when the failing assertion ran before the script
# extracted the field (for example a settings response carrying subscription_token).
discover_token_values() {
	local file=$1
	python3 - "$file" <<'PY' 2>/dev/null || true
import re
import sys

try:
    text = open(sys.argv[1], encoding="utf-8", errors="replace").read()
except OSError:
    sys.exit(0)
patterns = (
    r'"subscription_token"\s*:\s*"([^"]+)"',
    r'"csrf_token"\s*:\s*"([^"]+)"',
    r'(?<=token=)[A-Za-z0-9_-]{16,}',
)
found = []
for pattern in patterns:
    found.extend(re.findall(pattern, text))
for value in found:
    print(value)
PY
}

build_redact_secrets() {
	local secret
	redact_secrets=()
	for secret in "$admin_password" "$session_token" "$csrf_token" "$sub_token"; do
		[[ -n $secret ]] && redact_secrets+=("$secret")
	done
	if [[ -f $tmp/body ]]; then
		while IFS= read -r secret; do
			[[ -n $secret ]] && redact_secrets+=("$secret")
		done < <(discover_token_values "$tmp/body")
	fi
}

# redact replaces every known secret before anything is printed. Password and
# token values never reach the terminal or a log file.
redact() {
	local output secret
	output=$(cat) || true
	for secret in "${redact_secrets[@]}"; do
		[[ -n $secret ]] || continue
		output=${output//"$secret"/<redacted>}
	done
	printf '%s\n' "$output"
}

# fail prints the last response and the server log (redacted), then exits non-zero.
fail() {
	local message=$1
	set +e
	build_redact_secrets
	printf '\n[FAIL] %s\n' "$message" >&2
	if [[ -n $http_status ]]; then
		printf 'HTTP status: %s\n' "$http_status" >&2
	fi
	if [[ -f $tmp/headers ]]; then
		printf 'response headers:\n' >&2
		redact <"$tmp/headers" | grep -iv '^set-cookie:' | head -n 20 >&2
	fi
	if [[ -f $tmp/body ]]; then
		printf 'response body:\n' >&2
		redact <"$tmp/body" | head -c 8000 >&2
		printf '\n' >&2
	fi
	if [[ -s $tmp/curl.err ]]; then
		printf 'curl stderr:\n' >&2
		redact <"$tmp/curl.err" >&2
	fi
	if [[ -f $tmp/serve.log ]]; then
		printf 'server log (tail):\n' >&2
		tail -n 80 "$tmp/serve.log" | redact >&2
	fi
	exit 1
}

# do_request METHOD PATH [JSON_BODY] [WITH_CSRF]
# Stores the body in $tmp/body, the raw headers in $tmp/headers, and sets
# http_status. The session cookie is sent explicitly because the documented
# cookie is Secure and curl's cookie jar would refuse to replay it over plain
# HTTP (production always terminates TLS in front of the service).
do_request() {
	local method=$1 path=$2 data=${3:-} with_csrf=${4:-0}
	local -a args=(-sS -X "$method" -D "$tmp/headers" -o "$tmp/body" -w '%{http_code}')
	args+=(-H 'Accept: application/json')
	if [[ -n $session_token ]]; then
		args+=(-H "Cookie: subfusion_session=${session_token}")
	fi
	if [[ $with_csrf == 1 ]]; then
		args+=(-H "X-CSRF-Token: ${csrf_token}")
	fi
	if [[ -n $data ]]; then
		args+=(-H 'Content-Type: application/json' --data-binary "$data")
	fi
	if ! http_status=$(curl "${args[@]}" "${base_url}${path}" 2>"$tmp/curl.err"); then
		fail "curl ${method} ${path} failed"
	fi
}

assert_status() {
	local want=$1 label=$2
	if [[ $http_status != "$want" ]]; then
		fail "${label}: expected HTTP ${want}, got ${http_status}"
	fi
}

# json_field prints the value at a dot-separated path of a JSON document.
# It exits non-zero (instead of printing a placeholder) when the path is absent.
json_field() {
	local path=$1 file=${2:-$tmp/body}
	python3 - "$file" "$path" <<'PY'
import json
import sys

try:
    with open(sys.argv[1], encoding="utf-8") as handle:
        value = json.load(handle)
except (OSError, ValueError):
    sys.exit(3)
for part in sys.argv[2].split("."):
    if not isinstance(value, dict) or part not in value:
        sys.exit(3)
    value = value[part]
if value is None:
    sys.exit(3)
if isinstance(value, bool):
    print("true" if value else "false")
elif isinstance(value, str):
    print(value)
elif isinstance(value, (int, float)):
    print(value)
else:
    print(json.dumps(value, ensure_ascii=False, sort_keys=True))
PY
}

expect_json() {
	local got
	if ! got=$(json_field "$1"); then
		fail "$3: JSON field '$1' is missing (HTTP ${http_status})"
	fi
	if [[ $got != "$2" ]]; then
		fail "$3: '$1' is '$got', expected '$2'"
	fi
}

expect_json_nonempty() {
	local got
	if ! got=$(json_field "$1"); then
		fail "$2: JSON field '$1' is missing"
	fi
	if [[ -z $got ]]; then
		fail "$2: '$1' is empty"
	fi
}

# header_value prints the last value of one response header.
header_value() {
	local value
	value=$(grep -i "^$1:" "$tmp/headers" 2>/dev/null | tail -n 1 |
		sed -e 's/^[^:]*:[[:space:]]*//' -e 's/\r$//' || true)
	[[ -n $value ]] || return 1
	printf '%s\n' "$value"
}

expect_header() {
	local got
	if ! got=$(header_value "$1"); then
		fail "$3: response header '$1' is missing"
	fi
	if [[ $got != "$2" ]]; then
		fail "$3: header '$1' is '$got', expected '$2'"
	fi
}

expect_file_contains() {
	local file=$1 needle=$2 label=$3
	if ! grep -qF -- "$needle" "$file"; then
		fail "${label}: '$needle' not found in $(basename "$file")"
	fi
}

# validate_with_mihomo runs scripts/mihomo-check.sh on one generated document.
validate_with_mihomo() {
	local file=$1 label=$2
	if ! MIHOMO_BIN=$mihomo_bin MIHOMO_HOME=$mihomo_home \
		bash "$repo_root/scripts/mihomo-check.sh" "$file" >"$tmp/mihomo.log" 2>&1; then
		printf 'mihomo-check output:\n' >&2
		redact <"$tmp/mihomo.log" >&2
		fail "${label}: generated configuration does not pass mihomo -t"
	fi
	pass "${label}: mihomo -t accepted the generated configuration"
}

# make_source_body renders one inline-source create body from a fixture file.
make_source_body() {
	python3 - "$1" "$2" "$3" <<'PY'
import json
import sys

source_id, name, path = sys.argv[1], sys.argv[2], sys.argv[3]
with open(path, encoding="utf-8") as handle:
    content = handle.read()
print(json.dumps({"id": source_id, "name": name, "format": "auto", "content": content}))
PY
}

# make_routing_body renders one native-routing create body from a fixture file.
make_routing_body() {
	python3 - "$1" <<'PY'
import json
import sys

with open(sys.argv[1], encoding="utf-8") as handle:
    model = handle.read()
print(json.dumps({"id": "native", "name": "Native Routing", "model": model}))
PY
}

# make_settings_body renders the runtime settings patch with the temporary
# mihomo/geodata paths and the local public base URL.
make_settings_body() {
	python3 - "$1" "$2" "$3" <<'PY'
import json
import sys

print(json.dumps({
    "mihomo_binary": sys.argv[1],
    "geodata_dir": sys.argv[2],
    "public_base_url": sys.argv[3],
    "mihomo_timeout_ms": 20000,
}))
PY
}

# free_port asks the kernel for an unused loopback port.
free_port() {
	python3 - <<'PY'
import socket

sock = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
sock.bind(("127.0.0.1", 0))
print(sock.getsockname()[1])
sock.close()
PY
}

# ---------------------------------------------------------------------------
step "build binary and start throw-away server"
# ---------------------------------------------------------------------------

mkdir -p "$tmp/data" "$tmp/web"
printf '<!doctype html><html><head><title>subfusion e2e</title></head><body>e2e</body></html>\n' \
	>"$tmp/web/index.html"

if ! (cd "$repo_root" && go build -o "$tmp/subfusion" ./cmd/subfusion) >"$tmp/build.log" 2>&1; then
	printf 'go build failed:\n' >&2
	cat "$tmp/build.log" >&2
	exit 1
fi
pass "go build ./cmd/subfusion"

port=$(free_port)
base_url="http://127.0.0.1:${port}"
admin_password=$(python3 -c 'import secrets; print("e2e-" + secrets.token_hex(12))')

cat >"$tmp/config.yaml" <<EOF
version: 1
listen: 127.0.0.1:${port}
data_dir: ${tmp}/data
web_dir: ${tmp}/web
EOF

env -u SUBFUSION_CONFIG -u SUBFUSION_LISTEN -u SUBFUSION_DATA_DIR -u SUBFUSION_WEB_DIR \
	SUBFUSION_ADMIN_PASSWORD="$admin_password" \
	"$tmp/subfusion" serve \
	--config "$tmp/config.yaml" \
	--listen "127.0.0.1:${port}" \
	--data-dir "$tmp/data" \
	--web-dir "$tmp/web" \
	>"$tmp/serve.log" 2>&1 &
server_pid=$!

ready=0
for _ in $(seq 1 300); do
	if ! kill -0 "$server_pid" 2>/dev/null; then
		fail "server exited before /healthz became ready"
	fi
	code=$(curl -sS -o /dev/null -w '%{http_code}' "${base_url}/healthz" 2>/dev/null || true)
	if [[ $code == 200 ]]; then
		ready=1
		break
	fi
	sleep 0.1
done
if [[ $ready != 1 ]]; then
	fail "server did not become ready at ${base_url}/healthz within 30s"
fi
pass "serve started on ${base_url} and /healthz answered 200"

do_request GET /
assert_status 200 "static SPA index"
expect_file_contains "$tmp/body" "subfusion e2e" "static SPA index"
pass "static web directory is served with index.html"

# ---------------------------------------------------------------------------
step "authentication and CSRF"
# ---------------------------------------------------------------------------

do_request GET /api/settings
assert_status 401 "unauthenticated settings read"
pass "admin API rejects requests without a session (401)"

login_body=$(python3 -c 'import json,sys; print(json.dumps({"password": sys.argv[1]}))' "$admin_password")
do_request POST /api/auth/login "$login_body"
assert_status 200 "login"
# Extract the session/CSRF material before any further assertion so a failure
# message can never echo it.
csrf_token=$(json_field csrf_token) || fail "login: csrf_token is missing"
[[ -n $csrf_token ]] || fail "login: csrf_token is empty"
session_token=$(grep -i '^set-cookie: subfusion_session=' "$tmp/headers" | head -n 1 |
	sed -e 's/^[^=]*=//' -e 's/;.*$//' -e 's/\r$//' || true)
[[ -n $session_token ]] || fail "login: response did not set the subfusion_session cookie"
expect_json authenticated true "login"
pass "login returned a session cookie and a CSRF token"

do_request GET /api/auth/me
assert_status 200 "session check"
expect_json authenticated true "session check"
pass "GET /api/auth/me accepts the session cookie"

do_request PUT /api/settings '{"public_base_url":"http://127.0.0.1:1"}' 0
assert_status 403 "settings update without CSRF"
expect_json error.code CSRF_INVALID "settings update without CSRF"
pass "mutating requests without X-CSRF-Token are rejected (403)"

# ---------------------------------------------------------------------------
step "runtime settings"
# ---------------------------------------------------------------------------

settings_body=$(make_settings_body "$mihomo_bin" "$mihomo_home" "$base_url")
do_request PUT /api/settings "$settings_body" 1
assert_status 200 "settings update"
# Read the subscription token before the field assertions: the settings response
# carries it and a later failure must not print it.
sub_token=$(json_field subscription_token) || fail "settings update: subscription_token is missing"
[[ -n $sub_token ]] || fail "settings update: subscription_token is empty"
expect_json mihomo_binary "$mihomo_bin" "settings update"
expect_json geodata_dir "$mihomo_home" "settings update"
expect_json public_base_url "$base_url" "settings update"
pass "settings carry the mihomo binary, geodata dir and public base URL"

# ---------------------------------------------------------------------------
step "sources, native routing and inline profile"
# ---------------------------------------------------------------------------

do_request POST /api/sources "$(make_source_body vpn1 VPN1 "$repo_root/testdata/fixtures/vpn1.yaml")" 1
assert_status 201 "create source vpn1"
expect_json id vpn1 "create source vpn1"

do_request POST /api/sources "$(make_source_body vpn2 VPN2 "$repo_root/testdata/fixtures/vpn2.yaml")" 1
assert_status 201 "create source vpn2"
expect_json id vpn2 "create source vpn2"
pass "two inline sources were created from testdata/fixtures"

do_request POST /api/routings "$(make_routing_body "$repo_root/testdata/fixtures/native-routing.yaml")" 1
assert_status 201 "create native routing"
expect_json id native "create native routing"
expect_json counts.groups 9 "create native routing"
expect_json counts.rulesets 4 "create native routing"
expect_json counts.rules 4 "create native routing"
pass "native routing was created and its model was parsed (9 groups, 4 rulesets, 4 rules)"

inline_profile_body='{"id":"router","name":"Router","source_ids":["vpn1","vpn2"],"routing_id":"native","output":{"mode":"inline"}}'
do_request POST /api/profiles "$inline_profile_body" 1
assert_status 201 "create inline profile"
expect_json id router "create inline profile"
expect_json output.mode inline "create inline profile"
expect_json source_count 2 "create inline profile"
pass "inline profile router was created"

do_request POST /api/profiles/router/refresh "" 1
assert_status 200 "inline refresh"
expect_json status published "inline refresh"
expect_json stale false "inline refresh"
expect_json_nonempty generation "inline refresh"
inline_generation=$(json_field generation)
expect_json current_generation "$inline_generation" "inline refresh"
pass "inline profile refresh published generation ${inline_generation}"

# ---------------------------------------------------------------------------
step "subscription delivery and mihomo validation"
# ---------------------------------------------------------------------------

do_request GET "/sub/router.yaml?token=${sub_token}"
assert_status 200 "inline subscription"
expect_header X-SubFusion-Status fresh "inline subscription"
expect_header Content-Type application/yaml "inline subscription"
subscription_generation=$(header_value X-SubFusion-Generation) ||
	fail "inline subscription: X-SubFusion-Generation header is missing"
cp "$tmp/body" "$tmp/inline-subscription.yaml"
expect_file_contains "$tmp/inline-subscription.yaml" "proxies:" "inline subscription"
expect_file_contains "$tmp/inline-subscription.yaml" "[VPN1]" "inline subscription"
expect_file_contains "$tmp/inline-subscription.yaml" "[VPN2]" "inline subscription"
expect_file_contains "$tmp/inline-subscription.yaml" "proxy-server-nameserver-policy" "inline subscription"
expect_file_contains "$tmp/inline-subscription.yaml" "MATCH," "inline subscription"
pass "inline subscription answered 200 with X-SubFusion-Status: fresh (generation ${subscription_generation})"

etag=$(header_value ETag) || fail "inline subscription: ETag header is missing"
if ! http_status=$(curl -sS -o "$tmp/body-304" -D "$tmp/headers" -w '%{http_code}' \
	-H "If-None-Match: ${etag}" "${base_url}/sub/router.yaml?token=${sub_token}" 2>"$tmp/curl.err"); then
	fail "conditional subscription request failed"
fi
assert_status 304 "conditional subscription"
pass "subscription conditional request with If-None-Match answered 304"

validate_with_mihomo "$tmp/inline-subscription.yaml" "inline subscription"

# ---------------------------------------------------------------------------
step "provider profile and generation-scoped provider URLs"
# ---------------------------------------------------------------------------

provider_profile_body='{"id":"prov","name":"Provider Router","source_ids":["vpn1","vpn2"],"routing_id":"native","output":{"mode":"providers","provider":{"interval":3600,"health_check":false}}}'
do_request POST /api/profiles "$provider_profile_body" 1
assert_status 201 "create provider profile"
expect_json output.mode providers "create provider profile"
pass "provider profile prov was created"

do_request POST /api/profiles/prov/refresh "" 1
assert_status 200 "provider refresh"
expect_json status published "provider refresh"
expect_json_nonempty generation "provider refresh"
first_provider_generation=$(json_field generation)
pass "provider profile refresh published generation ${first_provider_generation}"

do_request GET "/sub/prov.yaml?token=${sub_token}"
assert_status 200 "provider main config subscription"
expect_header X-SubFusion-Status fresh "provider main config subscription"
current_generation=$(header_value X-SubFusion-Generation) ||
	fail "provider main config subscription: X-SubFusion-Generation header is missing"
cp "$tmp/body" "$tmp/provider-subscription.yaml"
expect_file_contains "$tmp/provider-subscription.yaml" "proxy-providers:" "provider main config subscription"
pass "provider profile main config contains proxy-providers (generation ${current_generation})"

old_provider_path=""
for source_id in vpn1 vpn2; do
	provider_path=$(grep -oE "/p/prov/[a-z0-9-]+/${source_id}\.yaml" "$tmp/provider-subscription.yaml" | head -n 1 || true)
	[[ -n $provider_path ]] || fail "provider main config: no provider URL for source ${source_id}"
	if [[ $provider_path != "/p/prov/${current_generation}/${source_id}.yaml" ]]; then
		fail "provider main config: provider URL ${provider_path} does not match generation ${current_generation}"
	fi
	if [[ $source_id == vpn1 ]]; then
		old_provider_path=$provider_path
	fi
	if ! http_status=$(curl -sS -o "$tmp/provider-${source_id}.yaml" -D "$tmp/headers" -w '%{http_code}' \
		"${base_url}${provider_path}?token=${sub_token}" 2>"$tmp/curl.err"); then
		fail "provider URL request for source ${source_id} failed"
	fi
	assert_status 200 "provider URL for source ${source_id}"
	expect_file_contains "$tmp/provider-${source_id}.yaml" "proxies:" "provider URL for source ${source_id}"
done
pass "current-generation provider URLs for both sources answered 200"

validate_with_mihomo "$tmp/provider-subscription.yaml" "provider main config"

do_request POST /api/profiles/prov/refresh "" 1
assert_status 200 "provider re-refresh"
expect_json status published "provider re-refresh"
new_provider_generation=$(json_field generation)
[[ $new_provider_generation != "$current_generation" ]] ||
	fail "provider re-refresh reused generation ${current_generation}"
if ! http_status=$(curl -sS -o "$tmp/body" -D "$tmp/headers" -w '%{http_code}' \
	"${base_url}${old_provider_path}?token=${sub_token}" 2>"$tmp/curl.err"); then
	fail "old provider URL request failed"
fi
assert_status 404 "old provider generation"
pass "previous generation provider URL answered 404 after refresh (${current_generation} -> ${new_provider_generation})"

if ! http_status=$(curl -sS -o "$tmp/provider-current.yaml" -D "$tmp/headers" -w '%{http_code}' \
	"${base_url}/p/prov/${new_provider_generation}/vpn1.yaml?token=${sub_token}" 2>"$tmp/curl.err"); then
	fail "new provider URL request failed"
fi
assert_status 200 "new provider generation"
pass "new generation provider URL answered 200"

# ---------------------------------------------------------------------------
step "disabled profile blocks delivery and can be re-enabled"
# ---------------------------------------------------------------------------

do_request PATCH /api/profiles/router '{"enabled":false}' 1
assert_status 200 "disable profile"
expect_json enabled false "disable profile"

do_request GET "/sub/router.yaml?token=${sub_token}"
assert_status 409 "subscription of disabled profile"
expect_json error.code PROFILE_DISABLED "subscription of disabled profile"

do_request POST /api/profiles/router/refresh "" 1
assert_status 409 "refresh of disabled profile"
expect_json error.code PROFILE_DISABLED "refresh of disabled profile"
pass "disabled profile blocks subscription and refresh with 409 PROFILE_DISABLED"

do_request PATCH /api/profiles/router '{"enabled":true}' 1
assert_status 200 "re-enable profile"
expect_json enabled true "re-enable profile"

do_request GET "/sub/router.yaml?token=${sub_token}"
assert_status 200 "subscription after re-enable"
expect_header X-SubFusion-Status fresh "subscription after re-enable"
pass "re-enabled profile serves its subscription again"

# ---------------------------------------------------------------------------
step "summary"
# ---------------------------------------------------------------------------

printf 'profile ids: router (inline), prov (providers)\n'
printf 'subscription token, session cookie and password were generated per run and never printed\n'
printf '\n%d checks passed\n' "$checks"
printf 'e2e-smoke: PASS\n'
