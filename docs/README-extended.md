# SimpleLibrary (Extended Readme)

**A super-simple library management system.**

SimpleLibrary is an open-source, self-hosted application for organizing your physical book collection. You can scan ISBN-13 barcodes with a USB scanner, get metadata auto-populated from OpenLibrary, track your book's check-in/check-out status, and optionally use addressable LED strips and a WLED controller to visually highlight book locations on your physical shelves.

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

## Architecture

```
┌─────────────┐     ┌──────────────┐     ┌──────────────────┐
│   Browser    │◄───►│    Caddy     │◄───►│  Go Daemon       │
│  (Svelte SPA)│     │  (Reverse    │     │  (HTTP + WS)      │
│   at /       │     │   Proxy +    │     │                  │
└─────────────┘     │  Let's Encrypt│     │  ┌──────────────┐ │
                    └──────────────┘     │  │ Store Interface│ │
                                         │  └───────┬────────┘ │
                    ┌──────────────┐     │        ┌─┴────────┐ │
                    │   CouchDB    │◄────┼────────┤ SQLite   │ │
                    │  (optional)   │    │        └──────────┘ │
                    └──────────────┘    │  ┌──────────────┐   │
                                        │  │ WLED Manager  │   │
                    ┌─────────────┐     │  │ (WS + HTTP)  │   │
                    │  WLED (ESP32)│◄───┼──┤ mDNS        │   │
                    │  LED Pixels  │     │  Discovery    │   │
                    └─────────────┘     │  Home Assist. │   │
                                        │  WebSockets   │   │
                                        └───────────────┘
```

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
| Development | `development` | Local development with hot reload | Browser debug handles (`window.__ccDebug`, `window.__shelvesCanvasDebug`) and console traces |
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

**Staging** — production behaviour with the browser debug handles retained
(pre-production verification on real WLED hardware), one command:

```bash
docker compose -f docker-compose.staging.yaml up --build -d
```

(the file sets `APP_ENV=staging` + `FRONTEND_BUILD_MODE=staging` as build
args; no Caddy — verify directly on `:8080`)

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

## Project Structure

```
simple-library/
├── .env.example              # Environment variable template (APP_ENV, database, WLED, mDNS, …)
├── Caddyfile                 # Caddy reverse proxy config
├── Dockerfile                # Multi-stage build (pure-Go + Svelte → distroless/cc)
├── docker-compose.dev.yaml   # Dev compose (app + opt-in WLED/CouchDB profiles)
├── docker-compose.prod.yaml  # Production compose (app + Caddy + opt-in CouchDB)
├── docker-compose.staging.yaml # Staging compose (app + opt-in CouchDB, debug handles, no Caddy)
├── test-guide.md             # How to run and extend the test suites
├── scripts/
│   ├── comment-lint.js       # Gate: no tracker references in code comments
│   ├── ip-lint.js            # Gate: no baked-in IPv4 addresses
│   ├── update-tzdata.sh      # Regenerate the embedded IANA time zone snapshot
│   └── reset-dev-db.sh       # Reset the development database
├── ansible/                  # Ansible playbooks
│   ├── playbook-dev.yaml     # Local development setup
│   └── playbook-prod.yaml    # Production deployment
├── features/                 # BDD feature files (Cucumber/Gherkin, 16 specs)
│   ├── 01-setup-wizard.feature … 16-container-management.feature
│   └── README.md + godog.go  # Convention + v2 runner seed
├── agent-notes/              # Agent working state (gitignored)
│   ├── issues.md             # Live ticket index (v1 / v2 / recently-done)
│   ├── tickets/              # One file per ticket (spec, decisions, comments)
│   └── agents/               # code-standards, domain, issue-tracker, triage-labels
├── frontend/                 # Svelte 5 + Vite web application (SPA)
│   ├── package.json
│   ├── vite.config.js        # Builds to ../backend/server/webui/
│   └── src/
│       ├── main.js           # Entry point
│       ├── App.svelte        # Root component with SPA navigation
│       ├── lib/              # Shared stores, API client (api.js, stores.js)
│       ├── components/       # Reusable UI components
│       │   └── BarcodeScanner.svelte  # HID scanner detection + search UI
│       └── views/            # Page components (9 views)
│           ├── Dashboard.svelte        # Stats grid + barcode scanner + stop-all-animations
│           ├── Books.svelte            # Book list / icon-view & search
│           ├── Inbox.svelte            # Triage queue (missing / needs-shelving / located)
│           ├── CheckIn.svelte          # Staging queue for returns
│           ├── CheckOut.svelte         # Check-out flow
│           ├── Locate.svelte           # Universal search + LED locate + history
│           ├── Shelves.svelte          # Shelf management (canvas + sidebar + wizard)
│           ├── Settings.svelte         # Full settings (library, WLED, covers, import/export, destroy)
│           └── SetupWizard.svelte      # First-run onboarding (DB + WLED adoption)
└── backend/                  # Go backend
    ├── go.mod / go.sum
    ├── main.go               # Application entry point & DI wiring
    ├── config/               # Configuration parsing (.env)
    ├── database/             # Pluggable backend interface + implementations
    │   ├── store.go          # Store interface definition (all backends implement this)
    │   ├── sqlite_store.go   # SQLite implementation (primary dev target)
    │   └── couchdb_store.go  # CouchDB implementation (kivik v3)
    ├── homeassistant/        # Home Assistant integration client
    ├── internal/tz/          # Time zone data: startup freshness check + embedded tzdata snapshot
    ├── mdns/                 # mDNS discovery (WLED + peer instances)
    ├── models/               # Shared data structures
    │   ├── Book, BookInbox, Shelf (grid layout), Container (display labels)
    │   ├── LEDMapping (separate entity: container→controller pixel ranges)
    │   ├── LEDController, BookTransaction, SystemLog, User, LibraryConfig
    │   └── Layout constants (horizontal, vertical, zigzag, diagonal)
    ├── server/               # HTTP REST API + WebSocket server
    │   ├── http.go           # REST endpoints + embedded static file serving
    │   ├── websocket.go      # Plain WebSocket real-time sync (gorilla/websocket)
    │   └── webui/            # Built frontend assets (embedded via go:embed)
    ├── services/             # Business logic layer
    │   ├── setup_service.go  # Setup wizard flow
    │   ├── book_service.go   # ISBN scanning, checkin/checkout (with inbox dedup)
    │   ├── openlibrary.go    # OpenLibrary API client (covers + metadata)
    │   ├── shelf_service.go  # Grid creation, container generation, LED mapping wizard
    │   ├── covercache.go     # Cover image caching service (download, store, serve)
    │   └── csvservice.go     # CSV import/export for books and system configuration
    ├── devctl/             # Development-control helpers (debug handles)
    └── wled/                 # WLED controller manager (HTTP + WebSocket)
        ├── manager.go        # Multi-controller coordination, onCheckin wiring
        ├── client.go         # Per-controller WS/HTTP, full-list segment writes, check-in reconciliation, neutral takeover
        ├── identify.go       # Identify animation (effect-name lookup, running wave, confirm)
        ├── held.go           # Held highlights (suggestion/return split, pulse, segment lifecycle)
        ├── effects.go        # Effect-name → effect-id resolution (vendor-build safe)
        ├── config_write.go   # Full-list segment-array read-modify-write (clobber-proof)
        ├── outputs.go        # Output parsing + era classification
        ├── led_types.go      # Per-type LED defaults (colour order, channels)
        ├── led_types_meta.go # LED-type metadata tables
        ├── ratios.go         # Physical:virtual pixel ratio math
        └── provision.go      # LED strip provisioning (type, length, mA/LED, PSU estimate)
```

## Data Model

### Shelf (Furniture Piece)

A physical bookshelf with a grid layout. Containers are auto-generated from the grid dimensions.

| Field             | Type     | Description                                      |
|-------------------|----------|--------------------------------------------------|
| `shelf_uuid`      | string   | Unique identifier                                |
| `letter`          | string   | "A" through "Z" (scaffolded for AA–ZZ later)    |
| `description`     | string   | Optional human-readable label                     |
| `grid_rows`       | int      | Number of rows in the grid                        |
| `grid_columns`    | int      | Number of columns in the grid                     |
| `fill_order`      | string   | `"reading"` or `"waterfall"`                      |
| `container_width` | float    | Uniform container width (mm)                      |
| `container_height`| float    | Uniform container height (mm)                     |
| `container_depth` | float    | Uniform container depth (mm)                      |

### Container (Storage Cell)

An individual cell within a shelf grid. LED mapping is handled through separate `LEDMapping` records.

| Field             | Type     | Description                                      |
|-------------------|----------|--------------------------------------------------|
| `container_uuid`  | string   | Unique identifier                                |
| `belongs_to_shelf`| string   | Parent shelf UUID                                |
| `grid_row`        | int      | 0-based row index in the grid                    |
| `grid_column`     | int      | 0-based column index in the grid                 |
| `display_label`   | string   | Computed label: `"A-1"`, `"D-8"`                 |
| `width`           | float    | Physical width (mm) — per-container override     |
| `height`          | float    | Physical height (mm)                              |
| `depth`           | float    | Physical depth (mm)                               |
| `diagonal_edge`   | string   | JSON string for staircase/sloped edges (scaffolded) |

### LEDMapping (Pixel Range → Container)

Links a container to one or more pixel ranges on a WLED controller. Up to 8 mappings per container.

| Field                  | Type     | Description                                      |
|------------------------|----------|--------------------------------------------------|
| `mapping_uuid`         | string   | Unique identifier                                |
| `belongs_to_container` | string   | Container UUID                                   |
| `controller_uuid`      | string   | WLED controller UUID                             |
| `pixel_start`          | int      | Start index on controller output                 |
| `pixel_end`            | int      | End index (inclusive)                            |
| `layout`               | string   | Direction/orientation enum                       |
| `order_index`          | int      | Sequence position for insert/append ordering     |

**Layout options:** `horizontal-lefttoright`, `horizontal-righttoleft`, `vertical-toptobottom`, `vertical-bottomtotop`, `zigzag`, `diagonal-bottomlefttotopright`, `diagonal-toplefttobottomright`, `diagonal-toprighttobottomleft`, `diagonal-bottomrighttotopleft`

### LEDController (WLED Device)

| Field               | Type     | Description                                      |
|---------------------|----------|--------------------------------------------------|
| `controller_uuid`   | string   | Unique identifier                                |
| `name`              | string   | Controller name                                  |
| `avahi_name`        | string   | mDNS hostname                                    |
| `lan_url`           | string   | HTTP base URL (e.g., `http://192.0.2.100`)      |
| `connection_type`   | string   | `"websocket"` or `"http"`                        |
| `connected`         | bool     | Current connection status                        |
| `pixel_count`       | int      | Total number of addressable pixels               |
| `configured`        | bool     | `true` once the user confirmed the device's LED outputs (Adopt & Configure modal) |
| `confirmed_outputs` | array    | The user-confirmed outputs: `{index, label, pixel_start, pixel_end}` per output — the constraint the mapping wizard enforces |

## API Endpoints

All API routes are prefixed with `/api/`:

### Health & Configuration

| Method | Endpoint                  | Description                    |
|--------|---------------------------|--------------------------------|
| GET    | `/api/health`             | Health check                   |
| GET    | `/api/config`             | Get library configuration      |
| POST   | `/api/config`             | Update library configuration   |

### Setup Wizard

| Method | Endpoint                  | Description                    |
|--------|---------------------------|--------------------------------|
| GET    | `/api/setup`              | Get current setup state        |
| POST   | `/api/setup`              | Update setup wizard step       |

### Books & Inbox

| Method | Endpoint                        | Description                    |
|--------|---------------------------------|--------------------------------|
| GET    | `/api/books`                    | List all books                 |
| GET    | `/api/books/search?q=...`       | Search by title, author, ISBN  |
| POST   | `/api/books/scan`               | Scan ISBN barcode              |
| GET    | `/api/inbox`                    | List inbox entries             |
| POST   | `/api/books/inbox/confirm`      | Confirm inbox entry to library |

### Shelves & Containers

| Method | Endpoint                            | Description                                  |
|--------|-------------------------------------|----------------------------------------------|
| GET    | `/api/shelves`                      | List all shelves                             |
| GET    | `/api/shelves/suggest-letter`       | Get next available shelf letter              |
| POST   | `/api/shelves/grid`                 | Create shelf + auto-generate containers      |
| GET    | `/api/containers`                   | List all containers                          |
| POST   | `/api/containers`                   | Update container dimensions / diagonal edge  |

### LED Controllers (WLED devices)

| Method | Endpoint                        | Description                                      |
|--------|---------------------------------|--------------------------------------------------|
| GET    | `/api/led-controllers`          | List adopted WLED controllers                    |
| POST   | `/api/led-controllers`          | Add a controller by URL (verifies it speaks WLED first) |
| GET    | `/api/led-controllers/discovered` | WLED boxes the mDNS scan verified but you have not adopted (in-memory) |
| GET    | `/api/led-controllers/inspect?lan_url=` | Poll a controller's identity + declared LED outputs (works on un-adopted boxes) |
| POST   | `/api/led-controllers/adopt`    | Adopt a controller (`{name?, lan_url, avahi_name?, confirmed_outputs?}`) — creates the row + saves the confirmed outputs |
| POST   | `/api/led-controllers/configure` | Save the user-confirmed output ranges (`{controller_uuid, confirmed_outputs}`) |
| POST   | `/api/led-controllers/abandon`  | Delete the controller + its LED mappings; the box is not re-offered by the scan |
| POST   | `/api/led-controllers/identify` | Play the Identify animation (`{controller_uuid \| lan_url, output}` — `output` -1 = whole device) and return its duration |
| GET    | `/api/led-controllers/outputs`  | Re-read a controller's declared outputs         |

### LED Mapping Wizard

| Method | Endpoint                        | Description                                      |
|--------|---------------------------------|--------------------------------------------------|
| POST   | `/api/led-mappings`             | Map LEDs to container (append or insert mode)    |
| POST   | `/api/led-test`                 | Test pixel animation on a range                  |

### Statistics & Other

| Method | Endpoint                        | Description                    |
|--------|---------------------------------|--------------------------------|
| GET    | `/api/stats`                    | Library statistics             |

### Cover Image Caching

| Method | Endpoint                        | Description                    |
|--------|---------------------------------|--------------------------------|
| GET    | `/api/covers/stats`             | Cover cache statistics         |
| POST   | `/api/covers/cache`             | Cache cover for a specific ISBN|
| POST   | `/api/covers/clear`             | Clear all cached covers        |

Cached covers are served from `/covers/{isbn13}.{ext}` when the cache is enabled.

### Import / Export (CSV)

| Method | Endpoint                        | Description                    |
|--------|---------------------------------|--------------------------------|
| GET    | `/api/export/books`             | Export book library as CSV     |
| POST   | `/api/import/books`             | Import books from CSV          |
| GET    | `/api/export/config`            | Export system config as CSV    |
| POST   | `/api/import/config`            | Import system config from CSV  |

**Book export** includes: UUID, ISBN-13, title, authors, publisher, dimensions, status, and cover URL.
**Config export** includes: shelves (with grid layout), containers (with display labels), LED mappings, controllers, and library settings.
**Import** is idempotent — existing records are updated by UUID; new records are created.

## WebSocket Events

Endpoint: `ws://host/ws` (plain WebSocket, no framework required)

The frontend establishes a native WebSocket connection to `/ws` on the backend.
Messages are JSON objects with `type` and `payload` fields. Automatic reconnection
with 3-second backoff is handled client-side.

| Event               | Direction       | Description                              |
|---------------------|-----------------|------------------------------------------|
| `scan_isbn`         | Client→Server   | Barcode scan from HID scanner            |
| `locate_book`       | Client→Server   | Request LED location highlight           |
| `return_book`       | Client→Server   | Process book return via scan             |
| `stats_updated`     | Server→Client   | Real-time library statistics             |
| `book_updated`      | Server→Client   | Book record changed                      |
| `inbox_updated`     | Server→Client   | Inbox entry added or confirmed           |
| `led_highlight_active` | Server→Client | LED highlight animation in progress      |

## Settings Page

The Settings page (`/settings`) provides a comprehensive interface for managing all system configuration:

### 📚 Library Settings
- **Library Name** — Display name for your library instance
- **Timezone** — Dropdown of common IANA timezones (UTC, America/*, Europe/*, Asia/*, etc.)
- **Sort Order** — Default book sorting: None (as added), By Author, or By Title
- Persists to database with save confirmation toast

### 🗄️ Database Info (Read-Only)
- Current backend type (SQLite/CouchDB) displayed as badge
- Note about re-running setup wizard to switch backends

### 💡 LED Lighting
- **Global Brightness** — Slider (0–255) with percentage display; applies to connected controllers immediately
- **Locate/Return Colors** — Native color picker + hex text input for custom highlight colors
- **Highlight Duration** — Slider (1–60s) for how long LED animations persist
- Applies brightness to all connected WLED controllers on save

### 🔍 Network Discovery
- mDNS status, instance name, and scan interval (environment-variable configured; changes require a restart)
- **Discovered WLED Controllers** — collapsible panel with two sections:
  - **Available** — verified WLED boxes the scan found that you have *not* adopted (green status + **[Adopt & Configure]**); the scan never adopts a controller on your behalf
  - **Adopted** — controllers registered in the library (live Connected/Offline status, pixel count, a ⚠ badge while their outputs are unconfirmed)
- **[Adopt & Configure]** opens a modal: the polled firmware / pixel / per-output configuration, **confirmation checkboxes** for each declared LED output, per-output + whole-device **[Identify]** animations (rainbow wave, 15 s + fade), **[Adopt Controller]** / **[Save Configuration]**, and **[Abandon Controller]** (retype the mDNS name to confirm — deletes the controller and its LED mappings; the physical box is untouched)
- See [WLED Controller Setup](#wled-controller-setup) for the onboarding walkthrough

### Home Assistant (Read-Only)
- Connection status badge, host display, masked token
- Configured via `HOMEASSISTANT_HOST` and `HOMEASSISTANT_TOKEN` environment variables

### Cover Image Cache
- Status badge (Enabled/Disabled), cache directory path, cached count, disk usage
- **Cache All Book Covers** — Iterates library and downloads each cover with progress indicator
- **Clear Cache** — Removes all cached images (confirmation dialog required)
- Configured via `COVER_CACHE_ENABLED` and `COVER_CACHE_PATH` environment variables

### Import / Export
- **Book Library** — Export/import books as CSV (titles, authors, ISBNs, dimensions, status)
- **System Configuration** — Export/import shelves, containers, LED mappings, controllers, and settings
- Import is idempotent: updates existing records by UUID; creates new ones
- Results show success counts with expandable error lists

### Maintenance
- Re-run setup wizard button with confirmation dialog

## Dashboard & Barcode Scanner

The Dashboard is the landing page for SimpleLibrary, featuring:

- **HID Barcode Scanner** — Global keyboard listener that detects barcode scanner input via timing analysis (1–50ms inter-key delay vs. 80–200ms for human typing). Automatically searches the library and OpenLibrary on scan.
- **Scan Results** — Three states: ✅ Book found in library (with cover, status badges), 📥 New book added to inbox (with "Review in Inbox" navigation), ⚠️ Error states with clear messaging
- **Stats Grid** — Real-time statistics (total books, checked in/out, missing, inbox count, shelves) synced via native WebSockets
- **Quick Actions** — Navigation buttons for adding books, checking out, returning, and managing shelves
- **Connection Status** — WebSocket connection indicator with pulse animation when reconnecting

## LED Mapping Wizard Flow

1. **Select a container** (e.g., `A-3`) to map LEDs for
2. **Choose a WLED controller** from the discovered list
3. **Identify pixel range:**
   - If no existing mappings: play rainbow scan across all outputs to help identify the correct output
   - If existing mappings exist: ask whether to scan the same outputs or other available outputs
4. **Choose mode:**
   - **Append**: Add mapping to the end of existing container mappings
   - **Insert**: Place mapping before a specific container, shifting downstream pixel ranges
5. **Configure segments** (1–8 per container):
   - Dual-anchor slider for `pixel_start` and `pixel_end`
   - Layout selector (horizontal, vertical, zigzag, diagonal)
   - Live green-on-cyan scanner animation plays on the selected range while adjusting
6. **Save mapping:** Plays a 3-second confirmation animation (250ms fade-in green → white sparkle for 2.5s → 250ms fade-out)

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
Hardware (future): CERN OHL-S v2
