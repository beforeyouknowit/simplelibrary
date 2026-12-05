<!-- WLEDControllerModal — the "Adopt & Configure" dialog. Opened from the
     Discovered WLED Controllers panel (Settings → Network Discovery & WLED
     Controllers) for
     EITHER a not-yet-adopted box or an adopted one:

     - on open it polls the controller (inspect) and shows its configuration
       as static text: firmware identity, URL, pixel/segment counts, and one
       row per declared LED output (type, pins, pixel range);
     - each data output carries [Adopt Output] / [Re-configure]: a guided
       single-step layout wizard (LED type / length / mA-per-LED + live
       power estimate) whose apply writes that one output's cfg on the box
       immediately, then auto-identifies it so the user confirms visually;
     - non-addressable outputs (PWM/relay/virtual) are dimmed + noted, never
       written, never confirmable;
     - [Identify] (whole device, and one per output) plays the identify
       animation (rainbow wave 15 s + 500 ms fade) so the user can find
       which physical strip is which;
     - not adopted → [Adopt Controller]; adopted → [Save Configuration] +
       [Abandon Controller] (double-confirmed: retype the mDNS name).

     The physical controller is written to only via the user's own Identify
     presses and the wizard's explicit [Adopt this output] apply. -->
<script>
  import './WLEDControllerModal.css';
  import MaskedIcon from './icons/MaskedIcon.svelte';
  import { trapFocus } from '../lib/focus-trap.js';
  import {
    inspectWLEDController,
    adoptWLEDController,
    abandonWLEDController,
    configureWLEDController,
    applyLEDOutput,
  } from '../lib/api.js';
  import WLEDIdentifyButton from './WLEDIdentifyButton.svelte';

  let {
    open = $bindable(false),
    target = null, // { adopted: bool, controller: {...} }
    onAdopted = () => {},
    onAbandoned = () => {},
    // The panel's per-row [Abandon] opens the dialog straight onto the
    // retype-to-confirm step instead of the configuration view.
    autoAbandon = $bindable(false),
  } = $props();

  // Local copies so in-dialog actions (adopt success, save) can update the
  // view without the parent re-rendering the panel mid-dialog. They are
  // re-seeded from the prop every time the dialog opens: the parent only
  // creates `target` when a button is pressed, which happens after this
  // component has already mounted, so a one-shot init would stay null.
  let adopted = $state(false);
  let controller = $state(null);

  $effect(() => {
    const isOpen = open;
    const t = target;
    if (!isOpen || !t) return;
    adopted = !!t.adopted;
    controller = t.controller ? { ...t.controller } : null;
  });

  $effect(() => {
    const isOpen = open;
    const wantsAbandon = autoAbandon;
    const hasUuid = !!controller?.controller_uuid;
    if (!isOpen || !wantsAbandon || !hasUuid) return;
    autoAbandon = false; // one-shot: the flag is consumed, not latched
    openAbandon();
  });

  let modalEl = $state(null);
  let abandonEl = $state(null);
  let saveConfirmEl = $state(null);
  $effect(() => {
    // Stacked traps: while a stacked confirmation overlay is open it wins
    // the Tab wrap; otherwise the dialog itself.
    if (open && abandonOpen && abandonEl) return trapFocus(abandonEl);
    if (open && saveConfirmOpen && saveConfirmEl) return trapFocus(saveConfirmEl);
    const el = modalEl;
    if (open && el) return trapFocus(el);
  });

  // --- Inspect (poll the device) ---
  let inspectLoading = $state(false);
  let inspectError = $state('');
  let info = $state(null); // WLEDOutputsInfo
  let probe = $state(null); // {name, version}
  let types = $state([]); // the poll's era-matched LED type catalog

  let inspectSeq = 0; // generation guard: a stale in-flight poll must never
  // land its response on a newer poll (or on a different controller)

  // One round-trip to the controller. The dialog runs this on open, and the
  // header's [Refresh] re-runs it — so configuration you changed on the
  // device (its own web UI) is picked up without closing the dialog. Each
  // call supersedes whatever poll is still in flight. For an adopted box the
  // backend also compares this read against the saved configuration and
  // returns the drift (`changes`) the warning panel renders.
  let changes = $state([]);
  function runInspect() {
    const url = controller?.lan_url;
    if (!url) return;
    const seq = ++inspectSeq;
    inspectLoading = true;
    inspectError = '';
    info = null;
    probe = null;
    types = [];
    changes = [];
    inspectWLEDController(url, controller?.controller_uuid)
      .then((res) => {
        if (seq !== inspectSeq) return;
        if (res?.success && res.status === 200) {
          info = res.data.outputs;
          probe = res.data.probe;
          types = res.data?.types || [];
          changes = res.data?.changes || [];
        } else {
          inspectError = res?.error || `could not read the controller (HTTP ${res?.status})`;
        }
      })
      .catch(() => {
        if (seq !== inspectSeq) return;
        inspectError = 'could not reach the controller — is it powered on and on the same network?';
      })
      .finally(() => {
        if (seq === inspectSeq) inspectLoading = false;
      });
  }

  // One sentence per drift finding, in the user's own frame: it LOOKS like
  // they changed something on the controller, and this is what a save will
  // do about the mappings built on that output.
  const changeMessages = $derived(
    changes.map((c) => {
      const where = c.label || `output ${c.index}`;
      let lead;
      if (!c.new_type_name && c.new_len === 0) {
        lead = `${where} is no longer declared on the controller.`;
      } else if (c.type_changed && c.old_len !== c.new_len) {
        lead = `you've changed the LED strip on ${where} — ${c.old_type_name} → ${c.new_type_name}, ${c.old_len} → ${c.new_len} pixels.`;
      } else if (c.type_changed) {
        lead = `you've changed the LED strip type on ${where} — ${c.old_type_name} → ${c.new_type_name}.`;
      } else {
        lead = `the strip on ${where} now reports ${c.new_len} pixels (was ${c.old_len}).`;
      }
      let tail;
      if (c.reset > 0) {
        tail = c.mappings > c.reset
          ? ` ${c.reset} of ${c.mappings} LED mapping(s) on that output no longer fit — [Save Configuration] will remove them so you can recreate them in your containers.`
          : ` Your ${c.mappings} LED mapping(s) on that output no longer fit — [Save Configuration] will remove them so you can recreate them in your containers.`;
      } else if (c.mappings > 0) {
        tail = ` Your ${c.mappings} LED mapping(s) on that output still fit and will be kept.`;
      } else {
        tail = ' Nothing was mapped to that output.';
      }
      return `It looks like ${lead}${tail}`;
    })
  );

  let lastPolledUrl = ''; // plain (non-reactive) memo of the polled address
  $effect(() => {
    const isOpen = open;
    const url = controller?.lan_url || '';
    // A re-run (the dialog closed, or the controller re-seeded with a new
    // address) supersedes whatever poll is still in flight, and clears the
    // loading flag so the next open polls fresh.
    inspectSeq++;
    if (!isOpen || !url) {
      inspectLoading = false;
      lastPolledUrl = '';
      return;
    }
    // The row object is re-assigned after a successful save/adopt (merged
    // with the backend's refreshed fields); the ADDRESS did not move, so a
    // re-poll would only flash the body to its loading state for a round-trip.
    if (url === lastPolledUrl) return;
    lastPolledUrl = url;
    runInspect();
  });

  // --- Output layout adoption (the guided "LED outputs" wizard) ---
  // A data output is "configured" when the DEVICE declares a real strip
  // type on it (a freshly flashed / vendor-None output does not). sessionAdopted
  // tracks outputs the user applied a layout to during THIS dialog session,
  // so the confirmed set = device-configured ∪ session-adopted — the same
  // pixel-range snapshot the save persists.
  let sessionAdopted = $state({}); // output index -> bool

  const isConfigured = (o) =>
    o.addressable !== false &&
    o.type > 1 &&
    (types.length === 0 || types.some((t) => t.code === o.type));

  const confirmedOutputs = $derived(
    (info?.outputs || []).filter((o) => isConfigured(o) || sessionAdopted[o.index])
  );
  const checkedCount = $derived(confirmedOutputs.length);

  // Pixels actually in play: the sum of the lengths of the CONFIRMED outputs
  // only — the device total would overstate a box whose extra outputs the
  // user never configured (and non-addressable outputs never confirm).
  const activePixels = $derived(
    confirmedOutputs.reduce((sum, o) => sum + (o.pixel_len || 0), 0)
  );

  function confirmedList() {
    if (!info) return [];
    return confirmedOutputs.map((o) => ({
      index: o.index,
      label: o.label,
      pixel_start: o.pixel_start,
      pixel_end: o.pixel_start + Math.max(o.pixel_len, 1) - 1,
    }));
  }

  // --- The wizard itself: one output at a time, single step ---
  // WLED's own mA/LED presets (the dropdown offers them verbatim; Custom
  // reveals a number entry). 0 = custom.
  const MA_PRESETS = [
    { value: 55, label: '55mA (typ. 5V WS281x)' },
    { value: 35, label: '35mA (eco WS2812)' },
    { value: 30, label: '30mA (typ. 12V)' },
    { value: 12, label: '12mA (WS2815)' },
    { value: 15, label: '15mA (seed/fairy pixels)' },
    { value: 0, label: 'Custom' },
  ];

  let wizardOutput = $state(null); // output index whose wizard is open
  let wizType = $state(0); // LED type code
  let wizLen = $state('');
  let wizMA = $state(55);
  let wizCustomMA = $state('');
  let applying = $state(false);
  let applyError = $state('');
  // autoIdentify flips on after a successful apply and the identify button is
  // remounted (via identifyKeys) so it fires once without a press.
  let autoIdentify = $state({});
  let identifyKeys = $state({});

  function openWizard(o) {
    if (busy || anyIdentifying) return;
    const inCatalog = types.find((t) => t.code === o.type);
    wizType = inCatalog ? o.type : (types[0]?.code ?? o.type);
    wizLen = String(o.pixel_len || '');
    wizMA = inCatalog?.suggested_ma || 55;
    wizCustomMA = '';
    applyError = '';
    wizardOutput = o.index;
  }

  function closeWizard() {
    wizardOutput = null;
    applyError = '';
  }

  // Changing the type re-infers the mA/LED default when the family has one.
  function onWizTypeChange(code) {
    wizType = Number(code);
    const suggested = types.find((t) => t.code === wizType)?.suggested_ma;
    if (suggested) wizMA = suggested;
  }

  const wizOutputRow = $derived((info?.outputs || []).find((o) => o.index === wizardOutput) || null);
  const wizLenNum = $derived(Math.max(0, parseInt(wizLen, 10) || 0));
  const wizEffectiveMA = $derived(wizMA === 0 ? (parseInt(wizCustomMA, 10) || 0) : wizMA);
  const wizVoltage = $derived(types.find((t) => t.code === wizType)?.voltage ?? 5);
  const wizWatts = $derived((wizLenNum * wizEffectiveMA * wizVoltage) / 1000);
  // The recommended supply: total wattage + 25% margin, rounded UP to the
  // nearest 5W (under 10W) or 10W typical PSU rating (at/over 10W). A plain
  // function called from the template, not a $derived: with a function body
  // in $derived the getter can leak into the render and print its own source
  // where the number belongs.
  function wizPsuWatts() {
    if (!(wizWatts > 0)) return 0;
    const target = wizWatts * 1.25;
    return target <= 10 ? Math.ceil(target / 5) * 5 : Math.ceil(target / 10) * 10;
  }

  async function applyWizard() {
    if (busy || applying || !wizOutputRow || wizLenNum < 1) return;
    applying = true;
    applyError = '';
    const o = wizOutputRow;
    const res = await applyLEDOutput({
      url: controller.lan_url,
      output_index: o.index,
      type: wizType,
      // Start stays where the device already has this output — the wizard
      // infers it from the current layout (a 145-px box with a PWM output
      // owns pixel 0, so the strip's output starts at 1).
      start: o.pixel_start || 0,
      length: wizLenNum,
      ma_per_led: wizEffectiveMA,
    });
    applying = false;
    if (res?.success && res.status === 200) {
      sessionAdopted[o.index] = true;
      autoIdentify[o.index] = true;
      identifyKeys[o.index] = (identifyKeys[o.index] || 0) + 1; // remount → auto-fire
      closeWizard();
      runInspect(); // the box re-inited on the cfg save — re-poll the truth
    } else {
      applyError = res?.error || `could not write the output's layout (HTTP ${res?.status})`;
    }
  }

  // --- Identify animations (the shared WLEDIdentifyButton module) ---
  // The module owns each button's hue + countdown; the modal tracks whether
  // ANY run is in flight, to keep the output checkboxes stable (the user
  // shouldn't re-confirm the output set mid-identify).
  let wholeRunning = $state(false);
  let rowRunning = $state({}); // output index -> bool
  const anyIdentifying = $derived(wholeRunning || Object.values(rowRunning).some(Boolean));

  // --- Adopt / save / abandon ---
  let busy = $state(false);
  let error = $state('');
  let successNote = $state('');
  // Whether the success note is a clean success (get the check glyph) or the
  // soft "adopted but config save failed" warning (no check glyph).
  let successClean = $state(true);

  function resetActions() {
    busy = false;
    error = '';
    successNote = '';
    successClean = true;
  }

  // Fresh poll = a clean session: nothing has been applied in THIS dialog
  // yet (the device's declared layout already counts via isConfigured).
  $effect(() => {
    if (open && info) {
      sessionAdopted = {};
      autoIdentify = {};
    }
  });

  async function handleAdopt() {
    if (busy || !controller) return;
    if (checkedCount === 0) {
      error = 'Please apply a layout to at least one data output before adopting the controller.';
      return;
    }
    busy = true;
    error = '';
    successNote = '';
    const res = await adoptWLEDController({
      name: controller.name || '',
      lan_url: controller.lan_url,
      avahi_name: controller.avahi_name || '',
      confirmed_outputs: confirmedList(),
    });
    busy = false;
    if (res?.success && res.status === 200) {
      adopted = true;
      controller = { ...controller, ...res.data.controller, configured: !!res.data.configured };
      successNote = res.data.configure_error
        ? `Controller adopted, but its outputs could not be saved: ${res.data.configure_error}`
        : 'Controller adopted successfully!';
      successClean = !res.data.configure_error;
      error = '';
      openSaveConfirm(
        'Controller adopted',
        res.data.configure_error
          ? `Its outputs could not be saved: ${res.data.configure_error} — use [Save Configuration] to retry once the box is reachable.`
          : 'The controller is now registered with SimpleLibrary.',
      );
      onAdopted();
    } else {
      error = res?.error || `could not adopt the controller (HTTP ${res?.status})`;
    }
  }

  async function handleSaveConfig() {
    if (busy || !controller?.controller_uuid) return;
    if (checkedCount === 0) {
      error = 'Please apply a layout to at least one data output before saving the configuration.';
      return;
    }
    busy = true;
    error = '';
    successNote = '';
    const res = await configureWLEDController({
      controller_uuid: controller.controller_uuid,
      confirmed_outputs: confirmedList(),
    });
    busy = false;
    if (res?.success && res.status === 200) {
      const next = { ...res.data };
      const removed = Number(next.removed_mappings) || 0;
      delete next.removed_mappings;
      controller = { ...controller, ...next };
      // The drift warning promised removed mappings would be removed; say so
      // plainly rather than letting the user wonder why a container went dim.
      successNote = removed > 0
        ? `Configuration saved — ${removed} stale LED mapping(s) removed from the changed output(s); recreate them in your containers.`
        : 'Output configuration saved';
      successClean = removed === 0;
      openSaveConfirm(
        'Configuration saved',
        removed > 0
          ? `${removed} stale LED mapping(s) were removed from the changed output(s) — recreate them in your containers.`
          : 'The output configuration has been saved.',
      );
      onAdopted(); // parent refresh: the badge/state on the panel row updates
    } else {
      error = res?.error || `could not save the configuration (HTTP ${res?.status})`;
    }
  }

  // Abandon: a stacked, retype-to-confirm step on top of the dialog.
  let abandonOpen = $state(false);
  let abandonText = $state('');
  let abandonBusy = $state(false);

  const mdnsName = $derived(controller?.avahi_name || controller?.name || '');
  const displayName = $derived(controller?.name || controller?.avahi_name || controller?.lan_url || 'this controller');

  function openAbandon() {
    if (busy || abandonOpen || !controller?.controller_uuid) return;
    abandonText = '';
    abandonBusy = false;
    error = '';
    abandonOpen = true;
  }

  function cancelAbandon() {
    if (abandonBusy) return;
    abandonOpen = false;
  }

  async function confirmAbandon() {
    if (abandonBusy || !controller?.controller_uuid || abandonText !== mdnsName) return;
    abandonBusy = true;
    error = '';
    const res = await abandonWLEDController(controller.controller_uuid);
    abandonBusy = false;
    if (res?.success && res.status === 200) {
      autoAbandon = false;
      onAbandoned();
      open = false;
    } else {
      error = res?.error || `could not abandon the controller (HTTP ${res?.status})`;
    }
  }

  // Save/adopt confirmation: a stacked overlay the user dismisses — the OK
  // button, the X, or a click on the backdrop. Deliberately NO timeout: it
  // stays on screen until the user closes it (the same contract as the
  // abandon confirmation). The body keeps its own note behind the overlay,
  // so dismissing it leaves the result visible.
  let saveConfirmOpen = $state(false);
  let saveConfirmTitle = $state('');
  let saveConfirmMsg = $state('');

  function openSaveConfirm(title, msg) {
    if (!msg) return;
    saveConfirmTitle = title;
    saveConfirmMsg = msg;
    saveConfirmOpen = true;
  }

  function closeSaveConfirm() {
    saveConfirmOpen = false;
  }

  function onConfirmOverlayClick(e) {
    if (e.target === e.currentTarget) closeSaveConfirm();
  }

  function onConfirmKeydown(e) {
    if (e.key === 'Escape') {
      e.stopPropagation();
      closeSaveConfirm();
    }
  }

  function close() {
    if (busy || abandonBusy) return;
    open = false;
    abandonOpen = false;
    saveConfirmOpen = false;
    resetActions();
  }

  function onKeydown(e) {
    if (e.key === 'Escape') {
      e.stopPropagation();
      if (abandonOpen) {
        cancelAbandon();
      } else if (saveConfirmOpen) {
        closeSaveConfirm();
      } else {
        close();
      }
    }
  }

  function onOverlayClick(e) {
    if (e.target === e.currentTarget) close();
  }

  function onAbandonOverlayClick(e) {
    if (e.target === e.currentTarget) cancelAbandon();
  }

  function onAbandonKeydown(e) {
    if (e.key === 'Escape') {
      e.stopPropagation();
      cancelAbandon();
    }
  }
</script>

{#if open && controller}
  <div class="wcm-overlay" role="presentation" onclick={onOverlayClick}>
    <div
      class="wcm-modal"
      bind:this={modalEl}
      role="dialog"
      aria-modal="true"
      aria-label="Adopt & Configure"
      tabindex="-1"
      onkeydown={onKeydown}
    >
      <div class="modal-header wcm-header">
        <h3>Adopt &amp; Configure<br/>{displayName}</h3>
        <div class="wcm-header-actions">
          <button
            class="btn btn-secondary wcm-refresh"
            title="Re-poll the controller — picks up outputs or configuration you changed on the device"
            disabled={inspectLoading || busy || abandonBusy || anyIdentifying}
            onclick={runInspect}
          ><MaskedIcon name="refresh" size="1em" /> {inspectLoading ? 'Refreshing…' : 'Refresh'}</button>
          <button class="close-btn wcm-close" title="Close" aria-label="Close" onclick={close}><MaskedIcon name="close" size="1em" /></button>
        </div>
      </div>

      <div class="wcm-body">
        {#if inspectLoading}
          <p class="wcm-status">Reading the controller's configuration…</p>
        {:else if inspectError}
          <div class="wcm-error">{inspectError}</div>
        {:else if info}
          <div class="wcm-identity">
            <span><strong>Firmware:</strong> {info.name || probe?.name || '—'} {info.version || probe?.version || ''}</span>
            <span><strong>Address:</strong> <a href={controller.lan_url} target="_blank" rel="noopener noreferrer">{controller.lan_url}</a></span>
            <span><strong>LEDs:</strong> {activePixels} pixels across {info.seg_count || '—'} segment(s)</span>
            <span><strong>Output model:</strong> {info.outputs_model === 'modern' ? 'modern (0.11+)' : 'legacy'}</span>
          </div>

          {#if (info.outputs || []).length === 0}
            <p class="wcm-status">This controller declares no LED outputs — there is nothing to confirm.</p>
          {:else}
            <div class="wcm-outputs-head">
              <span class="wcm-section-title">LED outputs — apply a layout to the strips you use</span>
              <WLEDIdentifyButton
                buttonClass="wcm-identify-all"
                errorClass="wcm-identify-error"
                controllerUuid={controller?.controller_uuid || ''}
                lanUrl={controller?.lan_url || ''}
                output={-1}
                label="Identify (whole device)"
                disabled={busy}
                onRunningChange={(r) => { wholeRunning = r; }}
              />
            </div>

            <div class="wcm-outputs">
              {#each info.outputs as o (o.index)}
                {@const dimmed = o.addressable === false}
                {@const configured = isConfigured(o) || sessionAdopted[o.index]}
                <div class="wcm-output-row {dimmed ? 'wcm-output-row--dimmed' : ''}">
                  <span class="wcm-output-label">{o.label}</span>
                  <span class="wcm-output-detail">
                    LED type: {o.type_name || o.type}{o.pins?.length ? ` · GPIO ${o.pins.join(', ')}` : ''}
                    {#if dimmed}<span class="wcm-nonaddr-tag">non-addressable — not managed</span>
                    {:else if !configured}<span class="wcm-nonaddr-tag wcm-unset-tag">needs a layout</span>{/if}
                  </span>
                  <span class="wcm-output-range">{o.pixel_start}–{o.pixel_start + Math.max(o.pixel_len, 1) - 1} ({o.pixel_len} px)</span>
                  {#if !dimmed}
                    <button
                      class="btn btn-secondary wcm-wiz-btn"
                      disabled={busy || anyIdentifying || applying || wizardOutput !== null}
                      onclick={() => openWizard(o)}
                    >
                      {configured ? 'Re-configure' : 'Adopt Output'}
                    </button>
                  {/if}
                  {#key identifyKeys[o.index] ?? 0}
                    <WLEDIdentifyButton
                      buttonClass="wcm-identify"
                      errorClass="wcm-identify-error"
                      controllerUuid={controller?.controller_uuid || ''}
                      lanUrl={controller?.lan_url || ''}
                      output={o.index}
                      label="Identify"
                      autoStart={autoIdentify[o.index] === true}
                      disabled={dimmed || busy}
                      onRunningChange={(r) => { rowRunning[o.index] = r; if (!r) autoIdentify[o.index] = false; }}
                    />
                  {/key}
                </div>

                {#if !dimmed && wizardOutput === o.index}
                  <div class="wcm-wizard">
                    <p class="wcm-wiz-hint">Please read from the strip's packaging and/or the manufacturer's product info to identify your LED strip type.</p>
                    <div class="wcm-wiz-grid">
                      <label class="wcm-wiz-field">LED type
                        <select bind:value={wizType} onchange={() => onWizTypeChange(wizType)}>
                          {#each types as t (t.code)}
                            <option value={t.code}>{t.name}</option>
                          {/each}
                          {#if !types.some((t) => t.code === wizType)}
                            <option value={wizType}>Current: {wizOutputRow?.type_name || `Type ${wizType}`}</option>
                          {/if}
                        </select>
                      </label>
                      <label class="wcm-wiz-field">Length (pixels)
                        <input type="number" min="1" bind:value={wizLen} />
                      </label>
                      <label class="wcm-wiz-field">mA per LED
                        <select bind:value={wizMA} onchange={() => (wizMA = Number(wizMA))}>
                          {#each MA_PRESETS as p (p.value)}
                            <option value={p.value}>{p.label}</option>
                          {/each}
                        </select>
                      </label>
                      {#if wizMA === 0}
                        <label class="wcm-wiz-field">Custom (mA)
                          <input type="number" min="1" max="255" bind:value={wizCustomMA} />
                        </label>
                      {/if}
                    </div>
                    {#if wizWatts > 0}
                      <p class="wcm-wiz-power">Estimated max power draw: <strong>{wizWatts.toFixed(1)} W</strong> ({wizLenNum} px × {wizEffectiveMA} mA @ {wizVoltage}V)</p>
                      {#if wizWatts > 10}
                        <p class="wcm-wiz-psu">Recommended power supply: ≥ {wizPsuWatts} W @ {wizVoltage}V — consider multiple power injection points along the strip.</p>
                      {/if}
                    {/if}
                    {#if applyError}
                      <p class="wcm-error">{applyError}</p>
                    {/if}
                    <div class="wcm-wiz-actions">
                      <button class="btn btn-secondary" onclick={closeWizard} disabled={applying}>Cancel</button>
                      <button class="btn btn-success" onclick={applyWizard} disabled={applying || wizLenNum < 1}>
                        {applying ? 'Writing…' : configured ? 'Save layout' : 'Adopt this output'}
                      </button>
                    </div>
                  </div>
                {/if}
              {/each}
            </div>
          {/if}
        {/if}

        {#if changeMessages.length > 0}
          <div class="wcm-changes">
            <p class="wcm-changes-title">Changes detected on the controller</p>
            {#each changeMessages as msg, i (i)}
              <p class="wcm-changes-item">{msg}</p>
            {/each}
          </div>
        {/if}

        {#if successNote}
          <p class="wcm-success">{#if successClean}<MaskedIcon name="check" size="1em" />{/if}<span>{successNote}</span></p>
        {/if}
        {#if error}
          <p class="wcm-error">{error}</p>
        {/if}
      </div>

      <div class="wcm-footer">
        {#if !adopted}
          <p class="wcm-hint">Adopting registers this controller with SimpleLibrary. Apply a layout to at least one data output first — the box is written only by your Identify presses and the wizard's explicit apply.</p>
          <button class="btn btn-success" disabled={busy || inspectLoading || !!inspectError || checkedCount === 0} onclick={handleAdopt}>
            {busy ? 'Adopting…' : 'Adopt Controller'}
          </button>
        {:else}
          <button class="btn btn-danger wcm-abandon-btn" disabled={busy || abandonBusy} onclick={openAbandon}>Abandon Controller</button>
          <button class="btn btn-success" disabled={busy || inspectLoading || !!inspectError || checkedCount === 0} onclick={handleSaveConfig}>
            {busy ? 'Saving…' : 'Save Configuration'}
          </button>
        {/if}
      </div>
    </div>

    {#if abandonOpen}
      <div class="wcm-abandon-overlay" role="presentation" onclick={onAbandonOverlayClick}>
        <div
          class="wcm-abandon"
          bind:this={abandonEl}
          role="alertdialog"
          aria-modal="true"
          aria-label="Abandon controller confirmation"
          tabindex="-1"
          onkeydown={onAbandonKeydown}
        >
          <h3>Abandon {displayName}?</h3>
          <p class="wcm-warn">
            This permanently removes <strong>{mdnsName}</strong> from SimpleLibrary — including
            all of its LED mappings. The physical controller itself is untouched, and the
            discovery scan will not offer it again until you re-adopt it.
          </p>
          <p>Type <strong>{mdnsName}</strong> to confirm:</p>
          <input class="wcm-abandon-input" type="text" bind:value={abandonText} placeholder={mdnsName} autocomplete="off" spellcheck="false" />
          <div class="wcm-abandon-actions">
            <button class="btn btn-secondary" onclick={cancelAbandon} disabled={abandonBusy}>Cancel</button>
            <button
              class="btn btn-danger"
              disabled={abandonText !== mdnsName || abandonBusy}
              onclick={confirmAbandon}
            >{abandonBusy ? 'Abandoning…' : 'Abandon Controller'}</button>
          </div>
        </div>
      </div>
    {/if}

    {#if saveConfirmOpen}
      <div class="wcm-confirm-overlay" role="presentation" onclick={onConfirmOverlayClick}>
        <div
          class="wcm-confirm"
          bind:this={saveConfirmEl}
          role="alertdialog"
          aria-modal="true"
          aria-label={saveConfirmTitle}
          tabindex="-1"
          onkeydown={onConfirmKeydown}
        >
          <h3>{saveConfirmTitle}</h3>
          <p>{saveConfirmMsg}</p>
          <div class="wcm-confirm-actions">
            <button class="btn btn-success" onclick={closeSaveConfirm}>OK</button>
          </div>
          <button class="close-btn wcm-confirm-close" title="Close" aria-label="Close" onclick={closeSaveConfirm}>
            <MaskedIcon name="close" size="1em" />
          </button>
        </div>
      </div>
    {/if}
  </div>
{/if}
