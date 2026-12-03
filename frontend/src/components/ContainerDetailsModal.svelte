<!-- Container Details Modal -->
<script>
  import './ContainerDetailsModal.css';
  import { onMount } from 'svelte';
  import MaskedIcon from './icons/MaskedIcon.svelte';
  import { 
    listBooks, 
    listLEDControllers, 
    getLEDMappingsByContainer,
    saveLEDMapping,
    updateLEDMapping,
    deleteLEDMapping,
    updateContainerDimensions,
    locateContainer
  } from '../lib/api.js';
  import LEDStripWizard from './LEDStripWizard.svelte';
  import ContainerCanvas from './ContainerCanvas.svelte';
  import EditLEDStripModal from './EditLEDStripModal.svelte';
  import BookModal from './BookModal.svelte';
  import ContainerSettings from './container-details/ContainerSettings.svelte';
  import LEDSettings from './container-details/LEDSettings.svelte';
  import { trapFocus } from '../lib/focus-trap.js';

  // containers — the parent's full container list (ShelvesCanvas passes
  // its own `containers` prop). Used only for the auto-switch below: when
  // the user moves a book to a different container, the modal follows the
  // book to its new home. Parents that don't pass it keep the old behaviour
  // (the modal simply can't follow a move it doesn't know the target of).
  let { container = $bindable(null), containers = [], onClose = () => {}, navigate = () => {}, onDataChanged = () => {} } = $props();

  // The cells this container's span absorbs — for the
  // canvas's ghost subdivision: same-shelf siblings whose ORIGIN cell sits
  // inside the span extent (the backend's containerCovers rule; a
  // partially-spanned sibling counts), each reported RELATIVE to the span
  // origin with its recorded size. The origin itself is excluded; a 1×1
  // container yields []. (Parents that don't pass `containers` — none in the
  // app today — simply get no subdivision.)
  const coveredCells = $derived.by(() => {
    if (!container) return [];
    const sr = Math.max(1, Number(container.span_rows) || 1);
    const sc = Math.max(1, Number(container.span_cols) || 1);
    if (sr === 1 && sc === 1) return [];
    const shelfUUID = container.belongs_to_shelf;
    const r0 = Number(container.grid_row) || 0;
    const c0 = Number(container.grid_column) || 0;
    const out = [];
    for (const sib of containers || []) {
      if (!sib || sib.container_uuid === container.container_uuid) continue;
      if (sib.belongs_to_shelf !== shelfUUID) continue;
      const r = Number(sib.grid_row) || 0;
      const c = Number(sib.grid_column) || 0;
      if (r < r0 || r >= r0 + sr || c < c0 || c >= c0 + sc) continue;
      out.push({
        row: r - r0,
        col: c - c0,
        label: sib.display_label,
        w: sib.width > 0 ? sib.width : 0,
        h: sib.height > 0 ? sib.height : 0,
      });
    }
    out.sort((a, b) => a.row - b.row || a.col - b.col);
    return out;
  });

  // Modal state
  let showWizard = $state(false);

  // Smartphone breakpoint — matches the @media (max-width: 600px) query below.
  // The editor canvas is 700px tall on desktop and 350px tall on mobile.
  let isMobile = $state(window.matchMedia('(max-width: 600px)').matches);

  function handleViewportChange(e) {
    isMobile = e.matches;
  }

  // Wide containers (wider than tall) reserve a top band in the canvas
  // equal to the top-left summary overlay's text height (~60 px: the name,
  // description and dimension lines): their rect — fitted against the short
  // edge — would otherwise rise into that text. The band grows the canvas
  // height by the same amount, so the rect keeps its size and simply shifts
  // down clear of the overlay. Square/tall containers (and the mobile
  // bottom sheet, whose overlay is hidden) leave the overlay clear already
  // and keep the centred layout (band 0).
  const canvasTopInset = $derived(
    !isMobile && container && (container.width || 0) > (container.height || 0) ? 60 : 0
  );

  // Dynamic canvas height: fits the container's aspect ratio so wide
  // compartments (e.g. D-3) don't waste vertical space. The canvas width is
  // the modal's content area (~560px desktop); the height follows the ratio,
  // plus the top band for wide containers (it cancels the canvas's reserved
  // top padding, so the rect keeps the same size). Clamped to 200–700px
  // desktop, 150–350px mobile, THEN the band is added.
  const dynamicCanvasHeight = $derived.by(() => {
    if (!container) return (isMobile ? 350 : 700) + canvasTopInset;
    const w = container.width || 300;
    const h = container.height || 200;
    const baseW = isMobile ? 340 : 560;
    const ratio = h / w;
    const unclamped = baseW * ratio;
    if (isMobile) return Math.round(Math.min(350, Math.max(150, unclamped))) + canvasTopInset;
    return Math.round(Math.min(700, Math.max(200, unclamped))) + canvasTopInset;
  });

  // Trap keyboard focus while this modal is mounted (it is only mounted while
  // open). Tab / Shift+Tab cycle within, including the ✕ close button; focus
  // returns to the trigger element on close.
  let modalEl = $state(null);
  $effect(() => {
    const el = modalEl;
    if (el) return trapFocus(el);
  });

  // --- Smartphone portrait: top-edge height resize ---
  // On a portrait phone the panel is a bottom-anchored sheet (the mobile CSS
  // docks it to the bottom edge), so it gets a grip along the top edge
  // (rendered only while isMobile): drag the pointer DOWN to shrink the sheet
  // from its top edge — steadily revealing the canvas ABOVE it — UP to grow
  // it back, like a floating card whose bottom is pinned to the screen.
  //
  // `modalHeightPx` is deliberately a plain (non-reactive) value written
  // straight to the element's style — 60–120 Hz pointermove events must not
  // trigger Svelte re-renders.
  const MIN_PANEL_HEIGHT = 140; // header + grip + a sliver of content
  let modalHeightPx = null;
  let resizeDrag = null; // { startY, startHeight, el } while the grip is held

  function applyPanelHeight() {
    if (!modalEl) return;
    modalEl.style.height = modalHeightPx == null ? '' : `${modalHeightPx}px`;
  }

  function startResize(e) {
    e.preventDefault();
    const el = e.currentTarget;
    if (typeof el.setPointerCapture === 'function') {
      try { el.setPointerCapture(e.pointerId); } catch { /* jsdom */ }
    }
    resizeDrag = {
      startY: e.clientY,
      startHeight: modalHeightPx ?? modalEl?.getBoundingClientRect().height ?? 0,
      el,
    };
  }

  function moveResize(e) {
    if (!resizeDrag) return;
    // The top edge follows the pointer: pointer moves down → panel shrinks.
    const delta = e.clientY - resizeDrag.startY;
    const cap = Math.round(window.innerHeight * 0.92); // ~ the modal's 90vh max-height
    modalHeightPx = Math.min(Math.max(resizeDrag.startHeight - delta, MIN_PANEL_HEIGHT), cap);
    applyPanelHeight();
  }

  function endResize(e) {
    if (!resizeDrag) return;
    if (typeof resizeDrag.el.releasePointerCapture === 'function') {
      try { resizeDrag.el.releasePointerCapture(e.pointerId); } catch { /* jsdom */ }
    }
    resizeDrag = null;
  }

  function resetPanelHeight() {
    modalHeightPx = null;
    applyPanelHeight();
  }

  // Data state
  let books = $state([]);
  let ledMappings = $state([]);
  let controllers = $state([]);
  let loading = $state(true);

  // The dataset (books + LED mappings + controllers) is per-container. The
  // first container loads on mount; every later switch (the auto-follow
  // below) reloads through the effect. `loadedFor` dedupes the two.
  let loadedFor = $state(null);

  onMount(async () => {
    if (!container) return;
    loadedFor = container.container_uuid;
    await loadData();
  });

  $effect(() => {
    const uuid = container?.container_uuid;
    if (!uuid || loadedFor === null || uuid === loadedFor) return;
    loadedFor = uuid;
    void loadData();
  });

  onMount(() => {
    const mq = window.matchMedia('(max-width: 600px)');
    mq.addEventListener('change', handleViewportChange);
    return () => mq.removeEventListener('change', handleViewportChange);
  });

  async function loadData() {
    loading = true;
    try {
      // Load books in this container. Books that are no longer checked in
      // (or missing) but still located here are included — the canvas draws
      // them at 50% opacity so their reserved width stays visible.
      const booksResult = await listBooks();
      if (booksResult.success) {
        books = booksResult.data.filter(b => b.last_location === container.container_uuid);
      }

      // Load LED mappings for this container
      const mappingsResult = await getLEDMappingsByContainer(container.container_uuid);
      if (mappingsResult.success) {
        ledMappings = mappingsResult.data || [];
      }

      // Load LED controllers
      const ctrlResult = await listLEDControllers();
      if (ctrlResult.success) {
        controllers = ctrlResult.data || [];
      }
    } catch (err) {
      console.error('Failed to load container details:', err);
    } finally {
      loading = false;
    }
  }

  function openWizard() {
    showWizard = true;
  }

  async function handleWizardComplete(mapping) {
    showWizard = false;
    try {
      const result = await saveLEDMapping(mapping);
      if (result.success) {
        // Reload mappings list
        const mappingsResult = await getLEDMappingsByContainer(container.container_uuid);
        if (mappingsResult.success) {
          ledMappings = mappingsResult.data || [];
        }
      } else {
        alert('Sorry, LED mapping failed to save: ' + (result.error || 'Unknown error'));
      }
    } catch (err) {
      alert('Sorry, LED mapping failed to save.');
    }
  }

  function handleWizardCancel() {
    showWizard = false;
  }

  // --- Top-left container summary overlay (click-to-edit) ---
  // editingField: null | 'description' | 'width' | 'height' | 'depth'
  let editingField = $state(null);
  let editValue = $state('');
  let fieldWrapEl = $state(null);

  // While a field input is open, Tab / Shift+Tab cycle only through the input
  // and its confirm/cancel buttons; focus returns to the trigger on close.
  $effect(() => {
    const el = fieldWrapEl;
    if (editingField && el) {
      el.querySelector('input')?.focus();
      return trapFocus(el);
    }
  });

  function startEditField(field) {
    if (!container || savingField) return;
    const current = field === 'description'
      ? (container.description || '')
      : String(container[field] ?? '');
    editValue = current;
    editingField = field;
  }

  function cancelFieldEdit() {
    editingField = null;
  }

  let savingField = $state(false);

  async function confirmFieldEdit() {
    if (!container || savingField || !editingField) return;
    const field = editingField;
    const payload = { container_uuid: container.container_uuid };

    if (field === 'description') {
      payload.description = editValue.trim();
    } else {
      const v = parseFloat(editValue);
      if (!isFinite(v) || v <= 0) {
        cancelFieldEdit();
        return;
      }
      payload[field] = v;
    }

    savingField = true;
    try {
      const result = await updateContainerDimensions(payload);
      if (result.success) {
        // Mutate the container in place — the modal template and the canvas
        // (ContainerCanvas's $effect reads these fields) both re-render.
        container[field] = payload[field];
      } else {
        alert('Sorry, container failed to update: ' + (result.error || 'Unknown error'));
      }
    } catch (err) {
      console.error('Sorry, container failed to update:', err);
      alert('Sorry, container failed to update.');
    } finally {
      savingField = false;
      editingField = null;
    }
  }

  // Enter = confirm, Escape = cancel. Escape is stopped here so it does not
  // bubble up to the modal-level close handler.
  function onFieldKeydown(e) {
    if (e.key === 'Enter') {
      e.preventDefault();
      confirmFieldEdit();
    } else if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      cancelFieldEdit();
    }
  }

  // --- Space / fit panel: effective (canvas-adjusted) dimensions ---
  // The Adjusted-row inputs live in the ContainerSettings child; the
  // parent keeps the pending values here (bound into the child) so the
  // canvas' drag/resize commits below can push them through.
  let adjW = $state('');
  let adjH = $state('');

  // --- ContainerCanvas: virtual rect editing (drag / resize on the canvas) ---
  // The canvas component instance, for its public refreshContainer() method
  // (Svelte 5 in-place mutations don't re-trigger its $effect).
  let canvasRef = $state(null);

  // The canvas commits the clamped mm geometry after every drag/resize of the
  // virtual (canvas-adjusted) rect, having mutated the shared `container`
  // object in place. This commit is an
  // UNSAVED ("dirty") state — NOT a save: we only sync the Adjusted-row inputs
  // (in-place mutations don't re-run the $effect) and refresh the canvas. The
  // values persist when the user clicks "Save adjusted dimensions" (which is
  // what the dirty state turns green). Closing the modal without saving
  // rolls the mutation back: the parent's close handler re-runs loadData()
  // with fresh API values.
  function handleContainerChange(fields) {
    if (!container) return;
    if (fields.adjustedWidthMM != null) adjW = String(fields.adjustedWidthMM);
    if (fields.adjustedHeightMM != null) adjH = String(fields.adjustedHeightMM);
    canvasRef?.refreshContainer?.();
  }

  // --- LED Strip visual editor handlers ---
  function withMapping(list, m) {
    return list.map(x => (x.mapping_uuid === m.mapping_uuid) ? { ...x, ...m } : x);
  }

  // Live display sync from the canvas (no DB write yet)
  function handleMappingChange(m) {
    ledMappings = withMapping(ledMappings, m);
  }

  // Persist an edited strip to the database. `silent` suppresses the alert
  // (the EditLEDStrip modal shows its own error banner); returns a success
  // bool so the modal can decide whether to close.
  async function handleMappingSave(m, silent = false) {
    try {
      // GOTCHA: this payload is hand-built from the modal's object — the Edit
      // modal's fields that are NOT listed here are silently dropped on save
      // (the server then keeps its stored values, so the edit appears to
      // "reset"). When the modal gains a field, add it here too.
      const result = await updateLEDMapping({
        mapping_uuid: m.mapping_uuid,
        container_uuid: m.container_uuid || m.belongs_to_container,
        controller_uuid: m.controller_uuid,
        pixel_start: m.pixel_start,
        pixel_end: m.pixel_end,
        position: m.position,
        layout: m.layout,
        order_index: m.order_index,
        pixel_pitch_mm: m.pixel_pitch_mm,
        strip_width_mm: m.strip_width_mm,
        strip_height_mm: m.strip_height_mm,
        strip_length_mm: m.strip_length_mm,
        // The densities: the modal sends 0 for a blanked field, and the
        // server's > 0 guard keeps the stored value in that case.
        leds_per_m: m.leds_per_m,
        px_per_m: m.px_per_m,
        mount_offset_x: m.mount_offset_x,
        mount_offset_y: m.mount_offset_y,
      });
      if (result.success && result.data) {
        ledMappings = withMapping(ledMappings, result.data);
        return true;
      }
      if (!silent) alert('Sorry, LED strip failed to save: ' + (result.error || 'Unknown error'));
      return false;
    } catch (err) {
      if (!silent) alert('Sorry, LED strip failed to save.');
      return false;
    }
  }

  // Delete a mapping (the Edit LED Strip modal's "Delete this mapping"). The
  // modal owns the two-stage confirm + its own error banner; this performs the
  // delete and prunes the local list. Returns a success bool so the modal can
  // decide whether to close.
  async function handleMappingDelete(m) {
    if (!m?.mapping_uuid) return false;
    try {
      const result = await deleteLEDMapping(m.mapping_uuid);
      if (result.success) {
        ledMappings = ledMappings.filter((x) => x.mapping_uuid !== m.mapping_uuid);
        return true;
      }
      return false;
    } catch (err) {
      console.error('Sorry, the LED strip failed to delete:', err);
      return false;
    }
  }

  // --- EditLEDStrip modal (per-strip numeric editor) ---
  // Opened from the ✎ on a mapping card, or by re-clicking a selected strip
  // on the canvas (the canvas' onEditRequest callback).
  let editStripOpen = $state(false);
  let editStripMapping = $state(null);

  function openEditStrip(m) {
    if (!m) return;
    editStripMapping = m;
    editStripOpen = true;
  }

  // The modal closes itself on save success / cancel / ✕ / overlay click;
  // drop the reference once it's closed so it unmounts.
  $effect(() => {
    if (!editStripOpen && editStripMapping) editStripMapping = null;
  });

  // The modal shows the strip's controller name + pixel-count ceiling when the
  // controller is known (it is — the wizard loads the same list).
  function controllerFor(mapping) {
    if (!mapping) return null;
    return controllers.find((c) => c.controller_uuid === mapping.controller_uuid) || null;
  }

  // --- Book spine click → Edit Book modal (nested above this modal) ---
  let bookModalData = $state(null);

  function handleBookClick(book) {
    bookModalData = { ...book };
  }

  async function reloadBooks() {
    if (!container) return;
    try {
      const r = await listBooks();
      if (r.success) {
        books = r.data.filter(b => b.last_location === container.container_uuid);
      }
    } catch (err) {
      console.error('Sorry, books failed to reload:', err);
    }
  }

  function handleBookSaved() {
    // If the user re-homed the book (the location field, or a fit-suggestion
    // chip from the Edit Book modal), follow it: switch this modal to the
    // book's new container — the effect above reloads the whole dataset for
    // it (books, LED mappings, controllers). `data` is the server's updated
    // book at this point (BookModal sets it before onSaved), so
    // `last_location` is the NEW home.
    const movedTo = bookModalData?.last_location;
    if (movedTo && container && movedTo !== container.container_uuid) {
      const next = (containers || []).find((c) => c.container_uuid === movedTo);
      if (next) {
        container = next;
        return;
      }
    }
    reloadBooks();
  }

  function handleBookDeleted() {
    reloadBooks();
  }

  // Trigger the container's WLED locate animation (flashing orange)
  async function handleLocateContainer() {
    if (!container) return;
    try {
      await locateContainer(container.container_uuid);
    } catch (err) {
      console.error('Sorry, Locate failed:', err);
    }
  }

  // Handle keyboard events (Escape to close)
  function handleKeydown(e) {
    // While a field input is open, Escape cancels the input (handled in the
    // input's own keydown); while the BookModal is open, its own handler
    // closes it. Neither case closes this modal.
    // The EditLEDStrip modal owns its own Escape handling (it stops
    // propagation), but guard here too in case focus is outside its DOM.
    if (e.key === 'Escape' && !showWizard && !editingField && !bookModalData && !editStripOpen) {
      onClose();
    }
  }

  onMount(() => {
    window.addEventListener('keydown', handleKeydown);
    return () => window.removeEventListener('keydown', handleKeydown);
  });
</script>

<div class="modal-overlay modal-overlay--container-details-modal" onclick={(e) => { if (e.target === e.currentTarget && !showWizard && !editStripOpen) onClose(); }}>
  <div class="container-modal" bind:this={modalEl} role="dialog" aria-label="Container details" tabindex="-1">
    <!-- Smartphone portrait: top-edge grip — drag to resize the panel's height
         (reveal / cover the canvas behind it). -->
    {#if isMobile}
    <div
      class="panel-resize-handle"
      role="separator"
      aria-orientation="horizontal"
      aria-label="Drag to resize the panel"
      title="Drag to resize (double-click to reset)"
      onpointerdown={startResize}
      onpointermove={moveResize}
      onpointerup={endResize}
      onpointercancel={endResize}
      ondblclick={resetPanelHeight}>
      <span class="panel-resize-grip" aria-hidden="true"></span>
    </div>
    {/if}

    <!-- Header -->
    <div class="modal-header modal-header--container-details-modal">
      <div class="modal-header-text modal-header-text--container-details-modal">
        <h3>Library Container: {container?.display_label || 'Container'}</h3>
        {#if container?.usage}
          <div class="space-usage">
            {container.usage.book_count} book{container.usage.book_count === 1 ? '' : 's'} in this container
            · {Math.round(container.usage.used_width_mm)}mm reserved
            · {Math.round(container.usage.available_width_mm)}mm free of {Math.round(container.usage.effective_width_mm)}mm
          </div>
        {/if}
      </div>
      <button class="close-btn close-btn--container-details-modal" aria-label="Close" onclick={onClose}><MaskedIcon name="close" size="1em" /></button>
    </div>

    <!-- Content (single page: canvas → mapping cards → actions → books) -->
    <div class="modal-content">
      {#if loading}
        <div class="loading-state loading-state--container-details-modal">Loading...</div>
      {:else}
        <div class="modal-page">
          <!-- Visual editor: container rect + LED strips (drag / resize / rotate) -->
          {#if container}
            <div class="led-editor-wrap">
              <!-- Top-left summary: name (fixed), description + W/H/D (click to edit). -->
              <div class="container-overlay">
                <div class="ov-name">{container.display_label || 'Container'}</div>

                {#if editingField === 'description'}
                  <span class="ov-field" bind:this={fieldWrapEl}>
                    <input
                      type="text"
                      placeholder="Description"
                      value={editValue}
                      oninput={(e) => (editValue = e.target.value)}
                      onkeydown={onFieldKeydown}
                    />
                    <button class="ov-btn ov-confirm" title="Confirm" onclick={confirmFieldEdit}><MaskedIcon name="check" size="12px" /></button>
                    <button class="ov-btn ov-cancel" title="Cancel" onclick={cancelFieldEdit}><MaskedIcon name="close" size="12px" /></button>
                  </span>
                {:else}
                  <button
                    class="ov-desc {container.description ? '' : 'placeholder'}"
                    title="Click here to edit the description"
                    onclick={() => startEditField('description')}
                  >
                    {container.description || 'Click here to add a description'}
                  </button>
                {/if}

                <div class="ov-dims">
                  {#each ['width', 'height', 'depth'] as field, i (field)}
                    {#if i > 0}<span class="ov-sep">×</span>{/if}
                    {#if editingField === field}
                      <span class="ov-field" bind:this={fieldWrapEl}>
                        <input
                          type="number"
                          min="1"
                          value={editValue}
                          oninput={(e) => (editValue = e.target.value)}
                          onkeydown={onFieldKeydown}
                        />
                        <button class="ov-btn ov-confirm" title="Confirm" onclick={confirmFieldEdit}><MaskedIcon name="check" size="12px" /></button>
                        <button class="ov-btn ov-cancel" title="Cancel" onclick={cancelFieldEdit}><MaskedIcon name="close" size="12px" /></button>
                      </span>
                    {:else}
                      <button class="ov-dim" title="Click to edit" onclick={() => startEditField(field)}>
                        {container[field] ? `${container[field]}mm` : '—'} {field[0].toUpperCase()}
                      </button>
                    {/if}
                  {/each}
                </div>
              </div>

              <ContainerCanvas
                bind:this={canvasRef}
                {container}
                coveredCells={coveredCells}
                mappings={ledMappings}
                books={books}
                onMappingChange={handleMappingChange}
                onMappingSave={handleMappingSave}
                onEditRequest={openEditStrip}
                onLocate={handleLocateContainer}
                onBookClick={handleBookClick}
                onContainerChange={handleContainerChange}
                canvasHeight={dynamicCanvasHeight}
                topInset={canvasTopInset}
              />
            </div>
          {/if}

          <!-- Container Settings, LED Settings and the help text — ONE
               accordion: three collapsible sections, each in the thin
               "Need help?" idiom (top divider line, plain summary, no card). -->
          {#if container}
            <div class="settings-accordion">
              <ContainerSettings
                bind:container
                bind:adjW
                bind:adjH
                onDataChanged={onDataChanged}
                onLoadData={loadData}
                canvasRef={canvasRef}
              />

                <!-- LED Settings (the mappings list + Add / Locate buttons) -->
              <LEDSettings
                {container}
                {ledMappings}
                {controllers}
                onOpenWizard={openWizard}
                onLocate={handleLocateContainer}
                onEditRequest={openEditStrip}
              />

                <details class="accordion-section">
                  <summary>Need help? In SimpleLibrary…</summary>
                  <ul>
                    <li>A <em>shelf</em> is a piece of furniture, such as a standalone bookshelf unit, or built-in (cabinetry) bookshelves, or similar storage that you're using to store your book library.</li>
                    <li>A <em>shelf</em> usually has multiple <em>containers</em>.</li>
                    <li>A <em>container</em> is a section or continuous single surface of your <em>shelf</em> that you store your books on.</li>
                    <li>Usually, multiple containers <em>belong</em> to one shelf.</li>
                    <li>Your library usually has one or more shelves.</li>
                    <li>"Physical dimensions" are the measurements of your real-world container, in millimetres.</li>
                    <li>"Adjusted dimensions" refers to a feature to create a <em>virtual adjustment</em> within the container, which the system will then use to calculate space available for storing your books.</li>
                    <li>An virtual adjustment is always smaller than the container.</li>
                  </ul>
                </details>
            </div>
          {/if}

          <!-- Books in this container -->
          {#if books.length === 0}
            <p class="empty-state empty-state--container-details-modal">
              No books currently checked in to this container.<br />
              Need to assign a book here?
              <a
                class="inbox-link"
                href="#"
                onclick={(e) => {
                  e.preventDefault();
                  navigate('inbox');
                }}
              >Go to the Inbox.</a>
            </p>
          {:else}
            <div class="books-list">
              <div class="books-heading">Books in this container:</div>
              {#each books as book (book.book_uuid)}
                <div
                  class="book-row book-row--container-details-modal"
                  role="button"
                  tabindex="0"
                  title="Open this book's details"
                  onclick={() => handleBookClick(book)}
                  onkeydown={(e) => {
                    if (e.key === 'Enter' || e.key === ' ') {
                      e.preventDefault();
                      handleBookClick(book);
                    }
                  }}
                >
                  {#if book.cover_url}
                    <img src={book.cover_url} alt={book.title} class="cover-thumb cover-thumb--container-details-modal" />
                  {:else}
                    <div class="cover-placeholder cover-placeholder--container-details-modal">No Cover</div>
                  {/if}
                  <div class="book-info">
                    <h4>{book.title || 'Unknown Title'}</h4>
                    <p class="authors authors--container-details-modal">{book.authors || '—'}</p>
                  </div>
                </div>
              {/each}
            </div>
          {/if}
        </div>
      {/if}
    </div>

    <!-- Edit Book modal, nested above this one (book spine click on canvas). -->
    {#if bookModalData}
      <BookModal
        mode="edit-book"
        bind:data={bookModalData}
        onSaved={handleBookSaved}
        onDelete={handleBookDeleted}
      />
    {/if}

    <!-- LED Strip Wizard (a standard medium modal floating above this one;
         clicking the blurred backdrop dismisses it) -->
    {#if showWizard}
      <div class="wizard-overlay" onclick={(e) => { if (e.target === e.currentTarget) handleWizardCancel(); }}>
        <LEDStripWizard 
          {container} 
          {controllers} 
          containers 
          onCompleted={handleWizardComplete}
          onCancelled={handleWizardCancel}
        />
      </div>
    {/if}

    <!-- EditLEDStrip modal (per-strip numeric editor; floats above this modal) -->
    {#if editStripMapping}
      <EditLEDStripModal
        mapping={editStripMapping}
        controller={controllerFor(editStripMapping)}
        container={container}
        bind:open={editStripOpen}
        onSave={(m) => handleMappingSave(m, true)}
        onCancel={() => { editStripOpen = false; }}
        onDelete={() => handleMappingDelete(editStripMapping)}
      />
    {/if}

  </div>
</div>


