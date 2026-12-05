# SubFusion runtime image.
#
# Build stages:
#   web      Node 24 + pnpm (pinned by web/package.json) builds the AntD SPA.
#   builder  Go (version from go.mod) builds the static `subfusion` binary.
#   assets   Runs scripts/prepare-assets.sh, the single source of truth for the
#            pinned mihomo v1.19.34 binary and the pre-provisioned geodata.
#   runtime  distroless static + nonroot: no shell, package manager, Node or
#            build tools; only the binary, SPA, mihomo and geodata are present.
#
# The build is self-contained (`docker build .` needs only network access for
# the pinned upstream artifacts); dist/ is never part of the build context.
#
# Version identity is injected at build time:
#   docker build \
#     --build-arg VERSION=0.1.0 \
#     --build-arg COMMIT="$(git rev-parse --short HEAD)" \
#     --build-arg BUILD_TIME="$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
#     -t subfusion:dev .
#
# Multi-arch: TARGETARCH selects both the Go target and the mihomo release
# binary (amd64/arm64). The runtime base image is multi-arch as well.

ARG NODE_IMAGE=node:24-bookworm-slim
ARG GO_IMAGE=golang:1.26-alpine
ARG ASSET_IMAGE=alpine:3.22
ARG RUNTIME_IMAGE=gcr.io/distroless/static-debian12:nonroot

# ---- SPA builder -----------------------------------------------------------
FROM ${NODE_IMAGE} AS web
WORKDIR /src/web

# pnpm is pinned by web/package.json's packageManager field; install that exact
# version instead of relying on whatever corepack would resolve.
RUN npm install --global pnpm@11.21.0 && npm cache clean --force

# Dependency manifests first so the install layer survives source edits.
COPY web/package.json web/pnpm-lock.yaml ./
RUN --mount=type=cache,target=/root/.local/share/pnpm/store \
    pnpm install --frozen-lockfile

COPY web/ ./
RUN pnpm build

# ---- release assets --------------------------------------------------------
# scripts/prepare-assets.sh pins mihomo v1.19.34 and the geodata snapshot by
# SHA-256 and verifies every byte before it can reach the runtime image.
FROM ${ASSET_IMAGE} AS assets
ARG TARGETARCH
RUN apk add --no-cache bash curl
COPY scripts/prepare-assets.sh /usr/local/bin/prepare-assets.sh
RUN chmod 0755 /usr/local/bin/prepare-assets.sh \
 && prepare-assets.sh --arch "${TARGETARCH:-amd64}" --dest /out \
 && cp /out/mihomo-linux-"${TARGETARCH:-amd64}" /out/mihomo \
 && mkdir -p /out/data \
 && touch /out/data/.keep

# ---- Go builder ------------------------------------------------------------
FROM ${GO_IMAGE} AS builder
ARG TARGETARCH
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_TIME=unknown
WORKDIR /src
ENV CGO_ENABLED=0 GOOS=linux GOTOOLCHAIN=local

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY cmd/ ./cmd/
COPY internal/ ./internal/
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    GOARCH="${TARGETARCH:-amd64}" go build -trimpath -buildvcs=false \
        -ldflags "-s -w \
            -X subfusion/internal/version.Version=${VERSION} \
            -X subfusion/internal/version.Commit=${COMMIT} \
            -X subfusion/internal/version.BuildTime=${BUILD_TIME}" \
        -o /out/subfusion ./cmd/subfusion

# ---- runtime ---------------------------------------------------------------
FROM ${RUNTIME_IMAGE} AS runtime
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_TIME=unknown

LABEL org.opencontainers.image.title="SubFusion" \
      org.opencontainers.image.description="Fuse airport mihomo sources with user routing into one validated mihomo YAML." \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${COMMIT}" \
      org.opencontainers.image.created="${BUILD_TIME}" \
      org.opencontainers.image.licenses="NOASSERTION"

# Distroless static ships CA certificates and /tmp; the Go service needs the
# former for HTTPS source fetches and the latter only as a fallback temp dir
# (validation temp files live under /data/tmp).
WORKDIR /app
COPY --from=builder /out/subfusion /app/subfusion
COPY --from=web /src/web/dist/ /app/web/
COPY --from=assets /out/mihomo /app/mihomo
COPY --from=assets /out/geodata/ /app/geodata/

# The runtime default for mihomo_binary is /app/mihomo, the same immutable
# binary path this image exposes; no PATH symlink is needed.

# /data is the only writable location: SQLite plus imports/tmp. The nonroot user
# owns it so a freshly created named volume is writable without root help.
COPY --from=assets --chown=65532:65532 /out/data/ /data/
VOLUME ["/data"]

ENV SUBFUSION_LISTEN=0.0.0.0:8080
EXPOSE 8080

USER nonroot:nonroot
ENTRYPOINT ["/app/subfusion"]
CMD ["serve", "--web-dir", "/app/web"]

# The healthcheck runs the same binary against the loopback listener, so the
# distroless image needs neither a shell nor curl. The probe writes nothing,
# which keeps the documented --read-only rootfs usable. Override the target with
# SUBFUSION_HEALTH_URL when the listener is not 127.0.0.1:8080.
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD ["/app/subfusion", "healthcheck"]
