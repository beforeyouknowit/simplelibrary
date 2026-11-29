<script>
  import './Inbox.css';
  import { onMount } from 'svelte';
  import {
    listInboxAwaiting,
    updateBook,
    startHeldHighlights,
    releaseHeldHighlights,
  } from '../lib/api.js';
  import BookModal from '../components/BookModal.svelte';
  import LocationSuggestionModal from '../components/LocationSuggestionModal.svelte';
  import ReturnConfirmationModal from '../components/ReturnConfirmationModal.svelte';

  let { navigate = () => {} } = $props();

  // The Inbox is the "awaiting attention" staging area — library
  // books with no location (need placement) or marked missing (need
  // confirmation). Books simply checked out, at home, are NOT listed.
  let books = $state([]);
  let loading = $state(true);
  let editingBook = $state(null); // BookModal edit
  let storeBook = $state(null); // LocationSuggestionModal ("Store This Book")
  let showStoreModal = $state(false);
  let returningBook = $state(null); // ReturnConfirmationModal ("It's back")
  let showReturnModal = $state(false);

  // Sort state (list view) — local; the Books page keeps its own persisted sort.
  let sortBy = $state('title');
  let sortDir = $state('asc');

  // Multi-select (the Books-page pattern: a toolbar toggle reveals the checkbox
  // column; no batch actions ride on it yet — Select All / Deselect
  // defaults are not wired up).
  let multiSelect = $state(false);
  let selectedUUIDs = $state(new Set());

  // Pagination (the Books-page pattern). The page-size preference is SHARED
  // with the Books page — one app-wide setting. The page number itself is
  // never persisted (always starts at page 1). Values: 50 | 100 | 250 | 'all'.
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

  let pageSize = $state(loadSetting('pageSize', 50));
  let currentPage = $state(1);

  $effect(() => { saveSetting('pageSize', pageSize); });

  function toggleSelect(uuid) {
    if (selectedUUIDs.has(uuid)) {
      const s = new Set(selectedUUIDs);
      s.delete(uuid);
      selectedUUIDs = s;
    } else {
      selectedUUIDs = new Set([...selectedUUIDs, uuid]);
    }
  }

  function toggleMultiSelect() {
    multiSelect = !multiSelect;
    if (!multiSelect) selectedUUIDs = new Set();
  }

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

  let sortedBooks = $derived(
    [...books].sort((a, b) => {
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
          va = (a.location || '\uffff').toLowerCase(); // no-location sorts last (asc)
          vb = (b.location || '\uffff').toLowerCase();
          break;
        case 'checked_in':
          va = a.is_checked_in === false ? 0 : a.is_checked_in === true ? 1 : 0.5;
          vb = b.is_checked_in === false ? 0 : b.is_checked_in === true ? 1 : 0.5;
          break;
        case 'missing':
          va = a.is_missing ? 1 : 0;
          vb = b.is_missing ? 1 : 0;
          break;
        case 'status':
          va = statusRank(a);
          vb = statusRank(b);
          break;
        default:
          va = (a.title || '').toLowerCase();
          vb = (b.title || '').toLowerCase();
      }
      if (typeof va === 'string') {
        return sortDir === 'asc' ? va.localeCompare(vb) : vb.localeCompare(va);
      }
      return sortDir === 'asc' ? va - vb : vb - va;
    })
  );

  // Pagination derived state (the Books-page pattern)
  let totalPages = $derived(
    pageSize === 'all' ? 1 : Math.max(1, Math.ceil(sortedBooks.length / pageSize))
  );

  // Clamps if the result set shrinks (books leaving the awaiting list)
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

  async function refresh() {
    loading = true;
    const data = await listInboxAwaiting();
    if (data.success) {
      books = Array.isArray(data.data) ? data.data : [];
    } else {
      console.error('[Inbox] refresh failed:', data);
    }
    loading = false;
  }

  onMount(() => {
    void refresh();
  });

  function formatDim(mm) {
    if (!mm || mm <= 0) return '—';
    return `${Math.round(mm)} mm`;
  }

  // The Inbox status of an awaiting book: missing, awaiting shelving (a home
  // is needed — new, or returned-but-not-shelved), or brand new. Missing wins
  // (a book can be both missing and unshelved). Drives the badge colour + label
  // and the Status column's sort rank.
  function statusKey(book) {
    if (book.is_missing) return 'missing';
    if (book.needs_placement) return 'needs-shelving';
    return 'new';
  }

  function statusLabel(book) {
    if (book.is_missing) return 'Missing';
    if (book.needs_placement) return 'Needs shelving';
    return 'New';
  }

  // Sort rank for the Status column (New < Needs shelving < Missing).
  function statusRank(book) {
    return statusKey(book) === 'missing' ? 2 : statusKey(book) === 'needs-shelving' ? 1 : 0;
  }

  function openEdit(book) {
    editingBook = book;
  }

  function openStore(book) {
    storeBook = book;
    showStoreModal = true;
  }

  function openReturn(book) {
    returningBook = book;
    showReturnModal = true;
  }

  async function handleBookSaved() {
    editingBook = null;
    storeBook = null;
    showStoreModal = false;
    returningBook = null;
    showReturnModal = false;
    await refresh();
  }

  // Held "highlight available" lights for the return destination:
  // clicking "Return to C-3" pulses C-3's WLED strip so the user can see
  // where the book belongs. Bounded by a ~15 s client timer and released on
  // success / navigation — the server's backstop is the final guarantee.
  let returnLightTimer = null;

  function armReturnLight(uuid) {
    if (!uuid) return;
    if (returnLightTimer) clearTimeout(returnLightTimer);
    returnLightTimer = null;
    startHeldHighlights([uuid], 'return')
      .then((res) => {
        if (!res?.success) return;
        returnLightTimer = setTimeout(() => {
          returnLightTimer = null;
          releaseHeldHighlights([uuid]).catch(() => {});
        }, 15000);
      })
      .catch((err) => console.error('[Inbox] failed to light the return destination:', err));
  }

  function releaseReturnLight(book) {
    if (returnLightTimer) clearTimeout(returnLightTimer);
    returnLightTimer = null;
    if (book?.last_location) releaseHeldHighlights([book.last_location]).catch(() => {});
  }

  // "Return to A-1": confirm a checked-in book (needs_placement) is physically
  // shelved at its home container — clears the needs-placement flag so the
  // book leaves the awaiting list. The home was fit-checked at check-in; if a
  // later change ever blocks the round-trip with a 409, fall through to the
  // placement flow so the user can resolve it explicitly.
  async function confirmPlacement(book) {
    armReturnLight(book.last_location);
    const res = await updateBook({ ...book, needs_placement: false }, !!book.fit_override);
    if (res.success) {
      releaseReturnLight(book);
      await refresh();
    } else if (res.status === 409) {
      // The placement flow's own (suggestion) lights take over — drop the
      // return timer so its release can't snuff the new lights.
      if (returnLightTimer) clearTimeout(returnLightTimer);
      returnLightTimer = null;
      openStore(book);
    } else {
      releaseReturnLight(book);
      console.error('[Inbox] failed to confirm placement:', res);
    }
  }

  // Deliberately NO release-all on unmount: the zero-arg release would snuff
  // the SUGGESTION lights the user deliberately left on to go look on the
  // Shelves canvas (the overlay blocks the sidebar, so "close, then navigate"
  // is their route there — the canvas re-seeds the glow from the registry on
  // mount). The 15s return-home timer is left to run: it releases ONLY this
  // page's return-home container, and the server backstop is the final
  // guarantee for anything orphaned.

  // App-wide barcode scans are routed by App.svelte (the scan prompt), not
  // this page.
</script>

<div class="inbox-page">
  <div class="page-header page-header--inbox">
    <h2>Inbox</h2>
  </div>

  <p class="description">
    Books that need attention: checked in and awaiting shelving, no location assigned, or
    missing. Scan a barcode any time to add a new book.
  </p>

  {#if books.length === 0}
    <p class="empty-state empty-state--inbox">Nothing needs attention — every book is home and accounted for.</p>
  {:else}
    <!-- Multi-select toggle in header (same pattern as the Books page) -->
    <div class="list-toolbar list-toolbar--inbox">
      <label class="multi-select-toggle">
        <input type="checkbox" checked={multiSelect} onchange={toggleMultiSelect} />
        Multi-select
      </label>
      {#if selectedUUIDs.size > 0}
        <span class="selection-count">{selectedUUIDs.size} selected</span>
      {/if}
      <div class="page-size-group">
        <button
          class="toggle-btn toggle-btn--inbox"
          disabled={pageSize === 'all' || effectivePage <= 1}
          onclick={goPrev}
          title="Previous page"
        >‹ Prev</button>
        <button
          class="toggle-btn toggle-btn--inbox"
          class:active={pageSize === 50}
          onclick={() => setPageSize(50)}
          title="Show 50 books per page"
        >50</button>
        <button
          class="toggle-btn toggle-btn--inbox"
          class:active={pageSize === 100}
          onclick={() => setPageSize(100)}
          title="Show 100 books per page"
        >100</button>
        <button
          class="toggle-btn toggle-btn--inbox"
          class:active={pageSize === 250}
          onclick={() => setPageSize(250)}
          title="Show 250 books per page"
        >250</button>
        <button
          class="toggle-btn toggle-btn--inbox"
          class:active={pageSize === 'all'}
          onclick={() => setPageSize('all')}
          title="Show all books"
        >All</button>
        <button
          class="toggle-btn toggle-btn--inbox"
          disabled={pageSize === 'all' || effectivePage >= totalPages}
          onclick={goNext}
          title="Next page"
        >Next ›</button>
        {#if pageSize === 'all'}
          <span class="all-count">Showing all {books.length} books</span>
        {/if}
      </div>
    </div>

    <table class="inbox-table">
      <thead>
        <tr>
          <!-- Animated checkbox column header -->
          <th class="col-checkbox" style="--visible: {multiSelect ? 1 : 0}">
            <span class="col-header-text">#</span>
          </th>
          <th class="col-cover col-cover--inbox">Cover</th>
          <th class="col-title col-title--inbox" class:sort-active={isSortActive('title')} onclick={() => handleSort('title')}>
            Title {getSortArrow('title')}
          </th>
          <th class="col-author col-author--inbox" class:sort-active={isSortActive('authors')} onclick={() => handleSort('authors')}>
            Author(s) {getSortArrow('authors')}
          </th>
          <th class="col-dimensions" colspan="3">Dimensions</th>
          <th class="col-location col-location--inbox" class:sort-active={isSortActive('location')} onclick={() => handleSort('location')}>Location {getSortArrow('location')}</th>
          <th class="col-flag" class:sort-active={isSortActive('status')} onclick={() => handleSort('status')}>Status {getSortArrow('status')}</th>
          <th class="col-flag" class:sort-active={isSortActive('missing')} onclick={() => handleSort('missing')}>Missing {getSortArrow('missing')}</th>
          <th class="col-edit">Details</th>
        </tr>
        <!-- Sub-header for dimensions -->
        <tr class="dim-subheader dim-subheader--inbox">
          <th></th><th></th><th></th><th></th>
          <th class="col-dim col-dim--inbox" class:sort-active={isSortActive('spine_length')} onclick={() => handleSort('spine_length')}>
            Height {getSortArrow('spine_length')}
          </th>
          <th class="col-dim col-dim--inbox" class:sort-active={isSortActive('spine_width')} onclick={() => handleSort('spine_width')}>
            Width {getSortArrow('spine_width')}
          </th>
          <th class="col-dim col-dim--inbox" class:sort-active={isSortActive('spine_depth')} onclick={() => handleSort('spine_depth')}>
            Depth {getSortArrow('spine_depth')}
          </th>
          <th></th><th></th><th></th><th></th>
        </tr>
      </thead>
      <tbody>
        {#each pageBooks as book (book.book_uuid)}
          <tr class="book-row" class:row-missing={book.is_missing} class:selected={selectedUUIDs.has(book.book_uuid)}>
            <!-- Animated checkbox cell -->
            <td class="col-checkbox" style="--visible: {multiSelect ? 1 : 0}">
              <input
                type="checkbox"
                checked={selectedUUIDs.has(book.book_uuid)}
                onchange={() => toggleSelect(book.book_uuid)}
              />
            </td>
            <td class="col-cover col-cover--inbox">
              {#if book.cover_url}
                <img src={book.cover_url} alt={book.title} class="cover-thumb cover-thumb--inbox" />
              {:else}
                <div class="cover-placeholder cover-placeholder--inbox">No Cover</div>
              {/if}
            </td>
            <td class="col-title col-title--inbox">{book.title || 'Unknown title'}</td>
            <td class="col-author col-author--inbox">{book.authors || '—'}</td>
            <td class="col-dim col-dim--inbox">{formatDim(book.spine_length)}</td>
            <td class="col-dim col-dim--inbox">{formatDim(book.spine_width)}</td>
            <td class="col-dim col-dim--inbox">{formatDim(book.spine_depth)}</td>
            <td class="col-location col-location--inbox">
              {#if book.needs_placement && book.last_location}
                <!-- Checked in and awaiting shelving: one click confirms the
                     book is physically back at its home container. -->
                <button
                  class="btn-return-home"
                  title="Confirm the book is physically shelved at {book.location || book.last_location}"
                  onclick={() => confirmPlacement(book)}
                >
                  Return to {book.location || book.last_location}
                </button>
              {:else if !book.last_location}
                <button class="btn-store" onclick={() => openStore(book)}>
                  <svg class="store-icon" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                    <path d="M3 21h18"/>
                    <path d="M5 21V7l7-4 7 4v14"/>
                    <path d="M9 21v-6h6v6"/>
                  </svg>
                  <span class="btn-text-desktop">Store This Book</span>
                  <span class="btn-text-mobile">Store</span>
                </button>
              {:else}
                <!-- A located, not-awaiting book in the Inbox is missing: plain
                     text (the Missing column offers the "It's back" flow). -->
                <span>{book.location || book.last_location}</span>
              {/if}
            </td>
            <td class="col-flag">
              <span class="status-badge status-badge--{statusKey(book)}">{statusLabel(book)}</span>
            </td>
            <td class="col-flag">
              {#if book.is_missing}
                <button class="btn-return" title="Confirm the book is back" onclick={() => openReturn(book)}>
                  It's back
                </button>
              {:else}
                <span class="flag flag-null">—</span>
              {/if}
            </td>
            <td class="col-edit">
              <button class="btn-edit" onclick={() => openEdit(book)}>
                <svg class="edit-icon-inline edit-icon-inline--inbox" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M22.853 15.14l-2-2c-.2-.2-.52-.2-.71 0l-8 8c-.1.09-.15.22-.15.35v2c0 .27.22.5.5.5h2c.13 0 .26-.06.35-.15l5.99-5.997c0-.01 0-.01 0-.01 0-.01 0-.01 0-.01l1.99-2c.19-.2.19-.52 0-.71Zm-8.56 7.85h-1.3v-1.3l5.5-5.5 1.29 1.29 -5.5 5.5Zm6.2-6.21l-1.3-1.3 1.29-1.3 1.29 1.29 -1.3 1.29Zm-10 4.2h-7c-.827 0-1.5-.68-1.5-1.5V4.46c.42.31.93.51 1.5.51h13.5v9c0 .27.22.5.5.5 .27 0 .5-.23.5-.5v-9.5c0-.02-.01-.04-.01-.05 -.01-.01-.01-.02-.01-.03 -.02-.08-.05-.15-.09-.21 -.01-.01-.01-.03-.02-.03 -.01-.01-.39-.51-.39-1.69 0-1.175.37-1.675.37-1.675 .12-.15.15-.356.07-.534 -.09-.18-.26-.3-.46-.3h-14c-1.38 0-2.5 1.121-2.5 2.5v17c0 1.37 1.12 2.5 2.5 2.5h7c.27 0 .5-.23.5-.5 0-.28-.23-.5-.5-.5Zm-7-20h13.209c-.09.26-.14.611-.18 1 -.02-.01-.03-.01-.04-.01h-13c-.28 0-.5.22-.5.5 0 .27.22.5.5.5h13c.01 0 .02-.01.03-.01 .03.39.09.74.17 1H3.47c-.827 0-1.5-.673-1.5-1.5s.673-1.5 1.5-1.5Z"/></svg>
                <span class="btn-text-desktop">Book Details</span>
                <span class="btn-text-mobile">Details</span>
              </button>
            </td>
          </tr>
        {/each}
      </tbody>
    </table>

    {#if pageSize !== 'all' && totalPages > 1}
      <!-- Bottom pagination (hidden in "All" mode) — the Books-page pattern -->
      <div class="list-pagination list-pagination--inbox">
        <button class="toggle-btn toggle-btn--inbox" disabled={effectivePage <= 1} onclick={goPrev} title="Previous page">‹ Prev</button>
        <span class="page-indicator">Page {effectivePage} of {totalPages}</span>
        <button class="toggle-btn toggle-btn--inbox" disabled={effectivePage >= totalPages} onclick={goNext} title="Next page">Next ›</button>
      </div>
    {/if}
  {/if}

  <!-- Edit Book Modal -->
  <BookModal mode="edit-book" bind:data={editingBook} onSaved={handleBookSaved} />

  <!-- Shared placement flow ("Store This Book") -->
  <LocationSuggestionModal
    bind:open={showStoreModal}
    book={storeBook}
    onSaved={handleBookSaved}
  />

  <!-- "It's back" return-confirmation flow -->
  <ReturnConfirmationModal
    bind:open={showReturnModal}
    book={returningBook}
    onResolved={handleBookSaved}
  />

</div>


