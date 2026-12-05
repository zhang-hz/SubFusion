#!/usr/bin/env bash
# Validate one mihomo configuration with the fixed validation binary.
#
# The check mirrors the runtime validation boundary in docs/architecture/
# security-deployment.md: a pre-provisioned mihomo binary (v1.19.34 for the
# project baseline, at least v1.19.20) and a pre-provisioned geodata directory
# passed as `-d`. The geodata directory must already be populated with
# GeoSite.dat and geoip.metadb: an empty directory makes mihomo download the
# data itself, which the offline test harness must never depend on.
#
# Usage:
#   scripts/mihomo-check.sh [config.yaml]
#
# The configuration defaults to testdata/expected/inline.yaml and a relative
# path is resolved from the repository root.
#
# Environment:
#   MIHOMO_BIN    mihomo validation binary (default: /tmp/mihomo)
#   MIHOMO_HOME   pre-provisioned geodata directory (default: /tmp/mihomo-home)
set -euo pipefail

script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
repo_root=$(cd -- "$script_dir/.." && pwd)

mihomo_bin="${MIHOMO_BIN:-/tmp/mihomo}"
mihomo_home="${MIHOMO_HOME:-/tmp/mihomo-home}"

usage() {
	cat <<'EOF'
usage: scripts/mihomo-check.sh [config.yaml]

Validate a mihomo configuration with `MIHOMO_BIN -t -d MIHOMO_HOME -f config`.

  config.yaml    configuration to validate (default: testdata/expected/inline.yaml,
                 relative paths resolve from the repository root)
  MIHOMO_BIN     mihomo binary (default: /tmp/mihomo)
  MIHOMO_HOME    pre-provisioned geodata directory (default: /tmp/mihomo-home)
EOF
}

case "${1:-}" in
-h | --help)
	usage
	exit 0
	;;
esac

if (($# > 1)); then
	printf 'mihomo-check: too many arguments\n\n' >&2
	usage >&2
	exit 2
fi

config="${1:-testdata/expected/inline.yaml}"
if [[ $config != /* ]]; then
	config="$repo_root/$config"
fi

if [[ ! -f $config ]]; then
	printf 'mihomo-check: configuration not found: %s\n' "$config" >&2
	exit 1
fi
if [[ ! -x $mihomo_bin ]]; then
	printf 'mihomo-check: mihomo binary is not executable: %s\n' "$mihomo_bin" >&2
	printf '  install mihomo v1.19.34 at %s or set MIHOMO_BIN\n' "$mihomo_bin" >&2
	exit 1
fi
if [[ ! -d $mihomo_home ]]; then
	printf 'mihomo-check: geodata directory not found: %s\n' "$mihomo_home" >&2
	printf '  provision GeoSite.dat and geoip.metadb at %s or set MIHOMO_HOME\n' "$mihomo_home" >&2
	exit 1
fi
if [[ -z $(ls -A "$mihomo_home") ]]; then
	printf 'mihomo-check: geodata directory is empty: %s\n' "$mihomo_home" >&2
	printf '  provision GeoSite.dat and geoip.metadb; mihomo must not download geodata during checks\n' >&2
	exit 1
fi

set +e
output=$("$mihomo_bin" -t -d "$mihomo_home" -f "$config" 2>&1)
status=$?
set -e

if ((status != 0)); then
	printf 'mihomo-check: FAILED (exit %d)\n' "$status" >&2
	printf '  command: %s -t -d %s -f %s\n' "$mihomo_bin" "$mihomo_home" "$config" >&2
	printf '%s\n' "$output" >&2
	if ((status > 125)); then
		exit 1
	fi
	exit "$status"
fi

printf 'mihomo-check: OK %s\n' "$config"
