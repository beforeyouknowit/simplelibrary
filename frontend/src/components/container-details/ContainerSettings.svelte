<script>
  import {
    updateContainerDimensions,
    updateCanvasPosition,
    updateContainerResetAdjusted,
    configureContainer,
    listContainers,
  } from '../../lib/api.js';

  let {
    container = $bindable(null),
    // The Adjusted-row inputs are bound from the parent, which receives the
    // canvas' drag/resize commits and pushes the values through (the canvas
    // and this section edit the same two numbers).
    adjW = $bindable(''),
    adjH = $bindable(''),
    // Tell the grandparent (the shelf canvas) to re-load its container list.
    onDataChanged,
    // The modal's own dataset reload (books / mappings / controllers).
    onLoadData,
    canvasRef,
  } = $props();

  let physWInput = $state('');
  let physHInput = $state('');
  let physDInput = $state('');
  // The physical values as they were when this container opened the modal —
  // the target of [Revert physical dimensions] (local-only, no API call).
  // Re-snapshotted whenever the modal's container switches.
  let physSnapshot = $state(null);
  let physSnapshotUUID = $state(null);

  let savingAdjusted = $state(false);
  let savingPhysical = $state(false);
  let savedAdjW = $state(null);
  let savedAdjH = $state(null);
  let savedAdjX = $state(null);
  let savedAdjY = $state(null);
  let deletingSpan = $state(false);

  let overflowWarning = $state(null);
  let resolvingOverflow = $state(false);

  function effW() { return container?.adjusted_width_mm ?? container?.width ?? 0; }
  function effH() { return container?.adjusted_height_mm ?? container?.height ?? 0; }
  // The status pill's semantics: "active" only when the saved adjustment
  // actually differs from the physical (±0.5mm) or carries an offset — so a
  // 300-on-300 container (the stale-offset era) reads "NO ADJUSTMENT".
  function isAdjustedActive() {
    if (!container) return false;
    if ((container.adjusted_width_mm ?? 0) <= 0 && (container.adjusted_height_mm ?? 0) <= 0) return false;
    if ((container.adjusted_x_mm ?? 0) > 0.5 || (container.adjusted_y_mm ?? 0) > 0.5) return true;
    return Math.abs((container.adjusted_width_mm ?? 0) - (container.width ?? 0)) > 0.5 ||
      Math.abs((container.adjusted_height_mm ?? 0) - (container.height ?? 0)) > 0.5;
  }
  function isAdjusted() {
    if (!container) return false;
    return (container.adjusted_width_mm != null && container.adjusted_width_mm > 0) ||
      (container.adjusted_height_mm != null && container.adjusted_height_mm > 0);
  }
  function savedEffW() { if (!container) return 0; return savedAdjW ?? container.width ?? 0; }
  function savedEffH() { if (!container) return 0; return savedAdjH ?? container.height ?? 0; }
  function adjustedDirty() {
    if (!container) return false;
    const w = parseFloat(adjW);
    const h = parseFloat(adjH);
    return (isFinite(w) && Math.abs(w - savedEffW()) > 0.5) || (isFinite(h) && Math.abs(h - savedEffH()) > 0.5);
  }
  $effect(() => {
    const c = container;
    if (!c) return;
    if (physSnapshotUUID !== c.container_uuid) {
      physSnapshotUUID = c.container_uuid;
      physSnapshot = { w: String(c.width ?? ''), h: String(c.height ?? ''), d: String(c.depth ?? '') };
    }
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

  const spanRows = $derived(container ? Math.max(1, Number(container.span_rows) || 1) : 1);
  const spanCols = $derived(container ? Math.max(1, Number(container.span_cols) || 1) : 1);
  const isSpanOrigin = $derived(spanRows > 1 || spanCols > 1);
  const isSpanAbsorbed = $derived(!!(container && container.spanned_by));
  const partOfSpan = $derived(isSpanOrigin || isSpanAbsorbed);

  async function deleteSpan() {
    if (!container || deletingSpan) return;
    const sr = Math.max(1, Number(container.span_rows) || 1);
    const sc = Math.max(1, Number(container.span_cols) || 1);
    const origin = sr > 1 || sc > 1;
    if (!origin && !container.spanned_by) return;
    const targetUUID = origin ? container.container_uuid : container.spanned_by;
    if (!targetUUID) return;
    deletingSpan = true;
    try {
      const result = await configureContainer({ container_uuid: targetUUID, span_rows: 1, span_cols: 1 });
      if (result?.success) {
        const updated = result.data?.container;
        if (origin) {
          if (container.container_uuid === updated?.container_uuid) {
            container.span_rows = 1; container.span_cols = 1; container.spanned_by = '';
            if (updated?.width > 0) container.width = updated.width;
            if (updated?.height > 0) container.height = updated.height;
          }
        } else {
          container.spanned_by = ''; container.ignored = false;
        }
        refreshUsage();
        onDataChanged?.(); // parent re-load: released siblings, canvas subdivision, flags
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
      const fields = { adjustedWidthMM: w, adjustedHeightMM: h };
      if (Math.abs((container.adjusted_x_mm ?? 0) - (savedAdjX ?? 0)) > 0.5) fields.adjustedXMM = container.adjusted_x_mm ?? 0;
      if (Math.abs((container.adjusted_y_mm ?? 0) - (savedAdjY ?? 0)) > 0.5) fields.adjustedYMM = container.adjusted_y_mm ?? 0;
      const result = await updateCanvasPosition(container.container_uuid, container.canvas_x ?? 0, container.canvas_y ?? 0, container.canvas_w ?? 0, container.canvas_h ?? 0, fields);
      if (result?.success) {
        container.adjusted_width_mm = w; container.adjusted_height_mm = h;
        savedAdjW = w; savedAdjH = h;
        savedAdjX = container.adjusted_x_mm ?? null; savedAdjY = container.adjusted_y_mm ?? null;
        if (result.data?.usage) container.usage = result.data.usage;
      } else if (result?.status === 409) {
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
        container.adjusted_width_mm = null; container.adjusted_height_mm = null;
        container.adjusted_x_mm = null; container.adjusted_y_mm = null;
        savedAdjW = null; savedAdjH = null; savedAdjX = null; savedAdjY = null;
        adjW = String(container.width ?? ''); adjH = String(container.height ?? '');
        if (result.data?.usage) container.usage = result.data.usage;
      } else if (result?.status === 409) {
        overflowWarning = { kind: 'reset', data: result.data || {} };
      } else {
        alert('Sorry, container size failed to reset: ' + (result?.error || 'Unknown error'));
      }
    } catch (err) {
      console.error('Sorry container size failed to reset:', err);
      alert('Sorry container size failed to reset.');
    } finally {
      savingAdjusted = false;
      canvasRef?.refreshContainer?.();
    }
  }

  async function resolveOverflow(resolution) {
    if (!container || !overflowWarning || resolvingOverflow) return;
    resolvingOverflow = true;
    try {
      let result;
      if (overflowWarning.kind === 'save') {
        result = await updateCanvasPosition(container.container_uuid, container.canvas_x ?? 0, container.canvas_y ?? 0, container.canvas_w ?? 0, container.canvas_h ?? 0, { adjustedWidthMM: overflowWarning.w, adjustedHeightMM: overflowWarning.h, force: true, resolution });
        if (result?.success) {
          container.adjusted_width_mm = overflowWarning.w; container.adjusted_height_mm = overflowWarning.h;
          savedAdjW = overflowWarning.w; savedAdjH = overflowWarning.h;
          adjW = String(overflowWarning.w); adjH = String(overflowWarning.h);
          if (result.data?.usage) container.usage = result.data.usage;
        } else if (result?.status === 409) { overflowWarning = { ...overflowWarning, data: result.data || {} }; return; }
        else { alert('Sorry, the resize failed to apply: ' + (result?.error || 'Unknown error')); return; }
      } else if (overflowWarning.kind === 'physical') {
        result = await updateContainerDimensions({ container_uuid: container.container_uuid, width: overflowWarning.w, height: overflowWarning.h, depth: overflowWarning.d, force: true, resolution });
        if (result?.success) {
          container.width = overflowWarning.w; container.height = overflowWarning.h; container.depth = overflowWarning.d;
          refreshUsage();
        } else if (result?.status === 409) { overflowWarning = { ...overflowWarning, data: result.data || {} }; return; }
        else { alert('Sorry, the physical size failed to save: ' + (result?.error || 'Unknown error')); return; }
      } else {
        result = await updateContainerResetAdjusted(container.container_uuid, { force: true, resolution });
        if (result?.success) {
          container.adjusted_width_mm = null; container.adjusted_height_mm = null;
          container.adjusted_x_mm = null; container.adjusted_y_mm = null;
          savedAdjW = null; savedAdjH = null; savedAdjX = null; savedAdjY = null;
          adjW = String(container.width ?? ''); adjH = String(container.height ?? '');
          if (result.data?.usage) container.usage = result.data.usage;
        } else if (result?.status === 409) { overflowWarning = { ...overflowWarning, data: result.data || {} }; return; }
        else { alert('Sorry, container size failed to reset: ' + (result?.error || 'Unknown error')); return; }
      }
      overflowWarning = null;
      // Pick up the flagged / moved books in the book list + canvas below.
      if (onLoadData) await onLoadData();
      canvasRef?.refreshContainer?.();
    } catch (err) {
      console.error('Sorry, overflow failed to resolve:', err);
      alert('Sorry, the change failed to apply. Nothing was saved.');
    } finally {
      resolvingOverflow = false;
    }
  }

  function undoOverflow() {
    // A 409 persists nothing, but the inputs still show the rejected values.
    // Restore them to the dimensions that ARE saved (the pre-resize values),
    // so the fields match the database when the dialog closes.
    if (container) {
      if (overflowWarning?.kind === 'physical') {
        physWInput = String(container.width ?? '');
        physHInput = String(container.height ?? '');
        physDInput = String(container.depth ?? '');
      } else if (overflowWarning?.kind === 'save') {
        adjW = String(savedEffW());
        adjH = String(savedEffH());
      }
    }
    overflowWarning = null;
  }

  // [Revert physical dimensions]: a logical undo scoped to the modal —
  // restore the inputs to the snapshot taken when the container opened. No
  // API call: a persisted change stays saved until re-saved via Save.
  function revertPhysical() {
    if (!physSnapshot) return;
    physWInput = physSnapshot.w;
    physHInput = physSnapshot.h;
    physDInput = physSnapshot.d;
  }

  function physicalDirty() {
    if (!physSnapshot) return false;
    return physWInput !== physSnapshot.w || physHInput !== physSnapshot.h || physDInput !== physSnapshot.d;
  }

  async function savePhysical() {
    if (!container || savingPhysical) return;
    const w = parseFloat(physWInput);
    const h = parseFloat(physHInput);
    const d = parseFloat(physDInput);
    if (!isFinite(w) || w <= 0 || !isFinite(h) || h <= 0 || !isFinite(d) || d <= 0) return;
    savingPhysical = true;
    try {
      const result = await updateContainerDimensions({ container_uuid: container.container_uuid, width: w, height: h, depth: d });
      if (result?.success) {
        container.width = w; container.height = h; container.depth = d;
        refreshUsage();
      } else if (result?.status === 409) {
        overflowWarning = { kind: 'physical', w, h, d, data: result.data || {} };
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
</script>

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
    <div class="space-buttons">
      <button class="btn btn--container-details-modal btn-ghost btn-ghost--container-details-modal btn-small" onclick={revertPhysical} disabled={!physicalDirty()}>
        Revert physical dimensions
      </button>
      <button class="btn btn--container-details-modal btn-secondary btn-secondary--container-details-modal btn-small" onclick={savePhysical} disabled={savingPhysical}>
        {savingPhysical ? 'Saving…' : 'Save physical dimensions'}
      </button>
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
      {#if isAdjustedActive()}<span class="space-tag adjusted">ADJUSTMENT ACTIVE</span>{:else}<span class="space-tag">NO ADJUSTMENT</span>{/if}
    </div>
    <div class="space-buttons">
      <button class="btn btn--container-details-modal btn-ghost btn-ghost--container-details-modal btn-small" onclick={resetAdjusted} disabled={savingAdjusted || !isAdjusted()}>
        Reset adjusted to physical
      </button>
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
  </div>
</details>

<!-- Overflow warning dialog -->
{#if overflowWarning}
  <div class="overflow-overlay" role="presentation" onclick={undoOverflow}>
    <div class="overflow-dialog" role="dialog" aria-modal="true" tabindex="-1" onclick={(e) => e.stopPropagation()} onkeydown={(e) => { if (e.key === 'Escape') undoOverflow(); }}>
      <h3>&#9888; Not enough space for the books</h3>
      <p class="overflow-message">
        {#if overflowWarning.kind === 'reset'}
          Resetting to the physical size
        {:else}
          This resize
        {/if}
        no longer fits {overflowWarning.data?.overflow_books?.length ?? 0} book(s) in
        <strong>{container?.display_label || 'this container'}</strong>.
      </p>
      {#if overflowWarning.data?.overflow_books?.length}
        <ul class="overflow-book-list">
          {#each overflowWarning.data.overflow_books as b (b.book_uuid)}
            <li>
              <span class="overflow-book-title">{b.title || 'Unknown title'}</span>
              <span class="overflow-book-dims">{Math.round(b.spine_length || 0)}&times;{Math.round(b.spine_width || 0)}&times;{Math.round(b.spine_depth || 0)} mm</span>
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
        <button class="overflow-btn" onclick={undoOverflow} disabled={resolvingOverflow}>{overflowWarning.kind === 'reset' ? 'Undo Reset' : 'Undo Resize'}</button>
        <button class="overflow-btn warn" onclick={() => resolveOverflow('inbox')} disabled={resolvingOverflow}>{#if resolvingOverflow}<span class="overflow-spinner"></span>{/if}Move to Inbox</button>
        <button class="overflow-btn danger" onclick={() => resolveOverflow('override')} disabled={resolvingOverflow}>{#if resolvingOverflow}<span class="overflow-spinner"></span>{/if}Override</button>
      </div>
    </div>
  </div>
{/if}
