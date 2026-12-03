<script>
  import FitSuggestionPanel from '../FitSuggestionPanel.svelte';
  import { releaseHeldHighlights } from '../../lib/api.js';

  let {
    fitFailure = $bindable(false),
    fitReasons = $bindable([]),
    fitSuggestions = $bindable([]),
    showFitChips = $bindable(false),
    fitResolved = $bindable(false),
    forceFitOverride = $bindable(false),
    location = $bindable(''),
    saving = false,
    onResave = () => {},
    onRevert = () => {},
  } = $props();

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
    onResave(true);
  }

  function fitCancel() {
    // Deliberately NO release / NO fitResolved: a non-terminal close — the
    // light persists (backstop-bounded) so the user can go look at the
    // suggested containers on the Shelves canvas after closing.
    fitFailure = false;
    showFitChips = false;
    // Revert the form to the (unsaved) source of truth so the failed edit is undone.
    onRevert();
  }

  function applyFitSuggestion(sug) {
    if (sug?.display_label) location = sug.display_label;
    // Terminal: the suggestion is applied — release the held LEDs
    // synchronously (same flush-race rationale as fitOverride).
    fitResolved = true;
    releaseHeldHighlights().catch(() => {});
    fitFailure = false;
    showFitChips = false;
    onResave(false);
  }
</script>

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
