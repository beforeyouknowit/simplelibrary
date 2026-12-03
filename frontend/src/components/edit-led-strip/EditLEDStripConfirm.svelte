<script>
  import MaskedIcon from '../icons/MaskedIcon.svelte';

  let { deleting = false, onCancel, onConfirm } = $props();

  let confirmEl;
  $effect(() => {
    if (confirmEl) confirmEl.focus();
  });
</script>

<div class="esm-confirm-overlay edit-led-strip-modal" role="presentation" onclick={onCancel}>
  <div
    class="esm-confirm-dialog"
    bind:this={confirmEl}
    tabindex="-1"
    role="alertdialog"
    aria-modal="true"
    aria-labelledby="esm-confirm-title"
    onkeydown={(e) => { if (e.key === 'Escape') { e.stopPropagation(); onCancel(); } }}
    onclick={(e) => e.stopPropagation()}
  >
    <h3 id="esm-confirm-title">Delete this mapping?</h3>
    <p class="esm-confirm-message">Are you sure? This removes the LED strip's mapping from this container. You can add a new one anytime from the Add LED Strip wizard.</p>
    <div class="esm-confirm-actions">
      <button type="button" class="btn-cancel btn-cancel--edit-ledstrip-modal" onclick={onCancel} disabled={deleting}><MaskedIcon name="close" size="1em" /> Cancel</button>
      <button type="button" class="btn-delete" onclick={onConfirm} disabled={deleting}>{#if deleting}Deleting…{:else}<MaskedIcon name="delete" size="1em" /> Yes, delete this mapping{/if}</button>
    </div>
  </div>
</div>
