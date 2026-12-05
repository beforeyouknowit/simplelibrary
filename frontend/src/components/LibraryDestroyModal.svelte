<!-- LibraryDestroyModal — the "Destroy old, start new" data-safety modal,
     shared by the setup wizard and (later) Settings: helper warning, the
     backup-download block (save a copy first), and a typed-name double
     opt-in that gates the solid-red [Confirm, Destroy]. One component, two
     flavours: the sqlite engine runs the one-shot destroy; the couchdb
     engine runs the staged job with the verbose progress bar. -->
<script>
  import './LibraryDestroyModal.css';
  import { trapFocus } from '../lib/focus-trap.js';
  import { destroyAndReset, destroyAndResetStaged, destroyStatus, listBooks } from '../lib/api.js';
  import LibraryBackupDownload from './LibraryBackupDownload.svelte';
  import CouchDBDestroyProgress from './CouchDBDestroyProgress.svelte';

  let { engine = 'sqlite', libraryName = '', onClose = () => {} } = $props();

  let confirmName = $state('');
  let running = $state(false);
  let error = $state('');
  let progress = $state({ active: false, step: 0, stepCount: 0, label: '', error: null });

  // A library with no name can't be "retyped": the double opt-in falls back
  // to a random author from the collection (picked once when the modal
  // opens). The listBooks read is the only author source; it is a full
  // collection read, but this path runs at most once per open of a
  // destructive modal, which is acceptable for v1.
  const UNNAMED_FALLBACK = '(unnamed)';
  let authorToken = $state('');
  let authorPending = $state(false);

  $effect(() => {
    if (libraryName.trim() !== '') return;
    let cancelled = false;
    authorPending = true;
    (async () => {
      let token = UNNAMED_FALLBACK;
      try {
        const res = await listBooks();
        const authors = (res?.data || []).map((b) => (b.authors || '').trim()).filter(Boolean);
        if (authors.length > 0) token = authors[Math.floor(Math.random() * authors.length)];
      } catch {
        /* keep the fallback literal */
      }
      if (!cancelled) {
        authorToken = token;
        authorPending = false;
      }
    })();
    return () => {
      cancelled = true;
    };
  });

  // The token the user must type: the library name when named, otherwise
  // the author pick (or the fallback literal for a bookless library).
  const confirmToken = $derived(libraryName.trim() !== '' ? libraryName.trim() : authorToken);
  // The double opt-in: exact match, trimmed, case-insensitive.
  const nameMatches = $derived(
    confirmToken.length > 0 && confirmName.trim().toLowerCase() === confirmToken.toLowerCase()
  );
  const unnamed = $derived(libraryName.trim() === '');

  let modalEl = $state(null);
  $effect(() => {
    const el = modalEl;
    if (el) return trapFocus(el);
  });

  function cancel() {
    if (running) return;
    onClose();
  }

  // The staged job outlives any single request; poll the status route until
  // it is done. `running` doubles as the stop flag (the modal can't be
  // dismissed mid-run, but an unmount still ends the loop's purpose).
  async function pollStatus() {
    while (running) {
      await new Promise((resolve) => setTimeout(resolve, 700));
      if (!running) break;
      const res = await destroyStatus();
      const d = res?.data || {};
      progress = {
        active: !!d.active,
        step: d.step || 0,
        stepCount: d.step_count || 0,
        label: d.label || '',
        error: d.error || null,
      };
      if (d.done) break;
    }
  }

  async function confirm() {
    if (running || !nameMatches) return;
    running = true;
    error = '';

    if (engine === 'couchdb') {
      const res = await destroyAndResetStaged();
      if (!res?.success) {
        running = false;
        error = res?.error || 'The staged destroy could not be started.';
        return;
      }
      progress = { active: true, step: 0, stepCount: 0, label: 'Starting…', error: null };
      await pollStatus();
      if (progress.error) {
        running = false;
        error = progress.error;
        return;
      }
    } else {
      const res = await destroyAndReset();
      if (!res?.success) {
        running = false;
        error = res?.error || 'The destroy failed.';
        return;
      }
    }

    running = false;
    onClose();
  }
</script>

<div class="destroy-overlay" role="presentation" onclick={cancel}>
  <div
    class="destroy-modal"
    bind:this={modalEl}
    role="dialog"
    aria-modal="true"
    aria-label="Destroy the existing library"
    tabindex="-1"
    onclick={(e) => e.stopPropagation()}
    onkeydown={(e) => { if (e.key === 'Escape') cancel(); }}
  >
    <h3>Destroy old, start new?</h3>

    <p class="destroy-helper">
      This <strong>permanently deletes your existing library</strong> — every book, shelf, container,
      setting, LED controller, and LED mapping — and starts a fresh one. This cannot be undone.
    </p>

    <p class="destroy-helper">If you'd like to keep a copy first, download a backup below.</p>

    <LibraryBackupDownload />

    <label class="destroy-name-label" for="destroy-confirm-name">
      {#if unnamed}
        {#if authorPending}
          Your library has no name — finding an author to confirm with…
        {:else}
          Your library has no name — instead, type the author to confirm:
          <strong class="destroy-name-token">{authorToken}</strong>
        {/if}
      {:else}
        Type your library's name, <strong>{libraryName}</strong>, to confirm:
      {/if}
    </label>
    <input
      id="destroy-confirm-name"
      class="form-input destroy-name-input"
      type="text"
      bind:value={confirmName}
      placeholder={libraryName || authorToken || 'library name'}
      autocomplete="off"
      disabled={running}
    />

    {#if engine === 'couchdb'}
      <CouchDBDestroyProgress
        step={progress.step}
        stepCount={progress.stepCount}
        label={progress.label}
        error={progress.error}
        active={progress.active}
      />
    {/if}

    {#if error}
      <div class="destroy-error" role="alert">{error}</div>
    {/if}

    <div class="destroy-actions">
      <button class="btn btn-secondary" onclick={cancel} disabled={running}>
        {running ? 'Working…' : 'Cancel'}
      </button>
      <button class="btn btn-danger" onclick={confirm} disabled={!nameMatches || running}>
        {running ? 'Destroying…' : 'Confirm, Destroy'}
      </button>
    </div>
  </div>
</div>
