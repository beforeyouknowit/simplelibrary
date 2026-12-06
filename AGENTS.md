# SimpleLibrary

A self-hosted library management server (Go) + web UI (Svelte) for a personal
bookshelf: shelves/containers, book check-in/out, WLED LED control, and
backup/restore. See `README.md` and `test-guide.md`.

## Agent skills

### Issue tracker

Local markdown (gitignored working state): queue index at `agent-notes/issues.md`
(Backlog table with a `Ver` column for semver targets), one file per active
ticket under `agent-notes/tickets/`, released tickets in
`agent-notes/versioned/<semver>/` (e.g. `versioned/1.0.0/`).
See `agent-notes/agents/issue-tracker.md` for the full lifecycle + versioning pattern.

### Triage labels

The five canonical roles plus `in-progress` / `needs-approval` / `done` (eight total),
recorded as `Status:` lines. See `agent-notes/agents/triage-labels.md`.

### Coding standards

Binding rules (gate discipline, Go/Svelte/CSS conventions, spelling,
single-responsibility, and the linting spine). The `code-review` skill's Standards
axis enforces these. See `agent-notes/agents/code-standards.md`.

### Build & tooling gotchas

Verified gotchas + the standing rules they produced (Vite mode semantics,
svelte-compiler tree-shaking, `emptyOutDir`, go:embed, the build-modes
verification recipe, the staging `.env`/WLED surprise). **Add or update an
entry in the same turn** whenever you root-cause a non-obvious gotcha. See
`docs/agents/gotchas.md`; `make check-build-modes` (backend/) machine-checks
the build-modes contract.

### Domain docs

Single-context: `GLOSSARY.md` at the repo root + ADRs in `agent-notes/adr/`
(gitignored). `docs/` is reserved for application documentation. See
`agent-notes/agents/domain.md`.
