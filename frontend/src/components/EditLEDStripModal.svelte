<!-- EditLEDStripModal — the standalone numeric editor for one LED strip mapping.
     Placement (drag/resize/rotate) stays on the canvas; this modal is the
     home for the numbers. Opened from the canvas' in-canvas Edit button and
     from the ✎ on each mapping card in the Container Details modal. -->
<script>
  import './EditLEDStripModal.css';
  import MaskedIcon from './icons/MaskedIcon.svelte';
  import { trapFocus } from '../lib/focus-trap.js';
  import { dockedStripOrigin, isEdgePosition, stripBodyMM, stripPitchMM } from '../lib/led-geometry.js';
  import {
    r2, parseNum, numStr, estimateLength,
    ORIENTATIONS, AXIS_ALIGNED, normaliseLayout, validLayouts, normaliseForPosition,
    EDGE_AXES, uiViewFor, offsetAnchorHint, validateForm,
  } from '../lib/edit-led-strip-form.js';
  import EditLEDStripFields from './edit-led-strip/EditLEDStripFields.svelte';
  import EditLEDStripConfirm from './edit-led-strip/EditLEDStripConfirm.svelte';

  let {
    mapping = null,
    controller = null,
    container = null,
    open = $bindable(false),
    onSave = () => Promise.resolve(true),
    onCancel = () => {},
    onDelete = () => Promise.resolve(false),
  } = $props();

  let modalEl = $state(null);
  $effect(() => {
    const el = modalEl;
    if (el && open) return trapFocus(el);
  });

  let pixelStart = $state('');
  let pixelEnd = $state('');
  let stripWidth = $state('');
  let stripHeight = $state('');
  let stripLength = $state('');
  let offsetX = $state('');
  let offsetY = $state('');
  let ledsPerM = $state('');
  let pxPerM = $state('');
  let position = $state('custom');
  let layout = $state('horizontal-lefttoright');
  let saving = $state(false);
  let error = $state('');
  let deleting = $state(false);
  let confirmOpen = $state(false);

  // --- Pitch derivation (the one model) ---
  const pitchMM = $derived(
    stripPitchMM({
      px_per_m: parseNum(pxPerM) ?? 0,
      pixel_pitch_mm: mapping?.pixel_pitch_mm ?? 0,
    })
  );
  const pitchDisplay = $derived(r2(pitchMM));
  const pitchSource = $derived(
    (parseNum(pxPerM) ?? 0) > 0
      ? `derived from ${pxPerM} px/m`
      : (mapping?.pixel_pitch_mm > 0 ? 'stored value' : '10 mm drawing default')
  );

  const lengthPlaceholder = $derived(
    stripLength === '' ? (estimateLength(pixelStart, pixelEnd, pitchMM) ?? '') : ''
  );

  // --- Seed from mapping on open ---
  $effect(() => {
    if (!open || !mapping) return;
    pixelStart = String(mapping.pixel_start ?? 0);
    pixelEnd = String(mapping.pixel_end ?? 0);
    stripWidth = numStr(mapping.strip_width_mm);
    stripHeight = numStr(mapping.strip_height_mm);
    stripLength = mapping.strip_length_mm > 0 ? numStr(mapping.strip_length_mm) : '';
    position = mapping.position || 'custom';
    layout = normaliseLayout(mapping.layout);
    const ui = uiViewFor({
      sx: mapping.mount_offset_x ?? 0,
      sy: mapping.mount_offset_y ?? 0,
      pos: mapping.position || 'custom',
      m: {
        pixel_start: mapping.pixel_start ?? 0,
        pixel_end: mapping.pixel_end ?? 0,
        px_per_m: mapping.px_per_m ?? 0,
        pixel_pitch_mm: mapping.pixel_pitch_mm ?? 0,
        strip_length_mm: mapping.strip_length_mm ?? 0,
      },
      width: mapping.strip_width_mm ?? null,
      cW: container?.width || 300,
      cH: container?.height || 200,
    });
    offsetX = numStr(ui.x);
    offsetY = numStr(ui.y);
    ledsPerM = mapping.leds_per_m > 0 ? String(mapping.leds_per_m) : '';
    pxPerM = mapping.px_per_m > 0 ? String(mapping.px_per_m) : '';
    saving = false;
    deleting = false;
    confirmOpen = false;
    error = '';
  });

  // --- Position ↔ orientation constraint ---
  $effect(() => {
    const l = layout;
    const p = position;
    if (!p || p === 'custom') return;
    const norm = normaliseForPosition(l, p);
    if (norm !== l) layout = norm;
  });

  // --- Derived display values ---
  const span = $derived.by(() => {
    const s = parseInt(pixelStart, 10);
    const e = parseInt(pixelEnd, 10);
    if (isNaN(s) || isNaN(e) || s < 0 || e < s) return null;
    return e - s + 1;
  });

  const layoutOptions = $derived.by(() => {
    const valid = validLayouts(position);
    const options = ORIENTATIONS.filter((o) => valid.includes(o.value));
    if ((!position || position === 'custom') && layout && !AXIS_ALIGNED.has(layout)) {
      options.push({ value: layout, label: `Other (${layout})` });
    }
    return options;
  });

  const offsetHint = $derived(offsetAnchorHint(position));

  // --- Geometry helpers (draft-based, handlers only) ---
  function physicalSizeMM() {
    return { w: container?.width || 300, h: container?.height || 200 };
  }

  function draftMapping() {
    return {
      pixel_start: parseInt(pixelStart, 10) || 0,
      pixel_end: parseInt(pixelEnd, 10) || 0,
      px_per_m: parseNum(pxPerM) ?? 0,
      pixel_pitch_mm: mapping?.pixel_pitch_mm ?? 0,
      strip_length_mm: parseNum(stripLength) ?? 0,
    };
  }

  function stripSizeMM() {
    const body = stripBodyMM(draftMapping());
    const thickness = parseNum(stripWidth) ?? mapping?.strip_width_mm ?? 12;
    return position === 'left' || position === 'right'
      ? { w: thickness, h: body }
      : { w: body, h: thickness };
  }

  function dockedOriginMM() {
    const { w, h } = physicalSizeMM();
    const s = stripSizeMM();
    return dockedStripOrigin(position, w, h, s.w, s.h);
  }

  function rederiveOffsets() {
    const ui = uiViewFor({
      sx: mapping?.mount_offset_x ?? 0,
      sy: mapping?.mount_offset_y ?? 0,
      pos: position,
      m: draftMapping(),
      width: parseNum(stripWidth) ?? mapping?.strip_width_mm ?? 12,
      cW: container?.width || 300,
      cH: container?.height || 200,
    });
    offsetX = numStr(ui.x);
    offsetY = numStr(ui.y);
  }

  // --- Save / Cancel / Delete ---
  function handleSave(e) {
    e?.preventDefault?.();
    if (saving) return;
    const err = validateForm({
      pixelStart, pixelEnd, stripWidth, stripHeight, stripLength,
      offsetX, offsetY, ledsPerM, pxPerM,
      maxPixels: controller?.pixel_count || 0,
    });
    if (err) { error = err; return; }
    saving = true;
    error = '';
    const uiX = parseNum(offsetX);
    const uiY = parseNum(offsetY);
    let mountOffsetX = mapping.mount_offset_x ?? 0;
    let mountOffsetY = mapping.mount_offset_y ?? 0;
    if (isEdgePosition(position)) {
      const dock = dockedOriginMM();
      const s = EDGE_AXES[position];
      if (uiX !== null) mountOffsetX = r2(dock.x + s.x * uiX);
      if (uiY !== null) mountOffsetY = r2(dock.y + s.y * uiY);
    } else {
      if (uiX !== null) mountOffsetX = r2(uiX);
      if (uiY !== null) mountOffsetY = r2(uiY);
    }
    const savedPitch = r2(pitchMM);
    const derivedLength = span > 0 ? r2(span * pitchMM) : 0;
    const updated = {
      ...mapping,
      pixel_start: parseInt(pixelStart, 10),
      pixel_end: parseInt(pixelEnd, 10),
      pixel_pitch_mm: savedPitch,
      strip_width_mm: parseNum(stripWidth) ?? mapping.strip_width_mm ?? 0,
      strip_height_mm: parseNum(stripHeight) ?? mapping.strip_height_mm ?? 0,
      strip_length_mm: parseNum(stripLength) ?? (derivedLength > 0 ? derivedLength : (mapping.strip_length_mm ?? 0)),
      leds_per_m: parseNum(ledsPerM) ?? 0,
      px_per_m: parseNum(pxPerM) ?? 0,
      mount_offset_x: mountOffsetX,
      mount_offset_y: mountOffsetY,
      position,
      layout,
    };
    onSave(updated)
      .then((ok) => {
        if (ok) { open = false; }
        else { error = 'Sorry, the LED strip failed to save.'; }
      })
      .catch(() => { error = 'Sorry, the LED strip failed to save.'; })
      .finally(() => { saving = false; });
  }

  function handleCancel() {
    if (saving) return;
    open = false;
    onCancel();
  }

  function requestDelete() {
    if (saving || deleting) return;
    confirmOpen = true;
  }

  function cancelDelete() {
    if (deleting) return;
    confirmOpen = false;
  }

  function confirmDelete() {
    if (deleting) return;
    deleting = true;
    error = '';
    onDelete(mapping)
      .then((ok) => {
        if (ok) { confirmOpen = false; open = false; }
        else { error = 'Sorry, the LED strip failed to delete.'; }
      })
      .catch(() => { error = 'Sorry, the LED strip failed to delete.'; })
      .finally(() => { deleting = false; });
  }

  function onKeydown(e) {
    if (e.key === 'Escape') {
      e.stopPropagation();
      handleCancel();
    } else if (e.key === 'Enter' && e.target && e.target.tagName === 'INPUT') {
      e.preventDefault();
      handleSave();
    }
  }

  function onOverlayClick(e) {
    if (e.target === e.currentTarget) handleCancel();
  }
</script>

{#if open && mapping}
  <div class="esm-overlay edit-led-strip-modal" role="presentation" onclick={onOverlayClick}>
    <div class="esm-modal" bind:this={modalEl} role="dialog" aria-label="Edit LED strip" tabindex="-1" onkeydown={onKeydown}>
      <div class="modal-header modal-header--edit-ledstrip-modal">
        <h3>Edit LED Strip{controller?.name ? ` — ${controller.name}` : ''}</h3>
        <button class="close-btn close-btn--edit-ledstrip-modal" title="Close" aria-label="Close" onclick={handleCancel}><MaskedIcon name="close" size="1em" /></button>
      </div>

      <form class="esm-body" onsubmit={handleSave}>
        <EditLEDStripFields
          bind:pixelStart
          bind:pixelEnd
          bind:stripWidth
          bind:stripHeight
          bind:stripLength
          bind:offsetX
          bind:offsetY
          bind:ledsPerM
          bind:pxPerM
          bind:position
          bind:layout
          {span}
          pixelCount={controller?.pixel_count || 0}
          {pitchDisplay}
          {pitchSource}
          {lengthPlaceholder}
          {layoutOptions}
          {offsetHint}
          {saving}
          onPositionChange={rederiveOffsets}
        />

        {#if error}
          <p class="esm-error">{error}</p>
        {/if}

        <div class="esm-actions">
          <button type="button" class="btn-delete" onclick={requestDelete} disabled={saving || deleting}><MaskedIcon name="delete" size="1em" /> Delete this mapping</button>
          <button type="button" class="btn-cancel btn-cancel--edit-ledstrip-modal" onclick={handleCancel} disabled={saving}><MaskedIcon name="close" size="1em" /> Cancel</button>
          <button type="submit" class="btn-confirm" disabled={saving || deleting}>{#if saving}Saving…{:else}<MaskedIcon name="check" size="1em" /> Save{/if}</button>
        </div>
      </form>
    </div>
  </div>

  {#if confirmOpen}
    <EditLEDStripConfirm
      {deleting}
      onCancel={cancelDelete}
      onConfirm={confirmDelete}
    />
  {/if}
{/if}
