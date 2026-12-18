# Build UI stage. pnpm comes from corepack at the version package.json pins,
# and the lockfile is used as committed, so the image builds the same
# dependencies the tests ran against.
# Only the static dist is copied to the target image; build it without QEMU.
FROM --platform=$BUILDPLATFORM node:22-alpine AS ui-builder

WORKDIR /app

RUN corepack enable

COPY ui/package.json ui/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile

COPY ui/ ./
RUN pnpm run build

# Build Go stage. The SQLite driver is pure Go, so there is no CGO, no gcc and
# no glibc requirement, and the Debian base this used to need is gone.
FROM golang:1.27-alpine AS go-builder

WORKDIR /app

# Copy go.mod and go.sum files first for better layer caching
COPY go.mod go.sum ./

# Download Go dependencies (this layer is cached if go.mod/go.sum don't change)
RUN go mod download

# Copy the Go source code
COPY . .

# Stamped into the binary for /api/version. The image context excludes .git,
# so Go cannot read these from the repository and they are passed in instead.
ARG COMMIT=""
ARG BUILD_TIME=""
# The release number, without the leading v, for an image built from a tag.
# Left empty, the binary reports the version written in internal/buildinfo.
ARG VERSION=""

# Build a static binary. CGO_ENABLED=0 is what keeps it static; there is no
# external linker involved, so no -extldflags is needed. go.mod and go.sum are
# used as committed rather than rewritten by `go mod tidy`, so the image cannot
# quietly build against different dependency versions than the tests did.
RUN CGO_ENABLED=0 GOOS=linux \
    go build -trimpath \
    -ldflags="-s -w \
      -X github.com/hhftechnology/middleware-manager/internal/buildinfo.Commit=${COMMIT} \
      -X github.com/hhftechnology/middleware-manager/internal/buildinfo.BuildTime=${BUILD_TIME} \
      ${VERSION:+-X github.com/hhftechnology/middleware-manager/internal/buildinfo.Version=${VERSION}}" \
    -o middleware-manager .

# Final stage - minimal runtime image
FROM alpine:3.23

# Install runtime dependencies
# The health check uses the wget built into the base image, so no HTTP
# client package is installed.
RUN apk add --no-cache ca-certificates tzdata

WORKDIR /app

# Copy the binary from the builder stage
COPY --from=go-builder /app/middleware-manager /app/middleware-manager

# Copy UI build files from UI builder stage
COPY --from=ui-builder /app/dist /app/ui/dist

# Copy configuration files
COPY --from=go-builder /app/config/templates.yaml /app/config/templates.yaml
COPY --from=go-builder /app/config/templates_services.yaml /app/config/templates_services.yaml

# Copy database migrations file
COPY --from=go-builder /app/database/migrations.sql /app/database/migrations.sql
# Also copy to root as fallback
COPY --from=go-builder /app/database/migrations.sql /app/migrations.sql

# Create directories for data
RUN mkdir -p /data /conf

# Set environment variables
ENV PANGOLIN_API_URL=http://pangolin:3001/api/v1 \
    TRAEFIK_CONF_DIR=/conf \
    DB_PATH=/data/middleware.db \
    PORT=3456 \
    LISTEN_ADDR=0.0.0.0

# Expose the port
EXPOSE 3456

# Health check
HEALTHCHECK --interval=30s --timeout=10s --start-period=5s --retries=3 \
    CMD wget -q -O /dev/null http://localhost:3456/health || exit 1

# Run the application
CMD ["/app/middleware-manager"]
