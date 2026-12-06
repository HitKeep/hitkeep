# syntax=docker/dockerfile:1

ARG GOLANG_VERSION=required-by-hk
ARG NODE_VERSION=required-by-hk
ARG NPM_VERSION

FROM node:${NODE_VERSION}-bookworm AS frontend-dev

ARG NPM_VERSION
RUN npm install --global "npm@${NPM_VERSION}"

FROM frontend-dev AS frontend-builder

WORKDIR /workspace/frontend/dashboard

COPY frontend/dashboard/package.json frontend/dashboard/package-lock.json frontend/dashboard/.npmrc ./
COPY frontend/dashboard/patches ./patches
RUN --mount=type=cache,target=/root/.npm \
    npm ci --no-fund --no-audit

COPY frontend/dashboard ./
RUN mkdir -p /workspace/public && npm run build:prod

FROM golang:${GOLANG_VERSION} AS source-builder

ARG GO_BUILD_TAGS
ARG HITKEEP_VERSION="snapshot"

WORKDIR /workspace

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

# .dockerignore keeps the context to sources; go build compiles only what
# cmd/hitkeep imports, so new or removed packages need no change here.
COPY . .
COPY --from=frontend-builder /workspace/public/ ./public/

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

FROM --platform=$BUILDPLATFORM busybox@sha256:73aaf090f3d85aa34ee199857f03fa3a95c8ede2ffd4cc2cdb5b94e566b11662 AS data-dir

RUN mkdir -p /var/lib/hitkeep/data

FROM gcr.io/distroless/cc-debian13:nonroot@sha256:29ee70762214fe8190cea04ef1c0a84a8365879e047ce8f911ae5a5ab2355fa2 AS runtime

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

COPY --from=data-dir --chown=nonroot:nonroot /var/lib/hitkeep/data /var/lib/hitkeep/data

COPY duckdbextensions/LICENSE.* /usr/share/licenses/hitkeep/

WORKDIR /app

ENV HITKEEP_DB_PATH="/var/lib/hitkeep/data/hitkeep.db"
ENV HITKEEP_DATA_PATH="/var/lib/hitkeep/data"
ENV HITKEEP_ARCHIVE_PATH="/var/lib/hitkeep/data/archive"
VOLUME /var/lib/hitkeep/data

HEALTHCHECK --start-period=60s --start-interval=3s --interval=30s --timeout=5s --retries=3 \
  CMD ["hitkeep", "-healthcheck"]

EXPOSE 8080 7946

ENTRYPOINT ["hitkeep"]

# Local builds compile from source inside BuildKit, so they work from macOS,
# Linux, ARM64, and AMD64 without a host Go/CGo toolchain.
FROM runtime AS local-image

COPY --from=source-builder --chmod=755 /out/hitkeep /usr/local/bin/hitkeep

# CI remains the default target and packages its already-built, audited public
# binaries. Cloud binaries are never copied into this release image.
FROM runtime AS release

ARG TARGETARCH

COPY --chmod=755 hitkeep-linux-${TARGETARCH} /usr/local/bin/hitkeep
