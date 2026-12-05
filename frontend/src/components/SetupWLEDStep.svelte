<!-- SetupWLEDStep — the setup wizard's WLED step content, in two modes:

     FRESH (a blank library): a card that walks the user through their FIRST
     WLED controller — pick it (the select: adopted, discovered while
     auto-discovery is on, or a hand-typed URL), see its declared outputs,
     and light one with [Identify] so they can confirm SimpleLibrary is
     talking to the right box. The identify run is address-based and holds
     until the button unmounts (leaving the step stops it; a server
     backstop covers a dead browser).

     EXISTING (a re-run: the library already has controllers): the card
     turns into the check-in list — one row per adopted controller
     (identity, per-output lines, [Identify]), the discovered controllers
     below them while auto-discovery is on, and a manual URL row so a box
     mDNS never finds can still be checked in on.

     Both modes share: the manual entry row, the Auto-discover checkbox
     (unchecking it makes the mDNS-discovered controllers disappear from
     the available list, leaving manual entry the only discovery path),
     controller IPs as links to the boxes' WLED web UIs, and per-output
     strip-layout entry (the SetupWLEDOutputConfig block: type, length,
     mA/LED — a vendor-FRESH 0-px output auto-opens it, since it cannot be
     identified until it has a length). In fresh mode a SAVE also adopts
     the controller into the library ("Save & Adopt Controller"), so a
     freshly unboxed controller comes out of the wizard fully working.
-->
<script>
  import './SetupWLEDStep.css';
  import { onMount } from 'svelte';
  import {
    listLEDControllers,
    listDiscoveredWLEDs,
    scanNetworkDevices,
    getLEDControllerOutputsByURL,
    getLEDControllerOutputs,
  } from '../lib/api.js';
  import WLEDIdentifyButton from './WLEDIdentifyButton.svelte';
  import SetupWLEDOutputConfig from './SetupWLEDOutputConfig.svelte';

  // A re-run of the wizard (setup already complete) flips the card to the
  // existing-library check-in list. mdnsEnabled binds to the wizard's
  // mDNS preference (persisted on finalization).
  let { existing = false, mdnsEnabled = $bindable(true) } = $props();

  const MANUAL = '__manual__';

  let adopted = $state([]);
  let discovered = $state([]);
  let loading = $state(true);
  let scanning = $state(false);
  // The select's value (fresh mode): the controller's lan_url, or MANUAL
  // for the hand-typed URL field.
  let selectedUrl = $state('');
  let manualUrl = $state('');
  // Existing mode: the manual check-in row.
  let existingManualUrl = $state('');
  let manualTarget = $state('');
  let manualReports = $state({}); // url -> report | { error }
  let manualSeq = 0;
  let loadingManual = $state(false);

  // The target controller's declared outputs (fresh mode: a live read of
  // the address; existing mode: the uuid path with the server's snapshot
  // fallback, feeding the adopted rows). Report shape:
  // { source, name, outputs, types } | { error }.
  let outputReports = $state({}); // uuid or url -> report
  let loadingOutputs = $state(false);

  // The open strip-layout config: one at a time, keyed `rowId#outputIndex`
  // (rowId = the uuid for adopted rows, the url for fresh/manual rows).
  let configOpen = $state('');
  // Keys the auto-open has already surfaced (a dismissed 0-px output must
  // not re-open into a cancel loop).
  let autoOpened = $state({});

  // Card-level confirmation of the last save (survives the config block
  // closing: "Saved the strip layout…" / "…added X to your library.").
  let cardNote = $state('');
  let cardNoteWarn = $state(false);

  const targetUrl = $derived(selectedUrl === MANUAL ? manualUrl.trim() : selectedUrl);
  const targetReport = $derived(outputReports[targetUrl] || null);
  const outputs = $derived(targetReport?.outputs || []);
  const outputsSource = $derived(targetReport?.source || '');
  const outputsError = $derived(targetReport?.error || '');
  let selectedOutputIndex = $state(null);
  let outputSeq = 0;
  // The fresh-mode selected output; its 0-px state gates the [Identify].
  const selectedOutput = $derived(outputs.find((o) => o.index === selectedOutputIndex) || null);
  const needsConfig = $derived(
    selectedOutput !== null && selectedOutput.pixel_len === 0 && selectedOutput.addressable !== false,
  );
  const configForSelected = $derived(
    selectedOutput && configOpen === `${targetUrl}#${selectedOutput.index}` ? selectedOutput : null,
  );

  // Post-save identify: remount the fresh-mode button so its autoStart fires
  // once on the freshly-written output (the visual proof the write landed).
  let confirmFire = $state(false);
  let identifyKey = $state(0);

  async function loadLists() {
    loading = true;
    try {
      const [adoptedRes, discoveredRes] = await Promise.all([
        listLEDControllers().catch(() => null),
        listDiscoveredWLEDs().catch(() => null)
      ]);
      adopted = adoptedRes?.data || [];
      discovered = discoveredRes?.data || [];
      if (!existing && selectedUrl === '') {
        // A fresh install has no adopted box yet: land on the first
        // discovered one so the card is useful the moment a scan finishes.
        const first = discovered[0] || adopted[0];
        if (first?.lan_url) selectedUrl = first.lan_url;
      }
    } catch (e) {
      console.error('[SetupWLEDStep] failed to load controllers:', e);
    } finally {
      loading = false;
    }
  }

  // The LED strip wizard's scan path: trigger the server scan, give the mDNS
  // pass a few seconds, then re-fetch the discovered list.
  async function handleScan() {
    if (scanning || existing || !mdnsEnabled) return;
    scanning = true;
    try {
      await scanNetworkDevices();
      await new Promise((resolve) => setTimeout(resolve, 4000));
      await loadLists();
    } catch (e) {
      console.error('[SetupWLEDStep] network scan failed:', e);
    } finally {
      scanning = false;
    }
  }

  // Existing-mode manual check-in: read the hand-typed address's outputs so
  // the box appears as a row (a box mDNS never found, or the user simply
  // prefers to type).
  async function goManual() {
    const url = existingManualUrl.trim();
    if (!url) return;
    const mySeq = ++manualSeq;
    manualTarget = url;
    loadingManual = true;
    manualReports[url] = { error: '' }; // placeholder: the row shows its loading line
    try {
      const res = await getLEDControllerOutputsByURL(url);
      if (mySeq !== manualSeq) return;
      manualReports[url] =
        res?.success && res.data?.outputs
          ? {
              source: res.data.source || 'live',
              name: res.data.outputs.name || '',
              outputs: res.data.outputs.outputs || [],
              types: res.data.types || [],
            }
          : { error: "Sorry, couldn't read the controller." };
    } catch {
      if (mySeq === manualSeq) manualReports[manualTarget] = { error: "Sorry, couldn't reach the controller." };
    } finally {
      if (mySeq === manualSeq) loadingManual = false;
    }
  }

  // Read the target controller's outputs (fresh mode: by URL; existing mode:
  // by uuid for every adopted controller). Generation-guarded.
  $effect(() => {
    const url = targetUrl;
    const existingNow = existing;
    const seq = ++outputSeq;
    const jobs = [];
    if (existingNow) {
      for (const c of adopted) {
        if (c?.controller_uuid) jobs.push(c.controller_uuid);
      }
    } else if (url) {
      jobs.push(url);
    }
    if (jobs.length === 0) {
      if (seq === outputSeq) {
        outputReports = {};
        selectedOutputIndex = null;
      }
      return;
    }
    let cancelled = false;
    loadingOutputs = jobs.length > 0;
    for (const key of jobs) {
      const req = existingNow ? getLEDControllerOutputs(key) : getLEDControllerOutputsByURL(key);
      req
        .then((res) => {
          if (cancelled || seq !== outputSeq) return;
          if (res?.success && res.data?.outputs) {
            outputReports[key] = {
              source: res.data.source || 'live',
              name: res.data.outputs.name || '',
              outputs: res.data.outputs.outputs || [],
              types: res.data.types || [],
            };
          } else {
            outputReports[key] = { error: "Sorry, couldn't read the controller." };
          }
        })
        .catch(() => {
          if (cancelled || seq !== outputSeq) return;
          outputReports[key] = { error: "Sorry, couldn't reach the controller." };
        })
        .finally(() => {
          if (!cancelled && seq === outputSeq) loadingOutputs = false;
        });
    }
    // A lone addressable output needs no further choice.
    if (!existingNow) {
      getLEDControllerOutputsByURL(url).then((res) => {
        if (cancelled || seq !== outputSeq) return;
        if (res?.success && res.data?.outputs) {
          const addressable = (res.data.outputs.outputs || []).filter((o) => o.addressable);
          if (addressable.length === 1) selectedOutputIndex = addressable[0].index;
        }
      }).catch(() => {});
    }
    return () => {
      cancelled = true;
    };
  });

  // A 0-px addressable output cannot be identified — auto-open its layout
  // config once (fresh: the selected output; existing: the first one found
  // in the adopted rows). A dismissed one is never re-opened.
  $effect(() => {
    if (existing) {
      if (configOpen) return; // never steal an open config
      for (const c of adopted) {
        const report = outputReports[c.controller_uuid];
        for (const o of report?.outputs || []) {
          const key = `${c.controller_uuid}#${o.index}`;
          if (o.addressable !== false && o.pixel_len === 0 && !autoOpened[key]) {
            autoOpened[key] = true;
            configOpen = key;
            return;
          }
        }
      }
    } else if (selectedOutput && !configOpen) {
      const key = `${targetUrl}#${selectedOutput.index}`;
      if (selectedOutput.pixel_len === 0 && selectedOutput.addressable !== false && !autoOpened[key]) {
        autoOpened[key] = true;
        configOpen = key;
      }
    }
  });

  function openRowConfig(rowId, url, output) {
    configOpen = `${rowId}#${output.index}`;
    delete autoOpened[`${rowId}#${output.index}`]; // a deliberate open, not an auto-open
  }

  function openSelectedConfig(output) {
    selectedOutputIndex = output.index;
    configOpen = `${targetUrl}#${output.index}`;
    delete autoOpened[`${targetUrl}#${output.index}`];
  }

  function closeConfig() {
    configOpen = '';
  }

  // The config block's save finished: note at card level, close the block,
  // re-read the row the box re-inits on the cfg save — and in fresh mode
  // fire the identify once on the written output.
  function handleConfigSaved(result, row) {
    cardNote = result.note;
    cardNoteWarn = result.warn;
    configOpen = '';
    if (!row?.url) return;
    getLEDControllerOutputsByURL(row.url)
      .then((res) => {
        if (!(res?.success && res.data?.outputs)) return;
        const rep = {
          source: res.data.source || 'live',
          name: res.data.outputs.name || '',
          outputs: res.data.outputs.outputs || [],
          types: res.data.types || [],
        };
        if (row.key && outputReports[row.key]) outputReports[row.key] = rep;
        if (row.manual) manualReports[row.url] = rep;
      })
      .catch(() => {});
    if (!existing) {
      confirmFire = true;
      identifyKey += 1;
    }
  }

  onMount(() => {
    loadLists();
  });
</script>

<div class="sws-card">
  <h4>{existing ? "Let's check in on your WLED controllers." : "Let's find and adopt your first WLED controller."}</h4>
  {#if existing}
    <p class="sws-description">
      Your existing SimpleLibrary database already had controllers under
      management, which are listed below.
    </p>
    <p class="sws-description">
      If you need help to confirm which controllers are under SimpleLibrary's
      control, please click the "Identify" button corresponding to each one.
    </p>
    <p class="sws-description">
      You can always manage your controllers at any time from Settings.
    </p>
    <div class="sws-pick-row">
      <div class="sws-field">
        <label for="sws-existing-manual">Optional: Manually add a controller by IP address</label>
        <input
          id="sws-existing-manual"
          type="text"
          bind:value={existingManualUrl}
          placeholder="http://192.0.2.50"
          spellcheck="false"
          autocomplete="off"
        />
      </div>
      <button class="btn btn-secondary sws-scan" onclick={goManual} disabled={!existingManualUrl.trim()}>Go</button>
    </div>
  {:else}
    <p class="sws-description">
      Please ensure that your controller is already connected to your
      network, either by wired ethernet, or by
      <a href="https://kno.wled.ge/basics/getting-started/#wifi-setup" target="_blank" rel="noopener">Wi-Fi</a>.
    </p>
    <p class="sws-description">
      SimpleLibrary scans your network to help find and connect to WLED
      controllers, using mDNS/Bonjour. Most WLED controllers support this by
      default, so once the controller is on your network, SimpleLibrary
      should find them for you, as seen below.
    </p>

    <div class="sws-pick-row">
      <div class="sws-field">
        <label for="sws-controller">WLED Controller</label>
        <select id="sws-controller" bind:value={selectedUrl} disabled={loading}>
          {#if adopted.length > 0}
            {#each adopted as c (c.lan_url)}
              <option value={c.lan_url}>{c.name || 'Unnamed'} — {c.lan_url}</option>
            {/each}
          {/if}
          {#if mdnsEnabled && discovered.length > 0}
            <optgroup label="Discovered on your network">
              {#each discovered as c (c.lan_url)}
                <option value={c.lan_url}>{c.name || c.hostname || c.lan_url} — {c.lan_url}</option>
              {/each}
            </optgroup>
          {/if}
          <option value={MANUAL}>Enter a URL manually…</option>
        </select>
      </div>
      <button class="btn btn-secondary sws-scan" onclick={handleScan} disabled={scanning || !mdnsEnabled}>
        {scanning ? 'Scanning…' : 'Scan Network'}
      </button>
    </div>

    {#if selectedUrl === MANUAL}
      <div class="sws-field">
        <label for="sws-manual-url">Controller URL</label>
        <input
          id="sws-manual-url"
          type="text"
          bind:value={manualUrl}
          placeholder="http://192.0.2.50"
          spellcheck="false"
          autocomplete="off"
        />
      </div>
    {/if}
  {/if}

  <label class="sws-checkbox">
    <input type="checkbox" bind:checked={mdnsEnabled} /> Auto-discover WLED controllers via mDNS
  </label>

  {#if existing}
    {#if loading}
      <p class="sws-muted">Loading controllers…</p>
    {:else if adopted.length === 0}
      <p class="sws-muted">No WLED controllers in this library yet — add them from Settings, or by address above.</p>
    {:else}
      {#each adopted as c (c.controller_uuid)}
        {@const report = outputReports[c.controller_uuid]}
        <div class="sws-adopted-row">
          <div class="sws-adopted-head">
            <div class="sws-adopted-id">
              <strong>{c.name || 'Unknown Controller'}</strong>
              <span class="sws-status" class:sws-status--on={c.connected}>{c.connected ? '● Connected' : '○ Offline'}</span>
              <a class="sws-url" href={c.lan_url} target="_blank" rel="noopener" title="Open the WLED web UI">{c.lan_url}</a>
            </div>
            <div class="sws-adopted-actions">
              <WLEDIdentifyButton
                controllerUuid={c.controller_uuid}
                output={-1}
                label="Identify"
                countless
                buttonClass="sws-btn"
              />
            </div>
          </div>
          {#if loadingOutputs && !report}
            <span class="sws-muted sws-adopted-line">Reading outputs…</span>
          {:else if report?.error}
            <span class="sws-error sws-adopted-line">{report.error}</span>
          {:else if report?.outputs}
            {#each report.outputs as o (o.index)}
              <div class="sws-out">
                <span class="sws-adopted-line" class:dimmed={!o.addressable}>
                  {o.label || 'Output ' + (o.index + 1)} — {o.type_name}, px {o.pixel_start}–{o.pixel_start + Math.max(o.pixel_len - 1, 0)}{!o.addressable ? ' (not managed)' : o.pixel_len === 0 ? ' (no strip configured yet)' : ''}
                </span>
                {#if o.addressable}
                  <button class="sws-mini" onclick={() => openRowConfig(c.controller_uuid, c.lan_url, o)}>
                    {o.pixel_len === 0 ? 'Configure' : 'Re-configure'}
                  </button>
                {/if}
              </div>
              {#if o.addressable && configOpen === `${c.controller_uuid}#${o.index}`}
                <SetupWLEDOutputConfig
                  types={report.types || []}
                  output={o}
                  controllerUrl={c.lan_url}
                  deviceName={c.name || ''}
                  adopt={false}
                  onClose={closeConfig}
                  onSaved={(result) => handleConfigSaved(result, { key: c.controller_uuid, url: c.lan_url, outputIndex: o.index })}
                />
              {/if}
            {/each}
            {#if report.source === 'snapshot'}
              <span class="sws-muted sws-adopted-line">Couldn't reach the controller — showing its saved configuration.</span>
            {/if}
          {/if}
        </div>
      {/each}
    {/if}

    {#if mdnsEnabled && discovered.length > 0}
      <p class="sws-group-label">Discovered on your network</p>
      {#each discovered as d (d.lan_url)}
        <div class="sws-adopted-row sws-adopted-row--discovered">
          <div class="sws-adopted-head">
            <div class="sws-adopted-id">
              <strong>{d.name || d.avahi_name || 'Unknown Controller'}</strong>
              <a class="sws-url" href={d.lan_url} target="_blank" rel="noopener" title="Open the WLED web UI">{d.lan_url}</a>
            </div>
            <div class="sws-adopted-actions">
              <WLEDIdentifyButton
                lanUrl={d.lan_url}
                output={-1}
                label="Identify"
                countless
                buttonClass="sws-btn"
              />
            </div>
          </div>
        </div>
      {/each}
    {/if}

    {#if manualTarget}
      {@const mReport = manualReports[manualTarget]}
      <div class="sws-adopted-row sws-adopted-row--manual">
        <div class="sws-adopted-head">
          <div class="sws-adopted-id">
            <strong>{mReport?.name || manualTarget}</strong>
            <span class="sws-status">manual entry</span>
            <a class="sws-url" href={manualTarget} target="_blank" rel="noopener" title="Open the WLED web UI">{manualTarget}</a>
          </div>
          <div class="sws-adopted-actions">
            <WLEDIdentifyButton
              lanUrl={manualTarget}
              output={-1}
              label="Identify"
              countless
              buttonClass="sws-btn"
            />
          </div>
        </div>
        {#if loadingManual || (!mReport?.error && !mReport?.outputs)}
          <span class="sws-muted sws-adopted-line">Reading the controller…</span>
        {:else if mReport?.error}
          <span class="sws-error sws-adopted-line">{mReport.error}</span>
        {:else}
          {#each mReport.outputs as o (o.index)}
            <div class="sws-out">
              <span class="sws-adopted-line" class:dimmed={!o.addressable}>
                {o.label || 'Output ' + (o.index + 1)} — {o.type_name}, px {o.pixel_start}–{o.pixel_start + Math.max(o.pixel_len - 1, 0)}{!o.addressable ? ' (not managed)' : o.pixel_len === 0 ? ' (no strip configured yet)' : ''}
              </span>
              {#if o.addressable}
                <button class="sws-mini" onclick={() => openRowConfig('manual', manualTarget, o)}>
                  {o.pixel_len === 0 ? 'Configure' : 'Re-configure'}
                </button>
              {/if}
            </div>
            {#if o.addressable && configOpen === `manual#${o.index}`}
              <SetupWLEDOutputConfig
                types={mReport.types || []}
                output={o}
                controllerUrl={manualTarget}
                deviceName={mReport.name || ''}
                adopt={false}
                onClose={closeConfig}
                onSaved={(result) => handleConfigSaved(result, { key: '', manual: true, url: manualTarget, outputIndex: o.index })}
              />
            {/if}
          {/each}
        {/if}
      </div>
    {/if}

  {:else}
    {#if targetUrl}
      <div class="sws-output-list">
        {#if loadingOutputs}
          <p class="sws-muted">Reading the controller…</p>
        {:else if outputsError !== ''}
          <p class="sws-error" role="alert">{outputsError}</p>
        {:else if outputs.length > 0}
          {#each outputs as output (output.index)}
            {@const tileSelected = selectedOutputIndex === output.index}
            <div
              class="sws-output-tile"
              class:selected={tileSelected}
              class:dimmed={!output.addressable}
              title={output.addressable ? 'Select this output' : 'Non-addressable output — not managed'}
              role="button"
              tabindex={output.addressable ? 0 : -1}
              onclick={output.addressable ? () => (selectedOutputIndex = output.index) : undefined}
              onkeydown={output.addressable ? (e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); selectedOutputIndex = output.index; } } : undefined}
            >
              <span class="sws-output-label">{output.label || 'Output ' + (output.index + 1)}</span>
              <span class="sws-output-type">{output.type_name}</span>
              <span class="sws-output-px">{output.pixel_start}–{output.pixel_start + Math.max(output.pixel_len - 1, 0)} ({output.pixel_len}px)</span>
              {#if !output.addressable}
                <span class="sws-output-flag">non-addressable</span>
              {:else if output.pixel_len === 0}
                <span class="sws-output-flag">no strip configured yet</span>
              {/if}
              {#if output.addressable}
                <button class="sws-mini" onclick={(e) => { e.stopPropagation(); openSelectedConfig(output); }}>
                  {output.pixel_len === 0 ? 'Configure' : 'Re-configure'}
                </button>
              {/if}
            </div>
          {/each}
          {#if outputsSource === 'snapshot'}
            <p class="sws-muted">Couldn't reach the controller — showing its saved configuration.</p>
          {/if}
        {:else}
          <p class="sws-muted">This controller declares no LED outputs.</p>
        {/if}
      </div>

      {#if configForSelected}
        <SetupWLEDOutputConfig
          types={targetReport?.types || []}
          output={configForSelected}
          controllerUrl={targetUrl}
          deviceName={targetReport?.name || ''}
          adopt
          onClose={closeConfig}
          onSaved={(result) => handleConfigSaved(result, { key: targetUrl, url: targetUrl, outputIndex: configForSelected.index })}
        />
      {/if}

      <div class="sws-identify-row">
        {#key identifyKey}
          <WLEDIdentifyButton
            lanUrl={targetUrl}
            output={selectedOutputIndex ?? -1}
            countless
            autoStart={confirmFire}
            disabled={needsConfig}
            onRunningChange={(r) => {
              if (r) confirmFire = false;
            }}
            buttonClass="sws-btn"
          />
        {/key}
        {#if needsConfig}
          <p class="sws-muted">Identify unlocks once the output has a strip length — save the configuration above.</p>
        {/if}
      </div>

      {#if cardNote}
        <p class="sws-note" class:sws-note--warn={cardNoteWarn}>{cardNote}</p>
      {/if}
    {/if}
  {/if}

  {#if existing && cardNote}
    <p class="sws-note" class:sws-note--warn={cardNoteWarn}>{cardNote}</p>
  {/if}
</div>
