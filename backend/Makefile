.PHONY: fmt vet build test lint clean webui check-build-modes build-all release-build sign release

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

# Verify the build-mode contract (docs/agents/gotchas.md): all three vite
# modes must produce DISTINCT bundles; each must carry its inlined MODE, the
# debug handles, and the right Dashboard stop-all button presence. Reads each
# asset name from the build log (never ls — the emptyOutDir gotcha). Leaves
# server/webui in the canonical production build. Needs node/npm.
check-build-modes:
	@cd ../frontend && hashes='' && \
	for m in development staging production; do \
		npx vite build --mode $$m > /tmp/sl-build-modes-$$m.log 2>&1 || { echo "FAILED: build --mode $$m"; tail -5 /tmp/sl-build-modes-$$m.log; exit 1; }; \
		js=$$(grep -oE 'webui/assets/index-[A-Za-z0-9_-]+\.js' /tmp/sl-build-modes-$$m.log | head -1 | awk -F/ '{print $$NF}'); \
		[ -n "$$js" ] || { echo "FAILED($$m): no asset name in the build log"; exit 1; }; \
		f=../backend/server/webui/assets/$$js; \
		modeval=$$(grep -o 'MODE:"[a-z]*"' "$$f" | sort -u | tr -d '\n'); \
		[ "$$modeval" = "MODE:\"$$m\"" ] || { echo "FAILED($$m): inlined $$modeval, expected MODE:\"$$m\""; exit 1; }; \
		case $$m in development) wantbtn=1;; *) wantbtn=0;; esac; \
		btn=$$(grep -o 'Stop all LED strip animations' "$$f" | wc -l | tr -d ' '); \
		[ "$$btn" = "$$wantbtn" ] || { echo "FAILED($$m): stop-button strings = $$btn, expected $$wantbtn"; exit 1; }; \
		for h in __ccDebug __shelvesCanvasDebug __slDebugBuild; do \
			c=$$(grep -o "$$h" "$$f" | wc -l | tr -d ' '); \
			[ "$$c" -ge 1 ] || { echo "FAILED($$m): $$h missing from the bundle"; exit 1; }; \
		done; \
		hashes="$$hashes $$js"; \
		echo "ok  $$m: $$js (inlined $$modeval, button=$$btn, handles present)"; \
	done; \
	distinct=$$(echo $$hashes | tr ' ' '\n' | sort -u | wc -l | tr -d ' '); \
	[ "$$distinct" = "3" ] || { echo "FAILED: expected 3 distinct bundles, got $$distinct:$$hashes"; exit 1; }; \
	npx vite build > /tmp/sl-build-modes-final.log 2>&1 || { echo "FAILED: final canonical production build"; tail -5 /tmp/sl-build-modes-final.log; exit 1; }; \
	echo "check-build-modes: all 3 modes pass; server/webui left in the canonical production build"

# Cross-compile every release target into releases/<VERSION>/<arch-os>/.
# Pure-Go SQLite driver (modernc) — CGO_ENABLED=0, static binaries.
# The version package is stamped with $(VERSION) (and the short commit).
GIT_COMMIT := $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
LDFLAGS := -s -w -X simplelibrary/internal/version.Version=$(VERSION) -X simplelibrary/internal/version.GitCommit=$(GIT_COMMIT)

build-all: webui
	@for t in "linux arm64 arm-linux" "linux amd64 x86-linux" "darwin arm64 arm-mac" "darwin amd64 x86-mac"; do \
		set -- $$t; \
		echo ">> $$3 (GOOS=$$1 GOARCH=$$2)"; \
		mkdir -p $(RELEASES_DIR)/$(VERSION)/$$3; \
		CGO_ENABLED=0 GOOS=$$1 GOARCH=$$2 go build -ldflags="$(LDFLAGS)" -o $(RELEASES_DIR)/$(VERSION)/$$3/simplelibrary . || exit 1; \
	done
	@echo "Release binaries in $(RELEASES_DIR)/$(VERSION)/"

# Stage the GitHub Release payload at the releases/<VERSION>/ root:
# renamed artifacts (simplelibrary_<ver>_<os>_<arch>), the deploy bundle
# (compose + Caddyfiles + .env.example for no-git docker deployments),
# SHA256SUMS, and the GPG signature (make sign).
# Run AFTER `build-all` (release: chains them).
release-build: build-all
	@cd $(RELEASES_DIR)/$(VERSION) && \
	rm -f simplelibrary_$(VERSION)_* SHA256SUMS SHA256SUMS.asc && \
	mv arm-linux/simplelibrary simplelibrary_$(VERSION)_linux_arm64 && \
	mv x86-linux/simplelibrary simplelibrary_$(VERSION)_linux_amd64 && \
	mv arm-mac/simplelibrary simplelibrary_$(VERSION)_darwin_arm64 && \
	mv x86-mac/simplelibrary simplelibrary_$(VERSION)_darwin_amd64 && \
	mkdir -p deploy && \
	cp ../../docker-compose.prod.yaml ../../Caddyfile ../../Caddyfile-https ../../.env.example deploy/ && \
	tar -czf simplelibrary_$(VERSION)_deploy-bundle.tar.gz deploy && rm -rf deploy && \
	sha256sum simplelibrary_$(VERSION)_* > SHA256SUMS && \
	echo "Release payload staged:" && cat SHA256SUMS

# GPG-sign the checksum file. Sign with a specific key: GPG_KEYID=<fpr> make sign
sign:
	cd $(RELEASES_DIR)/$(VERSION) && \
	gpg $(if $(GPG_KEYID),--local-user $(GPG_KEYID),) --batch --pinentry-mode loopback --armor --output SHA256SUMS.asc --detach-sign SHA256SUMS && \
	echo "Signed SHA256SUMS.asc"

# The full release: build + stage + sign, then print the upload command.
release: release-build sign
	@echo "Upload with (from the repo root, after tagging):"
	@echo "  cd $(RELEASES_DIR)/$(VERSION) \\"
	@echo "    && gh release upload v$(VERSION) simplelibrary_$(VERSION)_* SHA256SUMS SHA256SUMS.asc \\"
	@echo "    && gh release edit v$(VERSION) --notes-file RELEASE_NOTES.md"

# Clean build artifacts
clean:
	rm -f simplelibrary
	rm -rf $(RELEASES_DIR)
	find server/webui -mindepth 1 -maxdepth 1 ! -name .gitkeep -exec rm -rf {} +
