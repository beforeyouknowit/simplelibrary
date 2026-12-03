<script>
  import './LocateResultsTable.css';
  import { matchedFields } from '../../lib/search-match.js';

  let {
    pageResults,
    searchInput,
    sortBy,
    sortDir,
    truncated,
    pageSize,
    effectivePage,
    totalPages,
    resultsLength,
    containersMap,
    onSort,
    onOpenBook,
    onLocate,
    onPrevPage,
    onNextPage,
    onSetPageSize,
  } = $props();

  function sort(field) {
    onSort(field);
  }

  function openBook(book) {
    onOpenBook(book);
  }

  function locate(book) {
    onLocate(book);
  }

  function prevPage() {
    onPrevPage();
  }

  function nextPage() {
    onNextPage();
  }

  function setPageSize(size) {
    onSetPageSize(size);
  }

  function sortArrow(field) {
    return sortBy === field ? (sortDir === 'asc' ? ' ↑' : ' ↓') : '';
  }

  function resolveLocation(book) {
    if (!book.last_location) return null;
    return containersMap[book.last_location] || null;
  }
</script>

{#if resultsLength === 0}
  <p class="empty-state empty-state--locate">No books match "{searchInput.trim()}".</p>
{:else}
  {#if truncated}
    <p class="results-note">
      Showing the first {resultsLength} matches — refine your search to narrow the results.
    </p>
  {/if}

  <table class="locate-table locate-table--results">
    <thead>
      <tr>
        <th class="col-cover col-cover--locate"></th>
        <th class="col-title col-title--locate" class:sortable={true} class:sort-active={sortBy === 'title'} onclick={() => sort('title')}>Title{sortArrow('title')}</th>
        <th class="col-author col-author--locate" class:sortable={true} class:sort-active={sortBy === 'authors'} onclick={() => sort('authors')}>Author(s){sortArrow('authors')}</th>
        <th class="col-location col-location--locate" class:sortable={true} class:sort-active={sortBy === 'location'} onclick={() => sort('location')}>Location{sortArrow('location')}</th>
        <th class="col-matched" class:sortable={true} class:sort-active={sortBy === 'matched'} onclick={() => sort('matched')}>Matched{sortArrow('matched')}</th>
        <th class="col-actions col-actions--locate"></th>
      </tr>
    </thead>
    <tbody>
      {#each pageResults as book (book.book_uuid)}
        {@const hits = matchedFields(book, searchInput)}
        <tr>
          <td class="col-cover col-cover--locate row-cell-clickable" title="Book details" onclick={() => openBook(book)}>
            {#if book.cover_url}
              <img src={book.cover_url} alt="" class="cover-thumb cover-thumb--locate" />
            {:else}
              <div class="cover-placeholder cover-placeholder--locate">—</div>
            {/if}
          </td>
          <td class="col-title col-title--locate row-cell-clickable" title="Book details" onclick={() => openBook(book)}>{book.title || 'Unknown Title'}</td>
          <td class="col-author col-author--locate row-cell-clickable" title="Book details" onclick={() => openBook(book)}>{book.authors || '—'}</td>
          <td class="col-location col-location--locate row-cell-clickable" title="Book details" onclick={() => openBook(book)}>
            {#if resolveLocation(book)}
              <span class="location-label location-label--locate">{resolveLocation(book)}</span>
            {:else}
              <span class="location-unknown">
                <svg class="warning-icon" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M12 2L1 21h22L12 2zm-1 4h2v5.5H11V6zm0 7h2v2.5H11V13z" /></svg>
                Unknown
              </span>
            {/if}
          </td>
          <td class="col-matched row-cell-clickable" title="Book details" onclick={() => openBook(book)}>
            {#if hits.length}
              {#each hits as hit (hit)}
                <span class="matched-badge" title="Matched on: {hit}">{hit}</span>
              {/each}
            {:else}
              <span class="no-locate">—</span>
            {/if}
          </td>
          <td class="col-actions col-actions--locate">
            <div class="actions-row--locate">
              {#if book.last_location}
                <button class="btn btn-ghost locate-btn locate-btn--locate" onclick={() => locate(book)}>
                  <svg class="locate-icon-inline" width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                    <circle cx="11" cy="11" r="7" />
                    <line x1="16.5" y1="16.5" x2="21" y2="21" />
                  </svg>
                  <span class="btn-text-desktop btn-text-desktop--locate">Locate</span>
                  <span class="btn-text-mobile btn-text-mobile--locate">Locate</span>
                </button>
              {:else}
                <span class="no-locate">—</span>
              {/if}
              <button class="btn btn-ghost book-details-btn book-details-btn--locate" onclick={() => openBook(book)}>
                <span class="btn-text-desktop btn-text-desktop--locate">Book Details</span>
                <span class="btn-text-mobile btn-text-mobile--locate">Details</span>
              </button>
            </div>
          </td>
        </tr>
      {/each}
    </tbody>
  </table>

  <div class="results-pagination">
    <button class="toggle-btn toggle-btn--books" disabled={pageSize === 'all' || effectivePage <= 1} onclick={prevPage} title="Previous page">‹ Prev</button>
    <button class="toggle-btn toggle-btn--books" class:active={pageSize === 50} onclick={() => setPageSize(50)} title="Show 50 results per page">50</button>
    <button class="toggle-btn toggle-btn--books" class:active={pageSize === 100} onclick={() => setPageSize(100)} title="Show 100 results per page">100</button>
    <button class="toggle-btn toggle-btn--books" class:active={pageSize === 200} onclick={() => setPageSize(200)} title="Show 200 results per page">200</button>
    <button class="toggle-btn toggle-btn--books" class:active={pageSize === 'all'} onclick={() => setPageSize('all')} title="Show all results">All</button>
    <button class="toggle-btn toggle-btn--books" disabled={pageSize === 'all' || effectivePage >= totalPages} onclick={nextPage} title="Next page">Next ›</button>
    {#if pageSize !== 'all' && totalPages > 1}
      <span class="page-indicator">Page {effectivePage} of {totalPages} · {resultsLength} result{resultsLength !== 1 ? 's' : ''}</span>
    {:else if pageSize === 'all'}
      <span class="page-indicator">{resultsLength} result{resultsLength !== 1 ? 's' : ''}</span>
    {/if}
  </div>
{/if}
