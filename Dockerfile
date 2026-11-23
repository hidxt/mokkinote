# syntax=docker/dockerfile:1

# ==============================================================================
# Stage 1: Build Frontend SPA (React 19 + Vite + Tailwind CSS v4)
# ==============================================================================
FROM node:22-bookworm-slim AS web-builder

WORKDIR /src/web

COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund

COPY web/ ./
RUN npm run build

# ==============================================================================
# Stage 2: Build Go 1.27 Backend with SQLCipher 4 CGO + FTS5
# ==============================================================================
FROM golang:1.27-bookworm AS go-builder

WORKDIR /src

# Download module dependencies first for layer caching.
COPY go.mod go.sum ./
RUN go mod download

# Copy Go source, embedded SQL migrations, and built web assets.
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY --from=web-builder /src/web/dist ./web/dist

# CGO_ENABLED=1 is mandatory for standard SQLCipher 4 page-level encryption.
RUN CGO_ENABLED=1 GOOS=linux go build \
    -tags "sqlite_fts5" \
    -trimpath \
    -ldflags="-s -w" \
    -o /out/mokkinote \
    ./cmd/mokkinote

# ==============================================================================
# Stage 3: Minimal Non-Root Production Runtime Image
# ==============================================================================
FROM debian:bookworm-slim AS runtime

RUN apt-get update && apt-get install -y --no-install-recommends \
        ca-certificates \
        curl \
        tzdata \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd --system --gid 10001 mokki \
    && useradd --system --uid 10001 --gid mokki --home-dir /app --shell /usr/sbin/nologin mokki \
    && mkdir -p /app/web/dist /var/lib/mokkinote/db /var/lib/mokkinote/attachments /var/lib/mokkinote/tmp /etc/mokkinote/keys /run/secrets \
    && chown -R mokki:mokki /app /var/lib/mokkinote /etc/mokkinote/keys \
    && chmod 0700 /var/lib/mokkinote /var/lib/mokkinote/db /var/lib/mokkinote/attachments /var/lib/mokkinote/tmp /etc/mokkinote/keys

WORKDIR /app

COPY --from=go-builder --chown=mokki:mokki /out/mokkinote /usr/local/bin/mokkinote
COPY --from=web-builder --chown=mokki:mokki /src/web/dist /app/web/dist

# Runtime defaults follow SECURITY.md S1 physical key/data separation:
# - DataDir is /var/lib/mokkinote (attachments under /var/lib/mokkinote/attachments, staging under /var/lib/mokkinote/tmp)
# - SQLCipher DB resides under /var/lib/mokkinote/db/mokkinote.db
# - key-manifest.json resides under /etc/mokkinote/keys (outside DataDir)
# - Master key should be mounted read-only at /run/secrets/master.key (0600/0400)
ENV MOKKINOTE_ADDR=0.0.0.0:8080 \
    MOKKINOTE_DATA_DIR=/var/lib/mokkinote \
    MOKKINOTE_DB_PATH=/var/lib/mokkinote/db/mokkinote.db \
    MOKKINOTE_MANIFEST_PATH=/etc/mokkinote/keys/key-manifest.json \
    MOKKINOTE_MASTER_KEY_FILE=/run/secrets/master.key \
    MOKKINOTE_STATIC_DIR=/app/web/dist \
    MOKKINOTE_TIMEZONE=Asia/Shanghai

USER mokki:mokki

EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD ["curl", "-fsS", "http://127.0.0.1:8080/healthz"]

ENTRYPOINT ["/usr/local/bin/mokkinote"]
CMD ["serve"]
