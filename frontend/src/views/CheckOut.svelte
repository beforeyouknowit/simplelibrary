<script>
  import './CheckOut.css';
  import MaskedIcon from '../components/icons/MaskedIcon.svelte';
  import { onMount, tick } from 'svelte';
  import { scanISBN, checkOutBook, listContainers, locateContainer } from '../lib/api.js';

  let isbnInput = $state('');
  let inputError = $state('');
  let inputSuccess = $state('');
  let queuedBooks = $state([]); // Books found and queued for checkout
  let containersMap = $state({}); // UUID -> display_label mapping
  let inputEl;

  // ISBN-13 validation (with Luhn check) and ISBN-10 to ISBN-13 conversion
  function validateISBN(input) {
    const cleaned = input.replace(/\s-/g, '').replace(/[^0-9Xx]/g, '');

    if (cleaned.length === 13) {
      // Validate ISBN-13 with Luhn check
      let sum = 0;
      for (let i = 0; i < 13; i++) {
        const digit = parseInt(cleaned[i], 10);
        if (isNaN(digit)) return null;
        sum += (i % 2 === 0 ? 1 : 3) * digit;
      }
      return sum % 10 === 0 ? cleaned : null;
    }

    if (cleaned.length === 10) {
      // Convert ISBN-10 to ISBN-13
      const isbn10 = cleaned;
      // Validate ISBN-10 first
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

      // Convert to ISBN-13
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

  function resolveLocation(book) {
    if (!book.last_location) return null;
    return containersMap[book.last_location] || null;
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

      // Check if it's a library book (has book_uuid) vs inbox entry
      if (!book.book_uuid) {
        inputError = 'This book is in the Inbox, not the library. Please save it to your library first.';
        isbnInput = '';
        focusInput();
        return;
      }

      // Check if already checked out
      if (!book.is_checked_in) {
        inputError = `"${book.title}" is already checked out.`;
        isbnInput = '';
        focusInput();
        return;
      }

      // Check if already in queue
      if (queuedBooks.find(b => b.book_uuid === book.book_uuid)) {
        inputError = `"${book.title}" is already in the checkout queue.`;
        isbnInput = '';
        focusInput();
        return;
      }

      // Add to queue
      queuedBooks = [...queuedBooks, book];
      inputSuccess = `"${book.title}" added to your checkout queue.`;
      isbnInput = '';
      focusInput();
    } catch (err) {
      inputError = 'Search failed. Please try again.';
      isbnInput = '';
      focusInput();
    }
  }

  async function handleCheckOut(book) {
    try {
      const result = await checkOutBook(book.book_uuid);
      if (result.success) {
        // Remove from queue
        queuedBooks = queuedBooks.filter(b => b.book_uuid !== book.book_uuid);
      } else {
        alert('Failed to check out: ' + (result.error || 'Unknown error'));
      }
    } catch (err) {
      alert('Failed to check out. Please try again.');
    }
  }

  function removeFromQueue(book) {
    queuedBooks = queuedBooks.filter(b => b.book_uuid !== book.book_uuid);
  }

  async function handleLocate(book) {
    if (!book.last_location) return;
    try {
      await locateContainer(book.last_location);
    } catch (e) {
      console.error('[CheckOut] failed to trigger locate:', e);
    }
  }

  function focusInput() {
    if (inputEl) {
      inputEl.focus();
    }
  }

  onMount(async () => {
    await loadContainers();
    // Use tick + setTimeout to ensure DOM is ready before focusing
    await tick();
    setTimeout(() => focusInput(), 50);
  });
</script>

<div class="checkout-page">
  <div class="page-header page-header--check-out">
    <h2>Check Out</h2>
  </div>

  <p class="description">Scan your book's ISBN barcode to queue books for checkout.</p>

  <!-- Search Input -->
  <div class="search-section search-section--check-out">
    <input
      bind:this={inputEl}
      type="text"
      bind:value={isbnInput}
      placeholder="Scan or enter ISBN-13..."
      class="isbn-input isbn-input--check-out"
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
    <p class="empty-state empty-state--check-out">No books in the checkout queue. Scan an ISBN above to get started.</p>
  {:else}
    <div class="checkout-list">
      {#each queuedBooks as book (book.book_uuid)}
        <div class="checkout-card">
          {#if book.cover_url}
            <img src={book.cover_url} alt={book.title} class="cover" />
          {:else}
            <div class="cover-placeholder cover-placeholder--check-out">No Cover</div>
          {/if}

          <div class="book-info">
            <h3>{book.title || 'Unknown Title'}</h3>
            <p class="authors authors--check-out">{book.authors || '—'}</p>
          </div>

          <div class="location-cell">
            {#if resolveLocation(book)}
              <span class="location-label location-label--check-out">{resolveLocation(book)}</span>
            {:else}
              <span class="location-unknown">
                <svg class="warning-icon" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M12 2L1 21h22L12 2zm-1 4h2v5.5H11V6zm0 7h2v2.5H11V13z"/></svg>
                Unknown
              </span>
            {/if}
          </div>

          <div class="actions-cell">
            <button class="btn btn-ghost locate-btn locate-btn--check-out" onclick={() => handleLocate(book)}>
              <svg class="locate-icon-inline locate-icon-inline--check-out" width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                <circle cx="11" cy="11" r="7"/>
                <line x1="16.5" y1="16.5" x2="21" y2="21"/>
              </svg>
              Locate Book
            </button>
            <button class="btn btn-checkout" onclick={() => handleCheckOut(book)}><MaskedIcon name="check" size="1em" /> Check Out</button>
            <button class="btn btn-ghost remove-btn remove-btn--check-out" onclick={() => removeFromQueue(book)}><MaskedIcon name="close" size="1em" /></button>
          </div>
        </div>
      {/each}
    </div>

    <!-- Summary footer -->
    <div class="checkout-footer">
      <span class="queue-count">{queuedBooks.length} book{queuedBooks.length !== 1 ? 's' : ''} in queue</span>
    </div>
  {/if}
</div>


