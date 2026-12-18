# Multi-stage Dockerfile
# Stage 1: Build frontend
# Keep the Node version in sync with NODE_VERSION in .github/tool-versions.env
FROM node:22.23.4-alpine3.23@sha256:6abbcf5dd6b231da109bcde1181db1d92bf78015ae1a9514d9807c1f857869db AS frontend-builder
WORKDIR /app/frontend
COPY frontend/package*.json ./
COPY frontend/apps/client/package.json ./apps/client/package.json
COPY frontend/apps/server/package.json ./apps/server/package.json
COPY frontend/packages/ui/package.json ./packages/ui/package.json
RUN npm ci --prefer-offline --no-audit
COPY frontend/ ./
RUN npm run build

# Stage 2: Prepare Go source and generated assets
# Pinned by exact version + digest; keep in sync with the toolchain directive
# in go.mod (scripts/check-go-toolchain.sh gates supported lines in CI).
FROM golang:1.26.12-alpine@sha256:d8fb4fff81351d1107e8cf6e1e542e556dcb78bb55e70631c65813e4a4e685dd AS backend-base
WORKDIR /app

# Copy go mod files and download dependencies (cached layer)
COPY go.mod go.sum ./
RUN go mod download

# Install build tools for API docs generation. Installing oapi-codegen here
# caches the pinned version, which `make swagger` runs with `go run`.
COPY .github/tool-versions.env .github/tool-versions.env
RUN apk add --no-cache make && \
    . .github/tool-versions.env && \
    go install github.com/swaggo/swag/cmd/swag@${SWAG_VERSION} && \
    go install github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@${OAPI_CODEGEN_VERSION}

# Copy source code
COPY . .

# Copy each app's build to the embed of its binary: nebi-web embeds the
# client app, nebi-server the server app.
COPY --from=frontend-builder /app/frontend/dist/client ./internal/frontend/clientapp/dist
COPY --from=frontend-builder /app/frontend/dist/server ./internal/frontend/serverapp/dist

# Generate the Go API code. This stage has no Node: the server UI's
# TypeScript types (make swagger-ts) are committed and built in stage 1.
RUN make swagger-go

# Build pure Go binaries with CGO disabled. TARGETOS/TARGETARCH are set by
# BuildKit to the build target platform; CI builds each platform on a native
# runner, so this is always a native compile there.
FROM backend-base AS nebi-server-builder
ARG VERSION=dev
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath \
    -ldflags "-s -w -X main.Version=${VERSION}" \
    -o /nebi-server ./cmd/nebi-server

FROM backend-base AS nebi-web-builder
ARG VERSION=dev
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath \
    -ldflags "-s -w -X main.Version=${VERSION}" \
    -o /nebi-web ./cmd/nebi-web

# The CLI, for the nebi-web image: the two share a data directory, and a
# host that runs nebi-web for its users (JupyterHub, for one) copies both
# out of that image.
FROM backend-base AS nebi-cli-builder
ARG VERSION=dev
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath \
    -ldflags "-s -w -X github.com/nebari-dev/nebi/internal/client/cli.Version=${VERSION}" \
    -o /nebi ./cmd/nebi-cli

# Stage 3: Runtime images. nebi-web runs pixi, and pixi can run git; the
# team server runs neither and gets a minimal image of its own.
FROM ghcr.io/prefix-dev/pixi:0.82.1-noble@sha256:f83a5fc6d1bb9a2ced27faf2b26c04c5eb618eed22fe13eb60f9225db4817ce0 AS runtime-base
WORKDIR /app

# Pull in security updates for packages from the pinned base image (e.g.
# openssl), then install CA certificates (required for OIDC/HTTPS connections).
# CI passes the build date so a cached copy of this layer can't pin stale
# packages for more than a day.
ARG APT_REFRESH_DATE=unset
RUN apt-get update \
    && apt-get upgrade -y \
    && apt-get install -y ca-certificates git \
    && rm -rf /var/lib/apt/lists/*

# Expose port
EXPOSE 8460

# Server image: a static binary needs only CA certificates (for the identity
# provider's discovery and keys over HTTPS) and a writable /tmp, which
# distroless/static has.
FROM gcr.io/distroless/static-debian12:latest@sha256:d75cdd72874d4790092fcb1b058493ecf6bb5bf2b2b897045b00ff01d91843f2 AS nebi-server
WORKDIR /app
COPY --from=nebi-server-builder /nebi-server /app/nebi-server
EXPOSE 8460
ENTRYPOINT ["/app/nebi-server"]

# Local web image, with the CLI next to it and on PATH
FROM runtime-base AS nebi-web
COPY --from=nebi-web-builder /nebi-web /app/nebi-web
COPY --from=nebi-cli-builder /nebi /app/nebi
ENV PATH="/app:${PATH}"
ENTRYPOINT ["/app/nebi-web"]

# Intentionally fail if callers do not choose an image target.
FROM runtime-base AS no-default
RUN echo "Specify --target nebi-server or --target nebi-web." >&2; exit 1
