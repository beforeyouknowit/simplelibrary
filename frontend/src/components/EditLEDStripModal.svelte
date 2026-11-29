<!-- EditLEDStripModal — the standalone numeric editor for one LED strip mapping
     (Phase 6). Replaces the old floating panel that used to live inside
     ContainerCanvas: pixel start/end, pixel pitch, installed width/height,
     mount offsets, edge position, and orientation. Placement (drag/resize/
     rotate) stays on the canvas; this modal is the home for the numbers.
     Opened from the canvas' in-canvas Edit button (re-clicking a selected
     strip) and from the ✎ on each mapping card in the Container Details
     modal's WLED list. -->
<script>
  import './EditLEDStripModal.css';
  import MaskedIcon from './icons/MaskedIcon.svelte';
  import { trapFocus } from '../lib/focus-trap.js';
  import { dockedStripOrigin, isEdgePosition, stripBodyMM, stripPitchMM } from '../lib/led-geometry.js';

  let {
    mapping = null, // the LEDMapping object being edited
    controller = null, // optional LEDController (pixel-count ceiling + name)
    container = null, // optional Container (physical mm dims — the offset anchors)
    open = $bindable(false),
    onSave = () => Promise.resolve(true), // receives the full updated mapping
    onCancel = () => {},
    onDelete = () => Promise.resolve(false), // called with the mapping; resolves true on success
  } = $props();

  // The four axis-aligned orientations. The model also has diagonal / zigzag
  // layouts, but WLED pixels are addressed along the strip's axis, so v1 only
  // offers the axis-aligned directions.
  const ORIENTATIONS = [
    { value: 'horizontal-lefttoright', label: 'Horizontal, left → right' },
    { value: 'horizontal-righttoleft', label: 'Horizontal, right → left' },
    { value: 'vertical-toptobottom', label: 'Vertical, top → bottom' },
    { value: 'vertical-bottomtotop', label: 'Vertical, bottom → top' },
  ];
  const AXIS_ALIGNED = new Set(ORIENTATIONS.map((o) => o.value));
  // Short forms the canvas' transformer writes ('horizontal' / 'vertical').
  function normaliseLayout(layout) {
    if (layout === 'horizontal') return 'horizontal-lefttoright';
    if (layout === 'vertical') return 'vertical-toptobottom';
    return layout || 'horizontal-lefttoright';
  }

  let modalEl = $state(null);
  $effect(() => {
    const el = modalEl;
    if (el && open) return trapFocus(el);
  });

  // When the delete confirm opens, move focus into it so Escape cancels the
  // confirm (and never the whole edit modal). The confirm is a sibling layer,
  // not a child of the modal, so the key event must land on the right layer.
  let confirmEl = $state(null);
  $effect(() => {
    if (confirmOpen && confirmEl) confirmEl.focus();
  });

  // All numeric fields are kept as strings so the user can clear them; they
  // are parsed + validated on save.
  let pixelStart = $state('');
  let pixelEnd = $state('');
  let stripWidth = $state('');
  let stripHeight = $state('');
  let stripLength = $state('');
  let offsetX = $state('');
  let offsetY = $state('');
  // The strip's densities (the wizard's Strip Ratio / range-step block): the
  // packaging's LED count per metre and the spec's addressable pixels per
  // metre. Blank = unknown (0) — the saved mapping keeps its stored value.
  let ledsPerM = $state('');
  let pxPerM = $state('');
  let position = $state('custom');
  let layout = $state('horizontal-lefttoright');
  let saving = $state(false);
  let error = $state('');
  let deleting = $state(false);
  let confirmOpen = $state(false);

  // --- The one model (lib/led-geometry.js, ticket 70 D1/D4) ---
  // The pitch is a READ-ONLY derivation, never an independent input: the
  // draft's px/m implies 1000 ÷ px/m and wins; the stored pitch is consulted
  // only when the draft has no px/m; the 10 mm drawing default is the last
  // resort. It follows the user's edits with no arbitration machinery — a
  // derivation can't disagree with its inputs.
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
  // A blank length field shows what the model derives (range × pitch) as its
  // placeholder; a blank save re-derives it (D4: "blank = re-derive").
  const lengthPlaceholder = $derived(
    stripLength === '' ? (estimateLength(pixelStart, pixelEnd, pitchMM) ?? '') : ''
  );

  // Re-seed the draft from the mapping whenever the modal opens.
  $effect(() => {
    if (!open || !mapping) return;
    pixelStart = String(mapping.pixel_start ?? 0);
    pixelEnd = String(mapping.pixel_end ?? 0);
    stripWidth = numStr(mapping.strip_width_mm);
    stripHeight = numStr(mapping.strip_height_mm);
    // Pitch needs no seed: it is a read-only derivation (the $derived above)
    // of the draft's px/m + the stored pitch, so it is consistent by
    // construction on every open (a stale stored pitch self-heals on read,
    // D5 — the drawing and the display both derive from the confirmed density).
    // A stored length is a user-confirmed figure (the wizard/modal saved it);
    // a missing length seeds BLANK — the placeholder shows what the model
    // derives, and a blank save re-derives (D4).
    stripLength = mapping.strip_length_mm > 0 ? numStr(mapping.strip_length_mm) : '';
    // Position + layout first: the offset conversion below is anchored to
    // the position. It computes from the MAPPING's values (pure uiViewFor) —
    // the draft mirrors them at seed time, and reading the draft here would
    // make this effect depend on every keystroke.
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
    // A stored 0 means "unknown" — show blank, not a misleading 0.
    ledsPerM = mapping.leds_per_m > 0 ? String(mapping.leds_per_m) : '';
    pxPerM = mapping.px_per_m > 0 ? String(mapping.px_per_m) : '';
    saving = false;
    deleting = false;
    confirmOpen = false;
    error = '';
  });

  // (The old lastTouched/lengthBaseline derivation effects lived here. The
  // one model deleted them: the pitch is the $derived above — a derivation,
  // not a draft — and a blank length re-derives on save, so no arbitration
  // or re-estimation machinery is needed.)

  // --- Position ↔ orientation constraint ---
  // A strip docked to a vertical edge (left/right) runs vertically; on a
  // horizontal edge (top/bottom) it runs horizontally. "Custom" (floating)
  // allows any orientation.
  const HORIZONTAL = ['horizontal-lefttoright', 'horizontal-righttoleft'];
  const VERTICAL = ['vertical-toptobottom', 'vertical-bottomtotop'];
  // "Forward" = the reading direction on its axis (left→right, top→bottom).
  // Used to preserve the user's directional intent when a position switch
  // forces a family change.
  const FORWARDED = new Set(['horizontal-lefttoright', 'vertical-toptobottom']);

  function validLayouts(positionValue) {
    if (positionValue === 'left' || positionValue === 'right') return VERTICAL;
    if (positionValue === 'top' || positionValue === 'bottom') return HORIZONTAL;
    return [...HORIZONTAL, ...VERTICAL];
  }

  function normaliseForPosition(layoutValue, positionValue) {
    const valid = validLayouts(positionValue);
    if (valid.includes(layoutValue)) return layoutValue;
    // An axis-aligned layout in the other family maps by direction (e.g.
    // horizontal left→right ↔ vertical top→bottom); anything else → the
    // family's first option.
    if (AXIS_ALIGNED.has(layoutValue)) {
      const forward = FORWARDED.has(layoutValue);
      const match = valid.find((v) => FORWARDED.has(v) === forward);
      if (match) return match;
    }
    return valid[0];
  }

  // An edge position silently re-normalises the draft so the select always
  // shows a valid value — including legacy mappings saved with a mismatched
  // pair (e.g. position 'left' + layout 'horizontal' from the old free-rotate
  // canvas). A floating strip may keep any orientation.
  $effect(() => {
    const l = layout;
    const p = position;
    if (!p || p === 'custom') return;
    const norm = normaliseForPosition(l, p);
    if (norm !== l) layout = norm;
  });

  function numStr(v) {
    return v === 0 || v ? String(v) : '';
  }

  // --- Mount offsets: the edge-anchored view over the stored top-left view ---
  // The mapping stores mount_offset_x/y as the strip's TOP-LEFT corner in mm
  // from the container's top-left (the canvas' drawing space; (0,0) is the
  // docked sentinel — the strip is centred + flush on its named edge). The
  // fields show the MOUNTING view instead: relative to the strip's docked
  // home on its edge — top/bottom: X from the horizontal centre; left/right:
  // Y from the vertical centre; the inboard axis is 0 at the edge (positive
  // into the container, negative outside it, for edge-case mountings). A
  // custom (floating) position keeps the raw top-left view.

  // The inboard-axis sign per edge, mapping the user's axis onto the canvas
  // axes (canvas +X = right, +Y = down): where "+" points into the box.
  const EDGE_AXES = {
    top: { x: 1, y: 1 },
    bottom: { x: 1, y: -1 },
    left: { x: 1, y: 1 },
    right: { x: -1, y: 1 },
  };

  const r2 = (n) => Math.round(n * 100) / 100;

  // The container's physical footprint in mm — the same 300×200 fallbacks
  // the canvas render uses when the container has no dimensions.
  function physicalSizeMM() {
    return { w: container?.width || 300, h: container?.height || 200 };
  }

  // The strip body dimensions in mm, exactly as the canvas draws them
  // (the one model's body length, thickness = strip width), oriented by the
  // position's family (edge positions force their family via validLayouts).
  // The draft's numeric view in the shape the geometry module expects
  // (blank fields = 0; the module's precedence chain handles unset values).
  // Reads the DRAFT state — call from handlers only, never from a $effect
  // (a state read inside an effect registers a dependency — the seed effect
  // computes from the mapping's values instead, or it would re-run on every
  // keystroke and re-seed over the user's input).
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
    // The strip body follows the one model (lib/led-geometry.js): a
    // confirmed length wins, else the range × the derived pitch — the same
    // geometry the canvas draws, so the offset anchors agree with it.
    const body = stripBodyMM(draftMapping());
    const thickness = parseNum(stripWidth) ?? mapping?.strip_width_mm ?? 12;
    return position === 'left' || position === 'right'
      ? { w: thickness, h: body }
      : { w: body, h: thickness };
  }

  // The docked home origin (mm from the container's top-left) — the shared
  // flush + centred dock rule, in mm. (Draft-based — handlers only.)
  function dockedOriginMM() {
    const { w, h } = physicalSizeMM();
    const s = stripSizeMM();
    return dockedStripOrigin(position, w, h, s.w, s.h);
  }

  // stored (top-left) → the fields' edge-anchored view, computed from an
  // explicit source — PURE over its arguments (it reads no component state),
  // so it is safe to call from inside the seed $effect. `m` is the
  // (mapping- or draft-shaped) object the body rule runs on via the one
  // model in lib/led-geometry.js.
  function uiViewFor(v) {
    const { sx, sy, pos, m, width, cW, cH } = v;
    if (!isEdgePosition(pos)) return { x: r2(sx), y: r2(sy) };
    // (0,0) is the docked sentinel: the strip is centred + flush, so the
    // mounting offsets are 0/0 (not "centred minus half the strip").
    if (sx === 0 && sy === 0) return { x: 0, y: 0 };
    const body = stripBodyMM(m);
    const thickness = parseNum(width) ?? 12;
    const sw = pos === 'left' || pos === 'right' ? thickness : body;
    const sh = pos === 'left' || pos === 'right' ? body : thickness;
    const d = dockedStripOrigin(pos, cW, cH, sw, sh);
    const a = EDGE_AXES[pos];
    return { x: r2(a.x * (sx - d.x)), y: r2(a.y * (sy - d.y)) };
  }

  // A position switch changes the anchor (the docked home) the offsets are
  // measured from, so re-derive the fields from the stored values rather
  // than carrying one edge's numbers across to a different anchor.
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

  // The one-line anchor explainer under the offset fields (follows the
  // position — the anchors differ per edge).
  function offsetAnchorHint() {
    if (position === 'top') return 'X from the horizontal centre (+ right) · Y from the top edge (+ into the container, − outside it)';
    if (position === 'bottom') return 'X from the horizontal centre (+ right) · Y from the bottom edge (+ into the container, − outside it)';
    if (position === 'left') return 'X from the left edge (+ into the container, − outside it) · Y from the vertical centre (+ down)';
    if (position === 'right') return 'X from the right edge (+ into the container, − outside it) · Y from the vertical centre (+ down)';
    return "From the container's top-left corner (free placement)";
  }

  // The pixel span the draft covers (for the info line + validation).
  const span = $derived.by(() => {
    const s = parseInt(pixelStart, 10);
    const e = parseInt(pixelEnd, 10);
    if (isNaN(s) || isNaN(e) || s < 0 || e < s) return null;
    return e - s + 1;
  });

  const layoutOptions = $derived.by(() => {
    const valid = validLayouts(position);
    const options = ORIENTATIONS.filter((o) => valid.includes(o.value));
    // A non-axis-aligned stored layout (diagonal / zigzag) keeps its "Other"
    // fallback only while floating — an edge position forces axis-aligned.
    if ((!position || position === 'custom') && layout && !AXIS_ALIGNED.has(layout)) {
      options.push({ value: layout, label: `Other (${layout})` });
    }
    return options;
  });

  function parseNum(v) {
    if (v === '' || v === null) return null;
    const n = parseFloat(v);
    return Number.isFinite(n) ? n : NaN;
  }

  // A length always reads with at least one trailing decimal: whole values
  // render "280.0", fractional values round to two decimals ("28.4").
  function fmtLength(mm) {
    const rounded = Math.round(mm * 100) / 100;
    return Number.isInteger(rounded) ? rounded.toFixed(1) : rounded.toFixed(2);
  }

  // The strip length the selected range implies: the pixel span × the pixel
  // pitch. Returns null when the inputs are incomplete, so the caller keeps
  // an existing value rather than blanking the field.
  function estimateLength(start, end, pitch) {
    const s = parseInt(start, 10);
    const e = parseInt(end, 10);
    const p = parseNum(pitch);
    if (Number.isNaN(s) || Number.isNaN(e) || s > e) return null;
    if (p === null || Number.isNaN(p) || p <= 0) return null;
    return fmtLength((e - s + 1) * p);
  }

  function validate() {
    const s = parseInt(pixelStart, 10);
    const e = parseInt(pixelEnd, 10);
    if (isNaN(s) || s < 0) return 'Sorry, the Pixel Start must be a whole number of 0 or more.';
    if (isNaN(e) || e < 0) return 'Sorry, the Pixel End must be a whole number of 0 or more.';
    if (s > e) return 'Sorry, the Pixel Start must be ≤ Pixel End.';
    const max = controller?.pixel_count;
    if (max > 0 && e >= max) {
      return `Sorry, the Pixel End must be below ${max} — this controller has ${max} pixels.`;
    }
    for (const [label, raw] of [
      ['Strip Width', stripWidth],
      ['Strip Thickness', stripHeight],
      ['Strip Length', stripLength],
    ]) {
      if (raw === '') continue; // optional — the mapping keeps its stored value
      const n = parseNum(raw);
      if (Number.isNaN(n)) return `${label} must be a number (mm).`;
      if (n < 0) return `${label} must be 0 or more.`;
    }
    // The offsets may be negative (a shift away from the edge's centre, or a
    // mounting outside the edge) — only the numeric form is validated.
    for (const [label, raw] of [['Offset X', offsetX], ['Offset Y', offsetY]]) {
      if (raw === '') continue; // optional — the mapping keeps its stored value
      if (Number.isNaN(parseNum(raw))) return `${label} must be a number (mm).`;
    }
    // The densities are optional (blank = keep the stored value) and
    // non-negative counts per metre, not millimetres.
    for (const [label, raw] of [
      ['LED count per meter', ledsPerM],
      ['Pixels per meter', pxPerM],
    ]) {
      if (raw === '') continue;
      const n = parseNum(raw);
      if (Number.isNaN(n)) return `${label} must be a number.`;
      if (n < 0) return `${label} must be 0 or more.`;
    }
    return '';
  }

  function handleSave(e) {
    e?.preventDefault?.();
    if (saving) return;
    const err = validate();
    if (err) {
      error = err;
      return;
    }
    saving = true;
    error = '';
    // The offset fields hold the edge-anchored mounting view; convert to the
    // stored top-left view (the canvas' drawing space) for the payload. A
    // cleared field keeps the mapping's stored value (per-field, like the
    // other optional fields).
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
    // The pitch is the one model's read-only derivation — sending it (a)
    // never fabricates a user figure and (b) self-heals a stale stored pitch
    // on save, the same way the wizard completes (D3).
    const savedPitch = r2(pitchMM);
    // A blank length re-derives from the range × the derived pitch (D4);
    // validate() above guarantees the span is valid when we get here.
    const derivedLength = span > 0 ? r2(span * pitchMM) : 0;
    const updated = {
      ...mapping,
      pixel_start: parseInt(pixelStart, 10),
      pixel_end: parseInt(pixelEnd, 10),
      pixel_pitch_mm: savedPitch,
      strip_width_mm: parseNum(stripWidth) ?? mapping.strip_width_mm ?? 0,
      strip_height_mm: parseNum(stripHeight) ?? mapping.strip_height_mm ?? 0,
      strip_length_mm: parseNum(stripLength) ?? (derivedLength > 0 ? derivedLength : (mapping.strip_length_mm ?? 0)),
      // 0 = the user left it blank; the server's update guard keeps the
      // stored density in that case (the Edit modal never wipes it).
      leds_per_m: parseNum(ledsPerM) ?? 0,
      px_per_m: parseNum(pxPerM) ?? 0,
      mount_offset_x: mountOffsetX,
      mount_offset_y: mountOffsetY,
      position,
      layout,
    };
    onSave(updated)
      .then((ok) => {
        if (ok) {
          open = false;
        } else {
          error = 'Sorry, the LED strip failed to save.';
        }
      })
      .catch(() => {
        error = 'Sorry, the LED strip failed to save.';
      })
      .finally(() => {
        saving = false;
      });
  }

  function handleCancel() {
    if (saving) return;
    open = false;
    onCancel();
  }

  // The delete path is two-stage (a double confirm): [Delete this mapping]
  // opens the warning, [Yes, delete this mapping] performs it. The parent
  // supplies the actual delete (onDelete); the modal owns the confirm UI.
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
        if (ok) {
          confirmOpen = false;
          open = false;
        } else {
          error = 'Sorry, the LED strip failed to delete.';
        }
      })
      .catch(() => {
        error = 'Sorry, the LED strip failed to delete.';
      })
      .finally(() => {
        deleting = false;
      });
  }

  function onConfirmKeydown(e) {
    if (e.key === 'Escape') {
      e.stopPropagation();
      cancelDelete();
    }
  }

  function onKeydown(e) {
    if (e.key === 'Escape') {
      e.stopPropagation();
      handleCancel();
    } else if (e.key === 'Enter' && e.target && e.target.tagName === 'INPUT') {
      // The old floating panel's keyboard contract: Enter commits the form.
      // (Browsers do the same natively for single-line inputs; this makes the
      // behaviour explicit and testable.)
      e.preventDefault();
      handleSave();
    }
  }

  function onOverlayClick(e) {
    if (e.target === e.currentTarget) handleCancel();
  }
</script>

{#if open && mapping}
  <div class="esm-overlay edit-led-strip-modal" onclick={onOverlayClick}>
    <div
      class="esm-modal"
      bind:this={modalEl}
      role="dialog"
      aria-label="Edit LED strip"
      tabindex="-1"
      onkeydown={onKeydown}
    >
      <div class="modal-header modal-header--edit-ledstrip-modal">
        <h3>Edit LED Strip{controller?.name ? ` — ${controller.name}` : ''}</h3>
        <button class="close-btn close-btn--edit-ledstrip-modal" title="Close" aria-label="Close" onclick={handleCancel}><MaskedIcon name="close" size="1em" /></button>
      </div>

      <form class="esm-body" onsubmit={handleSave}>
        <p class="esm-info">
          {#if span}
            <span class="esm-pixels">{span} pixel{span === 1 ? '' : 's'}</span>
            {#if controller?.pixel_count}
              <span class="esm-of">of {controller.pixel_count} on this controller</span>
            {/if}
          {:else}
            <span class="esm-pixels esm-invalid">pixel range is invalid</span>
          {/if}
        </p>

        <div class="esm-grid">
          <div class="esm-field">
            <label for="esm-pixel-start">Pixel Start</label>
            <input id="esm-pixel-start" type="number" min="0" step="1" bind:value={pixelStart} disabled={saving} />
          </div>
          <div class="esm-field">
            <label for="esm-pixel-end">Pixel End</label>
            <input id="esm-pixel-end" type="number" min="0" step="1" bind:value={pixelEnd} disabled={saving} />
          </div>
          <div class="esm-field">
            <label for="esm-pitch">Pixel Pitch (mm)</label>
            <input id="esm-pitch" type="number" min="0" step="0.1" readonly value={String(pitchDisplay)} disabled={saving} />
            <p class="esm-pitch-hint" id="esm-pitch-hint">read-only — {pitchSource}</p>
          </div>
          <div class="esm-field">
            <label for="esm-width">Strip Width (mm)</label>
            <input id="esm-width" type="number" min="0" step="0.5" placeholder="12" bind:value={stripWidth} disabled={saving} />
          </div>
          <div class="esm-field">
            <label for="esm-height">Strip Thickness (mm)</label>
            <input id="esm-height" type="number" min="0" step="0.5" placeholder="3" bind:value={stripHeight} disabled={saving} />
          </div>
          <div class="esm-field">
            <label for="esm-length">Strip Length (mm)</label>
            <input id="esm-length" type="number" min="0" step="0.1" placeholder={lengthPlaceholder} bind:value={stripLength} disabled={saving} />
            {#if stripLength === '' && lengthPlaceholder}
              <p class="esm-pitch-hint">blank — saves {lengthPlaceholder} mm (range × pitch)</p>
            {/if}
          </div>
          <div class="esm-field">
            <label for="esm-leds-per-m">LED count per meter (packaging)</label>
            <input id="esm-leds-per-m" type="number" min="0" step="1" placeholder="60" bind:value={ledsPerM} disabled={saving} />
          </div>
          <div class="esm-field">
            <label for="esm-px-per-m">Pixels per meter (spec)</label>
            <input id="esm-px-per-m" type="number" min="0" step="1" placeholder="20" bind:value={pxPerM} disabled={saving} />
          </div>
          <div class="esm-field">
            <label for="esm-offset-x">Offset X (mm)</label>
            <input id="esm-offset-x" type="number" step="1" bind:value={offsetX} disabled={saving} />
          </div>
          <div class="esm-field">
            <label for="esm-offset-y">Offset Y (mm)</label>
            <input id="esm-offset-y" type="number" step="1" bind:value={offsetY} disabled={saving} />
          </div>
          <div class="esm-field">
            <label for="esm-position">Position</label>
            <select id="esm-position" bind:value={position} disabled={saving} onchange={rederiveOffsets}>
              <option value="top">Top edge</option>
              <option value="bottom">Bottom edge</option>
              <option value="left">Left edge</option>
              <option value="right">Right edge</option>
              <option value="custom">Custom (floating)</option>
            </select>
          </div>
          <div class="esm-field esm-wide">
            <label for="esm-layout">Orientation (pixel direction)</label>
            <select id="esm-layout" bind:value={layout} disabled={saving}>
              {#each layoutOptions as o (o.value)}
                <option value={o.value}>{o.label}</option>
              {/each}
            </select>
          </div>
          <p class="esm-offset-hint esm-wide" id="esm-offset-hint">{offsetAnchorHint()}</p>
        </div>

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
    <div class="esm-confirm-overlay edit-led-strip-modal" role="presentation" onclick={cancelDelete}>
      <div
        class="esm-confirm-dialog"
        bind:this={confirmEl}
        tabindex="-1"
        role="alertdialog"
        aria-modal="true"
        aria-labelledby="esm-confirm-title"
        onkeydown={onConfirmKeydown}
        onclick={(e) => e.stopPropagation()}
      >
        <h3 id="esm-confirm-title">Delete this mapping?</h3>
        <p class="esm-confirm-message">Are you sure? This removes the LED strip's mapping from this container. You can add a new one anytime from the Add LED Strip wizard.</p>
        <div class="esm-confirm-actions">
          <button type="button" class="btn-cancel btn-cancel--edit-ledstrip-modal" onclick={cancelDelete} disabled={deleting}><MaskedIcon name="close" size="1em" /> Cancel</button>
          <button type="button" class="btn-delete" onclick={confirmDelete} disabled={deleting}>{#if deleting}Deleting…{:else}<MaskedIcon name="delete" size="1em" /> Yes, delete this mapping{/if}</button>
        </div>
      </div>
    </div>
  {/if}
{/if}


