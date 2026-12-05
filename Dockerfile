# ── Stage 1: frontend ─────────────────────────────────────────────────────
# The Svelte SPA. FRONTEND_BUILD_MODE selects the vite mode baked into the
# bundle: "production" (default) strips browser debug handles; "staging"
# keeps them for pre-production verification:
#   docker build --build-arg FRONTEND_BUILD_MODE=staging .
#
# NOTE: vite's outDir (frontend/vite.config.js) is ../backend/server/webui,
# i.e. the go:embed directory — deliberately, so the same output serves the
# daemon both locally (go run .) and in Docker. With WORKDIR /app that
# resolves to /backend/server/webui in this stage; stage 2 copies it in.
FROM node:20-alpine AS frontend-build
ARG FRONTEND_BUILD_MODE=production
WORKDIR /app
COPY frontend/package.json frontend/package-lock.json* ./
RUN npm ci --ignore-scripts
COPY frontend/ .
RUN npm run build -- --mode ${FRONTEND_BUILD_MODE}

# ── Stage 2: Go daemon ─────────────────────────────────────────────────────
# The pure-Go daemon (modernc SQLite — no CGO) with the built frontend
# embedded via go:embed. The webui directory from stage 1 is copied into
# the source tree BEFORE `go build` so the embed snapshot contains the SPA.
FROM golang:1.25-alpine AS go-build
WORKDIR /app
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ .
COPY --from=frontend-build /backend/server/webui ./server/webui
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /simplelibrary . \
    && mkdir -p data covers shelf-photos

# ── Stage 3: runtime ───────────────────────────────────────────────────────
# distroless/cc ships CA certificates (OpenLibrary / cover-image HTTPS) and
# tzdata; the static binary runs on it without a C runtime.
FROM gcr.io/distroless/cc-debian12
ARG APP_ENV=production
ENV APP_ENV=${APP_ENV}
WORKDIR /app
COPY --from=go-build /simplelibrary .
# Persisted runtime directories (mounted by the compose files). distroless
# has no shell, so they are created in the go stage and copied as-is:
#   /app/data         — SQLite database (SQLITE_PATH)
#   /app/covers       — cached book covers (COVER_CACHE_PATH)
#   /app/shelf-photos — shelf reference photos (relative const in backup.go)
COPY --from=go-build /app/data /app/data
COPY --from=go-build /app/covers /app/covers
COPY --from=go-build /app/shelf-photos /app/shelf-photos
EXPOSE 8080
CMD ["./simplelibrary"]
