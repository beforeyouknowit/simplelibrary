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
  import InboxTable from '../components/InboxTable.svelte';

  let { navigate = () => {} } = $props();

  let books = $state([]);
  let loading = $state(true);
  let editingBook = $state(null);
  let storeBook = $state(null);
  let showStoreModal = $state(false);
  let returningBook = $state(null);
  let showReturnModal = $state(false);

  let sortBy = $state('title');
  let sortDir = $state('asc');
  let multiSelect = $state(false);
  let selectedUUIDs = $state(new Set());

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
          va = (a.location || '\uffff').toLowerCase();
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

  // Sort rank for the Status column (New < Needs shelving < Missing).
  function statusRank(book) {
    if (book.is_missing) return 2;
    if (book.needs_placement) return 1;
    return 0;
  }

  function openEdit(book) { editingBook = book; }
  function openStore(book) { storeBook = book; showStoreModal = true; }
  function openReturn(book) { returningBook = book; showReturnModal = true; }

  async function handleBookSaved() {
    editingBook = null;
    storeBook = null;
    showStoreModal = false;
    returningBook = null;
    showReturnModal = false;
    await refresh();
  }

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

  async function confirmPlacement(book) {
    armReturnLight(book.last_location);
    const res = await updateBook({ ...book, needs_placement: false }, !!book.fit_override);
    if (res.success) {
      releaseReturnLight(book);
      await refresh();
    } else if (res.status === 409) {
      if (returnLightTimer) clearTimeout(returnLightTimer);
      returnLightTimer = null;
      openStore(book);
    } else {
      releaseReturnLight(book);
      console.error('[Inbox] failed to confirm placement:', res);
    }
  }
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
    <div class="list-toolbar list-toolbar--inbox">
      <label class="multi-select-toggle">
        <input type="checkbox" checked={multiSelect} onchange={toggleMultiSelect} />
        Multi-select
      </label>
      {#if selectedUUIDs.size > 0}
        <span class="selection-count">{selectedUUIDs.size} selected</span>
      {/if}
      <div class="page-size-group">
        <button class="toggle-btn toggle-btn--inbox" disabled={pageSize === 'all' || effectivePage <= 1} onclick={goPrev} title="Previous page">‹ Prev</button>
        <button class="toggle-btn toggle-btn--inbox" class:active={pageSize === 50} onclick={() => setPageSize(50)} title="Show 50 books per page">50</button>
        <button class="toggle-btn toggle-btn--inbox" class:active={pageSize === 100} onclick={() => setPageSize(100)} title="Show 100 books per page">100</button>
        <button class="toggle-btn toggle-btn--inbox" class:active={pageSize === 250} onclick={() => setPageSize(250)} title="Show 250 books per page">250</button>
        <button class="toggle-btn toggle-btn--inbox" class:active={pageSize === 'all'} onclick={() => setPageSize('all')} title="Show all books">All</button>
        <button class="toggle-btn toggle-btn--inbox" disabled={pageSize === 'all' || effectivePage >= totalPages} onclick={goNext} title="Next page">Next ›</button>
        {#if pageSize === 'all'}
          <span class="all-count">Showing all {books.length} books</span>
        {/if}
      </div>
    </div>

    <InboxTable
      {books={pageBooks}}
      {multiSelect}
      {selectedUUIDs}
      {sortBy}
      {sortDir}
      onToggleSelect={toggleSelect}
      onSort={handleSort}
      onEdit={openEdit}
      onStore={openStore}
      onReturn={openReturn}
      onConfirmPlacement={confirmPlacement}
    />

    {#if pageSize !== 'all' && totalPages > 1}
      <div class="list-pagination list-pagination--inbox">
        <button class="toggle-btn toggle-btn--inbox" disabled={effectivePage <= 1} onclick={goPrev} title="Previous page">‹ Prev</button>
        <span class="page-indicator">Page {effectivePage} of {totalPages}</span>
        <button class="toggle-btn toggle-btn--inbox" disabled={effectivePage >= totalPages} onclick={goNext} title="Next page">Next ›</button>
      </div>
    {/if}
  {/if}

  <BookModal mode="edit-book" bind:data={editingBook} onSaved={handleBookSaved} />

  <LocationSuggestionModal
    bind:open={showStoreModal}
    book={storeBook}
    onSaved={handleBookSaved}
  />

  <ReturnConfirmationModal
    bind:open={showReturnModal}
    book={returningBook}
    onResolved={handleBookSaved}
  />

</div>
