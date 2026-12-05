# SimpleLibrary

**A super-simple library management system.**

SimpleLibrary is an open-source, self-hosted application for organizing your physical book collection. You can scan ISBN-13 barcodes with a USB scanner, get metadata auto-populated from OpenLibrary, track your book's check-in/check-out status, and optionally use addressable LED strips and a WLED controller to visually highlight book locations on your physical shelves.

> Note: **SimpleLibrary is an early work-in-progress, as of December 2026.** I'm happy to accept bug reports, issues, and feature requests, but no pull requests for the time being.

## Features

- **ISBN-13 Barcode Scanning** — Use a HID-compliant USB barcode scanner to quickly add, locate, and return books
- **OpenLibrary Integration** — Automatic cover image and metadata lookup via [OpenLibrary Covers API](https://openlibrary.org/dev/docs/api/covers)
- **Cover Image Caching** — Download and cache book covers locally to reduce OpenLibrary API requests
- **Grid-Based Shelf Layouts** — Define bookshelves as row×column grids with auto-generated containers labeled `A-1`, `B-3`, etc.
- **Container-Level LED Mapping** — Map addressable LED pixel ranges to individual containers (up to 8 segments per container), with insert/append modes and live preview animations
- **WLED LED Integration** — Real-time WebSocket communication with WLED controllers for location highlighting, return animations, and mapping wizard previews
- **Check-In / Check-Out** — Dedicated staging pages for processing returns and checkouts, with placement suggestions based on spine dimensions
- **Universal Locate** — Search any book by title, author, or ISBN-13 with LED location highlighting and a recently-located history
- **Inbox** — A triage queue for books that need attention (missing, needs-shelving, or newly located)
- **Home Assistant Integration** — Expose library statistics (total books, checked out, etc.) and global LED controls to your smart home dashboard
- **Multi-Client Sync** — Real-time synchronization across all connected browsers via native WebSockets
- **Pluggable Database Backends** — Choose between SQLite (simple) or CouchDB (sync-capable) during the setup wizard
- **mDNS Service Discovery** — Automatic discovery of WLED controllers and peer SimpleLibrary instances on the local network
- **WLED Controller Adoption** — Guided wizard to adopt controllers, configure LED outputs, and map pixel ranges to containers
- **Dark / Light Theme** — Full theme switch with a consistent colour-token system
- **Responsive Layout** — Tablet-portrait, tablet-landscape, and smartphone-portrait media queries
- **CSV Import/Export** — Separate export/import for book library and system configuration (shelves, containers, LED mappings, settings)
- **Backup & Restore** — Universal archive (`.zip` / `.tar.gz`) of the entire library, with resumable chunked upload

### Key Design Decisions

- **SPA at root URL** — The Svelte 5 frontend is a single-page application served at `/`. All navigation happens client-side; the URL never changes from `http://host/`
- **API routes under `/api/`** — All REST endpoints are prefixed with `/api/`. Caddy proxies these to the Go daemon
- **LED mapping is a separate entity** — `LEDMapping` records link containers to WLED controllers with pixel ranges, layouts, and ordering. This decouples physical LED configuration from shelf/container definitions
- **Grid-based containers** — Shelves are defined as row×column grids. Containers are auto-generated with display labels like `A-1`, `D-8`. Fill order supports "reading" (left→right, top→bottom) and "waterfall" (top→bottom, left→right)
- **Multi-segment per container** — Up to 8 LED segments can map to a single container, supporting complex physical layouts
- **Insert mode with pixel shifting** — Inserting a new LED mapping between existing ones shifts downstream pixel ranges, preserving the logical order
- **Time zone data stays current regardless of host** — At startup, `backend/internal/tz` checks whether the host's IANA time zone data (the OS zoneinfo files) is current, and if it is stale or missing (e.g. a minimal container base) it falls back to a snapshot embedded in the binary (`backend/internal/tz/zoneinfo.zip`, a specific IANA tzdata release). Regenerate the snapshot when a new tzdata release matters: `scripts/update-tzdata.sh [release-tag]` (needs `lzip` + `make`). The web UI renders timestamps in the *viewer's* local time zone via the browser, so keep a current browser on the viewing machine.

## Deployment

There are two ways to run SimpleLibrary. Both serve the entire application
(web UI, API, and LED control) from a single process on
`http://<host>:8080` — open that URL in a browser and the setup wizard takes
it from there.

### Option A — the standalone binary (simplest)

One static executable per platform, with the web interface embedded — no
Docker, no runtime dependencies:

| Your machine                | Release asset                        |
|-----------------------------|--------------------------------------|
| Mac, Apple silicon (M1+)    | `simplelibrary_<ver>_darwin_arm64`   |
| Mac, Intel                  | `simplelibrary_<ver>_darwin_amd64`   |
| Linux, Raspberry Pi / ARM   | `simplelibrary_<ver>_linux_arm64`    |
| Linux, x86_64               | `simplelibrary_<ver>_linux_amd64`    |

(Replace `<ver>` with the release tag, e.g. `1.0.2`.)

1. Download the asset for your platform from the [Releases](https://github.com/beforeyouknowit/simplelibrary/releases) page.
2. Give it execute permission, then put a `.env` file next to it:

   ```bash
   chmod +x simplelibrary
   cat > .env <<EOF
   APP_ENV=production
   # Where the database and cached book covers live (created on first run)
   SQLITE_PATH=./data/library.db
   COVER_CACHE_PATH=./data/covers
   EOF
   ```

3. Run it: `./simplelibrary` — then visit `http://localhost:8080`
   (or `http://<that-machine>:8080` from any device on your network).

To always run at boot (Pi, home server, …), wrap it in your platform's
usual service manager — e.g. a `systemd` unit on Linux, a `launchd` plist
on macOS, or a `cron @reboot` line; the single command above is all the
service needs to do.

### Option B — Docker

The Docker image is self-contained (the web interface is baked in; a
minimal distroless base). The compose files in this repo are the reference
deployments:

```bash
git clone https://github.com/beforeyouknowit/simplelibrary
cd simple-library

# Full production stack (app + optional CouchDB)
docker compose -f docker-compose.prod.yaml up --build -d

# Or just the app, with named volumes for the database + cover cache:
docker run -d --name simplelibrary -p 8080:8080 \
  -v sl-data:/app/data -v sl-covers:/app/covers \
  -e APP_ENV=production \
  --restart unless-stopped \
  <image>
```

Visit `http://localhost:8080` (or `http://<host>:8080` from any device on
your network). The compose file also runs a Caddy reverse proxy, so the
stack is fully self-contained: by default it mirrors the app on `:80`, and
editing two lines in `.env` (`CADDY_FILE=Caddyfile-https` plus your
`LETSENCRYPT_DOMAIN`) switches it to HTTPS with a Let's Encrypt
certificate that Caddy provisions and renews on its own — the same
`docker compose up -d` applies the change. An opt-in CouchDB container
(`--profile couchdb`) covers database types beyond SQLite; the `docker run`
form is the minimal single-container deployment.

## Quick Start (Development)


### Development Prerequisites

- Go 1.25+
- Node.js 20+ (for frontend development)
- Docker & Docker Compose (optional, for supporting services)

### Local Development (Hot Reload)

```bash
# 1. Configure environment variables
cp .env.example .env
# Edit .env — set DATABASE_TYPE=sqlite for local dev

# 2. Build the frontend (required before running Go server)
cd frontend && npm install && npm run build

# 3. Start the Go server (includes embedded frontend)
cd ../backend && go run .

# Optional: Start the Svelte dev server for hot-reload frontend work
# In a separate terminal:
cd frontend && npm run dev
# Visit http://localhost:3000 (proxies API to Go on :8080)
```

Visit `http://localhost:8080` in your browser. The setup wizard will guide you through initial configuration.

### Testing & Lint

See [test-guide.md](test-guide.md) for the full testing playbook. The standard gate:

```bash
cd frontend && npm test -- --run && npm run build && npm run lint:all
cd ../backend && APP_ENV=development go build ./... && go vet ./... && go test -count=1 ./... && gofmt -l . && golangci-lint run
node scripts/comment-lint.js && node scripts/ip-lint.js   # from the repo root
```

### Docker Compose

```bash
# Development (the WLED + CouchDB containers are opt-in --profile services)
docker compose -f docker-compose.dev.yaml up --build

# Production
docker compose -f docker-compose.prod.yaml up --build
```

Visit `http://localhost:8080` in your browser.

## Application Modes

SimpleLibrary operates in three environments, selected by the `APP_ENV`
environment variable (`.env` file or system environment). `APP_ENV` is
**required** — the Go daemon refuses to start if it is unset or unrecognised:

| Mode        | `APP_ENV` | Intended use                             | What differs from production            |
|-------------|-----------|------------------------------------------|-----------------------------------------|
| Development | `development` | Local development with hot reload | Browser debug handles (`window.__ccDebug`, `window.__canvasDebug`) and console traces |
| Staging     | `staging` | Pre-production verification on real hardware (WLED controllers, Raspberry Pi) | Production behaviour **plus** the browser debug handles |
| Production  | `production` | Day-to-day use | — (everything development-only stripped) |

The Go daemon **refuses to start** if `APP_ENV` is unset or set to an
unrecognised value, so a typo or a missing variable can never silently enable
development behaviour.

### Running each mode

**Development** — hot reload, no Docker required:

```bash
cp .env.example .env            # ships APP_ENV=development (now required)
cd frontend && npm install && npm run dev   # Svelte dev server on :3000
cd backend && go run .                       # Go daemon on :8080
```

**Staging** — the production image with debug tooling retained:

```bash
docker build --build-arg APP_ENV=staging --build-arg FRONTEND_BUILD_MODE=staging \
  -t simplelibrary:staging .
```

**Production** — the default path:

```bash
docker compose -f docker-compose.prod.yaml up --build
# or: ansible-playbook ansible/playbook-prod.yaml
```

### Running unit tests

Test suites are a **development workflow** and are not gated by `APP_ENV` —
`go test` and `vitest` do not read the application's `.env`:

```bash
cd backend && go test -count=1 ./...
cd frontend && npm test -- --run
```

Development-only *features* (browser debug handles, console traces) are
compiled into development and staging builds only; they are absent from
production builds and from unit tests (vitest runs with mode `"test"`).

## WLED Controller Setup

SimpleLibrary talks to any WLED controller on your local network. **Mainline WLED** (flash any ESP32-based board with the standard WLED release) is the primary recommendation; vendor boxes that ship with their **own WLED build pre-flashed** also work as-is — the only differences are the multi-output notes below, so no reflash is required to get started.

### Path 1 — mDNS discovery (recommended)

1. Put the controller on your network and make sure its mDNS/Avahi service is enabled (on by default in WLED).
2. In SimpleLibrary, open **Settings → Network Discovery**. The scan (30 s interval by default) finds verified WLED boxes and lists them under **Discovered WLED Controllers → Available** — **the scan never adopts a controller on your behalf**.
3. Click **[Adopt & Configure]** on the box you want to use:
   - the modal polls the controller and shows its configuration (firmware, address, pixel count, one row per declared LED output);
   - tick the **checkboxes** for the outputs that drive your shelf strips — confirming is explicit, because a multi-output box can otherwise light the wrong strip;
   - if you're not sure which physical strip is which, press the per-output or whole-device **[Identify]** button (a 15-second rainbow wave, then a short fade to black);
   - press **[Adopt Controller]** — the controller is registered and the confirmed outputs are saved in one step.
4. Re-open the modal any time to re-confirm outputs, run Identify, or **[Abandon Controller]** (you must retype the mDNS name; this deletes the controller and its LED mappings — the physical box is untouched, and the scan will not re-offer it).

### Path 2 — manual URL entry

If mDNS doesn't work on your network (managed routers, VLANs, …), the REST API accepts a controller by address: `POST /api/led-controllers` with `lan_url` (e.g. `http://192.0.2.20`) — SimpleLibrary verifies it speaks WLED before registering, and a box the scan had also seen is cleared from the Available list. *(A UI form for this path is a small addition; the endpoint exists today.)*

### Multi-output boxes and firmware eras

Shelf-LED hardware commonly drives its strip on **one output** of the controller (e.g. a WS2812 shift register on a single GPIO). SimpleLibrary addresses strips by the **pixel ranges** each declared output owns, so it works with any layout. The one era difference:

- **Modern (0.15+) builds** report segments with an `out` key, so an animation can be routed to exactly one output — a per-output Identify lights exactly that output's strips.
- **Legacy (≤0.14-era) shapes and some vendor builds** omit `out`; SimpleLibrary then falls back to **pixel-range overlap** — a per-output Identify lights the segments whose pixel ranges overlap that output. On a typical single-strip setup that's exactly the strips you'd expect; on an exotic multi-strip layout it may light more than one strip.

Colour flows, locate highlights, and return animations work on both. The Adopt & Configure modal shows which era the device reports, and a ⚠ badge marks adopted controllers whose outputs you haven't confirmed yet.

> **Tip:** if you'd rather run mainline WLED on a box that ships with a vendor build, the build's pin mapping and configuration are readable over the same WLED HTTP endpoints (`/json/cfg`, `/json/pins`, `/json`) — capture them before flashing, then recreate the pin assignments on mainline.

## Environment Variables

All configuration is driven by environment variables (via `.env` file or system environment):

| Variable | Default | Description |
|----------|---------|-------------|
| `APP_ENV` | *(required)* | Application mode: `development`, `staging`, or `production` (see [Application Modes](#application-modes)) |
| `DATABASE_TYPE` | `sqlite` | Database backend: `sqlite` or `couchdb` |
| `SQLITE_PATH` | `./simplelibrary.db` | SQLite database file path |
| `COUCHDB_HOST` | `localhost` | CouchDB host address |
| `COUCHDB_PORT` | `5984` | CouchDB port |
| `COUCHDB_USER` | *(empty)* | CouchDB username |
| `COUCHDB_PASS` | *(empty)* | CouchDB password |
| `SERVER_HOST` | `0.0.0.0` | HTTP server bind address |
| `SERVER_PORT` | `8080` | HTTP server port |
| `COVER_CACHE_ENABLED` | `false` | Enable local cover image caching |
| `COVER_CACHE_PATH` | `./covers` | Directory for cached cover images |
| `WLED_BRIGHTNESS` | `128` | Global LED brightness (0–255) |
| `WLED_HIGHLIGHT_DURATION` | `10` | Highlight animation duration (seconds) || `WLED_HIGHLIGHT_COLOR_LOCATE` | `#FFD500` | Color for locate animations (also drives canvas highlights + locating status rect) |
| `WLED_HIGHLIGHT_COLOR_RETURN` | `#00FF66` | Color for return animations |
| `WLED_STATUS_COLOR_MISSING` | `#BF0000` | Spine status indicator colour: book marked missing |
| `WLED_STATUS_COLOR_OVERRIDE` | `#BF5000` | Spine status indicator colour: size fit override |
| `MDNS_ENABLED` | `true` | Enable mDNS service discovery |
| `MDNS_INSTANCE_NAME` | `simplelibrary` | mDNS instance name (published as `{name}.local`) |
| `MDNS_SCAN_INTERVAL_SECS` | `30` | How often to scan for new WLED controllers (seconds) |
| `MDNS_IPV6_ENABLED` | `false` | Experimental: enable IPv6 multicast (off by default to avoid macOS binding errors) |
| `HOMEASSISTANT_HOST` | *(empty)* | Home Assistant host (leave empty to disable) |
| `HOMEASSISTANT_TOKEN` | *(empty)* | Home Assistant API token |

## License

Software: [MIT License](LICENSE)
