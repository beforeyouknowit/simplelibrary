<script>
  import { deleteShelf } from '../../lib/api.js';
  import { trapFocus } from '../../lib/focus-trap.js';

  let { shelf, shelfContainerCount, rehomeCount, disabled, onDataChanged, onDeleteShelf } = $props();

  let deleteStage = $state(0);
  let deleteBusy = $state(false);
  let deleteError = $state('');
  let deleteModalEl = $state(null);
  $effect(() => {
    const el = deleteModalEl;
    if (deleteStage > 0 && el) return trapFocus(el);
  });

  function open() {
    if (disabled || deleteBusy || deleteStage > 0) return;
    deleteError = '';
    deleteStage = 1;
  }

  function cancel() {
    if (deleteBusy) return;
    deleteStage = 0;
    deleteError = '';
  }

  function advance() {
    if (deleteStage !== 1 || deleteBusy) return;
    deleteError = '';
    deleteStage = 2;
  }

  async function confirm() {
    if (deleteStage !== 2 || deleteBusy || !shelf?.shelf_uuid) return;
    deleteBusy = true;
    deleteError = '';
    try {
      const res = await deleteShelf(shelf.shelf_uuid);
      if (res.success) {
        deleteStage = 0;
        onDataChanged();
        onDeleteShelf(shelf.shelf_uuid);
      } else {
        deleteError = res.error || `Delete failed (HTTP ${res.status}).`;
      }
    } catch (err) {
      deleteError = err.message || 'Delete failed.';
    } finally {
      deleteBusy = false;
    }
  }
</script>

<button class="btn btn-danger-tinted" onclick={open} disabled={disabled}>Delete Shelf</button>

{#if deleteStage > 0 && shelf}
  <div class="delete-overlay" role="presentation" onclick={cancel}>
    <div
      class="delete-modal"
      bind:this={deleteModalEl}
      role="dialog"
      aria-modal="true"
      aria-label="Delete shelf confirmation"
      tabindex="-1"
      onclick={(e) => e.stopPropagation()}
      onkeydown={(e) => { if (e.key === 'Escape') cancel(); }}
    >
      {#if deleteStage === 1}
        <h3>Delete shelf {shelf.letter || ''}</h3>
        <p>This permanently deletes this shelf and its {shelfContainerCount} container{shelfContainerCount === 1 ? '' : 's'}, including all of their LED mappings.</p>
        {#if rehomeCount > 0}
          <p class="delete-warning">{rehomeCount} book{rehomeCount === 1 ? '' : 's'} currently shelved here will be moved back to the Inbox for you to re-shelve.</p>
        {:else}
          <p>No books are currently shelved here.</p>
        {/if}
        {#if deleteError}<p class="form-error">{deleteError}</p>{/if}
        <div class="delete-actions">
          <button class="btn btn-secondary" onclick={cancel} disabled={deleteBusy}>Cancel</button>
          <button class="btn btn-danger-tinted" onclick={advance} disabled={deleteBusy}>Delete Shelf</button>
        </div>
      {:else}
        <h3>Delete shelf {shelf.letter || ''}? This cannot be undone.</h3>
        <p>The shelf, its {shelfContainerCount} container{shelfContainerCount === 1 ? '' : 's'}, and all LED mappings will be permanently deleted.</p>
        {#if rehomeCount > 0}
          <p class="delete-warning">{rehomeCount} book{rehomeCount === 1 ? '' : 's'} shelved here will be moved back to the Inbox.</p>
        {/if}
        {#if deleteError}<p class="form-error">{deleteError}</p>{/if}
        <div class="delete-actions">
          <button class="btn btn-secondary" onclick={cancel} disabled={deleteBusy}>Keep Shelf</button>
          <button class="btn btn-danger btn-danger--shelf-sidebar" onclick={confirm} disabled={deleteBusy}>
            {deleteBusy ? 'Deleting…' : 'Yes, Delete Shelf'}
          </button>
        </div>
      {/if}
    </div>
  </div>
{/if}
