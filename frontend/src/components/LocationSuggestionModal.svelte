<script>
  import './LocationSuggestionModal.css';
  import MaskedIcon from './icons/MaskedIcon.svelte';
  import { suggestLocation, updateBook, releaseHeldHighlights } from '../lib/api.js';
  import { formatLocationInput, isValidLocationLabel } from '../lib/location-format.js';
  import FitSuggestionPanel from './FitSuggestionPanel.svelte';

  // Shared "Store This Book" placement flow. Used by the Inbox (books with no
  // location) — and later by the Inbox "Store On Shelf" column — to place a
  // book into a container: ranked fit suggestions (first + second, with tight
  // flags), an editable location field, and a fit-check override toggle for the
  // rare oversized book. On a fit-block (409) the modal re-arms with the
  // server's reasons + suggestions and requires an explicit choice.
  let { book = null, open = $bindable(false), onSaved = () => {} } = $props();

  let location = $state('');
  let fitOverride = $state(false);
  let suggestions = $state([]);
  let blocked = $state(false); // a 409 fit-block is being shown
  let fitReasons = $state([]);
  let error = $state('');
  let fetching = $state(false);
  let saving = $state(false);
  // Shared panel bindings: chips are visible as soon as they load (this flow
  // lists them directly). `panelResolved` flips only on a TERMINAL resolution
  // (store confirmed) → the panel releases the held LEDs. Cancel deliberately
  // leaves it false: the light persists (server backstop bounds it) so the
  // user can go to the Shelves page and see the glow after closing.
  let panelChipsVisible = $state(true);
  let panelResolved = $state(false);

  let busy = $derived(fetching || saving);

  // Reset the modal to the book's current state whenever it opens.
  $effect(() => {
    if (open && book) {
      location = formatLocationInput(book.location || '');
      fitOverride = !!book.fit_override;
      blocked = false;
      fitReasons = [];
      error = '';
      suggestions = [];
      panelChipsVisible = true;
      panelResolved = false;
      void loadSuggestions();
    }
  });

  async function loadSuggestions() {
    if (!book) return;
    // Dimension-less books are fetched too: the backend skips the fit-check
    // for unknown axes, so such a book fits EVERY container — and the
    // suggest-location endpoint lifts its 8-item cap for them, so the full
    // list is listed in full.
    fetching = true;
    const res = await suggestLocation(book.spine_length, book.spine_width, book.spine_depth, {
      bookUUID: book.book_uuid,
      lastLocation: book.last_location,
    });
    fetching = false;
    if (res.success && res.data) {
      // Newer backends return the FitSuggestionResponse wrapper
      // (data.suggestions); earlier builds returned the bare suggestions
      // array. Accept both so the chips render against either.
      const list = Array.isArray(res.data) ? res.data : (res.data.suggestions || []);
      // Fully-dimensioned books keep the 6-item cap (the chip row shows 2 +
      // "+N more"); dimension-less books get the complete list.
      const capped = book.spine_length > 0 && book.spine_width > 0 && book.spine_depth > 0;
      suggestions = list.filter((s) => s && s.fits).slice(0, capped ? 6 : Number.MAX_SAFE_INTEGER);
    }
  }

  function applySuggestion(sug) {
    location = sug.display_label;
    fitOverride = false;
  }

  // Same auto-format-as-you-type behaviour as the Edit Book modal's
  // Location field (shared: lib/location-format.js).
  function handleLocationInput(event) {
    location = formatLocationInput(event.target.value);
  }

  function markResolved() {
    // Terminal resolution (store confirmed): release the held suggestion
    // LEDs — synchronously, because the modal content unmounts in the same
    // flush and a flush-ordered release could race the destruction.
    // (Cancel does NOT call this — see handleCancel.)
    panelResolved = true;
    releaseHeldHighlights().catch(() => {});
  }

  async function handleStore() {
    const label = location.trim();
    if (!label && !fitOverride) {
      error = 'Please enter a location (e.g. C-3) to store the book.';
      return;
    }
    if (label && !isValidLocationLabel(label)) {
      error = 'Sorry, that\'s an invalid location format. Format your entry like A-3 or AB-42.';
      return;
    }

    error = '';
    saving = true;
    const payload = { ...book };
    if (label) payload.location = label;
    // Storing a book IS confirming its shelving: clear the checked-in
    // awaiting-shelving flag so a book that arrived via check-in leaves the
    // Inbox's awaiting list once it's stored.
    payload.needs_placement = false;
    const res = await updateBook(payload, fitOverride);
    saving = false;

    if (res.success) {
      markResolved(); // terminal → release (see markResolved)
      onSaved();
      open = false;
      return;
    }

    if (res.status === 409) {
      // Fit-check blocked the placement: show the server's reasons and its
      // ranked suggestions; the user must choose (suggestion or override).
      blocked = true;
      fitReasons = res.data?.reasons || [];
      if (Array.isArray(res.data?.suggestions)) {
        suggestions = res.data.suggestions.filter((s) => s && s.fits).slice(0, 6);
      }
      error = '';
      return;
    }

    error = res.error || 'Sorry, the location failed to save.';
  }

  function handleCancel() {
    if (busy) return;
    // Deliberately NO release and NO markResolved: the overlay blocks the
    // sidebar while the modal is open, so "close, then go to Shelves" is the
    // user's only route to the canvas — the held light must still be playing
    // when they arrive. It persists until the server's bounded backstop (the
    // Shelves canvas re-seeds the glow from the registry on mount).
    open = false;
  }

  // A book with any missing dimension can't be fit-checked meaningfully, but
  // the engine fits it into every container (unknown axes are skipped), so
  // suggestions are still fetched and listed (all of them). `noDims` only
  // disambiguates the empty state below — no containers at all, as opposed to
  // a fully-dimensioned book for which nothing fits.
  const noDims = $derived(
    !book || !(book.spine_length > 0 && book.spine_width > 0 && book.spine_depth > 0)
  );

  // The book's previous container label (its home pointer), if it has one.
  // Offered as a one-click chip under the Location field — e.g. "Formerly in
  // C-2" for a book that was popped off its stack — so the user can send it
  // back home without re-typing the label. (The book already carries this;
  // the Location field is seeded from it when the modal opens.)
  const formerLocation = $derived(formatLocationInput(book?.location || ''));

  function useFormerLocation() {
    if (!formerLocation) return;
    location = formerLocation;
    fitOverride = false;
  }
</script>

{#if open && book}
  <div class="lsm-overlay location-suggestion-modal" role="presentation" onclick={handleCancel}>
    <div class="lsm-dialog" role="dialog" aria-modal="true" aria-label="Store this book" tabindex="-1" onclick={(e) => e.stopPropagation()} onkeydown={(e) => { if (e.key === 'Escape') handleCancel(); }}>
      <div class="lsm-header">
        <h3>
          Store This Book
          <button class="lsm-close" aria-label="Close" onclick={handleCancel} disabled={busy}><MaskedIcon name="close" size="1em" /></button>
        </h3>
        <p class="lsm-book">
          {#if book.cover_url}
            <img src={book.cover_url} alt="" class="lsm-cover" />
          {/if}
          <span class="lsm-title">{book.title || 'Unknown title'}</span>
        </p>
      </div>

      {#if fetching}
        <p class="lsm-waiting">Checking container space…</p>
      {:else}
        <label class="lsm-label" for="lsm-location">Location</label>
        <input
          id="lsm-location"
          class="lsm-input"
          type="text"
          placeholder="e.g. C-3"
          value={location}
          oninput={handleLocationInput}
          disabled={busy}
        />

        {#if formerLocation}
          <div class="lsm-former">
            <span class="lsm-former-label">Formerly in</span>
            <button
              type="button"
              class="lsm-former-chip"
              title="Use the book's previous location"
              onclick={useFormerLocation}
              disabled={busy}
            >
              {formerLocation}
            </button>
          </div>
        {/if}

        <FitSuggestionPanel
          reasons={blocked ? fitReasons : []}
          {suggestions}
          activeLabel={location}
          {busy}
          bind:chipsVisible={panelChipsVisible}
          bind:resolved={panelResolved}
          title={blocked ? "⚠ It doesn't look like this book will fit there" : ''}
          emptyText={
            noDims
              ? "No containers available to store this book — type a location and use Override if you're sure."
              : "No free container space found — type a location and use Override if you're sure."
          }
          onApplySuggestion={(sug) => applySuggestion(sug)}
        />

        <label class="lsm-override">
          <input type="checkbox" bind:checked={fitOverride} disabled={busy} />
          <span>Override fit-check (store it even if it's oversized)</span>
        </label>
      {/if}

      {#if error}
        <p class="lsm-error" role="alert">{error}</p>
      {/if}

      <div class="lsm-actions">
        <button class="lsm-btn cancel" onclick={handleCancel} disabled={busy}>Cancel</button>
        <button class="lsm-btn primary" onclick={handleStore} disabled={busy || (location.trim() === '' && !fitOverride)}>
          {#if saving}<span class="spinner spinner--location-suggestion-modal inline small"></span>{/if}
          Store On Shelf
        </button>
      </div>
    </div>
  </div>
{/if}


