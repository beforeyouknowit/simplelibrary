<!-- LED Strip Configuration Wizard -->
<script>
  import './LEDStripWizard.css';
  import { onMount } from 'svelte';
  import MaskedIcon from './icons/MaskedIcon.svelte';
  import {
    listLEDControllers,
    listContainers,
    getLEDMappingsByContainer,
    saveOutputRatio,
    scanNetworkDevices,
    refreshLEDEffectTable
  } from '../lib/api.js';
  import {
    needsRatioConfirmation,
    ratioOptions as typeRatioOptions,
    densityInfo,
    parseRatioChoice
  } from '../lib/ledStripTypes.js';
  import StripDensityFields from './StripDensityFields.svelte';
  import { fittedAnchors } from '../lib/range-fit.js';
  import { stripPitchMM, stripBodyMM } from '../lib/led-geometry.js';
  import { wledControllerStatus } from '../lib/stores.js';
  import ControllerStep from './led-strip-wizard/ControllerStep.svelte';
  import RangeSelector from './led-strip-wizard/RangeSelector.svelte';
  import PositionSelector from './led-strip-wizard/PositionSelector.svelte';
  import RatioStep from './led-strip-wizard/RatioStep.svelte';
  import SummaryStep from './led-strip-wizard/SummaryStep.svelte';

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

  // Edge-position data (step 1, merged with the range).
  let position = $state('top'); // 'top', 'bottom', 'left', 'right', or custom string
  let customPosition = $state('');
  // The mapping's direction/orientation — the model's layout enum (the
  // [Horizontal swap] toggles its direction half). A saved
  // existing mapping's RTL/BTT direction pre-arms it (see the effect below).
  let layout = $state('horizontal-lefttoright');
  const orientation = $derived(layout.startsWith('vertical') ? 'vertical' : 'horizontal');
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
  const ratioChoice = $derived(parseRatioChoice(ratioSelection, ratioCustomValue));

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
  // The summary canvas counts the strip from the range, position-independent.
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

  let rangeEditByKeyboard = $state(false); // the last range write's source —
  // the selector's fit reads it (bind); the parent writes it for
  // programmatic edits (the summary canvas).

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

  // Re-seed the ratio step whenever the output behind it CHANGES: the choice
  // resets to the type's first plausible option (the step only renders while
  // the ratio is UNKNOWN, so there is no saved value to restore), the custom
  // entry, the density block and the save state start fresh for the new
  // strip. (Runs on the initial load too: the preselected output.)
  //
  // The key is the output's stable identity (controller + index + type + era),
  // not the object reference: a live re-fetch of the SAME output re-derives a
  // fresh object, and the controller step briefly nulls the output list before
  // the read resolves. Re-seeding on either would wipe the ratio choice and the
  // spec density the user just entered, so only a genuinely different output
  // (or a transient null) is allowed through.
  let lastSeededOutputKey = null;
  $effect(() => {
    const key = selectedOutput
      ? `${selectedControllerUUID}|${selectedOutput.index}|${selectedOutput.type}|${selectedOutput.era}`
      : null;
    if (key === null || key === lastSeededOutputKey) return;
    lastSeededOutputKey = key;
    const info = typeRatioOptions(selectedOutput.type, selectedOutput.era);
    ratioSelection = info.options.length ? String(info.options[0]) : '';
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
      <RatioStep
        {selectedOutput}
        bind:ratioSelection
        bind:ratioCustomValue
        bind:ratioLedsPerM
        bind:ratioPxPerM
        {ratioSaving}
        {ratioPersisted}
        {ratioSaveError}
        onRatioSave={saveRatio}
      />

    <!-- Step: Select Controller & Output -->
    {:else if stepKey === 'controller'}
      <ControllerStep
        {selectedControllerUUID}
        {controllers}
        {containerMappings}
        {isConnected}
        bind:outputs
        bind:selectedOutputIndex
        bind:loadingControllers
        onPickController={(uuid) => {
          // Only a DIFFERENT controller resets the output pick: clicks
          // inside the card (tiles, the identify button) bubble here,
          // and re-selecting the same card must not wipe the pick.
          if (selectedControllerUUID !== uuid) {
            selectedControllerUUID = uuid;
            selectedOutputIndex = null;
            userInteracted = true;
            refreshEffectTable();
          }
        }}
        onPickOutput={(index) => {
          selectedOutputIndex = index;
          userInteracted = true;
        }}
        onScanNetwork={handleScanNetwork}
      />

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

        <RangeSelector
          bind:pixelStart
          bind:pixelEnd
          bind:maxPixels
          bind:layout
          bind:editByKeyboard={rangeEditByKeyboard}
          {container}
          {containers}
          {selectedControllerUUID}
          {selectedOutput}
        />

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

        <PositionSelector
          bind:position
          bind:customPosition
          bind:layout
        />
      </div>

    <!-- Step: Summary -->
    {:else if stepKey === 'summary'}
      <SummaryStep
        {container}
        {controllers}
        {selectedControllerUUID}
        {selectedOutput}
        {pixelStart}
        {pixelEnd}
        {position}
        {customPosition}
        {layout}
        {summaryRatioValue}
        {ratioLedsPerM}
        {ratioPxPerM}
        {mountOffsetX}
        {mountOffsetY}
        edgeLength={getEdgeLength()}
        {editorMappings}
        onMappingChange={handleEditorChange}
      />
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
