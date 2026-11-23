<script>
  import './ShelfWizardModal.css';
  import { untrack } from 'svelte';
  import { trapFocus } from '../lib/focus-trap.js';
  import MaskedIcon from './icons/MaskedIcon.svelte';

  // Svelte 5 runes-style: use callback props instead of createEventDispatcher
  let {
    wizardOpen = false,
    wizardStep = 0,
    wizardData = {},
    onClose = () => {},
    onStepChange = () => {},
    onFinish = () => {},
    onImageUpload = () => {},
  } = $props();

  // Local reactive state for form bindings — avoids prop mutation warnings
  let localData = $state({ ...wizardData });

  // Track previous wizardOpen to detect transitions (false → true)
  let prevWizardOpen = false; // NOT reactive — just a plain variable

  // Trap keyboard focus while the wizard modal is open (Tab / Shift+Tab cycle
  // within, including the ✕ close button; focus returns on close).
  let wizardEl = $state(null);
  $effect(() => {
    const el = wizardEl;
    if (wizardOpen && el) return trapFocus(el);
  });

  // Hidden file input for the photo step — driven by a real <button> so it is
  // reachable by keyboard (a label wrapping a display:none input is not).
  let photoInputRef = $state(null);

  // Sync from parent when wizard opens. Only sync on the transition false → true.
  // CRITICAL: Read wizardData inside untrack() to prevent it from becoming a
  // reactive dependency. If wizardData is read without untrack(), the effect
  // re-runs whenever the parent changes ANY field (like wizardStep), overwriting
  // localData and destroying user input!
  $effect(() => {
    const isOpen = wizardOpen; // reactive dependency — tracks wizardOpen changes
    if (isOpen && !prevWizardOpen) {
      // Read wizardData inside untrack() — DO NOT make it a dependency!
      const parentData = untrack(() => wizardData);
      localData = { ...parentData };
      // Normalise the per-row/column/cell dimension arrays to the grid size
      // (the parent's defaults may be empty arrays for a 3×2 grid) so the
      // step-3 inputs always have a slot to write into.
      rebuildDimArrays();
      sizingModeTouched = false;
      sizingModeAuto = false;
    }
    prevWizardOpen = isOpen; // Update after checking (plain var, not reactive)
  });

  // Wizard step labels
  // Order: identity first, photo second, the outer
  // furniture dimensions before the internal grid/sizing, review last.
  const wizardSteps = [
    'Description & Letter',
    'Shelf Photo (Optional)',
    'Overall Shelf Dimensions',
    'Grid Layout',
    'Container Sizing',
    'Ready to Create',
  ];

  // Short labels under the progress bar — one per step, in
  // order: [ Description | Photo | Dimensions | Grid | Containers | Finish ].
  const progressLabels = [
    'Description',
    'Photo',
    'Dimensions',
    'Grid',
    'Containers',
    'Finish',
  ];

  function handleOverlayClick(e) {
    if (e.target === e.currentTarget) handleClose();
  }

  function handleClose() {
    onClose();
  }

  function handleNext() {
    if (wizardStep < wizardSteps.length - 1) {
      onStepChange(wizardStep + 1);
    }
  }

  function handlePrev() {
    if (wizardStep > 0) {
      onStepChange(wizardStep - 1);
    }
  }

  function handleFinish() {
    // Spread localData into a plain object to avoid passing Svelte $state proxies.
    // Explicitly copy each field to ensure plain values.
    const dataToSend = {
      shelfLetter: String(localData.shelfLetter || ''),
      description: String(localData.description || ''),
      gridRows: Number(localData.gridRows || 0),
      gridColumns: Number(localData.gridColumns || 0),
      fillOrder: String(localData.fillOrder || 'reading'),
      uniformity: String(localData.uniformity || 'same'),
      outerWidth: Number(localData.outerWidth || 0),
      outerHeight: Number(localData.outerHeight || 0),
      outerDepth: Number(localData.outerDepth || 0),
      containerWidth: Number(localData.containerWidth || 0),
      containerHeight: Number(localData.containerHeight || 0),
      containerDepth: Number(localData.containerDepth || 0),
      imageFile: localData.imageFile || null,
      uploadedImageURL: String(localData.uploadedImageURL || ''),
      // Canvas colour — fall back to the canonical default if the hex field
      // was hand-edited into an invalid value.
      fillColour: /^#[0-9a-fA-F]{6}$/.test(localData.fillColour || '') ? localData.fillColour : '#F5F5F5',
      // The wizard's merged cell regions (0-based; the backend merges them at
      // creation) + the non-uniform sizing overrides (per mode; 'same' = none).
      // CONTRACT (backend ContainerSpanSpec): the JSON keys are grid_row /
      // grid_COLUMN — the wizard's internal shape is the shorter `grid_col`,
      // but the payload must use the backend's key or Go silently decodes a
      // zero (and every span lands in column 0 → false overlap errors).
      spans: (localData.spans || []).map((s) => ({
        grid_row: Number(s.grid_row) || 0,
        grid_column: Number(s.grid_col) || 0,
        span_rows: Number(s.span_rows) || 1,
        span_cols: Number(s.span_cols) || 1,
      })),
      // The disabled (reserved) compartments: the
      // ORIGIN coordinate of each disabled unit — a plain cell or a span.
      // Same backend contract keys as the spans (grid_COLUMN, not grid_col).
      ignoredCells: (localData.disabledCells || []).map((key) => {
        const [r, c] = key.split(',').map(Number);
        return { grid_row: r, grid_column: c };
      }),
      containerDims: buildContainerDims(),
    };
    console.log('[Wizard] handleFinish sending:', JSON.stringify({
      shelfLetter: dataToSend.shelfLetter,
      description: dataToSend.description,
      gridRows: dataToSend.gridRows,
      gridColumns: dataToSend.gridColumns,
      fillOrder: dataToSend.fillOrder,
      outerWidth: dataToSend.outerWidth,
      containerWidth: dataToSend.containerWidth,
      spans: dataToSend.spans,
      ignoredCells: dataToSend.ignoredCells.length,
      containerDims: dataToSend.containerDims.length,
    }));
    onFinish(dataToSend);
  }

  function handleImageUpload(event) {
    const file = event.target.files[0];
    if (file) {
      localData.imageFile = file;
      onImageUpload(file);
    }
  }

  // --- Grid preview + drag-to-merge (step 2) ---
  // The preview is INTERACTIVE: drag a rectangular region across the numbered
  // cells to MERGE it into one larger container (a span); a plain click on a
  // merged cell SPLITS it back. Numbering runs over the full grid (absorbed
  // cells keep their numbers — the backend's generateContainers does the same),
  // so labels never renumber. This addresses the real-world problem of overlaying
  // a grid of "cells" (A-1, A-2, …) onto furniture that actually has a couple
  // of wider/taller compartments.
  //
  // `localData.spans` — 0-based {grid_row, grid_col, span_rows, span_cols} —
  // is part of localData (survives step changes) and RESETS when the grid
  // size changes (a span cannot survive a different grid).
  const labelAt = (r, c) => {
    const rows = localData.gridRows || 1;
    const cols = localData.gridColumns || 1;
    const letter = (localData.shelfLetter || 'A').toUpperCase();
    // Same numbering as the backend (waterfall: column-major; reading: row-major).
    const n = localData.fillOrder === 'waterfall' ? c * rows + (r + 1) : r * cols + (c + 1);
    return `${letter}-${n}`;
  };

  // The disabled (reserved) state per rendered unit: a Set of
  // "r,c" ORIGIN keys, derived from localData.disabledCells (the full model +
  // the toggle/cascade helpers live below, after the merge/split functions).
  const disabledSet = $derived.by(() => new Set(localData.disabledCells || []));

  // The preview cells: one entry per ORIGIN cell (a merged region renders as a
  // single spanned block; its absorbed cells are not separate divs).
  let gridPreview = $derived.by(() => {
    const rows = localData.gridRows || 1;
    const cols = localData.gridColumns || 1;
    const covered = {}; // "r,c" → origin "r,c"
    const origins = new Map(); // origin "r,c" → normalised span
    for (const sp of localData.spans || []) {
      const sr = Math.max(1, Number(sp.span_rows) || 1);
      const sc = Math.max(1, Number(sp.span_cols) || 1);
      if (sp.grid_row < 0 || sp.grid_col < 0 || sp.grid_row + sr > rows || sp.grid_col + sc > cols) continue;
      const okey = `${sp.grid_row},${sp.grid_col}`;
      const includes = [];
      for (let r = sp.grid_row; r < sp.grid_row + sr; r++) {
        for (let c = sp.grid_col; c < sp.grid_col + sc; c++) {
          covered[`${r},${c}`] = okey;
          if (r !== sp.grid_row || c !== sp.grid_col) includes.push(labelAt(r, c));
        }
      }
      origins.set(okey, { ...sp, span_rows: sr, span_cols: sc, includes });
    }
    const cells = [];
    for (let r = 0; r < rows; r++) {
      for (let c = 0; c < cols; c++) {
        const key = `${r},${c}`;
        const okey = covered[key];
        if (okey && okey !== key) continue; // absorbed — drawn inside the origin
        const span = okey ? origins.get(okey) : null;
        const isMerged = !!span && (span.span_rows > 1 || span.span_cols > 1);
        cells.push({
          row: r,
          col: c,
          label: labelAt(r, c),
          spanRows: span ? span.span_rows : 1,
          spanCols: span ? span.span_cols : 1,
          isMerged,
          isDisabled: disabledSet.has(key),
          includes: span ? span.includes : [],
        });
      }
    }
    return cells;
  });

  // The in-flight drag rect over the preview (null = not dragging).
  let drag = $state(null); // { r0, c0, r1, c1 }
  const dragRect = $derived(
    drag
      ? {
          r0: Math.min(drag.r0, drag.r1),
          r1: Math.max(drag.r0, drag.r1),
          c0: Math.min(drag.c0, drag.c1),
          c1: Math.max(drag.c0, drag.c1),
        }
      : null
  );

  function cellFromEvent(e) {
    const el = e.target?.closest?.('[data-cell]');
    if (!el?.dataset?.cell) return null;
    const [r, c] = el.dataset.cell.split(',').map(Number);
    if (!Number.isFinite(r) || !Number.isFinite(c)) return null;
    return { row: r, col: c };
  }

  function onPreviewPointerDown(e) {
    const cell = cellFromEvent(e);
    if (!cell) return;
    drag = { r0: cell.row, c0: cell.col, r1: cell.row, c1: cell.col };
  }

  function onPreviewPointerMove(e) {
    if (!drag) return;
    const cell = cellFromEvent(e);
    if (!cell) return;
    drag = { ...drag, r1: cell.row, c1: cell.col };
  }

  function onPreviewPointerUp(e) {
    if (!drag) return;
    const cell = cellFromEvent(e) || { row: drag.r1, col: drag.c1 };
    const rect = {
      r0: Math.min(drag.r0, cell.row),
      r1: Math.max(drag.r0, cell.row),
      c0: Math.min(drag.c0, cell.col),
      c1: Math.max(drag.c0, cell.col),
    };
    drag = null;
    applyDragRect(rect);
  }

  // Apply a finished rect: 1×1 → SPLIT the merged cell (a plain cell is a
  // no-op); anything larger → MERGE: replace every existing span the rect
  // intersects, then add the new one (spans must never overlap — the backend
  // validates the same rule).
  function applyDragRect(rect) {
    const sr = rect.r1 - rect.r0 + 1;
    const sc = rect.c1 - rect.c0 + 1;
    const normalise = (s) => ({
      ...s,
      span_rows: Math.max(1, Number(s.span_rows) || 1),
      span_cols: Math.max(1, Number(s.span_cols) || 1),
    });
    const intersects = (s) => {
      const n = normalise(s);
      return (
        n.grid_row <= rect.r1 && n.grid_row + n.span_rows > rect.r0 &&
        n.grid_col <= rect.c1 && n.grid_col + n.span_cols > rect.c0
      );
    };
    const spans = (localData.spans || []).map(normalise);
    if (sr === 1 && sc === 1) {
      // Split: drop a span that is MERGED and covers the single cell —
      // cascading its disabled (reserved) state onto the cells it covered
      // FIRST, so a split reservation follows its cells.
      for (const n of spans) {
        const coversClicked =
          n.grid_row <= rect.r0 && rect.r0 < n.grid_row + n.span_rows &&
          n.grid_col <= rect.c0 && rect.c0 < n.grid_col + n.span_cols;
        if ((n.span_rows > 1 || n.span_cols > 1) && coversClicked) {
          cascadeDisabledFromSpan(n);
        }
      }
      localData.spans = spans.filter(
        (n) =>
          !(
            (n.span_rows > 1 || n.span_cols > 1) &&
            n.grid_row <= rect.r0 && rect.r0 < n.grid_row + n.span_rows &&
            n.grid_col <= rect.c0 && rect.c0 < n.grid_col + n.span_cols
          )
      );
      return;
    }
    // Merge: the intersecting spans are replaced — their covered cells
    // re-emerge as independent cells, cascading any disabled state they
    // carried; then every cell the NEW span covers loses its independent
    // disabled state (a reserved cell absorbed into a span defaults back to
    // ENABLED — the span's own checkbox becomes the one unit).
    for (const s of spans) if (intersects(s)) cascadeDisabledFromSpan(s);
    localData.spans = [
      ...spans.filter((s) => !intersects(s)),
      { grid_row: rect.r0, grid_col: rect.c0, span_rows: sr, span_cols: sc },
    ];
    clearDisabledInRect(rect);
  }

  // When a span ceases to exist (a split, a replacement, or a full clear),
  // its disabled state cascades onto the cells it covered: they re-emerge as
  // independent cells, and a disabled unit's reservation follows them. An
  // enabled unit's cells carry no state to cascade (their per-cell disabled
  // state was already discarded when the span was drawn over them).
  function cascadeDisabledFromSpan(sp) {
    const sr = Math.max(1, Number(sp.span_rows) || 1);
    const sc = Math.max(1, Number(sp.span_cols) || 1);
    const okey = `${sp.grid_row},${sp.grid_col}`;
    if (!(localData.disabledCells || []).includes(okey)) return; // was enabled
    const set = new Set(localData.disabledCells);
    for (let r = sp.grid_row; r < sp.grid_row + sr; r++) {
      for (let c = sp.grid_col; c < sp.grid_col + sc; c++) set.add(`${r},${c}`);
    }
    localData.disabledCells = [...set];
  }

  // A finished merge rect: discard the independent disabled state of every
  // cell it covers (see the model above).
  function clearDisabledInRect(rect) {
    const covered = new Set();
    for (let r = rect.r0; r <= rect.r1; r++) {
      for (let c = rect.c0; c <= rect.c1; c++) covered.add(`${r},${c}`);
    }
    const kept = (localData.disabledCells || []).filter((key) => !covered.has(key));
    localData.disabledCells = kept;
  }

  function resetMerges() {
    for (const sp of localData.spans || []) cascadeDisabledFromSpan(sp);
    localData.spans = [];
  }

  // --- Per-cell disable / enable ---
  // A "disabled" compartment is RESERVED (a drawer, a cupboard, décor): its
  // record is created Ignored=true — no books, no fit suggestions, no LED
  // mapping; ghosted on the canvas. The user toggles ONE checkbox per
  // rendered unit: a plain cell, or a merged span (one unit — the absorbed
  // cells inside it are not toggled individually).
  //
  // `localData.disabledCells` is an array of "r,c" ORIGIN keys (0-based);
  // `disabledSet` (above) is its Set view for O(1) cell lookups. It RESETS
  // with the grid size (see the $effect above), exactly like the spans.
  function toggleDisabled(r, c) {
    const key = `${r},${c}`;
    const set = new Set(localData.disabledCells || []);
    if (set.has(key)) set.delete(key);
    else set.add(key);
    localData.disabledCells = [...set];
  }

  function reEnableAll() {
    localData.disabledCells = [];
  }

  // The keyboard path for the merged cell: a unified <div> with role=button
  // (NOT a native <button> — the corner checkbox is interactive content, and
  // a button may not contain interactive content, so the merged cell had to
  // become a div to host it legally).
  function splitMergedCell(r, c) {
    applyDragRect({ r0: r, r1: r, c0: c, c1: c });
  }

  // How many rendered units (plain cells + merged spans) are disabled — for
  // the grid status line and the Ready step ("K of M compartments
  // disabled"). Each rendered unit is exactly one container record, so this
  // counts the reserved containers.
  const disabledUnitCount = $derived.by(() => {
    let n = 0;
    for (const cell of gridPreview) if (cell.isDisabled) n++;
    return n;
  });

  // Total containers the creation will produce (cells minus the ones
  // absorbed into spans) — the "K of M" denominator for the line above.
  const totalContainerCount = $derived.by(() => {
    const rows = localData.gridRows || 1;
    const cols = localData.gridColumns || 1;
    return rows * cols - absorbedCellCount;
  });

  // --- Non-uniform sizing modes (step 3) ---
  // 'same' · 'vary-height' (one height per row) · 'vary-width' (one width per
  // column) · 'all-different' (a width/height per cell). The per-row/column/
  // cell values live in localData (rowHeights / colWidths / cellDims) so they
  // survive step changes; a blank (0) value falls back to the mode's common
  // input, exactly like the backend's per-cell overrides do.
  function rebuildDimArrays() {
    const rows = localData.gridRows || 1;
    const cols = localData.gridColumns || 1;
    localData.rowHeights = Array.from({ length: rows }, (_, r) => Number(localData.rowHeights?.[r]) || 0);
    localData.colWidths = Array.from({ length: cols }, (_, c) => Number(localData.colWidths?.[c]) || 0);
    localData.cellDims = Array.from({ length: rows }, (_, r) =>
      Array.from({ length: cols }, (_, c) => ({
        w: Number(localData.cellDims?.[r]?.[c]?.w) || 0,
        h: Number(localData.cellDims?.[r]?.[c]?.h) || 0,
      }))
    );
  }

  // A span cannot survive a different grid, the disabled (reserved) flags
  // can't either, and the dim arrays must track the grid size — reset ALL
  // THREE the moment rows/cols change (order-independent; a plain slider
  // `input` fires continuously, so this normalises every tick).
  let lastGridSize = `${localData.gridRows || 1}x${localData.gridColumns || 1}`;
  $effect(() => {
    const size = `${localData.gridRows || 1}x${localData.gridColumns || 1}`; // tracked
    if (size !== lastGridSize) {
      lastGridSize = size;
      localData.spans = [];
      localData.disabledCells = [];
      drag = null;
      rebuildDimArrays();
    }
  });

  // Sizing-mode auto-default: when the user merges ANY cells in
  // the grid step, the shelf is non-uniform by definition — default the sizing
  // radios to "each container is sized individually" so they don't have to
  // re-confirm a layout they just drew. Plain (non-reactive) flags:
  // `touched` = the user picked a radio explicitly (never overridden);
  // `auto` = WE set all-different (reverts to 'same' when all merges clear).
  let sizingModeTouched = false;
  let sizingModeAuto = false;
  $effect(() => {
    const hasSpans = (localData.spans || []).length > 0; // tracked
    if (sizingModeTouched) return;
    if (hasSpans && localData.uniformity === 'same') {
      localData.uniformity = 'all-different';
      sizingModeAuto = true;
    } else if (!hasSpans && sizingModeAuto && localData.uniformity === 'all-different') {
      localData.uniformity = 'same';
      sizingModeAuto = false;
    }
  });

  // value+oninput setters (instead of deep binds) so a short/absent array can
  // never crash the template; each normalises its array to the grid size.
  function setDimArray(key, i, val) {
    const rows = localData.gridRows || 1;
    const cols = localData.gridColumns || 1;
    const len = key === 'colWidths' ? cols : rows;
    const arr = (localData[key] || []).slice();
    while (arr.length < len) arr.push(0);
    arr[i] = Number(val) > 0 ? Number(val) : 0;
    localData[key] = arr;
  }

  function setCellDim(r, c, axis, val) {
    const rows = localData.gridRows || 1;
    const cols = localData.gridColumns || 1;
    if (!Array.isArray(localData.cellDims) || localData.cellDims.length !== rows) {
      localData.cellDims = Array.from({ length: rows }, () =>
        Array.from({ length: cols }, () => ({ w: 0, h: 0 })));
    }
    if (!Array.isArray(localData.cellDims[r]) || localData.cellDims[r].length !== cols) {
      localData.cellDims[r] = Array.from({ length: cols }, () => ({ w: 0, h: 0 }));
    }
    localData.cellDims[r][c][axis] = Number(val) > 0 ? Number(val) : 0;
  }

  // --- Narrow per-cell inputs (step 5) ---
  // When a column is too narrow to hold a W + H input (its rendered width is
  // under this px threshold), the cell content becomes a [Set] button that
  // spawns its own W × H modal. The threshold is on the cell's rendered width
  // (a spanned region counts its full span, so a wide merged cell keeps its
  // inline inputs even when single columns are narrow).
  const CELL_INPUT_MIN_WIDTH = 200;

  let cellGridEl = $state(null); // the .cell-dims-grid (all-different mode)
  let cellGridWidth = $state(0); // px — 0 = unmeasured (e.g. jsdom)

  $effect(() => {
    const step = wizardStep; // tracked
    const mode = localData.uniformity; // tracked
    if (step !== 4 || mode !== 'all-different') return;
    const measure = () => {
      cellGridWidth = cellGridEl?.clientWidth || 0;
    };
    measure();
    window.addEventListener('resize', measure);
    return () => window.removeEventListener('resize', measure);
  });

  function isCellNarrow(cell) {
    if (!cellGridWidth) return false; // unmeasured → keep the inline inputs
    const colW = cellGridWidth / (localData.gridColumns || 1);
    return colW * (cell.spanCols || 1) < CELL_INPUT_MIN_WIDTH;
  }

  // The [Set] button's W × H modal. `w`/`h` are strings for the inputs; a
  // blank saves as 0 (the shelf's standard container size applies instead).
  let cellModal = $state({ open: false, row: 0, col: 0, label: '', w: '', h: '' });
  let cellModalEl = $state(null);
  $effect(() => {
    // Stacked trap (see focus-trap.js) — while the cell modal is open it wins
    // the Tab wrap; closing it restores focus to the [Set] button that opened it.
    const el = cellModalEl;
    if (cellModal.open && el) return trapFocus(el);
  });

  function openCellModal(r, c, label) {
    const d = localData.cellDims?.[r]?.[c] || {};
    cellModal = {
      open: true,
      row: r,
      col: c,
      label,
      w: d.w > 0 ? String(d.w) : '',
      h: d.h > 0 ? String(d.h) : '',
    };
  }

  function saveCellModal() {
    setCellDim(cellModal.row, cellModal.col, 'w', cellModal.w);
    setCellDim(cellModal.row, cellModal.col, 'h', cellModal.h);
    cellModal.open = false;
  }

  function cancelCellModal() {
    cellModal.open = false;
  }

  function cellDimsSummary(r, c) {
    const d = localData.cellDims?.[r]?.[c] || {};
    return `${d.w > 0 ? d.w : '—'} × ${d.h > 0 ? d.h : '—'}`;
  }

  // Per-cell dimension overrides for the payload (0-based; only the axis that
  // varies per mode — a blank value is omitted so the standard applies).
  function buildContainerDims() {
    const rows = Number(localData.gridRows) || 1;
    const cols = Number(localData.gridColumns) || 1;
    const mode = localData.uniformity || 'same';
    const dims = [];
    const push = (r, c, w, h) => {
      // Same contract as the spans payload: the backend expects grid_COLUMN
      // (ContainerDimOverride) — sending grid_col would zero every column.
      const entry = { grid_row: r, grid_column: c };
      let any = false;
      if (Number(w) > 0) {
        entry.width = Number(w);
        any = true;
      }
      if (Number(h) > 0) {
        entry.height = Number(h);
        any = true;
      }
      if (any) dims.push(entry);
    };
    for (let r = 0; r < rows; r++) {
      for (let c = 0; c < cols; c++) {
        if (mode === 'vary-height') push(r, c, 0, localData.rowHeights?.[r] || 0);
        else if (mode === 'vary-width') push(r, c, localData.colWidths?.[c] || 0, 0);
        else if (mode === 'all-different') {
          const d = localData.cellDims?.[r]?.[c] || {};
          push(r, c, d.w || 0, d.h || 0);
        }
      }
    }
    return dims;
  }

  // Step 5's container count: cells minus the ones absorbed into spans.
  const absorbedCellCount = $derived.by(() => {
    const rows = localData.gridRows || 1;
    const cols = localData.gridColumns || 1;
    let n = 0;
    for (const sp of localData.spans || []) {
      const sr = Math.max(1, Number(sp.span_rows) || 1);
      const sc = Math.max(1, Number(sp.span_cols) || 1);
      if (sp.grid_row < 0 || sp.grid_col < 0 || sp.grid_row + sr > rows || sp.grid_col + sc > cols) continue;
      n += sr * sc - 1;
    }
    return n;
  });
</script>

{#if wizardOpen}
  <div class="modal-overlay modal-overlay--shelf-wizard-modal shelf-wizard-modal" onclick={handleOverlayClick}>
    <div class="wizard-modal" bind:this={wizardEl} role="dialog" aria-label="Add new shelf" tabindex="-1">
      <!-- Wizard Header -->
      <div class="wizard-header wizard-header--shelf-wizard-modal">
        <h3>Add New Shelf — Step {wizardStep + 1} of {wizardSteps.length}</h3>
        <button class="btn-close" onclick={handleClose}><MaskedIcon name="close" size="1em" /></button>
      </div>

      <!-- Progress Bar -->
      <div class="wizard-progress">
        {#each wizardSteps as step, i}
          <div class="progress-step progress-step--shelf-wizard-modal {i <= wizardStep ? 'active' : ''} {i === wizardStep ? 'current' : ''}">
            <span class="progress-step-num">{i + 1}</span>
            <div class="progress-step-bar"></div>
            <span class="progress-step-label">{progressLabels[i]}</span>
          </div>
        {/each}
      </div>

      <!-- Step Content -->
      <div class="wizard-content wizard-content--shelf-wizard-modal">
        <!-- Step 1: Photo Upload (after identity) -->
        {#if wizardStep === 1}
          <div class="wizard-step">
            <h4><MaskedIcon name="camera" size="16px" colorVar="--color-text-heading" /> Shelf Photo (Optional)</h4>
            <p class="step-description">Take or upload a photo of your bookshelf. This will serve as the background image on the canvas, helping you visually map container positions.</p>
            
            <div class="photo-upload-area">
              {#if localData.imageFile}
                <img src={URL.createObjectURL(localData.imageFile)} alt="Preview" class="photo-preview photo-preview--shelf-wizard-modal" />
                <p class="file-name">{localData.imageFile.name}</p>
              {:else}
                <div class="upload-placeholder">
                  <span class="upload-icon"><MaskedIcon name="camera" size="32px" colorVar="--color-text-muted" /></span>
                  <p>Click to upload a photo of your bookshelf</p>
                  <p class="hint">JPG, PNG up to 10MB</p>
                </div>
              {/if}
              <input type="file" accept="image/*" onchange={handleImageUpload} class="hidden-file-input" id="wizard-photo-input" bind:this={photoInputRef} />
              <button type="button" class="btn btn-secondary btn-secondary--shelf-wizard-modal" onclick={() => photoInputRef?.click()}>Choose Photo</button>
            </div>

            <p class="optional-note">This step is optional. You can add a photo later.</p>
          </div>

        <!-- Step 0: Description & Letter (first) -->
        {:else if wizardStep === 0}
          <div class="wizard-step">
            <h4><MaskedIcon name="tag" size="16px" colorVar="--color-text-heading" /> Description & Letter</h4>
            
            <div class="form-group form-group--shelf-wizard-modal">
              <label for="wizard-letter">Shelf Letter</label>
              <input id="wizard-letter" type="text" bind:value={localData.shelfLetter} maxlength="4" placeholder="A" />
              <p class="form-help form-help--shelf-wizard-modal">Each shelf gets a unique 1–4 letter identifier (A–Z, then AA–ZZ). It's uppercased for you.</p>
            </div>

            <div class="form-group form-group--shelf-wizard-modal">
              <label for="wizard-description">Description</label>
              <input id="wizard-description" type="text" bind:value={localData.description} placeholder="e.g., White IKEA Bekant bookshelf" />
              <p class="form-help form-help--shelf-wizard-modal">Optional: a friendly name to help you identify this shelf.</p>
            </div>

            <div class="form-group form-group--shelf-wizard-modal">
              <label for="wizard-colour">Canvas Colour</label>
              <div class="colour-input-row">
                <input id="wizard-colour" type="color" bind:value={localData.fillColour} />
                <input id="wizard-colour-hex" type="text" bind:value={localData.fillColour} maxlength="7" placeholder="#F5F5F5" class="hex-input" />
              </div>
              <p class="form-help form-help--shelf-wizard-modal">
                The colour the shelf is drawn in on the Shelves canvas (its container
                slots are derived from it). It can be changed any time later.
              </p>
            </div>
          </div>

        <!-- Step 3: Grid Layout -->
        {:else if wizardStep === 3}
          <div class="wizard-step">
            <h4><MaskedIcon name="grid" size="16px" colorVar="--color-text-heading" /> Grid Layout</h4>
            
            <div class="grid-config">
              <div class="slider-row">
                <div class="form-group form-group--shelf-wizard-modal">
                  <label for="wizard-rows">Rows: {localData.gridRows}</label>
                  <input id="wizard-rows" type="range" min="1" max="12" bind:value={localData.gridRows} />
                </div>

                <div class="form-group form-group--shelf-wizard-modal">
                  <label for="wizard-columns">Columns: {localData.gridColumns}</label>
                  <input id="wizard-columns" type="range" min="1" max="12" bind:value={localData.gridColumns} />
                </div>
              </div>

              <div class="form-group form-group--shelf-wizard-modal">
                <label for="wizard-fill-order">Fill Order</label>
                <select id="wizard-fill-order" bind:value={localData.fillOrder}>
                  <option value="reading">Left → Right, Top → Bottom (like reading)</option>
                  <option value="waterfall">Top → Bottom, Left → Right (like a waterfall)</option>
                </select>
              </div>

              <!-- Interactive Grid Preview (drag-to-merge) -->
              <div class="form-group form-group--shelf-wizard-modal">
                <h4>Container Grid</h4>
                <p class="form-help form-help--shelf-wizard-modal">
                  Your bookshelf's compartments aren't always a neat row of identical cells —
                  some are wider or taller. The numbers stay put (a merged cell keeps its
                  first number and lists the cells it absorbed), so your shelf's labelling
                  matches what you see.
                </p>
                <div class="merge-hint">
                  <strong>Drag</strong> across the cells to merge them into one larger container;
                  <strong>click</strong> a merged cell to split it back.
                  <span class="merge-hint-line">
                    Tick a cell's box to <strong>disable</strong> it — a reserved compartment
                    (a drawer, a cupboard, décor) that won't hold books.
                  </span>
                </div>
                <div class="cell-legend wizard-grid-legend">
                  <span class="cell-legend-swatch"></span><span>Merged (span)</span>
                  <span class="cell-legend-swatch cell-legend-swatch-disabled"></span><span>Disabled (reserved)</span>
                </div>
                <div
                  class="grid-preview"
                  style="grid-template-columns: repeat({localData.gridColumns}, 1fr);"
                  role="grid"
                  aria-label="Grid preview. Drag across cells to merge them into a larger container; click a merged cell to split it."
                  onpointerdown={onPreviewPointerDown}
                  onpointermove={onPreviewPointerMove}
                  onpointerup={onPreviewPointerUp}
                >
                  {#each gridPreview as cell (cell.row + ',' + cell.col)}
                    {@const inDrag = dragRect && cell.row >= dragRect.r0 && cell.row <= dragRect.r1 && cell.col >= dragRect.c0 && cell.col <= dragRect.c1}
                    <!-- One unified cell element (a div; the merged variant is a
                         role=button — a native <button> may not contain the corner
                         checkbox, which is interactive content). The
                         checkbox toggles the unit's disabled (reserved) state and
                         the X overlay marks it; the stops below keep the checkbox
                         from starting a merge drag or splitting the unit. -->
                    <div
                      class="grid-cell {cell.isMerged ? 'grid-cell-merged' : ''} {inDrag ? 'grid-cell-drag' : ''} {cell.isDisabled ? 'cell-disabled' : ''}"
                      style="grid-column: {cell.col + 1} / span {cell.spanCols}; grid-row: {cell.row + 1} / span {cell.spanRows};"
                      data-cell={cell.row + ',' + cell.col}
                      {...(cell.isMerged
                        ? {
                            role: 'button',
                            tabindex: '0',
                            'aria-label': `Merged cell ${cell.label}${cell.includes.length ? ', includes ' + cell.includes.join(', ') : ''}${cell.isDisabled ? ', disabled' : ''}. Click to split back into separate cells.`,
                            title: 'Merged — click to split',
                          }
                        : {
                            'aria-label': `Cell ${cell.label}${cell.isDisabled ? ', disabled' : ''}`,
                          })}
                      onkeydown={cell.isMerged ? (e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); splitMergedCell(cell.row, cell.col); } } : null}
                    >
                      <input
                        type="checkbox"
                        class="cell-disable-toggle"
                        checked={cell.isDisabled}
                        onchange={() => toggleDisabled(cell.row, cell.col)}
                        onpointerdown={(e) => e.stopPropagation()}
                        onpointerup={(e) => e.stopPropagation()}
                        onclick={(e) => e.stopPropagation()}
                        aria-label="Disable {cell.label}{cell.isMerged ? ' and the cells it includes' : ''} (reserve this compartment)"
                        title={cell.isDisabled ? 'Re-enable this compartment' : 'Disable (reserve) this compartment'}
                      />
                      <span class="grid-cell-main">{cell.label}</span>
                      {#if cell.includes.length}
                        <span class="grid-cell-sub">incl. {cell.includes.join(', ')}</span>
                      {/if}
                      {#if cell.isDisabled}
                        <svg class="cell-x" viewBox="0 0 24 24" aria-hidden="true">
                          <path d="M5 5 L19 19 M19 5 L5 19" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" fill="none" />
                        </svg>
                      {/if}
                    </div>
                  {/each}
                </div>
                {#if (localData.spans || []).length > 0}
                  <p class="form-help form-help--shelf-wizard-modal merged-count">
                    {(localData.spans || []).length} merged region{(localData.spans || []).length === 1 ? '' : 's'} —
                    {absorbedCellCount} cell{absorbedCellCount === 1 ? '' : 's'} absorbed.
                  </p>
                {/if}
                {#if disabledUnitCount > 0}
                  <p class="form-help form-help--shelf-wizard-modal merged-count">
                    {disabledUnitCount} of {totalContainerCount} compartment{totalContainerCount === 1 ? '' : 's'} disabled (reserved).
                  </p>
                {/if}
                {#if (localData.spans || []).length > 0 || disabledUnitCount > 0}
                  <div class="grid-actions">
                    {#if (localData.spans || []).length > 0}
                      <button type="button" class="btn btn-secondary btn-secondary--shelf-wizard-modal grid-action-btn" onclick={resetMerges}>Clear all merges</button>
                    {/if}
                    {#if disabledUnitCount > 0}
                      <button type="button" class="btn btn-secondary btn-secondary--shelf-wizard-modal grid-action-btn" onclick={reEnableAll}>Re-enable all containers</button>
                    {/if}
                  </div>
                {/if}
              </div>
            </div>
          </div>

        <!-- Step 4: Container Sizing (the four modes) -->
        {:else if wizardStep === 4}
          <div class="wizard-step">
            <h4><MaskedIcon name="ruler" size="16px" colorVar="--color-text-heading" /> Container Sizing</h4>

            <div class="form-group form-group--shelf-wizard-modal">
              <label>How are the compartments sized?</label>
              <div class="radio-group">
                <label class="radio-option {localData.uniformity === 'same' ? 'selected' : ''}">
                  <input type="radio" name="uniformity-a" checked={localData.uniformity === 'same'} onclick={() => { localData.uniformity = 'same'; sizingModeTouched = true; sizingModeAuto = false; }} />
                  <span>All containers are the same size</span>
                </label>
                <label class="radio-option {localData.uniformity === 'vary-height' ? 'selected' : ''}">
                  <input type="radio" name="uniformity-b" checked={localData.uniformity === 'vary-height'} onclick={() => { localData.uniformity = 'vary-height'; sizingModeTouched = true; sizingModeAuto = false; }} />
                  <span>Same width, but each row has a different height</span>
                </label>
                <label class="radio-option {localData.uniformity === 'vary-width' ? 'selected' : ''}">
                  <input type="radio" name="uniformity-c" checked={localData.uniformity === 'vary-width'} onclick={() => { localData.uniformity = 'vary-width'; sizingModeTouched = true; sizingModeAuto = false; }} />
                  <span>Same height, but each column has a different width</span>
                </label>
                <label class="radio-option {localData.uniformity === 'all-different' ? 'selected' : ''}">
                  <input type="radio" name="uniformity-d" checked={localData.uniformity === 'all-different'} onclick={() => { localData.uniformity = 'all-different'; sizingModeTouched = true; sizingModeAuto = false; }} />
                  <span>Each container is sized individually</span>
                </label>
              </div>
            </div>

            <p class="form-help form-help--shelf-wizard-modal">Measure in millimetres — approximate is fine. Container sizes are set here, in the wizard.</p>

            <div class="dimension-inputs {localData.uniformity === 'all-different' ? 'depth-only' : ''}">
              {#if localData.uniformity !== 'all-different'}
                <div class="form-group form-group--shelf-wizard-modal">
                  <label for="wizard-cw">Width (mm){localData.uniformity === 'vary-width' ? ' — default' : ''}</label>
                  <input id="wizard-cw" type="number" bind:value={localData.containerWidth} placeholder="400" />
                </div>
                <div class="form-group form-group--shelf-wizard-modal">
                  <label for="wizard-ch">Height (mm){localData.uniformity === 'vary-height' ? ' — default' : ''}</label>
                  <input id="wizard-ch" type="number" bind:value={localData.containerHeight} placeholder="250" />
                </div>
              {/if}
              <div class="form-group form-group--shelf-wizard-modal">
                <label for="wizard-cd">Depth for all containers (mm)</label>
                <input id="wizard-cd" type="number" bind:value={localData.containerDepth} placeholder="300" />
              </div>
            </div>

            {#if localData.uniformity === 'vary-height'}
              <div class="form-group form-group--shelf-wizard-modal">
                <label>Row heights (mm) — a blank row uses the default height above</label>
                <div class="per-axis-inputs per-axis-vertical">
                  {#each Array.from({ length: localData.gridRows || 1 }, (_, i) => i) as i (i)}
                    <label class="per-axis-input">Row {i + 1}
                      <input
                        type="number"
                        min="0"
                        placeholder="…"
                        aria-label="Row {i + 1} height in millimetres"
                        value={localData.rowHeights?.[i] || ''}
                        oninput={(e) => setDimArray('rowHeights', i, e.target.value)}
                      />
                    </label>
                  {/each}
                </div>
              </div>
            {/if}

            {#if localData.uniformity === 'vary-width'}
              <div class="form-group form-group--shelf-wizard-modal">
                <label>Column widths (mm) — a blank column uses the default width above</label>
                <div class="per-axis-inputs">
                  {#each Array.from({ length: localData.gridColumns || 1 }, (_, i) => i) as i (i)}
                    <label class="per-axis-input">Col {i + 1}
                      <input
                        type="number"
                        min="0"
                        placeholder="…"
                        aria-label="Column {i + 1} width in millimetres"
                        value={localData.colWidths?.[i] || ''}
                        oninput={(e) => setDimArray('colWidths', i, e.target.value)}
                      />
                    </label>
                  {/each}
                </div>
              </div>
            {/if}

            {#if localData.uniformity === 'all-different'}
              <div class="form-group form-group--shelf-wizard-modal">
                <div class="per-cell-head">
                  <label>Per-cell sizes (mm) — a blank cell uses the shelf's standard container size</label>
                  <span class="cell-legend">
                    <span class="cell-legend-swatch"></span>
                    Merged (span)
                    <span class="cell-legend-swatch cell-legend-swatch-disabled"></span>
                    Disabled (reserved)
                  </span>
                </div>
                <div class="cell-dims-grid" bind:this={cellGridEl} style="grid-template-columns: repeat({localData.gridColumns || 1}, 1fr);">
                  {#each gridPreview as cell (cell.row + ',' + cell.col)}
                    <div
                      class="cell-dims {cell.isMerged ? 'cell-dims-merged' : ''} {cell.isDisabled ? 'cell-disabled' : ''}"
                      style="grid-column: {cell.col + 1} / span {cell.spanCols}; grid-row: {cell.row + 1} / span {cell.spanRows};"
                      aria-label={cell.isDisabled ? `${cell.label} (disabled — reserved)` : cell.label}
                    >
                      <span class="cell-dims-label">
                        {cell.label}{cell.isMerged && cell.includes.length ? ` (incl. ${cell.includes.join(', ')})` : ''}
                      </span>
                      {#if isCellNarrow(cell)}
                        <button
                          type="button"
                          class="cell-set-btn"
                          title="This cell is too narrow for inline inputs — set W × H here"
                          aria-label={`Set dimensions for ${cell.label} (currently ${cellDimsSummary(cell.row, cell.col)} mm)`}
                          onclick={() => openCellModal(cell.row, cell.col, cell.label)}
                        >
                          <span class="cell-set-word">Set</span>
                          <span class="cell-set-dims">{cellDimsSummary(cell.row, cell.col)}</span>
                        </button>
                      {:else}
                        <div class="cell-dims-inputs">
                          <input
                            type="number"
                            min="0"
                            placeholder="W"
                            aria-label="{cell.label} width in millimetres"
                            value={localData.cellDims?.[cell.row]?.[cell.col]?.w || ''}
                            oninput={(e) => setCellDim(cell.row, cell.col, 'w', e.target.value)}
                          />
                          <input
                            type="number"
                            min="0"
                            placeholder="H"
                            aria-label="{cell.label} height in millimetres"
                            value={localData.cellDims?.[cell.row]?.[cell.col]?.h || ''}
                            oninput={(e) => setCellDim(cell.row, cell.col, 'h', e.target.value)}
                          />
                        </div>
                      {/if}
                    </div>
                  {/each}
                </div>
              </div>
            {/if}
          </div>

        <!-- Step 2: Outer Dimensions (before the grid) -->
        {:else if wizardStep === 2}
          <div class="wizard-step">
            <h4><MaskedIcon name="3d-box" size="16px" colorVar="--color-text-heading" /> Overall Shelf Dimensions</h4>
            <p class="step-description">Measure the outer dimensions of your bookshelf furniture. This helps us calculate scale when placing containers on the canvas.</p>
            
            <div class="dimension-inputs">
              <div class="form-group form-group--shelf-wizard-modal">
                <label for="wizard-ow">Overall Width (mm)</label>
                <input id="wizard-ow" type="number" bind:value={localData.outerWidth} placeholder="1200" />
              </div>
              <div class="form-group form-group--shelf-wizard-modal">
                <label for="wizard-oh">Overall Height (mm)</label>
                <input id="wizard-oh" type="number" bind:value={localData.outerHeight} placeholder="1800" />
              </div>
              <div class="form-group form-group--shelf-wizard-modal">
                <label for="wizard-od">Overall Depth (mm)</label>
                <input id="wizard-od" type="number" bind:value={localData.outerDepth} placeholder="300" />
              </div>
            </div>
          </div>

        <!-- Step 5: Ready to Create -->
        {:else}
          <div class="wizard-step">
            <h4>✅ Ready to Create</h4>
            <p class="step-description">
              Your shelf <strong>{localData.shelfLetter}</strong> will have a {localData.gridRows}×{localData.gridColumns} grid —
              {localData.gridRows * localData.gridColumns} cell{localData.gridRows * localData.gridColumns === 1 ? '' : 's'}
              {#if absorbedCellCount > 0}
                ({absorbedCellCount} merged into {(localData.spans || []).length} larger container{(localData.spans || []).length === 1 ? '' : 's'})
              {/if}
              → <strong>{totalContainerCount} container{totalContainerCount === 1 ? '' : 's'}</strong>.
            </p>
            {#if disabledUnitCount > 0}
              <p class="step-description">
                {disabledUnitCount} of {totalContainerCount} compartment{totalContainerCount === 1 ? '' : 's'} disabled (reserved) — they won't hold books.
              </p>
            {/if}
            
            <div class="canvas-hint">
              <h5>After creation, you can:</h5>
              <p><MaskedIcon name="mouse-scroll" size="1em" colorVar="--color-text-muted" /> Click and drag containers to reposition them</p>
              <p><MaskedIcon name="resize" size="1em" colorVar="--color-text-muted" /> Use corner/edge handles to resize</p>
              <p><MaskedIcon name="cursor" size="1em" colorVar="--color-text-muted" /> Scroll to zoom, drag background to pan</p>
              <p><MaskedIcon name="lightbulb" size="1em" colorVar="--color-text-muted" /> Map LED strips to containers in a later step</p>
            </div>
          </div>
        {/if}
      </div>

      <!-- Wizard Footer -->
      <div class="wizard-footer wizard-footer--shelf-wizard-modal">
        <button class="btn btn-secondary btn-secondary--shelf-wizard-modal" onclick={handlePrev} disabled={wizardStep === 0}>← Previous</button>
        {#if wizardStep < wizardSteps.length - 1}
          <button class="btn btn-primary btn-primary--shelf-wizard-modal" onclick={handleNext}>Next →</button>
        {:else}
          <button class="btn btn-success" onclick={handleFinish}>Create Shelf <MaskedIcon name="check" size="1em" /></button>
        {/if}
      </div>

      <!-- Per-cell W × H modal (spawned by a [Set] button on narrow cells) -->
      {#if cellModal.open}
        <div class="cell-modal-overlay" onclick={(e) => e.target === e.currentTarget && cancelCellModal()}>
          <div
            class="cell-modal"
            bind:this={cellModalEl}
            role="dialog"
            aria-label={`Set size for ${cellModal.label}`}
            tabindex="-1"
            onkeydown={(e) => e.key === 'Escape' && cancelCellModal()}
          >
            <h4>Set size — {cellModal.label}</h4>
            <p class="cell-modal-hint">In millimetres. A blank field keeps the shelf's standard container size for that axis.</p>
            <div class="cell-modal-fields">
              <label>Width (mm)
                <input type="number" min="0" placeholder="…" aria-label={`${cellModal.label} width in millimetres`} bind:value={cellModal.w} />
              </label>
              <label>Height (mm)
                <input type="number" min="0" placeholder="…" aria-label={`${cellModal.label} height in millimetres`} bind:value={cellModal.h} />
              </label>
            </div>
            <div class="cell-modal-actions">
              <button type="button" class="btn btn-secondary btn-secondary--shelf-wizard-modal" onclick={cancelCellModal}>Cancel</button>
              <button type="button" class="btn btn-primary btn-primary--shelf-wizard-modal" onclick={saveCellModal}>Save</button>
            </div>
          </div>
        </div>
      {/if}
    </div>
  </div>
{/if}


