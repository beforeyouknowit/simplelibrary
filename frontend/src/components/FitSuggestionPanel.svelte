<!-- FitSuggestionPanel — the shared fit-block face.

     One component serves every fit-suggestion surface in the app — the Edit
     Book modal's fit-failure dialog and the "Store This Book" placement
     modal — so the reasons, the ranked chips, and the "highlight available"
     LED lighting live in exactly one place.

     Chips: the first THREE candidates are listed, with a "+N more" button
     that reveals the full ranked list (and a "show less" to collapse it
     back). Candidates with an LED mapping (or in the server-confirmed lit
     set) carry a small pulsing LED dot.

     Held highlights: as soon as chips are revealed, the panel asks the
     backend to light those containers' LED strips (a held 5 Hz pulse in the
     persisted colour_suggested_return colour — the "suggestion" kind; the
     return flow pulses in color_return); expanding to the full list re-fires
     with all of them. The lights are released when the flow resolves
     (suggestion applied, override chosen, or the host modal closes/cancels).
     A NAVIGATION unmount (the host view swaps while the modal is open) must
     NOT release: the Shelves / ContainerDetail canvases re-seed from the
     server registry on mount and show the glow there. The server keeps a
     bounded backstop so a strip can never stay lit if the client
     disappears. -->
<script>
  import './FitSuggestionPanel.css';
  import { onDestroy } from 'svelte';
  import { startHeldHighlights, releaseHeldHighlights } from '../lib/api.js';

  // reasons — the server's fit-block reasons (e.g. "needs 210 mm width, has 96 mm").
  // suggestions — the ranked candidates (each: container_uuid, display_label,
  //   tight, led_mapped, …). Unfiltered: the panel shows the fits the host
  //   already selected.
  // activeLabel — the location currently typed/selected, to mark its chip.
  // busy — disables the buttons while a save is in flight.
  // chipsVisible — bindable; the host starts it false behind its own
  //   "Suggest another container" button (Edit Book) or true (Store).
  // resolved — bindable; the host sets it true ONLY for terminal resolutions
  //   (suggestion applied, override chosen, save confirmed) → the lights
  //   release. Cancel / close / navigation deliberately do NOT flip it: the
  //   light persists (server backstop bounds it) so the user can go to the
  //   Shelves page and see the glow — the overlay blocks the sidebar while
  //   the modal is open, so close-then-navigate is their only route there.
  // title / emptyText — optional host-specific copy.
  // onApplySuggestion — chip click callback (the host decides the save path).
  let {
    reasons = [],
    suggestions = [],
    activeLabel = '',
    busy = false,
    chipsVisible = $bindable(true),
    resolved = $bindable(false),
    title = '',
    emptyText = '',
    onApplySuggestion = null,
  } = $props();

  let showAll = $state(false);
  // The server-confirmed subset that actually lit (a chip with led_mapped but
  // no strip on a connected controller must not claim to be lit).
  let litUUIDs = $state([]);

  const revealed = $derived(
    chipsVisible ? (showAll ? suggestions : suggestions.slice(0, 3)) : []
  );
  const hiddenCount = $derived(Math.max(0, suggestions.length - 3));

  const isActive = (sug) =>
    activeLabel.trim().toUpperCase() === (sug.display_label || '').toUpperCase();

  async function fireLights() {
    const uuids = revealed.map((s) => s?.container_uuid).filter(Boolean);
    if (uuids.length === 0) {
      litUUIDs = [];
      return;
    }
    try {
      const res = await startHeldHighlights(uuids, 'suggestion');
      litUUIDs = res?.success ? (res.data?.lit || []) : [];
    } catch (err) {
      console.error('[FitSuggestionPanel] failed to light suggestion LEDs:', err);
      litUUIDs = [];
    }
  }

  function releaseLights() {
    if (litUUIDs.length === 0) return;
    releaseHeldHighlights().catch(() => {});
    litUUIDs = [];
  }

  // Fire / replace / release the held lights whenever the revealed set, the
  // visibility, or the resolved state changes: open → 3 light; "+N more" →
  // all light; applied/override/save → all release. Cancel / close /
  // navigation → persist (the server backstop is the bound).
  $effect(() => {
    const key = revealed.map((s) => s?.container_uuid || '').join(',');
    const active = chipsVisible && !resolved;
    if (!active || key === '') {
      releaseLights();
      return;
    }
    void fireLights();
  });

  // Release on unmount ONLY when the flow reached a terminal resolution
  // (resolved — the hosts also release synchronously there, so this is the
  // idempotent backstop for keep-mounted host paths).
  //
  // Cancel / close / navigation all KEEP the light on purpose: the overlay
  // blocks the sidebar while the modal is open, so "close, then go to
  // Shelves" is the user's only route to the canvas — the light must still
  // be playing when they arrive (the Shelves / ContainerDetail canvases
  // re-seed from the server registry on mount and show the glow there), and
  // the server's bounded backstop turns the strip off if the client never
  // comes back.
  onDestroy(() => {
    if (!resolved) return; // cancel / close / navigation — the light persists
    releaseHeldHighlights().catch(() => {});
  });
</script>

<div class="fsp">
  {#if title}
    <p class="fsp-title">{title}</p>
  {/if}

  {#if reasons.length > 0}
    <ul class="fsp-reasons">
      {#each reasons as reason, i (i)}
        <li>{reason}</li>
      {/each}
    </ul>
  {/if}

  {#if chipsVisible && suggestions.length > 0}
    <div class="fsp-chips">
      <span class="fsp-label">Suggested:</span>
      {#each revealed as sug (sug.container_uuid)}
        <button
          class="fsp-chip {sug.tight ? 'tight' : ''}"
          class:active={isActive(sug)}
          title={sug.tight ? 'Fits, but with tight clearance' : 'Fits with room to spare'}
          disabled={busy}
          onclick={() => onApplySuggestion?.(sug)}
        >
          {#if litUUIDs.includes(sug.container_uuid)}
            <span class="fsp-led-dot" title="Its LED strip is pulsing" aria-hidden="true"></span>
          {:else if sug.led_mapped}
            <span class="fsp-led-dot dim" title="Has an LED strip mapping" aria-hidden="true"></span>
          {/if}
          {sug.display_label}
          {#if sug.tight}<span class="fsp-tight">tight</span>{/if}
        </button>
      {/each}
      {#if !showAll && hiddenCount > 0}
        <button
          class="fsp-chip fsp-more"
          title="Reveal all fitting containers (and light their strips)"
          disabled={busy}
          onclick={() => (showAll = true)}
        >
          +{hiddenCount} more
        </button>
      {:else if showAll && suggestions.length > 3}
        <button class="fsp-chip fsp-more" disabled={busy} onclick={() => (showAll = false)}>
          Show less
        </button>
      {/if}
    </div>
  {:else if chipsVisible && emptyText}
    <p class="fsp-empty">{emptyText}</p>
  {/if}
</div>


