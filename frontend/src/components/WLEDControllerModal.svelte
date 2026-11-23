<!-- WLEDControllerModal — the "Adopt & Configure" dialog. Opened from the
     Discovered WLED Controllers panel (Settings → Network Discovery & WLED
     Controllers) for
     EITHER a not-yet-adopted box or an adopted one:

     - on open it polls the controller (inspect) and shows its configuration
       as static text: firmware identity, URL, pixel/segment counts, and one
       row per declared LED output (type, pins, pixel range);
     - checkboxes let the user confirm the outputs they intend to use;
     - [Identify] (whole device, and one per output) plays the identify
       animation (rainbow wave 15 s + 500 ms fade) so the user can find
       which physical strip is which;
     - not adopted → [Adopt Controller]; adopted → [Save Configuration] +
       [Abandon Controller] (double-confirmed: retype the mDNS name).

     The physical controller is never written to except via the user's own
     Identify presses. -->
<script>
  import './WLEDControllerModal.css';
  import MaskedIcon from './icons/MaskedIcon.svelte';
  import { trapFocus } from '../lib/focus-trap.js';
  import {
    inspectWLEDController,
    adoptWLEDController,
    abandonWLEDController,
    configureWLEDController,
  } from '../lib/api.js';
  import WLEDIdentifyButton from './WLEDIdentifyButton.svelte';

  let {
    open = $bindable(false),
    target = null, // { adopted: bool, controller: {...} }
    onAdopted = () => {},
    onAbandoned = () => {},
  } = $props();

  // Local copies so in-dialog actions (adopt success, save) can update the
  // view without the parent re-rendering the panel mid-dialog. They are
  // re-seeded from the prop every time the dialog opens: the parent only
  // creates `target` when a button is pressed, which happens after this
  // component has already mounted, so a one-shot init would stay null.
  let adopted = $state(!!target?.adopted);
  let controller = $state(target?.controller ? { ...target.controller } : null);

  $effect(() => {
    const isOpen = open;
    const t = target;
    if (!isOpen || !t) return;
    adopted = !!t.adopted;
    controller = t.controller ? { ...t.controller } : null;
  });

  let modalEl = $state(null);
  let abandonEl = $state(null);
  $effect(() => {
    // Stacked traps: while the abandon confirm is open it wins the Tab wrap.
    if (open && abandonOpen && abandonEl) return trapFocus(abandonEl);
    const el = modalEl;
    if (open && el) return trapFocus(el);
  });

  // --- Inspect (poll the device) ---
  let inspectLoading = $state(false);
  let inspectError = $state('');
  let info = $state(null); // WLEDOutputsInfo
  let probe = $state(null); // {name, version}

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
    changes = [];
    inspectWLEDController(url, controller?.controller_uuid)
      .then((res) => {
        if (seq !== inspectSeq) return;
        if (res?.success && res.status === 200) {
          info = res.data.outputs;
          probe = res.data.probe;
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

  $effect(() => {
    const isOpen = open;
    const url = controller?.lan_url;
    // A re-run (the dialog closed, or the controller re-seeded with a new
    // address) supersedes whatever poll is still in flight, and clears the
    // loading flag so the next open polls fresh.
    inspectSeq++;
    if (!isOpen || !url) {
      inspectLoading = false;
      return;
    }
    runInspect();
  });

  // --- Output confirmation checkboxes ---
  let checked = $state({}); // output index -> bool
  const checkedCount = $derived(Object.values(checked).filter(Boolean).length);

  function seedCheckboxes(inspectedInfo) {
    const src = inspectedInfo || info;
    if (!src) return;
    const next = {};
    // An adopted, configured controller prefills exactly its saved
    // confirmation; anything else defaults to all-checked (the user unticks
    // what they don't use — confirming is still explicit either way).
    // Non-addressable outputs are never checked, whatever the saved state
    // says: they cannot carry a mapping, and a stale pre-change binding to
    // one must not survive a re-save.
    const confirmed = new Set((controller?.confirmed_outputs || []).map((b) => b.index));
    for (const o of src.outputs || []) {
      next[o.index] = o.addressable !== false && (!controller?.configured || confirmed.has(o.index));
    }
    checked = next;
  }

  // Pixels actually in play: the sum of the lengths of the CHECKED outputs
  // only — the device total would overstate a box whose extra outputs the
  // user confirmed out (and non-addressable outputs never get checked).
  const activePixels = $derived(
    (info?.outputs || []).reduce((sum, o) => sum + (checked[o.index] ? o.pixel_len || 0 : 0), 0)
  );

  function confirmedList() {
    if (!info) return [];
    return (info.outputs || [])
      .filter((o) => checked[o.index])
      .map((o) => ({
        index: o.index,
        label: o.label,
        pixel_start: o.pixel_start,
        pixel_end: o.pixel_start + Math.max(o.pixel_len, 1) - 1,
      }));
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

  // Re-seed the checkboxes once the polled outputs arrive.
  $effect(() => {
    if (open && info) seedCheckboxes(info);
  });

  async function handleAdopt() {
    if (busy || !controller) return;
    if (checkedCount === 0) {
      error = 'Please confirm at least one output (tick the checkboxes) before adopting the controller.';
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
      onAdopted();
    } else {
      error = res?.error || `could not adopt the controller (HTTP ${res?.status})`;
    }
  }

  async function handleSaveConfig() {
    if (busy || !controller?.controller_uuid) return;
    if (checkedCount === 0) {
      error = 'Please confirm at least one output before saving the configuration.';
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
      onAbandoned();
      open = false;
    } else {
      error = res?.error || `could not abandon the controller (HTTP ${res?.status})`;
    }
  }

  function close() {
    if (busy || abandonBusy) return;
    open = false;
    abandonOpen = false;
    resetActions();
  }

  function onKeydown(e) {
    if (e.key === 'Escape') {
      e.stopPropagation();
      if (abandonOpen) {
        cancelAbandon();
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
  <div class="wcm-overlay" onclick={onOverlayClick}>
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
              <span class="wcm-section-title">LED outputs — tick the ones you use</span>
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
                <div class="wcm-output-row {dimmed ? 'wcm-output-row--dimmed' : ''}">
                  <label class="wcm-output-check">
                    <input
                      type="checkbox"
                      bind:checked={checked[o.index]}
                      disabled={dimmed || busy || anyIdentifying}
                    />
                    <span class="wcm-output-label">{o.label}</span>
                  </label>
                  <span class="wcm-output-detail">
                    LED type: {o.type_name || o.type}{o.pins?.length ? ` · GPIO ${o.pins.join(', ')}` : ''}
                    {#if dimmed}<span class="wcm-nonaddr-tag">non-addressable</span>{/if}
                  </span>
                  <span class="wcm-output-range">{o.pixel_start}–{o.pixel_start + Math.max(o.pixel_len, 1) - 1} ({o.pixel_len} px)</span>
                  <WLEDIdentifyButton
                    buttonClass="wcm-identify"
                    errorClass="wcm-identify-error"
                    controllerUuid={controller?.controller_uuid || ''}
                    lanUrl={controller?.lan_url || ''}
                    output={o.index}
                    label="Identify"
                    disabled={dimmed || busy || !checked[o.index]}
                    onRunningChange={(r) => { rowRunning[o.index] = r; }}
                  />
                </div>
              {/each}
            </div>
          {/if}
        {/if}

        {#if changeMessages.length > 0}
          <div class="wcm-changes">
            <p class="wcm-changes-title">Changes detected on the controller</p>
            {#each changeMessages as msg}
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
          <p class="wcm-hint">Adopting registers this controller with SimpleLibrary. It is not adopted until you press the button.</p>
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
      <div class="wcm-abandon-overlay" onclick={onAbandonOverlayClick}>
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
  </div>
{/if}
