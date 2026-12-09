# syntax=docker/dockerfile:1

ARG GOLANG_VERSION=required-by-hk
ARG NODE_VERSION=required-by-hk
ARG NPM_VERSION

# Run Node on the host build platform; Angular output is arch-independent,
# avoiding QEMU emulation during cross-arch local-image builds.
FROM --platform=$BUILDPLATFORM node:${NODE_VERSION}-bookworm-slim AS frontend-dev

ARG NPM_VERSION
RUN --mount=type=cache,target=/root/.npm \
    npm install --global "npm@${NPM_VERSION}"

FROM frontend-dev AS frontend-builder

WORKDIR /workspace/frontend/dashboard

COPY --link frontend/dashboard/package.json frontend/dashboard/package-lock.json frontend/dashboard/.npmrc ./
COPY --link frontend/dashboard/patches ./patches
RUN --mount=type=cache,target=/root/.npm \
    npm ci --no-fund --no-audit

COPY --link frontend/dashboard ./
RUN --mount=type=cache,target=/workspace/frontend/dashboard/.angular/cache \
    mkdir -p /workspace/public && npm run build:prod

FROM golang:${GOLANG_VERSION} AS source-builder

WORKDIR /workspace

COPY --link go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

# Exclude frontend/ so dashboard edits do not invalidate the Go source layer;
# .dockerignore keeps the context to sources, and go build compiles only what
# cmd/hitkeep imports.
COPY --exclude=frontend . .
COPY --link --from=frontend-builder /workspace/public/ ./public/

ARG GO_BUILD_TAGS
ARG HITKEEP_VERSION="snapshot"

RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    test -n "${GO_BUILD_TAGS}" && \
    go run ./duckdbextensions/update -check && \
    CGO_ENABLED=1 go build \
      -trimpath \
      -tags "${GO_BUILD_TAGS}" \
      -ldflags="-w -s -X 'hitkeep/cmd.Version=${HITKEEP_VERSION}'" \
      -o /out/hitkeep \
      ./cmd/hitkeep/main.go

FROM --platform=$BUILDPLATFORM busybox@sha256:a46257e06c82ad85242d0d38077d0a52d9896389ca60a1a59d3463db586e5fa4 AS data-dir

RUN mkdir -p /var/lib/hitkeep/data

FROM gcr.io/distroless/cc-debian13:nonroot@sha256:46bae1955087b0be4992274c775bbc94896c664fad4a45c0ab0cbbb6d4cf47ea AS runtime

# Distroless nonroot is UID/GID 65532; numeric IDs keep --link layers base-independent.
COPY --link --from=data-dir --chown=65532:65532 /var/lib/hitkeep/data /var/lib/hitkeep/data
COPY --link duckdbextensions/LICENSE.* /usr/share/licenses/hitkeep/

WORKDIR /app

ENV HITKEEP_DB_PATH="/var/lib/hitkeep/data/hitkeep.db"
ENV HITKEEP_DATA_PATH="/var/lib/hitkeep/data"
ENV HITKEEP_ARCHIVE_PATH="/var/lib/hitkeep/data/archive"
VOLUME /var/lib/hitkeep/data

HEALTHCHECK --start-period=60s --start-interval=3s --interval=30s --timeout=5s --retries=3 \
  CMD ["hitkeep", "-healthcheck"]

EXPOSE 8080 7946

ENTRYPOINT ["hitkeep"]

ARG HITKEEP_VERSION='snapshot'
ARG HITKEEP_VARIANT='self-hosted'

LABEL org.opencontainers.image.title="HitKeep" \
    org.opencontainers.image.description="Privacy-first analytics for humans and AI agents, self-hosted or in EU/US cloud." \
    org.opencontainers.image.url="https://hitkeep.com" \
    org.opencontainers.image.source="https://github.com/HitKeep/hitkeep.git" \
    org.opencontainers.image.version="${HITKEEP_VERSION}" \
    org.opencontainers.image.authors="Pascale Beier (@PascaleBeier)" \
    org.opencontainers.image.licenses="MIT" \
    io.hitkeep.variant="${HITKEEP_VARIANT}"

# Local builds compile from source inside BuildKit, so they work from macOS,
# Linux, ARM64, and AMD64 without a host Go/CGo toolchain.
FROM runtime AS local-image

COPY --link --from=source-builder --chmod=755 /out/hitkeep /usr/local/bin/hitkeep

# CI remains the default target and packages its already-built, audited public
# binaries. Cloud binaries are never copied into this release image.
FROM runtime AS release

ARG TARGETARCH

COPY --link --chmod=755 hitkeep-linux-${TARGETARCH} /usr/local/bin/hitkeep
