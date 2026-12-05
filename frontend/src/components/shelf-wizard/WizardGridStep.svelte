<script>
  import { SvelteMap, SvelteSet } from 'svelte/reactivity';
  import MaskedIcon from '../icons/MaskedIcon.svelte';

  let { localData = $bindable({}) } = $props();

  const labelAt = (r, c) => {
    const rows = localData.gridRows || 1;
    const cols = localData.gridColumns || 1;
    const letter = (localData.shelfLetter || 'A').toUpperCase();
    const n = localData.fillOrder === 'waterfall' ? c * rows + (r + 1) : r * cols + (c + 1);
    return `${letter}-${n}`;
  };

  const disabledSet = $derived.by(() => new SvelteSet(localData.disabledCells || []));

  let gridPreview = $derived.by(() => {
    const rows = localData.gridRows || 1;
    const cols = localData.gridColumns || 1;
    const covered = {};
    const origins = new SvelteMap();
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
        if (okey && okey !== key) continue;
        const span = okey ? origins.get(okey) : null;
        const isMerged = !!span && (span.span_rows > 1 || span.span_cols > 1);
        cells.push({ row: r, col: c, label: labelAt(r, c), spanRows: span ? span.span_rows : 1, spanCols: span ? span.span_cols : 1, isMerged, isDisabled: disabledSet.has(key), includes: span ? span.includes : [] });
      }
    }
    return cells;
  });

  let drag = $state(null);
  const dragRect = $derived(drag ? { r0: Math.min(drag.r0, drag.r1), r1: Math.max(drag.r0, drag.r1), c0: Math.min(drag.c0, drag.c1), c1: Math.max(drag.c0, drag.c1) } : null);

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
    const rect = { r0: Math.min(drag.r0, cell.row), r1: Math.max(drag.r0, cell.row), c0: Math.min(drag.c0, cell.col), c1: Math.max(drag.c0, cell.col) };
    drag = null;
    applyDragRect(rect);
  }

  function applyDragRect(rect) {
    const sr = rect.r1 - rect.r0 + 1;
    const sc = rect.c1 - rect.c0 + 1;
    const normalise = (s) => ({ ...s, span_rows: Math.max(1, Number(s.span_rows) || 1), span_cols: Math.max(1, Number(s.span_cols) || 1) });
    const intersects = (s) => {
      const n = normalise(s);
      return (n.grid_row <= rect.r1 && n.grid_row + n.span_rows > rect.r0 && n.grid_col <= rect.c1 && n.grid_col + n.span_cols > rect.c0);
    };
    const spans = (localData.spans || []).map(normalise);
    if (sr === 1 && sc === 1) {
      for (const n of spans) {
        const coversClicked = n.grid_row <= rect.r0 && rect.r0 < n.grid_row + n.span_rows && n.grid_col <= rect.c0 && rect.c0 < n.grid_col + n.span_cols;
        if ((n.span_rows > 1 || n.span_cols > 1) && coversClicked) cascadeDisabledFromSpan(n);
      }
      localData.spans = spans.filter((n) => !((n.span_rows > 1 || n.span_cols > 1) && n.grid_row <= rect.r0 && rect.r0 < n.grid_row + n.span_rows && n.grid_col <= rect.c0 && rect.c0 < n.grid_col + n.span_cols));
      return;
    }
    for (const s of spans) if (intersects(s)) cascadeDisabledFromSpan(s);
    localData.spans = [...spans.filter((s) => !intersects(s)), { grid_row: rect.r0, grid_col: rect.c0, span_rows: sr, span_cols: sc }];
    clearDisabledInRect(rect);
  }

  function cascadeDisabledFromSpan(sp) {
    const sr = Math.max(1, Number(sp.span_rows) || 1);
    const sc = Math.max(1, Number(sp.span_cols) || 1);
    const okey = `${sp.grid_row},${sp.grid_col}`;
    if (!(localData.disabledCells || []).includes(okey)) return;
    const set = new SvelteSet(localData.disabledCells);
    for (let r = sp.grid_row; r < sp.grid_row + sr; r++) {
      for (let c = sp.grid_col; c < sp.grid_col + sc; c++) set.add(`${r},${c}`);
    }
    localData.disabledCells = [...set];
  }

  function clearDisabledInRect(rect) {
    const covered = new SvelteSet();
    for (let r = rect.r0; r <= rect.r1; r++) {
      for (let c = rect.c0; c <= rect.c1; c++) covered.add(`${r},${c}`);
    }
    localData.disabledCells = (localData.disabledCells || []).filter((key) => !covered.has(key));
  }

  function resetMerges() {
    for (const sp of localData.spans || []) cascadeDisabledFromSpan(sp);
    localData.spans = [];
  }

  function toggleDisabled(r, c) {
    const key = `${r},${c}`;
    const set = new SvelteSet(localData.disabledCells || []);
    if (set.has(key)) set.delete(key);
    else set.add(key);
    localData.disabledCells = [...set];
  }

  function reEnableAll() {
    localData.disabledCells = [];
  }

  function splitMergedCell(r, c) {
    applyDragRect({ r0: r, r1: r, c0: c, c1: c });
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

  const disabledUnitCount = $derived.by(() => {
    let n = 0;
    for (const cell of gridPreview) if (cell.isDisabled) n++;
    return n;
  });

  const totalContainerCount = $derived.by(() => {
    const rows = localData.gridRows || 1;
    const cols = localData.gridColumns || 1;
    return rows * cols - absorbedCellCount;
  });

  // Reset spans + disabled cells when the grid size changes
  let lastGridSize = `${localData.gridRows || 1}x${localData.gridColumns || 1}`;
  $effect(() => {
    const size = `${localData.gridRows || 1}x${localData.gridColumns || 1}`;
    if (size !== lastGridSize) {
      lastGridSize = size;
      localData.spans = [];
      localData.disabledCells = [];
      drag = null;
    }
  });
</script>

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
    <div class="form-group form-group--shelf-wizard-modal">
      <h4>Container Grid</h4>
      <p class="form-help form-help--shelf-wizard-modal">Your bookshelf's compartments aren't always a neat row of identical cells — some are wider or taller.</p>
      <div class="merge-hint">
        <strong>Drag</strong> across the cells to merge them into one larger container; <strong>click</strong> a merged cell to split it back.
        <span class="merge-hint-line">Tick a cell's box to <strong>disable</strong> it — a reserved compartment.</span>
      </div>
      <div class="cell-legend wizard-grid-legend">
        <span class="cell-legend-swatch"></span><span>Merged (span)</span>
        <span class="cell-legend-swatch cell-legend-swatch-disabled"></span><span>Disabled (reserved)</span>
      </div>
      <div class="cell-legend wizard-grid-legend" style="display:none">
        <span>Merged (span)</span> <span>Disabled (reserved)</span>
      </div>
      <div class="grid-preview" style="grid-template-columns: repeat({localData.gridColumns}, 1fr);" role="grid" aria-label="Grid preview." tabindex="-1" onpointerdown={onPreviewPointerDown} onpointermove={onPreviewPointerMove} onpointerup={onPreviewPointerUp}>
        {#each gridPreview as cell (cell.row + ',' + cell.col)}
          {@const inDrag = dragRect && cell.row >= dragRect.r0 && cell.row <= dragRect.r1 && cell.col >= dragRect.c0 && cell.col <= dragRect.c1}
          <div
            class="grid-cell {cell.isMerged ? 'grid-cell-merged' : ''} {inDrag ? 'grid-cell-drag' : ''} {cell.isDisabled ? 'cell-disabled' : ''}"
            style="grid-column: {cell.col + 1} / span {cell.spanCols}; grid-row: {cell.row + 1} / span {cell.spanRows};"
            data-cell={cell.row + ',' + cell.col}
            {...(cell.isMerged ? { role: 'button', tabindex: '0', 'aria-label': `Merged cell ${cell.label}`, title: 'Merged — click to split' } : { 'aria-label': `Cell ${cell.label}` })}
            onkeydown={cell.isMerged ? (e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); splitMergedCell(cell.row, cell.col); } } : null}
          >
            <input type="checkbox" class="cell-disable-toggle" checked={cell.isDisabled} onchange={() => toggleDisabled(cell.row, cell.col)} onpointerdown={(e) => e.stopPropagation()} onpointerup={(e) => e.stopPropagation()} onclick={(e) => e.stopPropagation()} aria-label="Disable {cell.label}" title={cell.isDisabled ? 'Re-enable' : 'Disable (reserve)'} />
            <span class="grid-cell-main">{cell.label}</span>
            {#if cell.includes.length}<span class="grid-cell-sub">incl. {cell.includes.join(', ')}</span>{/if}
            {#if cell.isDisabled}<svg class="cell-x" viewBox="0 0 24 24" aria-hidden="true"><path d="M5 5 L19 19 M19 5 L5 19" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" fill="none" /></svg>{/if}
          </div>
        {/each}
      </div>
      {#if (localData.spans || []).length > 0}
        <p class="form-help form-help--shelf-wizard-modal merged-count">{(localData.spans || []).length} merged region{(localData.spans || []).length === 1 ? '' : 's'} — {absorbedCellCount} cell{absorbedCellCount === 1 ? '' : 's'} absorbed.</p>
      {/if}
      {#if disabledUnitCount > 0}
        <p class="form-help form-help--shelf-wizard-modal merged-count">{disabledUnitCount} of {totalContainerCount} compartment{totalContainerCount === 1 ? '' : 's'} disabled (reserved).</p>
      {/if}
      {#if (localData.spans || []).length > 0 || disabledUnitCount > 0}
        <div class="grid-actions">
          {#if (localData.spans || []).length > 0}<button type="button" class="btn btn-secondary btn-secondary--shelf-wizard-modal grid-action-btn" onclick={resetMerges}>Clear all merges</button>{/if}
          {#if disabledUnitCount > 0}<button type="button" class="btn btn-secondary btn-secondary--shelf-wizard-modal grid-action-btn" onclick={reEnableAll}>Re-enable all containers</button>{/if}
        </div>
      {/if}
    </div>
  </div>
</div>
