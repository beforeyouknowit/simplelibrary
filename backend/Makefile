.PHONY: fmt vet build test lint clean webui build-all

# Release metadata. Override at invocation: make build-all VERSION=1.0.3
VERSION ?= 1.0.2
RELEASES_DIR ?= ../releases

# Go targets (run from backend/)
fmt:
	go fmt ./...

vet: fmt
	go vet ./...

build: vet
	CGO_ENABLED=0 go build -o simplelibrary .

test: vet
	go test ./...

lint:
	golangci-lint run

# Build the frontend straight into the go:embed directory (vite's outDir is
# backend/server/webui). Vite will NOT empty an outDir that lives outside
# the project root, so clean the directory first — otherwise stale hashed
# assets from earlier builds accumulate in the embed. The checked-in
# .gitkeep keeps the embed directory present for builds that skip this step.
webui:
	find server/webui -mindepth 1 -maxdepth 1 ! -name .gitkeep -exec rm -rf {} +
	cd ../frontend && npm ci --ignore-scripts && npm run build
	touch server/webui/.gitkeep

# Cross-compile every release target into releases/<VERSION>/<arch-os>/.
# Pure-Go SQLite driver (modernc) — CGO_ENABLED=0, static binaries.
build-all: webui
	@for t in "linux arm64 arm-linux" "linux amd64 x86-linux" "darwin arm64 arm-mac" "darwin amd64 x86-mac"; do \
		set -- $$t; \
		echo ">> $$3 (GOOS=$$1 GOARCH=$$2)"; \
		mkdir -p $(RELEASES_DIR)/$(VERSION)/$$3; \
		CGO_ENABLED=0 GOOS=$$1 GOARCH=$$2 go build -ldflags="-s -w" -o $(RELEASES_DIR)/$(VERSION)/$$3/simplelibrary . || exit 1; \
	done
	@echo "Release binaries in $(RELEASES_DIR)/$(VERSION)/"

# Clean build artifacts
clean:
	rm -f simplelibrary
	rm -rf $(RELEASES_DIR)
	find server/webui -mindepth 1 -maxdepth 1 ! -name .gitkeep -exec rm -rf {} +
