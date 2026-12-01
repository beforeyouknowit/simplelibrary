<!-- LED Strip Configuration Wizard -->
<script>
  import './LEDStripWizard.css';
  import { onMount } from 'svelte';
  import MaskedIcon from './icons/MaskedIcon.svelte';
  import {
    listLEDControllers,
    listContainers,
    getLEDMappingsByContainer,
    getLEDControllerOutputs,
    saveOutputRatio,
    scanNetworkDevices,
    listLEDMappings,
    refreshLEDEffectTable
  } from '../lib/api.js';
  import {
    needsRatioConfirmation,
    ratioOptions as typeRatioOptions,
    ratioHelperTexts,
    densityInfo
  } from '../lib/ledStripTypes.js';
  import WLEDIdentifyButton from './WLEDIdentifyButton.svelte';
  import ContainerCanvas from './ContainerCanvas.svelte';
  import StripDensityFields from './StripDensityFields.svelte';
  import { stripPitchMM, stripBodyMM } from '../lib/led-geometry.js';
  import { wledControllerStatus } from '../lib/stores.js';

  let {
    container = $bindable(null),
    controllers = [],
    // The host's container list — used for the mapped-section label lookup
    // (UUID → display label); a fetch of listContainers() covers hosts that
    // don't have one handy.
    containers = [],
    onCompleted = () => {},
    onCancelled = () => {},
  } = $props();

  // Live per-controller connectivity from the backend's
  // wled_controller_status channel (Option B) wins over the `connected` flag
  // on the (polled) controller list; fall back to the flag until the first
  // live snapshot lands.
  function isConnected(ctrl) {
    const live = $wledControllerStatus;
    if (ctrl.controller_uuid in live) return !!live[ctrl.controller_uuid];
    return !!ctrl.connected;
  }

  // Wizard steps as a DYNAMIC, key-based flow — the Strip Ratio step is
  // inserted/removed as the selected output's type demands, so a fixed
  // 3-step list would go stale (and an index-based current step would
  // point at the wrong step after the flow's length changed):
  //   [ratio] → controller → range → summary.
  const STEP_LABELS = {
    ratio: 'Strip Ratio',
    controller: 'Controller & Strip',
    range: 'Pixel Range &\nEdge Position',
    summary: 'Summary',
  };
  // null = "the flow's first step" (re-derived as the flow changes): the
  // wizard opens on whichever step the flow starts with.
  let currentStepKey = $state(null);
  // The user made a MANUAL pick in the controller step. Until then the
  // (preselected) output's Strip Ratio step sits at the FRONT of the flow
  // (your spec: before Controller & Strip); after a manual pick it moves to
  // just before the range step.
  let userInteracted = $state(false);
  const stepLabels = $derived(stepFlow.map((k) => STEP_LABELS[k]));
  const currentStepIndex = $derived(currentStepKey ? stepFlow.indexOf(currentStepKey) : 0);
  const stepKey = $derived(currentStepKey ?? stepFlow[0]);
  const totalSteps = $derived(stepFlow.length);

  // Step 0 data.
  let selectedControllerUUID = $state('');
  // The output's device index; null = none picked yet.
  let selectedOutputIndex = $state(null);
  // The selected controller's declared outputs (live read, or the saved
  // snapshot when the box is unreachable).
  let outputs = $state([]);
  let outputsSource = $state(''); // "live" | "snapshot" ("" = unknown / errored)
  let outputsError = $state('');
  let loadingOutputs = $state(false);
  // This container's own saved mappings (fetched during the controller
  // pre-selection): when the outputs load with a choice to make, the step-0
  // pre-select lands on the output the mapping already occupies.
  let containerMappings = $state([]);

  // Step 1 data — LOCAL to the selected output, 1-based: 1..maxPixels.
  // There is no "0th pixel" — the first pixel is 1. The stored / canvas
  // space is 0-based; the conversion happens at the boundaries below
  // (editorMappings, handleComplete, handleEditorChange).
  let pixelStart = $state(1);
  let pixelEnd = $state(10);
  let maxPixels = $state(0);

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
  // (The swap direction itself now lives in `layout` below — the `swapped`
  // derived from it mirrors this container's own mapped section, and the
  // save records it on the mapping.)
  let sectionsSeq = 0; // stale-response guard for the load below
  let lineEl = $state(null); // the .slider-line (drag-scale reference)
  let barDrag = $state(null); // in-flight whole-bar drag (see below)

  // The midpoint of the selected range as a percentage of the track width —
  // centres the range-step Identify button on the lit (white) line. Clamped
  // so the button stays inside the visible track when the range hugs an edge.
  const rangeMidPct = $derived.by(() => {
    if (!Number.isFinite(pixelStart) || !Number.isFinite(pixelEnd) || maxPixels <= 1) return 50;
    const mid = ((pixelStart - 1 + pixelEnd - 1) / 2) / (maxPixels - 1) * 100;
    return Math.min(88, Math.max(12, mid));
  });

  // Edge-position data (step 1, merged with the range).
  let position = $state('top'); // 'top', 'bottom', 'left', 'right', or custom string
  let customPosition = $state('');
  // The mapping's direction/orientation — the model's layout enum (the
  // [Horizontal swap] toggles its direction half; see swapRange). A saved
  // existing mapping's RTL/BTT direction pre-arms it (see the effect below).
  let layout = $state('horizontal-lefttoright');
  const orientation = $derived(layout.startsWith('vertical') ? 'vertical' : 'horizontal');
  // The strip runs right-to-left (or bottom-to-top): the range anchors are
  // mirrored, the own-section bar mirrors, and the save records it.
  const swapped = $derived(layout === 'horizontal-righttoleft' || layout === 'vertical-bottomtotop');
  let mountOffsetX = $state(0);
  let mountOffsetY = $state(0);

  // Strip Ratio step state: the in-flight choice for the selected output.
  // The PERSISTED ratio lives on the output binding (saveOutputRatio); these
  // are the wizard's unsaved working values until [Save] lands.
  let ratioSelection = $state(''); // '' | a ratio string | 'custom'
  let ratioCustomValue = $state('');
  let ratioSaved = $state(false);
  let ratioPersisted = $state(false); // a save that actually landed (summary source)
  let ratioSaving = $state(false);
  let ratioSaveError = $state('');
  let ratioSave409 = $state(false); // unconfigured controller — may still proceed
  // The in-flight save's promise (not template-reactive). [Save] and
  // [Next] can both fire in quick succession; the second call awaits THIS
  // promise instead of firing a duplicate request that would early-return
  // false and strand the step.
  let ratioSavePromise = null;
  // The density block's values: shared between the ratio step (non-1:1) and
  // the range step's dimmed copy (1:1) — only one is rendered at a time.
  let ratioLedsPerM = $state(null);
  let ratioPxPerM = $state(null);
  // The [Custom length] override on the range step — v1: UI-only (the saved
  // mapping keeps the standard physical-fit cap).
  let customLength = $state(false);

  const ratioTypeData = $derived(
    selectedOutput ? typeRatioOptions(selectedOutput.type, selectedOutput.era) : null
  );
  const ratioChoice = $derived.by(() => {
    if (!ratioSelection) return null;
    const n = ratioSelection === 'custom' ? parseInt(ratioCustomValue, 10) : parseInt(ratioSelection, 10);
    return Number.isFinite(n) && n >= 1 && n <= 64 ? n : null;
  });
  const ratioOptions = $derived(
    ratioTypeData
      ? [...ratioTypeData.options.map((o) => ({ value: String(o), label: `${o}x LEDs` })), { value: 'custom', label: 'Custom' }]
      : []
  );
  const ratioHelper = $derived(
    selectedOutput ? ratioHelperTexts(selectedOutput.type_name, selectedOutput.type, selectedOutput.era) : null
  );

  // The effective ratio for the range step's physical readouts: the
  // in-flight choice, else the persisted one, else the type table's value.
  const effectiveRatio = $derived.by(() => {
    if (ratioChoice) return ratioChoice;
    if (selectedOutput && selectedOutput.ratio > 0) return selectedOutput.ratio;
    return ratioTypeData?.options?.[0] ?? 1;
  });

  // The range step's physical readout: virtual px/m (the user's spec number,
  // else packaging ÷ ratio, else the type's typical density ÷ ratio — the
  // optional-with-inference rule), the edge-fit cap, the est. max current.
  const densityReadout = $derived.by(() => {
    if (!selectedOutput) return null;
    const info = densityInfo(selectedOutput.type, selectedOutput.era);
    let v = null;
    if (ratioPxPerM) v = ratioPxPerM;
    else if (ratioLedsPerM) v = ratioLedsPerM / effectiveRatio;
    else if (info.densities.length) {
      // The table's middle typical density (60 for 30/60/144 — the classic).
      v = info.densities[Math.floor(info.densities.length / 2)] / effectiveRatio;
    }
    if (!Number.isFinite(v) || v <= 0) return null;
    const edgeMm = getEdgeLength();
    const fitted = edgeMm > 0 ? Math.max(1, Math.floor((edgeMm / 1000) * v)) : null;
    const rangeLen = pixelEnd - pixelStart + 1;
    const current = info.maxCurrentMA ? Math.round(rangeLen * info.maxCurrentMA) : null;
    const virtualPxm = Math.round(v * 10) / 10;
    return {
      virtualPxm: Number.isInteger(virtualPxm) ? virtualPxm : virtualPxm.toFixed(1),
      fitted,
      current,
      overCap: fitted != null && !customLength && rangeLen > fitted,
    };
  });

  // The summary's Physical:Virtual row: the in-flight choice, else the
  // persisted ratio, else the type table — hidden for a plain 1:1 strip
  // with nothing confirmed.
  const summaryRatioValue = $derived(
    ratioChoice ??
    (selectedOutput && selectedOutput.ratio > 0 ? selectedOutput.ratio : null) ??
    (effectiveRatio > 1 ? effectiveRatio : null)
  );

  // Editor (step 3) mapping — derived live from wizard state so the canvas
  // always reflects current values (no stale redraw after drag/resize).
  // ContainerCanvas counts the strip from the range, position-independent.
  let editorMappings = $derived([{
    mapping_uuid: 'new',
    // The canvas addresses pixels 0-based (local to the output); the wizard
    // state is 1-based, so convert down.
    pixel_start: Math.max(pixelStart - 1, 0),
    pixel_end: pixelEnd - 1,
    position: position === 'custom' ? customPosition : position,
    layout,
    mount_offset_x: mountOffsetX,
    mount_offset_y: mountOffsetY,
    // No hardcoded pitch: the canvas derives it from the confirmed densities
    // (lib/led-geometry.js — a px/m implies 1000 ÷ px/m, else the 10 mm
    // default), so the preview matches what will be saved.
    strip_width_mm: 12,
    // The confirmed densities ride along so the summary canvas's dot count
    // matches what will be saved.
    leds_per_m: Number(ratioLedsPerM) || 0,
    px_per_m: Number(ratioPxPerM) || 0,
  }]);

  // The selected output object: the picked index, or — a controller with
  // exactly one output renders no nested tiles, so picking the card picks
  // that output.
  const selectedOutput = $derived(
    outputs.find((o) => o.index === selectedOutputIndex) || (outputs.length === 1 ? outputs[0] : null)
  );

  // The Strip Ratio step's existence condition: the output's type is a
  // known non-1:1 construction, and its confirmed ratio is unknown (0 —
  // never asked yet) or invalidated (the device now declares a different
  // type for the output; the server joins both flags onto the output).
  const outputNeedsRatio = $derived(
    !!selectedOutput &&
    selectedOutput.addressable &&
    needsRatioConfirmation(selectedOutput.type, selectedOutput.era) &&
    !(selectedOutput.ratio > 0 && !selectedOutput.ratio_invalidated)
  );
  const stepFlow = $derived(
    outputNeedsRatio
      ? userInteracted
        ? ['controller', 'ratio', 'range', 'summary']
        : ['ratio', 'controller', 'range', 'summary']
      : ['controller', 'range', 'summary']
  );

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
  // didn't provide its list) whenever the range step is live. The sections
  // are static context — they don't change while the user drags.
  $effect(() => {
    if (stepKey !== 'range' || !selectedControllerUUID || !selectedOutput) return;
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
    rangeEditByKeyboard = false; // pointer input fits instantly (see the fit above)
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

  // Loading states
  let loadingControllers = $state(true);

  // Load controllers on mount, then pre-select step 0 (see below)
  onMount(async () => {
    await loadControllers();
    await preselectController();
    // A preselect may have landed: refresh the effect table it resolves
    // against (a manual controller pick does the same, below).
    refreshEffectTable();
  });

  // Re-read the selected controller's effect table from the device (one small
  // GET; the stored copy is what effect-by-name resolution consults). The
  // failure is non-fatal by design — the stored table, then the stock table,
  // keep serving — so this never surfaces an error in the wizard.
  async function refreshEffectTable() {
    if (!selectedControllerUUID) return;
    try {
      const result = await refreshLEDEffectTable({ controller_uuid: selectedControllerUUID });
      if (result.success === false) {
        console.warn('Effect-table refresh ignored (its stored/stock table keeps serving):', result.error);
      }
    } catch (err) {
      console.warn('Effect-table refresh unavailable:', err);
    }
  }

  async function loadControllers() {
    loadingControllers = true;
    try {
      const result = await listLEDControllers();
      if (result.success) {
        controllers = result.data || [];
      }
    } catch (err) {
      console.error('Sorry, controllers failed to load:', err);
    } finally {
      loadingControllers = false;
    }
  }

  // "C-3" → "C-2": the letter prefix kept, the trailing number decremented.
  function previousSiblingLabel(label) {
    const m = String(label || '').match(/^([A-Za-z]+)-?(\d+)$/);
    if (!m) return null;
    const n = parseInt(m[2], 10);
    if (!Number.isFinite(n) || n <= 1) return null;
    return `${m[1]}-${n - 1}`;
  }

  // A container's saved LED mappings, in stored order: the controller
  // pre-selection reads their controllers; the outputs load reads the first
  // one's output.
  async function mappingsForContainer(containerUUID) {
    try {
      const res = await getLEDMappingsByContainer(containerUUID);
      if (res.success) {
        return res.data || [];
      }
    } catch (err) {
      console.error('Sorry, the container LED mappings failed to load:', err);
    }
    return [];
  }

  // Step-0 pre-selection: the previously-numbered same-shelf container's
  // controller first ("C-3" → C-2's controller — adjacent containers often
  // share a physically-wired controller), falling back to this container's
  // own mapping, then the first connected controller, then none. The
  // controller LIST itself stays library-only: no auto-import of mDNS
  // discoveries (Scan Network remains the manual discovery path).
  async function preselectController() {
    if (!container?.container_uuid) return;
    const candidates = [];

    const prevLabel = previousSiblingLabel(container.display_label);
    if (prevLabel && container.belongs_to_shelf) {
      try {
        const res = await listContainers();
        if (res.success) {
          const siblings = (res.data || []).filter(
            (c) =>
              c.belongs_to_shelf === container.belongs_to_shelf &&
              c.container_uuid !== container.container_uuid &&
              String(c.display_label || '').toLowerCase() === prevLabel.toLowerCase()
          );
          for (const sib of siblings) {
            candidates.push(
              ...(await mappingsForContainer(sib.container_uuid)).map((m) => m.controller_uuid).filter(Boolean)
            );
          }
        }
      } catch (err) {
        console.error('Sorry, sibling containers failed to load:', err);
      }
    }

    const ownMappings = await mappingsForContainer(container.container_uuid);
    containerMappings = ownMappings;
    candidates.push(...ownMappings.map((m) => m.controller_uuid).filter(Boolean));

    const connected = controllers.find((c) => isConnected(c));
    if (connected) candidates.push(connected.controller_uuid);

    selectedControllerUUID =
      candidates.find((u) => u && controllers.some((c) => c.controller_uuid === u)) || '';
  }

  // Trigger network scan and reload controllers after a delay
  async function handleScanNetwork() {
    try {
      await scanNetworkDevices();
      // Wait a few seconds for the scan to complete, then reload
      setTimeout(async () => {
        await loadControllers();
      }, 3000);
    } catch (err) {
      console.error('Sorry, the network scan failed to trigger:', err);
    }
  }

  // The selected controller's declared outputs: a live read of the device,
  // falling back (server-side) to the saved confirmed-outputs snapshot when
  // the box is unreachable. Re-runs whenever the picked controller changes.
  $effect(() => {
    const uuid = selectedControllerUUID;
    if (!uuid) {
      outputs = [];
      selectedOutputIndex = null;
      outputsSource = '';
      outputsError = '';
      return;
    }
    let cancelled = false;
    loadingOutputs = true;
    outputsError = '';
    outputs = [];
    selectedOutputIndex = null;
    getLEDControllerOutputs(uuid)
      .then((res) => {
        if (cancelled) return;
        if (res?.success && res.data?.outputs) {
          outputs = res.data.outputs.outputs || [];
          outputsSource = res.data.source || 'live';
          const addressable = outputs.filter((o) => o.addressable);
          if (addressable.length === 1) {
            // A single addressable output needs no further choice.
            selectedOutputIndex = addressable[0].index;
          } else if (addressable.length > 1) {
            // A choice to make: land on the output this container's existing
            // mapping already occupies — but only while we are on that
            // mapping's own controller (a manual switch to another box gets a
            // fresh, unpreselected choice). The range step's mapped-section
            // context only shows for that output, so opening anywhere else
            // lands on a bare line.
            const mapped = containerMappings[0];
            if (mapped?.controller_uuid === uuid) {
              const target = addressable.find((o) => o.index === (mapped.output ?? 0));
              if (target) selectedOutputIndex = target.index;
            }
          }
        } else {
          outputsSource = '';
          // Log the raw server error for diagnostics; show the user a
          // friendly message (the raw text includes URLs, TCP details, etc.).
          if (res?.error) console.error('[LEDStripWizard] outputs fetch failed:', res.error);
          outputsError = 'Sorry, couldn\u2019t connect to the WLED controller.';
        }
      })
      .catch(() => {
        if (!cancelled) outputsError = 'could not read the controller outputs';
      })
      .finally(() => {
        if (!cancelled) loadingOutputs = false;
      });
    return () => {
      cancelled = true;
    };
  });

  // Navigation — key-based (the flow's length is dynamic, so indexes are
  // derived positions, never stored state).
  async function nextStep() {
    const idx = currentStepIndex;
    const nextKey = stepFlow[idx + 1];
    if (!nextKey) return;
    if (stepKey === 'ratio' && !ratioSaved && ratioChoice) {
      // The [Save] button does the same thing; Next just refuses to strand
      // an unsaved choice. A 409 (unconfigured controller) still proceeds:
      // the wizard can map from the live read, and the step asks again next
      // time the output is configured.
      const ok = await saveRatio();
      if (!ok && !ratioSave409) return;
    }
    if (nextKey === 'range') {
      // Entering the range step: its space is the selected output's declared
      // length (the live read beats the saved snapshot); 256 is the
      // last-resort ceiling when the device reports none.
      const len = selectedOutput?.pixel_len;
      maxPixels = Number.isFinite(len) && len > 0 ? len : 256;
    }
    currentStepKey = nextKey;
  }

  function previousStep() {
    if (currentStepIndex > 0) {
      currentStepKey = stepFlow[currentStepIndex - 1] ?? 'controller';
    }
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
  let rangeEditByKeyboard = false; // non-reactive: the last write's source

  // The pure fit — total and idempotent (running it on already-fitted
  // values is a no-op), shared by the effect, the debounce timer, and the
  // save path.
  function fittedAnchors(start, end, max) {
    const hi = Math.max(1, max);
    let s = Number.isFinite(start) ? start : 1;
    let e = Number.isFinite(end) ? end : s;
    s = Math.min(Math.max(s, 1), hi);
    e = Math.min(Math.max(e, 1), hi);
    if (s > e) s = e;
    return { s, e };
  }

  function fitRange() {
    if (stepKey !== 'range') return; // a timer that outlived the step
    const { s, e } = fittedAnchors(pixelStart, pixelEnd, maxPixels);
    if (s !== pixelStart) pixelStart = s;
    if (e !== pixelEnd) pixelEnd = e;
  }

  $effect(() => {
    // Read the values (registers the effect's dependencies).
    const s = pixelStart;
    const e = pixelEnd;
    const m = maxPixels;
    if (stepKey !== 'range') {
      if (rangeFitTimer) {
        clearTimeout(rangeFitTimer);
        rangeFitTimer = null;
      }
      return;
    }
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
    if (rangeEditByKeyboard) {
      rangeFitTimer = setTimeout(() => {
        rangeFitTimer = null;
        fitRange();
      }, RANGE_FIT_DEBOUNCE_MS);
    } else {
      rangeFitTimer = null;
      fitRange();
    }
  });

  // Mirror the selected range onto the far end of the output — the strip
  // runs the other way. The range's width is preserved; both anchors move
  // to their mirrored positions, and the mapping's LAYOUT direction toggles
  // with them (persisted on save — the mirror of the mirror is the
  // identity, so a second press restores). The derived `swapped` mirrors
  // the display of this container's own mapped section (see mappedSections),
  // so the black bar moves with the selection.
  function swapRange() {
    rangeEditByKeyboard = false; // a mirrored pair is complete — the fit is instant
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

  // Edge position selection: sets the orientation, keeping the strip's
  // DIRECTION when the orientation doesn't change (a Top strip that runs
  // right-to-left stays so when re-mounted on the Bottom edge).
  function handlePositionSelect(pos) {
    if (pos === 'custom') {
      position = customPosition || 'Custom';
    } else {
      position = pos;
    }
    const newOrientation = pos === 'custom' ? 'horizontal' : (pos === 'left' || pos === 'right') ? 'vertical' : 'horizontal';
    if (newOrientation !== orientation) {
      layout = newOrientation === 'vertical' ? 'vertical-toptobottom' : 'horizontal-lefttoright';
    }
  }

  // Editor emits live edits; sync into wizard display state.
  // No feedback loop: the editor only emits from user actions, never from renderAll().
  function handleEditorChange(m) {
    rangeEditByKeyboard = false; // canvas pointer input fits instantly (see the fit above)
    // The canvas emits 0-based pixels; the wizard state is 1-based.
    pixelStart = m.pixel_start + 1;
    pixelEnd = m.pixel_end + 1;
    // The canvas can only change the ORIENTATION (it cannot see the
    // direction) — keep the direction half when the orientation is the same.
    if (m.layout) {
      const mOrientation = m.layout.startsWith('vertical') ? 'vertical' : 'horizontal';
      if (mOrientation !== orientation) {
        layout = mOrientation === 'vertical' ? 'vertical-toptobottom' : 'horizontal-lefttoright';
      }
    }
    mountOffsetX = m.mount_offset_x ?? 0;
    mountOffsetY = m.mount_offset_y ?? 0;
    position = (m.position === 'custom') ? 'custom' : (m.position || position);
    if (m.position === 'custom') customPosition = customPosition || 'Custom';
  }

  function getControllerName() {
    const ctrl = controllers.find(c => c.controller_uuid === selectedControllerUUID);
    return ctrl ? ctrl.name : 'Unknown Controller';
  }

  function getEdgeLength() {
    switch (position) {
      case 'top':
      case 'bottom':
        return container?.width || 300;
      case 'left':
      case 'right':
        return container?.height || 200;
      default:
        return 0;
    }
  }

  // Complete wizard and save mapping. The wizard's range is LOCAL to the
  // selected output (0..len-1); the saved mapping is GLOBAL on the device,
  // so shift the range by the output's pixel_start before emitting.
  //
  // (Any in-flight identify run is stopped by the identify button's unmount
  // hook — leaving a step or closing the modal both unmount it — so there is
  // nothing to stop here.)
  function handleComplete() {
    const base = selectedOutput?.pixel_start ?? 0;
    // The one model (lib/led-geometry.js): a fresh mapping
    // completes with its derived pitch (1000 ÷ px/m when a spec density was
    // confirmed, else the drawing default) and the body length it will draw
    // (range × pitch) — the canvas and the all-shelves summary then agree
    // without further guessing.
    const pxm = Number(ratioPxPerM) || 0;
    // The anchors may still be mid-edit (the range fit is debounced 300 ms
    // after the last keystroke): save the FITTED range, so a [Save] click
    // inside the quiet window never commits a partial, crossed, or
    // out-of-space value (fitted is a no-op once the fit has landed).
    const fit = fittedAnchors(pixelStart, pixelEnd, maxPixels);
    const pseudo = {
      pixel_start: base + (fit.s - 1),
      pixel_end: base + (fit.e - 1),
      px_per_m: pxm,
      pixel_pitch_mm: 0,
      strip_length_mm: 0,
    };
    onCompleted({
      container_uuid: container.container_uuid,
      controller_uuid: selectedControllerUUID,
      // 0-based stored space: the 1-based wizard range shifted onto the
      // output's device offset.
      pixel_start: pseudo.pixel_start,
      pixel_end: pseudo.pixel_end,
      output: selectedOutput?.index ?? 0,
      position: position === 'custom' ? customPosition : position,
      layout,
      mount_offset_x: mountOffsetX,
      mount_offset_y: mountOffsetY,
      // The density block's values (0 = the user left them blank): the
      // saved mapping's canvas drawing follows the packaging density.
      leds_per_m: Number(ratioLedsPerM) || 0,
      px_per_m: pxm,
      pixel_pitch_mm: stripPitchMM(pseudo),
      strip_length_mm: stripBodyMM(pseudo),
    });
  }

  // Persist the in-flight ratio choice on the output binding (the wizard's
  // [Save] button; nextStep auto-calls it the same way). 200 = persisted;
  // 409 (unconfigured controller) is reported but non-blocking (see
  // nextStep); anything else blocks the step.
  async function saveRatio() {
    if (!ratioChoice || !selectedControllerUUID || !selectedOutput) return false;
    if (ratioSaving) {
      // A save is already in flight (e.g. [Save] clicked, then [Next]):
      // await the SAME request and report its outcome — never race a
      // duplicate that would resolve `false` while the first is still open.
      return ratioSavePromise ? await ratioSavePromise : false;
    }
    ratioSaving = true;
    ratioSaveError = '';
    ratioSave409 = false;
    const run = (async () => {
      try {
        const res = await saveOutputRatio(selectedControllerUUID, selectedOutput.index, ratioChoice);
        if (res?.success && res.status === 200) {
          ratioSaved = true;
          ratioPersisted = true;
          return true;
        }
        ratioSaveError = res?.error || 'could not save the strip ratio';
        ratioSave409 = res?.status === 409;
        if (ratioSave409) {
          // The 409 error text is the explainer; the step may still proceed.
          ratioSaved = true;
        }
        return false;
      } catch (err) {
        console.error('Sorry, the strip ratio could not be saved:', err);
        ratioSaveError = 'could not save the strip ratio';
        return false;
      }
    })();
    ratioSavePromise = run;
    try {
      return await run;
    } finally {
      ratioSaving = false;
      ratioSavePromise = null;
    }
  }

  // Re-seed the ratio step whenever the output behind it changes: the choice
  // resets to the type's first plausible option (the step only renders while
  // the ratio is UNKNOWN, so there is no saved value to restore), the custom
  // entry, the density block and the save state start fresh for the new
  // strip. (Runs on the initial load too: the preselected output.)
  $effect(() => {
    const info = selectedOutput ? typeRatioOptions(selectedOutput.type, selectedOutput.era) : null;
    ratioSelection = info && info.options.length ? String(info.options[0]) : '';
    ratioCustomValue = '';
    ratioSaved = false;
    ratioPersisted = false;
    ratioSaveError = '';
    ratioSave409 = false;
    ratioSavePromise = null;
    ratioLedsPerM = null;
    ratioPxPerM = null;
    customLength = false;
  });

  // The helper paragraphs carry **bold** runs; split them for the template.
  function splitBold(text) {
    return String(text)
      .split(/\*\*(.+?)\*\*/g)
      .map((part, i) => ({ text: part, bold: i % 2 === 1 }))
      .filter((p) => p.text);
  }

  // An existing mapping on this container sets the strip's DIRECTION: its
  // saved layout pre-arms the swap state, so the range step opens with the
  // own-section bar + the new selection in the saved orientation (the
  // "swap didn't move the existing mapping's highlight" fix, round 1).
  $effect(() => {
    const own = containerMappings.find((m) => m.belongs_to_container === container?.container_uuid);
    if (own?.layout && (own.layout.includes('righttoleft') || own.layout.includes('bottomtotop'))) {
      layout = own.layout;
    }
  });

  // Validation for proceeding to next step
  function canProceed() {
    switch (stepKey) {
      case 'controller':
        if (!selectedControllerUUID) return false;
        // A single-output controller: the card IS the output selection —
        // and only an addressable one can take a mapping.
        if (outputs.length === 1) return !!outputs[0].addressable;
        return !!selectedOutput;
      case 'range':
        // The merged step: the range must be sane (1-based) AND an edge
        // chosen (position defaults to 'top' — the check guards a cleared value).
        return (
          pixelStart >= 1 &&
          pixelStart <= pixelEnd &&
          pixelEnd <= maxPixels &&
          (position !== '' || customPosition !== '')
        );
      case 'ratio':
        // A confirmed (or custom) ratio is required — the step's whole job.
        return !!ratioChoice;
      default:
        return true;
    }
  }
</script>

<div class="wizard-container">
  <!-- Wizard Header -->
  <div class="wizard-header wizard-header--ledstrip-wizard">
    <h3>LED Strip Configuration</h3>
    <button class="close-btn close-btn--ledstrip-wizard" onclick={onCancelled}><MaskedIcon name="close" size="1em" /></button>
  </div>

  <!-- Progress Bar -->
  <div class="progress-bar progress-bar--ledstrip-wizard">
    {#each stepLabels as label, i}
      {@const lines = label.split('\n')}
      <div 
        class="progress-step progress-step--ledstrip-wizard" 
        class:active={i === currentStepIndex}
        class:completed={i < currentStepIndex}
      >
        <span class="step-number">{#if i < currentStepIndex}<MaskedIcon name="check" size="1em" />{:else}{i + 1}{/if}</span>
        <span class="step-label">{#each lines as line, i2}{#if i2 > 0}<br />{/if}{line}{/each}</span>
      </div>
    {/each}
  </div>

  <!-- Step Content -->
  <div class="wizard-content wizard-content--ledstrip-wizard">
    <!-- Strip Ratio: present only while the selected output's type needs a
         confirmed physical:virtual ratio (see outputNeedsRatio). -->
    {#if stepKey === 'ratio'}
      <div class="step-content">
        <h4>Strip Ratio</h4>
        {#if selectedOutput && ratioHelper}
          <p class="step-description ratio-help">
            {#each splitBold(ratioHelper.line1) as part (part.text)}
              {#if part.bold}<strong>{part.text}</strong>{:else}{part.text}{/if}
            {/each}
          </p>
          <p class="step-description ratio-help">
            {#each splitBold(ratioHelper.line2) as part (part.text)}
              {#if part.bold}<strong>{part.text}</strong>{:else}{part.text}{/if}
            {/each}
          </p>
          <p class="step-description ratio-help">{ratioHelper.line3}</p>

          <div class="ratio-select-row">
            <label class="ratio-select-label" for="ratio-select">Physical LEDs per virtual pixel:</label>
            <select id="ratio-select" class="ratio-select" bind:value={ratioSelection}>
              {#each ratioOptions as opt (opt.value)}
                <option value={opt.value}>{opt.label}</option>
              {/each}
            </select>
            {#if ratioSelection === 'custom'}
              <input
                class="ratio-custom"
                type="number"
                min="1"
                max="64"
                inputmode="numeric"
                placeholder="e.g. 4"
                bind:value={ratioCustomValue}
                aria-label="Custom physical LEDs per virtual pixel"
              />
            {/if}
            <button
              type="button"
              class="btn btn--ledstrip-wizard btn-primary btn-primary--ledstrip-wizard ratio-save-btn"
              disabled={!ratioChoice || ratioSaving}
              onclick={saveRatio}
            >
              {ratioPersisted ? 'Saved ✓' : ratioSaving ? 'Saving…' : 'Save'}
            </button>
          </div>
          {#if ratioSaveError}
            <p class="ratio-save-error" role="alert">{ratioSaveError}</p>
          {/if}

          <!-- Illustration placeholders: one 100px row per option (Custom
               included), full modal width — the horizontal-tiling SVGs slot
               in later. Row clicks and the dropdown stay in sync. -->
          <div class="ratio-illustrations" role="group" aria-label="Physical LED illustrations">
            {#each ratioOptions as opt (opt.value)}
              {@const isSel = ratioSelection === opt.value}
              <div
                class="ratio-illustration"
                class:selected={isSel}
                role="button"
                tabindex="0"
                aria-pressed={isSel}
                onclick={() => (ratioSelection = opt.value)}
                onkeydown={(e) => {
                  if (e.key === 'Enter' || e.key === ' ') {
                    e.preventDefault();
                    ratioSelection = opt.value;
                  }
                }}
              >
                <span class="ratio-illustration-label">{opt.label} per virtual pixel</span>
                <span class="ratio-illustration-placeholder">illustration coming soon</span>
              </div>
            {/each}
          </div>

          {#if ratioChoice}
            <p class="ratio-summary">
              You've selected <strong>{ratioChoice} physical LED{ratioChoice > 1 ? 's' : ''} on your strip</strong>
              which map to <strong>1 addressable pixel</strong> in this segment's mapping.
            </p>
          {/if}

          <StripDensityFields
            bind:ledsPerM={ratioLedsPerM}
            bind:pxPerM={ratioPxPerM}
            code={selectedOutput.type}
            era={selectedOutput.era || 'modern'}
            ratio={ratioChoice ?? (selectedOutput.ratio > 0 ? selectedOutput.ratio : null)}
          />
        {/if}
      </div>

    <!-- Step: Select Controller & Output -->
    {:else if stepKey === 'controller'}
      <div class="step-content">
        <h4>Select the Controller &amp; Output</h4>
        <p class="step-description">Choose the controller that drives this container's LED strip, then the output the strip is wired to. Use the Identify buttons to light each one and match it to the physical strip.</p>

        {#if loadingControllers}
          <div class="loading-state loading-state--ledstrip-wizard">Loading controllers...</div>
        {:else if controllers.length === 0}
          <div class="empty-state empty-state--ledstrip-wizard">
            <p>No WLED controllers in your library yet.</p>
            <button class="btn btn--ledstrip-wizard btn-secondary btn-secondary--ledstrip-wizard" onclick={handleScanNetwork}>Scan Network</button>
          </div>
        {:else}
          <div class="controller-list">
            {#each controllers as controller (controller.controller_uuid)}
              {@const isSelected = selectedControllerUUID === controller.controller_uuid}
              <div 
                class="controller-card controller-card--ledstrip-wizard"
                class:selected={isSelected}
                onclick={() => {
                  // Only a DIFFERENT controller resets the output pick: clicks
                  // inside the card (tiles, the identify button) bubble here,
                  // and re-selecting the same card must not wipe the pick.
                  if (selectedControllerUUID !== controller.controller_uuid) {
                    selectedControllerUUID = controller.controller_uuid;
                    selectedOutputIndex = null;
                    userInteracted = true;
                    refreshEffectTable();
                  }
                }}
              >
                <div class="controller-card-top">
                  <div class="controller-info">
                    <h5>{controller.name || 'Unnamed Controller'}</h5>
                    <p class="controller-ip">{controller.lan_url}</p>
                  </div>
                  <div class="controller-status">
                    {#if isConnected(controller)}
                      <span class="status-dot connected"></span>
                      <span>Connected</span>
                    {:else}
                      <span class="status-dot disconnected"></span>
                      <span>Offline</span>
                    {/if}
                  </div>
                  <!-- Countless: the run holds until [Next] (the button's
                       unmount stops it) — a server backstop covers a dead
                       browser. -->
                  <WLEDIdentifyButton
                    controllerUuid={controller.controller_uuid}
                    output={-1}
                    buttonClass="lszw-identify-all"
                    countless
                  />
                </div>

                {#if isSelected && outputs.length > 1}
                  <div class="output-tiles">
                    {#each outputs as output (output.index)}
                      {@const tileSelected = selectedOutputIndex === output.index}
                      <div
                        class="output-tile"
                        class:selected={tileSelected}
                        class:dimmed={!output.addressable}
                        title={output.addressable ? 'Select this output' : 'Non-addressable output — cannot take an LED mapping'}
                        onclick={output.addressable ? () => { selectedOutputIndex = output.index; userInteracted = true; } : undefined}
                      >
                        <span class="output-label">{output.label || 'Output ' + (output.index + 1)}</span>
                        <span class="output-type">LED type: {output.type_name}</span>
                        <span class="output-px">{output.pixel_start}–{output.pixel_start + Math.max(output.pixel_len - 1, 0)} ({output.pixel_len}px)</span>
                        {#if !output.addressable}
                          <span class="output-flag">non-addressable</span>
                        {/if}
                        <WLEDIdentifyButton
                          controllerUuid={controller.controller_uuid}
                          output={output.index}
                          disabled={!output.addressable || !tileSelected}
                          buttonClass="lszw-identify"
                          countless
                        />
                      </div>
                    {/each}
                  </div>
                {/if}

                {#if isSelected && outputsSource === 'snapshot'}
                  <p class="snapshot-note">Couldn't reach the controller — showing its saved configuration.</p>
                {/if}
                {#if isSelected && outputsError}
                  <p class="outputs-error" role="alert">{outputsError}</p>
                {/if}
              </div>
            {/each}
          </div>
        {/if}
      </div>

    <!-- Step: Pixel Range + Edge Position (merged) -->
    {:else if stepKey === 'range'}
      <div class="step-content">
        <h4>Select Pixel Range &amp; Edge Position</h4>
        <p class="step-description">Adjust the sliders to select which pixels of this output map to your container. The range is counted from the output's start edge.</p>
        <details class="step-help">
          <summary>Need help?</summary>
          <p>Please ensure that you've unspooled the strip from any reel(s) and/or removed it from any packaging before measuring.</p>
          <p>Your LED strip might be in a different orientation when you make this selection, e.g. in a serpentine wiring arrangement, or still awaiting installation in/on your shelf. Please visually confirm the pixel range that suits the container you're working on {container?.display_label ? `[${container.display_label}]` : ''}. You can always remove and recreate a new pixel strip mapping without altering any other library data.</p>
        </details>

        <div class="pixel-range-control">
          <div class="range-display">
            <label class="range-field">Start
              <input type="number" min="1" max={maxPixels} bind:value={pixelStart} oninput={() => (rangeEditByKeyboard = true)} class="range-input" />
            </label>
            <label class="range-field">End
              <input type="number" min="1" max={maxPixels} bind:value={pixelEnd} oninput={() => (rangeEditByKeyboard = true)} class="range-input" />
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
                oninput={() => (rangeEditByKeyboard = false)}
                class="slider-start"
              />
              <input
                type="range"
                min="1"
                max={maxPixels}
                bind:value={pixelEnd}
                oninput={() => (rangeEditByKeyboard = false)}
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

        <!-- The physical-density inputs: for 1:1 types (where the Strip
             Ratio step never appears) they live HERE, dimmed + optional;
             for non-1:1 types they moved to the Strip Ratio step, and this
             block then renders nothing. -->
        {#if selectedOutput && !outputNeedsRatio}
          <StripDensityFields
            bind:ledsPerM={ratioLedsPerM}
            bind:pxPerM={ratioPxPerM}
            code={selectedOutput.type}
            era={selectedOutput.era || 'modern'}
            ratio={effectiveRatio}
            dimmed
          />
        {/if}

        {#if densityReadout}
          <div class="range-physical-readout">
            <span>
              ≈ {densityReadout.virtualPxm} px/m{densityReadout.fitted != null ? ` — up to ${densityReadout.fitted} pixels fit this edge` : ''}
            </span>
            {#if densityReadout.current}
              <span> · est. max current ~{densityReadout.current} mA</span>
            {/if}
          </div>
        {/if}

        {#if densityReadout?.overCap}
          <div class="range-physical-warning" role="status">
            <span class="range-physical-warning-icon" aria-hidden="true">⚠</span>
            <span class="range-physical-warning-body">
              Your selection is {pixelEnd - pixelStart + 1} pixels — more than the {densityReadout.fitted} that physically fit the {position === 'custom' ? customPosition : position} edge.
              <label class="range-physical-override">
                <input type="checkbox" bind:checked={customLength} />
                I know what I'm doing, allow my pixel selection range.
              </label>
            </span>
          </div>
        {/if}

        <div class="position-selector">
          <h5 class="edge-heading">Choose Edge Position</h5>
          <p class="edge-description">Select which edge of the container this LED strip is mounted on.</p>

          <div class="edge-grid">
            <button
              class="edge-btn edge-btn--top"
              class:selected={position === 'top'}
              onclick={() => handlePositionSelect('top')}
            >
              Top
            </button>
            <button
              class="edge-btn edge-btn--left"
              class:selected={position === 'left'}
              onclick={() => handlePositionSelect('left')}
            >
              Left
            </button>
            <button
              class="edge-btn edge-btn--right"
              class:selected={position === 'right'}
              onclick={() => handlePositionSelect('right')}
            >
              Right
            </button>
            <button
              class="edge-btn edge-btn--bottom"
              class:selected={position === 'bottom'}
              onclick={() => handlePositionSelect('bottom')}
            >
              Bottom
            </button>
          </div>

          <div class="custom-position">
            <label for="custom-pos">Or enter custom position:</label>
            <input
              id="custom-pos"
              type="text"
              bind:value={customPosition}
              placeholder='e.g., "Rear", "Abstract"'
              onkeydown={(e) => { if (e.key === 'Enter') handlePositionSelect('custom'); }}
            />
            <button
              class="btn btn--ledstrip-wizard btn-secondary btn-secondary--ledstrip-wizard"
              onclick={() => handlePositionSelect('custom')}
            >Set Custom</button>
          </div>
        </div>
      </div>

    <!-- Step: Summary -->
    {:else if stepKey === 'summary'}
      <div class="step-content">
        <h4>Configuration Summary</h4>

        <div class="summary-content">
          <!-- Interactive Visual Editor -->
          {#if editorMappings.length > 0}
            <div class="editor-wrap">
              <ContainerCanvas
                {container}
                mappings={editorMappings}
                onMappingChange={handleEditorChange}
                canvasHeight={260}
              />
            </div>
          {/if}

          <!-- Details -->
          <div class="summary-details">
            <div class="detail-row">
              <span class="detail-label">Controller:</span>
              <span class="detail-value">{getControllerName()}</span>
            </div>
            <div class="detail-row">
              <span class="detail-label">Output:</span>
              <span class="detail-value">{selectedOutput ? selectedOutput.label || 'Output ' + (selectedOutput.index + 1) : '—'}</span>
            </div>
            <div class="detail-row">
              <span class="detail-label">Pixel Range:</span>
              <span class="detail-value">{pixelStart}–{pixelEnd} ({pixelEnd - pixelStart + 1} pixels)</span>
            </div>
            <div class="detail-row">
              <span class="detail-label">Position:</span>
              <span class="detail-value">{position === 'custom' ? customPosition : position}</span>
            </div>
            <div class="detail-row">
              <span class="detail-label">Orientation:</span>
              <span class="detail-value">{orientation === 'vertical' ? 'Vertical' : 'Horizontal'}{swapped ? ' (reversed)' : ''}</span>
            </div>
            {#if summaryRatioValue}
              <div class="detail-row">
                <span class="detail-label">Physical:Virtual:</span>
                <span class="detail-value">{summaryRatioValue} physical LED{summaryRatioValue > 1 ? 's' : ''} per addressable pixel</span>
              </div>
            {/if}
            {#if ratioLedsPerM || ratioPxPerM}
              <div class="detail-row">
                <span class="detail-label">Density (spec):</span>
                <span class="detail-value">{ratioLedsPerM ? `${ratioLedsPerM} LEDs/m` : '—'} · {ratioPxPerM ? `${ratioPxPerM} px/m` : '—'}</span>
              </div>
            {/if}
            <div class="detail-row">
              <span class="detail-label">Mount Offset:</span>
              <span class="detail-value">X {Math.round(mountOffsetX)}mm · Y {Math.round(mountOffsetY)}mm</span>
            </div>

            {#if getEdgeLength() > 0}
              <div class="detail-row">
                <span class="detail-label">Edge Length:</span>
                <span class="detail-value">{Math.round(getEdgeLength())}mm</span>
              </div>
              <div class="detail-row">
                <span class="detail-label">Density:</span>
                <span class="detail-value">~{Math.round(((pixelEnd - pixelStart + 1) / getEdgeLength()) * 1000)}px/m</span>
              </div>
            {/if}
          </div>
        </div>
      </div>
    {/if}
  </div>

  <!-- Navigation Buttons -->
  <div class="wizard-footer wizard-footer--ledstrip-wizard">
    <button 
      class="btn btn--ledstrip-wizard btn-secondary btn-secondary--ledstrip-wizard" 
      onclick={() => currentStepIndex === 0 ? onCancelled() : previousStep()}
    >
      {currentStepIndex === 0 ? 'Cancel' : '← Back'}
    </button>
    
    {#if currentStepIndex < totalSteps - 1}
      <button 
        class="btn btn--ledstrip-wizard btn-primary btn-primary--ledstrip-wizard" 
        onclick={nextStep}
        disabled={!canProceed()}
      >
        Next →
      </button>
    {:else}
      <button 
        class="btn btn--ledstrip-wizard btn-success" 
        onclick={handleComplete}
      >
        <MaskedIcon name="check" size="1em" /> Save & Complete
      </button>
    {/if}
  </div>
</div>
