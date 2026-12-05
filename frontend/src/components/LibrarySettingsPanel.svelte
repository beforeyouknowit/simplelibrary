<script>
  import './LibrarySettingsPanel.css';
  import { updateLibrarySettings, addDemoData, removeDemoData } from '../lib/api.js';
  import MaskedIcon from './icons/MaskedIcon.svelte';

  let { libraryName = '', timezone = 'UTC', sortBy = 'none', fitClearanceThresholdPct = 10, overflowRemovalMode = 'positional', checkInAutoNavigate = false, spineDisplay = 'selected' } = $props();

  const timezones = [
    'UTC',
    'America/New_York', 'America/Chicago', 'America/Denver', 'America/Los_Angeles',
    'America/Vancouver', 'America/Toronto', 'America/Montreal',
    'Europe/London', 'Europe/Paris', 'Europe/Berlin', 'Europe/Madrid',
    'Asia/Tokyo', 'Asia/Shanghai', 'Asia/Kolkata', 'Asia/Seoul',
    'Australia/Sydney', 'Pacific/Auckland',
  ];

  // Display annotations for zones whose locally-used name differs from what
  // the IANA name implies. British Columbia left daylight saving in 2026 and
  // is now permanently UTC−07:00, which residents call PCT (the IANA
  // abbreviation for the zone is not used locally). Only the option *label*
  // is annotated — the option *value* stays the IANA name, which is the data
  // contract the backend stores.
  const tzAbbr = {
    'America/Vancouver': 'PCT',
  };
  const tzLabel = (tz) => (tzAbbr[tz] ? `${tz} (${tzAbbr[tz]})` : tz);

  const sortOptions = [
    { value: 'none', label: 'None (as added)' },
    { value: 'author', label: 'By Author' },
    { value: 'title', label: 'By Title' },
  ];

  // How books are removed when a container is shrunk below the space its
  // residents need (the shrink-overflow warning's removal order).
  const overflowModeOptions = [
    { value: 'positional', label: 'From the resized edge (positional)' },
    { value: 'present-first', label: 'Not-present books first, then from the edge' },
  ];

  // How much book-spine detail the Shelves canvas renders (Display).
  const spineDisplayOptions = [
    { value: 'all', label: 'Show all book spines on the Shelves page (simplified, even zoomed out)' },
    { value: 'selected', label: 'Show book spines only when a shelf is selected' },
    { value: 'none', label: "Don't show book spines on the Shelves page" },
  ];

  let savingLibrary = $state(false);
  let librarySaved = $state(false);

  // Demo data: [Add demo data] / [Remove demo data].
  let demoBusy = $state(false);
  let demoNotice = $state(null); // { text, kind: 'success' | 'info' | 'error' }
  let demoNoticeTimer = null;

  function setDemoNotice(text, kind) {
    demoNotice = { text, kind };
    if (demoNoticeTimer) clearTimeout(demoNoticeTimer);
    demoNoticeTimer = setTimeout(() => { demoNotice = null; }, 8000);
  }

  async function handleAddDemo() {
    demoBusy = true;
    try {
      const res = await addDemoData();
      if (!res.success) {
        setDemoNotice(res.error || 'Sorry, the demo data failed to add.', 'error');
      } else if (res.data.status === 'already') {
        setDemoNotice('Already added — the demo shelf, containers, and books are all present.', 'info');
      } else {
        setDemoNotice('Demo data added: ' + res.data.created.join(', ') + '.', 'success');
      }
    } catch (err) {
      console.error('Sorry, failed to add demo data:', err);
      setDemoNotice('Sorry, demo data failed to add. Is the server running?', 'error');
    } finally {
      demoBusy = false;
    }
  }

  async function handleRemoveDemo() {
    demoBusy = true;
    try {
      const res = await removeDemoData();
      if (!res.success) {
        setDemoNotice(res.error || 'Sorry, demo data failed to remove.', 'error');
      } else if (res.data.status === 'nothing') {
        setDemoNotice('Nothing to remove — no demo data found.', 'info');
      } else {
        setDemoNotice('Demo data removed: ' + res.data.removed.join(', ') + '.', 'success');
      }
    } catch (err) {
      console.error('Sorry, failed to remove Demo data:', err);
      setDemoNotice('Sorry, Demo data failed to remove. Is the server running?', 'error');
    } finally {
      demoBusy = false;
    }
  }

  async function handleSave() {
    savingLibrary = true;
    librarySaved = false;

    try {
      const ctrl = new AbortController();
      const timer = setTimeout(() => ctrl.abort(), 10000);

      try {
        const result = await updateLibrarySettings({
          name: libraryName,
          timezone: timezone,
          sort_by: sortBy,
          fit_clearance_threshold_pct: Number(fitClearanceThresholdPct) || 0,
          overflow_removal_mode: overflowRemovalMode,
          checkin_auto_navigate: !!checkInAutoNavigate,
          spine_display: spineDisplay,
        }, ctrl.signal);

        if (result.success) {
          librarySaved = true;
          setTimeout(() => { librarySaved = false; }, 3000);
        }
      } finally {
        clearTimeout(timer);
      }
    } catch (err) {
      console.error('Settings: failed to save library settings', err);
      if (err.name === 'AbortError') {
        alert('Sorry, your Save timed out. Please try again.');
      }
    } finally {
      savingLibrary = false;
    }
  }
</script>

<section class="settings-section settings-section--library-settings-panel">
  <div class="section-header">
    <h3 class="icon-heading"><MaskedIcon name="book-library" size="48px" colorVar="--color-text-heading" /> Library</h3>
    <span class="section-description">Basic information about your library</span>
  </div>

  <div class="form-group form-group--library-settings-panel">
    <label for="library-name">Library Name</label>
    <input id="library-name" type="text" bind:value={libraryName} placeholder="My Home Library" />
  </div>

  <div class="form-group form-group--library-settings-panel">
    <label for="timezone">Timezone</label>
    <select id="timezone" bind:value={timezone}>
      {#each timezones as tz (tz)}
        <option value={tz}>{tzLabel(tz)}</option>
      {/each}
    </select>
  </div>

  <div class="form-group form-group--library-settings-panel">
    <label for="sort-by">Default Sort Order</label>
    <select id="sort-by" bind:value={sortBy}>
      {#each sortOptions as opt (opt.value)}
        <option value={opt.value}>{opt.label}</option>
      {/each}
    </select>
  </div>

  <div class="form-group form-group--library-settings-panel">
    <label for="fit-threshold">Tight-Fit Clearance Threshold (%)</label>
    <input id="fit-threshold" type="number" min="0" max="100" step="1" bind:value={fitClearanceThresholdPct} />
    <p class="form-hint">
      When a book fits a container but leaves less than this percentage of a dimension's
      clearance, it is flagged "tight" so a second, safer location is offered. 0 = never flag tight fits.
    </p>
  </div>

  <div class="form-group form-group--library-settings-panel">
    <label for="overflow-mode">Shrink Overflow: Removal Order</label>
    <select id="overflow-mode" bind:value={overflowRemovalMode}>
      {#each overflowModeOptions as opt (opt.value)}
        <option value={opt.value}>{opt.label}</option>
      {/each}
    </select>
    <p class="form-hint">
      When a container is resized (or reset) so small that its books no longer fit, this
      controls which books are listed in the overflow warning: positionally from the
      resized edge, or not-present (missing / checked-out) books first.
    </p>
  </div>

  <div class="form-group form-group--library-settings-panel">
    <label class="checkbox-toggle" for="checkin-auto-navigate">
      <input id="checkin-auto-navigate" type="checkbox" bind:checked={checkInAutoNavigate} />
      <span>After "Return to Inbox" empties the Check In queue, go to the Inbox automatically</span>
    </label>
    <p class="form-hint">
      Display preference. When off, the Check In page stays put and shows a
      summary plus a "View in Inbox →" link.
    </p>
  </div>

  <div class="form-group form-group--library-settings-panel">
    <label for="spine-display">Book Spines on the Shelves Page</label>
    <select id="spine-display" bind:value={spineDisplay}>
      {#each spineDisplayOptions as opt (opt.value)}
        <option value={opt.value}>{opt.label}</option>
      {/each}
    </select>
    <p class="form-hint">
      Display preference for the all-shelves canvas. "All" draws simplified
      spines (no text) even in the aggregate view; "selected" (the default)
      shows spines only once a shelf is zoomed in; "none" never draws them.
    </p>
  </div>

  <div class="form-actions form-actions--library-settings-panel">
    <button class="btn btn-primary btn-primary--library-settings-panel" onclick={handleSave} disabled={savingLibrary}>
      {#if savingLibrary}Saving...{:else}Save Library Settings{/if}
    </button>
    {#if librarySaved}<span class="save-confirmation"><MaskedIcon name="check" size="1em" /> Saved!</span>{/if}
    <button class="btn btn-secondary" onclick={handleAddDemo} disabled={demoBusy}>Add demo data</button>
    <button class="btn btn-secondary" onclick={handleRemoveDemo} disabled={demoBusy}>Remove demo data</button>
  </div>

  {#if demoNotice}
    <p class="demo-notification demo-notification-{demoNotice.kind}">{demoNotice.text}</p>
  {/if}
</section>

