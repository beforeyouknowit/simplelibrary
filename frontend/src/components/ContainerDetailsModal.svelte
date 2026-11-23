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
    updateCanvasPosition,
    updateContainerResetAdjusted,
    listContainers,
    locateContainer,
    configureContainer
  } from '../lib/api.js';
  import LEDStripWizard from './LEDStripWizard.svelte';
  import ContainerCanvas from './ContainerCanvas.svelte';
  import EditLEDStripModal from './EditLEDStripModal.svelte';
  import BookModal from './BookModal.svelte';
  import { trapFocus } from '../lib/focus-trap.js';
  import { wledControllerStatus } from '../lib/stores.js';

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
  // Physical size is edited via the click-to-edit overlay; the *effective* size
  // (canvas-adjusted, falling back to physical) is what the fit-check uses. These
  // inputs set the adjusted size here, and "Reset adjusted to physical" clears it (the
  // Shelves canvas does the same thing when you drag-resize a container).
  let adjW = $state('');
  let adjH = $state('');
  let savingAdjusted = $state(false);

  // Shrink-overflow warning (the backend's 409): the requested resize/reset
  // would no longer fit the container's resident books. Nothing was persisted,
  // so the user chooses: Override (keep + flag the books), Move to Inbox
  // (keep + un-locate the books), or Undo (dismiss; nothing changes).
  // `data` is the server's 409 payload (overflow_books + dimensions).
  let overflowWarning = $state(null);
  let resolvingOverflow = $state(false);

  // Physical-size inputs (top row of the Size section). The click-to-edit
  // overlay on the canvas edits the same values; both stay in sync through
  // the $effect below and the in-place container mutation after each save.
  let physWInput = $state('');
  let physHInput = $state('');
  let physDInput = $state('');
  let savingPhysical = $state(false);

  function effW() { return container?.adjusted_width_mm ?? container?.width ?? 0; }
  function effH() { return container?.adjusted_height_mm ?? container?.height ?? 0; }
  function isAdjusted() {
    if (!container) return false;
    return (container.adjusted_width_mm != null && container.adjusted_width_mm > 0) ||
      (container.adjusted_height_mm != null && container.adjusted_height_mm > 0);
  }
  // The last PERSISTED adjusted values (the dirty-check baseline). A canvas
  // drag/resize mutates the shared container in place WITHOUT persisting:
  // both canvas edits and typed values are an unsaved "dirty" state, so
  // comparing against the container's live values would never go
  // dirty on a drag. null = "no adjustment" (the effective fallback is the
  // physical size).
  let savedAdjW = $state(null);
  let savedAdjH = $state(null);
  let savedAdjX = $state(null);
  let savedAdjY = $state(null);

  // The baseline's effective values (a null adjustment falls back to physical).
  function savedEffW() {
    if (!container) return 0;
    return savedAdjW ?? container.width ?? 0;
  }
  function savedEffH() {
    if (!container) return 0;
    return savedAdjH ?? container.height ?? 0;
  }
  // "Dirty" = the pending values (the inputs, which the $effect / canvas
  // commit keep in sync) differ (beyond a 0.5 mm rounding tolerance) from the
  // last saved values. Drives the Save button's green confirm-action fill.
  function adjustedDirty() {
    if (!container) return false;
    const w = parseFloat(adjW);
    const h = parseFloat(adjH);
    return (
      (isFinite(w) && Math.abs(w - savedEffW()) > 0.5) ||
      (isFinite(h) && Math.abs(h - savedEffH()) > 0.5)
    );
  }
  function fmtMM(v) {
    const n = Number(v);
    return isFinite(n) ? `${Math.round(n)}` : '0';
  }

  // Keep the inputs AND the dirty-check baseline in sync when the container
  // object is (re)supplied — covers opening the modal, a parent data refresh,
  // and reloads. In-place mutations (canvas commits, saves, resets) are handled
  // explicitly in their own handlers, since they don't re-run this effect.
  $effect(() => {
    const c = container;
    if (!c) return;
    adjW = String(effW() ?? '');
    adjH = String(effH() ?? '');
    physWInput = String(c.width ?? '');
    physHInput = String(c.height ?? '');
    physDInput = String(c.depth ?? '');
    savedAdjW = c.adjusted_width_mm ?? null;
    savedAdjH = c.adjusted_height_mm ?? null;
    savedAdjX = c.adjusted_x_mm ?? null;
    savedAdjY = c.adjusted_y_mm ?? null;
  });

  // --- Delete Span ---
  // The [Delete Span] button (after [Save adjusted dimensions]) appears when
  // the inspected container is PART of a span: either the ORIGIN (span > 1×1)
  // or an ABSORBED cell (a spanned_by pointer). Clicking reconfigures the
  // ORIGIN to 1×1; the backend's span-coverage resolution then releases
  // every absorbed cell (ignored off, pointer cleared) and re-derives the
  // origin's size to the single cell — the default non-spanned state.
  const spanRows = $derived(container ? Math.max(1, Number(container.span_rows) || 1) : 1);
  const spanCols = $derived(container ? Math.max(1, Number(container.span_cols) || 1) : 1);
  const isSpanOrigin = $derived(spanRows > 1 || spanCols > 1);
  const isSpanAbsorbed = $derived(!!(container && container.spanned_by));
  const partOfSpan = $derived(isSpanOrigin || isSpanAbsorbed);
  let deletingSpan = $state(false);

  async function deleteSpan() {
    if (!container || deletingSpan) return;
    // Compute from the raw fields: $derived reads inside a plain function are
    // not reactively unwrapped, and this handler must decide per click.
    const sr = Math.max(1, Number(container.span_rows) || 1);
    const sc = Math.max(1, Number(container.span_cols) || 1);
    const origin = sr > 1 || sc > 1;
    if (!origin && !container.spanned_by) return;
    // Inspecting an absorbed cell: the span belongs to its origin — target that.
    const targetUUID = origin ? container.container_uuid : container.spanned_by;
    if (!targetUUID) return;
    deletingSpan = true;
    try {
      const result = await configureContainer({
        container_uuid: targetUUID,
        span_rows: 1,
        span_cols: 1,
      });
      if (result?.success) {
        const updated = result.data?.container;
        if (origin) {
          // Reflect the un-merge on the shared object (the parent refresh
          // below replaces it with the canonical values).
          if (container.container_uuid === updated?.container_uuid) {
            container.span_rows = 1;
            container.span_cols = 1;
            container.spanned_by = '';
            if (updated?.width > 0) container.width = updated.width;
            if (updated?.height > 0) container.height = updated.height;
          }
        } else {
          // The inspected absorbed cell is released by the coverage resolution.
          container.spanned_by = '';
          container.ignored = false;
        }
        refreshUsage();
        onDataChanged(); // parent re-load: released siblings, canvas subdivision, flags
        canvasRef?.refreshContainer?.();
      } else {
        alert('Sorry, the span could not be deleted: ' + (result?.error || 'Unknown error'));
      }
    } catch (err) {
      console.error('Sorry, the span could not be deleted:', err);
      alert('Sorry, the span could not be deleted.');
    } finally {
      deletingSpan = false;
    }
  }

  async function saveAdjusted() {
    if (!container || savingAdjusted) return;
    const w = parseFloat(adjW);
    const h = parseFloat(adjH);
    if (!isFinite(w) || w <= 0 || !isFinite(h) || h <= 0) return;
    savingAdjusted = true;
    try {
      // The inputs are the pending W/H. The canvas may also carry a pending
      // reposition (the drag mutated adjusted_x/y in place): include it only
      // when it changed since the last save — an omitted field keeps the saved
      // value, while an explicit null would clear it.
      const fields = { adjustedWidthMM: w, adjustedHeightMM: h };
      if (Math.abs((container.adjusted_x_mm ?? 0) - (savedAdjX ?? 0)) > 0.5) {
        fields.adjustedXMM = container.adjusted_x_mm ?? 0;
      }
      if (Math.abs((container.adjusted_y_mm ?? 0) - (savedAdjY ?? 0)) > 0.5) {
        fields.adjustedYMM = container.adjusted_y_mm ?? 0;
      }
      const result = await updateCanvasPosition(
        container.container_uuid,
        container.canvas_x ?? 0,
        container.canvas_y ?? 0,
        container.canvas_w ?? 0,
        container.canvas_h ?? 0,
        fields
      );
      if (result?.success) {
        container.adjusted_width_mm = w;
        container.adjusted_height_mm = h;
        savedAdjW = w;
        savedAdjH = h;
        savedAdjX = container.adjusted_x_mm ?? null;
        savedAdjY = container.adjusted_y_mm ?? null;
        if (result.data?.usage) container.usage = result.data.usage;
      } else if (result?.status === 409) {
        // The shrink would strand resident books: the backend persisted
        // nothing — show the warning and let the user resolve it.
        overflowWarning = { kind: 'save', w, h, data: result.data || {} };
      } else {
        alert('Sorry, container size failed to save: ' + (result?.error || 'Unknown error'));
      }
    } catch (err) {
      console.error('Sorry, container size failed to save:', err);
      alert('Sorry, container size failed to save.');
    } finally {
      savingAdjusted = false;
      canvasRef?.refreshContainer?.();
    }
  }

  async function resetAdjusted() {
    if (!container || savingAdjusted) return;
    savingAdjusted = true;
    try {
      const result = await updateContainerResetAdjusted(container.container_uuid);
      if (result?.success) {
        container.adjusted_width_mm = null;
        container.adjusted_height_mm = null;
        container.adjusted_x_mm = null;
        container.adjusted_y_mm = null;
        // Reset is persisted immediately, so the baseline clears and the
        // inputs re-sync to the physical sizes (in-place mutations don't
        // re-run the $effect).
        savedAdjW = null;
        savedAdjH = null;
        savedAdjX = null;
        savedAdjY = null;
        adjW = String(container.width ?? '');
        adjH = String(container.height ?? '');
        if (result.data?.usage) container.usage = result.data.usage;
      } else if (result?.status === 409) {
        // Resetting to physical shrinks the container and would strand
        // books: nothing persisted — show the warning for resolution.
        overflowWarning = { kind: 'reset', data: result.data || {} };
      } else {
        alert('Sorry, container size failed to reset: ' + (result?.error || 'Unknown error'));
      }
    } catch (err) {
      console.error('Sorry, container size failed to reset:', err);
      alert('Sorry container size failed to reset.');
    } finally {
      savingAdjusted = false;
      canvasRef?.refreshContainer?.();
    }
  }

  // Re-send the blocked resize/reset with force + the user's chosen resolution.
  async function resolveOverflow(resolution) {
    if (!container || !overflowWarning || resolvingOverflow) return;
    resolvingOverflow = true;
    try {
      let result;
      if (overflowWarning.kind === 'save') {
        result = await updateCanvasPosition(
          container.container_uuid,
          container.canvas_x ?? 0,
          container.canvas_y ?? 0,
          container.canvas_w ?? 0,
          container.canvas_h ?? 0,
          {
            adjustedWidthMM: overflowWarning.w,
            adjustedHeightMM: overflowWarning.h,
            force: true,
            resolution,
          }
        );
        if (result?.success) {
          container.adjusted_width_mm = overflowWarning.w;
          container.adjusted_height_mm = overflowWarning.h;
          savedAdjW = overflowWarning.w;
          savedAdjH = overflowWarning.h;
          adjW = String(overflowWarning.w);
          adjH = String(overflowWarning.h);
          if (result.data?.usage) container.usage = result.data.usage;
        } else if (result?.status === 409) {
          // State changed meanwhile (books moved) — re-arm with fresh data.
          overflowWarning = { ...overflowWarning, data: result.data || {} };
          return;
        } else {
          alert('Sorry, the resize failed to apply: ' + (result?.error || 'Unknown error'));
          return;
        }
      } else {
        result = await updateContainerResetAdjusted(container.container_uuid, {
          force: true,
          resolution,
        });
        if (result?.success) {
          container.adjusted_width_mm = null;
          container.adjusted_height_mm = null;
          container.adjusted_x_mm = null;
          container.adjusted_y_mm = null;
          savedAdjW = null;
          savedAdjH = null;
          savedAdjX = null;
          savedAdjY = null;
          adjW = String(container.width ?? '');
          adjH = String(container.height ?? '');
          if (result.data?.usage) container.usage = result.data.usage;
        } else if (result?.status === 409) {
          overflowWarning = { ...overflowWarning, data: result.data || {} };
          return;
        } else {
          alert('Sorry, container size failed to reset: ' + (result?.error || 'Unknown error'));
          return;
        }
      }
      overflowWarning = null;
      // Pick up the flagged / moved books in the book list + canvas below.
      await loadData();
      canvasRef?.refreshContainer?.();
    } catch (err) {
      console.error('Sorry, overflow failed to resolve:', err);
      alert('Sorry, the change failed to apply. Nothing was saved.');
    } finally {
      resolvingOverflow = false;
    }
  }

  // The 409 persisted nothing — undo simply dismisses the warning; the inputs
  // keep whatever the user typed.
  function undoOverflow() {
    overflowWarning = null;
  }

  // Save the physical (top-row) dimensions. Unlike the adjusted row this
  // writes the container's real size (same endpoint as the canvas overlay);
  // an active canvas adjustment is left untouched.
  async function savePhysical() {
    if (!container || savingPhysical) return;
    const w = parseFloat(physWInput);
    const h = parseFloat(physHInput);
    const d = parseFloat(physDInput);
    if (!isFinite(w) || w <= 0 || !isFinite(h) || h <= 0 || !isFinite(d) || d <= 0) return;
    savingPhysical = true;
    try {
      const result = await updateContainerDimensions({
        container_uuid: container.container_uuid,
        width: w,
        height: h,
        depth: d,
      });
      if (result?.success) {
        container.width = w;
        container.height = h;
        container.depth = d;
        refreshUsage();
      } else {
        alert('Sorry, the physical size failed to save: ' + (result?.error || 'Unknown error'));
      }
    } catch (err) {
      console.error('Sorry, the physical size failed to save:', err);
      alert('Sorry, the physical size failed to save.');
    } finally {
      savingPhysical = false;
      canvasRef?.refreshContainer?.();
    }
  }

  // The dimensions endpoint doesn't return the transient usage summary; pull
  // it from the container list so the readout below stays accurate.
  async function refreshUsage() {
    if (!container) return;
    try {
      const r = await listContainers();
      if (r.success) {
        const match = (r.data || []).find(c => c.container_uuid === container.container_uuid);
        if (match?.usage) container.usage = match.usage;
      }
    } catch (err) {
      console.error('Sorry, container usage failed to refresh:', err);
    }
  }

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

  // Get controller name by UUID
  function getControllerName(uuid) {
    const ctrl = controllers.find(c => c.controller_uuid === uuid);
    return ctrl ? ctrl.name : 'Unknown Controller';
  }

  // Every strip's controller must be connected for the mappings list's
  // left-edge highlight to be green. The live store (kept current by App
  // from the backend's wled_controller_status channel) wins; the `connected`
  // flag on the listed controllers is the fallback until the first snapshot
  // lands. An unknown / missing controller counts as not connected.
  function stripControllersConnected() {
    if (ledMappings.length === 0) return true;
    const live = $wledControllerStatus;
    return ledMappings.every((m) => {
      if (!m.controller_uuid) return false;
      if (m.controller_uuid in live) return live[m.controller_uuid];
      const ctrl = controllers.find((c) => c.controller_uuid === m.controller_uuid);
      return !!ctrl?.connected;
    });
  }

  // Format position label for display
  function formatPosition(mapping) {
    return mapping.position || 'Custom';
  }

  // Calculate pixel density for a mapping
  function calculatePixelDensity(mapping) {
    const pixelCount = mapping.pixel_end - mapping.pixel_start + 1;
    // Use container dimensions to estimate edge length
    const edgeLength = getEdgeLength(mapping.position || 'custom');
    if (edgeLength > 0) {
      return Math.round((pixelCount / edgeLength) * 1000); // pixels per meter
    }
    return pixelCount;
  }

  function getEdgeLength(position) {
    switch (position) {
      case 'top':
      case 'bottom':
        return container.width || 300;
      case 'left':
      case 'right':
        return container.height || 200;
      default:
        return 0; // Custom position, unknown length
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
      <h3>Library Container: {container?.display_label || 'Container'}</h3>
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
              <details class="accordion-section">
                <summary>Container Settings</summary>
              <div class="space-section">
                <span class="space-label">Physical</span>
                <div class="space-row">
                  <input type="number" min="1" class="space-input" bind:value={physWInput} aria-label="Physical width in millimetres" />
                  <span class="space-axis" aria-hidden="true">W</span>
                  <span class="space-sep" aria-hidden="true">×</span>
                  <input type="number" min="1" class="space-input" bind:value={physHInput} aria-label="Physical height in millimetres" />
                  <span class="space-axis" aria-hidden="true">H</span>
                  <span class="space-sep" aria-hidden="true">×</span>
                  <input type="number" min="1" class="space-input" bind:value={physDInput} aria-label="Physical depth in millimetres" />
                  <span class="space-axis" aria-hidden="true">D</span>
                  <span class="space-unit">in mm (PHYSICAL)</span>
                </div>
              </div>
              <div class="space-section">
                <span class="space-label">Adjusted (virtual)</span>
                <div class="space-row">
                  <input type="number" min="1" class="space-input" bind:value={adjW} aria-label="Adjusted width in millimetres" />
                  <span class="space-axis" aria-hidden="true">W</span>
                  <span class="space-sep" aria-hidden="true">×</span>
                  <input type="number" min="1" class="space-input" bind:value={adjH} aria-label="Adjusted height in millimetres" />
                  <span class="space-axis" aria-hidden="true">H</span>
                  <span class="space-unit">in mm</span>
                  {#if isAdjusted()}
                    <span class="space-tag adjusted">adjusted</span>
                  {:else}
                    <span class="space-tag">physical</span>
                  {/if}
                </div>
              </div>
              <div class="space-buttons">
                <button class="btn btn--container-details-modal btn-secondary btn-secondary--container-details-modal btn-small" onclick={savePhysical} disabled={savingPhysical}>
                  {savingPhysical ? 'Saving…' : 'Save physical dimensions'}
                </button>
                {#if isAdjusted()}
                  <button class="btn btn--container-details-modal btn-ghost btn-ghost--container-details-modal btn-small" onclick={resetAdjusted} disabled={savingAdjusted}>
                    Reset adjusted to physical
                  </button>
                {/if}
                <button
                  class="btn btn--container-details-modal btn-small"
                  class:btn-primary={adjustedDirty()} class:btn-primary--container-details-modal={adjustedDirty()}
                  class:btn-secondary={!adjustedDirty()} class:btn-secondary--container-details-modal={!adjustedDirty()}
                  title={adjustedDirty() ? 'Save the adjusted dimensions' : 'Matches the last saved dimensions'}
                  onclick={saveAdjusted}
                  disabled={savingAdjusted}
                >
                  {savingAdjusted ? 'Saving…' : 'Save adjusted dimensions'}
                </button>
                {#if partOfSpan}
                  <button
                    class="btn btn--container-details-modal btn-ghost btn-ghost--container-details-modal btn-small"
                    title="Delete this span — the merged cells become individual containers again"
                    onclick={deleteSpan}
                    disabled={deletingSpan}
                  >
                    {deletingSpan ? 'Deleting…' : 'Delete Span'}
                  </button>
                {/if}
              </div>
              {#if container.usage}
                <div class="space-usage">
                  {container.usage.book_count} book{container.usage.book_count === 1 ? '' : 's'} in this container
                  · {fmtMM(container.usage.used_width_mm)}mm reserved
                  · {fmtMM(container.usage.available_width_mm)}mm free of {fmtMM(container.usage.effective_width_mm)}mm
                </div>
              {/if}
                </details>

                <!-- LED Settings (collapsed accordion section) -->
                <details class="accordion-section">
                  <summary>LED Settings</summary>
                  <div class="wled-grid-inner">

          <div class="wled-grid">
            <div class="led-mappings-list"
                 class:led-edge-ok={ledMappings.length > 0 && stripControllersConnected()}
                 class:led-edge-down={ledMappings.length > 0 && !stripControllersConnected()}>
              {#if ledMappings.length > 0}
                {#each ledMappings as mapping (mapping.mapping_uuid)}
                  <div class="led-mapping-card">
                    <div class="mapping-header">
                      <span class="controller-name">{getControllerName(mapping.controller_uuid)}</span>
                      <span class="pixel-range">Pixels {mapping.pixel_start}–{mapping.pixel_end}</span>
                      <button
                        class="mapping-edit-btn"
                        title="Edit this strip"
                        aria-label="Edit this strip"
                        onclick={() => openEditStrip(mapping)}
                      >
                        <MaskedIcon name="scroll-all" size="1em" />
                      </button>
                    </div>
                    <div class="mapping-details">
                      <span class="position-label">{formatPosition(mapping)}</span>
                      <span class="pixel-density">
                        {mapping.pixel_end - mapping.pixel_start + 1} pixels
                        · ~{calculatePixelDensity(mapping)}px/m
                      </span>
                    </div>
                  </div>
                {/each}
              {:else}
                <p class="empty-state empty-state--container-details-modal">No LED strips configured for this container.</p>
              {/if}
            </div>
            <button class="btn btn--container-details-modal btn-primary btn-primary--container-details-modal wled-grid-add" onclick={openWizard}>+ Add LED Strip</button>
            <button class="btn btn--container-details-modal btn-secondary btn-secondary--container-details-modal wled-grid-locate" onclick={handleLocateContainer}>Locate This Container</button>
          </div>
              </div>
            </details>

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

    <!-- Shrink-overflow warning (the backend's 409): the resize/reset would
         strand resident books; nothing was persisted until the user resolves. -->
    {#if overflowWarning}
      <div class="overflow-overlay" role="presentation" onclick={undoOverflow}>
        <div class="overflow-dialog" role="dialog" aria-modal="true" onclick={(e) => e.stopPropagation()}>
          <h3>&#9888; Not enough space for the books</h3>
          <p class="overflow-message">
            {#if overflowWarning.kind === 'reset'}
              Resetting to the physical size
            {:else}
              This resize
            {/if}
            no longer fits {overflowWarning.data?.overflow_books?.length ?? 0} book(s) in
            <strong>{container.display_label || 'this container'}</strong>.
          </p>
          {#if overflowWarning.data?.overflow_books?.length}
            <ul class="overflow-book-list">
              {#each overflowWarning.data.overflow_books as b (b.book_uuid)}
                <li>
                  <span class="overflow-book-title">{b.title || 'Unknown title'}</span>
                  <span class="overflow-book-dims">
                    {Math.round(b.spine_length || 0)}&times;{Math.round(b.spine_width || 0)}&times;{Math.round(b.spine_depth || 0)} mm
                  </span>
                </li>
              {/each}
            </ul>
          {/if}
          <p class="overflow-hint">
            {#if overflowWarning.kind === 'reset'}
              "Move to Inbox" applies the reset and un-locates the listed books; "Override" applies the reset and flags them as oversized.
            {:else}
              "Move to Inbox" applies the resize and un-locates the listed books; "Override" applies the resize and flags them as oversized.
            {/if}
          </p>
          <div class="overflow-actions">
            <button class="overflow-btn" onclick={undoOverflow} disabled={resolvingOverflow}>
              {overflowWarning.kind === 'reset' ? 'Undo Reset' : 'Undo Resize'}
            </button>
            <button class="overflow-btn warn" onclick={() => resolveOverflow('inbox')} disabled={resolvingOverflow}>
              {#if resolvingOverflow}<span class="overflow-spinner"></span>{/if}
              Move to Inbox
            </button>
            <button class="overflow-btn danger" onclick={() => resolveOverflow('override')} disabled={resolvingOverflow}>
              {#if resolvingOverflow}<span class="overflow-spinner"></span>{/if}
              Override
            </button>
          </div>
        </div>
      </div>
    {/if}
  </div>
</div>


