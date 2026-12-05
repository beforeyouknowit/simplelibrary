# Simple Library — Test Guide

How to run, understand, and extend the **unit tests** across the SimpleLibrary
repo: the **Svelte 5 + Vite** frontend (`frontend/`) and the **Go** backend
(`backend/`).

Everything runs in memory. Frontend tests mount into jsdom with `fetch` and the
API module mocked; Go tests use in-process / temporary stores. **No running
server, database, or LED controller is required** for the standard gates — with
one documented exception (the Go CouchDB suite, §4.4).

---

## 0. TL;DR — the standard gates

From the repo root (`simple-library/`):

```bash
# Frontend — the full unit suite once, then exit
cd frontend && npm run test

# Frontend — production build (embeds the web UI into backend/server/webui/)
cd frontend && npm run build

# Frontend — lint the whole src/ (ESLint + Stylelint)
cd frontend && npm run lint:all

# Go — build, vet, full test suite, format check, lint
cd backend
export APP_ENV=development   # REQUIRED — the app fails fast on unset / unrecognised values
go build ./... && go vet ./...
go test -count=1 ./...
gofmt -l .                   # must print nothing
golangci-lint run            # must report "0 issues"

# Comments, whole repo — no tracker references (ticket / issue / item / wave)
node scripts/comment-lint.js   # must report 0 tracker reference(s)

# Addresses, whole repo — no baked-in IPv4 (real addresses live in .env only)
node scripts/ip-lint.js        # must report 0 baked-in IPv4 address(es)
```

**Baseline (last verified 2026-12-04):** frontend **57 test files / 1423 tests**
passing + production build + lint; Go build / vet / gofmt / `golangci-lint` clean +
full suite passing (the `database` CouchDB tests self-skip when no dev container
is running).

Do not commit over a red gate — fix it, or explain why it is red.

---

## 1. Repo layout (test-relevant)

```
simple-library/
├── frontend/                 # Svelte 5 + Vite + Konva — all the frontend unit tests
│   ├── vitest.config.js      # jsdom env, svelte client-entry alias, setup file
│   ├── package.json          # "test": "vitest run", "test:watch": "vitest"
│   └── src/
│       ├── tests/setup.js    # global mocks (fetch, FileReader, storage shim, …)
│       ├── App.test.js       # boot gate + wizard hash routing
│       ├── views/            # 9 view tests (colocated with the views)
│       ├── components/       # 29 component tests (colocated with the components)
│       └── lib/              # 18 helper-module tests
├── backend/                  # Go module `simplelibrary` — 72 test files in 9 packages
│   ├── config/ database/ services/ server/ wled/ mdns/ devctl/ internal/tz/
│   └── server/webui/         # generated embedded UI — never hand-edit, never tested
├── features/                 # BDD scope specs — documentation only (§5)
└── agent-notes/              # agent working notes (handoff, backlog, scope notes, …)
```

**Colocation convention:** every test file sits next to the module it tests —
`<Name>.test.js` (frontend) / `<name>_test.go` (Go). New files are picked up
automatically; there is nothing to register.

The production build writes into `backend/server/webui/` so the Go server embeds
and serves the UI; tests never touch that output. After a frontend change, run
`npm run build` and restart the Go server to see it served.

The tables in §3 / §4 are a snapshot — list the truth yourself:
`find frontend/src -name '*.test.js'` · `find backend -name '*_test.go'`

---

## 2. Frontend unit tests (Vitest)

### 2.1 Prerequisites

```bash
cd frontend
npm install
```

Node 18+ is sufficient (Vite 5 / Vitest 1.x). No pinning needed:
`src/tests/setup.js` carries a compat shim for Node ≥ 23's built-in web storage
(§2.5).

### 2.2 Running

| Command (from `frontend/`) | What it does |
| --- | --- |
| `npm run test` | the whole suite once (`vitest run`), then exit — CI / final verification |
| `npm run test:watch` | watch mode — re-runs affected tests as files change |
| `npm run dev` | the Vite dev server (your `:3000`, proxying to the Go `:8080`) — for manual / browser work (§6) |
| `npx vitest run src/views/Books.test.js` | one test file |
| `npx vitest run src/components/ -t "snaps the strip"` | only tests whose **name** matches, within a path |
| `npx vitest run --reporter=verbose` | every test name instead of per-file summaries |
| `npm run build` | production build into `../backend/server/webui/` |
| `npm run lint` | ESLint over `src/` (Svelte + JS + test-aware overrides) |
| `npm run lint:css` | Stylelint over `src/**/*.css` |
| `npm run lint:all` | the combined lint gate (`lint` + `lint:css`) — part of the standard gate |

### 2.3 The stack

| Tool | Role |
| --- | --- |
| **Vitest 1.x** | runner + `vi.*` mocking API. `globals: true` (existing files import explicitly — follow the local style) |
| **jsdom** | headless DOM so Svelte can mount |
| **@testing-library/svelte `/svelte5`** | `render` / `fireEvent` / `waitFor` — the **`/svelte5` sub-path is mandatory** (the default export is the Svelte 4 API) |
| **@testing-library/jest-dom** | `toBeInTheDocument()`, `toHaveValue()`, `toBeDisabled()`, … |
| **@testing-library/user-event** | realistic interaction (wrap async clicks in `act(async () => …)`) |

### 2.4 `vitest.config.js` — the `svelte` client-entry alias (important)

A bare `import … from 'svelte'` inside a compiled component resolves to
Svelte's **server** entry under Vitest's Node/SSR resolution, and its lifecycle
functions crash without an SSR context. The config aliases bare `svelte` to
`node_modules/svelte/src/index-client.js` so components mount against the same
runtime the testing library uses. If you see `Cannot read properties of null
(reading 'r')` from `onDestroy` again, check this alias is still present.

### 2.5 `src/tests/setup.js` — what every test gets

- `global.fetch` — mocked for every test; default `{ ok: true, json: () => ({}) }`,
  re-established in a `beforeEach` after `vi.clearAllMocks()`.
- `FileReader` — async `onload` mock (import/export tests).
- `URL.createObjectURL` / `revokeObjectURL` — no-ops;
  `document.createElement('a').click` — spied (download tests assert on it).
- **Web-storage shim (Node ≥ 23):** modern Node ships experimental
  `localStorage` / `sessionStorage` globals that are `undefined` without
  `--localstorage-file`; when the binding is unusable, setup rebinds both to a
  fresh in-memory jsdom `Storage` (a no-op on older Node).
- ⚠️ `vi.clearAllMocks()` resets call **history**, not implementations — a
  `.mockResolvedValue(…)` set in one test can leak into the next test in the same
  file. Configure values per-test.

### 2.6 Svelte 5 pitfalls (the ones that actually bite)

- **Never put an HTML comment inside a tag's attribute list** — in
  `<Shelf <!-- note --> …>`, the parser reads `<!--` as an attribute name and the
  comment's `>` closes the tag early. Comments are fine *between* elements.
- **A `$state` variable and a function of the same name in one `<script>`** is a
  redeclaration compile error — and it breaks every test file that imports the
  component. Name them apart (state `confirmOpen` / handler `performDelete`).
- **DOM flushing is async under jsdom** — a single `await tick()` is not reliable;
  `waitFor(() => expect(…))` on the state you expect, and give modal-internal
  buttons a short real-time settle (≈50–100 ms) before clicking.
- **`waitFor` resolves before the awaited continuation of a mocked promise**
  (cross-realm microtask hops under vitest + jsdom) — put the
  post-continuation assertion *inside* the `waitFor`.
- An undeclared `style` prop on a component tag is **silently dropped** at
  runtime — pass a data prop and set `style` on the component's own root.

### 2.7 Key patterns (copy these into new tests)

```js
// Render a Svelte 5 component (state updates are microtask-flushed)
import { render, fireEvent, waitFor, act } from '@testing-library/svelte/svelte5';
const { container, getByText } = render(MyComponent, { someProp: 42, onEvent: vi.fn() });
```

```js
// Mock the API module — list EVERY named export the module graph imports,
// or the missing ones silently become `undefined` (crash only when called)
vi.mock('../lib/api.js', () => ({ listBooks: vi.fn(), updateLEDMapping: vi.fn() }));
import { listBooks, updateLEDMapping } from '../lib/api.js';

// Stub a Konva-heavy child so the parent's tests stay DOM-only
vi.mock('./ShelvesCanvas.svelte', () => ({ default: vi.fn(() => null) }));
```

```js
// vi.mock factories are hoisted above imports — shared state goes in vi.hoisted:
const testState = vi.hoisted(() => ({ instances: [] }));
vi.mock('konva', () => ({
  default: { Rect: vi.fn((c) => { testState.instances.push(c); /* … */ }), /* … */ },
}));
```

**Konva is faked with an instance-recording mock** — every node records its
`on(event, handler)` registrations so tests can *drive* the canvas:
`editBtn.emit('click')`, `strip.x(132); strip.emit('dragend')`. The full fake
lives in `ContainerCanvas.test.js` (`ShelvesCanvas.test.js` reuses the pattern);
start from there for any new canvas.

`api.test.js` uses small response-builder helpers (`mockJsonResponse`,
`mockErrorResponse`, `mockBlobResponse`) — set `global.fetch.mockReturnValue(…)`,
call the api function, then assert
`expect(global.fetch).toHaveBeenCalledWith(url, options)`.

---

## 3. The frontend suite (snapshot — 2026-12-04)

**57 files / 1423 tests, all green:** 9 views + 29 components + 18 lib +
`App.test.js`. The one-line scopes below are a map, not a contract — read the
file for current truth.

### Views (9 — `src/views/`)

| File | Covers |
| --- | --- |
| `Dashboard.test.js` | stats cards render from the mount fetch; card + quick-action navigation; a failed stats fetch keeps the store values (module-level store — reset it first); scanner / modal stubbed. |
| `Books.test.js` | list pagination + localStorage persistence; live search-as-you-type (300 ms debounce + stale-response guard); the scan-routing contract (the app-level prompt is owned by `App.svelte`); mocks `window.matchMedia` (jsdom lacks it). |
| `Inbox.test.js` | the awaiting-attention table (missing / needs-shelving / located rows + their action buttons); the multi-select toolbar; the return held-light (`"return"` kind); child modals stubbed. |
| `CheckIn.test.js` | the staging queue (rows, de-dupe, ✕, Select All); sequential **Return N** with the 409 fit-block → homeless fallback; auto-navigation only when the queue empties + the setting is on; ISBN validation. |
| `CheckOut.test.js` | the check-out flow: selection, confirm, API call. |
| `Locate.test.js` | the universal search: ISBN validation, live search, results table + matched badges, pagination, the last-10 `locateQueue` upsert; the Recently-located idle list (renders in idle / hides during search / [Clear] / row-click → Book Details / [Locate] re-fires the LED); **the LED is never auto-triggered** ([Locate] is an explicit click). |
| `Settings.test.js` | loading → sections; the mDNS toggle persists via `updateMDNSSettings`; Re-run Setup; Destroy & Reset honours a cancelled second confirm; the settings panels stubbed. |
| `SetupWizard.test.js` | the step-by-step wizard via raw `fetch` (the global mock): the database step's refined contract — pre-fill from `/api/settings` (badge / path box / masked password), the D6 inline validation gates, the `/api/database/verify` check (success / failure blocks Next, a stale ok re-probes on form change), the one-shot `/api/database/config` save (both branches) — then the details / finalization `Next` POSTs, a failed save alerts and stays, Back navigates. |
| `Shelves.test.js` | data loads on mount (one tab per shelf); empty state; tab selection; + Add Shelf; a pending cross-view wizard intent; the ShelfTabs delete flow; canvas / wizard / devices components stubbed. |

### Components (29 — `src/components/`)

| File | Covers |
| --- | --- |
| `LEDStripWizard.test.js` | the LED Strip Configuration wizard: render + progress, step navigation, the step-0 pre-select contract, the conditional **Strip Ratio** step (the per-output ratio + the density inputs); deep multi-step walks are left to browser testing (§7). |
| `EditLEDStripModal.test.js` | the standalone strip editor: every field pre-filled from the mapping, validation (range, controller ceiling, pitch, offsets, density), save → `onSave(full mapping)`, failure → in-modal banner, Cancel / ✕ / Esc, Enter-submits, no double-fire. |
| `StripDensityFields.test.js` | the shared density field pair (packaging LEDs/m + spec px/m) used by the wizard + the edit modal. |
| `ContainerCanvas.test.js` | the centrepiece canvas (the largest file): the instance-recording Konva fake (§2.7); strip selection + glow; drag + edge snapping (corner resolution, Rule F, the perpendicular auto-rotate); the snap preview + zones; physical-rect anchoring; the pixel-start chevron; density-driven dot drawing. |
| `ShelvesCanvas.test.js` | the shelves canvas: shelf / container drawing; switched-off containers dim (every view); the LED summary strips (density-aware); zoom / camera behaviour. |
| `ShelfSidebar.test.js` | the Edit-Containers sidebar: shelf list, per-shelf actions, the camera refit on show / side-flip. |
| `ShelfTabs.test.js` | the shelf tab row: rendering + switching, drag-to-reorder (LocalStorage-only), delete confirmation + focus trap, the post-delete reload. |
| `ShelfWizardModal.test.js` | the create-shelf wizard: grid, spans, per-cell sizing, the create flow. |
| `ContainerDetailsModal.test.js` | the single-page container modal: the sections accordion; the mapping cards (Edit / Locate / Delete); the books list; the shrink-overflow 409 flow; canvas / wizard / book modal mocked. |
| `BookModal.test.js` | the Add/Edit Book modal: ISBN-10 handling + the orange override, in-modal barcode scans, the OpenLibrary lookup, cover upload. |
| `ScanPromptModal.test.js` | the app-level scan prompt: known book → [Show] [Check-In] [Cancel]; unknown → [+ Add this Book]; every dismiss path fires `onCancel`. |
| `LocationSuggestionModal.test.js` | the Store-This-Book placement: suggestion chips, the fit-check skip for dimension-less books, the 409 re-arm, the “Formerly in X” chip, the legacy bare-array contract pin. |
| `ReturnConfirmationModal.test.js` | the “It's back” flow: scan → confirm, mismatch, Return-to / Decide-later / Store resolutions. |
| `IgnoreDecisionModal.test.js` | the container ignore decision (Move / Defer-to-Inbox / Cancel + the result summary). |
| `BatchContainerModal.test.js` | the multi-container batch actions (batch move books / send to inbox). |
| `FitSuggestionPanel.test.js` | the shared fit-suggestion chips (3 + “+N more” + tight flag) behind the store / edit flows; the held lights fire with the `"suggestion"` kind (ticket 74). |
| `WLEDControllerModal.test.js` | the adopt & configure modal: the output cards / tiles, era classification, [Refresh], identify, save / abandon. |
| `WLEDSettingsPanel.test.js` | the WLED settings form (colours incl. the Suggestion Highlight picker, discovery) + save. |
| `WLEDIdentifyButton.test.js` | the identify button: countdown vs **countless** modes, the 30-min backstop. |
| `DevicesPanel.test.js` | the WLED controller list: discovery (incl. the ghost scanning state), connect, per-controller actions. |
| `LibrarySettingsPanel.test.js` | the library settings form (name, dimensions, display options) + save / cancel. |
| `ImportExportPanel.test.js` | the CSV / universal-archive import-export flows (FileReader + anchor-click mocks; the tus upload is covered in `lib/backup-upload.test.js`). |
| `CoverCachePanel.test.js` | the cover cache: the cache-every-ISBN loop, progress, the two per-source clear buttons. |
| `icons/MaskedIcon.test.js` | the shared theme-aware SVG icon: masked rendering, sizing, fill token. |
| `SidebarButton.test.js` | the nav sidebar button: rendering / active state / click. |

### Lib helpers (18 — `src/lib/`)

| File | Covers |
| --- | --- |
| `api.test.js` | every API-client function: endpoint, method, headers, body via the mocked `fetch` (books, circulation, shelves, containers, LED mappings incl. density + ratio, WLED, settings, stats, backup, import/export, covers) + the error paths. |
| `barcode-scanner.test.js` | scanner-likeness detection (the keystroke thresholds), `cleanBarcode`, ISBN-10/13 validation + the 10→13 conversion. |
| `canvas-store.test.js` | the canvas coordinate store: the mm ↔ px scaling math. |
| `focus-trap.test.js` | the shared modal focus trap: focusable discovery, boundary wrap, escape pull-back, cleanup restore, nested traps. |
| `location-format.test.js` | the shared location-label helper: `formatLocationInput` + `isValidLocationLabel`. |
| `spine-colour.test.js` | spine colourimetry: hex/HSB conversion, per-scheme adjustment, the status-band geometry, the WLED-colour resolution (incl. the held suggestion/return split, ticket 74). |
| `theme.test.js` | theme resolution (saved choice → OS → dark) + apply / persist. |
| `search-match.test.js` | the shared search-match helper (the client badge layer re-derives which fields hit). |
| `ledStripTypes.test.js` | the client-side per-type LED defaults (the JS twin of the Go `wled` type table). |
| `led-geometry.test.js` | LED strip geometry: edge placement, the length / pitch / density derivation, the dot layout shared by both canvases + the wizard. |
| `shelf-colour.test.js` | the shelf colour derivation. |
| `shelf-spines.test.js` | the spine-layout computation for the shelves summary canvas.
| `shelf-grid.test.js` | the shelf grid + span computation. |
| `shelf-tab-order.test.js` | the shelf tab-ordering helper (the server-owned `tab_order` round-trip). |
| `backup-upload.test.js` | the resumable chunked (tus) upload logic for the universal archive. |
| `wheel-zoom.test.js` | the smart wheel-zoom math (asymmetric in / out steps + the just-visible floor). |

### App shell

| File | Covers |
| --- | --- |
| `src/App.test.js` | the boot gate (incomplete library → wizard on load), `#/wizard` hash routing, re-run clears the flag without blanking the name / timezone. |

---

## 4. Go backend unit tests

### 4.1 Prerequisites

- Go **1.25** (`go.mod`: 1.25.0). No C toolchain needed — the SQLite driver
  is the pure-Go `modernc.org/sqlite` (no CGO).
- **`APP_ENV` must be set** — the app fails fast on an unset or unrecognised
  value. Use `APP_ENV=development` for all local test work.

```bash
cd backend
export APP_ENV=development
```

### 4.2 Running

| Command (from `backend/`) | What it does |
| --- | --- |
| `go build ./...` | compile everything (embed + type errors) |
| `go vet ./...` | static analysis |
| `go test -count=1 ./...` | the **full suite** (`-count=1` bypasses the result cache) |
| `go test -count=1 ./server/` | one package |
| `go test -count=1 ./server/ -run TestCreateShelf` | tests matching the name regex |
| `go test -count=1 -race ./wled/` | race detector — run it on the packages you touched |
| `gofmt -l .` | the format gate — must print nothing |
| `golangci-lint run` | the lint gate (govet / staticcheck / errcheck / unused / ineffassign / revive) — must report `0 issues` |

### 4.3 The packages (72 test files)

| Package | Files | Covers |
| --- | --- | --- |
| `.` (root) | 2 | boot / app-mode fail-fast; the dev gate |
| `config` | 2 | env parsing + the `APP_ENV` aliases / fail-fast; the dev gate |
| `database` | 6 | the SQLite store (schema + append-only migrations + CRUD), the shared search predicate, the CouchDB store (⚠️ §4.4), the boot merge of the persisted database-backend choice, the bounded-retry resilience wrapper, the dev gate |
| `services` | 12 | the book service (incl. scan routing), shelf service (incl. duplicate), container service, fit service (overflow + shrink), CSV service, cover cache, OpenLibrary client, demo data, the backup / restore pipeline, the dev gate |
| `server` | 28 | HTTP handlers per domain: books, shelves (+ duplicate), containers, circulation (inbox / scan / check-in / check-out), LED (mappings incl. density + ratio, adopt, drift, delete), WLED status, settings, the setup wizard's database step (verify probe + one-shot config save), setup, import/export, backup, stats, overflow, network discovery — + ISBN validation, the websocket broadcast, the dev gate |
| `wled` | 17 | the device client (incl. check-in reconciliation + full-list segment writes), the manager + status, output parsing (incl. era classification), the LED type table, the physical:virtual ratios, identify (incl. effect-name lookup), held highlights (suggestion/return split), confirmation, config-write, provision, neutral takeover, the dev gate |
| `mdns` | 3 | discovery register / resolve + the log-filter noise suppression; the dev gate |
| `devctl` | 1 | the development-control helper (the `window.__ccDebug` / `window.__canvasDebug` handles) |
| `internal/tz` | 1 | the tzdata freshness rollover (BC PCT) |

**Cross-layer JSON contracts:** handler tests post the **literal JSON shape the
frontend sends** (the pattern: `TestCreateShelfGrid_WizardPayloadContract`).
Go's decoder silently zero-fills absent keys, and the two suites live in
different languages — a key drift between a Svelte payload and a Go struct tag
passes **both** suites and only fails in the browser. When adding / renaming a
request field, grep the Go struct tag **and** the Svelte payload site in the
same pass.

### 4.4 ⚠️ The CouchDB live-container caveat

The `database` CouchDB tests target the **live dev CouchDB** (your real data)
**when that container is running**, and self-skip when it is down. So:

```bash
# Container DOWN (the normal case) — the full suite is safe:
go test -count=1 ./...

# Container UP — never run the whole package; scope to the pure + SQLite-temp tests
# (adjust the pattern to the test names of the moment):
go test -count=1 ./database/ -run 'SQLite|Search'
```

The other packages never touch the live store — run them as usual.

### 4.5 The dev gate

Several packages carry a `devgate_test.go`: their tests only run under
`APP_ENV=development` and self-skip in `production` — part of why
`export APP_ENV=development` is a prerequisite, not a nicety.

---

## 5. The BDD scope specs (`features/`)

The 16 `features/*.feature` files (numbered `01-setup-wizard` …
`16-container-management`, plus a `README.md` and a `godog.go` seed) are the
curated **v1 scope specs** — written documentation, **not executable yet** (the
dev-gated Gherkin runner is a v2 backlog item). Read them as the behavioural
source of truth for the shipped features; there is no test command for them in
v1. The convention is to update the matching spec when a feature's behaviour
changes.

---

## 6. Browser / visual testing — a separate playbook

Unit tests do not verify pixels. For real-browser work — dev-stack ports, the
navigation recipe, the Konva-querying gotchas, the drag-delta rule, the
mid-drag rebuild flake + retry pattern — read
**`agent-notes/playwright-testing.md`** first. Playwright is a regular
dependency in `frontend/package.json`; your own field test in the app is the
final verdict.

---

## 7. Known limitations (frontend)

- **Konva is mocked, not rendered** — the canvas tests verify *what* the
  component asks Konva to draw (node names, configs, handler wiring) and *how*
  it reacts to simulated events; they do not verify pixel output.
- **Multi-step async wizards are flaky under jsdom** (interleaved async API
  calls + Svelte reactivity) — `LEDStripWizard.test.js` asserts the early steps
  + the contracts that matter; cover a full step walk in the browser.
- **Prop-object mutation** — `CoverCachePanel` mutates the `coverCache` prop in
  place (the parent owns it in the app); in tests the prop is a static object,
  so assert the mutations on the *object*, not the re-rendered DOM.
- **Mock call-accounting can go stale in full-suite runs** — assert the
  contract (the call that matters) rather than cumulative counts where the
  behaviour is already pinned in the child component's own file.

## 8. Extending the tests

**Add a test for a new component:** create `src/components/<Name>.test.js`
(colocated — picked up automatically). Minimal skeleton:

```js
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, waitFor } from '@testing-library/svelte/svelte5';

vi.mock('../lib/api.js', () => ({ listThings: vi.fn() }));
import { listThings } from '../lib/api.js';
import MyComponent from './MyComponent.svelte';

describe('MyComponent', () => {
  beforeEach(() => { listThings.mockResolvedValue({ success: true, data: [] }); });

  it('renders its heading', () => {
    const { getByText } = render(MyComponent, { /* props */ });
    expect(getByText('My Heading')).toBeInTheDocument();
  });
});
```

**Checklist when a component changes and a test breaks:**

1. New prop with a default? Pass it explicitly in `render()` if the test cares.
2. New import from `../lib/api.js`? Add it to the `vi.mock` factory **and** the
   import list (an unlisted export silently becomes `undefined`).
3. New Konva-heavy child? Stub it (`default: vi.fn(() => null)`) or copy the
   Konva mock from `ContainerCanvas.test.js`.
4. New class / element the test queries? Prefer stable `class` hooks; if you
   must, add one in the component (a test should not require renaming
   production markup unnecessarily).
5. `vi.clearAllMocks()` preserves implementations — if a test suddenly sees
   "stale" mock data, the previous test in the file configured it. Set the mock
   inside your test.

**Removing a feature:** delete the corresponding `describe` blocks (or the whole
file) — Vitest only runs files matching `src/**/*.test.{js,ts}`.

**Go:** one `_test.go` file per concern, colocated in the package; new tests
are picked up by `go test ./…` automatically. Mirror new request fields in a
handler contract test that posts the literal JSON shape the frontend sends
(§4.3).

---

## 9. Troubleshooting

| Symptom | Likely cause / fix |
| --- | --- |
| `Cannot read properties of null (reading 'r')` from `onDestroy` | the `svelte` → client-entry alias in `vitest.config.js` is missing (§2.4). |
| `ResizeObserver is not defined` | jsdom lacks it — a no-op stub before the component import (the canvas tests do this). |
| `window.matchMedia is not a function` | jsdom lacks it — mock it in the test file (the Books tests do this). |
| `localStorage` / `sessionStorage` is `undefined` (Node ≥ 23) | the setup-file storage shim (§2.5) is not in `setupFiles` — check `vitest.config.js`. |
| `Cannot read properties of undefined (reading '…')` from a component | a named export missing from a `vi.mock` factory (checklist item 2). |
| Assertion passes alone, fails in the full suite | mock-implementation leakage between tests in the same file (§2.5), or stale call-accounting (§7). |
| `getByText` finds multiple elements | scope the query (a row-scoped helper, as in `CoverCachePanel.test.js`). |
| Tests hang | a `waitFor` whose condition never holds — raise the timeout briefly or log `container.innerHTML`. |
| `attribute_duplicate` / `block_unexpected_close` compile errors | an HTML comment inside a tag's attribute list (§2.6). |
| Every file importing a component fails to compile | a `$state` + a function of the same name in one `<script>` (§2.6). |
| Go: refuses to start / fail-fast error | `APP_ENV` unset or unrecognised — `export APP_ENV=development` (§4.1). |
| Go: driver `unknown driver \"sqlite\"` error | a stale test binary from the mattn era — `go clean -testcache` and re-run. |
| Go: `database` tests writing to your real data | the dev CouchDB container is up — §4.4 (scope with `-run`, or stop the container). |

---

## 10. Verifying before you commit

```bash
cd frontend && npm run test && npm run build && npm run lint:all   # full suite + embed + lint
cd ../backend
export APP_ENV=development
go build ./... && go vet ./... && go test -count=1 ./... && gofmt -l . && golangci-lint run
```

Both green → commit. Frontend changes also need you to **restart the Go server
(`:8080`)** + **flush-reload** to see the re-embedded UI — say so in the report.
