<script>
  import './SetupWizard.css';
  import { onMount } from 'svelte';
  import FullLibraryBackup from '../components/FullLibraryBackup.svelte';
  import MaskedIcon from '../components/icons/MaskedIcon.svelte';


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
  let selectedDb = $state('sqlite'); // 'sqlite' or 'couchdb'
  let mdnsEnabled = $state(true);
  let addDemoData = $state(false);

  const steps = [
    'Welcome',
    'Database Selection',
    'Library Details',
    'LED Discovery',
    'Complete',
  ];

  onMount(async () => {
    try {
      const res = await fetch('/api/config');
      const json = await res.json();
      if (json.success && json.data) {
        libraryName = json.data.library_name || '';
        timezone = json.data.timezone || 'America/Vancouver';
        if (json.data.setup_complete) {
          // If setup is already complete, we might not want to show the wizard.
          // But for now, let's allow it.
        }
      }
    } catch (e) {
      console.error('Failed to fetch config', e);
    }
  });

  async function next() {
    if (step === 1) {
      // Save database selection
      try {
        const res = await fetch('/api/setup', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ database: selectedDb })
        });
        if (!res.ok) throw new Error('Failed to save database selection');
      } catch (e) {
        alert(e.message);
        return;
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

    if (step === 3) {
      // Finalize setup with mDNS setting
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
    }

    step++;
  }

  function prev() { if (step > 0) step--; }
</script>

<div class="wizard-page {importMode ? 'wizard-page--import' : ''}">
  <div class="wizard-header wizard-header--setup-wizard">
    <h2>Setup Wizard</h2>
    <div class="step-indicator">
      {#each steps as s, i}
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
        <h3>Choose Your Database</h3>
        <p>Select the database backend for your library.</p>
        <div class="db-options">
          <button class="btn btn--setup-wizard btn-secondary db-option" class:selected={selectedDb === 'sqlite'} onclick={() => { selectedDb = 'sqlite' }}>SQLite</button>
          <button class="btn btn--setup-wizard btn-secondary db-option" class:selected={selectedDb === 'couchdb'} onclick={() => { selectedDb = 'couchdb' }}>CouchDB</button>
        </div>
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
          <input id="wizard-timezone" type="text" bind:value={timezone} placeholder="America/Vancouver" />
        </div>
        <div class="nav-buttons nav-buttons--setup-wizard">
          <button class="btn btn--setup-wizard" onclick={prev}>Back</button>
          <button class="btn btn--setup-wizard btn-primary btn-primary--setup-wizard" onclick={next}>Next</button>
        </div>
      </div>

    {:else if step === 3}
      <div class="led-step">
        <h3>LED Controller Discovery</h3>
        <p>Enable automatic discovery of WLED controllers on your network.</p>
        <label class="checkbox-label">
          <input type="checkbox" bind:checked={mdnsEnabled} /> Auto-discover WLED controllers via mDNS
        </label>
        <label class="checkbox-label">
          <input type="checkbox" bind:checked={addDemoData} /> Add a demo shelf, containers, and books to your Library
        </label>
        <p class="checkbox-hint">
          A "DEMO" shelf with a 2x2 container grid and two sample books, so a fresh
          library isn't empty. You can remove it later from Settings.
        </p>
        <div class="nav-buttons nav-buttons--setup-wizard">
          <button class="btn btn--setup-wizard" onclick={prev}>Back</button>
          <button class="btn btn--setup-wizard btn-primary btn-primary--setup-wizard" onclick={next}>Next</button>
        </div>
      </div>

    {:else if step === 4}
      <div class="complete-step">
        <h3><MaskedIcon name="party" size="18px" colorVar="--color-text-heading" /> Setup Complete!</h3>
        <p>Your SimpleLibrary instance is ready to use.</p>
        <button class="btn btn--setup-wizard btn-primary btn-primary--setup-wizard" onclick={() => onComplete?.()}>Go to Dashboard</button>
      </div>
    {/if}
  </div>
</div>


