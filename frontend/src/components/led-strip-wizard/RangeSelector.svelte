<script>
  import { listLEDMappings, listContainers } from '../../lib/api.js';
  import MaskedIcon from '../icons/MaskedIcon.svelte';
  import WLEDIdentifyButton from '../WLEDIdentifyButton.svelte';
  import { fittedAnchors } from '../../lib/range-fit.js';

  let {
    pixelStart = $bindable(1),
    pixelEnd = $bindable(10),
    maxPixels = $bindable(0),
    layout = $bindable('horizontal-lefttoright'),
    // The last range write came from a number-field keystroke (the debounced
    // fit) vs pointer input (the instant fit). The parent writes it for
    // programmatic edits (the summary canvas); the selector's own inputs and
    // drag write it back.
    editByKeyboard = $bindable(false),
    container = null,
    containers = [],
    selectedControllerUUID = '',
    selectedOutput = null,
  } = $props();

  // The strip runs right-to-left (or bottom-to-top): the range anchors are
  // mirrored, and the own-section bar mirrors with them.
  const swapped = $derived(layout === 'horizontal-righttoleft' || layout === 'vertical-bottomtotop');

  // The lit (new) selection as a real, DRAGGABLE bar: its left/width as a
  // percentage of the line. The bar is the only non-thumb visual between the
  // sections layer and the range inputs (see the template's Z-order note).
  const barPct = $derived.by(() => {
    if (
      !Number.isFinite(pixelStart) ||
      !Number.isFinite(pixelEnd) ||
      !Number.isFinite(maxPixels) ||
      maxPixels <= 1 ||
      pixelStart > pixelEnd
    )
      return null;
    const pct = (v) => ((v - 1) / (maxPixels - 1)) * 100;
    const l = pct(pixelStart);
    const r = pct(pixelEnd);
    return { left: l, width: Math.max(r - l, 0) };
  });

  // The midpoint of the selected range as a percentage of the track width —
  // centres the range-step Identify button on the lit (white) line. Clamped
  // so the button stays inside the visible track when the range hugs an edge.
  const rangeMidPct = $derived.by(() => {
    if (!Number.isFinite(pixelStart) || !Number.isFinite(pixelEnd) || maxPixels <= 1) return 50;
    const mid = ((pixelStart - 1 + pixelEnd - 1) / 2) / (maxPixels - 1) * 100;
    return Math.min(88, Math.max(12, mid));
  });

  // Existing mapped sections on the selected output (the visual-selector
  // context): the library's stored mappings, converted into the output's
  // LOCAL 1-based space (the same conversion the save path uses in reverse),
  // clamped to the current strip with a truncated flag for the rest.
  let allMappings = $state([]);
  // The /all fetch lifecycle, for the bare-line note below: the sections
  // layer is data-driven, so an empty or failed load would otherwise read
  // as the mapped-section features being gone.
  let sectionsLoaded = $state(false);
  let sectionsLoadFailed = $state(false);
  let labelMap = $state({}); // container_uuid → display_label
  // (The swap direction itself lives in `layout` above — the `swapped`
  // derived from it mirrors this container's own mapped section, and the
  // save records it on the mapping.)
  let sectionsSeq = 0; // stale-response guard for the load below
  let lineEl = $state(null); // the .slider-line (drag-scale reference)
  let barDrag = $state(null); // in-flight whole-bar drag (see below)

  // The selected output's sections, local + 1-based ("C-3" and friends).
  // `own` marks this wizard's container's existing mapping. While the range
  // is swapped, the OWN section's displayed span is mirrored (the same
  // physical strip, run the other way) — the raw local span is mirrored
  // BEFORE the off-strip check + clamp, so a swapped truncated section
  // re-clamps correctly and a second press restores the original. Other
  // containers' sections are separate strips and stay put.
  const mappedSections = $derived.by(() => {
    if (!selectedOutput || !Number.isFinite(maxPixels) || maxPixels < 1) return [];
    const base = selectedOutput.pixel_start ?? 0;
    const out = [];
    for (const m of allMappings) {
      if (m.controller_uuid !== selectedControllerUUID) continue;
      if ((m.output ?? 0) !== (selectedOutput.index ?? 0)) continue;
      const own = m.belongs_to_container === (container?.container_uuid || '');
      let s = (m.pixel_start ?? 0) - base + 1;
      let e = (m.pixel_end ?? 0) - base + 1;
      if (swapped && own) {
        const t = s;
        s = maxPixels - e + 1;
        e = maxPixels - t + 1;
      }
      if (e < 1 || s > maxPixels) continue; // fully off the current strip
      let truncated = false;
      if (s < 1) { s = 1; truncated = true; }
      if (e > maxPixels) { e = maxPixels; truncated = true; }
      out.push({
        uuid: m.mapping_uuid,
        label: labelMap[m.belongs_to_container] || '?',
        start: s,
        end: e,
        truncated,
        own,
      });
    }
    return out.sort((a, b) => a.start - b.start);
  });

  // Sections the NEW selection overlaps — the red diagonal-stripe conflict,
  // the warning text and the arrow. Includes this wizard's own container's
  // mapping: the overlap still means the same physical pixels are driven
  // twice (re-configuring the same strip is expected — the save overwrites
  // it, but the user should see the overlap while choosing).
  const conflicts = $derived(
    mappedSections.filter((s) => s.start <= pixelEnd && s.end >= pixelStart)
  );

  // The horizontal centre of the (merged) conflict region, as a % of the
  // line — the warning text + red arrow sit above it and follow the anchors
  // as the range moves.
  const conflictSpan = $derived.by(() => {
    if (!conflicts.length || maxPixels <= 1) return null;
    let s = Infinity;
    let e = -Infinity;
    for (const c of conflicts) {
      s = Math.min(s, Math.max(c.start, pixelStart));
      e = Math.max(e, Math.min(c.end, pixelEnd));
    }
    if (s > e) return null;
    const pct = (v) => ((v - 1) / (maxPixels - 1)) * 100;
    return { midPct: (pct(s) + pct(e)) / 2 };
  });

  // A quiet explainer under the line for the two "bare line" states (a
  // failed /all fetch, or a successful one with no section on this output) —
  // otherwise an empty mapped-sections layer reads as the features being
  // gone. Absent once sections exist (or the line is degenerate).
  const sectionsNote = $derived.by(() => {
    if (!sectionsLoaded) return '';
    if (sectionsLoadFailed) return 'Sorry, the existing mappings could not be loaded — the line shows only your new selection.';
    if (maxPixels > 1 && mappedSections.length === 0) return 'No existing mappings on this output yet.';
    return '';
  });

  // Load the library's LED mappings (and the container labels, if the host
  // didn't provide its list) while the range step is live (this component
  // only mounts on that step). The sections are static context — they don't
  // change while the user drags.
  $effect(() => {
    if (!selectedControllerUUID || !selectedOutput) return;
    let cancelled = false;
    const seq = ++sectionsSeq;
    sectionsLoaded = false;
    sectionsLoadFailed = false;
    listLEDMappings()
      .then((res) => {
        if (cancelled || seq !== sectionsSeq) return;
        allMappings = res?.success ? res.data || [] : [];
        sectionsLoadFailed = !res?.success;
        sectionsLoaded = true;
      })
      .catch(() => {
        if (!cancelled && seq === sectionsSeq) {
          allMappings = [];
          sectionsLoadFailed = true;
          sectionsLoaded = true;
        }
      });
    const sources = containers.length ? containers : null;
    if (sources) {
      const map = {};
      for (const c of sources) {
        if (c.container_uuid && c.display_label) map[c.container_uuid] = c.display_label;
      }
      labelMap = map;
    } else {
      listContainers()
        .then((res) => {
          if (cancelled || seq !== sectionsSeq) return;
          const map = {};
          for (const c of res?.success ? res.data || [] : []) {
            if (c.container_uuid && c.display_label) map[c.container_uuid] = c.display_label;
          }
          labelMap = map;
        })
        .catch(() => {});
    }
    return () => {
      cancelled = true;
    };
  });

  // Whole-bar drag: the lit bar moves the selection as a block — the pixel
  // COUNT is preserved; only an anchor thumb resize changes it. The bar sits
  // below the range inputs in z-order, so a grab near a thumb resolves to
  // the thumb (the pointer only reaches the bar between the anchors).
  function beginBarDrag(e) {
    if (maxPixels <= 1 || barDrag) return;
    e.preventDefault();
    const rect = lineEl?.getBoundingClientRect();
    if (!rect || rect.width <= 0) return;
    barDrag = {
      startX: e.clientX,
      startPixel: pixelStart,
      width: Math.max(pixelEnd - pixelStart + 1, 1),
      pxPerPixel: rect.width / (maxPixels - 1),
    };
    try { e.currentTarget.setPointerCapture(e.pointerId); } catch { /* jsdom */ }
  }

  function moveBarDrag(e) {
    if (!barDrag) return;
    editByKeyboard = false; // pointer input fits instantly (see the fit below)
    const k = Math.round((e.clientX - barDrag.startX) / barDrag.pxPerPixel);
    // Clamp so the whole (preserved-width) block stays inside 1..maxPixels.
    const ns = Math.min(Math.max(barDrag.startPixel + k, 1), maxPixels - barDrag.width + 1);
    pixelStart = ns;
    pixelEnd = ns + barDrag.width - 1;
  }

  function endBarDrag(e) {
    if (!barDrag) return;
    barDrag = null;
    try { e.currentTarget.releasePointerCapture(e.pointerId); } catch { /* jsdom */ }
  }

  // Keep the range inputs mutually consistent — the range "fit". The two
  // number fields and the two slider thumbs share the same values; the fit
  // is what a completed selection may be: a cleared field (NaN) collapses,
  // both anchors are held inside the output's 1..maxPixels pixel space, and
  // a crossed pair collapses to a single pixel (Start follows End — the
  // resolution the fit always used).
  //
  // WHEN the fit runs depends on the input's source. A slider thumb or the
  // whole-bar drag always emits a COMPLETE, in-range pair — the instant fit
  // is what a smooth drag feels like, so pointer input applies it now. A
  // NUMBER-FIELD keystroke does not: entering "60" passes through the
  // partial "6", and an instant fit would read that partial as the committed
  // value and drag the other anchor onto it (the typed-60-lands-6 jump).
  // A keyboard edit therefore defers the fit 300 ms — each further
  // keystroke resets the quiet window, so a completed number is never
  // corrected mid-entry; when the window closes, the fit runs and the
  // warning layers (the overlap stripes, the pixel count) settle on the
  // corrected range, prompting a re-look. The Identify button is told the
  // output's space (its maxPixels prop) so it can hold its run through the
  // window instead of arming a mid-edit partial.
  const RANGE_FIT_DEBOUNCE_MS = 300;
  let rangeFitTimer = null; // non-reactive: a pending deferred fit

  function fitRange() {
    const { s, e } = fittedAnchors(pixelStart, pixelEnd, maxPixels);
    if (s !== pixelStart) pixelStart = s;
    if (e !== pixelEnd) pixelEnd = e;
  }

  $effect(() => {
    // Read the values (registers the effect's dependencies).
    const s = pixelStart;
    const e = pixelEnd;
    const m = maxPixels;
    const f = fittedAnchors(s, e, m);
    if (f.s === s && f.e === e) {
      // Already consistent: drop any pending deferred fit (a completed
      // number resolved the partial before the quiet window closed).
      if (rangeFitTimer) {
        clearTimeout(rangeFitTimer);
        rangeFitTimer = null;
      }
      return;
    }
    if (rangeFitTimer) clearTimeout(rangeFitTimer);
    if (editByKeyboard) {
      rangeFitTimer = setTimeout(() => {
        rangeFitTimer = null;
        fitRange();
      }, RANGE_FIT_DEBOUNCE_MS);
    } else {
      rangeFitTimer = null;
      fitRange();
    }
    return () => {
      // Leaving the step unmounts this component — a deferred fit must not
      // fire onto a dead selector (the parent owns the range state).
      if (rangeFitTimer) {
        clearTimeout(rangeFitTimer);
        rangeFitTimer = null;
      }
    };
  });

  // Mirror the selected range onto the far end of the output — the strip
  // runs the other way. The range's width is preserved; both anchors move
  // to their mirrored positions, and the mapping's LAYOUT direction toggles
  // with them (persisted on save — the mirror of the mirror is the
  // identity, so a second press restores). The `swapped` derived mirrors
  // the display of this container's own mapped section (see mappedSections),
  // so the black bar moves with the selection.
  function swapRange() {
    editByKeyboard = false; // a mirrored pair is complete — the fit is instant
    layout = {
      'horizontal-lefttoright': 'horizontal-righttoleft',
      'horizontal-righttoleft': 'horizontal-lefttoright',
      'vertical-toptobottom': 'vertical-bottomtotop',
      'vertical-bottomtotop': 'vertical-toptobottom',
    }[layout] || 'horizontal-lefttoright';
    // Mirror both anchors to the opposite end of the 1..maxPixels range.
    // The mirror of the mirror is the identity, so a second press restores.
    const start = pixelStart;
    const end = pixelEnd;
    pixelStart = maxPixels - end + 1;
    pixelEnd = maxPixels - start + 1;
  }
</script>

<div class="pixel-range-control">
  <div class="range-display">
    <label class="range-field">Start
      <input type="number" min="1" max={maxPixels} bind:value={pixelStart} oninput={() => (editByKeyboard = true)} class="range-input" />
    </label>
    <label class="range-field">End
      <input type="number" min="1" max={maxPixels} bind:value={pixelEnd} oninput={() => (editByKeyboard = true)} class="range-input" />
    </label>
    <button
      type="button"
      class="btn btn--ledstrip-wizard btn-secondary btn-secondary--ledstrip-wizard range-swap-btn"
      title="Move the selection to the opposite end of the strip (press again to restore)"
      onclick={swapRange}
    >
      <MaskedIcon name="reflection" size="1em" /> Horizontal swap
    </button>
    <span class="pixel-count">{pixelEnd - pixelStart + 1} pixels</span>
  </div>

  <div class="range-identify-row">
    <div class="range-identify-anchor" style={`left: ${rangeMidPct}%;`}>
      <!-- "Countless" = the identify run HOLDS (no auto-stop, no
           countdown): it lights ONLY the selected range, keeps
           playing until [Next] / close / save (the button's unmount
           stops it; a server-side backstop covers a dead browser),
           and re-fires on the new range when the selection changes
           while it plays (direct visual feedback of where the range
           sits on the physical strip). `autoStart` fires it once on
           entering the step — the identify is the range tool's
           feedback, so it shouldn't wait for a second press; a
           manual stop is respected (no nagging re-fire). -->
      <WLEDIdentifyButton
        controllerUuid={selectedControllerUUID}
        output={selectedOutput?.index ?? -1}
        buttonClass="lszw-range-identify"
        countless
        autoStart
        pixelStart={pixelStart}
        pixelEnd={pixelEnd}
        maxPixels={maxPixels}
      />
    </div>
  </div>

  <!-- The overlap warning row: ALWAYS present (fixed height so the
       modal doesn't grow/shrink); the text + arrow are hidden when
       there's no conflict. The arrow is X-clamped to stay in view. -->
  <div class="range-conflict-row">
    {#if conflicts.length}
      <div class="range-conflict" style={`left: ${Math.min(80, Math.max(20, conflictSpan?.midPct ?? 50))}%;`}>
        <span class="range-conflict-text" role="alert">This range overlaps with an existing mapping.</span>
        <span class="range-conflict-arrow" aria-hidden="true"></span>
      </div>
    {/if}
  </div>

  <div class="dual-slider">
    <!-- Simplified dual slider using two range inputs. Layer stack
         (bottom → top): the grey base line, the existing mapped
         sections, the lit (draggable) selection bar, the conflict
         stripes, the two anchor thumbs. -->
    <div class="slider-track">
      <div class="slider-line" bind:this={lineEl}></div>

      {#if maxPixels > 1 && mappedSections.length}
        <div class="mapped-layer" aria-hidden="true">
          {#each mappedSections as s (s.uuid)}
            {@const sPct = ((s.start - 1) / (maxPixels - 1)) * 100}
            {@const ePct = ((s.end - 1) / (maxPixels - 1)) * 100}
            <div
              class="mapped-section"
              class:truncated={s.truncated}
              style={`left: ${sPct}%; width: ${Math.max(ePct - sPct, 0.2)}%;`}
              title={`${s.label} — pixels ${s.start}–${s.end}${s.truncated ? ' (truncated)' : ''}`}
            >
              <!-- The positioning classes live on a wrapper span: MaskedIcon's
                   root is a block, so a `class` on the tag would never reach
                   the glyph span (and this component's scope id would not
                   match the wizard's scoped CSS anyway). -->
              <span class="mapped-handle mapped-handle--start"><MaskedIcon name="select" size={30} colorVar="--color-text-muted" /></span>
              <span class="mapped-handle mapped-handle--end"><MaskedIcon name="select" size={30} colorVar="--color-text-muted" /></span>
            </div>
          {/each}
        </div>
      {/if}

      {#if barPct}
        <div
          class="lit-range-hit"
          class:dragging={!!barDrag}
          style={`left: ${barPct.left}%; width: ${barPct.width}%;`}
          onpointerdown={beginBarDrag}
          onpointermove={moveBarDrag}
          onpointerup={endBarDrag}
          onpointercancel={endBarDrag}
          title="Drag to move the selection — the anchor handles resize it"
        >
          <div class="lit-range"></div>
        </div>
      {/if}

      {#if maxPixels > 1 && conflicts.length}
        <div class="conflict-layer" aria-hidden="true">
          {#each conflicts as c (c.uuid)}
            {@const cS = Math.max(c.start, pixelStart)}
            {@const cE = Math.min(c.end, pixelEnd)}
            <div
              class="conflict-stripes"
              style={`left: ${((cS - 1) / (maxPixels - 1)) * 100}%; width: ${(Math.max(cE - cS, 0) / (maxPixels - 1)) * 100}%;`}
            ></div>
          {/each}
        </div>
      {/if}

      <input
        type="range"
        min="1"
        max={maxPixels}
        bind:value={pixelStart}
        oninput={() => (editByKeyboard = false)}
        class="slider-start"
      />
      <input
        type="range"
        min="1"
        max={maxPixels}
        bind:value={pixelEnd}
        oninput={() => (editByKeyboard = false)}
        class="slider-end"
      />
    </div>

    <div class="slider-labels">
      <span class="slider-label slider-label--first">1</span>
      {#each mappedSections as s (s.uuid)}
        <span class="section-label" style={`left: ${(((s.start + s.end) / 2) - 1) / (maxPixels - 1) * 100}%;`}>
          {s.label}{#if s.truncated}<br />Truncated{/if}
        </span>
      {/each}
      <span class="slider-label slider-label--last">{maxPixels}</span>
    </div>
  </div>

  {#if sectionsNote}
    <p class="range-sections-note" class:error={sectionsLoadFailed} role="status">
      {sectionsNote}
    </p>
  {/if}

  <p class="help-text">Use the Identify buttons above to light the whole output — count your strip's pixels from its start edge.</p>
</div>
