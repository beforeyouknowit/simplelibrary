<script>
  import './Locate.css';
  import { onMount, tick, unmount } from 'svelte';
  import { searchBooks, listContainers, locateContainer, getSettings } from '../lib/api.js';
  import BookModal from '../components/BookModal.svelte';
  import LocateResultsTable from '../components/locate/LocateResultsTable.svelte';
  import LocateHistory from '../components/locate/LocateHistory.svelte';

  const STORAGE_KEY = 'locateQueue';
  const MAX_QUEUE_SIZE = 10;
  const SEARCH_DEBOUNCE_MS = 300;

  // --- Universal search ---
  let searchInput = $state('');
  let searchActive = $state(false);
  let searching = $state(false);
  let searchTimer = null;
  let searchSeq = 0;
  let lastSentQuery = '';
  let searchError = $state('');
  let results = $state([]);
  let truncated = $state(false);
  let inputEl;

  // Client pagination
  let pageSize = $state(50);
  let currentPage = $state(1);

  // Client-side sort
  let sortBy = $state('title');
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
        return '';
      default:
        return '';
    }
  }

  let sortedResults = $derived.by(() => {
    const dir = sortDir === 'asc' ? 1 : -1;
    return [...results].sort((a, b) => {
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
      if (seq !== searchSeq) return;
      if (!data.success) {
        searchError = data.error || 'Search failed. Please try again.';
        return;
      }
      results = data.data || [];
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
    searchSeq++;
    searchInput = '';
    searchActive = false;
    results = [];
    truncated = false;
    searchError = '';
    currentPage = 1;
    focusInput();
  }

  function handleInputChange() {
    if (searchTimer) clearTimeout(searchTimer);
    if (searchInput === '') {
      searchTimer = null;
      searchSeq++;
      if (searchActive) clearSearch();
      return;
    }
    searchTimer = setTimeout(() => {
      searchTimer = null;
      runSearch();
    }, SEARCH_DEBOUNCE_MS);
  }

  // --- Recently-located queue ---
  let queuedBooks = $state([]);
  let containersMap = $state({});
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
      // silently fail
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

  function clearHistory() {
    queuedBooks = [];
    persistQueue();
  }

  async function triggerLocate(book) {
    if (!book.last_location) return;
    try {
      await locateContainer(book.last_location, locateColor, highlightDuration);
    } catch (e) {
      console.error('[Locate] failed to trigger animation:', e);
    }
  }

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

  // --- Book Details modal ---
  let editingBook = $state(null);

  function openBookModal(book) {
    editingBook = book;
  }

  async function handleBookSaved() {
    editingBook = null;
    if (searchActive) {
      await runSearch();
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
    loadQueue();
    await Promise.all([loadContainers(), loadSettings()]);
    await tick();
    setTimeout(() => focusInput(), 50);
  });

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

  {#if searchActive}
    <LocateResultsTable
      {pageResults}
      {searchInput}
      {sortBy}
      {sortDir}
      {truncated}
      {pageSize}
      {effectivePage}
      {totalPages}
      resultsLength={results.length}
      {containersMap}
      onSort={toggleSort}
      onOpenBook={openBookModal}
      onLocate={handleLocateClick}
      onPrevPage={goPrev}
      onNextPage={goNext}
      onSetPageSize={setPageSize}
    />
  {:else}
    <p class="empty-state empty-state--locate">Enter a term in the search box above to get started.</p>
    <LocateHistory
      {queuedBooks}
      {containersMap}
      onLocate={handleLocateClick}
      onOpenBook={openBookModal}
      onClear={clearHistory}
    />
  {/if}

  <BookModal mode="edit-book" bind:data={editingBook} onSaved={handleBookSaved} onDelete={handleBookDeleted} />
</div>
