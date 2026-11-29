<script>
  import './Locate.css';
  import { onMount, tick, unmount } from 'svelte';
  import { searchBooks, listContainers, locateContainer, getSettings } from '../lib/api.js';
  import { matchedFields } from '../lib/search-match.js';
  import BookModal from '../components/BookModal.svelte';

  const STORAGE_KEY = 'locateQueue';
  const MAX_QUEUE_SIZE = 10;
  // How long a keystroke waits before the live search hits the server —
  // long enough to coalesce a word, short enough to feel instant.
  const SEARCH_DEBOUNCE_MS = 300;

  // --- Universal search ---------------------------------------------------
  // The whole input is a search (no ISBN special-case), run LIVE: each
  // keystroke re-arms a short debounce, then the server matches it against
  // title, authors, publisher, release year, ISBN, container label (e.g.
  // "D-2") or shelf letter/description (e.g. "Kallax"). No client-side
  // index — the server matches over the whole library, which is cheap at
  // this scale. Enter = search now. It never auto-triggers the LED —
  // [Locate] is an explicit row click — and an emptied field or the (X)
  // button ends the search.
  let searchInput = $state('');
  let searchActive = $state(false); // a search has run and the field is non-empty
  let searching = $state(false);
  // Search request machinery (plain lets — never rendered, so not state):
  let searchTimer = null; // the pending debounce
  let searchSeq = 0; // each search bumps this; a superseded response is stale
  let lastSentQuery = ''; // what the in-flight search was sent with
  let searchError = $state('');
  let results = $state([]);
  let truncated = $state(false); // the server reached its response cap
  let inputEl;

  // Client pagination over the (capped) result set — the Books table scheme.
  let pageSize = $state(50); // 50 | 100 | 200 | 'all'
  let currentPage = $state(1);

  // Client-side sort over the (capped) result set — the Books table's
  // click-header convention. The server returns title order (the default);
  // a header click re-orders the whole set, then pagination slices it.
  let sortBy = $state('title'); // 'title' | 'authors' | 'location' | 'matched'
  let sortDir = $state('asc');

  function sortValue(book, field) {
    switch (field) {
      case 'title':
        return (book.title || '').toLowerCase();
      case 'authors':
        return (book.authors || '').toLowerCase();
      case 'location': {
        const label = resolveLocation(book);
        return label ? label.toLowerCase() : '\uffff';
      }
      case 'matched':
        return matchedFields(book, searchInput).join(', ').toLowerCase();
      default:
        return '';
    }
  }

  let sortedResults = $derived.by(() => {
    const dir = sortDir === 'asc' ? 1 : -1;
    return [...results].sort((a, b) => {
      // Books without a location always sink to the bottom, both directions.
      if (sortBy === 'location') {
        const aHome = !!a.last_location;
        const bHome = !!b.last_location;
        if (aHome !== bHome) return aHome ? -1 : 1;
      }
      const va = sortValue(a, sortBy);
      const vb = sortValue(b, sortBy);
      if (va < vb) return -1 * dir;
      if (va > vb) return 1 * dir;
      return 0;
    });
  });

  function toggleSort(field) {
    if (sortBy === field) {
      sortDir = sortDir === 'asc' ? 'desc' : 'asc';
    } else {
      sortBy = field;
      sortDir = 'asc';
    }
    currentPage = 1;
  }

  function sortArrow(field) {
    return sortBy === field ? (sortDir === 'asc' ? ' ↑' : ' ↓') : '';
  }

  let totalPages = $derived(pageSize === 'all' ? 1 : Math.max(1, Math.ceil(results.length / pageSize)));
  let effectivePage = $derived(Math.min(currentPage, totalPages));
  let pageResults = $derived.by(() =>
    pageSize === 'all'
      ? sortedResults
      : sortedResults.slice((effectivePage - 1) * pageSize, effectivePage * pageSize)
  );

  function setPageSize(size) {
    if (size === pageSize) return;
    pageSize = size;
    currentPage = 1;
  }

  function goPrev() {
    if (pageSize === 'all' || effectivePage <= 1) return;
    currentPage = effectivePage - 1;
  }

  function goNext() {
    if (pageSize === 'all' || effectivePage >= totalPages) return;
    currentPage = effectivePage + 1;
  }

  async function runSearch() {
    if (searchTimer) {
      clearTimeout(searchTimer);
      searchTimer = null;
    }
    const query = searchInput.trim();
    if (!query) {
      clearSearch();
      return;
    }
    lastSentQuery = query;
    const seq = ++searchSeq;
    searching = true;
    searchError = '';
    try {
      const data = await searchBooks(query);
      // A newer search was sent while this one was in flight — its results
      // no longer match what the field holds, so drop them (stale).
      if (seq !== searchSeq) return;
      if (!data.success) {
        searchError = data.error || 'Search failed. Please try again.';
        return;
      }
      results = data.data || [];
      // The server caps its response; hitting the cap means more matches
      // exist than are shown, so the user should refine the query.
      truncated = results.length === 200;
      searchActive = true;
      currentPage = 1;
    } catch (err) {
      if (seq !== searchSeq) return;
      console.error('[Locate] search failed:', err);
      searchError = 'Search failed. Please try again.';
    }
    if (seq === searchSeq) searching = false;
  }

  function clearSearch() {
    if (searchTimer) {
      clearTimeout(searchTimer);
      searchTimer = null;
    }
    // Invalidate any in-flight search: a response sent before this clear is
    // now stale and must not re-activate the results on a cleared field.
    searchSeq++;
    searchInput = '';
    searchActive = false;
    results = [];
    truncated = false;
    searchError = '';
    currentPage = 1;
    focusInput();
  }

  // Live search-as-you-type: each keystroke re-arms the debounce, and the
  // server runs the match over the whole library — so the results table
  // itself tracks the field as it's typed (not just the in-row badges).
  // Clearing the field (select-all + delete) ends the search, same as (X).
  function handleInputChange() {
    if (searchTimer) clearTimeout(searchTimer);
    if (searchInput === '') {
      searchTimer = null;
      // A clear that lands while a search is in flight (before its response
      // set searchActive) still must invalidate that stale response.
      searchSeq++;
      if (searchActive) clearSearch();
      return;
    }
    searchTimer = setTimeout(() => {
      searchTimer = null;
      runSearch();
    }, SEARCH_DEBOUNCE_MS);
  }

  // --- Recently-located queue (last 10, localStorage) ---------------------
  let queuedBooks = $state([]);
  let containersMap = $state({}); // UUID -> display label
  let locateColor = $state('#FFD500');
  let highlightDuration = $state(10);

  function loadQueue() {
    try {
      queuedBooks = JSON.parse(localStorage.getItem(STORAGE_KEY)) || [];
    } catch (e) {
      queuedBooks = [];
    }
  }

  function persistQueue() {
    try {
      localStorage.setItem(STORAGE_KEY, JSON.stringify(queuedBooks));
    } catch (e) {
      // silently fail if localStorage is full or unavailable
    }
  }

  async function loadContainers() {
    const data = await listContainers();
    if (data.success) {
      const map = {};
      for (const container of data.data) {
        map[container.container_uuid] = container.display_label || 'Unknown';
      }
      containersMap = map;
    }
  }

  async function loadSettings() {
    try {
      const result = await getSettings();
      if (result.success && result.data?.wled) {
        locateColor = result.data.wled.color_locate || '#FFD500';
        highlightDuration = result.data.wled.highlight_duration ?? 10;
      }
    } catch (e) {
      // use defaults
    }
  }

  function resolveLocation(book) {
    if (!book.last_location) return null;
    return containersMap[book.last_location] || null;
  }

  // Relative "last located X ago" for the history rows, from the entry's
  // lastSeen snapshot (a history, not live tracking).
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

  // The history header's [Clear]: empties the queue — the block disappears
  // until the next locate.
  function clearHistory() {
    queuedBooks = [];
    persistQueue();
  }

  async function triggerLocate(book) {
    if (!book.last_location) return; // no container mapped
    try {
      await locateContainer(book.last_location, locateColor, highlightDuration);
    } catch (e) {
      console.error('[Locate] failed to trigger animation:', e);
    }
  }

  // The explicit [Locate] click (results rows and history rows): run the LED
  // animation and join/refresh the recently-located queue.
  async function handleLocateClick(book) {
    await triggerLocate(book);
    const entry = { ...book, lastSeen: new Date().toISOString() };
    const idx = queuedBooks.findIndex((b) => b.book_uuid === book.book_uuid);
    if (idx !== -1) {
      const rest = queuedBooks.filter((_, i) => i !== idx);
      queuedBooks = [entry, ...rest];
    } else {
      queuedBooks = [entry, ...queuedBooks].slice(0, MAX_QUEUE_SIZE);
    }
    persistQueue();
  }

  // --- [Book Details] (the edit modal) ------------------------------------
  let editingBook = $state(null);

  function openBookModal(book) {
    editingBook = book;
  }

  async function handleBookSaved() {
    editingBook = null;
    if (searchActive) {
      await runSearch(); // re-derive the results (the edit may have changed what matches)
    }
  }

  async function handleBookDeleted() {
    const deletedUUID = editingBook?.book_uuid;
    editingBook = null;
    results = results.filter((b) => b.book_uuid !== deletedUUID);
    queuedBooks = queuedBooks.filter((b) => b.book_uuid !== deletedUUID);
    persistQueue();
  }

  function focusInput() {
    if (inputEl) inputEl.focus();
  }

  onMount(async () => {
    // The queue is local data — read it synchronously, before the network
    // round-trips, so a [Locate] upsert can never race the initial read.
    loadQueue();
    await Promise.all([loadContainers(), loadSettings()]);
    await tick();
    setTimeout(() => focusInput(), 50);
  });

  // A debounce left pending when the page is left must not fire on a page
  // that no longer exists.
  unmount(() => {
    if (searchTimer) clearTimeout(searchTimer);
  });
</script>

<div class="locate-page">
  <div class="page-header page-header--locate">
    <h2>Locate</h2>
  </div>

  <p class="description">
    Search your library to find books on your shelves — by title, author,
    ISBN, container (e.g. <span class="example">D-2</span>) or shelf (e.g.
    <span class="example">Kallax</span>). Results update as you type;
    a row's <strong>Locate</strong> lights its shelf's LED strip.
  </p>

  <!-- Search input + (X) -->
  <div class="search-section search-section--locate">
    <input
      bind:this={inputEl}
      type="text"
      bind:value={searchInput}
      placeholder="Search: title, author, ISBN, D-2, Kallax…"
      class="isbn-input isbn-input--locate locate-search-input"
      class:error={!!searchError}
      oninput={handleInputChange}
      onkeydown={(e) => {
        // Enter = search now: fire immediately when the field has changed
        // since the last sent query (a debounce is pending); no-op when the
        // current query is already in flight — that avoids a duplicate.
        if (e.key === 'Enter' && lastSentQuery !== searchInput.trim()) runSearch();
      }}
      aria-label="Search your library"
    />
    {#if searchInput}
      <button
        class="search-clear-btn"
        onclick={clearSearch}
        title="Clear the search"
        aria-label="Clear the search"
      >
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round">
          <line x1="5" y1="5" x2="19" y2="19" />
          <line x1="19" y1="5" x2="5" y2="19" />
        </svg>
      </button>
    {/if}
  </div>

  {#if searchError}
    <p class="input-feedback error">{searchError}</p>
  {:else if searching}
    <p class="input-feedback searching">Searching…</p>
  {/if}

  <!-- Search results -->
  {#if searchActive}
    {#if results.length === 0}
      <p class="empty-state empty-state--locate">No books match “{searchInput.trim()}”.</p>
    {:else}
      {#if truncated}
        <p class="results-note">
          Showing the first {results.length} matches — refine your search to narrow the results.
        </p>
      {/if}

      <table class="locate-table locate-table--results">
        <thead>
          <tr>
            <th class="col-cover col-cover--locate"></th>
            <th class="col-title col-title--locate" class:sortable={true} class:sort-active={sortBy === 'title'} onclick={() => toggleSort('title')}>Title{sortArrow('title')}</th>
            <th class="col-author col-author--locate" class:sortable={true} class:sort-active={sortBy === 'authors'} onclick={() => toggleSort('authors')}>Author(s){sortArrow('authors')}</th>
            <th class="col-location col-location--locate" class:sortable={true} class:sort-active={sortBy === 'location'} onclick={() => toggleSort('location')}>Location{sortArrow('location')}</th>
            <th class="col-matched" class:sortable={true} class:sort-active={sortBy === 'matched'} onclick={() => toggleSort('matched')}>Matched{sortArrow('matched')}</th>
            <th class="col-actions col-actions--locate"></th>
          </tr>
        </thead>
        <tbody>
          {#each pageResults as book (book.book_uuid)}
            {@const hits = matchedFields(book, searchInput)}
            <!-- Every cell except the actions cell opens the Edit Book
                 modal; the actions cell stays inert so a mistap beside a
                 button must not open the modal. -->
            <tr>
              <td class="col-cover col-cover--locate row-cell-clickable" title="Book details" onclick={() => openBookModal(book)}>
                {#if book.cover_url}
                  <img src={book.cover_url} alt="" class="cover-thumb cover-thumb--locate" />
                {:else}
                  <div class="cover-placeholder cover-placeholder--locate">—</div>
                {/if}
              </td>
              <td class="col-title col-title--locate row-cell-clickable" title="Book details" onclick={() => openBookModal(book)}>{book.title || 'Unknown Title'}</td>
              <td class="col-author col-author--locate row-cell-clickable" title="Book details" onclick={() => openBookModal(book)}>{book.authors || '—'}</td>
              <td class="col-location col-location--locate row-cell-clickable" title="Book details" onclick={() => openBookModal(book)}>
                {#if resolveLocation(book)}
                  <span class="location-label location-label--locate">{resolveLocation(book)}</span>
                {:else}
                  <span class="location-unknown">
                    <svg class="warning-icon" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M12 2L1 21h22L12 2zm-1 4h2v5.5H11V6zm0 7h2v2.5H11V13z" /></svg>
                    Unknown
                  </span>
                {/if}
              </td>
              <td class="col-matched row-cell-clickable" title="Book details" onclick={() => openBookModal(book)}>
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
                  <button class="btn btn-ghost locate-btn locate-btn--locate" onclick={() => handleLocateClick(book)}>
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
                <button class="btn btn-ghost book-details-btn book-details-btn--locate" onclick={() => openBookModal(book)}>
                  <span class="btn-text-desktop btn-text-desktop--locate">Book Details</span>
                  <span class="btn-text-mobile btn-text-mobile--locate">Details</span>
                </button>
                </div>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>

      <!-- Pagination (the Books table scheme) -->
      <div class="results-pagination">
        <button class="toggle-btn toggle-btn--books" disabled={pageSize === 'all' || effectivePage <= 1} onclick={goPrev} title="Previous page">‹ Prev</button>
        <button class="toggle-btn toggle-btn--books" class:active={pageSize === 50} onclick={() => setPageSize(50)} title="Show 50 results per page">50</button>
        <button class="toggle-btn toggle-btn--books" class:active={pageSize === 100} onclick={() => setPageSize(100)} title="Show 100 results per page">100</button>
        <button class="toggle-btn toggle-btn--books" class:active={pageSize === 200} onclick={() => setPageSize(200)} title="Show 200 results per page">200</button>
        <button class="toggle-btn toggle-btn--books" class:active={pageSize === 'all'} onclick={() => setPageSize('all')} title="Show all results">All</button>
        <button class="toggle-btn toggle-btn--books" disabled={pageSize === 'all' || effectivePage >= totalPages} onclick={goNext} title="Next page">Next ›</button>
        {#if pageSize !== 'all' && totalPages > 1}
          <span class="page-indicator">Page {effectivePage} of {totalPages} · {results.length} result{results.length !== 1 ? 's' : ''}</span>
        {:else if pageSize === 'all'}
          <span class="page-indicator">{results.length} result{results.length !== 1 ? 's' : ''}</span>
        {/if}
      </div>
    {/if}
  {/if}

  <!-- Idle slot: the search-first hint, plus the Recently-located history
       (the last-10 [Locate] lookups, newest first) once at least one
       exists. While a search is active, the results table takes the stage
       and the whole branch — hint and history alike — is hidden. -->
  {#if !searchActive}
    <p class="empty-state empty-state--locate">Enter a term in the search box above to get started.</p>
    {#if queuedBooks.length > 0}
      <div class="locate-history">
        <div class="locate-history-header">
          <span class="locate-history-title">Recently located</span>
          <span class="locate-history-count">{queuedBooks.length}</span>
          <button class="locate-history-clear" title="Forget the recent history" onclick={clearHistory}>Clear</button>
        </div>
        <ul class="locate-history-list">
          {#each queuedBooks as book (book.book_uuid)}
            <!-- Row-click opens the Book Details modal (as results rows);
                 the [Locate] button stops the click so only the LED cue
                 fires. -->
            <li class="locate-history-row" title="Book details" onclick={() => openBookModal(book)}>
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
              {#if book.last_location}
                <button
                  class="btn btn-ghost locate-btn locate-btn--locate locate-history-locate"
                  title="Fire the LED cue again"
                  onclick={(e) => {
                    e.stopPropagation();
                    handleLocateClick(book);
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
  {/if}

  <!-- [Book Details] → the shared edit modal -->
  <BookModal mode="edit-book" bind:data={editingBook} onSaved={handleBookSaved} onDelete={handleBookDeleted} />
</div>
