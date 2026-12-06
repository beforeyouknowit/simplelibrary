<script>
  import { IS_DEBUG_BUILD } from '../../lib/dev-gate.js';
  let {
    mode = 'add',
    data = null,
    isMissing = false,
    togglingMissing = false,
    locating = false,
    saving = false,
    deletingBook = false,
    onToggleMissing = () => {},
    onOpenDelete = () => {},
    onLocate = () => {},
    // Dev-only circulation pair (edit-book only).
    checkedIn = false,
    circulating = false,
    circAction = null,
    circStatus = '',
    circStatusKind = '',
    onCheckIn = () => {},
    onCheckOut = () => {},
  } = $props();

  // Development/staging-build-only controls (same gate as the canvas debug
  // handles): visible in vite dev servers and non-production builds, excluded
  // from unit tests (vitest runs with MODE "test") and production builds.
  const DEV = IS_DEBUG_BUILD();
</script>

<!-- Missing toggle — drives the spine status indicator. Faded
     green (check icon) when the book is present, solid orange
     (question-mark icon) when marked missing. -->
{#if mode === 'edit-book'}
  <button
    class="btn-action btn-missing-toggle {isMissing ? 'missing' : ''}"
    disabled={saving || deletingBook || togglingMissing}
    onclick={onToggleMissing}
  >
    <span class="btn-action-icon {isMissing ? 'icon-missing' : 'icon-check'}" aria-hidden="true"></span>
    {#if togglingMissing}<span class="spinner spinner--book-modal inline small"></span>{/if}
    {#if isMissing}Missing from library{:else}Not missing{/if}
  </button>
{/if}

<!-- Delete Book button (edit-book only) -->
{#if mode === 'edit-book'}
  <button class="btn-action btn-delete-book" disabled={saving || deletingBook} onclick={onOpenDelete}>
    <span class="btn-action-icon icon-delete-book" aria-hidden="true"></span>
    Delete this book
  </button>
{/if}

<!-- Locate Book button (edit-book only) — flashes the book's last
     container's LED strip (same animation as the Books table's
     Locate button). Disabled when the book has no known container. -->
{#if mode === 'edit-book'}
  <button
    class="btn-action btn-locate"
    disabled={saving || deletingBook || locating || !data?.last_location}
    title={data?.last_location ? "Light up this book's container" : 'No container on record'}
    onclick={onLocate}
  >
    <svg class="locate-icon-inline" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
      <circle cx="11" cy="11" r="7"/>
      <line x1="16.5" y1="16.5" x2="21" y2="21"/>
    </svg>
    {#if locating}<span class="spinner spinner--book-modal inline small"></span>{/if}
    Locate Book
  </button>
{/if}

<!-- Dev-only circulation pair (vite dev / non-test builds) — a manual
     check-in / check-out for exercising the return, held-pulse and
     confirmation flows without a barcode scanner. The pair is disabled
     according to the book's current state; the in-flight call shows a
     spinner and a one-line status lands beneath the buttons. -->
{#if mode === 'edit-book' && DEV}
  <div class="btn-circ-row">
    <button
      class="btn-action btn-check-in"
      disabled={saving || deletingBook || circulating || checkedIn}
      title={checkedIn ? 'Already checked in' : 'Mark this book checked in'}
      onclick={onCheckIn}
    >
      {#if circulating && circAction === 'in'}<span class="spinner spinner--book-modal inline small"></span>{/if}
      Check In
    </button>
    <button
      class="btn-action btn-check-out"
      disabled={saving || deletingBook || circulating || !checkedIn}
      title={!checkedIn ? 'Already checked out' : 'Check this book out (on loan — use Check In to bring it back)'}
      onclick={onCheckOut}
    >
      {#if circulating && circAction === 'out'}<span class="spinner spinner--book-modal inline small"></span>{/if}
      Check Out
    </button>
  </div>
  {#if circStatus}
    <div class="circ-status {circStatusKind}">{circStatus}</div>
  {/if}
{/if}
