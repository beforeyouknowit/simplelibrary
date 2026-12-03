<script>
  import {
    ratioOptions as typeRatioOptions,
    ratioHelperTexts,
    parseRatioChoice
  } from '../../lib/ledStripTypes.js';
  import StripDensityFields from '../StripDensityFields.svelte';

  let {
    selectedOutput = null,
    ratioSelection = $bindable(''),
    ratioCustomValue = $bindable(''),
    ratioLedsPerM = $bindable(null),
    ratioPxPerM = $bindable(null),
    ratioSaving = false,
    ratioPersisted = false,
    ratioSaveError = '',
    onRatioSave = () => {},
  } = $props();

  // The in-flight choice as a number (validated 1..64) — the same parse the
  // wizard's save/summary logic applies to the same bound values.
  const ratioChoice = $derived(parseRatioChoice(ratioSelection, ratioCustomValue));

  const ratioTypeData = $derived(
    selectedOutput ? typeRatioOptions(selectedOutput.type, selectedOutput.era) : null
  );
  const ratioOptions = $derived(
    ratioTypeData
      ? [...ratioTypeData.options.map((o) => ({ value: String(o), label: `${o}x LEDs` })), { value: 'custom', label: 'Custom' }]
      : []
  );
  const ratioHelper = $derived(
    selectedOutput ? ratioHelperTexts(selectedOutput.type_name, selectedOutput.type, selectedOutput.era) : null
  );

  // The helper paragraphs carry **bold** runs; split them for the template.
  function splitBold(text) {
    return String(text)
      .split(/\*\*(.+?)\*\*/g)
      .map((part, i) => ({ text: part, bold: i % 2 === 1 }))
      .filter((p) => p.text);
  }
</script>

<div class="step-content">
  <h4>Strip Ratio</h4>
  {#if selectedOutput && ratioHelper}
    <p class="step-description ratio-help">
      {#each splitBold(ratioHelper.line1) as part (part.text)}
        {#if part.bold}<strong>{part.text}</strong>{:else}{part.text}{/if}
      {/each}
    </p>
    <p class="step-description ratio-help">
      {#each splitBold(ratioHelper.line2) as part (part.text)}
        {#if part.bold}<strong>{part.text}</strong>{:else}{part.text}{/if}
      {/each}
    </p>
    <p class="step-description ratio-help">{ratioHelper.line3}</p>

    <div class="ratio-select-row">
      <label class="ratio-select-label" for="ratio-select">Physical LEDs per virtual pixel:</label>
      <select id="ratio-select" class="ratio-select" bind:value={ratioSelection}>
        {#each ratioOptions as opt (opt.value)}
          <option value={opt.value}>{opt.label}</option>
        {/each}
      </select>
      {#if ratioSelection === 'custom'}
        <input
          class="ratio-custom"
          type="number"
          min="1"
          max="64"
          inputmode="numeric"
          placeholder="e.g. 4"
          bind:value={ratioCustomValue}
          aria-label="Custom physical LEDs per virtual pixel"
        />
      {/if}
      <button
        type="button"
        class="btn btn--ledstrip-wizard btn-primary btn-primary--ledstrip-wizard ratio-save-btn"
        disabled={!ratioChoice || ratioSaving}
        onclick={onRatioSave}
      >
        {ratioPersisted ? 'Saved ✓' : ratioSaving ? 'Saving…' : 'Save'}
      </button>
    </div>
    {#if ratioSaveError}
      <p class="ratio-save-error" role="alert">{ratioSaveError}</p>
    {/if}

    <!-- Illustration placeholders: one 100px row per option (Custom
         included), full modal width — the horizontal-tiling SVGs slot
         in later. Row clicks and the dropdown stay in sync. -->
    <div class="ratio-illustrations" role="group" aria-label="Physical LED illustrations">
      {#each ratioOptions as opt (opt.value)}
        {@const isSel = ratioSelection === opt.value}
        <div
          class="ratio-illustration"
          class:selected={isSel}
          role="button"
          tabindex="0"
          aria-pressed={isSel}
          onclick={() => (ratioSelection = opt.value)}
          onkeydown={(e) => {
            if (e.key === 'Enter' || e.key === ' ') {
              e.preventDefault();
              ratioSelection = opt.value;
            }
          }}
        >
          <span class="ratio-illustration-label">{opt.label} per virtual pixel</span>
          <span class="ratio-illustration-placeholder">illustration coming soon</span>
        </div>
      {/each}
    </div>

    {#if ratioChoice}
      <p class="ratio-summary">
        You've selected <strong>{ratioChoice} physical LED{ratioChoice > 1 ? 's' : ''} on your strip</strong>
        which map to <strong>1 addressable pixel</strong> in this segment's mapping.
      </p>
    {/if}

    <StripDensityFields
      bind:ledsPerM={ratioLedsPerM}
      bind:pxPerM={ratioPxPerM}
      code={selectedOutput.type}
      era={selectedOutput.era || 'modern'}
      ratio={ratioChoice ?? (selectedOutput.ratio > 0 ? selectedOutput.ratio : null)}
    />
  {/if}
</div>
