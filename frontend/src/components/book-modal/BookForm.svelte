<script>
  import { formatLocationInput } from '../../lib/location-format.js';

  let {
    title = $bindable(''),
    authors = $bindable(''),
    edition = $bindable(''),
    publisher = $bindable(''),
    pages = $bindable(''),
    releaseYear = $bindable(''),
    spineLength = $bindable(''),
    spineWidth = $bindable(''),
    spineDepth = $bindable(''),
    location = $bindable(''),
    forceFitOverride = $bindable(false),
    mode = 'add',
    saving = false,
    searching = false,
    error = '',
    isbnInput = '',
    isbn10Override = false,
    isbn10OverrideAvailable = false,
    dupBook = null,
    onSubmit = () => {},
    onIsbn10Override = () => {},
    onOpenExisting = () => {},
    onClose = () => {},
  } = $props();

  // Save button text based on mode
  const saveButtonText = $derived(mode === 'add' ? 'Add to Library' : 'Save Changes');

  // Handle location input with auto-formatting
  function handleLocationInput(event) {
    location = formatLocationInput(event.target.value);
  }
</script>

<form class="book-form" onsubmit={(e) => { e.preventDefault(); onSubmit(); }}>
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
          onclick={onIsbn10Override}
        >
          Override, add anyway
        </button>
      {/if}
      {#if dupBook}
        <button type="button" class="override-btn open-existing-btn" onclick={onOpenExisting}>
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
    <button type="button" class="cancel-btn" disabled={saving} onclick={onClose}>
      <span class="btn-action-icon icon-cancel" aria-hidden="true"></span>
      Cancel
    </button>
  </div>
</form>
