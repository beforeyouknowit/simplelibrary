<script>
  import './BookModal.css';
  import { onMount } from 'svelte';
  import { searchOpenLibrary, createBook, updateBook, deleteBook, scanISBN, toggleBookMissing, locateContainer, checkOutBook, checkInBook } from '../lib/api.js';
  import { addModalOpen } from '../lib/stores.js';
  import { trapFocus } from '../lib/focus-trap.js';
  import { cleanBarcode, convertISBN10to13, isValidISBN10, isValidISBN13 } from '../lib/barcode-scanner.js';
  import { isValidLocationLabel } from '../lib/location-format.js';
  import CoverPanel from './book-modal/CoverPanel.svelte';
  import BookActionButtons from './book-modal/BookActionButtons.svelte';
  import BookForm from './book-modal/BookForm.svelte';
  import FitFailureDialog from './book-modal/FitFailureDialog.svelte';

  // Mode: 'add' | 'edit-book'
  let {
    mode = $bindable('add'),
    data = $bindable(null),
    open = $bindable(false),
    onSaved = () => {},
    onDelete = () => {},
    // Page-initiated scan request: { isbn: '978...', n: nonce }
    scanRequest = $bindable(null),
  } = $props();

  // Form fields
  let isbnInput = $state('');
  let isbnRef = $state(null);

  let title = $state('');
  let authors = $state('');
  let edition = $state('');
  let publisher = $state('');
  let pages = $state('');
  let releaseYear = $state('');
  let coverUrl = $state('');

  // Physical dimensions (mm)
  let spineLength = $state('');
  let spineWidth = $state('');
  let spineDepth = $state('');

  // Location field (edit-book mode only)
  let location = $state('');

  // Timestamps for display (edit modes only)
  let createdAt = $state('');
  let updatedAt = $state('');

  // ISBN-10 detection: track whether we're in "ISBN-10 mode" requiring double Enter
  let isbn10Mode = $state(false);

  // ISBN-10 override: lets the user save a book whose ISBN-10 failed
  // validation or has no OpenLibrary result (older commercial books that
  // only carry a 10-digit ISBN).
  let isbn10Override = $state(false);
  let isbn10OverrideAvailable = $state(false);

  // Scan handling
  let scanning = $state(false);
  let appliedScanNonce = $state(0);

  // State flags
  let searching = $state(false);
  let searchDone = $state(false);
  let notFound = $state(false);
  let invalidFormat = $state(false);
  let coverLoaded = $state(false);
  let coverError = $state(false);
  let saving = $state(false);
  let error = $state('');
  let successMessage = $state('');

  // Set when a save/scan 409s because the ISBN is already used: the existing
  // book, so the error banner can offer to open it. (A 409 whose payload is a
  // fit suggestion is the separate fit-failure flow, never this.)
  let dupBook = $state(null);

  // Progress tracking for the cover panel
  let progressStage = $state('');
  let progressPercent = $state(0);

  // Upload/Delete state
  let uploadingCover = $state(false);
  let deletingCover = $state(false);

  // Delete confirmation state (edit-book only)
  let showDeleteConfirm = $state(false);
  let deletingBook = $state(false);

  // Missing toggle (edit-book only) — drives the spine status indicator.
  let isMissing = $state(false);
  let togglingMissing = $state(false);

  // Locate (edit-book only) — WLED flash of the book's last container.
  let locating = $state(false);

  // Dev-only circulation (edit-book) — a manual check-in/out pair so the
  // return, held-pulse and confirmation flows can be exercised without a
  // barcode scanner (rendered in dev builds only; see BookActionButtons).
  // `checkedIn` mirrors data.is_checked_in and is kept in sync by
  // populateFromData (the server is the source of truth).
  let checkedIn = $state(true);
  let circulating = $state(false);
  let circAction = $state(null); // 'in' | 'out' while a call is in flight
  let circStatus = $state('');
  let circStatusKind = $state(''); // 'ok' | 'err'

  // Fit-check (edit-book only): the "save with override" checkbox plus the 409
  // fit-failure modal flow ([Suggest] [Override] [Cancel] + suggestion chips).
  let forceFitOverride = $state(false);
  let fitFailure = $state(false);
  let fitReasons = $state([]);
  let fitSuggestions = $state([]);
  let showFitChips = $state(false);
  // The fit-failure flow resolves (releasing the held suggestion LEDs) when
  // it ends: a suggestion is applied, override is chosen, or the user cancels.
  let fitResolved = $state(false);

  // Populate form from data object (called by effect for edit modes)
  function populateFromData(d) {
    isbnInput = d.isbn13 || '';
    title = d.title || '';
    authors = d.authors || '';
    edition = d.edition || '';
    publisher = d.publisher || '';
    pages = d.pages?.toString() || '';
    releaseYear = d.release_year?.toString() || '';
    spineLength = d.spine_length?.toString() || '';
    spineWidth = d.spine_width?.toString() || '';
    spineDepth = d.spine_depth?.toString() || '';
    location = d.location || '';
    coverUrl = d.cover_url || '';
    createdAt = d.created_at || '';
    updatedAt = d.updated_at || '';
    error = '';
    notFound = false;
    invalidFormat = false;
    coverLoaded = !!d.cover_url;
    coverError = !d.cover_url;
    progressStage = '';
    progressPercent = 0;
    showDeleteConfirm = false;
    isbn10Mode = false;
    searchDone = true;
    isMissing = !!d.is_missing;
    checkedIn = !!d.is_checked_in;
    circulating = false;
    circAction = null;
    circStatus = '';
    circStatusKind = '';
    forceFitOverride = !!d.fit_override;
    fitFailure = false;
    fitReasons = [];
    fitSuggestions = [];
    showFitChips = false;
    fitResolved = false;
  }

  // Populate form when data changes (edit modes) — depends only on `data` and `mode`
  $effect(() => {
    if (mode !== 'add' && data) {
      populateFromData(data);
    }
  });

  // Reset form for add mode when modal opens — depends only on `open` and `mode`
  $effect(() => {
    if (mode === 'add' && open) {
      resetForm();
    }
  });

  // Publish whether an Add Book modal is open so the app-level scan router
  // (App.svelte) can skip its own prompt — an open Add modal owns the scan.
  $effect(() => {
    const active = mode === 'add' && open;
    addModalOpen.set(active);
    return () => addModalOpen.set(false);
  });

  // --- Barcode scan handling (add mode) ---
  // The app-wide scanner (App.svelte → lib/barcode-scanner.js) dispatches a
  // `barcode-scanned` window event. While this modal is open in add mode it
  // owns the scan: books already in the library show an "already stored"
  // alert (the user tries another ISBN); books new to the database populate
  // the form and run the OpenLibrary metadata + cover lookup.
  function handleBarcodeScanned(event) {
    if (mode !== 'add' || !open) return;
    // Registered before the page-level listeners (children mount first), so
    // stopping immediate propagation prevents the page from double-handling
    // the same scan.
    event.stopImmediatePropagation();
    const code = event.detail;
    if (typeof code === 'string' && code.length >= 10) {
      processScanCode(code);
    }
  }

  onMount(() => {
    window.addEventListener('barcode-scanned', handleBarcodeScanned);
    return () => window.removeEventListener('barcode-scanned', handleBarcodeScanned);
  });

  async function processScanCode(code) {
    if (scanning || searching) return;
    scanning = true;
    try {
      // Check the library: the raw code first (covers ISBN-10-only records),
      // then the standard 978 conversion for ISBN-10 codes.
      let knownBook = null;
      const r1 = await scanISBN(code);
      if (r1.success && r1.data?.book_uuid) knownBook = r1.data;
      if (!knownBook && /^\d{9}[\dX]$/.test(code)) {
        const conv = convertISBN10to13(code);
        if (conv) {
          const r2 = await scanISBN(conv);
          if (r2.success && r2.data?.book_uuid) knownBook = r2.data;
        }
      }
      if (knownBook) {
        // This copy is already in the library: alert in the modal (identifying
        // the book) and let the user try another ISBN — or open the existing
        // copy. The book's state is untouched; scans made *outside* this modal
        // get the app-level prompt.
        resetForm();
        searchDone = true;
        const label = knownBook.title ? `"${knownBook.title}"` : 'this book';
        error = `Sorry, ${label} is already stored in your library. Please try another ISBN.`;
        dupBook = knownBook;
      } else {
        applyScanIsbn(code);
      }
    } catch (err) {
      console.error('Scan handling failed: ', err);
      applyScanIsbn(code); // fall back to manual entry
    } finally {
      scanning = false;
    }
  }

  // Populate the form from a scanned code and run the appropriate lookup
  function applyScanIsbn(code) {
    resetForm();
    open = true;
    const cleaned = cleanBarcode(code);
    isbnInput = cleaned;
    if (/^\d{13}$/.test(cleaned)) {
      performSearch(cleaned);
    } else if (/^\d{9}[\dX]$/.test(cleaned)) {
      if (isValidISBN10(cleaned)) {
        performSearchWithISBN10(cleaned);
      } else {
        searchDone = true;
        error = 'Invalid ISBN-10, please check your barcode digits.';
        isbn10OverrideAvailable = true;
      }
    } else {
      searchDone = true;
      invalidFormat = true;
      error = `Sorry, "${cleaned}" is not a valid ISBN-10 or ISBN-13.`;
    }
  }

  // Page-initiated scan requests: the scan arrived while the modal was closed,
  // so the page opens it carrying the scanned code. processScanCode makes the
  // same known-vs-new decision as the window-listener path.
  $effect(() => {
    const req = scanRequest;
    if (mode === 'add' && open && req && req.n !== appliedScanNonce) {
      appliedScanNonce = req.n;
      processScanCode(req.isbn);
    }
  });

  // (ISBN-10 / ISBN-13 check-digit validators now come from lib/barcode-scanner.js)

  // Location format: shared helpers (lib/location-format.js) — the same
  // grammar as the LocationSuggestionModal's location field.

  // Validate location format
  function isValidLocation(val) {
    return isValidLocationLabel(val);
  }

  // Handle ISBN input — detect format and trigger search accordingly
  function handleIsbnInput(event) {
    // A trailing X (ISBN-10 check digit) is preserved; any other X is dropped
    isbnInput = cleanBarcode(event.target.value);

    // Reset ISBN-10 mode and any pending override on new input
    isbn10Mode = false;
    isbn10Override = false;
    isbn10OverrideAvailable = false;

    // Auto-search when we have a valid ISBN-13 (only if not already searching)
    if (isbnInput.length === 13 && isValidISBN13(isbnInput) && !searching) {
      performSearch(isbnInput);
    } else if (isbnInput.length === 10) {
      // Enter ISBN-10 mode — require double Enter to confirm
      isbn10Mode = true;
    }
  }

  // Handle Enter key in ISBN field
  function handleIsbnKeydown(event) {
    if (event.key === 'Enter') {
      const cleaned = cleanBarcode(isbnInput);

      if (isbn10Mode && cleaned.length === 10) {
        // Double Enter for ISBN-10: first Enter sets mode, second triggers search
        event.preventDefault();
        if (isValidISBN10(cleaned)) {
          performSearchWithISBN10(cleaned);
        } else {
          searchDone = true;
          error = 'Sorry, this is an invalid ISBN-10, please check your barcode digits.';
          // The user may still know this is a real commercial book — let them
          // save it with the ISBN-10 as-is.
          isbn10OverrideAvailable = true;
        }
        isbn10Mode = false; // Reset mode after attempt
      } else if (cleaned.length === 13 && !searching) {
        // Only trigger search if not already in progress (auto-search from handleIsbnInput may have started it)
        event.preventDefault();
        if (isValidISBN13(cleaned)) {
          performSearch(cleaned);
        } else {
          error = 'Sorry, this is an invalid ISBN-13, please check your barcode digits.';
        }
      }
    }
  }

  // "Override, add anyway" — permit saving with the (failed) ISBN-10
  function handleIsbn10Override() {
    isbn10Override = true;
    isbn10OverrideAvailable = false;
    error = '';
  }

  // Search OpenLibrary with ISBN-10, only proceed if ISBN-13 is found
  async function performSearchWithISBN10(isbn10) {
    searching = true;
    searchDone = false;
    notFound = false;
    invalidFormat = false;
    coverLoaded = false;
    coverError = false;
    error = '';
    progressStage = 'searching';
    progressPercent = 20;

    try {
      const url = `https://openlibrary.org/search.json?isbn=${isbn10}&limit=1`;
      const headers = new Headers({
        'User-Agent': 'SimpleLibrary/0.1 (https://github.com/beforeyouknowit/simple-library)'
      });

      const response = await fetch(url, { headers });
      const result = await response.json();

      if (result.num_found > 0 && result.docs.length > 0) {
        const doc = result.docs[0];

        // Check if OpenLibrary returned an ISBN-13
        const isbnFields = doc.isbn || [];
        const isbn13Match = isbnFields.find(isbn => /^\d{13}$/.test(String(isbn)));

        if (isbn13Match) {
          // Found ISBN-13 equivalent — proceed with it
          isbnInput = String(isbn13Match);
          isbn10Mode = false;

          // Populate metadata from the search result
          title = doc.title || '';
          authors = (doc.author_name || []).join(', ');

          if (doc.publisher_name) {
            publisher = doc.publisher_name[0] || '';
          }

          // Get cover URL from OpenLibrary covers API using the ISBN-13
          const isbn13 = String(isbn13Match);
          progressStage = 'downloading';
          progressPercent = 60;

          if (doc.cover_i) {
            coverUrl = `https://covers.openlibrary.org/b/id/${doc.cover_i}-M.jpg`;
          } else {
            coverUrl = `https://covers.openlibrary.org/b/isbn/${isbn13}-M.jpg`;
          }

          coverLoaded = true;
          progressStage = 'processing';
          progressPercent = 90;

          await new Promise(r => setTimeout(r, 300));
          progressPercent = 100;
          await new Promise(r => setTimeout(r, 200));
          progressStage = '';

          searchDone = true;
        } else {
          // No ISBN-13 found — keep the ISBN-10 visible so the user can
          // override and save the book with it (older commercial books).
          coverUrl = '';
          coverLoaded = false;
          coverError = true;
          searchDone = true;
          error = 'Sorry, no OpenLibrary ISBN-13 result was found for this ISBN-10.';
          isbn10OverrideAvailable = true;
          progressStage = '';
        }
      } else {
        // No result at all — keep the ISBN-10 and offer the override
        coverUrl = '';
        coverLoaded = false;
        searchDone = true;
        error = 'Sorry, no OpenLibrary result was found for this ISBN-10.';
        isbn10OverrideAvailable = true;
        progressStage = '';
      }
    } catch (err) {
      // Network error — keep the ISBN-10 so the user can retry or override
      searchDone = true;
      error = `OpenLibrary search failed: ${err.message}`;
      isbn10OverrideAvailable = true;
      progressStage = '';
    } finally {
      searching = false;
    }
  }

  // Perform OpenLibrary search and populate form
  async function performSearch(raw) {
    const cleaned = raw.replace(/\D/g, '');

    // Filter: reject anything that isn't exactly 13 digits before hitting the API
    if (cleaned.length !== 13) {
      isbnInput = raw;
      searchDone = true;
      invalidFormat = true;
      progressStage = '';
      return;
    }

    // Validate check digit before making the network request
    if (!isValidISBN13(cleaned)) {
      isbnInput = raw;
      searchDone = true;
      invalidFormat = true;
      progressStage = '';
      return;
    }

    searching = true;
    searchDone = false;
    notFound = false;
    invalidFormat = false;
    coverLoaded = false;
    coverError = false;
    error = '';
    progressStage = 'searching';
    progressPercent = 20;

    try {
      const result = await searchOpenLibrary(cleaned);

      if (result.success && result.data) {
        const d = result.data;
        isbnInput = cleaned; // Preserve ISBN in the field
        title = d.title || '';
        authors = d.authors || '';
        edition = d.edition || '';
        publisher = d.publisher || '';
        pages = d.pages?.toString() || '';
        releaseYear = d.release_year?.toString() || '';

        if (d.cover_url) {
          coverUrl = d.cover_url;
          progressStage = 'downloading';
          progressPercent = 60;

          // Mark as loaded immediately to avoid cached-image race condition
          coverLoaded = true;

          progressStage = 'processing';
          progressPercent = 90;

          // Small delay so the user sees the processing stage
          await new Promise(r => setTimeout(r, 300));
          progressPercent = 100;
          await new Promise(r => setTimeout(r, 200));
          progressStage = '';
        } else {
          coverError = true;
          progressStage = '';
        }

        searchDone = true;
      } else {
        isbnInput = cleaned;
        searchDone = true;
        notFound = true;
        progressStage = '';
      }
    } catch (err) {
      error = `Sorry, the OpenLibrary search failed: ${err.message}`;
      isbnInput = cleaned;
      searchDone = true;
      progressStage = '';
    } finally {
      searching = false;
    }
  }

  // Build form payload (shared by all save functions)
  function buildPayload() {
    const payload = {
      // cleanBarcode preserves a trailing ISBN-10 check-digit X
      isbn13: cleanBarcode(isbnInput),
      title: title.trim(),
      authors: authors.trim() || undefined,
      edition: edition.trim() || undefined,
      publisher: publisher.trim() || undefined,
      pages: pages ? parseInt(pages, 10) : undefined,
      release_year: releaseYear ? parseInt(releaseYear, 10) : undefined,
      cover_url: coverUrl || undefined,
      spine_length: spineLength ? parseFloat(spineLength) : undefined,
      spine_width: spineWidth ? parseFloat(spineWidth) : undefined,
      spine_depth: spineDepth ? parseFloat(spineDepth) : undefined,
    };

    // Include location for edit-book mode (backend resolves label to UUID)
    if (mode === 'edit-book' && location.trim()) {
      payload.location = location.trim();
    }

    return payload;
  }

  // Validate form (shared by all save functions)
  function validateForm() {
    const cleaned = cleanBarcode(isbnInput);
    const is13 = cleaned.length === 13 && isValidISBN13(cleaned);
    const is10Override = cleaned.length === 10 && isbn10Override;
    if (!is13 && !is10Override) {
      error = isbn10OverrideAvailable
        ? 'Sorry, a valid ISBN-13 is required (or select "Override, add anyway" for this ISBN-10).'
        : 'Sorry, a valid ISBN-13 is required.';
      return false;
    }
    if (!title.trim()) {
      error = 'Sorry, a book title is required.';
      return false;
    }
    // Validate location format for edit-book mode
    if (mode === 'edit-book' && location.trim() && !isValidLocation(location.trim())) {
      error = 'Sorry, this is an invalid location format. Please format your entry like A-3 or AB-42.';
      return false;
    }
    return true;
  }

  // --- Add mode: save directly to the library ---
  // The book lands in the library (checked in, no location yet), so it
  // surfaces in the Inbox for placement.
  async function saveToLibrary() {
    if (!validateForm()) return;

    saving = true;
    error = '';

    try {
      const controller = new AbortController();
      const timeoutId = setTimeout(() => controller.abort(), 15000);

      const result = await createBook(buildPayload(), controller.signal);
      clearTimeout(timeoutId);

      if (result.success) {
        successMessage = `"${title}" successfully added to your library!`;
        setTimeout(() => {
          resetForm();
          onSaved();
          closeModal();
        }, 1000);
      } else if (result.status === 409 && result.data?.book_uuid) {
        // The ISBN is already in the library — offer to open the existing copy.
        error = result.error || 'It looks like this book is already in your library.';
        dupBook = result.data;
      } else {
        error = result.error || 'Sorry, book failed to add to the library.';
        dupBook = null;
      }
    } catch (err) {
      error = `Sorry, there was a network error: ${err.message}`;
    } finally {
      saving = false;
    }
  }

  // --- Edit book mode: update library book ---
  async function saveBookChanges(forceFit = false) {
    if (!validateForm()) return;

    saving = true;
    error = '';

    try {
      const payload = buildPayload();
      // Preserve status fields from original book
      payload.book_uuid = data.book_uuid;
      payload.is_checked_in = data.is_checked_in;
      payload.is_missing = isMissing;
      // The awaiting-shelving flag too: the backend's update overwrites the
      // whole record, so omitting it would silently resolve the book out of
      // the Inbox on any metadata save.
      payload.needs_placement = data.needs_placement;
      // Only preserve last_location if the user didn't edit the location field
      // (buildPayload includes `location` label when edited; backend resolves it to UUID)
      if (!location.trim()) {
        payload.last_location = data.last_location;
      }

      // The fit-check runs server-side. When the book doesn't fit, the request is
      // allowed (and the override flag persisted) if the user checked the override
      // box or chose "Override" from the fit-failure modal.
      const doOverride = forceFit || forceFitOverride;
      const result = await updateBook(payload, doOverride);

      if (result.success) {
        data = result.data; // Update parent's data via bindable
        isMissing = !!data.is_missing;
        forceFitOverride = !!data.fit_override;
        onSaved();
        closeModal();
      } else if (result.status === 409) {
        if (Array.isArray(result.data?.suggestions)) {
          // Fit-check blocked the save — the fit-failure modal (ranked suggestions).
          dupBook = null;
          openFitFailure(result);
        } else if (result.data?.book_uuid) {
          // The new ISBN collides with another book — block the save + offer to open it.
          error = result.error || 'Sorry, another book already uses this ISBN in your library.';
          dupBook = result.data;
        } else {
          error = result.error || 'Sorry, changes failed to save.';
          dupBook = null;
        }
      } else {
        error = result.error || 'Sorry, changes failed to save.';
        dupBook = null;
      }
    } catch (err) {
      error = `Sorry, there was a network error: ${err.message}`;
    } finally {      saving = false;
    }
  }

  // --- Edit book mode: missing toggle (drives the spine status indicator) ---
  async function toggleMissing() {
    if (!data?.book_uuid || togglingMissing) return;
    const next = !isMissing;
    togglingMissing = true;
    try {
      const result = await toggleBookMissing(data.book_uuid, next);
      if (result?.success) {
        isMissing = next;
        data.is_missing = next;
      } else {
        error = result?.error || 'Sorry, the missing status failed to update.';
      }
    } catch (err) {
      error = `Failed to update missing status: ${err.message}`;
    } finally {
      togglingMissing = false;
    }
  }

  // --- Dev-only circulation (edit-book) — manual check-in / check-out so the
  // return, held-pulse and confirmation flows can be exercised without a
  // barcode scanner. Mutates the book in place (data is the parent's object,
  // so the table row picks the change up) and reports the outcome on the
  // button pair's status line. ---
  async function handleCirculate(action) {
    if (!data?.book_uuid || circulating) return;
    circulating = true;
    circAction = action;
    circStatus = '';
    circStatusKind = '';
    try {
      const result = action === 'out'
        ? await checkOutBook(data.book_uuid)
        : await checkInBook(data.book_uuid, data.last_location || '');
      if (result?.success && result.data) {
        data.is_checked_in = !!result.data.is_checked_in;
        if (result.data.needs_placement !== undefined) {
          data.needs_placement = result.data.needs_placement;
        }
        checkedIn = data.is_checked_in;
        circStatusKind = 'ok';
        circStatus = action === 'out'
          ? 'Checked out — the book is on loan. Committed — no need to Save.'
          : 'Checked in — it is in the Inbox as "needs shelving". Committed — no need to Save.';
      } else if (result?.status === 409) {
        circStatusKind = 'err';
        circStatus = 'Sorry, the book no longer fits its container (it may have been resized).';
      } else {
        circStatusKind = 'err';
        circStatus = result?.error || 'Sorry, that did not work.';
      }
    } catch (err) {
      circStatusKind = 'err';
      circStatus = err?.message || 'Sorry, that did not work.';
    } finally {
      circulating = false;
      circAction = null;
    }
  }

  // --- Edit book mode: locate — flash the book's last container's LED strip
  // (the same WLED animation as the Books table's Locate button) ---
  async function handleLocate() {
    if (!data?.last_location || locating) return;
    locating = true;
    try {
      await locateContainer(data.last_location);
    } catch (err) {
      console.error('[BookModal] failed to trigger locate:', err);
    } finally {
      locating = false;
    }
  }

  // --- Fit-check failure (HTTP 409) modal ---
  function openFitFailure(result) {
    fitReasons = result?.data?.reasons || [];
    fitSuggestions = (result?.data?.suggestions || []).filter(s => s && s.fits);
    fitFailure = true;
    showFitChips = false;
    fitResolved = false;
    error = '';
  }

  // --- Edit book mode: delete book ---
  async function confirmDeleteBook() {
    if (!data?.book_uuid) return;

    deletingBook = true;
    try {
      const result = await deleteBook(data.book_uuid);
      if (result.success) {
        onDelete();
        closeModal();
      } else {
        error = result.error || 'Sorry, book failed to delete.';
        showDeleteConfirm = false;
      }
    } catch (err) {
      error = `Delete failed: ${err.message}`;
      showDeleteConfirm = false;
    } finally {
      deletingBook = false;
    }
  }

  // Determine which save function to call based on mode
  function handleSave() {
    if (mode === 'add') {
      saveToLibrary();
    } else if (mode === 'edit-book') {
      saveBookChanges();
    }
  }

  // [Open existing book]: switch this modal to edit mode for the duplicate.
  // Both `mode` and `data` are bindable; the populate-from-data effect re-reads
  // the form from the existing book so the user can review / edit it.
  function openExistingBook() {
    if (!dupBook) return;
    mode = 'edit-book';
    data = dupBook;
    dupBook = null;
    error = '';
  }

  // Reset the form to initial state
  function resetForm() {
    isbnInput = '';
    isbn10Mode = false;
    isbn10Override = false;
    isbn10OverrideAvailable = false;
    searching = false;
    searchDone = false;
    notFound = false;
    invalidFormat = false;
    coverLoaded = false;
    coverError = false;
    progressStage = '';
    progressPercent = 0;
    title = '';
    authors = '';
    edition = '';
    publisher = '';
    pages = '';
    releaseYear = '';
    spineLength = '';
    spineWidth = '';
    spineDepth = '';
    location = '';
    coverUrl = '';
    error = '';
    successMessage = '';
    dupBook = null;
    saving = false;
    createdAt = '';
    updatedAt = '';
  }

  // Close the modal and reset
  function closeModal() {
    if (!saving && !deletingBook) {
      // Deliberately no held-light release here: Escape / overlay while the
      // fit-failure flow is mid-flight is a non-terminal close — the light
      // persists (server backstop bounds it) so the user can go look at the
      // suggested containers on the Shelves canvas.
      if (mode === 'add') {
        open = false;
      } else {
        // For edit modes, signal parent to close by nulling data
        data = null;
      }
      resetForm();
    }
  }

  // Auto-focus ISBN input when modal opens (add mode)
  $effect(() => {
    if (mode === 'add' && open && isbnRef) {
      isbnRef.focus();
    }
  });

  // Handle Escape key to close modal
  function handleKeydown(event) {
    if (event.key === 'Escape' && !saving && !deletingBook) {
      closeModal();
    }
  }

  $effect(() => {
    const isOpen = mode === 'add' ? open : !!data;
    if (isOpen) {
      document.addEventListener('keydown', handleKeydown);
      return () => document.removeEventListener('keydown', handleKeydown);
    }
  });

  // Format timestamp for display
  function formatTimestamp(ts) {
    if (!ts) return '';
    try {
      const d = new Date(ts);
      if (isNaN(d.getTime())) return ts;
      return d.toLocaleString();
    } catch {
      return ts;
    }
  }

  // Modal visibility: open for add mode, data non-null for edit modes
  let isVisible = $derived(mode === 'add' ? open : !!data);

  // Trap keyboard focus while the modal is open (Tab / Shift+Tab cycle within,
  // including the ✕ close button; focus returns to the trigger on close).
  let modalEl = $state(null);
  $effect(() => {
    const el = modalEl;
    if (isVisible && el) return trapFocus(el);
  });

  // Modal title based on mode
  let modalTitle = $derived(
    mode === 'add' ? 'Add New Book' :
    'Book Details'
  );

</script>

{#if isVisible}
  <div class="modal-overlay modal-overlay--book-modal" role="presentation" onclick={closeModal}>
    <div class="modal" role="dialog" aria-label={modalTitle} tabindex="-1" bind:this={modalEl} onclick={(e) => e.stopPropagation()} onkeydown={(e) => { if (e.key === 'Escape') closeModal(); }}>
      <div class="modal-header modal-header--book-modal">
        <h2>{modalTitle}</h2>
        <button class="close-btn close-btn--book-modal" onclick={closeModal}>&times;</button>
      </div>

      <div class="modal-body">
        <!-- Delete Confirmation Dialog (edit-book only) -->
        {#if mode === 'edit-book' && showDeleteConfirm}
          <div class="delete-confirm-overlay">
            <div class="delete-confirm-dialog">
              <h3>Delete this book?</h3>
              <p>This will permanently remove "<strong>{title}</strong>" from your library and any cached cover images. This action cannot be undone.</p>
              <div class="delete-confirm-actions">
                <button class="btn-cancel btn-cancel--book-modal" disabled={deletingBook} onclick={() => showDeleteConfirm = false}>Cancel</button>
                <button class="btn-delete-confirm" disabled={deletingBook} onclick={confirmDeleteBook}>
                  {#if deletingBook}<span class="spinner spinner--book-modal inline small"></span>{/if} Delete
                </button>
              </div>
            </div>
          </div>
        {/if}

        <!-- Fit-check failure dialog (edit-book only) — the dialog renders the
             server's reasons + the ranked suggestion chips (first 3 + "+N more")
             and drives the held "highlight available" LED lights for the
             revealed candidates. -->
        {#if mode === 'edit-book' && fitFailure}
          <FitFailureDialog
            bind:fitFailure bind:fitReasons bind:fitSuggestions
            bind:showFitChips bind:fitResolved bind:forceFitOverride bind:location
            {saving}
            onResave={saveBookChanges}
            onRevert={() => { if (data) populateFromData(data); }}
          />
        {/if}

        <!-- Success message (add mode only) -->
        {#if mode === 'add' && successMessage}
          <div class="success-banner">
            <span>&#10003;</span> {successMessage}
          </div>
        {:else}
          <!-- ISBN-13 Search Field -->
          <div class="isbn-section">
            <label for="modal-isbn-input">ISBN-13 *</label>
            <input
              id="modal-isbn-input"
              bind:this={isbnRef}
              type="text"
              inputmode="numeric"
              pattern="[0-9]*"
              maxlength="13"
              placeholder={mode === 'add' ? 'Please scan or enter an ISBN-13, then press Enter' : 'Please scan or enter a different ISBN-13'}
              oninput={handleIsbnInput}
              onkeydown={handleIsbnKeydown}
              value={isbnInput}
              disabled={searching || saving}
            />
            {#if isbn10Mode}
              <div class="isbn10-hint">A valid ISBN-10 was detected. Press Enter again to search.</div>
            {:else if searching && progressStage === 'searching'}
              <div class="progress-indicator">
                <span class="spinner spinner--book-modal"></span> Searching OpenLibrary...
              </div>
            {/if}
          </div>

          <!-- Cover Preview + Form -->
          <div class="form-layout">
            <!-- Cover Panel with Skeleton + Progress (square) -->
            <CoverPanel
              bind:coverUrl bind:coverLoaded bind:coverError
              bind:progressStage bind:progressPercent
              bind:error bind:uploadingCover bind:deletingCover
              {mode} {searchDone} {invalidFormat} {notFound} {searching} {saving} {isbnInput}
            >
              <BookActionButtons
                {mode} {data} {isMissing} {togglingMissing} {locating} {saving} {deletingBook}
                {checkedIn} {circulating} {circAction} {circStatus} {circStatusKind}
                onToggleMissing={toggleMissing}
                onOpenDelete={() => (showDeleteConfirm = true)}
                onLocate={handleLocate}
                onCheckIn={() => handleCirculate('in')}
                onCheckOut={() => handleCirculate('out')}
              />
            </CoverPanel>

            <!-- Form Fields -->
            <BookForm
              bind:title bind:authors bind:edition bind:publisher
              bind:pages bind:releaseYear bind:spineLength bind:spineWidth
              bind:spineDepth bind:location bind:forceFitOverride
              {mode} {saving} {searching} {error} {isbnInput}
              {isbn10Override} {isbn10OverrideAvailable} {dupBook}
              onSubmit={handleSave}
              onIsbn10Override={handleIsbn10Override}
              onOpenExisting={openExistingBook}
              onClose={closeModal}
            />
          </div>

          <!-- Timestamps (edit modes only) -->
          {#if mode !== 'add'}
            <div class="timestamps">
              {#if createdAt}
                <span>Created: {formatTimestamp(createdAt)}</span>
              {/if}
              {#if mode === 'edit-book' && updatedAt}
                <span>Updated: {formatTimestamp(updatedAt)}</span>
              {/if}
            </div>
          {/if}
        {/if}
      </div>
    </div>
  </div>
{/if}


