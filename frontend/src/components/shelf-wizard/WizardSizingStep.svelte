<script>
  import MaskedIcon from '../icons/MaskedIcon.svelte';
  import { trapFocus } from '../../lib/focus-trap.js';

  let { localData = $bindable({}), sizingModeTouched, sizingModeAuto, onSizingModeTouched, onSizingModeAuto } = $props();

  function rebuildDimArrays() {
    const rows = localData.gridRows || 1;
    const cols = localData.gridColumns || 1;
    localData.rowHeights = Array.from({ length: rows }, (_, r) => Number(localData.rowHeights?.[r]) || 0);
    localData.colWidths = Array.from({ length: cols }, (_, c) => Number(localData.colWidths?.[c]) || 0);
    localData.cellDims = Array.from({ length: rows }, (_, r) =>
      Array.from({ length: cols }, (_, c) => ({ w: Number(localData.cellDims?.[r]?.[c]?.w) || 0, h: Number(localData.cellDims?.[r]?.[c]?.h) || 0 }))
    );
  }

  let lastGridSize = `${localData.gridRows || 1}x${localData.gridColumns || 1}`;
  $effect(() => {
    const size = `${localData.gridRows || 1}x${localData.gridColumns || 1}`;
    if (size !== lastGridSize) {
      lastGridSize = size;
      localData.spans = [];
      localData.disabledCells = [];
      rebuildDimArrays();
    }
  });

  $effect(() => {
    const hasSpans = (localData.spans || []).length > 0;
    if (sizingModeTouched) return;
    if (hasSpans && localData.uniformity === 'same') {
      localData.uniformity = 'all-different';
      if (onSizingModeAuto) onSizingModeAuto(true);
    } else if (!hasSpans && sizingModeAuto && localData.uniformity === 'all-different') {
      localData.uniformity = 'same';
      if (onSizingModeAuto) onSizingModeAuto(false);
    }
  });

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
      localData.cellDims = Array.from({ length: rows }, () => Array.from({ length: cols }, () => ({ w: 0, h: 0 })));
    }
    if (!Array.isArray(localData.cellDims[r]) || localData.cellDims[r].length !== cols) {
      localData.cellDims[r] = Array.from({ length: cols }, () => ({ w: 0, h: 0 }));
    }
    localData.cellDims[r][c][axis] = Number(val) > 0 ? Number(val) : 0;
  }

  const CELL_INPUT_MIN_WIDTH = 200;
  let cellGridEl = $state(null);
  let cellGridWidth = $state(0);
  $effect(() => {
    const measure = () => { cellGridWidth = cellGridEl?.clientWidth || 0; };
    measure();
    window.addEventListener('resize', measure);
    return () => window.removeEventListener('resize', measure);
  });

  function isCellNarrow(cell) {
    if (!cellGridWidth) return false;
    const colW = cellGridWidth / (localData.gridColumns || 1);
    return colW * (cell.spanCols || 1) < CELL_INPUT_MIN_WIDTH;
  }

  let cellModal = $state({ open: false, row: 0, col: 0, label: '', w: '', h: '' });
  let cellModalEl = $state(null);
  $effect(() => {
    const el = cellModalEl;
    if (cellModal.open && el) return trapFocus(el);
  });

  function openCellModal(r, c, label) {
    const d = localData.cellDims?.[r]?.[c] || {};
    cellModal = { open: true, row: r, col: c, label, w: d.w > 0 ? String(d.w) : '', h: d.h > 0 ? String(d.h) : '' };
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

  // Grid preview (simplified — reused for the per-cell dims grid)
  const disabledSet = $derived.by(() => new Set(localData.disabledCells || []));
  let gridPreview = $derived.by(() => {
    const rows = localData.gridRows || 1;
    const cols = localData.gridColumns || 1;
    const letter = (localData.shelfLetter || 'A').toUpperCase();
    const covered = {};
    const origins = new Map();
    for (const sp of localData.spans || []) {
      const sr = Math.max(1, Number(sp.span_rows) || 1);
      const sc = Math.max(1, Number(sp.span_cols) || 1);
      if (sp.grid_row < 0 || sp.grid_col < 0 || sp.grid_row + sr > rows || sp.grid_col + sc > cols) continue;
      const okey = `${sp.grid_row},${sp.grid_col}`;
      const label = (r, c) => localData.fillOrder === 'waterfall' ? `${letter}-${c * rows + (r + 1)}` : `${letter}-${r * cols + (c + 1)}`;
      const includes = [];
      for (let r = sp.grid_row; r < sp.grid_row + sr; r++) {
        for (let c = sp.grid_col; c < sp.grid_col + sc; c++) {
          covered[`${r},${c}`] = okey;
          if (r !== sp.grid_row || c !== sp.grid_col) includes.push(label(r, c));
        }
      }
      origins.set(okey, { ...sp, span_rows: sr, span_cols: sc, includes });
    }
    const cells = [];
    for (let r = 0; r < rows; r++) {
      for (let c = 0; c < cols; c++) {
        const key = `${r},${c}`;
        const okey = covered[key];
        if (okey && okey !== key) continue;
        const span = okey ? origins.get(okey) : null;
        const isMerged = !!span && (span.span_rows > 1 || span.span_cols > 1);
        const label = localData.fillOrder === 'waterfall' ? `${letter}-${c * rows + (r + 1)}` : `${letter}-${r * cols + (c + 1)}`;
        cells.push({ row: r, col: c, label, spanRows: span ? span.span_rows : 1, spanCols: span ? span.span_cols : 1, isMerged, isDisabled: disabledSet.has(key), includes: span ? span.includes : [] });
      }
    }
    return cells;
  });
</script>

<div class="wizard-step">
  <h4><MaskedIcon name="ruler" size="16px" colorVar="--color-text-heading" /> Container Sizing</h4>
  <div class="form-group form-group--shelf-wizard-modal">
    <label>How are the compartments sized?</label>
    <div class="radio-group">
      <label class="radio-option {localData.uniformity === 'same' ? 'selected' : ''}">
        <input type="radio" name="uniformity-a" checked={localData.uniformity === 'same'} onclick={() => { localData.uniformity = 'same'; if (onSizingModeTouched) onSizingModeTouched(); if (onSizingModeAuto) onSizingModeAuto(false); }} />
        <span>All containers are the same size</span>
      </label>
      <label class="radio-option {localData.uniformity === 'vary-height' ? 'selected' : ''}">
        <input type="radio" name="uniformity-b" checked={localData.uniformity === 'vary-height'} onclick={() => { localData.uniformity = 'vary-height'; if (onSizingModeTouched) onSizingModeTouched(); if (onSizingModeAuto) onSizingModeAuto(false); }} />
        <span>Same width, but each row has a different height</span>
      </label>
      <label class="radio-option {localData.uniformity === 'vary-width' ? 'selected' : ''}">
        <input type="radio" name="uniformity-c" checked={localData.uniformity === 'vary-width'} onclick={() => { localData.uniformity = 'vary-width'; if (onSizingModeTouched) onSizingModeTouched(); if (onSizingModeAuto) onSizingModeAuto(false); }} />
        <span>Same height, but each column has a different width</span>
      </label>
      <label class="radio-option {localData.uniformity === 'all-different' ? 'selected' : ''}">
        <input type="radio" name="uniformity-d" checked={localData.uniformity === 'all-different'} onclick={() => { localData.uniformity = 'all-different'; if (onSizingModeTouched) onSizingModeTouched(); if (onSizingModeAuto) onSizingModeAuto(false); }} />
        <span>Each container is sized individually</span>
      </label>
    </div>
  </div>
  <p class="form-help form-help--shelf-wizard-modal">Measure in millimetres — approximate is fine.</p>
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
            <input type="number" min="0" placeholder="…" aria-label="Row {i + 1} height" value={localData.rowHeights?.[i] || ''} oninput={(e) => setDimArray('rowHeights', i, e.target.value)} />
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
            <input type="number" min="0" placeholder="…" aria-label="Column {i + 1} width" value={localData.colWidths?.[i] || ''} oninput={(e) => setDimArray('colWidths', i, e.target.value)} />
          </label>
        {/each}
      </div>
    </div>
  {/if}

  {#if localData.uniformity === 'all-different'}
    <div class="form-group form-group--shelf-wizard-modal">
      <div class="per-cell-head">
        <label>Per-cell sizes (mm) — a blank cell uses the shelf's standard container size</label>
        <span class="cell-legend"><span class="cell-legend-swatch"></span> Merged (span) <span class="cell-legend-swatch cell-legend-swatch-disabled"></span> Disabled (reserved)</span>
      </div>
      <div class="cell-dims-grid" bind:this={cellGridEl} style="grid-template-columns: repeat({localData.gridColumns || 1}, 1fr);">
        {#each gridPreview as cell (cell.row + ',' + cell.col)}
          <div class="cell-dims {cell.isMerged ? 'cell-dims-merged' : ''} {cell.isDisabled ? 'cell-disabled' : ''}" style="grid-column: {cell.col + 1} / span {cell.spanCols}; grid-row: {cell.row + 1} / span {cell.spanRows};" aria-label={cell.isDisabled ? `${cell.label} (disabled)` : cell.label}>
            <span class="cell-dims-label">{cell.label}{cell.isMerged && cell.includes.length ? ` (incl. ${cell.includes.join(', ')})` : ''}</span>
            {#if isCellNarrow(cell)}
              <button type="button" class="cell-set-btn" title="Set W × H" aria-label={`Set dimensions for ${cell.label}`} onclick={() => openCellModal(cell.row, cell.col, cell.label)}>
                <span class="cell-set-word">Set</span>
                <span class="cell-set-dims">{cellDimsSummary(cell.row, cell.col)}</span>
              </button>
            {:else}
              <div class="cell-dims-inputs">
                <input type="number" min="0" placeholder="W" aria-label="{cell.label} width" value={localData.cellDims?.[cell.row]?.[cell.col]?.w || ''} oninput={(e) => setCellDim(cell.row, cell.col, 'w', e.target.value)} />
                <input type="number" min="0" placeholder="H" aria-label="{cell.label} height" value={localData.cellDims?.[cell.row]?.[cell.col]?.h || ''} oninput={(e) => setCellDim(cell.row, cell.col, 'h', e.target.value)} />
              </div>
            {/if}
          </div>
        {/each}
      </div>
    </div>
  {/if}
</div>

{#if cellModal.open}
  <div class="cell-modal-overlay" onclick={(e) => e.target === e.currentTarget && cancelCellModal()}>
    <div class="cell-modal" bind:this={cellModalEl} role="dialog" aria-label={`Set size for ${cellModal.label}`} tabindex="-1" onkeydown={(e) => e.key === 'Escape' && cancelCellModal()}>
      <h4>Set size — {cellModal.label}</h4>
      <p class="cell-modal-hint">In millimetres. A blank field keeps the shelf's standard container size.</p>
      <div class="cell-modal-fields">
        <label>Width (mm)<input type="number" min="0" placeholder="…" aria-label={`${cellModal.label} width`} bind:value={cellModal.w} /></label>
        <label>Height (mm)<input type="number" min="0" placeholder="…" aria-label={`${cellModal.label} height`} bind:value={cellModal.h} /></label>
      </div>
      <div class="cell-modal-actions">
        <button type="button" class="btn btn-secondary btn-secondary--shelf-wizard-modal" onclick={cancelCellModal}>Cancel</button>
        <button type="button" class="btn btn-primary btn-primary--shelf-wizard-modal" onclick={saveCellModal}>Save</button>
      </div>
    </div>
  </div>
{/if}
