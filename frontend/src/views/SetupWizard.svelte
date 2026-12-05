<script>
  import './SetupWizard.css';
  import { onMount } from 'svelte';
  import FullLibraryBackup from '../components/FullLibraryBackup.svelte';
  import SetupWLEDStep from '../components/SetupWLEDStep.svelte';
  import MaskedIcon from '../components/icons/MaskedIcon.svelte';
  import LibraryDestroyModal from '../components/LibraryDestroyModal.svelte';


  // onComplete (optional): called by the "Go to Dashboard" button AND by the
  // Import Existing Library pane's [Finish Setup] — the host app owns view
  // routing; without it the buttons are no-op-safe dead ends.
  let { onComplete = null } = $props();

  let step = $state(0);
  // The Import Existing Library pane: the wizard content is swapped for the
  // shared Full Library Backup interface (the same one the Settings page
  // renders). A successful restore IS setup completion — the server applies
  // the backup's settings to the fresh install and marks it complete
  // (regardless of the source archive's own flag), so [Finish Setup]
  // navigates straight to the dashboard, skipping every remaining step.
  let importMode = $state(false);

  function enterImportMode() {
    importMode = true;
  }

  function exitImportMode() {
    importMode = false;
  }

  function handleRestoreComplete() {
    onComplete?.();
  }
  let libraryName = $state('');
  let timezone = $state('America/Vancouver');

  // The timezone field's preset suggestions, grouped by region. A saved
  // value missing from the list is still offered (first, ungrouped) so a
  // hand-entered / unusual zone is never lost on a re-run.
  const TIMEZONE_PRESETS = [
    {
      label: 'North & Central America',
      zones: [
        'America/Vancouver', 'America/Edmonton', 'America/Denver', 'America/Chicago',
        'America/Toronto', 'America/Winnipeg', 'America/Montreal', 'America/New_York',
        'America/Mexico_City', 'America/Panama', 'America/Bogota', 'America/Lima',
      ],
    },
    {
      label: 'South America',
      zones: ['America/Sao_Paulo', 'America/Buenos_Aires', 'America/Caracas', 'America/Santiago'],
    },
    {
      label: 'Europe',
      zones: [
        'Europe/London', 'Europe/Dublin', 'Europe/Paris', 'Europe/Berlin',
        'Europe/Madrid', 'Europe/Rome', 'Europe/Amsterdam', 'Europe/Stockholm',
        'Europe/Warsaw', 'Europe/Athens', 'Europe/Istanbul', 'Europe/Moscow',
      ],
    },
    {
      label: 'Asia',
      zones: [
        'Asia/Dubai', 'Asia/Karachi', 'Asia/Kolkata', 'Asia/Bangkok',
        'Asia/Singapore', 'Asia/Shanghai', 'Asia/Hong_Kong', 'Asia/Seoul', 'Asia/Tokyo',
      ],
    },
    {
      label: 'Oceania & Pacific',
      zones: ['Australia/Perth', 'Australia/Adelaide', 'Australia/Sydney', 'Australia/Melbourne', 'Pacific/Auckland', 'Pacific/Fiji'],
    },
    { label: 'Other', zones: ['UTC'] },
  ];

  function inTimezonePresets(zone) {
    return TIMEZONE_PRESETS.some((g) => g.zones.includes(zone));
  }
  let selectedDb = $state('sqlite'); // 'sqlite' or 'couchdb'
  let mdnsEnabled = $state(true);
  let addDemoData = $state(false);
  // "Existing library" detection is a content probe, NOT the setup_complete
  // flag: the Re-run button must CLEAR that flag (the app's boot gate keeps
  // the wizard surfaced across reloads while it is false), so the flag reads
  // false the moment a re-run starts. A populated library is obviously in
  // use — the same heuristic the boot gate applies (see App.svelte). Drives
  // the database step's pill, the LED step's check-in mode, and hides the
  // demo-data checkbox on re-runs of a populated library.
  let existingLibrary = $state(false);

  // --- Database step state ---
  // dbInfo: the server's view of the database step, from GET /api/settings
  // (the live backend badge value + the pre-fill values + the charset note).
  let dbInfo = $state({
    type: 'sqlite',
    path: '',
    host: '',
    port: '',
    user: '',
    pass: '',
    pass_set: false,
    charset: 'utf-8',
  });
  let dbHost = $state('');
  let dbPort = $state('');
  let dbUser = $state('');
  // dbPass is the value that will actually be submitted. When the server
  // reports a stored password (pass_set) the field displays the mask and
  // passTouched stays false — submitting the mask would store literal
  // bullets, so passToSend() maps "untouched mask" to "" (the server then
  // keeps the stored password).
  const PASSWORD_MASK = '••••••';
  let dbPass = $state('');
  let passTouched = $state(false);
  let showPassword = $state(false);
  let hostError = $state('');
  let portError = $state('');
  let userError = $state('');
  let passError = $state('');
  // verifyState: 'idle' | 'checking' | 'ok' | 'fail' — the result of the
  // last "Check connection" probe.
  let verifyState = $state('idle');
  let verifyError = $state('');
  // remoteLibraryName: the name the REMOTE database stores (read by the
  // verify probe on success) — the destroy modal's double opt-in in the
  // CouchDB flavour. Empty until a successful check has read it.
  let remoteLibraryName = $state('');
  // formDirty: the form changed after the last successful check — a stale
  // "ok" must not be trusted, so Next re-runs the probe.
  let formDirty = $state(true);

  // --- "Destroy old, start new" (the database-step data-safety flow) ---
  // destroyEngine records which flavour the user chose to open the modal
  // with (the trigger buttons are gated independently: the SQLite one on
  // the running engine + content, the CouchDB one on a live verified
  // connection) — not on the radio, which may point elsewhere.
  let destroyModalOpen = $state(false);
  let destroyEngine = $state('sqlite');

  function openDestroyModal(engine) {
    destroyEngine = engine;
    destroyModalOpen = true;
  }

  // After a completed destroy the wizard re-reads its step state from the
  // (now fresh) database: the pill, the pre-fill, and the demo checkbox all
  // fall back to first-run values. The wizard stays on this step.
  async function handleDestroyModalClose() {
    destroyModalOpen = false;
    try {
      const res = await fetch('/api/config');
      const json = await res.json();
      if (json.success && json.data) {
        libraryName = json.data.library_name || '';
        timezone = json.data.timezone || timezone;
      }
    } catch (e) {
      console.error('Failed to re-fetch config after destroy', e);
    }
    try {
      const res = await fetch('/api/settings');
      const json = await res.json();
      if (json && json.success && json.data && json.data.database) {
        const d = json.data.database;
        dbInfo = {
          type: d.type || 'sqlite',
          path: d.path || '',
          host: d.host || '',
          port: d.port !== null && d.port !== undefined && d.port !== '' ? String(d.port) : '',
          user: d.user || '',
          pass: d.pass || '',
          pass_set: Boolean(d.pass_set),
          charset: d.charset || 'utf-8',
        };
        selectedDb = dbInfo.type === 'couchdb' ? 'couchdb' : 'sqlite';
      }
      applyDbPrefill();
    } catch (e) {
      console.error('Failed to re-fetch settings after destroy', e);
      applyDbPrefill();
    }
    try {
      const res = await fetch('/api/stats');
      const json = await res.json();
      const d = json?.data;
      existingLibrary = !!(d && (d.total_books > 0 || d.total_shelves > 0));
    } catch {
      existingLibrary = false;
    }
    remoteLibraryName = '';
  }

  const steps = [
    'Welcome',
    'Database Selection',
    'Library Details',
    'LED Discovery',
    'Complete',
  ];

  // The D6 host grammar, mirrored client-side: a valid IPv4/IPv6 address
  // (bare or bracketed) or an mDNS-style hostname (dot-separated DNS
  // labels, each 1-63 chars of [a-zA-Z0-9-], no edge hyphens).
  const HOST_LABEL_RE = /^[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$/;
  const IPV4_RE = /^(25[0-4]|2[0-4]\d|1\d\d|[1-9]?\d)(\.(25[0-4]|2[0-4]\d|1\d\d|[1-9]?\d)){3}$/;
  const IPV6_RE =
    /^([0-9a-f]{1,4}:){7}[0-9a-f]{1,4}$|^([0-9a-f]{1,4}:){1,7}:$|^([0-9a-f]{1,4}:){1,6}:[0-9a-f]{1,4}$|^([0-9a-f]{1,4}:){1,5}(:[0-9a-f]{1,4}){1,2}$|^([0-9a-f]{1,4}:){1,4}(:[0-9a-f]{1,4}){1,3}$|^([0-9a-f]{1,4}:){1,3}(:[0-9a-f]{1,4}){1,4}$|^([0-9a-f]{1,4}:){1,2}(:[0-9a-f]{1,4}){1,5}$|^[0-9a-f]{1,4}:((:[0-9a-f]{1,4}){1,6})$|^:((:[0-9a-f]{1,4}){1,7}|:)$/i;

  function isValidIp(value) {
    return IPV4_RE.test(value) || IPV6_RE.test(value);
  }

  function isValidHost(value) {
    const host = value.trim();
    if (host.length === 0 || host.length > 255) return false;
    if (host.startsWith('[') && host.endsWith(']')) {
      return isValidIp(host.slice(1, -1));
    }
    if (isValidIp(host)) return true;
    return host.split('.').every((label) => HOST_LABEL_RE.test(label));
  }

  function isValidPort(value) {
    const port = value.trim();
    if (!/^\d+$/.test(port)) return false;
    const n = Number(port);
    return n >= 1 && n <= 65535;
  }

  function isValidUser(value) {
    const user = value.trim();
    return user.length > 0 && user.length <= 255;
  }

  function isValidPass(value) {
    // Blank is valid: it means "keep the stored password".
    return value.length <= 255;
  }

  // Copy the server's pre-fill into the form (the mask stands in for a
  // stored password the user has not re-entered).
  function applyDbPrefill() {
    dbHost = dbInfo.host;
    dbPort = dbInfo.port !== '' ? String(dbInfo.port) : '';
    dbUser = dbInfo.user;
    dbPass = dbInfo.pass_set ? PASSWORD_MASK : dbInfo.pass;
    passTouched = false;
    showPassword = false;
    hostError = '';
    portError = '';
    userError = '';
    passError = '';
    verifyState = 'idle';
    verifyError = '';
    formDirty = true;
  }

  function passToSend() {
    if (!dbInfo.pass_set) return dbPass;
    if (passTouched) return dbPass;
    return ''; // untouched mask = keep the stored password
  }

  // validateDbForm sets the inline field errors and reports whether the
  // form may proceed (the D6 hard gate for both Check and Next).
  function validateDbForm() {
    let ok = true;
    const host = dbHost.trim();
    if (host.length === 0) {
      hostError = 'Host is required';
      ok = false;
    } else if (!isValidHost(host)) {
      hostError = 'Enter a valid IP address or hostname';
      ok = false;
    }
    if (!isValidPort(dbPort)) {
      portError = 'Enter a port between 1 and 65535';
      ok = false;
    }
    if (!isValidUser(dbUser)) {
      userError = 'Username is required';
      ok = false;
    }
    if (!isValidPass(dbPass)) {
      passError = 'Password is too long (255 characters max)';
      ok = false;
    }
    return ok;
  }

  // runVerify POSTs the current form to the server's connection check (a
  // pure probe — no side effects) and records the outcome. Resolves to
  // whether the connection succeeded.
  async function runVerify() {
    if (!validateDbForm()) return false;
    verifyState = 'checking';
    verifyError = '';
    try {
      const res = await fetch('/api/database/verify', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          host: dbHost.trim(),
          port: dbPort.trim(),
          user: dbUser.trim(),
          pass: passToSend(),
        }),
      });
      const json = await res.json().catch(() => null);
      if (json && json.success && json.data && json.data.ok) {
        verifyState = 'ok';
        verifyError = '';
        formDirty = false;
        // The remote's stored library name (the destroy modal's double
        // opt-in) — best-effort; the server leaves it empty on a failed read.
        remoteLibraryName = json.data.library_name || '';
        return true;
      }
      verifyState = 'fail';
      verifyError = (json && json.data && json.data.error) || (json && json.error) || 'Connection check failed';
      remoteLibraryName = '';
      return false;
    } catch (e) {
      verifyState = 'fail';
      verifyError = e.message || 'Connection check failed';
      return false;
    }
  }

  onMount(async () => {
    try {
      const res = await fetch('/api/config');
      const json = await res.json();
      if (json.success && json.data) {
        libraryName = json.data.library_name || '';
        timezone = json.data.timezone || 'America/Vancouver';
      }
    } catch (e) {
      console.error('Failed to fetch config', e);
    }

    // The database step pre-fills from the live settings (the badge shows
    // the running engine; the form starts from the persisted/env values).
    try {
      const res = await fetch('/api/settings');
      const json = await res.json();
      if (json && json.success && json.data) {
        // The WLED step's Auto-discover checkbox starts from the server's
        // current preference (a re-run shouldn't silently flip it on the
        // finalization POST).
        if (typeof json.data.mdns?.enabled === 'boolean') mdnsEnabled = json.data.mdns.enabled;
      }
      if (json && json.success && json.data && json.data.database) {
        const d = json.data.database;
        dbInfo = {
          type: d.type || 'sqlite',
          path: d.path || '',
          host: d.host || '',
          port: d.port !== null && d.port !== undefined && d.port !== '' ? String(d.port) : '',
          user: d.user || '',
          pass: d.pass || '',
          pass_set: Boolean(d.pass_set),
          charset: d.charset || 'utf-8',
        };
        selectedDb = dbInfo.type === 'couchdb' ? 'couchdb' : 'sqlite';
      }
      applyDbPrefill();
    } catch (e) {
      console.error('Failed to fetch settings', e);
      applyDbPrefill();
    }

    // The "existing library" content probe (third onMount call): mirrors the
    // boot gate — any content means this is a re-run of a live library.
    try {
      const res = await fetch('/api/stats');
      const json = await res.json();
      const d = json?.data;
      existingLibrary = !!(d && (d.total_books > 0 || d.total_shelves > 0));
    } catch (e) {
      console.error('Failed to fetch library stats', e);
    }
  });

  function handlePassFocus() {
    // Focusing the masked field clears the display sentinel so the user
    // types over nothing; the untouched semantics survive via passToSend
    // (an emptied-but-untouched field still means "keep the stored one").
    if (!passTouched && dbPass === PASSWORD_MASK) {
      dbPass = '';
    }
  }

  async function next() {
    if (step === 1) {
      if (selectedDb === 'couchdb') {
        // D2: a failed connection check is a hard block — stay on the step.
        if (verifyState !== 'ok' || formDirty) {
          if (!(await runVerify())) return;
        }
        try {
          const res = await fetch('/api/database/config', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({
              type: 'couchdb',
              host: dbHost.trim(),
              port: dbPort.trim(),
              user: dbUser.trim(),
              pass: passToSend(),
            }),
          });
          if (!res.ok) {
            const json = await res.json().catch(() => null);
            throw new Error((json && json.error) || 'Failed to save the database configuration');
          }
        } catch (e) {
          alert(e.message);
          return;
        }
      } else {
        // SQLite: persist the choice (a row of type "sqlite" is also the
        // switch-back path that nulls any stored credentials).
        try {
          const res = await fetch('/api/database/config', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ type: 'sqlite' }),
          });
          if (!res.ok) throw new Error('Failed to save the database selection');
        } catch (e) {
          alert(e.message);
          return;
        }
      }
    }

    if (step === 2) {
      // Save library details
      try {
        const res = await fetch('/api/setup', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ name: libraryName, timezone })
        });
        if (!res.ok) throw new Error('Failed to save config');
      } catch (e) {
        alert(e.message);
        return;
      }
    }

    step++;
  }

  // Step 4's [Go to Dashboard] finalizes setup: the mDNS preference (set on
  // step 3) and the demo-data choice (set on step 4, where its checkbox now
  // lives). A failed finalization alerts and stays on the step.
  async function finish() {
    try {
      const res = await fetch('/api/setup', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ complete: true, mdns_enabled: mdnsEnabled, add_demo_data: addDemoData })
      });
      if (!res.ok) throw new Error('Failed to finalize setup');
    } catch (e) {
      alert(e.message);
      return;
    }
    onComplete?.();
  }

  function prev() { if (step > 0) step--; }
</script>

<div class="wizard-page {importMode ? 'wizard-page--import' : ''}">
  <div class="wizard-header wizard-header--setup-wizard">
    <h2>Setup Wizard</h2>
    <div class="step-indicator">
      {#each steps as s, i (s)}
        <span class="step {i === step ? 'active' : ''} {i < step ? 'done' : ''}">{i + 1}</span>
        {#if i < steps.length - 1}<span class="connector">&rarr;</span>{/if}
      {/each}
    </div>
  </div>

  <div class="wizard-content wizard-content--setup-wizard {importMode ? 'wizard-content--import' : ''}">
    {#if importMode}
      <FullLibraryBackup onRestoreComplete={handleRestoreComplete} hideDownload />

      <div class="nav-buttons nav-buttons--setup-wizard">
        <button class="btn btn--setup-wizard" onclick={exitImportMode}>Back</button>
      </div>

    {:else if step === 0}
      <div class="welcome-step">
        <h3>Welcome to SimpleLibrary!</h3>
        <p>Your personal librarian software. Let's get you set up in just a few steps.</p>
        <button class="btn btn--setup-wizard btn-primary btn-primary--setup-wizard" onclick={next}>Get Started</button>
        <p class="import-alt-hint">Already running a library? Restore it here instead.</p>
        <button class="btn btn--setup-wizard btn-secondary" onclick={enterImportMode}>Import Existing Library</button>
      </div>

    {:else if step === 1}
      <div class="db-step">
        {#if existingLibrary}
          <span class="wizard-alert-pill">It looks like you've already got an active library on: <strong>{dbInfo.type === 'couchdb' ? 'CouchDB' : 'SQLite'}</strong></span>
        {/if}
        <h3>Choose Your Database</h3>
        <p>Select the database backend for your library.</p>
        <div class="db-options">
          <button class="btn btn--setup-wizard db-option" class:selected={selectedDb === 'sqlite'} onclick={() => { selectedDb = 'sqlite' }}>SQLite</button>
          <button class="btn btn--setup-wizard db-option" class:selected={selectedDb === 'couchdb'} onclick={() => { selectedDb = 'couchdb' }}>CouchDB</button>
          {#if dbInfo.type === 'sqlite' && existingLibrary}
            <button class="btn btn--setup-wizard db-option db-option--destroy" onclick={() => openDestroyModal('sqlite')}>Destroy old, start new</button>
          {/if}
        </div>

        {#if selectedDb === 'sqlite'}
          <div class="form-group form-group--setup-wizard">
            <label for="wizard-db-path">Database file</label>
            <input id="wizard-db-path" type="text" value={dbInfo.path} disabled spellcheck="false" />
            <p class="db-hint">The local SQLite file. Its location is set by the server and cannot be changed here.</p>
          </div>
        {:else}
          <div class="db-form">
            <div class="form-group form-group--setup-wizard">
              <label for="wizard-db-host">Host</label>
              <input id="wizard-db-host" type="text" bind:value={dbHost} class:field-error-input={hostError !== ''} placeholder="192.0.2.20 or couchdb.local" autocomplete="off" spellcheck="false" oninput={() => { hostError = ''; formDirty = true; }} />
              {#if hostError !== ''}
                <p class="field-error">{hostError}</p>
              {/if}
            </div>
            <div class="form-group form-group--setup-wizard">
              <label for="wizard-db-port">Port</label>
              <input id="wizard-db-port" type="text" bind:value={dbPort} class:field-error-input={portError !== ''} placeholder="5984" inputmode="numeric" autocomplete="off" oninput={() => { portError = ''; formDirty = true; }} />
              {#if portError !== ''}
                <p class="field-error">{portError}</p>
              {/if}
            </div>
            <div class="form-group form-group--setup-wizard">
              <label for="wizard-db-user">Username</label>
              <input id="wizard-db-user" type="text" bind:value={dbUser} class:field-error-input={userError !== ''} placeholder="admin" autocomplete="username" oninput={() => { userError = ''; formDirty = true; }} />
              {#if userError !== ''}
                <p class="field-error">{userError}</p>
              {/if}
            </div>
            <div class="form-group form-group--setup-wizard">
              <label for="wizard-db-pass">Password</label>
              <input id="wizard-db-pass" type={showPassword ? 'text' : 'password'} bind:value={dbPass} class:field-error-input={passError !== ''} placeholder={dbInfo.pass_set ? 'leave blank to keep the stored password' : '(Enter password here)'} autocomplete="new-password" onfocus={handlePassFocus} oninput={() => { passTouched = true; passError = ''; formDirty = true; }} />
              {#if passError !== ''}
                <p class="field-error">{passError}</p>
              {/if}
              <label class="checkbox-label checkbox-label--inline">
                <input type="checkbox" bind:checked={showPassword} /> Show password
              </label>
            </div>
          </div>
          <div class="db-verify-row">
            <button class="btn btn--setup-wizard" onclick={() => { runVerify(); }} disabled={verifyState === 'checking'}>
              {verifyState === 'checking' ? 'Checking…' : 'Check connection'}
            </button>
            {#if selectedDb === 'couchdb' && verifyState === 'ok' && !formDirty}
              <button class="btn btn--setup-wizard db-option db-option--destroy" onclick={() => openDestroyModal('couchdb')}>Destroy old, start new</button>
            {/if}
            {#if verifyState === 'ok'}
              <span class="verify-status verify-status--ok" role="status">&#10003; Connected</span>
            {:else if verifyState === 'fail'}
              <div class="db-verify-fail">
                <p class="db-hint">Sorry, please check your server credentials. Here's the exact error:</p>
                <span class="verify-status verify-status--fail" role="status">&#10007; {verifyError}</span>
              </div>
            {/if}
          </div>
          <p class="db-hint">Host and user names: {dbInfo.charset}</p>
          <p class="db-hint db-hint--warn">Switching backends takes effect the next time the server restarts — until then the library keeps running on {dbInfo.type === 'couchdb' ? 'CouchDB' : 'SQLite'}.</p>
        {/if}

        <div class="nav-buttons nav-buttons--setup-wizard">
          <button class="btn btn--setup-wizard" onclick={prev}>Back</button>
          <button class="btn btn--setup-wizard btn-primary btn-primary--setup-wizard" onclick={next}>Next</button>
        </div>
      </div>

    {:else if step === 2}
      <div class="details-step">
        <h3>Library Details</h3>
        <div class="form-group form-group--setup-wizard">
          <label for="wizard-library-name">Library Name</label>
          <input id="wizard-library-name" type="text" bind:value={libraryName} placeholder="My Home Library" />
        </div>
        <div class="form-group form-group--setup-wizard">
          <label for="wizard-timezone">Timezone</label>
          <select id="wizard-timezone" bind:value={timezone}>
            {#if !inTimezonePresets(timezone)}
              <option value={timezone}>{timezone}</option>
            {/if}
            {#each TIMEZONE_PRESETS as group (group.label)}
              <optgroup label={group.label}>
                {#each group.zones as tz (tz)}
                  <option value={tz}>{tz}</option>
                {/each}
              </optgroup>
            {/each}
          </select>
        </div>
        <div class="nav-buttons nav-buttons--setup-wizard">
          <button class="btn btn--setup-wizard" onclick={prev}>Back</button>
          <button class="btn btn--setup-wizard btn-primary btn-primary--setup-wizard" onclick={next}>Next</button>
        </div>
      </div>

    {:else if step === 3}
      <div class="led-step">
        <h3>{existingLibrary ? 'Your WLED controllers' : 'Adopt your first LED controller'}</h3>
        <SetupWLEDStep existing={existingLibrary} bind:mdnsEnabled />
        <p class="wizard-alert-pill">
          You can always manage your controllers later in Settings.
        </p>
        <div class="nav-buttons nav-buttons--setup-wizard">
          <button class="btn btn--setup-wizard" onclick={prev}>Back</button>
          <button class="btn btn--setup-wizard btn-primary btn-primary--setup-wizard" onclick={next}>Next</button>
        </div>
      </div>

    {:else if step === 4}
      <div class="complete-step">
        <div class="complete-icon"><MaskedIcon name="party" size="72px" colorVar="--color-text-heading" /></div>
        <h3>Setup Complete!</h3>
        <p>Your SimpleLibrary instance is ready to use.</p>
        {#if !existingLibrary}
          <label class="checkbox-label">
            <input type="checkbox" bind:checked={addDemoData} /> Add a demo shelf, containers, and books to your Library
          </label>
          <p class="checkbox-hint">
            A "DEMO" shelf with a 2x2 container grid and two sample books, so a fresh
            library isn't empty. You can remove it later from Settings.
          </p>
        {/if}
        <div class="nav-buttons nav-buttons--setup-wizard">
          <button class="btn btn--setup-wizard" onclick={prev}>Back</button>
          <button class="btn btn--setup-wizard btn-primary btn-primary--setup-wizard" onclick={finish}>Go to Dashboard</button>
        </div>
      </div>
    {/if}
  </div>

  {#if destroyModalOpen}
    <LibraryDestroyModal
      engine={destroyEngine}
      libraryName={destroyEngine === 'couchdb' ? (remoteLibraryName || libraryName) : libraryName}
      onClose={handleDestroyModalClose}
    />
  {/if}
</div>

