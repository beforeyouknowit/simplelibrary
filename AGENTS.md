# SimpleLibrary

A self-hosted library management server (Go) + web UI (Svelte) for a personal
bookshelf: shelves/containers, book check-in/out, WLED LED control, and
backup/restore. See `README.md` and `test-guide.md`.

## Agent skills

### Issue tracker

Local markdown (gitignored working state): queue index at `agent-notes/issues.md`,
one file per ticket under `agent-notes/tickets/`. See `agent-notes/agents/issue-tracker.md`.

### Triage labels

The five canonical roles plus `in-progress` / `done` (seven total), recorded
as `Status:` lines. See `agent-notes/agents/triage-labels.md`.

### Coding standards

Explicitly out of scope: no style rules bind — only gate discipline +
no-`agent-notes`-pollution. `code-review` runs Spec-axis + those two checks. Ticket 76 will develop a
real manual. See `agent-notes/agents/code-standards.md`.

### Domain docs

Single-context: `GLOSSARY.md` at the repo root + ADRs in `agent-notes/adr/`
(gitignored). `docs/` is reserved for application documentation. See
`agent-notes/agents/domain.md`.
