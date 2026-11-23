<script>
  import './BookModal.css';
  import { onMount } from 'svelte';
  import { searchOpenLibrary, createBook, updateBook, deleteBook, deleteCover, uploadCover, scanISBN, toggleBookMissing, locateContainer, releaseHeldHighlights } from '../lib/api.js';
  import { addModalOpen } from '../lib/stores.js';
  import JsBarcode from 'jsbarcode';
  import { trapFocus } from '../lib/focus-trap.js';
  import FitSuggestionPanel from './FitSuggestionPanel.svelte';
  import { cleanBarcode, convertISBN10to13, isValidISBN10, isValidISBN13 } from '../lib/barcode-scanner.js';
  import { formatLocationInput, isValidLocationLabel } from '../lib/location-format.js';

  // Mode: 'add' | 'edit-book'
  let {
    mode = $bindable('add'),
    data = $bindable(null),
    open = $bindable(false),
    onSaved = () => {},
    onDelete = () => {},
    // Retained for call-site compatibility; scans no longer navigate from here
    // (known books show an in-modal alert instead — see processScanCode).
    navigate = () => {},
    // Page-initiated scan request: { isbn: '978...', n: nonce }
    scanRequest = $bindable(null),
  } = $props();

  // Form fields
  let isbnInput = $state('');
  let isbnRef = $state(null);

  // Barcode SVG ref for live preview
  let barcodeSvgRef = $state(null);

  // Live-update the EAN-13 barcode bars as user types.
  // The human-readable number is rendered separately in HTML below the SVG
  // (see barcodeNumber / formatBarcodeNumber) so it stays crisp instead of
  // being scaled down inside the barcode's viewBox.
  $effect(() => {
    if (!barcodeSvgRef) return;
    const cleaned = isbnInput.replace(/\D/g, '');

    if (cleaned.length === 13 && isValidISBN13(cleaned)) {
      try {
        JsBarcode(barcodeSvgRef, cleaned, {
          format: 'EAN13',
          width: 2,
          height: 50,
          displayValue: false,
          margin: 0,
          lineColor: '#000000'
        });
      } catch {
        // Invalid EAN-13 check digit — clear barcode
        barcodeSvgRef.innerHTML = '';
      }
    } else {
      // Not enough digits or invalid — clear barcode without calling JsBarcode
      barcodeSvgRef.innerHTML = '';
    }
  });

  // Format a valid 13-digit ISBN the way the human-readable number is
  // printed on an EAN-13 barcode: 1 digit, 6-digit left group, 6-digit
  // right group — e.g. 9780307887917 → "9 780307 887917".
  // Returns null for anything that isn't a valid ISBN-13, so the number
  // only appears alongside the bars.
  function formatBarcodeNumber(value) {
    const digits = String(value).replace(/\D/g, '');
    if (digits.length !== 13 || !isValidISBN13(digits)) return null;
    return `${digits.slice(0, 1)} ${digits.slice(1, 7)} ${digits.slice(7)}`;
  }

  // The ISBN-13 shown beneath the barcode preview (fixed-width font)
  const barcodeNumber = $derived(formatBarcodeNumber(isbnInput));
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

  // Fit-check (edit-book only): the "save with override" checkbox plus the 409
  // fit-failure modal flow ([Suggest] [Override] [Cancel] + suggestion chips).
  let forceFitOverride = $state(false);
  let fitFailure = $state(false);
  let fitReasons = $state([]);
  let fitSuggestions = $state([]);
  let showFitChips = $state(false);
  // The shared FitSuggestionPanel resolves (releasing the held suggestion
  // LEDs) when the flow ends: a suggestion is applied, override is chosen,
  // or the user cancels.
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

  // Handle location input with auto-formatting
  function handleLocationInput(event) {
    location = formatLocationInput(event.target.value);
  }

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

  // Handle cover image load success
  function handleCoverLoad() {
    coverLoaded = true;
    coverError = false;
  }

  // Handle cover image load error
  function handleCoverError() {
    if (!coverError && (coverUrl.includes('openlibrary.org') || coverUrl.startsWith('/covers/'))) {
      coverError = true;
    } else {
      const isbn = cleanBarcode(isbnInput);
      if (isbn.length === 13) {
        coverUrl = `https://covers.openlibrary.org/b/isbn/${isbn}-M.jpg`;
      } else {
        // Covers API wants an ISBN-13; ISBN-10-only books use uploads
        coverError = true;
      }
    }
  }

  // Delete cached cover image
  async function handleDeleteCover() {
    const isbn = cleanBarcode(isbnInput);
    if (!isbn || (isbn.length !== 13 && isbn.length !== 10)) return;

    deletingCover = true;
    try {
      const result = await deleteCover(isbn);
      if (result.success) {
        coverUrl = '';
        coverLoaded = false;
        coverError = true;
      } else {
        error = result.error || 'Failed to delete cover.';
      }
    } catch (err) {
      error = `Sorry, the delete failed: ${err.message}`;
    } finally {
      deletingCover = false;
    }
  }

  // Upload custom cover image
  async function handleUploadCover(event) {
    const file = event.target.files?.[0];
    if (!file || !isbnInput) return;

    uploadingCover = true;
    progressStage = 'uploading';
    progressPercent = 30;

    try {
      const result = await uploadCover(cleanBarcode(isbnInput), file);
      if (result.success && result.data?.cover_url) {
        coverUrl = result.data.cover_url;
        coverLoaded = true;
        coverError = false;
        progressPercent = 100;
        await new Promise(r => setTimeout(r, 300));
        progressStage = '';
      } else {
        error = result.error || 'Sorry, the cover failed to upload.';
        progressStage = '';
      }
    } catch (err) {
      error = `Upload failed: ${err.message}`;
      progressStage = '';
    } finally {
      uploadingCover = false;
      event.target.value = '';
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
  function fitSuggest() {
    showFitChips = true;
  }
  function fitOverride() {
    // Terminal: the user chose to override — release the held suggestion LEDs
    // synchronously (the panel unmounts in the same flush; idempotent on the
    // server). The dialog hides, the modal stays open for the re-save.
    fitResolved = true;
    releaseHeldHighlights().catch(() => {});
    forceFitOverride = true; // remember the choice for the re-save
    fitFailure = false;
    showFitChips = false;
    saveBookChanges(true);
  }
  function fitCancel() {
    // Deliberately NO release / NO fitResolved: a non-terminal close — the
    // light persists (backstop-bounded) so the user can go look at the
    // suggested containers on the Shelves canvas after closing.
    fitFailure = false;
    showFitChips = false;
    // Revert the form to the (unsaved) source of truth so the failed edit is undone.
    if (data) populateFromData(data);
  }
  function applyFitSuggestion(sug) {
    if (sug?.display_label) location = sug.display_label;
    // Terminal: the suggestion is applied — release the held LEDs
    // synchronously (same flush-race rationale as fitOverride).
    fitResolved = true;
    releaseHeldHighlights().catch(() => {});
    fitFailure = false;
    showFitChips = false;
    saveBookChanges(false);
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

  // File input ref for upload
  let fileInputRef = $state(null);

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
    'Edit Book Details'
  );

  // Save button text based on mode
  let saveButtonText = $derived(
    mode === 'add' ? 'Add to Library' : 'Save Changes'
  );

  // Skeleton text for awaiting state (add mode only)
  let skeletonText = $derived(
    invalidFormat ? 'Sorry, this doesn\'t look like a valid ISBN-13 code' :
    notFound ? 'Sorry, no result was found on OpenLibrary' :
    mode === 'add' && !searchDone ? 'Awaiting ISBN-13...' :
    coverError ? 'No cover available for this book' :
    'Cover image'
  );
</script>

{#if isVisible}
  <div class="modal-overlay modal-overlay--book-modal" onclick={closeModal}>
    <div class="modal" role="dialog" aria-label={modalTitle} tabindex="-1" bind:this={modalEl} onclick={(e) => e.stopPropagation()}>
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

        <!-- Fit-check failure dialog (edit-book only) — the shared
             FitSuggestionPanel renders the server reasons + the ranked chips
             (first 3 + "+N more") and drives the held "highlight available"
             LED lights for the revealed candidates. -->
        {#if mode === 'edit-book' && fitFailure}
          <div class="delete-confirm-overlay">
            <div class="delete-confirm-dialog fit-failure-dialog">
              <h3>&#9888; It doesn't look like this book will fit here</h3>
              <FitSuggestionPanel
                reasons={fitReasons}
                suggestions={fitSuggestions}
                activeLabel={location}
                busy={saving}
                bind:chipsVisible={showFitChips}
                bind:resolved={fitResolved}
                emptyText="Sorry, no container or shelf space found."
                onApplySuggestion={(sug) => applyFitSuggestion(sug)}
              />
              <p class="fit-prompt">What would you like to do?</p>
              <div class="delete-confirm-actions">
                <button class="btn-cancel btn-cancel--book-modal" onclick={fitCancel}>Cancel</button>
                <button class="btn-suggest" onclick={fitSuggest} disabled={fitSuggestions.length === 0}>
                  Suggest another container
                </button>
                <button class="btn-override" onclick={fitOverride}>Override</button>
              </div>
            </div>
          </div>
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
            <div class="cover-panel">
              <!-- Live EAN-13 barcode preview -->
              <div class="barcode-wrapper">
                <svg class="barcode-preview" bind:this={barcodeSvgRef}></svg>
                {#if barcodeNumber}
                  <span class="barcode-number">{barcodeNumber}</span>
                {/if}
              </div>

              <!-- Always-visible skeleton background -->
              <div class="cover-skeleton">
                <span class="skeleton-text" class:error={invalidFormat} class:warning={notFound} class:muted={coverError && !invalidFormat && !notFound}>
                  {skeletonText}
                </span>
              </div>

              <!-- Actual cover image (overlays skeleton) -->
              {#if coverUrl && !coverError}
                <img
                  src={coverUrl}
                  alt="Book cover"
                  class="cover-image"
                  class:loaded={coverLoaded}
                  onload={handleCoverLoad}
                  onerror={handleCoverError}
                />
              {/if}

              <!-- Progress overlay -->
              {#if progressStage && !coverLoaded}
                <div class="progress-overlay">
                  <span class="progress-label">
                    {#if progressStage === 'searching'}Searching...{:else if progressStage === 'downloading'}Downloading cover...{:else if progressStage === 'processing'}Processing variants...{:else if progressStage === 'uploading'}Uploading...{/if}
                  </span>
                  <div class="progress-bar progress-bar--book-modal">
                    <div class="progress-fill" style="--width: {progressPercent}%"></div>
                  </div>
                </div>
              {/if}

              <!-- Loading overlay during search -->
              {#if searching && progressStage === 'searching'}
                <div class="progress-overlay">
                  <span class="spinner spinner--book-modal"></span>
                  <span class="progress-label">Searching OpenLibrary...</span>
                </div>
              {/if}

              <!-- Upload Cover button — row 3 -->
              <button class="btn-action btn-upload" disabled={uploadingCover || saving || !isbnInput} onclick={() => fileInputRef?.click()}>
                <span class="btn-action-icon icon-upload-cover" aria-hidden="true"></span>
                {#if uploadingCover}<span class="spinner spinner--book-modal inline small"></span>{/if} Upload Cover
              </button>

              <!-- Delete Cover button — row 4 (only when cover exists) -->
              {#if coverUrl && !coverError}
                <button class="btn-action btn-delete" disabled={deletingCover || saving} onclick={handleDeleteCover}>
                  <span class="btn-action-icon icon-delete-cover" aria-hidden="true"></span>
                  {#if deletingCover}<span class="spinner spinner--book-modal inline small"></span>{/if} Delete Cover
                </button>
              {/if}

              <!-- File input (hidden) -->
              <input
                type="file"
                accept="image/*"
                bind:this={fileInputRef}
                class="hidden-file-input"
                onchange={handleUploadCover}
              />

              <!-- Spacer row — fills available space -->
              <div class="cover-spacer"></div>

              <!-- Missing toggle — drives the spine status indicator. Faded
                   green (check icon) when the book is present, solid orange
                   (question-mark icon) when marked missing. -->
              {#if mode === 'edit-book'}
                <button
                  class="btn-action btn-missing-toggle {isMissing ? 'missing' : ''}"
                  disabled={saving || deletingBook || togglingMissing}
                  onclick={toggleMissing}
                >
                  <span class="btn-action-icon {isMissing ? 'icon-missing' : 'icon-check'}" aria-hidden="true"></span>
                  {#if togglingMissing}<span class="spinner spinner--book-modal inline small"></span>{/if}
                  {#if isMissing}Missing from library{:else}Not missing{/if}
                </button>
              {/if}

              <!-- Delete Book button (edit-book only) -->
              {#if mode === 'edit-book'}
                <button class="btn-action btn-delete-book" disabled={saving || deletingBook} onclick={() => showDeleteConfirm = true}>
                  <span class="btn-action-icon icon-delete-book" aria-hidden="true"></span>
                  Delete this book
                </button>
              {/if}

              <!-- Locate Book button (edit-book only) — flashes the book's last
                   container's LED strip (same animation as the Books table's
                   Locate button). Disabled when the book has no known container. -->
              {#if mode === 'edit-book'}
                <button
                  class="btn-action btn-locate"
                  disabled={saving || deletingBook || locating || !data?.last_location}
                  title={data?.last_location ? "Light up this book's container" : 'No container on record'}
                  onclick={handleLocate}
                >
                  <svg class="locate-icon-inline" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                    <circle cx="11" cy="11" r="7"/>
                    <line x1="16.5" y1="16.5" x2="21" y2="21"/>
                  </svg>
                  {#if locating}<span class="spinner spinner--book-modal inline small"></span>{/if}
                  Locate Book
                </button>
              {/if}
            </div>

            <!-- Form Fields -->
            <form class="book-form" onsubmit={(e) => { e.preventDefault(); handleSave(); }}>
              <div class="form-group form-group--book-modal">
                <label for="modal-title">Title *</label>
                <input id="modal-title" type="text" bind:value={title} disabled={saving || searching} required />
              </div>

              <div class="form-group form-group--book-modal">
                <label for="modal-authors">Author(s)</label>
                <input id="modal-authors" type="text" bind:value={authors} disabled={saving || searching} placeholder="Comma-separated names" />
              </div>

              <div class="form-row">
                <div class="form-group form-group--book-modal third">
                  <label for="modal-release-year">Release Year</label>
                  <input id="modal-release-year" type="number" bind:value={releaseYear} disabled={saving || searching} min="0" placeholder="e.g. 2023" />
                </div>
                <div class="form-group form-group--book-modal third">
                  <label for="modal-edition">Edition</label>
                  <input id="modal-edition" type="text" bind:value={edition} disabled={saving || searching} />
                </div>
                <div class="form-group form-group--book-modal third">
                  <label for="modal-pages">Pages</label>
                  <input id="modal-pages" type="number" bind:value={pages} disabled={saving || searching} min="0" />
                </div>
              </div>

              <div class="form-group form-group--book-modal">
                <label for="modal-publisher">Publisher</label>
                <input id="modal-publisher" type="text" bind:value={publisher} disabled={saving || searching} />
              </div>

              <!-- Physical Dimensions -->
              <fieldset class="dimensions-fieldset">
                <legend>Physical Dimensions (in millimetres)</legend>
                <div class="form-row">
                  <div class="form-group form-group--book-modal third">
                    <label for="modal-spine-length">Height</label>
                    <input id="modal-spine-length" type="number" bind:value={spineLength} disabled={saving || searching} min="0" step="0.1" placeholder="mm" />
                    <span class="field-hint">Length at spine</span>
                  </div>
                  <div class="form-group form-group--book-modal third">
                    <label for="modal-spine-width">Width</label>
                    <input id="modal-spine-width" type="number" bind:value={spineWidth} disabled={saving || searching} min="0" step="0.1" placeholder="mm" />
                    <span class="field-hint">Book width at base</span>
                  </div>
                  <div class="form-group form-group--book-modal third">
                    <label for="modal-spine-depth">Thickness</label>
                    <input id="modal-spine-depth" type="number" bind:value={spineDepth} disabled={saving || searching} min="0" step="0.1" placeholder="mm" />
                    <span class="field-hint">Book's thickest cross-section</span>
                  </div>
                </div>
              </fieldset>

              <!-- Location field + fit-override toggle (edit-book mode only) -->
              {#if mode === 'edit-book'}
                <div class="form-row location-row">
                  <div class="form-group form-group--book-modal">
                    <label for="modal-location">Location</label>
                    <input
                      id="modal-location"
                      type="text"
                      value={location}
                      disabled={saving || searching}
                      maxlength="5"
                      placeholder="e.g. A-3, AB-42"
                      oninput={handleLocationInput}
                    />
                    <span class="field-hint">Shelf and container location (e.g. A-3)</span>
                  </div>
                  <label class="fit-override-toggle">
                    <input type="checkbox" bind:checked={forceFitOverride} disabled={saving || searching} />
                    <span>Save even if it doesn't fit</span>
                  </label>
                </div>
              {/if}

              {#if error}
                <div class="error-banner">
                  <span class="error-icon">&#9888;</span>
                  <span class="error-text">{error}</span>
                  {#if isbn10OverrideAvailable && !isbn10Override}
                    <button
                      type="button"
                      class="override-btn"
                      title="Save this book using its ISBN-10 (no ISBN-13 on record)"
                      onclick={handleIsbn10Override}
                    >
                      Override, add anyway
                    </button>
                  {/if}
                  {#if dupBook}
                    <button type="button" class="override-btn open-existing-btn" onclick={openExistingBook}>
                      Open existing book
                    </button>
                  {/if}
                </div>
              {:else if isbn10Override}
                <div class="override-banner">
                  <span>&#9888;</span> Saving with ISBN-10 only (no ISBN-13 on record).
                </div>
              {/if}

              <div class="form-actions form-actions--book-modal">
                <button type="submit" class="save-btn" disabled={saving || !isbnInput || !title.trim()}>
                  <span class="btn-action-icon icon-save" aria-hidden="true"></span>
                  {#if saving}
                    <span class="spinner spinner--book-modal inline"></span> Saving...
                  {:else}
                    {saveButtonText}
                  {/if}
                </button>
                <button type="button" class="cancel-btn" disabled={saving} onclick={closeModal}>
                  <span class="btn-action-icon icon-cancel" aria-hidden="true"></span>
                  Cancel
                </button>
              </div>
            </form>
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


