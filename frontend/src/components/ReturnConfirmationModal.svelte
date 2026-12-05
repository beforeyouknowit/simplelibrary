<script>
  import './ReturnConfirmationModal.css';
  import MaskedIcon from './icons/MaskedIcon.svelte';
  import { onDestroy } from 'svelte';
  import { resolveMissing, startHeldHighlights, releaseHeldHighlights } from '../lib/api.js';
  import { returnConfirmOpen } from '../lib/stores.js';

  // "It's back" flow for a missing book (from the Inbox table's Missing
  // column): scan the book's barcode to confirm it's the right copy, then
  // either return it to its previous location or clear the location and
  // decide later (the book then shows "Store This Book" in the Inbox).
  let { book = null, open = $bindable(false), onResolved = () => {} } = $props();

  let phase = $state('scan'); // 'scan' → 'confirm'
  let mismatch = $state(false);
  let working = $state(false);
  let error = $state('');
  // True only when the flow reached a terminal resolution (return / decide
  // later). Cancel leaves it false: the light persists (backstop-bounded)
  // so the user can go look at the return destination on the Shelves canvas.
  let flowEnded = $state(false);

  // Held "highlight available" lights: once the scan is confirmed,
  // the home container's strip pulses so the user can see where the book
  // goes. Released on a terminal resolution (return / decide-later). Cancel
  // and navigation unmounts keep the light on purpose (backstop-bounded):
  // the user may close and go look at the destination on the Shelves canvas,
  // which re-seeds the glow from the registry on mount.

  function armReturnLight() {
    if (!book?.last_location) return;
    // No client-side auto-release: the light persists until a terminal
    // resolution (return / decide-later) or the server's bounded backstop —
    // the user may close the modal and go look at the destination on the
    // Shelves canvas, which re-seeds the glow from the registry on mount.
    startHeldHighlights([book.last_location], 'return')
      .catch((err) => console.error('[ReturnConfirmation] failed to light the return destination:', err));
  }

  function releaseReturnLight() {
    if (book?.last_location) releaseHeldHighlights([book.last_location]).catch(() => {});
  }

  // Reset whenever the modal opens for a (possibly different) book.
  $effect(() => {
    if (open && book) {
      phase = 'scan';
      mismatch = false;
      error = '';
      flowEnded = false;
    }
  });

  function onScan(e) {
    if (!open || phase !== 'scan' || !book) return;
    // While we're open in the scan phase this modal owns the scan — stop it
    // so the app-level scan prompt (App.svelte) doesn't fire alongside it.
    e.stopImmediatePropagation();
    const scanned = typeof e.detail === 'string' ? e.detail.trim() : '';
    if (!scanned) return;
    if (book.isbn13 && scanned.toLowerCase() === book.isbn13.toLowerCase()) {
      mismatch = false;
      phase = 'confirm';
      // The scan is confirmed — light the home container (it pulses until
      // the flow resolves or the modal closes).
      armReturnLight();
    } else {
      mismatch = true;
    }
  }

  // App-wide barcode scans (lib/barcode-scanner.js) — listen only while
  // the modal is open and in the scan phase. The store is the robust "I own
  // this scan" signal for App.svelte (the modal mounts after the app booted,
  // so its window listener registers AFTER the app-level router and
  // stopImmediatePropagation cannot reach it); the propagation stop in
  // onScan remains as belt-and-braces for listeners registered after us.
  $effect(() => {
    if (open && phase === 'scan') {
      returnConfirmOpen.set(true);
      window.addEventListener('barcode-scanned', onScan);
      return () => {
        window.removeEventListener('barcode-scanned', onScan);
        returnConfirmOpen.set(false);
      };
    }
    returnConfirmOpen.set(false);
  });

  async function handleReturn() {
    if (!book) return;
    working = true;
    error = '';
    const res = await resolveMissing(book.book_uuid, 'return');
    working = false;
    if (res.success) {
      flowEnded = true;
      releaseReturnLight(); // the book is home again — stop the pulse
      onResolved();
      open = false;
    } else {
      error = res.error || 'Sorry, the return failed to confirm.';
    }
  }

  async function handleDecideLater() {
    if (!book) return;
    working = true;
    error = '';
    const res = await resolveMissing(book.book_uuid, 'decide-later');
    working = false;
    if (res.success) {
      flowEnded = true;
      releaseReturnLight(); // the book isn't going home — stop the pulse
      onResolved();
      open = false;
    } else {
      error = res.error || 'Sorry, the book failed to update.';
    }
  }

  function handleCancel() {
    if (working) return;
    // Deliberately no release: the user may close and go look at the return
    // destination on the Shelves canvas — the light persists until the
    // server's bounded backstop.
    open = false;
  }

  // Unmount: release only when the flow ended terminally (return /
  // decide-later — each path already released synchronously, so this is the
  // idempotent backstop for keep-mounted host paths). Cancel and navigation
  // unmounts (open=false/true without a terminal resolution) keep the light
  // on purpose — the Shelves canvas re-seeds the glow from the registry on
  // mount, and the server backstop bounds it if the client never returns.
  onDestroy(() => {
    if (!flowEnded) return;
    releaseReturnLight();
  });
</script>

{#if open && book}
  <div class="rcm-overlay return-confirmation-modal" role="presentation" onclick={handleCancel}>
    <div class="rcm-dialog" role="dialog" aria-modal="true" aria-label="Confirm the book is back" tabindex="-1" onclick={(e) => e.stopPropagation()} onkeydown={(e) => { if (e.key === 'Escape') handleCancel(); }}>
      <div class="rcm-header">
        <h3>
          It's Back?
          <button class="rcm-close" aria-label="Close" onclick={handleCancel} disabled={working}><MaskedIcon name="close" size="1em" /></button>
        </h3>
        <p class="rcm-book">
          {#if book.cover_url}
            <img src={book.cover_url} alt="" class="rcm-cover" />
          {/if}
          <span class="rcm-title">{book.title || 'Unknown title'}</span>
        </p>
      </div>

      {#if phase === 'scan'}
        <div class="rcm-scan">
          <div class="rcm-scanner-icon"><MaskedIcon name="book-library" size="48px" colorVar="--color-text-heading" /></div>
          <p class="rcm-scan-label">Scan this book's barcode to confirm it's back</p>
          <p class="rcm-scan-hint">
            Scan the spine barcode of <strong>{book.title || 'the book'}</strong> with your USB scanner.
          </p>
          {#if mismatch}
            <p class="rcm-mismatch" role="alert">
              ⚠ That barcode doesn't match — please scan <strong>{book.isbn13}</strong>.
            </p>
          {/if}
        </div>
        <div class="rcm-actions">
          <button class="rcm-btn cancel" onclick={handleCancel} disabled={working}>Cancel</button>
        </div>
      {:else}
        <p class="rcm-confirmed" role="status"><MaskedIcon name="check" size="1em" /> Confirmed — barcode matches.</p>
        {#if error}
          <p class="rcm-error" role="alert">{error}</p>
        {/if}
        <div class="rcm-actions">
          <button class="rcm-btn cancel" onclick={handleCancel} disabled={working}>Cancel</button>
          <button class="rcm-btn secondary" onclick={handleDecideLater} disabled={working}>
            {#if working}<span class="spinner spinner--return-confirmation-modal inline small"></span>{/if}
            Decide Later
          </button>
          {#if book.location}
            <button class="rcm-btn primary" onclick={handleReturn} disabled={working}>
              {#if working}<span class="spinner spinner--return-confirmation-modal inline small"></span>{/if}
              Return to {book.location}
            </button>
          {:else}
            <button class="rcm-btn primary" onclick={handleDecideLater} disabled={working}>
              {#if working}<span class="spinner spinner--return-confirmation-modal inline small"></span>{/if}
              Store This Book
            </button>
          {/if}
        </div>
        <p class="rcm-hint">
          "Decide Later" clears the book's location so you can place it wherever you like.
        </p>
      {/if}
    </div>
  </div>
{/if}


