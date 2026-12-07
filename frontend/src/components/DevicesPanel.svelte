<script>
  import './DevicesPanel.css';
  import { createEventDispatcher } from 'svelte';
  import { wledControllerStatus } from '../lib/stores.js';
  import { getLEDControllerOutputs } from '../lib/api.js';
  import WLEDIdentifyButton from './WLEDIdentifyButton.svelte';

  let {
    controllers = [], // adopted controllers (the database list)
    discovered = [], // available: verified by the scan, not yet adopted
    showPanel = true, // expanded by default — adoption is the panel's main job
    disabled = false, // mDNS switch off — the panel greys out (existing contract)
    onOpenConfig = () => {}, // callback: { adopted, controller, autoAbandon? }
  } = $props();
  const dispatch = createEventDispatcher();

  function toggle() {
    if (disabled) return;
    dispatch('toggle');
  }

  // Live per-controller connectivity from the backend's
  // wled_controller_status channel (Option B) wins over the `connected` flag
  // on the (polled) controller list; fall back to the flag until the first
  // live snapshot lands.
  function isConnected(ctrl) {
    const live = $wledControllerStatus;
    if (ctrl.controller_uuid in live) return !!live[ctrl.controller_uuid];
    return !!ctrl.connected;
  }

  const total = $derived(controllers.length + discovered.length);

  // Discovered entries matching an already-adopted controller (same address
  // or mDNS name) are hidden: adoption moves the box to the adopted table,
  // and the scan will keep re-announcing it.
  const normUrl = (u) =>
    (u || '')
      .toLowerCase()
      .replace(/^https?:\/\//, '')
      .replace(/:80$/, '')
      .replace(/:443$/, '')
      .replace(/\/+$/, '');
  const visibleDiscovered = $derived(
    (discovered || []).filter((entry) => {
      const eu = normUrl(entry.lan_url);
      const en = (entry.avahi_name || entry.hostname || '').toLowerCase();
      return !(controllers || []).some((c) => {
        if (eu && normUrl(c.lan_url) && normUrl(c.lan_url) === eu) return true;
        if (en && c.avahi_name && en === (c.avahi_name || '').toLowerCase()) return true;
        return false;
      });
    }),
  );

  // --- Live output reports for the adopted table ---
  // One GET /led-controllers/outputs per adopted controller (the same
  // endpoint the mapping wizard uses): a live device read when reachable,
  // the configuration-time snapshot when not. The per-output rows and the
  // totals line in each adopted row render from these.
  let outputReports = $state({}); // uuid -> { source, outputs } | { error }

  let fetchSeq = 0; // generation guard: a stale batch must not land on a newer list
  async function fetchOutputReports() {
    if (disabled || (controllers || []).length === 0) return;
    const seq = ++fetchSeq;
    await Promise.all(
      (controllers || []).map(async (ctrl) => {
        if (!ctrl?.controller_uuid) return;
        try {
          const res = await getLEDControllerOutputs(ctrl.controller_uuid);
          if (seq !== fetchSeq) return;
          if (res?.success && res.status === 200) {
            outputReports[ctrl.controller_uuid] = {
              source: res.data?.source,
              outputs: res.data?.outputs?.outputs || [],
            };
          } else {
            // Log the raw server error for diagnostics; show the user a
            // friendly message (the raw text includes URLs, TCP details, etc.).
            if (res?.error) console.error('[DevicesPanel] outputs fetch failed:', res.error);
            outputReports[ctrl.controller_uuid] = {
              error: `Sorry, couldn't read the controller (HTTP ${res?.status}).`,
            };
          }
        } catch {
          if (seq !== fetchSeq) return;
          outputReports[ctrl.controller_uuid] = { error: 'could not reach the controller' };
        }
      }),
    );
    if (seq !== fetchSeq) return;
    // Drop reports for controllers that left the list.
    for (const k of Object.keys(outputReports)) {
      if (!(controllers || []).some((c) => c?.controller_uuid === k)) delete outputReports[k];
    }
  }

  $effect(() => {
    // Fetch (and re-fetch) when the list changes or the panel opens.
    const open = showPanel;
    const isDisabled = disabled;
    const uuids = (controllers || []).map((c) => c?.controller_uuid || '').join(',');
    if (!open || isDisabled || uuids === '') return;
    fetchOutputReports();
  });
</script>

<div class="devices-panel">
  <button class="panel-toggle" class:disabled onclick={toggle} disabled={disabled}>
    {showPanel && !disabled ? '▲' : '▼'} Discovered WLED Controllers ({disabled ? 0 : total})
  </button>
  {#if showPanel && !disabled}
    <div class="devices-content">
      <p class="devices-section-label">Adopted</p>
      {#if controllers.length === 0}
        <p class="empty-state empty-state--devices-panel">No WLED controllers have been adopted yet.</p>
      {:else}
        <div class="dp-table">
          {#each controllers as ctrl (ctrl.controller_uuid)}
            {@const report = outputReports[ctrl.controller_uuid]}
            {@const outputs = report?.outputs || []}
            <div class="dp-row">
              <div class="dp-row-info">
                <div class="dp-id">
                  <strong>{ctrl.name || 'Unknown Controller'}</strong>
                  <span class="status {isConnected(ctrl) ? 'connected' : 'disconnected'}">
                    {isConnected(ctrl) ? '● Connected' : '○ Offline'}
                  </span>
                  {#if !ctrl.configured}
                    <span class="status unconfigured">⚠ outputs unconfirmed</span>
                  {/if}
                  {#if ctrl.pixel_count > 0}
                    <span class="dp-px">{ctrl.pixel_count} pixels</span>
                  {/if}
                </div>
                {#if ctrl.lan_url}<span class="dp-url">{ctrl.lan_url}</span>{/if}
                {#if report?.error}
                  <span class="dp-output dp-output--error">
                    ⚠ {report.error} — last known: {ctrl.confirmed_outputs?.length || 0} confirmed output(s)
                  </span>
                {:else if outputs.length > 0}
                  {#each outputs as o (o.index)}
                    {@const dimmed = o.addressable === false}
                    <span class="dp-output {dimmed ? 'dp-output--dimmed' : ''}">
                      {o.label} — {o.type_name}
                      {#if dimmed}
                        · not managed
                      {:else}
                        · px {o.pixel_start}–{o.pixel_start + Math.max(o.pixel_len, 1) - 1}{o.pins?.length ? ` · GPIO ${o.pins.join(', ')}` : ''}
                      {/if}
                    </span>
                  {/each}
                  <span class="dp-totals">
                    {report.source === 'snapshot' ? 'Last known (device unreachable): ' : ''}{outputs.length} output(s)
                  </span>
                {:else if !report}
                  <span class="dp-output dp-output--dimmed">Reading the controller's outputs…</span>
                {/if}
              </div>
              <div class="dp-row-actions">
                <button
                  class="btn btn-secondary dp-btn"
                  onclick={() => onOpenConfig({ adopted: true, controller: ctrl })}
                >Configure</button>
                <WLEDIdentifyButton
                  buttonClass="dp-btn"
                  errorClass="dp-identify-error"
                  controllerUuid={ctrl.controller_uuid}
                  lanUrl={ctrl.lan_url || ''}
                  output={-1}
                  label="Identify"
                />
                <button
                  class="btn btn-secondary dp-btn"
                  disabled
                  title="Layout provisioning arrives with the sync engine"
                >Re-provision</button>
                <button
                  class="btn btn-danger dp-btn"
                  onclick={() => onOpenConfig({ adopted: true, controller: ctrl, autoAbandon: true })}
                >Abandon</button>
              </div>
            </div>
          {/each}
        </div>
      {/if}

      <p class="devices-section-label">Available — not yet adopted</p>
      {#if discovered.length === 0}
        <!-- Ghost placeholder (mDNS discovery on + no discovered controllers yet):
             covers the window after the discovery toggle goes ON and the page-load
             case; it clears as soon as the first controller lands. -->
        <div class="controller-card controller-card--devices-panel controller-card--scanning-ghost">
          <div class="controller-info">
            <strong class="scanning-ghost-label">Scanning for WLED controllers…</strong>
            <span class="avahi-name">Sorry, no un-adopted WLED controllers were found on the network.</span>
          </div>
        </div>
      {:else if visibleDiscovered.length === 0}
        <p class="empty-state empty-state--devices-panel">Every discovered controller is already adopted.</p>
      {:else}
        <div class="dp-table">
          {#each visibleDiscovered as entry (entry.hostname || entry.lan_url || entry.avahi_name)}
            <div class="dp-row">
              <div class="dp-row-info">
                <div class="dp-id">
                  <strong>{entry.name || 'Unknown Controller'}</strong>
                  <span class="status connected">● Available</span>
                </div>
                <span class="dp-url">{[entry.avahi_name, entry.lan_url].filter(Boolean).join(' · ')}</span>
              </div>
              <div class="dp-row-actions">
                <button
                  class="btn btn-primary btn-primary--devices-panel dp-btn"
                  onclick={() => onOpenConfig({ adopted: false, controller: entry })}
                >Adopt &amp; Configure</button>
                <WLEDIdentifyButton
                  buttonClass="dp-btn"
                  errorClass="dp-identify-error"
                  controllerUuid=""
                  lanUrl={entry.lan_url || ''}
                  output={-1}
                  label="Identify"
                />
              </div>
            </div>
          {/each}
        </div>
      {/if}
    </div>
  {/if}
</div>
