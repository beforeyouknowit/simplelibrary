<script>
  import './Books.css';
  import MaskedIcon from '../components/icons/MaskedIcon.svelte';
  import { onMount, unmount } from 'svelte';
  import { SvelteSet } from 'svelte/reactivity';
  import { searchBooks, listBooks, locateContainer } from '../lib/api.js';
  import BookModal from '../components/BookModal.svelte';
  import BooksList from '../components/books/BooksList.svelte';
  import BooksIconView from '../components/books/BooksIconView.svelte';
  import BooksMasonry from '../components/books/BooksMasonry.svelte';

  let { searchQuery = $bindable('') } = $props();
  let books = $state([]);
  let searchCapped = $derived(searchQuery.trim() !== '' && books.length === 1000);
  let loading = $state(false);
  let showAddBookModal = $state(false);
  let editingBook = $state(null);

  function loadSetting(key, fallback) {
    try {
      const val = localStorage.getItem('simplelibrary_' + key);
      if (val !== null) return JSON.parse(val);
    } catch { /* ignore */ }
    return fallback;
  }

  function saveSetting(key, value) {
    try {
      localStorage.setItem('simplelibrary_' + key, JSON.stringify(value));
    } catch { /* ignore quota errors */ }
  }

  // View mode
  let viewMode = $state(loadSetting('viewMode', 'list'));

  // List view: sort state
  let sortBy = $state(loadSetting('sortBy', 'title'));
  let sortDir = $state(loadSetting('sortDir', 'asc'));

  // List view: multi-select
  let multiSelect = $state(false);
  let dimsExpanded = $state(window.innerWidth > 1024);
  let selectedUUIDs = $state(new Set());

  // List view: pagination
  let pageSize = $state(loadSetting('pageSize', 50));
  let currentPage = $state(1);

  // Viewport detection
  let isMobile = $state(window.matchMedia('(max-width: 600px)').matches);

  function handleViewportChange(e) {
    isMobile = e.matches;
  }

  const NON_DESKTOP_MAX_WIDTH = 1280;
  const nonDesktopMQ = '(max-width: ' + (NON_DESKTOP_MAX_WIDTH - 1) + 'px)';
  let nonDesktop = $state(window.matchMedia(nonDesktopMQ).matches);

  function defaultTileSizeForViewport() {
    if (window.innerWidth < NON_DESKTOP_MAX_WIDTH) {
      const available = window.innerWidth - 48 - 16;
      const tile = Math.floor(available / 2);
      return Math.max(140, Math.min(500, tile));
    }
    return 200;
  }

  let userTileSize = $state(loadSetting('iconSize', null));
  let tileSize = $state(() => userTileSize ?? defaultTileSizeForViewport());

  $effect(() => {
    const nd = nonDesktop;
    if (userTileSize == null) tileSize = nd ? defaultTileSizeForViewport() : 200;
  });

  function handleNonDesktopChange(e) {
    nonDesktop = e.matches;
  }

  function handleTileSizeChange() {
    userTileSize = tileSize;
    saveSetting('iconSize', tileSize);
  }

  // Masonry view
  let masonryColumns = $state(loadSetting('masonryColumns', 5));
  const masonryMin = $derived(isMobile ? 2 : 3);
  const masonryMax = $derived(isMobile ? 5 : 10);

  $effect(() => {
    const min = isMobile ? 2 : 3;
    const max = isMobile ? 5 : 10;
    if (masonryColumns < min) masonryColumns = min;
    else if (masonryColumns > max) masonryColumns = max;
  });

  // Persist settings
  $effect(() => { saveSetting('viewMode', viewMode); });
  $effect(() => { saveSetting('sortBy', sortBy); });
  $effect(() => { saveSetting('sortDir', sortDir); });
  $effect(() => { saveSetting('masonryColumns', masonryColumns); });
  $effect(() => { saveSetting('pageSize', pageSize); });

  onMount(async () => {
    await refreshBooks();
  });

  onMount(() => {
    const mq = window.matchMedia('(max-width: 600px)');
    mq.addEventListener('change', handleViewportChange);
    const ndMq = window.matchMedia(nonDesktopMQ);
    ndMq.addEventListener('change', handleNonDesktopChange);
    return () => {
      mq.removeEventListener('change', handleViewportChange);
      ndMq.removeEventListener('change', handleNonDesktopChange);
    };
  });

  async function refreshBooks() {
    const data = await listBooks();
    if (data.success) {
      books = data.data;
    } else {
      console.error('[Books] refreshBooks failed:', data);
    }
  }

  // --- Live search ---
  const SEARCH_DEBOUNCE_MS = 300;
  let searchTimer = null;
  let searchSeq = 0;
  let lastSentQuery = '';

  async function runSearch() {
    if (searchTimer) {
      clearTimeout(searchTimer);
      searchTimer = null;
    }
    const query = searchQuery.trim();
    if (!query) {
      searchSeq++;
      loading = false;
      currentPage = 1;
      lastSentQuery = '';
      await refreshBooks();
      return;
    }
    if (query === lastSentQuery) return;
    lastSentQuery = query;
    const seq = ++searchSeq;
    loading = true;
    try {
      const data = await searchBooks(query, { limit: 1000 });
      if (seq !== searchSeq) return;
      if (data.success) {
        books = data.data;
        currentPage = 1;
      }
    } catch (err) {
      if (seq !== searchSeq) return;
      console.error('[Books] search failed:', err);
    }
    if (seq === searchSeq) loading = false;
  }

  function handleInputChange() {
    if (searchTimer) {
      clearTimeout(searchTimer);
      searchTimer = null;
    }
    if (searchQuery.trim() === '') {
      if (lastSentQuery !== '') {
        searchSeq++;
        lastSentQuery = '';
        loading = false;
        currentPage = 1;
        refreshBooks();
      }
      return;
    }
    searchTimer = setTimeout(() => {
      searchTimer = null;
      runSearch();
    }, SEARCH_DEBOUNCE_MS);
  }

  function handleCancelSearch() {
    if (!searchQuery.trim()) return;
    if (searchTimer) {
      clearTimeout(searchTimer);
      searchTimer = null;
    }
    searchSeq++;
    searchQuery = '';
    lastSentQuery = '';
    currentPage = 1;
    runSearch();
  }

  unmount(() => {
    if (searchTimer) clearTimeout(searchTimer);
  });

  function openAddBookModal() {
    showAddBookModal = true;
  }

  async function handleBookSaved() {
    await refreshBooks();
  }

  function openEdit(book) {
    editingBook = book;
  }

  async function handleEditSaved() {
    editingBook = null;
    await refreshBooks();
  }

  async function handleBookDeleted() {
    editingBook = null;
    await refreshBooks();
  }

  // Sort
  function handleSort(field) {
    if (sortBy === field) {
      sortDir = sortDir === 'asc' ? 'desc' : 'asc';
    } else {
      sortBy = field;
      sortDir = 'asc';
    }
  }

  // Sorted books
  let sortedBooks = $derived([...books].sort((a, b) => {
    let va, vb;
    switch (sortBy) {
      case 'title':
        va = (a.title || '').toLowerCase();
        vb = (b.title || '').toLowerCase();
        break;
      case 'authors':
        va = (a.authors || '').toLowerCase();
        vb = (b.authors || '').toLowerCase();
        break;
      case 'spine_length':
        va = a.spine_length || 0;
        vb = b.spine_length || 0;
        break;
      case 'spine_width':
        va = a.spine_width || 0;
        vb = b.spine_width || 0;
        break;
      case 'spine_depth':
        va = a.spine_depth || 0;
        vb = b.spine_depth || 0;
        break;
      case 'location':
        va = (a.location || '\uffff').toLowerCase();
        vb = (b.location || '\uffff').toLowerCase();
        break;
      default:
        va = (a.title || '').toLowerCase();
        vb = (b.title || '').toLowerCase();
    }
    if (typeof va === 'string') {
      return sortDir === 'asc' ? va.localeCompare(vb) : vb.localeCompare(va);
    }
    return sortDir === 'asc' ? va - vb : vb - va;
  }));

  // Pagination
  let totalPages = $derived(
    pageSize === 'all' ? 1 : Math.max(1, Math.ceil(sortedBooks.length / pageSize))
  );
  let effectivePage = $derived(Math.min(currentPage, totalPages));
  let pageBooks = $derived.by(() =>
    pageSize === 'all'
      ? sortedBooks
      : sortedBooks.slice((effectivePage - 1) * pageSize, effectivePage * pageSize)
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

  // Multi-select
  function toggleSelect(uuid, event) {
    event.stopPropagation();
    if (selectedUUIDs.has(uuid)) {
      const newSet = new SvelteSet(selectedUUIDs);
      newSet.delete(uuid);
      selectedUUIDs = newSet;
    } else {
      const newSet = new SvelteSet(selectedUUIDs);
      newSet.add(uuid);
      selectedUUIDs = newSet;
    }
  }

  function toggleMultiSelect() {
    multiSelect = !multiSelect;
    if (!multiSelect) {
      selectedUUIDs = new Set();
    }
  }

  // Locate
  async function handleLocate(book) {
    if (!book.last_location) return;
    try {
      await locateContainer(book.last_location);
    } catch (e) {
      console.error('[Books] failed to trigger locate:', e);
    }
    // Upsert into the shared locate history (the Locate page reads it on mount)
    const key = 'locateQueue';
    try {
      const queue = JSON.parse(localStorage.getItem(key)) || [];
      const entry = { ...book, lastSeen: new Date().toISOString() };
      const idx = queue.findIndex((b) => b.book_uuid === book.book_uuid);
      if (idx !== -1) {
        // Move the existing entry to the front (a re-locate is the newest event).
        queue.splice(idx, 1);
        queue.unshift(entry);
      } else {
        queue.unshift(entry);
      }
      localStorage.setItem(key, JSON.stringify(queue.slice(0, 10)));
    } catch { /* non-critical */ }
  }
</script>

<div class="books-page">
  <div class="page-header page-header--books">
    <h2>My Books</h2>

    <div class="view-toggle">
      <button class="toggle-btn toggle-btn--books" class:active={viewMode === 'list'} onclick={() => viewMode = 'list'} title="List View"><MaskedIcon name="list-view" size="1em" /></button>
      <button class="toggle-btn toggle-btn--books" class:active={viewMode === 'icon'} onclick={() => viewMode = 'icon'} title="Icon View"><MaskedIcon name="icon-view" size="1em" /></button>
      <button class="toggle-btn toggle-btn--books" class:active={viewMode === 'masonry'} onclick={() => viewMode = 'masonry'} title="Masonry View"><MaskedIcon name="masonry" size="1em" /></button>
    </div>

    {#if viewMode === 'list'}
      <div class="page-size-group page-size-group--books">
        <button class="toggle-btn toggle-btn--books" disabled={pageSize === 'all' || effectivePage <= 1} onclick={goPrev} title="Previous page">← Prev</button>
        <button class="toggle-btn toggle-btn--books" class:active={pageSize === 50} onclick={() => setPageSize(50)} title="Show 50 books per page">50</button>
        <button class="toggle-btn toggle-btn--books" class:active={pageSize === 100} onclick={() => setPageSize(100)} title="Show 100 books per page">100</button>
        <button class="toggle-btn toggle-btn--books" class:active={pageSize === 250} onclick={() => setPageSize(250)} title="Show 250 books per page">250</button>
        <button class="toggle-btn toggle-btn--books" class:active={pageSize === 'all'} onclick={() => setPageSize('all')} title="Show all books">All</button>
        <button class="toggle-btn toggle-btn--books" disabled={pageSize === 'all' || effectivePage >= totalPages} onclick={goNext} title="Next page">Next →</button>
        {#if pageSize === 'all'}
          <span class="all-count">Showing all {books.length} books</span>
        {/if}
      </div>
    {/if}

    <button class="btn btn--books btn-primary btn-primary--books" onclick={openAddBookModal}>+ Add Book</button>
  </div>

  <div class="search-bar">
    <input
      type="text"
      bind:value={searchQuery}
      placeholder="Search: title, author, publisher, year, ISBN, D-2, Kallax…"
      oninput={handleInputChange}
      onkeydown={(e) => {
        if (e.key === 'Enter') {
          const q = searchQuery.trim();
          if (q === '' || q !== lastSentQuery) runSearch();
        } else if (e.key === 'Escape' && searchQuery.trim()) handleCancelSearch();
      }}
    />
    {#if searchQuery.trim()}
      <button class="btn btn--books btn-secondary" onclick={handleCancelSearch} title="Clear the search and show all books">Cancel</button>
    {/if}
    {#if loading}<span class="spinner spinner--books">Searching...</span>{/if}
  </div>

  <p class="form-help form-help--books">Results update as you type.</p>

  {#if searchCapped}
    <p class="results-note">
      Showing the first 1000 matches — refine your search to narrow the results.
    </p>
  {/if}

  {#if viewMode === 'list'}
    <BooksList
      {pageBooks}
      booksLength={books.length}
      {multiSelect}
      {selectedUUIDs}
      {dimsExpanded}
      {sortBy}
      {sortDir}
      {pageSize}
      {effectivePage}
      {totalPages}
      onSort={handleSort}
      onToggleSelect={toggleSelect}
      onToggleMultiSelect={toggleMultiSelect}
      onToggleDims={() => { dimsExpanded = !dimsExpanded; }}
      onOpenEdit={openEdit}
      onLocate={handleLocate}
      onPrevPage={goPrev}
      onNextPage={goNext}
    />
  {:else if viewMode === 'icon'}
    <BooksIconView
      {books}
      {tileSize}
      onTileSizeChange={handleTileSizeChange}
      onOpenEdit={openEdit}
    />
  {:else if viewMode === 'masonry'}
    <BooksMasonry
      {books}
      {masonryColumns}
      {masonryMin}
      {masonryMax}
      onOpenEdit={openEdit}
    />
  {/if}

  <BookModal mode="add" bind:open={showAddBookModal} onSaved={handleBookSaved} />
  <BookModal mode="edit-book" bind:data={editingBook} onSaved={handleEditSaved} onDelete={handleBookDeleted} />
</div>
