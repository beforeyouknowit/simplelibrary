<script>
  import './Settings.css';
  import { onMount } from 'svelte';
  import { getSettings, rerunSetup, updateMDNSSettings, destroyAndReset, listLEDControllers, listDiscoveredWLEDs } from '../lib/api.js';

  // Settings state — populated on mount
  let settings = $state({
    library: { name: '', timezone: 'UTC', sort_by: 'none', setup_complete: false, fit_clearance_threshold_pct: 10, overflow_removal_mode: 'positional', checkin_auto_navigate: false, spine_display: 'selected' },
    database: { type: '' },
    wled: { brightness: 128, color_locate: '#FFD500', color_return: '#00FF66', colour_suggested_return: '#00FF66', highlight_duration: 10, color_missing: '#BF0000', color_override: '#BF5000' },
    mdns: { enabled: true, instance_name: 'simplelibrary', scan_interval_secs: 30 },
    home_assistant: { host: '', token_set: false },
    cover_cache: { enabled: false, path: './covers', cached_count: 0, ol_cached_count: 0, user_uploaded_count: 0, total_size_bytes: 0 },
  });

  // Editable copies for form binding — all reactive
  let libraryName = $state('');
  let timezone = $state('UTC');
  let sortBy = $state('none');
  let fitClearanceThresholdPct = $state(10);
  let overflowRemovalMode = $state('positional');
  let checkInAutoNavigate = $state(false);
  let spineDisplay = $state('selected');

  let wledBrightness = $state(128);
  let colorLocate = $state('#FFD500');
  let colorReturn = $state('#00FF66');
  let colourSuggestedReturn = $state('#00FF66');
  let highlightDuration = $state(10);
  let colorMissing = $state('#BF0000');
  let colorOverride = $state('#BF5000');

  // Cover cache state — separate $state for binding to sub-components
  let coverCache = $state({ enabled: false, path: './covers', cached_count: 0, ol_cached_count: 0, user_uploaded_count: 0, total_size_bytes: 0 });

  // UI state — all reactive
  let loading = $state(true);

  // WLED controllers — the collapsible panel lives in the Network Discovery
  // & WLED Controllers section below (moved here from the Shelves page):
  // `controllers` = adopted (the database list); `discovered` = available
  // (verified by the scan, not yet adopted — in-memory on the server).
  let controllers = $state([]);
  let discovered = $state([]);
  let showDevicesPanel = $state(false);

  // Adopt & Configure modal: which controller it is talking about.
  let modalOpen = $state(false);
  let modalTarget = $state(null);

  // Both lists together (on mount, and after an adopt/abandon so the panel
  // never shows a stale available entry for a just-adopted box).
  async function fetchControllers() {
    const [ctrlData, discData] = await Promise.all([listLEDControllers(), listDiscoveredWLEDs()]);
    if (ctrlData?.success) controllers = ctrlData.data || [];
    if (discData?.success) discovered = discData.data || [];
  }

  function openConfig(target) {
    modalTarget = target;
    modalOpen = true;
  }

  function toggleDevicesPanel() {
    showDevicesPanel = !showDevicesPanel;
  }

  onMount(async () => {
    try {
      const [data] = await Promise.all([getSettings(), fetchControllers()]);
      if (data.success) {
        const d = data.data;
        settings.library.name = d.library?.name || '';
        settings.library.timezone = d.library?.timezone || 'UTC';
        settings.library.sort_by = d.library?.sort_by || 'none';
        settings.library.setup_complete = d.library?.setup_complete ?? false;
        settings.library.fit_clearance_threshold_pct = d.library?.fit_clearance_threshold_pct ?? 10;
        settings.library.overflow_removal_mode = d.library?.overflow_removal_mode || 'positional';
        settings.library.checkin_auto_navigate = d.library?.checkin_auto_navigate ?? false;
        settings.library.spine_display = d.library?.spine_display || 'selected';

        settings.database.type = d.database?.type || '';

        settings.wled.brightness = d.wled?.brightness ?? 128;
        settings.wled.color_locate = d.wled?.color_locate || '#FFD500';
        settings.wled.color_return = d.wled?.color_return || '#00FF66';
        settings.wled.colour_suggested_return = d.wled?.colour_suggested_return || '#00FF66';
        settings.wled.highlight_duration = d.wled?.highlight_duration ?? 10;
        settings.wled.color_missing = d.wled?.color_missing || '#BF0000';
        settings.wled.color_override = d.wled?.color_override || '#BF5000';

        settings.mdns.enabled = d.mdns?.enabled ?? true;
        settings.mdns.instance_name = d.mdns?.instance_name || 'simplelibrary';
        settings.mdns.scan_interval_secs = d.mdns?.scan_interval_secs ?? 30;

        settings.home_assistant.host = d.home_assistant?.host || '';
        settings.home_assistant.token_set = d.home_assistant?.token_set ?? false;

        settings.cover_cache.enabled = d.cover_cache?.enabled ?? false;
        settings.cover_cache.path = d.cover_cache?.path || './covers';
        settings.cover_cache.cached_count = d.cover_cache?.cached_count ?? 0;
        settings.cover_cache.total_size_bytes = d.cover_cache?.total_size_bytes ?? 0;

        // Also populate the separate coverCache state for binding
        coverCache.enabled = d.cover_cache?.enabled ?? false;
        coverCache.path = d.cover_cache?.path || './covers';
        coverCache.cached_count = d.cover_cache?.cached_count ?? 0;
        coverCache.ol_cached_count = d.cover_cache?.ol_cached_count ?? 0;
        coverCache.user_uploaded_count = d.cover_cache?.user_uploaded_count ?? 0;
        coverCache.total_size_bytes = d.cover_cache?.total_size_bytes ?? 0;

        // Populate form fields from loaded settings
        libraryName = settings.library.name || '';
        timezone = settings.library.timezone || 'UTC';
        sortBy = settings.library.sort_by || 'none';
        fitClearanceThresholdPct = settings.library.fit_clearance_threshold_pct ?? 10;
        overflowRemovalMode = settings.library.overflow_removal_mode || 'positional';
        checkInAutoNavigate = settings.library.checkin_auto_navigate ?? false;
        spineDisplay = settings.library.spine_display || 'selected';

        wledBrightness = settings.wled.brightness;
        colorLocate = settings.wled.color_locate;
        colorReturn = settings.wled.color_return;
        colourSuggestedReturn = settings.wled.colour_suggested_return;
        highlightDuration = settings.wled.highlight_duration;
        colorMissing = settings.wled.color_missing;
        colorOverride = settings.wled.color_override;
      }
    } catch (err) {
      console.error('Settings: failed to load settings', err);
    } finally {
      loading = false;
    }
  });

  async function handleRerunSetup() {
    if (!confirm('Re-run the setup wizard? This will allow you to reconfigure your instance of Simple Library.')) {
      return;
    }

    try {
      const result = await rerunSetup();
      if (result.success) {
        window.location.hash = 'wizard';
      } else {
        alert(`Re-run failed: ${result.error || 'unknown error'}`);
      }
    } catch (err) {
      alert(`Re-run failed: ${err.message}`);
    }
  }

  async function handleDestroyAndReset() {
    // First confirmation
    if (!confirm('⚠️ WARNING: This will permanently destroy ALL data in your Simple Library, including books, shelves, containers, and settings.')) {
      return;
    }
    // Second confirmation with stronger warning
    if (!confirm('⚠️ THIS CANNOT BE UNDONE. All data will be permanently erased with no possibility of recovery. Are you absolutely sure?')) {
      return;
    }

    try {
      const result = await destroyAndReset();
      if (result.success) {
        // Clear any client-side state and redirect to setup wizard
        window.location.hash = 'wizard';
        // Force a full page reload to ensure clean state
        window.location.reload();
      } else {
        alert('Failed to destroy and reset: ' + (result.error || 'Unknown error'));
      }
    } catch (err) {
      console.error('Destroy & Reset failed:', err);
      alert('Failed to destroy and reset. Please try again.');
    }
  }

  // Live discovery: the server nudges (wled-discovery-changed, re-emitted
  // as a window event by App) whenever its discovery registry changes — a
  // box appeared or moved, an adopt/abandon altered the list, or the
  // registry reset on a discovery restart. Re-fetching replaces the
  // "Scanning…" ghost with real data as soon as the scan finds anything,
  // with no page refresh.
  onMount(() => {
    const onDiscoveryChanged = () => {
      fetchControllers().catch(() => {});
    };
    window.addEventListener('wled-discovery-changed', onDiscoveryChanged);
    return () => window.removeEventListener('wled-discovery-changed', onDiscoveryChanged);
  });

  // A successful re-enable runs a fresh discovery sweep on the server (the
  // discovery registry resets on restart), and this page never polls — so
  // re-fetch the lists now and, when re-enabling, once more after the
  // server's initial scan has had time to land.
  let mdnsRescanTimer = null;

  function refreshAfterToggleMDNS(newEnabled) {
    if (mdnsRescanTimer) {
      clearTimeout(mdnsRescanTimer);
      mdnsRescanTimer = null;
    }
    fetchControllers().catch(() => {});
    if (newEnabled) {
      mdnsRescanTimer = setTimeout(() => {
        mdnsRescanTimer = null;
        fetchControllers().catch(() => {});
      }, 4000);
    }
  }

  async function toggleMDNS() {
    const newEnabled = !settings.mdns.enabled;
    try {
      const result = await updateMDNSSettings({ enabled: newEnabled });
      if (result.success) {
        settings.mdns.enabled = newEnabled;
        refreshAfterToggleMDNS(newEnabled);
      } else {
        alert('Failed to update mDNS settings.');
      }
    } catch (err) {
      console.error('Failed to toggle mDNS:', err);
      alert('Failed to update mDNS settings.');
    }
  }

  // Import sub-components
  import LibrarySettingsPanel from '../components/LibrarySettingsPanel.svelte';
  import WLEDSettingsPanel from '../components/WLEDSettingsPanel.svelte';
  import CoverCachePanel from '../components/CoverCachePanel.svelte';
  import ImportExportPanel from '../components/ImportExportPanel.svelte';
  import DevicesPanel from '../components/DevicesPanel.svelte';
  import WLEDControllerModal from '../components/WLEDControllerModal.svelte';
  import MaskedIcon from '../components/icons/MaskedIcon.svelte';
</script>

<div class="settings-page">
  <h2>Settings</h2>

  {#if loading}
    <div class="loading-state loading-state--settings">
      <div class="spinner spinner--settings"></div>
      <p>Loading settings...</p>
    </div>
  {:else}

    <!-- Library Settings -->
    <LibrarySettingsPanel bind:libraryName bind:timezone bind:sortBy bind:fitClearanceThresholdPct bind:overflowRemovalMode bind:checkInAutoNavigate bind:spineDisplay />

    <!-- Database Info (Read-Only) -->
    <section class="settings-section">
      <div class="section-header">
        <h3 class="icon-heading"><MaskedIcon name="database" size="48px" colorVar="--color-text-heading" /> Database</h3>
        <span class="section-description">Current backend configuration (read-only)</span>
      </div>

      <div class="info-group">
        <div class="info-row">
          <span class="info-label">Backend Type</span>
          <span class="info-value badge">{settings.database.type}</span>
        </div>
      </div>

      <p class="info-note">Note: Database backend cannot be changed after setup. Re-run the setup wizard to switch backends.</p>
    </section>

    <!-- WLED LED Settings -->
    <WLEDSettingsPanel {wledBrightness} {colorLocate} {colorReturn} {colourSuggestedReturn} {highlightDuration} {colorMissing} {colorOverride} />

    <!-- mDNS Discovery -->
    <section class="settings-section">
      <div class="section-header">
        <h3 class="icon-heading"><MaskedIcon name="radar" size="48px" colorVar="--color-text-heading" /> Network Discovery &amp; WLED Controllers</h3>
        <span class="section-description">mDNS/Avahi service discovery settings</span>
      </div>

      <div class="form-group form-group--settings">
        <label class="toggle-label toggle-label--settings">
          <input type="checkbox" checked={settings.mdns.enabled} onchange={toggleMDNS} />
          <span class="toggle-track"></span>
          <span class="toggle-text">mDNS Discovery {settings.mdns.enabled ? '(Enabled)' : '(Disabled)'}
          </span>
        </label>
      </div>

      <div class="info-group">
        <div class="info-row">
          <span class="info-label">Instance Name</span>
          <span class="info-value">{settings.mdns.instance_name}.local</span>
        </div>
        <div class="info-row">
          <span class="info-label">Scan Interval</span>
          <span class="info-value">{settings.mdns.scan_interval_secs}s</span>
        </div>
      </div>

      <p class="info-note">Note: mDNS settings are configured via environment variables or the setup wizard. Changes require a restart.</p>

      <p class="info-note">Turning mDNS discovery back on runs a fresh discovery sweep: controllers you previously abandoned can appear in the list below again, ready for re-adoption.</p>

      <div class="discovered-devices">
        <DevicesPanel {controllers} {discovered} disabled={!settings.mdns.enabled} showPanel={showDevicesPanel} on:toggle={toggleDevicesPanel} onOpenConfig={openConfig} />
      </div>
    </section>

    <!-- Home Assistant Integration -->
    <section class="settings-section">
      <div class="section-header">
        <h3 class="icon-heading"><MaskedIcon name="home-assistant" size="48px" colorVar="--color-text-heading" /> Home Assistant</h3>
        <span class="section-description">Smart home dashboard integration</span>
      </div>

      <div class="info-group">
        <div class="info-row">
          <span class="info-label">Status</span>
          <span class="info-value badge {settings.home_assistant.host ? 'badge-connected' : 'badge-disconnected'}">
            {settings.home_assistant.host ? 'Configured' : 'Not Configured'}
          </span>
        </div>
        {#if settings.home_assistant.host}
          <div class="info-row">
            <span class="info-label">Host</span>
            <span class="info-value">{settings.home_assistant.host}</span>
          </div>
          <div class="info-row">
            <span class="info-label">Token</span>
            <span class="info-value">••••••••••••</span>
          </div>
        {/if}
      </div>

      <p class="info-note">Note: Home Assistant settings are configured via environment variables. Set HOMEASSISTANT_HOST and HOMEASSISTANT_TOKEN values in your Simple Library installation's `.env` file.</p>
    </section>

    <!-- Cover Image Caching -->
    <CoverCachePanel bind:coverCache />

    <!-- Import/Export -->
    <ImportExportPanel />

    <!-- Danger Zone -->
    <section class="settings-section danger-zone">
      <div class="section-header">
        <h3 class="icon-heading"><MaskedIcon name="gear" size="48px" colorVar="--color-text-heading" /> Maintenance</h3>
      </div>

      <div class="form-group form-group--settings">
        <!-- svelte-ignore a11y_label_has_associated_control -->
        <label>Re-run Setup Wizard</label>
        <p class="form-help form-help--settings">Return to the initial setup wizard to reconfigure your instance. Existing data will be preserved.</p>
        <button class="btn btn-warning btn-warning--settings" onclick={handleRerunSetup}>Re-run Setup Wizard</button>
      </div>

      <div class="form-group form-group--settings destroy-section">
        <label>Destroy & Reset</label>
        <p class="form-help form-help--settings form-help-danger">Permanently erase ALL data and return to the initial setup. This action cannot be undone.</p>
        <button class="btn btn-danger btn-danger--settings" onclick={handleDestroyAndReset}>Destroy & Reset</button>
      </div>
    </section>

  {/if}

  <WLEDControllerModal bind:open={modalOpen} target={modalTarget} onAdopted={fetchControllers} onAbandoned={fetchControllers} />
</div>

