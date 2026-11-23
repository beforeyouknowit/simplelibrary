<!-- StripDensityFields — the physical-strip density inputs the LED wizard asks
     for: the packaging's LED count per metre and the manufacturer's addressable
     pixels per metre. Migrated here from the (never-shipped) Pixel-Range-step
     home per the 2026-11-23 design: for non-1:1 strip types the block lives on
     the Strip Ratio step; for 1:1 types (where that step never appears) it
     stays on the Pixel Range step, dimmed.

     Both inputs are OPTIONAL: left blank, the wizard infers from the strip
     type's table (or from the other input ÷ the confirmed ratio). The soft
     stress warnings never block — they acknowledge with "I've re-measured". -->
<script>
  import './StripDensityFields.css';
  import {
    COMMON_PACKAGING_DENSITIES,
    COMMON_VIRTUAL_DENSITIES,
    densityInfo,
    normalizeEra,
    impliedRatio,
  } from '../lib/ledStripTypes.js';

  let {
    ledsPerM = $bindable(null), // physical LEDs/m from the packaging (null = unentered)
    pxPerM = $bindable(null), // addressable pixels/m from the spec (null = unentered)
    code = null, // WLED LED type code (for the type's typical densities)
    era = 'modern',
    ratio = null, // the confirmed ratio — for the cross-check + the virtual inference
    dimmed = false, // the 1:1 range-step presentation (muted, optional)
  } = $props();

  // Each field is a quick-pick select (the type's typical densities first,
  // then the common packaging values, deduped) plus a [Custom…] entry.
  const info = $derived(densityInfo(code, era));
  const ledsOptions = $derived(
    [...new Set([...(info.densities || []), ...COMMON_PACKAGING_DENSITIES])].sort((a, b) => b - a)
  );
  // The spec's virtual density: the type's typical physical densities ÷ the
  // confirmed ratio (when one is set), then the common list.
  const pxOptions = $derived(
    [...new Set(
      [
        ...(ratio && info.densities ? info.densities.map((d) => Math.max(1, Math.round(d / ratio))) : []),
        ...COMMON_VIRTUAL_DENSITIES,
      ]
    )].sort((a, b) => b - a)
  );

  let ledsChoice = $state(''); // '' | a density string | 'custom'
  let ledsCustom = $state('');
  let pxChoice = $state('');
  let pxCustom = $state('');
  let acked = $state(false); // "I've re-measured — continue"

  // Host values in, select state out (one-way seed: the host starts both
  // null and never re-sets them, so the local picks own the fields after).
  $effect(() => {
    if (ledsPerM != null && ledsChoice === '' && !ledsCustom) {
      ledsChoice = String(ledsPerM);
    }
    if (pxPerM != null && pxChoice === '' && !pxCustom) {
      pxChoice = String(pxPerM);
    }
  });
  $effect(() => {
    if (ledsCustom && !ledsChoice) ledsChoice = 'custom';
    ledsPerM = valueOf(ledsChoice, ledsCustom);
  });
  $effect(() => {
    if (pxCustom && !pxChoice) pxChoice = 'custom';
    pxPerM = valueOf(pxChoice, pxCustom);
  });

  function valueOf(choice, custom) {
    if (!choice) return null;
    if (choice === 'custom') {
      const n = parseInt(custom, 10);
      return Number.isFinite(n) && n > 0 ? n : null;
    }
    return Number(choice);
  }

  // The soft stress test: an entered packaging density that the type's table
  // doesn't list. The user's own words, adapted to the per-metre input:
  // never a hard block — an acknowledged warning is the ceiling.
  const densityWarning = $derived.by(() => {
    if (acked || !ledsPerM || !info.densities?.length) return null;
    if (info.densities.includes(ledsPerM)) return null;
    return {
      text: `${ledsPerM} LEDs/m is not a usual density for this strip type (typically ${info.densities.join(' / ')} LEDs/m). Are you sure this is the correct number of LEDs per metre listed on the packaging? If you're unsure, please refer to your LED strip's packaging or manufacturer's documentation.`,
    };
  });

  // The two spec numbers disagree with the confirmed ratio: a soft,
  // dismissible heads-up (the ratio step's dropdown is the authoritative pick).
  const crossCheckWarning = $derived.by(() => {
    if (acked) return null;
    const implied = impliedRatio(ledsPerM, pxPerM);
    if (implied == null || !ratio || implied === ratio) return null;
    return {
      text: `Heads-up: your spec numbers (${ledsPerM} LEDs/m ÷ ${pxPerM} px/m) suggest ${implied} physical LEDs per virtual pixel, but you've confirmed ${ratio}:1. Double-check one of the two numbers.`,
    };
  });
</script>

<div class="density-fields" class:dimmed>
  <h5 class="density-heading">
    Physical strip density
    <span class="density-optional">(optional — read from the strip's packaging / the manufacturer's spec)</span>
  </h5>

  <div class="density-row">
    <label class="density-field">
      <span class="density-label">What is the LED count per meter listed on the packaging?</span>
      <span class="density-select-wrap">
        <select class="density-select" bind:value={ledsChoice}>
          <option value="">— (infer from the strip type)</option>
          {#each ledsOptions as d (d)}
            <option value={String(d)}>{d} LEDs/m</option>
          {/each}
          <option value="custom">Custom…</option>
        </select>
        {#if ledsChoice === 'custom'}
          <input
            class="density-custom"
            type="number"
            min="1"
            inputmode="numeric"
            placeholder="LEDs/m"
            bind:value={ledsCustom}
          />
        {/if}
      </span>
    </label>

    <label class="density-field">
      <span class="density-label">…and the addressable pixels per metre, from the manufacturer's spec?</span>
      <span class="density-select-wrap">
        <select class="density-select" bind:value={pxChoice}>
          <option value="">— (infer from the strip type)</option>
          {#each pxOptions as d (d)}
            <option value={String(d)}>{d} px/m</option>
          {/each}
          <option value="custom">Custom…</option>
        </select>
        {#if pxChoice === 'custom'}
          <input
            class="density-custom"
            type="number"
            min="1"
            inputmode="numeric"
            placeholder="px/m"
            bind:value={pxCustom}
          />
        {/if}
      </span>
    </label>
  </div>

  {#if densityWarning || crossCheckWarning}
    <div class="density-warning" role="alert">
      <span class="density-warning-icon" aria-hidden="true">⚠</span>
      <span class="density-warning-body">
        {#if densityWarning}{densityWarning.text}{/if}
        {#if crossCheckWarning}<br />{crossCheckWarning.text}{/if}
      </span>
      <button type="button" class="density-warning-btn" onclick={() => (acked = true)}>
        I've re-measured — continue
      </button>
    </div>
  {/if}
</div>
