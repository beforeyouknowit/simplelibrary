# Build stage: compile the Go binary and build the Svelte frontend
FROM golang:1.23-alpine AS go-build
WORKDIR /app
RUN apk add --no-cache git make
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ .
RUN CGO_ENABLED=1 GOOS=linux go build -cgo -ldflags="-s -w" -o /simplelibrary .

# Frontend build stage. FRONTEND_BUILD_MODE selects the vite mode baked into
# the SPA: "production" (default) strips browser debug handles; "staging"
# keeps them for pre-production verification.
#   docker build --build-arg FRONTEND_BUILD_MODE=staging .
FROM node:20-alpine AS frontend-build
ARG FRONTEND_BUILD_MODE=production
WORKDIR /app
COPY frontend/package.json frontend/package-lock.json* ./
RUN npm ci --ignore-scripts
COPY frontend/ .
RUN npm run build -- --mode ${FRONTEND_BUILD_MODE}

# Final stage: distroless base with C runtime (the SQLite driver uses CGO)
FROM gcr.io/distroless/cc-debian12

# Runtime application environment (development | staging | production).
# Defaults to production so a plain `docker run` is safe; override with
# --build-arg APP_ENV=staging or a compose/environment override.
# Real environment variables take precedence over any baked-in .env.
ARG APP_ENV=production
ENV APP_ENV=${APP_ENV}

WORKDIR /app

# Copy the Go binary
COPY --from=go-build /simplelibrary .

# Copy the built Svelte frontend into the webui directory for embedding
COPY --from=frontend-build /app/dist ./webui

# Copy the .env file if it exists (will be mounted in Docker Compose)
COPY .env* ./

EXPOSE 8080

CMD ["./simplelibrary"]
