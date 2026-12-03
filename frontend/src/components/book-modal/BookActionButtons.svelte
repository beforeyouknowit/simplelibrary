<script>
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
  } = $props();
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
