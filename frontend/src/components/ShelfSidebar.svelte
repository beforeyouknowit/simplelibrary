<!--
  ShelfSidebar — the home for the retired EditShelfModal.

  A docked panel beside the Shelves canvas' Konva stage, shown ONLY in the
  zoomed (single-shelf) view while the unified edit mode is on. Its header
  flips the panel left/right and the ✕ ends the edit session.

  Sections (top to bottom):
    1. Grid & containers (ShelfSidebarContainers)
    2. Reference photo (ShelfSidebarPhoto)
    3. Letter, description, colour, dimensions (inline)
  Footer: Delete Shelf (ShelfSidebarDeleteModal) + Save Changes
-->
<script>
  import './ShelfSidebar.css';
  import MaskedIcon from './icons/MaskedIcon.svelte';
  import { updateShelf, configureContainer } from '../lib/api.js';
  import ShelfSidebarContainers from './shelf-sidebar/ShelfSidebarContainers.svelte';
  import ShelfSidebarPhoto from './shelf-sidebar/ShelfSidebarPhoto.svelte';
  import ShelfSidebarDeleteModal from './shelf-sidebar/ShelfSidebarDeleteModal.svelte';

  let {
    shelf = null,
    allShelves = [],
    containers = [],
    books = [],
    selectedContainerUUID = null,
    containerSelection = [],
    onClearSelection = () => {},
    side = 'right',
    sidebarTop = 96,
    onFlipSide = () => {},
    onToggleEdit = () => {},
    onDataChanged = () => {},
    onDeleteShelf = () => {},
  } = $props();

  // --- Shelf field state ---
  let letter = $state((shelf?.letter || '').toUpperCase());
  let description = $state(shelf?.description || '');
  let fillColour = $state(shelf?.fill_colour || '#F5F5F5');
  let hexText = $state(shelf?.fill_colour || '#F5F5F5');
  let width = $state(shelf?.width || 0);
  let height = $state(shelf?.height || 0);
  let depth = $state(shelf?.depth || 0);

  // Container form state (bound to the child)
  let cLabel = $state('');
  let cIgnored = $state(false);

  let saving = $state(false);
  let saveError = $state('');

  // Re-baseline when the focused shelf changes
  let lastSyncedShelf = null;
  $effect(() => {
    const uuid = shelf?.shelf_uuid;
    if (uuid === lastSyncedShelf) return;
    lastSyncedShelf = uuid;
    letter = (shelf?.letter || '').toUpperCase();
    description = shelf?.description || '';
    fillColour = shelf?.fill_colour || '#F5F5F5';
    hexText = shelf?.fill_colour || '#F5F5F5';
    width = shelf?.width || 0;
    height = shelf?.height || 0;
    depth = shelf?.depth || 0;
  });

  // --- Letter availability ---
  const letterKey = $derived((letter || '').trim().toUpperCase());
  const letterState = $derived.by(() => {
    if (!letterKey) return { kind: 'empty' };
    if (!/^[A-Z]{1,4}$/.test(letterKey)) return { kind: 'invalid' };
    const clash = (allShelves || []).find(
      (s) => (s.letter || '').toUpperCase() === letterKey && s.shelf_uuid !== shelf?.shelf_uuid
    );
    if (clash) return { kind: 'taken', by: clash.description || clash.letter || 'another shelf' };
    return { kind: 'free' };
  });
  const nextAvailable = $derived.by(() => {
    const inUse = new Set((allShelves || []).map((s) => (s.letter || '').toUpperCase()).filter(Boolean));
    const out = [];
    const push = (l) => { if (!inUse.has(l)) out.push(l); };
    for (let c = 65; c <= 90 && out.length < 5; c++) push(String.fromCharCode(c));
    for (let a = 65; a <= 90 && out.length < 5; a++) {
      for (let b = 65; b <= 90 && out.length < 5; b++) push(String.fromCharCode(a) + String.fromCharCode(b));
    }
    return out;
  });

  function onHexText(v) {
    hexText = v || '';
    if (/^#[0-9a-fA-F]{6}$/.test(hexText)) fillColour = hexText;
  }

  // --- Dirty tracking ---
  const selectedContainer = $derived(
    (containers || []).find((c) => c.container_uuid === selectedContainerUUID) || null
  );
  const shelfContainerCount = $derived(
    (containers || []).filter((c) => c.belongs_to_shelf === shelf?.shelf_uuid).length
  );
  const rehomeCount = $derived.by(() => {
    const shelfUUID = shelf?.shelf_uuid;
    if (!shelfUUID) return 0;
    const containerUUIDs = new Set(
      (containers || []).filter((c) => c.belongs_to_shelf === shelfUUID).map((c) => c.container_uuid)
    );
    return (books || []).filter(
      (b) => containerUUIDs.has(b.last_location) && b.is_checked_in && !b.is_missing && !b.needs_placement
    ).length;
  });
  const shelfDirty = $derived(
    letterKey !== (shelf?.letter || '').toUpperCase() ||
      description !== (shelf?.description || '') ||
      fillColour !== (shelf?.fill_colour || '') ||
      Number(width) !== Number(shelf?.width || 0) ||
      Number(height) !== Number(shelf?.height || 0) ||
      Number(depth) !== Number(shelf?.depth || 0)
  );
  const containerDirty = $derived(
    !!selectedContainer &&
      (cLabel.trim() !== (selectedContainer.display_label || '').trim() ||
        !!cIgnored !== !!selectedContainer.ignored)
  );

  // --- Save ---
  async function handleSave() {
    if (saving) return;
    saveError = '';
    if (!letterKey) {
      saveError = 'The shelf letter is required.';
      return;
    }
    saving = true;
    try {
      const num = (v) => (Number(v) > 0 ? Number(v) : undefined);
      const fields = {
        letter: letterKey,
        description,
        fill_colour: /^#[0-9a-fA-F]{3,8}$/.test(fillColour || '') ? fillColour : undefined,
        width: num(width),
        height: num(height),
        depth: Number(depth) >= 0 ? Number(depth) : undefined,
      };
      const res = await updateShelf(shelf.shelf_uuid, fields);
      if (res.status === 409) {
        saveError = res.error || `Letter ${letterKey} is already in use.`;
      } else if (res.status !== 200) {
        saveError = res.error || `Saving failed (HTTP ${res.status}).`;
      }
      if (!saveError && selectedContainer && containerDirty) {
        const cRes = await configureContainer({
          container_uuid: selectedContainer.container_uuid,
          display_label: cLabel.trim(),
          ignored: !!cIgnored,
        });
        if (cRes.status !== 200) {
          saveError = cRes.error || `Saving the container failed (HTTP ${cRes.status}).`;
        }
      }
      if (!saveError) {
        onDataChanged();
        onToggleEdit();
      }
    } catch (err) {
      saveError = err.message || 'Saving failed.';
    } finally {
      saving = false;
    }
  }
</script>

<aside
  class="shelf-sidebar"
  class:left-docked={side === 'left'}
  style={`--sidebar-top: ${sidebarTop}px`}
  role="region"
  aria-label={`Edit shelf ${shelf?.letter || ''}`}>
  <header class="sidebar-header">
    <h3>
      Edit Shelf{shelf?.letter ? ` ${shelf.letter}` : ''}'s Containers
      {#if shelf?.description}<br />{shelf.description}{/if}
    </h3>
    <div class="sidebar-actions">
      <button class="icon-btn" title={side === 'left' ? 'Move the panel to the right' : 'Move the panel to the left'} aria-label="Flip the panel side" onclick={onFlipSide}><MaskedIcon name="reflection" size="1em" /></button>
      <button class="icon-btn" title="Finish editing (closes the panel)" aria-label="Close" onclick={onToggleEdit}><MaskedIcon name="close" size="1em" /></button>
    </div>
  </header>

  <div class="sidebar-content">
    <ShelfSidebarContainers
      {shelf}
      {allShelves}
      {containers}
      {books}
      {selectedContainerUUID}
      {containerSelection}
      {onClearSelection}
      {onDataChanged}
      bind:cLabel
      bind:cIgnored
    />

    <ShelfSidebarPhoto
      {shelf}
      {onDataChanged}
    />

    <section class="form-section">
      <label for="edit-letter">Letter</label>
      <div class="letter-row">
        <input id="edit-letter" type="text" bind:value={letter} maxlength="4" autocomplete="off" spellcheck="false" oninput={() => (letter = (letter || '').toUpperCase())} />
      </div>
      {#if letterState.kind === 'empty'}
        <p class="chip">Next-available shelf letter(s): {nextAvailable.join(', ') || '—'}</p>
      {:else if letterState.kind === 'invalid'}
        <p class="chip chip-warn">Use one to four letters (A–Z, AA–ZZ).</p>
      {:else if letterState.kind === 'taken'}
        <p class="chip chip-warn">
          <span>Sorry, {letterKey} is not available — currently used by: {letterState.by}</span>
          <span class="letter-badge letter-bad" aria-label="Sorry, that letter is already in use"><MaskedIcon name="close" size="14px" /></span>
        </p>
      {:else}
        <p class="chip chip-ok">
          <span>{letterKey} is available.</span>
          <span class="letter-badge letter-ok" aria-label="Letter is available"><MaskedIcon name="check" size="14px" /></span>
        </p>
      {/if}
    </section>

    <section class="form-section">
      <label for="edit-description">Description</label>
      <input id="edit-description" type="text" bind:value={description} placeholder="e.g. Brown Bekant — Den" />
      <p class="form-help form-help--shelf-sidebar">Shown in the shelf label above the canvas rect, the tabs, and the legend.</p>
    </section>

    <section class="form-section">
      <label for="edit-hex">Canvas colour</label>
      <div class="colour-row">
        <input type="color" bind:value={fillColour} class="colour-swatch" aria-label="Colour picker" />
        <input id="edit-hex" type="text" class="hex-input" bind:value={hexText} oninput={onHexText} spellcheck="false" />
      </div>
    </section>

    <section class="form-section">
      <h4>Physical dimensions</h4>
      <div class="dim-grid">
        <label>Width (mm)<input type="number" min="1" step="1" bind:value={width} aria-label="Width in millimetres" /></label>
        <label>Height (mm)<input type="number" min="1" step="1" bind:value={height} aria-label="Height in millimetres" /></label>
        <label>Depth (mm)<input type="number" min="0" step="1" bind:value={depth} aria-label="Depth in millimetres" /></label>
      </div>
    </section>

    {#if saveError}<p class="form-error">{saveError}</p>{/if}
  </div>

  <footer class="sidebar-footer">
    <ShelfSidebarDeleteModal
      {shelf}
      {shelfContainerCount}
      {rehomeCount}
      disabled={saving}
      {onDataChanged}
      {onDeleteShelf}
    />
    <button
      class="btn btn-primary btn-primary--shelf-sidebar"
      onclick={handleSave}
      disabled={saving || (!shelfDirty && !containerDirty)}>
      {saving ? 'Saving…' : 'Save Changes'}
    </button>
  </footer>
</aside>

<style>
button[disabled] {
  opacity: 0.45;
  cursor: not-allowed;
}
</style>
