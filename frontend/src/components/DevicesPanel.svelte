<script>
  import './DevicesPanel.css';
  import { createEventDispatcher } from 'svelte';
  import { wledControllerStatus } from '../lib/stores.js';

  let {
    controllers = [], // adopted controllers (the database list)
    discovered = [], // available: verified by the scan, not yet adopted
    showPanel = false,
    disabled = false, // mDNS switch off — the panel greys out (existing contract)
    onOpenConfig = () => {}, // callback: { adopted, controller }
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
</script>

<div class="devices-panel">
  <button class="panel-toggle" class:disabled onclick={toggle} disabled={disabled}>
    {showPanel && !disabled ? '▲' : '▼'} Discovered WLED Controllers ({disabled ? 0 : total})
  </button>
  {#if showPanel && !disabled}
    <div class="devices-content">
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
      {:else}
        {#each discovered as entry (entry.hostname || entry.lan_url || entry.avahi_name)}
          <div class="controller-card controller-card--devices-panel">
            <div class="controller-info">
              <strong>{entry.name || entry.avahi_name || entry.lan_url || 'Unknown Controller'}</strong>
              <span class="avahi-name">{[entry.avahi_name, entry.lan_url].filter(Boolean).join(' · ')}</span>
            </div>
            <div class="controller-meta">
              <span class="status connected">● Available</span>
              <button
                class="btn btn-primary btn-primary--devices-panel"
                onclick={() => onOpenConfig({ adopted: false, controller: entry })}
              >Adopt &amp; Configure</button>
            </div>
          </div>
        {/each}
      {/if}

      <p class="devices-section-label">Adopted</p>
      {#if controllers.length === 0}
        <p class="empty-state empty-state--devices-panel">No WLED controllers have been adopted yet.</p>
      {:else}
        {#each controllers as ctrl (ctrl.controller_uuid)}
          <div class="controller-card controller-card--devices-panel">
            <div class="controller-info">
              <strong>{ctrl.name || ctrl.lan_url || 'Unknown Controller'}</strong>
              {#if ctrl.avahi_name}<span class="avahi-name">{ctrl.avahi_name}</span>{/if}
            </div>
            <div class="controller-meta">
              <span class="status {isConnected(ctrl) ? 'connected' : 'disconnected'}">
                {isConnected(ctrl) ? '● Connected' : '○ Offline'}
              </span>
              {#if !ctrl.configured}
                <span class="status unconfigured">⚠ outputs unconfirmed</span>
              {/if}
              {#if ctrl.pixel_count > 0}<span>{ctrl.pixel_count} pixels</span>{/if}
              <button
                class="btn btn-primary btn-primary--devices-panel"
                onclick={() => onOpenConfig({ adopted: true, controller: ctrl })}
              >Adopt &amp; Configure</button>
            </div>
          </div>
        {/each}
      {/if}
    </div>
  {/if}
</div>
