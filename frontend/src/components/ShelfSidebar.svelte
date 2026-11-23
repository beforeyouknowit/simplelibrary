<!--
  ShelfSidebar — the home for the retired EditShelfModal.

  A docked panel beside the Shelves canvas' Konva stage, shown ONLY in the
  zoomed (single-shelf) view while the unified edit mode is on. Its header
  flips the panel left/right (user preference, persisted by the parent) and
  the ✕ ends the edit session (the parent turns the mode off, which hides
  the panel again). The panel OVERLAYS the canvas edge — the Konva stage
  size is unchanged by it, so the camera and all world coordinates are
  unaffected.

  Sections, top to bottom (the photo section is FIRST, as in the modal):
    1. Reference photo — preview (graceful "unavailable" fallback for HEIC
       in non-Safari/Chrome browsers + broken URLs), upload (10MB, PNG/JPEG/
       HEIC/WEBP pre-checked client-side), delete.
    2. Letter — autofilled with the current letter; cleared → a chip with
       the next-available letters; typed → live availability computed from
       the app's shelves list (✓ / ✕ + "currently used by: <description>").
       The backend's 409 is the final authority on save.
    3. Description, canvas colour (picker + hex), physical W/H/D.
    4. Grid & containers — the grid summary (read-only) + an editor for the
       container the canvas has SELECTED (free display label + the ignored
       on/off switch; spans are wizard-only — an absorbed cell shows an
       explanatory note instead of inputs). Turning a cell off while it still
       has present residents opens the decision modal (move them to another
       container / defer them to the Inbox / cancel); the ignore applies
       once the books are dealt with.
  Save → PATCH /shelves/:uuid (the shelf fields) + POST /containers/config
  (the selected container, only when its form is dirty). Success refreshes
  the parent (onDataChanged) and ends the edit session; the canvas reflows
  the span-aware grid from the refreshed containers.
-->
<script>
  import './ShelfSidebar.css';
  import MaskedIcon from './icons/MaskedIcon.svelte';
  import {
    updateShelf,
    uploadShelfImage,
    deleteShelfPhoto,
    deleteShelf,
    configureContainer,
  } from '../lib/api.js';
  import { trapFocus } from '../lib/focus-trap.js';
  import IgnoreDecisionModal from './IgnoreDecisionModal.svelte';
  import BatchContainerModal from './BatchContainerModal.svelte';

  let {
    shelf = null, // the focused shelf (a snapshot from the parent's list)
    allShelves = [], // the full shelves list — the letter-availability source
    containers = [], // the full containers list (filtered locally)
    books = [], // for the decision / batch modal resident lists
    selectedContainerUUID = null, // the canvas' selection's primary (the last container touched)
    containerSelection = [], // the canvas' full multi-selection (the glowing cells)
    onClearSelection = () => {}, // [Clear selection] → the parent clears the canvas' selection
    side = 'right', // docked edge (the parent persists the preference)
    sidebarTop = 96, // px — the parent measures the canvas toolbar's bottom edge
    onFlipSide = () => {}, // ⇆ header control
    onToggleEdit = () => {}, // ✕ header control = the parent turns editMode off
    onDataChanged = () => {}, // photo upload/delete + save → parent refresh
    onDeleteShelf = () => {}, // delete success → parent: view all + edit off
  } = $props();

  // --- Shelf field state (the retired modal's form, verbatim) ---
  // The sidebar can stay mounted while the focused shelf CHANGES (a tab
  // switch with the mode still on), so the fields re-baseline from the
  // prop whenever the shelf's UUID changes — never on a plain data refresh
  // (a re-fetch while typing must not clobber the user's edits).
  let letter = $state((shelf?.letter || '').toUpperCase());
  let description = $state(shelf?.description || '');
  let fillColour = $state(shelf?.fill_colour || '#F5F5F5');
  let hexText = $state(shelf?.fill_colour || '#F5F5F5');
  let width = $state(shelf?.width || 0);
  let height = $state(shelf?.height || 0);
  let depth = $state(shelf?.depth || 0);

  // Reference photo (section 1). `imageURL` starts from the shelf's stored
  // value and tracks in-panel uploads/deletes.
  let imageURL = $state(shelf?.image_url || '');
  let photoPreviewBroken = $state(false);
  let photoBusy = $state(false);
  let photoError = $state('');
  let photoInputRef = $state(null);

  let saving = $state(false);
  let saveError = $state('');

  // --- Delete Shelf (the affordance moved here from the shelf tabs) ---
  // A single modal, two stages: stage 1 explains what the delete does (the
  // containers + LED mappings go; K resident books are re-homed to the
  // Inbox); stage 2 is the final, cannot-be-undone confirmation. The solid
  // red button is reserved for the stage-2 "Yes, Delete Shelf".
  let deleteStage = $state(0); // 0 = closed, 1 = warning, 2 = final confirm
  let deleteBusy = $state(false);
  let deleteError = $state('');
  let deleteModalEl = $state(null);
  $effect(() => {
    const el = deleteModalEl;
    if (deleteStage > 0 && el) return trapFocus(el);
  });

  // The residents the backend will move to the Inbox — PRESENT books only
  // (checked in, not missing, not already awaiting placement) in THIS shelf's
  // containers. Mirrors the service's counting rule exactly: already-flagged
  // books are in the Inbox already, so they don't count as "moved".
  const rehomeCount = $derived.by(() => {
    const shelfUUID = shelf?.shelf_uuid;
    if (!shelfUUID) return 0;
    const containerUUIDs = new Set(
      (containers || [])
        .filter((c) => c.belongs_to_shelf === shelfUUID)
        .map((c) => c.container_uuid)
    );
    return (books || []).filter(
      (b) =>
        containerUUIDs.has(b.last_location) &&
        b.is_checked_in &&
        !b.is_missing &&
        !b.needs_placement
    ).length;
  });

  // Re-baseline the shelf fields when the focused shelf changes.
  let lastSyncedShelf = null;
  $effect(() => {
    const uuid = shelf?.shelf_uuid; // tracked
    if (uuid === lastSyncedShelf) return;
    lastSyncedShelf = uuid;
    letter = (shelf?.letter || '').toUpperCase();
    description = shelf?.description || '';
    fillColour = shelf?.fill_colour || '#F5F5F5';
    hexText = shelf?.fill_colour || '#F5F5F5';
    width = shelf?.width || 0;
    height = shelf?.height || 0;
    depth = shelf?.depth || 0;
    imageURL = shelf?.image_url || '';
    photoPreviewBroken = false;
    photoError = '';
    saveError = '';
  });

  // --- Letter availability (live, from the app's shelves list) ---
  // The backend's 409 on save is the final authority; this chip keeps the
  // user from discovering collisions only at save time.
  const letterKey = $derived((letter || '').trim().toUpperCase());
  const letterState = $derived.by(() => {
    if (!letterKey) return { kind: 'empty' };
    // 1-4 letters: the A-Z / AA-ZZ scaffold plus the "DEMO" demo shelf
    // DEMO is in the in-use set, so suggestions skip it.
    if (!/^[A-Z]{1,4}$/.test(letterKey)) return { kind: 'invalid' };
    const clash = (allShelves || []).find(
      (s) => (s.letter || '').toUpperCase() === letterKey && s.shelf_uuid !== shelf?.shelf_uuid
    );
    if (clash) return { kind: 'taken', by: clash.description || clash.letter || 'another shelf' };
    return { kind: 'free' };
  });
  // Single letters A–Z, then the AA–ZZ scaffold; the first five free ones
  // (the "G and I are taken" style the chip shows when the field is cleared).
  const nextAvailable = $derived.by(() => {
    const inUse = new Set((allShelves || []).map((s) => (s.letter || '').toUpperCase()).filter(Boolean));
    const out = [];
    const push = (l) => {
      if (!inUse.has(l)) out.push(l);
    };
    for (let c = 65; c <= 90 && out.length < 5; c++) push(String.fromCharCode(c));
    for (let a = 65; a <= 90 && out.length < 5; a++) {
      for (let b = 65; b <= 90 && out.length < 5; b++) push(String.fromCharCode(a) + String.fromCharCode(b));
    }
    return out;
  });

  // --- Colour: the <input type=color> and the hex text field stay in sync.
  // The text field is the free-form editor; it only pushes a VALID 6-digit
  // hex into fillColour (an invalid partial value would corrupt the picker).
  function onHexText(v) {
    hexText = v || '';
    if (/^#[0-9a-fA-F]{6}$/.test(hexText)) fillColour = hexText;
  }

  // --- Reference photo ---
  const PHOTO_MAX_BYTES = 10 * 1024 * 1024; // mirrors the backend's 10MB limit
  const PHOTO_EXT_RE = /\.(png|jpe?g|heic|webp)$/i;

  // Shared upload path for the file input and the drag-and-drop target.
  function uploadPhotoFile(file) {
    if (!file || photoBusy) return;
    if (!PHOTO_EXT_RE.test(file.name)) {
      photoError = 'Only PNG, JPEG, HEIC or WEBP photos are allowed.';
      return;
    }
    if (file.size > PHOTO_MAX_BYTES) {
      photoError = `Sorry, that photo is ${(file.size / 1048576).toFixed(1)}MB — the limit is 10MB. Please try a smaller photo file size.`;
      return;
    }
    photoError = '';
    photoBusy = true;
    uploadShelfImage(shelf.shelf_uuid, file)
      .then((res) => {
        if (res.success && res.status === 200) {
          imageURL = res.data?.image_url || '';
          photoPreviewBroken = false;
          onDataChanged(); // refresh the parent's shelves list (image_url)
        } else {
          photoError = res.error || 'Photo upload failed.';
        }
      })
      .catch((err) => {
        photoError = err.message || 'Photo upload failed.';
      })
      .finally(() => {
        photoBusy = false;
      });
  }

  function handlePhotoFile(e) {
    const file = e.target.files?.[0];
    e.target.value = ''; // allow re-selecting the same file
    uploadPhotoFile(file);
  }

  // The empty placeholder is a drop target as well as a click target.
  function handlePhotoDrop(e) {
    e.preventDefault();
    uploadPhotoFile(e.dataTransfer?.files?.[0]);
  }

  function handlePhotoDelete() {
    if (!imageURL || photoBusy) return;
    photoBusy = true;
    deleteShelfPhoto(shelf.shelf_uuid)
      .then((res) => {
        if (res.success) {
          imageURL = '';
          photoPreviewBroken = false;
          photoError = '';
          onDataChanged();
        } else {
          photoError = res.error || 'Photo deletion failed.';
        }
      })
      .catch((err) => {
        photoError = err.message || 'Photo deletion failed.';
      })
      .finally(() => {
        photoBusy = false;
      });
  }

  // --- Grid & containers (the selected container's editor) ---
  const selectedContainer = $derived(
    (containers || []).find((c) => c.container_uuid === selectedContainerUUID) || null
  );
  // The grid summary's container count (the shelf's own cells).
  const shelfContainerCount = $derived(
    (containers || []).filter((c) => c.belongs_to_shelf === shelf?.shelf_uuid).length
  );

  // The selected container's form. Re-baselined only when the SELECTION
  // changes (a data refresh with the same selection must not clobber typed
  // values; after a successful save the refreshed object already matches).
  // Spans are NO LONGER editable here: all
  // shelf hardware — including spans — is configured in the New Shelf
  // wizard; the sidebar edits only what changes container-to-container
  // (label + on/off). A selected ABSORBED cell shows an explanatory note.
  let cLabel = $state('');
  let cIgnored = $state(false);
  let cError = $state('');
  let lastSyncedContainer = null;
  $effect(() => {
    const uuid = selectedContainerUUID; // tracked
    const list = containers; // tracked (the object the form re-baselines from)
    if (uuid === lastSyncedContainer) return;
    lastSyncedContainer = uuid;
    const c = (list || []).find((x) => x.container_uuid === uuid) || null;
    cLabel = c ? c.display_label || '' : '';
    cIgnored = c ? !!c.ignored : false;
    cError = '';
  });

  // Books actually RESTING in the selected container (checked in, not
  // missing, last location = the container) — the decision modal's list.
  // Re-enabling an already-off cell is always safe (no decision needed);
  // only turning an occupied cell OFF asks one.
  const residentBooks = $derived.by(() => {
    const c = selectedContainer;
    if (!c) return [];
    return (books || []).filter(
      (b) => b.last_location === c.container_uuid && b.is_checked_in && !b.is_missing
    );
  });
  const containerResidents = $derived(residentBooks.length);

  // The decision modal is open (a resident-bearing cell is being turned off;
  // the toggle sits on-pending while it is).
  let decisionOpen = $state(false);
  // Move destinations: every other, non-ignored container, labelled with its
  // shelf letter (the modal stays dumb — it renders these as options).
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

  // --- The container multi-selection (the batch actions) ---
  // The selected containers as objects (the canvas' UUID set ∩ the list);
  // more than one turns the single-container form into the batch block.
  const selectedContainers = $derived(
    (containerSelection || [])
      .map((uuid) => (containers || []).find((c) => c.container_uuid === uuid))
      .filter(Boolean)
  );
  const multiSelected = $derived(selectedContainers.length > 1);
  // Books resting in ANY of the selected containers (checked in, not
  // missing) — the batch modals' list.
  const batchResidentBooks = $derived.by(() => {
    const uuids = new Set(selectedContainers.map((c) => c.container_uuid));
    return (books || []).filter(
      (b) => uuids.has(b.last_location) && b.is_checked_in && !b.is_missing
    );
  });
  const batchResidents = $derived(batchResidentBooks.length);
  // Whether ANY selected cell is still on — the checkbox is a turn-off
  // TRIGGER, so it disables when there is nothing left to turn off.
  const batchIgnorable = $derived(selectedContainers.some((c) => !c.ignored));
  // Batch move destinations: every container OUTSIDE the selection and not
  // ignored, labelled with its shelf letter (the same rule as the single
  // decision modal, minus the whole selected set).
  const batchDestinations = $derived.by(() => {
    const selected = new Set(selectedContainers.map((c) => c.container_uuid));
    return (containers || [])
      .filter((x) => !selected.has(x.container_uuid) && !x.ignored)
      .map((x) => {
        const s = (allShelves || []).find((sh) => sh.shelf_uuid === x.belongs_to_shelf);
        return { uuid: x.container_uuid, label: `${s?.letter || '?'} · ${x.display_label || x.container_uuid}` };
      });
  });

  // Which batch modal is open: 'move' | 'ignore' | 'inbox' | null.
  let batchModal = $state(null);
  // The "Turn these cells off" checkbox is a pure TRIGGER: it reverts to
  // unchecked and stays checked ONLY while its decision modal is open, then
  // reverts again (the cells' new state shows as ghosts on the canvas).
  let batchIgnoreChecked = $state(false);
  let batchIgnorePending = $state(false);
  let batchSelectionKey = null;
  let batchError = $state('');
  $effect(() => {
    const key = selectedContainers
      .map((c) => c.container_uuid)
      .sort()
      .join(','); // tracked
    const modal = batchModal; // tracked
    const multi = selectedContainers.length > 1; // tracked
    if (key !== batchSelectionKey) batchSelectionKey = key; // bookkeeping (plain let)
    // The pending check may only live while the modal is actually hosted and
    // open. Any other combination — the selection changed under us, the
    // multi-selection collapsed so the host unmounted without a callback, or
    // the modal closed via a path that skipped the revert — releases the
    // checkbox and re-enables the controls, so a click can never wedge them.
    if (batchIgnorePending && (!multi || modal !== 'ignore')) {
      batchIgnorePending = false;
      batchIgnoreChecked = false;
    }
  });
  const batchBusy = $derived(batchIgnorePending || batchModal !== null);

  // Ticking the checkbox opens the decision modal (with residents present it
  // asks what happens to them; with empty cells it is a plain turn-off
  // confirm). Un-ticking does nothing — the box only triggers; re-enabling
  // cells stays the single-cell form's job.
  function onBatchIgnoreToggle() {
    // `batchIgnoreChecked` already holds the NEW value (the bind applies
    // before the change handler runs — the same idiom as the single form).
    batchError = '';
    if (!batchIgnoreChecked) return; // the reverted box is inert
    if (!batchIgnorable || batchModal !== null) return; // nothing to do / one is already up
    batchIgnorePending = true;
    batchModal = 'ignore';
  }

  function handleBatchResolved() {
    batchModal = null;
    batchIgnorePending = false;
    batchIgnoreChecked = false; // the trigger reverts; the cells' state shows as ghosts
    onDataChanged(); // refreshed ignores / labels / locations
  }

  function handleBatchCancelled() {
    batchModal = null;
    batchIgnorePending = false;
    batchIgnoreChecked = false;
  }

  // Turning the switch ON while the cell still has present residents opens
  // the decision modal; the switch stays on (pending) while it is open.
  function onIgnoreToggle() {
    if (cIgnored && selectedContainer && !selectedContainer.ignored && residentBooks.length > 0) {
      decisionOpen = true;
    }
  }

  function handleDecisionCancel() {
    cIgnored = selectedContainer?.ignored ?? false; // revert the pending toggle
    decisionOpen = false;
  }

  function handleDecisionResolved() {
    decisionOpen = false; // cIgnored stays on — the refresh re-syncs it
    onDataChanged();
  }

  // The selected container is itself inside another container's span
  // (absorbed): its cell belongs to that span's merged space. Spans are
  // DEFINED IN THE WIZARD — there is no span
  // input here to shrink it with; the note explains where to do it.
  const coveringSpanner = $derived(
    selectedContainer?.spanned_by
      ? (containers || []).find((c) => c.container_uuid === selectedContainer.spanned_by) || null
      : null
  );

  // The decision modal is a sibling overlay, hosted after the delete one.

  // Dirty tracking (the Save button's enablement + the "unsaved" affordance).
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

  // --- Delete (two-stage confirmation → DELETE /shelves/:uuid) ---
  function openDelete() {
    if (saving || photoBusy || deleteBusy || deleteStage > 0) return;
    deleteError = '';
    deleteStage = 1;
  }

  function cancelDelete() {
    if (deleteBusy) return;
    deleteStage = 0;
    deleteError = '';
  }

  function advanceDelete() {
    if (deleteStage !== 1 || deleteBusy) return;
    deleteError = '';
    deleteStage = 2;
  }

  async function confirmDelete() {
    if (deleteStage !== 2 || deleteBusy || !shelf?.shelf_uuid) return;
    deleteBusy = true;
    deleteError = '';
    try {
      const res = await deleteShelf(shelf.shelf_uuid);
      if (res.success) {
        deleteStage = 0; // the modal unmounts; the parent then drops the
        // shelf (loadData) and ends the edit session (view -> all), which
        // unmounts the whole sidebar with it.
        onDataChanged();
        onDeleteShelf(shelf.shelf_uuid);
      } else {
        // Failure keeps the (stage 2) modal open with the error surfaced —
        // the user can retry or bail to Keep Shelf.
        deleteError = res.error || `Delete failed (HTTP ${res.status}).`;
      }
    } catch (err) {
      deleteError = err.message || 'Delete failed.';
    } finally {
      deleteBusy = false;
    }
  }

  // --- Save (PATCH the shelf fields + POST the container config) ---
  async function handleSave() {
    if (saving || photoBusy) return;
    saveError = '';
    cError = '';
    if (!letterKey) {
      saveError = 'The shelf letter is required.';
      return;
    }
    saving = true;
    try {
      // 1. The shelf fields (the retired modal's payload, unchanged).
      const num = (v) => (Number(v) > 0 ? Number(v) : undefined);
      const fields = {
        letter: letterKey,
        description,
        // The picker is 6-digit; hand-edited 3/8-digit hexes are legal too —
        // validate rather than force the picker's format.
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
      // 2. The selected container's config (only when its form is dirty).
      // No span fields: spans are wizard-only.
      if (!saveError && selectedContainer && containerDirty) {
        const cRes = await configureContainer({
          container_uuid: selectedContainer.container_uuid,
          display_label: cLabel.trim(), // "" deliberately clears
          ignored: !!cIgnored,
        });
        if (cRes.status !== 200) {
          cError = cRes.error || `Saving the container failed (HTTP ${cRes.status}).`;
        }
      }
      if (!saveError && !cError) {
        onDataChanged(); // parent refresh: labels, colour, spans, flags
        onToggleEdit(); // a successful save ends the edit session (modal parity)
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
      <button
        class="icon-btn"
        title={side === 'left' ? 'Move the panel to the right' : 'Move the panel to the left'}
        aria-label="Flip the panel side"
        onclick={onFlipSide}><MaskedIcon name="reflection" size="1em" /></button>
      <button class="icon-btn" title="Finish editing (closes the panel)" aria-label="Close" onclick={onToggleEdit}><MaskedIcon name="close" size="1em" /></button>
    </div>
  </header>

  <div class="sidebar-content">
    <!-- 1. Grid & containers — the selected container's editor.
         TOP of the panel on purpose: this is what
         changes from one container to the next as the user works the zoomed
         canvas; the shelf-level fields below rarely change per session. -->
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
            <input
              type="checkbox"
              id="batch-ignored"
              bind:checked={batchIgnoreChecked}
              onchange={onBatchIgnoreToggle}
              disabled={batchBusy || !batchIgnorable}
            />
            <span>Turn these cells off (reserve as whitespace)</span>
          </label>
          {#if batchError}
            <p class="form-error">{batchError}</p>
          {/if}
          <div class="batch-actions">
            <button class="btn" onclick={() => (batchModal = 'move')} disabled={batchBusy || batchResidents === 0}>
              Batch Move Books
            </button>
            <button class="btn btn-primary" onclick={() => (batchModal = 'inbox')} disabled={batchBusy || batchResidents === 0}>
              Send to Inbox
            </button>
            <button class="btn btn-secondary" onclick={onClearSelection} disabled={batchBusy}>
              Clear selection
            </button>
          </div>
        </div>
      {:else if selectedContainer}
        <div class="container-edit">
          <p class="container-edit-title">
            {selectedContainer.display_label || selectedContainer.container_uuid}
            {cIgnored ? ' · turned off' : ''}
          </p>
          {#if coveringSpanner}
            <p class="chip chip-warn">
              This cell is part of the span of {coveringSpanner.display_label || coveringSpanner.container_uuid} — spans are defined in the New Shelf wizard.
            </p>
          {/if}
          <label for="container-label">Label
            <input
              id="container-label"
              type="text"
              bind:value={cLabel}
              spellcheck="false"
              placeholder="e.g. C-1"
            />
          </label>
          <label class="ignore-row">
            <input
              type="checkbox"
              id="container-ignored"
              bind:checked={cIgnored}
              onchange={onIgnoreToggle}
            />
            <span>Turn this cell off (reserve as whitespace)</span>
          </label>
          {#if containerResidents > 0 && !decisionOpen}
            <p class="form-help form-help--shelf-sidebar">
              {containerResidents} book{containerResidents === 1 ? '' : 's'} rest here — turning the cell off asks what happens to {containerResidents === 1 ? 'it' : 'them'}.
            </p>
          {/if}
          {#if cError}<p class="form-error">{cError}</p>{/if}
        </div>
      {:else}
        <p class="form-help form-help--shelf-sidebar">Select a container on the canvas to edit its label and availability.</p>
      {/if}
    </section>

    <!-- 2. Reference photo -->
    <section class="form-section">
      <h4>Reference photo</h4>
      <div class="photo-row">
        {#if imageURL}
          {#if photoPreviewBroken}
            <div class="photo-preview photo-preview--shelf-sidebar photo-broken">⚠ Preview unavailable in this browser</div>
          {:else}
            <img
              class="photo-preview photo-preview--shelf-sidebar"
              src={imageURL}
              alt="Shelf reference photo"
              onerror={() => (photoPreviewBroken = true)}
            />
          {/if}
        {:else}
          <div
            class="photo-preview photo-preview--shelf-sidebar photo-empty"
            role="button"
            tabindex="0"
            title="Click or drop a photo here to upload"
            aria-label="Upload a reference photo"
            onclick={() => photoInputRef?.click()}
            onkeydown={(e) => {
              if (e.key === 'Enter' || e.key === ' ') {
                e.preventDefault();
                photoInputRef?.click();
              }
            }}
            ondragover={(e) => e.preventDefault()}
            ondrop={handlePhotoDrop}>
            <!-- Dashed 10 px / 1.5 px outline: an SVG rect (a CSS border
                 can't control dash spacing), inset by half the stroke so it
                 sits inside the frame; geometry in CSS px (no viewBox). -->
            {#if !photoBusy}
              <svg class="photo-dashed-frame" aria-hidden="true">
                <rect
                  x="0.75"
                  y="0.75"
                  width="calc(100% - 1.5px)"
                  height="calc(100% - 1.5px)"
                  rx="10"
                />
              </svg>
            {/if}
            <img
              src="/icons/photo-placeholder.svg"
              alt=""
              class="photo-placeholder-icon"
              width="128"
              height="128"
            />
            <span>{photoBusy ? 'Uploading…' : 'No photo yet — click here or drop one here to upload'}</span>
          </div>
        {/if}
        <div class="photo-actions">
          <input
            type="file"
            accept="image/png,image/jpeg,image/heic,image/webp"
            class="hidden-file-input"
            bind:this={photoInputRef}
            onchange={handlePhotoFile}
          />
          <button class="btn" onclick={() => photoInputRef?.click()} disabled={photoBusy}>
            {imageURL ? 'Replace Photo' : 'Upload Photo'}
          </button>
          <button class="btn btn-danger btn-danger--shelf-sidebar" onclick={handlePhotoDelete} disabled={!imageURL || photoBusy}>
            Delete Photo
          </button>
          {#if photoBusy}<span class="busy">Working…</span>{/if}
        </div>
      </div>
      {#if photoError}<p class="form-error">{photoError}</p>{/if}
      <p class="form-help form-help--shelf-sidebar">
        Shown behind the shelf on the canvas while Edit Shelves is on. PNG, JPEG, HEIC or WEBP, up to 10MB.
      </p>
    </section>

    <!-- 3. Letter (with the live-availability chip) -->
    <section class="form-section">
      <label for="edit-letter">Letter</label>
      <div class="letter-row">
        <input
          id="edit-letter"
          type="text"
          bind:value={letter}
          maxlength="4"
          autocomplete="off"
          spellcheck="false"
          oninput={() => (letter = (letter || '').toUpperCase())}
        />
      </div>
      <!-- The ✓/✕ rides INSIDE the chip below (right-anchored) rather than
           beside the input — beside the input it overflowed the 320px panel
           and forced a few pixels of horizontal scroll. -->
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

    <!-- 4. Description -->
    <section class="form-section">
      <label for="edit-description">Description</label>
      <input id="edit-description" type="text" bind:value={description} placeholder="e.g. Brown Bekant — Den" />
      <p class="form-help form-help--shelf-sidebar">Shown in the shelf label above the canvas rect, the tabs, and the legend.</p>
    </section>

    <!-- 5. Canvas colour -->
    <section class="form-section">
      <label for="edit-hex">Canvas colour</label>
      <div class="colour-row">
        <input type="color" bind:value={fillColour} class="colour-swatch" aria-label="Colour picker" />
        <input id="edit-hex" type="text" class="hex-input" bind:value={hexText} oninput={onHexText} spellcheck="false" />
      </div>
    </section>

    <!-- 6. Physical dimensions -->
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
    <!-- Delete lives at the panel's bottom edge, OUT of the form flow: it
         acts on the whole shelf, and the danger tint keeps it visually
         separate from the save path. -->
    <button
      class="btn btn-danger-tinted"
      onclick={openDelete}
      disabled={saving || photoBusy || deleteBusy}>
      Delete Shelf
    </button>
    <button
      class="btn btn-primary btn-primary--shelf-sidebar"
      onclick={handleSave}
      disabled={saving || photoBusy || (!shelfDirty && !containerDirty)}>
      {saving ? 'Saving…' : 'Save Changes'}
    </button>
  </footer>
</aside>

<!-- Delete Shelf: single modal, two stages (the affordance moved here from
     the shelf tabs). Stage 1 explains what the delete does — including the
     resident books the server re-homes to the Inbox; stage 2 is the final,
     cannot-be-undone confirmation with the solid red button. -->
{#if deleteStage > 0 && shelf}
  <div class="delete-overlay shelf-sidebar" role="presentation" onclick={cancelDelete}>
    <div
      class="delete-modal"
      bind:this={deleteModalEl}
      role="dialog"
      aria-modal="true"
      aria-label="Delete shelf confirmation"
      tabindex="-1"
      onclick={(e) => e.stopPropagation()}
    >
      {#if deleteStage === 1}
        <h3>Delete shelf {shelf.letter || ''}</h3>
        <p>
          This permanently deletes this shelf and its {shelfContainerCount} container{shelfContainerCount === 1 ? '' : 's'}, including all of their LED mappings.
        </p>
        {#if rehomeCount > 0}
          <p class="delete-warning">
            {rehomeCount} book{rehomeCount === 1 ? '' : 's'} currently shelved here will be moved back to the Inbox for you to re-shelve.
          </p>
        {:else}
          <p>No books are currently shelved here.</p>
        {/if}
        {#if deleteError}
          <p class="form-error">{deleteError}</p>
        {/if}
        <div class="delete-actions">
          <button class="btn btn-secondary" onclick={cancelDelete} disabled={deleteBusy}>Cancel</button>
          <button class="btn btn-danger-tinted" onclick={advanceDelete} disabled={deleteBusy}>Delete Shelf</button>
        </div>
      {:else}
        <h3>Delete shelf {shelf.letter || ''}? This cannot be undone.</h3>
        <p>
          The shelf, its {shelfContainerCount} container{shelfContainerCount === 1 ? '' : 's'}, and all LED mappings will be permanently deleted.
        </p>
        {#if rehomeCount > 0}
          <p class="delete-warning">
            {rehomeCount} book{rehomeCount === 1 ? '' : 's'} shelved here will be moved back to the Inbox.
          </p>
        {/if}
        {#if deleteError}
          <p class="form-error">{deleteError}</p>
        {/if}
        <div class="delete-actions">
          <button class="btn btn-secondary" onclick={cancelDelete} disabled={deleteBusy}>Keep Shelf</button>
          <button class="btn btn-danger btn-danger--shelf-sidebar" onclick={confirmDelete} disabled={deleteBusy}>
            {deleteBusy ? 'Deleting…' : 'Yes, Delete Shelf'}
          </button>
        </div>
      {/if}
    </div>
  </div>
{/if}

<!-- The ignore decision modal (a full-viewport overlay like the delete
     modal above): the ShelfSidebar opens it when an occupied cell is being
     turned off. -->
{#if decisionOpen && selectedContainer}
  <IgnoreDecisionModal
    container={selectedContainer}
    residents={residentBooks}
    {destinations}
    onResolved={handleDecisionResolved}
    onCancelled={handleDecisionCancel}
  />
{/if}

<!-- The batch modals (the multi-selection): the same full-viewport overlay
     pattern; the [Batch Move Books] / [Send to Inbox] buttons and the
     "Turn these cells off" checkbox open them from the batch block. -->
{#if batchModal && selectedContainers.length > 1}
  <BatchContainerModal
    mode={batchModal}
    containers={selectedContainers}
    residents={batchResidentBooks}
    destinations={batchDestinations}
    onResolved={handleBatchResolved}
    onCancelled={handleBatchCancelled}
  />
{/if}

<style>
  /* Kept scoped: bare element/attribute selectors must stay component-scoped. */
button[disabled] {
    opacity: 0.45;
    cursor: not-allowed;
}

</style>

