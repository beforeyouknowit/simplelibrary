<script>
  import './Books.css';
  import MaskedIcon from '../components/icons/MaskedIcon.svelte';
  import { onMount, unmount } from 'svelte';
  import { searchBooks, listBooks, locateContainer } from '../lib/api.js';
  import BookModal from '../components/BookModal.svelte';

  let { searchQuery = $bindable(''), navigate = () => {} } = $props();
  let books = $state([]);
  // The search endpoint hard-caps its response; hitting the cap means the
  // user is looking at a prefix of the matches and should refine the query.
  let searchCapped = $derived(searchQuery.trim() !== '' && books.length === 1000);
  let loading = $state(false);
  let showAddBookModal = $state(false);
  let editingBook = $state(null);

  // Helper: read a value from localStorage with a fallback
  function loadSetting(key, fallback) {
    try {
      const val = localStorage.getItem('simplelibrary_' + key);
      if (val !== null) return JSON.parse(val);
    } catch { /* ignore */ }
    return fallback;
  }

  // Helper: persist a value to localStorage
  function saveSetting(key, value) {
    try {
      localStorage.setItem('simplelibrary_' + key, JSON.stringify(value));
    } catch { /* ignore quota errors */ }
  }

  // View mode: 'list' | 'icon' | 'masonry'
  let viewMode = $state(loadSetting('viewMode', 'list'));

  // List view: sort state (persisted)
  let sortBy = $state(loadSetting('sortBy', 'title'));
  let sortDir = $state(loadSetting('sortDir', 'asc'));

  // List view: multi-select toggle (checkbox column visibility)
  let multiSelect = $state(false);

  // List view: dimensions column group collapse/expand (tablet portrait
  // defaults to collapsed to free horizontal space for Location/Details/Locate).
  let dimsExpanded = $state(window.innerWidth > 1024);

  // List view: selected book UUIDs
  let selectedUUIDs = $state(new Set());

  // List view: pagination. Page size is persisted; the page number is not
  // (always starts at page 1 on load). Values: 50 | 100 | 250 | 'all'.
  let pageSize = $state(loadSetting('pageSize', 50));
  let currentPage = $state(1);

  // Smartphone portrait bucket — matches the @media (max-width: 600px) query below
  let isMobile = $state(window.matchMedia('(max-width: 600px)').matches);

  function handleViewportChange(e) {
    isMobile = e.matches;
  }

  // Non-desktop icon view: default tile size fits exactly two tiles per row
  // across the viewport (clamped to the 140–500px slider range). Applies below
  // the laptop bucket; larger screens keep the fixed 200px default.
  const NON_DESKTOP_MAX_WIDTH = 1280;
  const nonDesktopMQ = '(max-width: ' + (NON_DESKTOP_MAX_WIDTH - 1) + 'px)';
  let nonDesktop = $state(window.matchMedia(nonDesktopMQ).matches);

  function defaultTileSizeForViewport() {
    if (window.innerWidth < NON_DESKTOP_MAX_WIDTH) {
      // Reserve page padding + the 1rem gap between the two tiles
      const available = window.innerWidth - 48 - 16;
      const tile = Math.floor(available / 2);
      return Math.max(140, Math.min(500, tile));
    }
    return 200;
  }

  // Icon view: tile width (px). Only the user's explicit slider choice is
  // persisted, so the viewport-fitted default keeps applying until they pick
  // a size themselves.
  let userTileSize = $state(loadSetting('iconSize', null));
  let tileSize = $state(userTileSize ?? defaultTileSizeForViewport());

  // Re-apply the viewport-fitted default when crossing the non-desktop edge
  // (only if the user hasn't chosen a tile size explicitly)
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

  // Masonry view: column count (persisted, default 5).
  // Slider range is 5–2 on smartphones vs 10–3 on desktop.
  let masonryColumns = $state(loadSetting('masonryColumns', 5));
  const masonryMin = $derived(isMobile ? 2 : 3);
  const masonryMax = $derived(isMobile ? 5 : 10);

  // Keep the column count inside the active range when the viewport changes
  $effect(() => {
    const min = isMobile ? 2 : 3;
    const max = isMobile ? 5 : 10;
    if (masonryColumns < min) masonryColumns = min;
    else if (masonryColumns > max) masonryColumns = max;
  });

  // Persist settings whenever they change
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
      console.log('[Books] refreshBooks: loaded', books.length, 'books');
      for (const b of books) {
        console.log('[Books] book', b.title?.slice(0, 30), 'cover_url=', b.cover_url);
      }
    } else {
      console.error('[Books] refreshBooks failed:', data);
    }
  }

  // --- Live search-as-you-type (the Locate pattern) ----------------------
  // Each keystroke re-arms a short debounce before the server match runs;
  // Enter = search now. `searchSeq` guards against stale responses: when a
  // newer search — or a cancel — supersedes an in-flight one, the old
  // response is dropped so it can never overwrite the newer results (or the
  // full list a cancel just restored).
  const SEARCH_DEBOUNCE_MS = 300;
  let searchTimer = null; // the pending debounce (never rendered — a plain let)
  let searchSeq = 0; // bumped on every send and every cancel
  let lastSentQuery = ''; // the last non-empty query sent to the server

  async function runSearch() {
    if (searchTimer) {
      clearTimeout(searchTimer);
      searchTimer = null;
    }
    const query = searchQuery.trim();
    if (!query) {
      // An empty query = the full (unfiltered) list: invalidate any
      // in-flight search, drop its spinner, and refresh everything.
      searchSeq++;
      loading = false;
      currentPage = 1;
      lastSentQuery = '';
      await refreshBooks();
      return;
    }
    if (query === lastSentQuery) return; // already sent / in flight — no duplicate
    lastSentQuery = query;
    const seq = ++searchSeq;
    loading = true;
    try {
      const data = await searchBooks(query, { limit: 1000 });
      if (seq !== searchSeq) return; // superseded by a newer search or a cancel
      if (data.success) {
        books = data.data;
        currentPage = 1; // reset pagination for the new result set
      }
    } catch (err) {
      if (seq !== searchSeq) return;
      console.error('[Books] search failed:', err);
    }
    if (seq === searchSeq) loading = false;
  }

  // Keystroke handler: re-arm the debounce; emptying the field (select-all
  // + delete) ends the search and restores the full list — the [Cancel]
  // path, minus the button.
  function handleInputChange() {
    if (searchTimer) {
      clearTimeout(searchTimer);
      searchTimer = null;
    }
    if (searchQuery.trim() === '') {
      if (lastSentQuery !== '') {
        searchSeq++; // invalidate any in-flight search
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

  // [Cancel] / Esc — clear the field and restore the full (unfiltered)
  // list, cancelling any pending debounce and invalidating an in-flight
  // search so its late response cannot overwrite the restored list.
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
    runSearch(); // empty query → refreshBooks (the full list)
  }

  // A debounce left pending when the page is left must not fire on a page
  // that no longer exists.
  unmount(() => {
    if (searchTimer) clearTimeout(searchTimer);
  });

  function openAddBookModal() {
    showAddBookModal = true;
  }

  async function handleBookSaved() {
    await refreshBooks();
  }

  // App-wide barcode scans are routed by App.svelte (the scan prompt):
  // known books get a [Show Details] [Go to Check-In] prompt, unknown books
  // get [+ Add this Book]. This page no longer opens its own Add modal on a
  // scan; the + Add Book button above still works for manual adds.

  function openEdit(book) {
    editingBook = book;
  }

  async function handleEditSaved() {
    console.log('[Books] handleEditSaved: closing modal and refreshing');
    editingBook = null;
    await refreshBooks();
    console.log('[Books] handleEditSaved: after refresh, books[0].location=', books[0]?.location);
  }

  async function handleBookDeleted() {
    editingBook = null;
    await refreshBooks();
  }

  // Sort handler for list view
  function handleSort(field) {
    if (sortBy === field) {
      sortDir = sortDir === 'asc' ? 'desc' : 'asc';
    } else {
      sortBy = field;
      sortDir = 'asc';
    }
  }

  function getSortArrow(field) {
    if (sortBy === field) return sortDir === 'asc' ? '▲' : '▼';
    return '';
  }

  function isSortActive(field) {
    return sortBy === field;
  }

  // Sorted books for list view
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
          va = (a.location || '\uffff').toLowerCase(); // unknown sorts last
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

  // Pagination derived state (list view)
  let totalPages = $derived(
    pageSize === 'all' ? 1 : Math.max(1, Math.ceil(sortedBooks.length / pageSize))
  );

  // Clamps if the result set shrinks (deletions / new search)
  let effectivePage = $derived(Math.min(currentPage, totalPages));

  // The slice of sortedBooks rendered by the current page
  let pageBooks = $derived.by(() =>
    pageSize === 'all'
      ? sortedBooks
      : sortedBooks.slice((effectivePage - 1) * pageSize, effectivePage * pageSize)
  );

  function setPageSize(size) {
    if (size === pageSize) return;
    pageSize = size;
    currentPage = 1; // changing page size always resets to page 1
  }

  function goPrev() {
    if (pageSize === 'all' || effectivePage <= 1) return;
    currentPage = effectivePage - 1;
  }

  function goNext() {
    if (pageSize === 'all' || effectivePage >= totalPages) return;
    currentPage = effectivePage + 1;
  }

  // Multi-select helpers (list view)
  function toggleSelect(uuid, event) {
    event.stopPropagation();
    if (selectedUUIDs.has(uuid)) {
      const newSet = new Set(selectedUUIDs);
      newSet.delete(uuid);
      selectedUUIDs = newSet;
    } else {
      const newSet = new Set(selectedUUIDs);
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

  function formatDim(val) {
    if (!val || val === 0) return '—';
    return `${Math.round(val)}mm`;
  }

  // Locate handler — trigger WLED animation for this book's container
  async function handleLocate(book) {
    if (!book.last_location) return; // No container mapped
    try {
      await locateContainer(book.last_location);
    } catch (e) {
      console.error('[Books] failed to trigger locate:', e);
    }
  }
</script>

<div class="books-page">
  <div class="page-header page-header--books">
    <h2>My Books</h2>

    <!-- View Mode Toggle -->
    <div class="view-toggle">
      <button
        class="toggle-btn toggle-btn--books"
        class:active={viewMode === 'list'}
        onclick={() => viewMode = 'list'}
        title="List View"
      ><MaskedIcon name="list-view" size="1em" /></button>
      <button
        class="toggle-btn toggle-btn--books"
        class:active={viewMode === 'icon'}
        onclick={() => viewMode = 'icon'}
        title="Icon View"
      ><MaskedIcon name="icon-view" size="1em" /></button>
      <button
        class="toggle-btn toggle-btn--books"
        class:active={viewMode === 'masonry'}
        onclick={() => viewMode = 'masonry'}
        title="Masonry View"
      ><MaskedIcon name="masonry" size="1em" /></button>
    </div>

    <!-- Page Size / Pagination (list view only) -->
    {#if viewMode === 'list'}
      <div class="page-size-group page-size-group--books">
        <button
          class="toggle-btn toggle-btn--books"
          disabled={pageSize === 'all' || effectivePage <= 1}
          onclick={goPrev}
          title="Previous page"
        >← Prev</button>
        <button
          class="toggle-btn toggle-btn--books"
          class:active={pageSize === 50}
          onclick={() => setPageSize(50)}
          title="Show 50 books per page"
        >50</button>
        <button
          class="toggle-btn toggle-btn--books"
          class:active={pageSize === 100}
          onclick={() => setPageSize(100)}
          title="Show 100 books per page"
        >100</button>
        <button
          class="toggle-btn toggle-btn--books"
          class:active={pageSize === 250}
          onclick={() => setPageSize(250)}
          title="Show 250 books per page"
        >250</button>
        <button
          class="toggle-btn toggle-btn--books"
          class:active={pageSize === 'all'}
          onclick={() => setPageSize('all')}
          title="Show all books"
        >All</button>
        <button
          class="toggle-btn toggle-btn--books"
          disabled={pageSize === 'all' || effectivePage >= totalPages}
          onclick={goNext}
          title="Next page"
        >Next →</button>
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
        // Enter = search now: fire immediately for a changed query (a
        // debounce may be pending); an empty query = restore the full
        // list, which always runs (a refresh, never a duplicate search).
        if (e.key === 'Enter') {
          const q = searchQuery.trim();
          if (q === '' || q !== lastSentQuery) runSearch();
        } else if (e.key === 'Escape' && searchQuery.trim()) handleCancelSearch();
      }}
    />
    <!-- [Cancel] appears only while a search is active (text in the field);
         it clears the field and restores the full list. -->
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

  <!-- ==================== LIST VIEW ==================== -->
  {#if viewMode === 'list'}
    <div class="list-view">
      <!-- Multi-select toggle in header -->
      {#if books.length > 0}
        <div class="list-toolbar">
          <label class="multi-select-toggle">
            <input type="checkbox" checked={multiSelect} onchange={toggleMultiSelect} />
            Multi-select
          </label>
          {#if selectedUUIDs.size > 0}
            <span class="selection-count">{selectedUUIDs.size} selected</span>
          {/if}
        </div>
      {/if}

      <table class="books-table">
        <thead>
          <tr>
            <!-- Animated checkbox column header -->
            <th class="col-checkbox" style="--visible: {multiSelect ? 1 : 0}">
              <span class="col-header-text">#</span>
            </th>
            <th class="col-cover col-cover--books">Cover</th>
            <th class="col-title col-title--books" class:sort-active={isSortActive('title')} onclick={() => handleSort('title')}>
              Title {getSortArrow('title')}
            </th>
            <th class="col-author col-author--books" class:sort-active={isSortActive('authors')} onclick={() => handleSort('authors')}>
              Author(s) {getSortArrow('authors')}
            </th>
            <th class="col-dimensions" colspan={dimsExpanded ? 3 : 1}>
              <button class="dims-toggle" onclick={() => { dimsExpanded = !dimsExpanded; }} title="{dimsExpanded ? 'Hide' : 'Show'} dimension columns">
                Dimensions {dimsExpanded ? '▾' : '▸'}
              </button>
            </th>
            <th class="col-location col-location--books" class:sort-active={isSortActive('location')} onclick={() => handleSort('location')}>Location {getSortArrow('location')}</th>
            <th class="col-edit">Details</th>
            <th class="col-locate col-locate--books">Locate</th>
          </tr>
          <!-- Sub-header for dimensions (hidden when collapsed) -->
          {#if dimsExpanded}
          <tr class="dim-subheader">
            <th></th><th></th><th></th><th></th>
            <th class="col-dim col-dim--books" class:sort-active={isSortActive('spine_length')} onclick={() => handleSort('spine_length')}>
              Height {getSortArrow('spine_length')}
            </th>
            <th class="col-dim col-dim--books" class:sort-active={isSortActive('spine_width')} onclick={() => handleSort('spine_width')}>
              Width {getSortArrow('spine_width')}
            </th>
            <th class="col-dim col-dim--books" class:sort-active={isSortActive('spine_depth')} onclick={() => handleSort('spine_depth')}>
              Depth {getSortArrow('spine_depth')}
            </th>
            <th class="col-location col-location--books" class:sort-active={isSortActive('location')} onclick={() => handleSort('location')}>Location {getSortArrow('location')}</th>
            <th></th><th></th>
          </tr>
          {/if}
        </thead>
        <tbody>
          {#each pageBooks as book (book.book_uuid)}
            <tr class="book-row book-row--books" class:selected={selectedUUIDs.has(book.book_uuid)}>
              <!-- Animated checkbox cell -->
              <td class="col-checkbox" style="--visible: {multiSelect ? 1 : 0}">
                <input
                  type="checkbox"
                  checked={selectedUUIDs.has(book.book_uuid)}
                  onchange={(e) => toggleSelect(book.book_uuid, e)}
                />
              </td>
              <td class="col-cover col-cover--books">
                {#if book.cover_url}
                  <img src={book.cover_url} alt={book.title} class="cover-thumb cover-thumb--books" />
                {:else}
                  <div class="cover-placeholder cover-placeholder--books">No Cover</div>
                {/if}
              </td>
              <td class="col-title col-title--books">{book.title}</td>
              <td class="col-author col-author--books">{book.authors || '—'}</td>
              {#if dimsExpanded}
              <td class="col-dim col-dim--books">{formatDim(book.spine_length)}</td>
              <td class="col-dim col-dim--books">{formatDim(book.spine_width)}</td>
              <td class="col-dim col-dim--books">{formatDim(book.spine_depth)}</td>
              {/if}
              <td class="col-location col-location--books">{book.location || '—'}</td>
              <td class="col-edit">
                <button class="btn btn--books btn-ghost btn-ghost--books edit-btn" onclick={() => openEdit(book)}>
                  <svg class="edit-icon-inline edit-icon-inline--books" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M22.853 15.14l-2-2c-.2-.2-.52-.2-.71 0l-8 8c-.1.09-.15.22-.15.35v2c0 .27.22.5.5.5h2c.13 0 .26-.06.35-.15l5.99-5.997c0-.01 0-.01 0-.01 0-.01 0-.01 0-.01l1.99-2c.19-.2.19-.52 0-.71Zm-8.56 7.85h-1.3v-1.3l5.5-5.5 1.29 1.29 -5.5 5.5Zm6.2-6.21l-1.3-1.3 1.29-1.3 1.29 1.29 -1.3 1.29Zm-10 4.2h-7c-.827 0-1.5-.68-1.5-1.5V4.46c.42.31.93.51 1.5.51h13.5v9c0 .27.22.5.5.5 .27 0 .5-.23.5-.5v-9.5c0-.02-.01-.04-.01-.05 -.01-.01-.01-.02-.01-.03 -.02-.08-.05-.15-.09-.21 -.01-.01-.01-.03-.02-.03 -.01-.01-.39-.51-.39-1.69 0-1.175.37-1.675.37-1.675 .12-.15.15-.356.07-.534 -.09-.18-.26-.3-.46-.3h-14c-1.38 0-2.5 1.121-2.5 2.5v17c0 1.37 1.12 2.5 2.5 2.5h7c.27 0 .5-.23.5-.5 0-.28-.23-.5-.5-.5Zm-7-20h13.209c-.09.26-.14.611-.18 1 -.02-.01-.03-.01-.04-.01h-13c-.28 0-.5.22-.5.5 0 .27.22.5.5.5h13c.01 0 .02-.01.03-.01 .03.39.09.74.17 1H3.47c-.827 0-1.5-.673-1.5-1.5s.673-1.5 1.5-1.5Z"/></svg>
                  <span class="btn-text-desktop btn-text-desktop--books">Book Details</span>
                  <span class="btn-text-mobile btn-text-mobile--books">Details</span>
                </button>
              </td>
              <td class="col-locate col-locate--books">
                <button class="btn btn--books btn-ghost btn-ghost--books locate-btn locate-btn--books" onclick={() => handleLocate(book)}>
                  <svg class="locate-icon-inline locate-icon-inline--books" width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                    <circle cx="11" cy="11" r="7"/>
                    <line x1="16.5" y1="16.5" x2="21" y2="21"/>
                  </svg>
                  <span class="btn-text-desktop btn-text-desktop--books">Locate Book</span>
                  <span class="btn-text-mobile btn-text-mobile--books">Locate</span>
                </button>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>

      {#if books.length === 0}
        <p class="empty-state empty-state--books">No books found.</p>
      {:else if pageSize !== 'all' && totalPages > 1}
        <!-- Bottom pagination (hidden in "All" mode) -->
        <div class="list-pagination list-pagination--books">
          <button class="toggle-btn toggle-btn--books" disabled={effectivePage <= 1} onclick={goPrev} title="Previous page">← Prev</button>
          <span class="page-indicator">Page {effectivePage} of {totalPages}</span>
          <button class="toggle-btn toggle-btn--books" disabled={effectivePage >= totalPages} onclick={goNext} title="Next page">Next →</button>
        </div>
      {/if}
    </div>
  {/if}

  <!-- ==================== ICON VIEW ==================== -->
  {#if viewMode === 'icon'}
    <div class="icon-view">
      <div class="icon-toolbar">
        <label>Tile Size</label>
        <input type="range" min="140" max="500" bind:value={tileSize} onchange={handleTileSizeChange} />
        <span class="size-label">{tileSize}px</span>
      </div>

      <div class="icon-grid" style="--tile-size: {tileSize}px">
        {#each books as book (book.book_uuid)}
          <div class="icon-tile">
            {#if book.cover_url}
              <img src={book.cover_url} alt={book.title} class="icon-cover" />
            {:else}
              <div class="cover-placeholder cover-placeholder--books">No Cover</div>
            {/if}
            <div class="icon-info">
              <h3>{book.title}</h3>
              <p class="authors">{book.authors || '—'}</p>
            </div>
                        <div class="icon-actions">
              <button class="btn btn--books btn-ghost btn-ghost--books edit-btn" onclick={() => openEdit(book)}>
                <svg class="edit-icon-inline edit-icon-inline--books" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M22.853 15.14l-2-2c-.2-.2-.52-.2-.71 0l-8 8c-.1.09-.15.22-.15.35v2c0 .27.22.5.5.5h2c.13 0 .26-.06.35-.15l5.99-5.997c0-.01 0-.01 0-.01 0-.01 0-.01 0-.01l1.99-2c.19-.2.19-.52 0-.71Zm-8.56 7.85h-1.3v-1.3l5.5-5.5 1.29 1.29 -5.5 5.5Zm6.2-6.21l-1.3-1.3 1.29-1.3 1.29 1.29 -1.3 1.29Zm-10 4.2h-7c-.827 0-1.5-.68-1.5-1.5V4.46c.42.31.93.51 1.5.51h13.5v9c0 .27.22.5.5.5 .27 0 .5-.23.5-.5v-9.5c0-.02-.01-.04-.01-.05 -.01-.01-.01-.02-.01-.03 -.02-.08-.05-.15-.09-.21 -.01-.01-.01-.03-.02-.03 -.01-.01-.39-.51-.39-1.69 0-1.175.37-1.675.37-1.675 .12-.15.15-.356.07-.534 -.09-.18-.26-.3-.46-.3h-14c-1.38 0-2.5 1.121-2.5 2.5v17c0 1.37 1.12 2.5 2.5 2.5h7c.27 0 .5-.23.5-.5 0-.28-.23-.5-.5-.5Zm-7-20h13.209c-.09.26-.14.611-.18 1 -.02-.01-.03-.01-.04-.01h-13c-.28 0-.5.22-.5.5 0 .27.22.5.5.5h13c.01 0 .02-.01.03-.01 .03.39.09.74.17 1H3.47c-.827 0-1.5-.673-1.5-1.5s.673-1.5 1.5-1.5Z"/></svg>
                Edit
              </button>
            </div>
          </div>
        {/each}
      </div>

      {#if books.length === 0}
        <p class="empty-state empty-state--books">No books found.</p>
      {/if}
    </div>
  {/if}

  <!-- ==================== MASONRY VIEW ==================== -->
  {#if viewMode === 'masonry'}
    <div class="masonry-view">
      <div class="masonry-toolbar">
        <label>Columns</label>
        <span class="size-label">{masonryColumns}</span>
        <input type="range" min={masonryMin} max={masonryMax} step="1" bind:value={masonryColumns} class="reversed-slider" />
      </div>

      <div class="masonry-grid" style="--cols: {masonryColumns}">
        {#each books as book (book.book_uuid)}
          <div class="masonry-item" onclick={() => openEdit(book)}>
            {#if book.cover_url}
              <img src={book.cover_url} alt={book.title} class="masonry-cover" />
            {:else}
              <div class="cover-placeholder cover-placeholder--books">No Cover</div>
            {/if}
            <div class="masonry-info">
              <h3>{book.title}</h3>
              <p class="authors">{book.authors || '—'}</p>
            </div>
          </div>
        {/each}
      </div>

      {#if books.length === 0}
        <p class="empty-state empty-state--books">No books found.</p>
      {/if}
    </div>
  {/if}

  <!-- Add Book Modal (opened by the + Add Book button) -->
  <BookModal
    mode="add"
    bind:open={showAddBookModal}
    {navigate}
    onSaved={handleBookSaved}
  />

  <!-- Edit Book Modal -->
  <BookModal mode="edit-book" bind:data={editingBook} onSaved={handleEditSaved} onDelete={handleBookDeleted} />
</div>


