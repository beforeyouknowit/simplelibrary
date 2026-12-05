<script>
  import JsBarcode from 'jsbarcode';
  import { cleanBarcode, isValidISBN13 } from '../../lib/barcode-scanner.js';
  import { deleteCover, uploadCover } from '../../lib/api.js';

  let {
    coverUrl = $bindable(''),
    coverLoaded = $bindable(false),
    coverError = $bindable(false),
    progressStage = $bindable(''),
    progressPercent = $bindable(0),
    error = $bindable(''),
    uploadingCover = $bindable(false),
    deletingCover = $bindable(false),
    mode = 'add',
    searchDone = false,
    invalidFormat = false,
    notFound = false,
    searching = false,
    saving = false,
    isbnInput = '',
    children = () => {},
  } = $props();

  // File input ref for upload
  let fileInputRef = $state(null);

  // Barcode SVG ref for live preview
  let barcodeSvgRef = $state(null);

  // The ISBN with formatting stripped, and whether it is a fully valid
  // EAN-13 (the bound SVG below only exists while this holds, so Svelte's
  // own mount/unmount is the "cleared" state — no direct DOM writes).
  const barcodeDigits = $derived(isbnInput.replace(/\D/g, ''));
  const barcodeValid = $derived(barcodeDigits.length === 13 && isValidISBN13(barcodeDigits));

  // Live-update the EAN-13 barcode bars as user types. The human-readable
  // number is rendered separately in HTML below the SVG (see
  // barcodeNumber / formatBarcodeNumber) so it stays crisp instead of being
  // scaled down inside the barcode's viewBox.
  $effect(() => {
    if (!barcodeSvgRef || !barcodeValid) return;
    try {
      JsBarcode(barcodeSvgRef, barcodeDigits, {
        format: 'EAN13',
        width: 2,
        height: 50,
        displayValue: false,
        margin: 0,
        lineColor: '#000000'
      });
    } catch {
      // A valid ISBN-13 should always render; if this ever throws the bars
      // stay blank until the next keystroke re-draws them.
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

  // Skeleton text for awaiting state (add mode only)
  const skeletonText = $derived(
    invalidFormat ? "Sorry, this doesn't look like a valid ISBN-13 code" :
    notFound ? 'Sorry, no result was found on OpenLibrary' :
    mode === 'add' && !searchDone ? 'Awaiting ISBN-13...' :
    coverError ? 'No cover available for this book' :
    'Cover image'
  );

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
</script>

<div class="cover-panel">
  <!-- Live EAN-13 barcode preview -->
  <div class="barcode-wrapper">
    {#if barcodeValid}
      <svg class="barcode-preview" bind:this={barcodeSvgRef}></svg>
    {:else}
      <svg class="barcode-preview"></svg>
    {/if}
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

  <!-- Edit-mode action buttons (missing toggle / delete / locate) -->
  {@render children()}
</div>
