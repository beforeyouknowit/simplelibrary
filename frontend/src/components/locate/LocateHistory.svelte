<script>
  import './LocateHistory.css';

  let { queuedBooks, containersMap, onLocate, onOpenBook, onClear } = $props();

  function resolveLocation(book) {
    if (!book.last_location) return null;
    return containersMap[book.last_location] || null;
  }

  function timeAgo(iso) {
    const then = new Date(iso).getTime();
    if (!Number.isFinite(then)) return 'unknown time';
    const s = Math.max(0, Math.floor((Date.now() - then) / 1000));
    if (s < 60) return 'just now';
    const m = Math.floor(s / 60);
    if (m < 60) return `${m}m ago`;
    const h = Math.floor(m / 60);
    if (h < 24) return `${h}h ago`;
    return `${Math.floor(h / 24)}d ago`;
  }
</script>

{#if queuedBooks.length > 0}
  <div class="locate-history">
    <div class="locate-history-header">
      <span class="locate-history-title">Recently located</span>
      <span class="locate-history-count">{queuedBooks.length}</span>
      <button class="locate-history-clear" title="Forget the recent history" onclick={onClear}>Clear</button>
    </div>
    <ul class="locate-history-list">
      {#each queuedBooks as book (book.book_uuid)}
        <li class="locate-history-row">
          <button
            type="button"
            class="locate-history-main"
            title="Book details"
            aria-label={`Open details for ${book.title || 'Unknown Title'}`}
            onclick={() => onOpenBook(book)}
          >
          {#if book.cover_url}
            <img src={book.cover_url} alt="" class="cover-thumb cover-thumb--locate locate-history-cover" />
          {:else}
            <div class="cover-placeholder cover-placeholder--locate locate-history-cover">—</div>
          {/if}
          <div class="locate-history-meta">
            <span class="locate-history-book-title">{book.title || 'Unknown Title'}</span>
            <span class="locate-history-sub">
              {book.authors ? book.authors + ' · ' : ''}
              {resolveLocation(book) || 'Unknown'} · last located {timeAgo(book.lastSeen)}
            </span>
          </div>
          </button>
          {#if book.last_location}
            <button
              class="btn btn-ghost locate-btn locate-btn--locate locate-history-locate"
              title="Fire the LED cue again"
              onclick={(e) => {
                e.stopPropagation();
                onLocate(book);
              }}
            >
              <svg class="locate-icon-inline" width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                <circle cx="11" cy="11" r="7" />
                <line x1="16.5" y1="16.5" x2="21" y2="21" />
              </svg>
              <span class="btn-text-desktop btn-text-desktop--locate">Locate</span>
              <span class="btn-text-mobile btn-text-mobile--locate">Locate</span>
            </button>
          {/if}
        </li>
      {/each}
    </ul>
  </div>
{/if}
