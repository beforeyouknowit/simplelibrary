<!-- BatchContainerModal — the two batch actions a container multi-selection
     unlocks: [Batch ignore] (turn the selected cells off, dealing with
     their residents FIRST) or [Send to Inbox] (the residents lose their
     location; the cells stay on). Whichever path succeeds resolves, so the
     books are always dealt with before any cell ghosts. -->
<script>
  import './BatchContainerModal.css';
  import { moveBooks, unshelveBooks, configureContainer } from '../lib/api.js';
  import { trapFocus } from '../lib/focus-trap.js';

  let {
    mode = 'ignore', // 'ignore' (turn the cells off) | 'move' (move the residents; cells stay on) | 'inbox' (unshelve the residents)
    containers = [], // the selected containers (the canvas' multi-selection)
    residents = [], // the present books resting in any of them (checked in, not missing)
    destinations = [], // [{ uuid, label }] — every other, non-ignored container
    onResolved = () => {}, // a path succeeded → the parent closes + refreshes
    onCancelled = () => {}, // the user bailed → the parent just closes
  } = $props();

  // Only the still-on cells get turned off; an already-ignored (ghost)
  // member of the selection is a no-op target.
  const targetCells = $derived(containers.filter((c) => !c.ignored));
  const offCount = $derived(targetCells.length);
  // 'choose' = the paths + cancel; 'move' = the destination pick;
  // 'result' = the move summary (fit failures) with the reduced set.
  let phase = $state('choose');
  let destination = $state('');
  let busy = $state(false);
  let error = $state('');
  let moveResult = $state(null); // { moved, fit_failures, skipped_missing }

  const fitFailed = $derived(moveResult?.fit_failures || []);
  // The books the move left behind (still resting in a selected cell).
  const remaining = $derived.by(() => {
    if (!moveResult) return residents;
    const moved = new Set(moveResult.moved);
    return residents.filter((b) => !moved.has(b.book_uuid));
  });

  // The still-on cells that hold NO resident once the `dealt` books (uuids)
  // are gone — the ones the batch ignore applies to.
  function cellsToIgnore(dealt) {
    const gone = new Set(dealt);
    return targetCells.filter(
      (c) => !residents.some((b) => b.last_location === c.container_uuid && !gone.has(b.book_uuid))
    );
  }

  let modalEl = $state(null);
  $effect(() => {
    const el = modalEl;
    if (el) return trapFocus(el);
  });

  function cancel() {
    if (busy) return;
    onCancelled();
  }

  // One partial-write call per target cell (omitted fields stay unchanged).
  // A failure stops the loop and keeps the modal open with the error — the
  // ignores already applied are a harmless subset, and the user can retry
  // or bail; a full success resolves the whole action.
  async function applyIgnores(dealt) {
    for (const c of cellsToIgnore(dealt)) {
      const res = await configureContainer({
        container_uuid: c.container_uuid,
        ignored: true,
      });
      if (!res?.success && res?.status !== 200) {
        error = res?.error || `Turning a cell off failed (HTTP ${res?.status}).`;
        busy = false;
        return;
      }
    }
    busy = false;
    onResolved();
  }

  // --- inbox mode: the residents lose their location; the cells stay on. ---
  async function runInbox() {
    if (busy || residents.length === 0) return;
    busy = true;
    error = '';
    const res = await unshelveBooks(residents.map((b) => b.book_uuid));
    if (!res?.success) {
      busy = false;
      error = res?.error || `Sending them to the Inbox failed (HTTP ${res?.status}).`;
      return;
    }
    busy = false;
    onResolved();
  }

  // --- ignore mode, empty cells: a clean batch write. ---
  async function runTurnOff() {
    if (busy || targetCells.length === 0) return;
    busy = true;
    error = '';
    await applyIgnores([]);
  }

  // --- ignore mode, occupied cells ---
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
      await applyIgnores(moveResult.moved);
    } else {
      // Some books did not fit: stay open with the reduced resident set.
      phase = 'result';
      busy = false;
    }
  }

  async function runDeferAll() {
    if (busy || residents.length === 0) return;
    busy = true;
    error = '';
    const res = await unshelveBooks(residents.map((b) => b.book_uuid));
    if (!res?.success) {
      busy = false;
      error = res?.error || `Sending them to the Inbox failed (HTTP ${res?.status}).`;
      return;
    }
    await applyIgnores(residents.map((b) => b.book_uuid));
  }

  async function runDeferRemaining() {
    if (busy || remaining.length === 0) return;
    busy = true;
    error = '';
    const res = await unshelveBooks(remaining.map((b) => b.book_uuid));
    if (!res?.success) {
      busy = false;
      error = res?.error || `Sending them to the Inbox failed (HTTP ${res?.status}).`;
      return;
    }
    await applyIgnores([...moveResult.moved, ...remaining.map((b) => b.book_uuid)]);
  }

  // --- move mode: a plain batch move — the cells stay on, no ignores. ---
  async function runMoveOnly() {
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
      busy = false;
      onResolved();
    } else {
      // The books that did not fit stay where they are; the summary says so.
      phase = 'result';
      busy = false;
    }
  }

  function acknowledgeMoveResult() {
    onResolved();
  }
</script>

<div class="batch-overlay" role="presentation" onclick={cancel}>
  <div
    class="batch-modal"
    bind:this={modalEl}
    role="dialog"
    aria-modal="true"
    aria-label={
      mode === 'ignore' ? `Turn off ${offCount} cells` : mode === 'move' ? 'Move books' : 'Send to the Inbox'
    }
    tabindex="-1"
    onclick={(e) => e.stopPropagation()}
    onkeydown={(e) => { if (e.key === 'Escape') cancel(); }}
  >
    {#if mode === 'inbox'}
      <h3>Send {residents.length} book{residents.length === 1 ? '' : 's'} to the Inbox?</h3>
      <p>
        They rest in {containers.length} selected container{containers.length === 1 ? '' : 's'}, which
        stay on; the books will lose their location and appear in the Inbox awaiting placement.
      </p>
      {#if residents.length > 0}
        <ul class="batch-residents">
          {#each residents as b (b.book_uuid)}
            <li>{b.title || 'Untitled'}</li>
          {/each}
        </ul>
      {/if}
      <div class="batch-actions">
        <button class="btn btn-primary" onclick={runInbox} disabled={busy || residents.length === 0}>
          {busy ? 'Working…' : `Send ${residents.length} to Inbox`}
        </button>
        <button class="btn btn-secondary" onclick={cancel} disabled={busy}>Cancel</button>
      </div>
    {:else if mode === 'move'}
      <h3>Move {residents.length} book{residents.length === 1 ? '' : 's'}?</h3>
      {#if phase === 'result'}
        <p>
          {moveResult.moved.length} book{moveResult.moved.length === 1 ? '' : 's'} moved
          {#if moveResult.skipped_missing.length > 0}
            · {moveResult.skipped_missing.length} were missing (already in the Inbox)
          {/if}
          · {fitFailed.length} did not fit — those stay where they are.
        </p>
        {#if fitFailed.length > 0}
          <ul class="batch-failures">
            {#each fitFailed as f (f.book_uuid)}
              <li>{f.title || f.book_uuid} — {f.suggestion?.reasons?.[0] || 'does not fit the destination'}</li>
            {/each}
          </ul>
        {/if}
        <div class="batch-actions">
          <button class="btn btn-primary" onclick={acknowledgeMoveResult}>OK</button>
          <button class="btn btn-secondary" onclick={cancel} disabled={busy}>Cancel</button>
        </div>
      {:else}
        <p>
          They rest in {containers.length} selected container{containers.length === 1 ? '' : 's'}, which
          stay on; choose where to move them:
        </p>
        {#if residents.length > 0}
          <ul class="batch-residents">
            {#each residents as b (b.book_uuid)}
              <li>{b.title || 'Untitled'}</li>
            {/each}
          </ul>
        {/if}
        {#if destinations.length > 0}
          <label for="batch-destination">
            Move to
            <select id="batch-destination" bind:value={destination}>
              <option value="" disabled>Select a destination…</option>
              {#each destinations as d (d.uuid)}
                <option value={d.uuid}>{d.label}</option>
              {/each}
            </select>
          </label>
        {:else}
          <p>No other (non-ignored) container is available to move them to.</p>
        {/if}
        <div class="batch-actions">
          <button class="btn btn-secondary" onclick={cancel} disabled={busy}>Cancel</button>
          <button class="btn btn-primary" onclick={runMoveOnly} disabled={busy || !destination}>
            {busy ? 'Moving…' : `Move ${residents.length} book${residents.length === 1 ? '' : 's'}`}
          </button>
        </div>
      {/if}
    {:else if phase === 'result'}
      <h3>Turn off {offCount} cell{offCount === 1 ? '' : 's'}?</h3>
      <p>
        {moveResult.moved.length} book{moveResult.moved.length === 1 ? '' : 's'} moved
        {#if moveResult.skipped_missing.length > 0}
          · {moveResult.skipped_missing.length} were missing (already in the Inbox)
        {/if}
        · {fitFailed.length} did not fit.
      </p>
      {#if fitFailed.length > 0}
        <ul class="batch-failures">
          {#each fitFailed as f (f.book_uuid)}
            <li>{f.title || f.book_uuid} — {f.suggestion?.reasons?.[0] || 'does not fit the destination'}</li>
          {/each}
        </ul>
      {/if}
      <p>
        {remaining.length} book{remaining.length === 1 ? '' : 's'} still rest in the selected
        cells — those cells will not be turned off until the books are dealt with.
      </p>
      <div class="batch-actions">
        <button class="btn btn-primary" onclick={runDeferRemaining} disabled={busy || remaining.length === 0}>
          {busy ? 'Working…' : `Defer the remaining ${remaining.length} to Inbox`}
        </button>
        <button class="btn btn-secondary" onclick={cancel} disabled={busy}>Cancel</button>
      </div>
    {:else}
      <h3>Turn off {offCount} cell{offCount === 1 ? '' : 's'}?</h3>
      {#if residents.length > 0}
        <p>
          {residents.length} book{residents.length === 1 ? '' : 's'} rest in the selected
          container{containers.length === 1 ? '' : 's'}. Choose what happens to
          {residents.length === 1 ? 'it' : 'them'}:
        </p>
        <ul class="batch-residents">
          {#each residents as b (b.book_uuid)}
            <li>{b.title || 'Untitled'}</li>
          {/each}
        </ul>
      {:else}
        <p>No books rest in them, so they can be turned off (reserved as whitespace).</p>
      {/if}
      {#if phase === 'choose'}
        <div class="batch-actions">
          <button
            class="btn btn-secondary"
            onclick={() => (phase = 'move')}
            disabled={busy || residents.length === 0 || destinations.length === 0}
          >
            Move all to…
          </button>
          {#if residents.length > 0}
            <button class="btn btn-primary" onclick={runDeferAll} disabled={busy}>
              {busy ? 'Working…' : 'Defer all to Inbox'}
            </button>
          {:else}
            <button class="btn btn-primary" onclick={runTurnOff} disabled={busy || offCount === 0}>
              {busy ? 'Working…' : `Turn off ${offCount} cell${offCount === 1 ? '' : 's'}`}
            </button>
          {/if}
          <button class="btn btn-secondary" onclick={cancel} disabled={busy}>Cancel</button>
        </div>
        {#if residents.length > 0 && destinations.length === 0}
          <p>No other (non-ignored) container is available to move them to.</p>
        {/if}
      {:else}
        <label for="batch-destination">
          Move {residents.length} book{residents.length === 1 ? '' : 's'} to
          <select id="batch-destination" bind:value={destination}>
            <option value="" disabled>Select a destination…</option>
            {#each destinations as d (d.uuid)}
              <option value={d.uuid}>{d.label}</option>
            {/each}
          </select>
        </label>
        <div class="batch-actions">
          <button class="btn btn-secondary" onclick={cancel} disabled={busy}>Cancel</button>
          <button class="btn btn-secondary" onclick={() => (phase = 'choose')} disabled={busy}>Back</button>
          <button class="btn btn-primary" onclick={runMove} disabled={busy || !destination}>
            {busy ? 'Moving…' : 'Move all & turn off'}
          </button>
        </div>
      {/if}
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
