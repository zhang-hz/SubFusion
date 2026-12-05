#!/usr/bin/env bash
# Materialize the pinned release inputs that are not part of the Go build: the
# mihomo validation binary and the pre-provisioned geodata directory.
#
# This script is the single source of truth for the mihomo version, the geodata
# snapshot and their SHA-256 pins. The Dockerfile assets stage runs it verbatim
# (targeting TARGETARCH), and the same pins produce the local dist/ release
# artifacts, so an image and a dist/ tree built from the same revision carry the
# same bytes. It never writes outside --dest; downloads go to a mktemp directory
# removed on exit, and files whose checksum already matches are reused.
#
# Output layout (under --dest, which is `dist` outside the container):
#   mihomo-linux-<arch>          mihomo v1.19.34 release binary, mode 0755
#   geodata/GeoSite.dat          geosite snapshot at GEODATA_REF
#   geodata/geoip.metadb         geoip snapshot at GEODATA_REF
set -euo pipefail

# Release inputs. MIHOMO_VERSION/GEODATA_REF identify the upstream artifacts;
# both the archive and the decompressed binary are pinned by SHA-256, so a
# corrupted download or a re-uploaded tag cannot change what gets packaged.
readonly MIHOMO_VERSION="v1.19.34"
readonly MIHOMO_RELEASE_BASE="https://github.com/MetaCubeX/mihomo/releases/download/${MIHOMO_VERSION}"
readonly MIHOMO_AMD64_GZ_SHA256="223fab877e5795ce780ba39902e5f0b1113c1256ae244a7160f1165e017e9ccc"
readonly MIHOMO_AMD64_BIN_SHA256="0a68807c7c93963bb66d07717fe0f3ac3945b422b525f8a1e19438d278d7ae11"
readonly MIHOMO_ARM64_GZ_SHA256="daaf78a6240a282cdfd75bcbf98fe321f6bd52765cc29e79f344191198f0b50f"
readonly MIHOMO_ARM64_BIN_SHA256="022da41e03ce70641a2f50c485b4f69ade8f1c7aeeece2cf1ec45c614a029441"

# Geodata is pinned by an immutable commit SHA because upstream publishes only a
# moving `latest` tag; the two file checksums pin the exact snapshot bytes.
readonly GEODATA_REF="4c009c21ef2a76d210113a4951aa1299c4961331"
readonly GEODATA_RAW_BASE="https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/${GEODATA_REF}"
readonly GEOSITE_SHA256="b58492b1c74cab52a97d2ec929480fd1978f94678de55fa23cfc9c8d56139b7a"
readonly GEOIP_METADB_SHA256="0edaedd797e666773119000328038716cbc0f205eaf13d758ec309f225da1378"

usage() {
	cat <<'EOF'
Usage: scripts/prepare-assets.sh [--arch amd64|arm64] [--dest DIR] [--verify-only]

  --arch ARCH    target architecture (default: derived from uname -m)
  --dest DIR     output directory (default: dist)
  --verify-only  only verify the files already present under DIR; never download

The command fails if a file is missing or does not match its pinned SHA-256.
EOF
}

die() {
	printf 'prepare-assets: %s\n' "$*" >&2
	exit 1
}

log() {
	printf 'prepare-assets: %s\n' "$*" >&2
}

host_arch() {
	case "$(uname -m)" in
	x86_64 | amd64) printf 'amd64\n' ;;
	aarch64 | arm64) printf 'arm64\n' ;;
	*) die "unsupported machine architecture: $(uname -m)" ;;
	esac
}

sha256_of() {
	# sha256sum prints "<hash>  <path>"; take the hash only.
	sha256sum "$1" | cut -d' ' -f1
}

# verify checks one existing file against its pinned digest.
verify() {
	local path=$1 expected=$2 label=$3 actual
	if [[ ! -f $path ]]; then
		die "missing ${label}: ${path}"
	fi
	actual=$(sha256_of "$path") || die "cannot hash ${path}"
	if [[ $actual != "$expected" ]]; then
		die "checksum mismatch for ${label}: expected ${expected}, got ${actual} (${path})"
	fi
}

# fetch_verified downloads one URL into a fresh temporary file and refuses to
# return it unless the digest matches the pin.
fetch_verified() {
	local url=$1 expected=$2 label=$3 tmp=$4
	log "fetch ${label} <- ${url}"
	curl -fsSL --proto '=https' --tlsv1.2 \
		--retry 3 --retry-delay 2 --retry-connrefused \
		-o "$tmp" "$url"
	verify "$tmp" "$expected" "$label"
}

# reuse_if_verified returns success when the existing output already matches the
# pin. In --verify-only mode a missing or mismatching file is fatal; otherwise a
# mismatch means the file is re-downloaded, so a corrupted copy is never kept.
reuse_if_verified() {
	local path=$1 expected=$2 label=$3 actual
	if [[ ! -f $path ]]; then
		if [[ $verify_only -eq 1 ]]; then
			die "missing ${label}: ${path}"
		fi
		return 1
	fi
	actual=$(sha256_of "$path") || return 1
	if [[ $actual != "$expected" ]]; then
		if [[ $verify_only -eq 1 ]]; then
			die "checksum mismatch for ${label}: expected ${expected}, got ${actual} (${path})"
		fi
		log "replacing ${label} with a corrupted copy: ${path}"
		return 1
	fi
	log "reuse ${label}: ${path}"
	return 0
}

arch=$(host_arch)
dest="dist"
verify_only=0

while (($# > 0)); do
	case "$1" in
	--arch)
		[[ $# -ge 2 ]] || die "--arch requires a value"
		arch=$2
		shift 2
		;;
	--dest)
		[[ $# -ge 2 ]] || die "--dest requires a value"
		dest=$2
		shift 2
		;;
	--verify-only)
		verify_only=1
		shift
		;;
	--help | -h)
		usage
		exit 0
		;;
	*)
		die "unknown argument: $1 (see --help)"
		;;
	esac
done

case "$arch" in
amd64)
	mihomo_gz_sha256=$MIHOMO_AMD64_GZ_SHA256
	mihomo_bin_sha256=$MIHOMO_AMD64_BIN_SHA256
	;;
arm64)
	mihomo_gz_sha256=$MIHOMO_ARM64_GZ_SHA256
	mihomo_bin_sha256=$MIHOMO_ARM64_BIN_SHA256
	;;
*)
	die "unsupported architecture: ${arch} (supported: amd64, arm64)"
	;;
esac

work=$(mktemp -d "${TMPDIR:-/tmp}/subfusion-assets.XXXXXX") || die "cannot create a temporary directory"
trap 'rm -rf -- "$work"' EXIT

mkdir -p -- "$dest/geodata"

mihomo_out="${dest}/mihomo-linux-${arch}"
mihomo_archive="${work}/mihomo-linux-${arch}-${MIHOMO_VERSION}.gz"
if ! reuse_if_verified "$mihomo_out" "$mihomo_bin_sha256" "mihomo ${MIHOMO_VERSION} (${arch})"; then
	fetch_verified \
		"${MIHOMO_RELEASE_BASE}/mihomo-linux-${arch}-${MIHOMO_VERSION}.gz" \
		"$mihomo_gz_sha256" "mihomo ${MIHOMO_VERSION} (${arch}) archive" "$mihomo_archive"
	gzip -dc -- "$mihomo_archive" >"${work}/mihomo-${arch}" || die "cannot decompress the mihomo archive"
	verify "${work}/mihomo-${arch}" "$mihomo_bin_sha256" "mihomo ${MIHOMO_VERSION} (${arch})"
	cp -- "${work}/mihomo-${arch}" "$mihomo_out"
	chmod 0755 "$mihomo_out"
fi

if ! reuse_if_verified "$dest/geodata/GeoSite.dat" "$GEOSITE_SHA256" "geodata GeoSite.dat"; then
	fetch_verified "${GEODATA_RAW_BASE}/geosite.dat" "$GEOSITE_SHA256" \
		"geodata GeoSite.dat (${GEODATA_REF})" "${work}/GeoSite.dat"
	cp -- "${work}/GeoSite.dat" "$dest/geodata/GeoSite.dat"
	chmod 0644 "$dest/geodata/GeoSite.dat"
fi

if ! reuse_if_verified "$dest/geodata/geoip.metadb" "$GEOIP_METADB_SHA256" "geodata geoip.metadb"; then
	fetch_verified "${GEODATA_RAW_BASE}/geoip.metadb" "$GEOIP_METADB_SHA256" \
		"geodata geoip.metadb (${GEODATA_REF})" "${work}/geoip.metadb"
	cp -- "${work}/geoip.metadb" "$dest/geodata/geoip.metadb"
	chmod 0644 "$dest/geodata/geoip.metadb"
fi

# The final verification run also proves that a reuse path produced the pinned
# bytes; print the record so it can be copied into release notes/checksums.
verify "$mihomo_out" "$mihomo_bin_sha256" "mihomo ${MIHOMO_VERSION} (${arch})"
verify "$dest/geodata/GeoSite.dat" "$GEOSITE_SHA256" "geodata GeoSite.dat"
verify "$dest/geodata/geoip.metadb" "$GEOIP_METADB_SHA256" "geodata geoip.metadb"

printf 'mihomo %s (%s), geodata %s\n' "$MIHOMO_VERSION" "$arch" "$GEODATA_REF"
printf '%s  %s\n' "$mihomo_bin_sha256" "$mihomo_out"
printf '%s  %s\n' "$GEOSITE_SHA256" "$dest/geodata/GeoSite.dat"
printf '%s  %s\n' "$GEOIP_METADB_SHA256" "$dest/geodata/geoip.metadb"
