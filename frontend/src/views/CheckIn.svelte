<script>
  import './CheckIn.css';
  import MaskedIcon from '../components/icons/MaskedIcon.svelte';
  import { onMount, tick } from 'svelte';
  import { SvelteSet } from 'svelte/reactivity';
  import { scanISBN, checkInBook, listContainers, getSettings } from '../lib/api.js';
  import BookModal from '../components/BookModal.svelte';

  let { navigate = () => {} } = $props();

  // --- ISBN search / scan input ---
  let isbnInput = $state('');
  let inputError = $state('');
  let inputSuccess = $state('');
  let inputEl;

  // The in-memory check-in queue: scanned/typed books that are NOT yet
  // checked in. Returning them to the library (check-in) is the Inbox's
  // responsibility — this page batches the check-in; all placement decisions
  // (store / return-to-home / fit overrides) happen in the Inbox.
  let queuedBooks = $state([]);
  let containersMap = $state({}); // UUID -> display_label

  // Multi-select (the Books-page pattern; ON by default here — the batch
  // return is the page's primary action).
  let multiSelect = $state(true);
  let selectedUUIDs = $state(new Set());
  let returning = $state(false);

  // Display setting: auto-navigate to the Inbox once the queue is fully
  // processed by "Return to Inbox".
  let checkInAutoNavigate = $state(false);

  // ISBN-13 validation (with Luhn check) and ISBN-10 to ISBN-13 conversion
  function validateISBN(input) {
    const cleaned = input.replace(/\s-/g, '').replace(/[^0-9Xx]/g, '');

    if (cleaned.length === 13) {
      let sum = 0;
      for (let i = 0; i < 13; i++) {
        const digit = parseInt(cleaned[i], 10);
        if (isNaN(digit)) return null;
        sum += (i % 2 === 0 ? 1 : 3) * digit;
      }
      return sum % 10 === 0 ? cleaned : null;
    }

    if (cleaned.length === 10) {
      const isbn10 = cleaned;
      let sum10 = 0;
      for (let i = 0; i < 9; i++) {
        const digit = parseInt(isbn10[i], 10);
        if (isNaN(digit)) return null;
        sum10 += (i + 1) * digit;
      }
      const lastChar = isbn10[9].toUpperCase();
      const lastVal = lastChar === 'X' ? 10 : parseInt(lastChar, 10);
      if (isNaN(lastVal)) return null;
      sum10 += 10 * lastVal;
      if (sum10 % 11 !== 0) return null;

      const isbn13 = '978' + isbn10.slice(0, -1);
      let sum13 = 0;
      for (let i = 0; i < 12; i++) {
        sum13 += (i % 2 === 0 ? 1 : 3) * parseInt(isbn13[i], 10);
      }
      const checkDigit = (10 - (sum13 % 10)) % 10;
      return isbn13 + checkDigit.toString();
    }

    return null;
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
      const data = await getSettings();
      if (data?.success) {
        checkInAutoNavigate = !!data.data?.library?.checkin_auto_navigate;
      }
    } catch {
      // non-fatal: the display default (off) stays
    }
  }

  // The book's home container label (for the Home column).
  function resolveHomeLabel(book) {
    if (!book.last_location) return null;
    return containersMap[book.last_location] || null;
  }

  // Queue a known book for the batch return. Shared by the typed search and
  // the app-wide barcode listener. Newly queued rows are selected by default
  // (a rapid scan-then-return is one click).
  function queueBook(book) {
    if (book.is_checked_in && book.last_location) {
      inputError = `"${book.title}" is already checked in at ${resolveHomeLabel(book) || 'unknown location'}.`;
      focusInput();
      return;
    }

    if (queuedBooks.find((b) => b.book_uuid === book.book_uuid)) {
      inputError = `"${book.title}" is already in the check-in queue.`;
      focusInput();
      return;
    }

    queuedBooks = [...queuedBooks, { ...book }];
    selectedUUIDs = new Set([...selectedUUIDs, book.book_uuid]);
    inputSuccess = `"${book.title}" added to the check-in queue.`;
    focusInput();
  }

  async function handleSearch() {
    inputError = '';
    inputSuccess = '';

    const isbn13 = validateISBN(isbnInput);
    if (!isbn13) {
      inputError = 'Invalid ISBN. Please enter a valid ISBN-10 or ISBN-13.';
      isbnInput = '';
      focusInput();
      return;
    }

    try {
      const result = await scanISBN(isbn13);
      if (!result.success) {
        inputError = result.error || 'Book not found in library.';
        isbnInput = '';
        focusInput();
        return;
      }

      const book = result.data;

      // Defensive: the scan endpoint only returns library books now.
      if (!book?.book_uuid) {
        inputError = "This book isn't in your library. Add it first, then check it in.";
        isbnInput = '';
        focusInput();
        return;
      }

      isbnInput = '';
      queueBook(book);
    } catch {
      inputError = 'Search failed. Please try again.';
      isbnInput = '';
      focusInput();
    }
  }

  // --- Multi-select (Books-page pattern) ---
  function toggleSelect(uuid) {
    if (selectedUUIDs.has(uuid)) {
      const s = new SvelteSet(selectedUUIDs);
      s.delete(uuid);
      selectedUUIDs = s;
    } else {
      selectedUUIDs = new Set([...selectedUUIDs, uuid]);
    }
  }

  function toggleMultiSelect() {
    multiSelect = !multiSelect;
    if (!multiSelect) selectedUUIDs = new SvelteSet();
  }

  function selectAll() {
    selectedUUIDs = new Set(queuedBooks.map((b) => b.book_uuid));
  }

  function deselectAll() {
    selectedUUIDs = new SvelteSet();
  }

  function removeFromQueue(book) {
    queuedBooks = queuedBooks.filter((b) => b.book_uuid !== book.book_uuid);
    if (selectedUUIDs.has(book.book_uuid)) {
      const s = new SvelteSet(selectedUUIDs);
      s.delete(book.book_uuid);
      selectedUUIDs = s;
    }
  }

  // --- Batch: "Return to Inbox" ---
  // Checks in every selected book:
  //  - with a home  -> checked in at its home (the Inbox then offers the one-
  //    click "Return to X" confirmation);
  //  - with no home -> checked in homeless (the Inbox offers "Store This Book");
  //  - fit-blocked  -> if the book carries a stored fit-override it is applied
  //    silently; otherwise the book is checked in homeless (clear_location)
  //    and counted "needs attention" for the summary.
  async function handleReturnToInbox() {
    const selected = queuedBooks.filter((b) => selectedUUIDs.has(b.book_uuid));
    if (selected.length === 0 || returning) return;

    returning = true;
    inputSuccess = '';
    inputError = '';

    let homeCount = 0;
    let storeCount = 0;
    let attentionCount = 0;
    let errorCount = 0;
    const processed = new SvelteSet();

    for (const book of selected) {
      const home = book.last_location || '';
      try {
        let res = await checkInBook(book.book_uuid, home, !!book.fit_override, false);
        let fellBack = false;
        if (!res.success && res.status === 409) {
          // No stored override applied (it would have gone in above): the home
          // no longer holds this book. Check it in homeless so the Inbox's
          // placement flow takes over.
          res = await checkInBook(book.book_uuid, '', false, true);
          fellBack = true;
        }
        if (res.success) {
          processed.add(book.book_uuid);
          if (fellBack) attentionCount++;
          else if (home) homeCount++;
          else storeCount++;
        } else {
          errorCount++;
        }
      } catch {
        errorCount++;
      }
    }

    queuedBooks = queuedBooks.filter((b) => !processed.has(b.book_uuid));
    selectedUUIDs = new Set([...selectedUUIDs].filter((u) => !processed.has(u)));
    returning = false;

    if (errorCount > 0) {
      inputError = `${errorCount} book${errorCount > 1 ? 's' : ''} failed to check in — see the queue.`;
    } else if (processed.size > 0) {
      const parts = [];
      if (homeCount) parts.push(`${homeCount} returned home`);
      if (storeCount + attentionCount) {
        const n = storeCount + attentionCount;
        parts.push(`${n} awaiting a spot in the Inbox`);
      }
      inputSuccess =
        `${selected.length} book${selected.length > 1 ? 's' : ''} checked in` +
        (parts.length ? ` — ${parts.join(', ')}.` : '.');
    }

    focusInput();

    // Display setting: when the whole queue has been returned, jump to the
    // Inbox so the shelving work is in front of the user.
    if (queuedBooks.length === 0 && checkInAutoNavigate && processed.size > 0) {
      navigate('inbox');
    }
  }

  function focusInput() {
    if (inputEl) {
      inputEl.focus();
    }
  }

  onMount(async () => {
    await Promise.all([loadContainers(), loadSettings()]);
    // Use tick + setTimeout to ensure DOM is ready before focusing
    await tick();
    setTimeout(() => focusInput(), 50);
  });

  // Add Book modal (for books that are new to the database)
  let showAddBookModal = $state(false);
  let scanRequest = $state(null);

  function handleAddBookSaved() {
    // Modal auto-closes and resets; nothing else to refresh here
  }

  // App-wide barcode scans: the Check In page owns its scans (App.svelte's
  // router skips the prompt here). Known books queue for the batch return;
  // books new to the database open the Add Book modal (OpenLibrary lookup).
  async function onBarcodeScanned(e) {
    if (showAddBookModal) return; // the open modal handles the scan itself
    const cleaned = typeof e.detail === 'string' ? e.detail.replace(/\s-/g, '').replace(/[^0-9Xx]/g, '') : '';
    if (cleaned.length < 10) return;

    try {
      // Raw code first (covers ISBN-10-only records), then the 978 conversion.
      let knownBook = null;
      const r1 = await scanISBN(cleaned);
      if (r1.success && r1.data?.book_uuid) knownBook = r1.data;
      if (!knownBook) {
        const conv = validateISBN(cleaned);
        if (conv && conv !== cleaned) {
          const r2 = await scanISBN(conv);
          if (r2.success && r2.data?.book_uuid) knownBook = r2.data;
        }
      }

      if (knownBook) {
        queueBook(knownBook);
      } else {
        inputSuccess = '';
        scanRequest = { isbn: cleaned, n: Date.now() };
        showAddBookModal = true;
      }
    } catch (err) {
      console.error('[CheckIn] scan lookup failed:', err);
      inputError = 'Scan lookup failed. Please try again.';
      focusInput();
    }
  }

  onMount(() => {
    window.addEventListener('barcode-scanned', onBarcodeScanned);
    return () => window.removeEventListener('barcode-scanned', onBarcodeScanned);
  });
</script>

<div class="checkin-page">
  <div class="page-header page-header--check-in">
    <h2>Check In</h2>
  </div>

  <p class="description">
    Scan returning books to queue them, then check the whole batch into the Inbox.
    Shelving decisions (store, return-to-home, fit overrides) happen in the Inbox.
  </p>

  <!-- Search Input -->
  <div class="search-section search-section--check-in">
    <input
      bind:this={inputEl}
      type="text"
      bind:value={isbnInput}
      placeholder="Scan or enter ISBN-13..."
      class="isbn-input isbn-input--check-in"
      class:error={inputError}
      class:success={inputSuccess}
      onkeydown={(e) => { if (e.key === 'Enter') handleSearch(); }}
    />
    {#if inputError}
      <p class="input-feedback error">{inputError}</p>
    {/if}
    {#if inputSuccess}
      <p class="input-feedback success">{inputSuccess}</p>
    {/if}
  </div>

  <!-- Queued Books Table -->
  {#if queuedBooks.length === 0}
    <p class="empty-state empty-state--check-in">No books in the check-in queue. Scan an ISBN above to get started.</p>
  {:else}
    <!-- Toolbar: multi-select + selection count + batch return -->
    <div class="list-toolbar list-toolbar--check-in">
      <label class="multi-select-toggle">
        <input type="checkbox" checked={multiSelect} onchange={toggleMultiSelect} />
        Multi-select
      </label>
      {#if selectedUUIDs.size > 0}
        <span class="selection-count">{selectedUUIDs.size} selected</span>
      {/if}
      <span class="toolbar-spacer"></span>
      {#if multiSelect}
        <!-- Toolbar buttons are styled by their own self-contained modifier classes and
             deliberately omit the `btn` class to stay immune to the global .btn base -->
        <button class="btn-ghost select-all" onclick={selectAll}>Select All</button>
        <button class="btn-ghost select-all" onclick={deselectAll}>Deselect</button>
      {/if}
      <button
        class="btn-primary return-btn"
        onclick={handleReturnToInbox}
        disabled={returning || selectedUUIDs.size === 0}
      >
        {#if returning}
          <span class="spinner inline small"></span> Returning…
        {:else}
          Return {selectedUUIDs.size === 1 ? '1 Book' : `${selectedUUIDs.size} Books`} to Inbox
        {/if}
      </button>
    </div>

    <table class="checkin-table">
      <thead>
        <tr>
          <th class="col-checkbox" style="--visible: {multiSelect ? 1 : 0}">
            <span class="col-header-text">#</span>
          </th>
          <th class="col-cover col-cover--check-in">Cover</th>
          <th class="col-title col-title--check-in">Title</th>
          <th class="col-author">Author(s)</th>
          <th class="col-home">Home</th>
          <th class="col-remove"></th>
        </tr>
      </thead>
      <tbody>
        {#each queuedBooks as book (book.book_uuid)}
          <tr class="book-row" class:selected={selectedUUIDs.has(book.book_uuid)}>
            <td class="col-checkbox" style="--visible: {multiSelect ? 1 : 0}">
              <input
                type="checkbox"
                checked={selectedUUIDs.has(book.book_uuid)}
                onchange={() => toggleSelect(book.book_uuid)}
              />
            </td>
            <td class="col-cover col-cover--check-in">
              {#if book.cover_url}
                <img src={book.cover_url} alt={book.title} class="cover-thumb cover-thumb--check-in" />
              {:else}
                <div class="cover-placeholder cover-placeholder--check-in">No Cover</div>
              {/if}
            </td>
            <td class="col-title col-title--check-in">{book.title || 'Unknown title'}</td>
            <td class="col-author">{book.authors || '—'}</td>
            <td class="col-home">
              {#if resolveHomeLabel(book)}
                {resolveHomeLabel(book)}
              {:else}
                <span class="home-none">No location</span>
              {/if}
            </td>
            <td class="col-remove">
              <button class="remove-btn remove-btn--check-in" title="Remove from queue" onclick={() => removeFromQueue(book)}><MaskedIcon name="close" size="1em" /></button>
            </td>
          </tr>
        {/each}
      </tbody>
    </table>

    <!-- Summary footer -->
    <div class="checkin-footer">
      <span class="queue-count">{queuedBooks.length} book{queuedBooks.length !== 1 ? 's' : ''} in queue</span>
      <button class="btn-ghost footer-inbox" onclick={() => navigate('inbox')}>View in Inbox →</button>
    </div>
  {/if}

  <!-- Add Book Modal (scan of a new book) -->
  <BookModal
    mode="add"
    bind:open={showAddBookModal}
    {navigate}
    {scanRequest}
    onSaved={handleAddBookSaved}
  />
</div>


