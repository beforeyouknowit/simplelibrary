<!-- IgnoreDecisionModal — the decision a cell must make before it can be
     turned off while books still rest in it: move them to another container,
     or defer them to the Inbox. Whichever path succeeds applies the ignore,
     so the books are always dealt with before the cell ghosts. -->
<script>
  import './IgnoreDecisionModal.css';
  import { moveBooks, unshelveBooks, configureContainer } from '../lib/api.js';
  import { trapFocus } from '../lib/focus-trap.js';

  let {
    container = null, // the container about to be ignored
    residents = [], // the present books resting in it (checked in, not missing)
    destinations = [], // [{ uuid, label }] — the other, non-ignored containers
    onResolved = () => {}, // a path succeeded + the ignore applied → parent refreshes
    onCancelled = () => {}, // the user bailed → parent reverts the toggle
  } = $props();

  // 'choose' = the two paths + cancel; 'move' = the destination pick;
  // 'result' = the move summary (fit failures) with the reduced resident set.
  let phase = $state('choose');
  let destination = $state('');
  let busy = $state(false);
  let error = $state('');
  let moveResult = $state(null); // { moved, fit_failures, skipped_missing }

  const label = $derived(container?.display_label || container?.container_uuid || 'this cell');
  const fitFailed = $derived(moveResult?.fit_failures || []);
  const remaining = $derived.by(() => {
    if (!moveResult) return residents;
    const moved = new Set(moveResult.moved);
    return residents.filter((b) => !moved.has(b.book_uuid));
  });
  // The books the defer path will send (the full list in 'choose'; whatever
  // the move left behind in 'result').
  const deferSet = $derived(phase === 'result' ? remaining : residents);

  let modalEl = $state(null);
  $effect(() => {
    const el = modalEl;
    if (el) return trapFocus(el);
  });

  function cancel() {
    if (busy) return;
    onCancelled();
  }

  // The ignore itself: the books are already dealt with, so this is a clean
  // write. A failure keeps the modal open (the user can retry or bail); a
  // success resolves the whole decision.
  async function applyIgnore() {
    const res = await configureContainer({
      container_uuid: container.container_uuid,
      ignored: true,
    });
    if (!res?.success && res?.status !== 200) {
      error = res?.error || `Turning the cell off failed (HTTP ${res?.status}).`;
      busy = false;
      return;
    }
    onResolved();
  }

  async function runMove() {
    if (busy || !destination) return;
    busy = true;
    error = '';
    const res = await moveBooks(destination, residents.map((b) => b.book_uuid));
    if (!res?.success) {
      busy = false;
      error = res?.error || `The move failed (HTTP ${res?.status}).`;
      return;
    }
    moveResult = {
      moved: res.data?.moved || [],
      fit_failures: res.data?.fit_failures || [],
      skipped_missing: res.data?.skipped_missing || [],
    };
    if (fitFailed.length === 0) {
      await applyIgnore();
    } else {
      // Some books did not fit: stay open with the reduced resident set.
      phase = 'result';
      busy = false;
    }
  }

  async function runDefer() {
    if (busy || deferSet.length === 0) return;
    busy = true;
    error = '';
    const res = await unshelveBooks(deferSet.map((b) => b.book_uuid));
    if (!res?.success) {
      busy = false;
      error = res?.error || `Sending them to the Inbox failed (HTTP ${res?.status}).`;
      return;
    }
    await applyIgnore();
  }
</script>

<div class="decision-overlay" role="presentation" onclick={cancel}>
  <div
    class="decision-modal"
    bind:this={modalEl}
    role="dialog"
    aria-modal="true"
    aria-label={`Turn off ${label}`}
    tabindex="-1"
    onclick={(e) => e.stopPropagation()}
    onkeydown={(e) => { if (e.key === 'Escape') cancel(); }}
  >
    <h3>Turn off {label}?</h3>

    {#if phase === 'result'}
      <p>
        {moveResult.moved.length} book{moveResult.moved.length === 1 ? '' : 's'} moved
        {#if moveResult.skipped_missing.length > 0}
          · {moveResult.skipped_missing.length} were missing (already in the Inbox)
        {/if}
        · {fitFailed.length} did not fit.
      </p>
      {#if fitFailed.length > 0}
        <ul class="decision-failures">
          {#each fitFailed as f (f.book_uuid)}
            <li>{f.title || f.book_uuid} — {f.suggestion?.reasons?.[0] || 'does not fit the destination'}</li>
          {/each}
        </ul>
      {/if}
      <p>
        {remaining.length} book{remaining.length === 1 ? '' : 's'} still rest{remaining.length === 1 ? 's' : ''} here.
      </p>
    {:else}
      <p>
        {residents.length} book{residents.length === 1 ? '' : 's'} still rest{residents.length === 1 ? 's' : ''} here.
        Choose what happens to {residents.length === 1 ? 'it' : 'them'}:
      </p>
      {#if residents.length > 0}
        <ul class="decision-residents">
          {#each residents as b (b.book_uuid)}
            <li>{b.title || 'Untitled'}</li>
          {/each}
        </ul>
      {/if}
    {/if}

    {#if phase === 'choose'}
      <div class="decision-actions">
        <button class="btn btn-secondary" onclick={() => (phase = 'move')} disabled={busy || destinations.length === 0}>
          Move them to…
        </button>
        <button class="btn btn-primary" onclick={runDefer} disabled={busy || deferSet.length === 0}>
          {busy ? 'Working…' : 'Defer to Inbox'}
        </button>
        <button class="btn btn-secondary" onclick={cancel} disabled={busy}>Cancel</button>
      </div>
      {#if destinations.length === 0}
        <p>No other (non-ignored) container is available to move them to.</p>
      {/if}
    {:else if phase === 'move'}
      <label for="decision-destination">
        Move {residents.length} book{residents.length === 1 ? '' : 's'} to
        <select id="decision-destination" bind:value={destination}>
          <option value="" disabled>Select a destination…</option>
          {#each destinations as d (d.uuid)}
            <option value={d.uuid}>{d.label}</option>
          {/each}
        </select>
      </label>
      <div class="decision-actions">
        <button class="btn btn-secondary" onclick={cancel} disabled={busy}>Cancel</button>
        <button class="btn btn-secondary" onclick={() => (phase = 'choose')} disabled={busy}>Back</button>
        <button class="btn btn-primary" onclick={runMove} disabled={busy || !destination}>
          {busy ? 'Moving…' : 'Move & turn off'}
        </button>
      </div>
    {:else}
      <div class="decision-actions">
        <button class="btn btn-primary" onclick={runDefer} disabled={busy || remaining.length === 0}>
          {busy ? 'Working…' : `Defer the remaining ${remaining.length} to Inbox`}
        </button>
        <button class="btn btn-secondary" onclick={cancel} disabled={busy}>Cancel</button>
      </div>
    {/if}

    {#if error}
      <p class="form-error">{error}</p>
    {/if}
  </div>
</div>

<style>
  /* Kept scoped: bare element/attribute selectors must stay component-scoped. */
  button[disabled] {
    opacity: 0.45;
    cursor: not-allowed;
  }
</style>
