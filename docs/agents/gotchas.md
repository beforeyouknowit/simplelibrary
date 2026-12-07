# Build & Tooling Gotchas

> The persistent, **tracked** store of verified gotchas and the standing
> rules they produced. `AGENTS.md` points here; read it before touching the
> frontend build, Docker, or the Makefile surface.
>
> **The one rule that keeps this file alive:** if you root-cause a
> non-obvious gotcha (build tooling, framework semantics, platform
> behaviour), add or update its entry **in the same turn** — never leave it
> in chat, a ticket comment, or your head. One entry per *class* of gotcha,
> not per incident (append the new incident to the entry's Source line).
>
> Rules a linter can enforce (no ticket/issue/phase references in comments,
> no baked-in IPv4 outside the `.env` files, code style) live in the lint
> spine — see `agent-notes/agents/code-standards.md`. This file is for what
> a linter cannot catch.

**Entry format:** Symptom → Root cause → Standing rule → Verification →
Source.

---

## Vite build modes: `import.meta.env.DEV` is NOT mode-derived

- **Symptom:** code gated on `import.meta.env.DEV` behaves identically in
  `--mode staging` and `--mode production` builds — e.g. the two bundles
  come out **byte-identical**, or a "staging keeps debug features" build
  silently has none.
- **Root cause:** Vite forces `NODE_ENV="production"` for *any* `vite build`
  and builds the env object as `{ MODE: mode, DEV: !isProduction, PROD:
  isProduction }` (confirmed in the installed vite 5 source). `DEV` means
  "not a production build" — which is false for staging too. `MODE` is the
  only core value that distinguishes build modes.
- **Standing rule:** gate anything that must differ between non-dev build
  modes on `import.meta.env.MODE` (string compare). The SPA's debug gate
  (`frontend/src/lib/dev-gate.js`) does exactly this and documents the
  trade-off in its module comment.
- **Verification:** `make check-build-modes` (backend/) or the manual matrix
  in the next-but-one entry.
- **Source:** #110 (the staging debug handles).

## The svelte compiler tree-shakes const-gated blocks in ANY non-dev build

- **Symptom:** an `if (someLocalConst) { … }` block or `{#if}` vanishes from
  a `--mode staging` bundle even though the gate "should" be true there.
- **Root cause:** `@sveltejs/vite-plugin-svelte` derives its `isProduction`
  from `NODE_ENV` — true for staging builds too — so the svelte *compiler*
  takes the production path: it constant-folds local gates and drops the
  blocks **before** Vite/rollup ever substitute `import.meta.env`.
- **Standing rule:** a gate that must survive the svelte pass yet vary by
  mode must read through something the compiler cannot see through — the
  project's pattern is a `globalThis` property set at module scope + a
  function call (`IS_DEBUG_BUILD()` in `frontend/src/lib/dev-gate.js`).
  Know the trade-off: such blocks are kept-but-**inert** in production
  builds (a few KB of dead code) — documented and intended, not a bug.
- **Verification:** grep the built bundle for a string only the gated block
  contains; run `make check-build-modes`.
- **Source:** #110.

## `vite build` with an outDir outside the project root: `emptyOutDir` is unreliable

- **Symptom:** stale `backend/server/webui/assets/index-*.js` from an earlier
  build sit next to (or instead of) the new one; `ls -t … | head -1` picks a
  pre-build file, so you "verify" a bundle you never built.
- **Root cause:** the SPA builds into `../backend/server/webui` (the
  go:embed directory — outside the frontend project root); Vite's `emptyOutDir`
  behaves inconsistently for such directories, so old hashed assets can
  survive a build.
- **Standing rule:** always read the asset name **from the build output**
  (the `webui/assets/index-…js` line in vite's log) and verify through that
  exact path — never `ls`-guess. For a guaranteed-clean rebuild, use
  `make webui` (it wipes the embed dir itself, then rebuilds).
- **Verification:** after any frontend change, rebuild and confirm the
  served/built file matches the name in the build log.
- **Source:** #110 (the check that caught the first fix's residual bug);
  the `make webui` workaround predates it; #114 — a frontend-only change
  was "missing" on `:8080` because a Go restart re-embeds whatever the last
  *build* left in `server/webui` (a Dec 5 bundle); `make webui` + a Go
  recompile surfaced it (live-verified via Playwright on the Vite origin).

## The go:embed `webui` directory must never be empty

- **Symptom:** `go build` fails with `pattern server/webui: no matching
  files` after a frontend build.
- **Root cause:** `emptyOutDir` wiping the embed directory removes even the
  checked-in `.gitkeep`; Go refuses to build with an empty embed pattern.
- **Standing rule:** `frontend/vite.config.js`'s `copyStaticAssets` plugin
  restores `server/webui/.gitkeep` in `closeBundle`; `make webui` /
  `make clean` touch it explicitly. If you change the vite build config,
  keep the guarantee — and re-run `make check-build-modes`.
- **Source:** the #108-era `vite.config.js` fix; #110.

## The canonical build verification: the 3-mode matrix, then served-over-HTTP

- **Symptom:** a mode-gated change "works in dev" but the built app doesn't
  match — and no unit test catches it, because vitest only ever runs one
  mode.
- **Root cause:** mode semantics only exist in the *bundle*. The bundle
  bytes are the spec.
- **Standing rule / recipe:**
  1. `npx vite build --mode development|staging|production` (in
     `frontend/`), one at a time; read each asset name from its build log
     (see the `emptyOutDir` entry).
  2. Assert: the three bundles are **distinct** (content hashes differ —
     the pre-#110 bug was staging ≡ production, byte-identical); each
     bundle's inlined `MODE:"…"` matches the mode; the debug handles
     (`__ccDebug`, `__shelvesCanvasDebug`, `__slDebugBuild`) are present in
     all three; the Dashboard stop-all button string appears in
     development only.
  3. For Docker: rebuild the container, then `curl` the served
     `index.html` → its bundle → re-grep (the container build is
     self-contained; the local `webui` state is irrelevant to it).
  4. `make check-build-modes` (backend/) automates all of the above and
     leaves `webui` in the canonical production build.
- **Source:** #110.

## The staging container binds your real `.env` → the WLED neutral-reconciliation surprise

- **Symptom:** while a staging/dev container runs, the bench WLED controller
  powers its strip off, a hand-armed effect dies, or the WLED UI's segment
  brightness slider jumps — console shows
  `WLED check-in reconciliation … a non-resting device was settled to the
  neutral state`.
- **Root cause:** the compose files bind `./.env` (which holds the real
  controller URL) and the daemon runs its startup reconciliation at
  `APP_ENV` production semantics. It is *expected* daemon behaviour — but
  it acts on the **real** hardware.
- **Standing rule:** before field-testing a container build, tell the user
  their controller will settle to the neutral rest (or have them power it
  off first). Don't "fix" the reconciliation to make testing quieter.
- **Source:** #109 / #110 staging field-tests.

## A prop's persisted state lives with its OWNER, not the component that renders it

- **Symptom:** a child component is made to read/write its own LocalStorage
  preference, yet a reload still shows the default — the user's choice
  appears "not to persist".
- **Root cause:** the accordion's open/closed state is owned by the parent
  (`Settings.svelte`'s `showDevicesPanel` — `DevicesPanel.svelte` only
  *dispatches* a `toggle` event; the parent flips its own state). The
  parent re-initialises from its own source on mount, so a storage write
  the child makes is never read back.
- **Standing rule:** persist state in the owner. The pattern here:
  `Settings.svelte` initialises from `readDevicesPanelOpen()` and its
  `toggleDevicesPanel()` writes via `lib/devices-panel-state.js` (the
  theme.js shape — key + guarded read-with-default + write-on-user-action
  only). When a ticket names a child component but the behaviour lives in
  the parent, check who owns the prop before touching the child.
- **Verification:** `frontend/src/lib/devices-panel-state.test.js` + the
  Settings view's default-open / saved-collapse tests.
- **Source:** #114.
