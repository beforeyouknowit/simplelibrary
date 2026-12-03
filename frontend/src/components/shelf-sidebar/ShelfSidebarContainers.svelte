<script>
  import MaskedIcon from '../icons/MaskedIcon.svelte';
  import IgnoreDecisionModal from '../IgnoreDecisionModal.svelte';
  import BatchContainerModal from '../BatchContainerModal.svelte';

  let {
    shelf,
    allShelves,
    containers,
    books,
    selectedContainerUUID,
    containerSelection,
    onClearSelection,
    onDataChanged,
    cLabel = $bindable(''),
    cIgnored = $bindable(false),
  } = $props();

  const selectedContainer = $derived(
    (containers || []).find((c) => c.container_uuid === selectedContainerUUID) || null
  );
  const shelfContainerCount = $derived(
    (containers || []).filter((c) => c.belongs_to_shelf === shelf?.shelf_uuid).length
  );

  let cError = $state('');
  let lastSyncedContainer = null;
  $effect(() => {
    const uuid = selectedContainerUUID;
    const list = containers;
    if (uuid === lastSyncedContainer) return;
    lastSyncedContainer = uuid;
    const c = (list || []).find((x) => x.container_uuid === uuid) || null;
    cLabel = c ? c.display_label || '' : '';
    cIgnored = c ? !!c.ignored : false;
    cError = '';
  });

  const residentBooks = $derived.by(() => {
    const c = selectedContainer;
    if (!c) return [];
    return (books || []).filter(
      (b) => b.last_location === c.container_uuid && b.is_checked_in && !b.is_missing
    );
  });
  const containerResidents = $derived(residentBooks.length);

  let decisionOpen = $state(false);
  const destinations = $derived.by(() => {
    const c = selectedContainer;
    if (!c) return [];
    return (containers || [])
      .filter((x) => x.container_uuid !== c.container_uuid && !x.ignored)
      .map((x) => {
        const s = (allShelves || []).find((sh) => sh.shelf_uuid === x.belongs_to_shelf);
        return { uuid: x.container_uuid, label: `${s?.letter || '?'} · ${x.display_label || x.container_uuid}` };
      });
  });

  const selectedContainers = $derived(
    (containerSelection || [])
      .map((uuid) => (containers || []).find((c) => c.container_uuid === uuid))
      .filter(Boolean)
  );
  const multiSelected = $derived(selectedContainers.length > 1);
  const batchResidentBooks = $derived.by(() => {
    const uuids = new Set(selectedContainers.map((c) => c.container_uuid));
    return (books || []).filter(
      (b) => uuids.has(b.last_location) && b.is_checked_in && !b.is_missing
    );
  });
  const batchResidents = $derived(batchResidentBooks.length);
  const batchIgnorable = $derived(selectedContainers.some((c) => !c.ignored));
  const batchDestinations = $derived.by(() => {
    const selected = new Set(selectedContainers.map((c) => c.container_uuid));
    return (containers || [])
      .filter((x) => !selected.has(x.container_uuid) && !x.ignored)
      .map((x) => {
        const s = (allShelves || []).find((sh) => sh.shelf_uuid === x.belongs_to_shelf);
        return { uuid: x.container_uuid, label: `${s?.letter || '?'} · ${x.display_label || x.container_uuid}` };
      });
  });

  let batchModal = $state(null);
  let batchIgnoreChecked = $state(false);
  let batchIgnorePending = $state(false);
  let batchSelectionKey = null;
  let batchError = $state('');
  $effect(() => {
    const key = selectedContainers.map((c) => c.container_uuid).sort().join(',');
    const modal = batchModal;
    const multi = selectedContainers.length > 1;
    if (key !== batchSelectionKey) batchSelectionKey = key;
    if (batchIgnorePending && (!multi || modal !== 'ignore')) {
      batchIgnorePending = false;
      batchIgnoreChecked = false;
    }
  });
  const batchBusy = $derived(batchIgnorePending || batchModal !== null);

  function onBatchIgnoreToggle() {
    batchError = '';
    if (!batchIgnoreChecked) return;
    if (!batchIgnorable || batchModal !== null) return;
    batchIgnorePending = true;
    batchModal = 'ignore';
  }

  function handleBatchResolved() {
    batchModal = null;
    batchIgnorePending = false;
    batchIgnoreChecked = false;
    onDataChanged();
  }

  function handleBatchCancelled() {
    batchModal = null;
    batchIgnorePending = false;
    batchIgnoreChecked = false;
  }

  function onIgnoreToggle() {
    if (cIgnored && selectedContainer && !selectedContainer.ignored && residentBooks.length > 0) {
      decisionOpen = true;
    }
  }

  function handleDecisionCancel() {
    cIgnored = selectedContainer?.ignored ?? false;
    decisionOpen = false;
  }

  function handleDecisionResolved() {
    decisionOpen = false;
    onDataChanged();
  }

  const coveringSpanner = $derived(
    selectedContainer?.spanned_by
      ? (containers || []).find((c) => c.container_uuid === selectedContainer.spanned_by) || null
      : null
  );
</script>

<section class="form-section">
  <h4>Grid &amp; containers</h4>
  <p class="readonly-line">
    {shelf?.grid_rows || 0} × {shelf?.grid_columns || 0} grid
    ({shelfContainerCount} containers) —
    {Math.round(shelf?.container_width || 0)}×{Math.round(shelf?.container_height || 0)}×{Math.round(shelf?.container_depth || 0)}mm
  </p>
  <p class="form-help form-help--shelf-sidebar">Grid, container dimensions and spans were set in the shelf wizard; the label and the cell's on/off state are editable here.</p>

  {#if multiSelected}
    <div class="batch-selection">
      <p class="batch-selection-title">{selectedContainers.length} containers selected</p>
      <p class="form-help form-help--shelf-sidebar">
        {batchResidents > 0
          ? `${batchResidents} book${batchResidents === 1 ? '' : 's'} rest in them.`
          : 'No books rest in them.'}
      </p>
      <label class="ignore-row">
        <input type="checkbox" id="batch-ignored" bind:checked={batchIgnoreChecked} onchange={onBatchIgnoreToggle} disabled={batchBusy || !batchIgnorable} />
        <span>Turn these cells off (reserve as whitespace)</span>
      </label>
      {#if batchError}<p class="form-error">{batchError}</p>{/if}
      <div class="batch-actions">
        <button class="btn" onclick={() => (batchModal = 'move')} disabled={batchBusy || batchResidents === 0}>Batch Move Books</button>
        <button class="btn btn-primary" onclick={() => (batchModal = 'inbox')} disabled={batchBusy || batchResidents === 0}>Send to Inbox</button>
        <button class="btn btn-secondary" onclick={onClearSelection} disabled={batchBusy}>Clear selection</button>
      </div>
    </div>
  {:else if selectedContainer}
    <div class="container-edit">
      <p class="container-edit-title">
        {selectedContainer.display_label || selectedContainer.container_uuid}
        {cIgnored ? ' · turned off' : ''}
      </p>
      {#if coveringSpanner}
        <p class="chip chip-warn">This cell is part of the span of {coveringSpanner.display_label || coveringSpanner.container_uuid} — spans are defined in the New Shelf wizard.</p>
      {/if}
      <label for="container-label">Label
        <input id="container-label" type="text" bind:value={cLabel} spellcheck="false" placeholder="e.g. C-1" />
      </label>
      <label class="ignore-row">
        <input type="checkbox" id="container-ignored" bind:checked={cIgnored} onchange={onIgnoreToggle} />
        <span>Turn this cell off (reserve as whitespace)</span>
      </label>
      {#if containerResidents > 0 && !decisionOpen}
        <p class="form-help form-help--shelf-sidebar">{containerResidents} book{containerResidents === 1 ? '' : 's'} rest here — turning the cell off asks what happens to {containerResidents === 1 ? 'it' : 'them'}.</p>
      {/if}
      {#if cError}<p class="form-error">{cError}</p>{/if}
    </div>
  {:else}
    <p class="form-help form-help--shelf-sidebar">Select a container on the canvas to edit its label and availability.</p>
  {/if}
</section>

{#if decisionOpen && selectedContainer}
  <IgnoreDecisionModal container={selectedContainer} residents={residentBooks} {destinations} onResolved={handleDecisionResolved} onCancelled={handleDecisionCancel} />
{/if}

{#if batchModal && selectedContainers.length > 1}
  <BatchContainerModal mode={batchModal} containers={selectedContainers} residents={batchResidentBooks} destinations={batchDestinations} onResolved={handleBatchResolved} onCancelled={handleBatchCancelled} />
{/if}
