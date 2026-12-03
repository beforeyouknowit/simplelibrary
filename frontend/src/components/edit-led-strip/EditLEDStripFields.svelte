<script>
  let {
    pixelStart = $bindable(''),
    pixelEnd = $bindable(''),
    stripWidth = $bindable(''),
    stripHeight = $bindable(''),
    stripLength = $bindable(''),
    offsetX = $bindable(''),
    offsetY = $bindable(''),
    ledsPerM = $bindable(''),
    pxPerM = $bindable(''),
    position = $bindable('custom'),
    layout = $bindable('horizontal-lefttoright'),
    span = null,
    pixelCount = 0,
    pitchDisplay = '',
    pitchSource = '',
    lengthPlaceholder = '',
    layoutOptions = [],
    offsetHint = '',
    saving = false,
    onPositionChange,
  } = $props();
</script>

<p class="esm-info">
  {#if span}
    <span class="esm-pixels">{span} pixel{span === 1 ? '' : 's'}</span>
    {#if pixelCount}
      <span class="esm-of">of {pixelCount} on this controller</span>
    {/if}
  {:else}
    <span class="esm-pixels esm-invalid">pixel range is invalid</span>
  {/if}
</p>

<div class="esm-grid">
  <div class="esm-field">
    <label for="esm-pixel-start">Pixel Start</label>
    <input id="esm-pixel-start" type="number" min="0" step="1" bind:value={pixelStart} disabled={saving} />
  </div>
  <div class="esm-field">
    <label for="esm-pixel-end">Pixel End</label>
    <input id="esm-pixel-end" type="number" min="0" step="1" bind:value={pixelEnd} disabled={saving} />
  </div>
  <div class="esm-field">
    <label for="esm-pitch">Pixel Pitch (mm)</label>
    <input id="esm-pitch" type="number" min="0" step="0.1" readonly value={String(pitchDisplay)} disabled={saving} />
    <p class="esm-pitch-hint" id="esm-pitch-hint">read-only — {pitchSource}</p>
  </div>
  <div class="esm-field">
    <label for="esm-width">Strip Width (mm)</label>
    <input id="esm-width" type="number" min="0" step="0.5" placeholder="12" bind:value={stripWidth} disabled={saving} />
  </div>
  <div class="esm-field">
    <label for="esm-height">Strip Thickness (mm)</label>
    <input id="esm-height" type="number" min="0" step="0.5" placeholder="3" bind:value={stripHeight} disabled={saving} />
  </div>
  <div class="esm-field">
    <label for="esm-length">Strip Length (mm)</label>
    <input id="esm-length" type="number" min="0" step="0.1" placeholder={lengthPlaceholder} bind:value={stripLength} disabled={saving} />
    {#if stripLength === '' && lengthPlaceholder}
      <p class="esm-pitch-hint">blank — saves {lengthPlaceholder} mm (range × pitch)</p>
    {/if}
  </div>
  <div class="esm-field">
    <label for="esm-leds-per-m">LED count per meter (packaging)</label>
    <input id="esm-leds-per-m" type="number" min="0" step="1" placeholder="60" bind:value={ledsPerM} disabled={saving} />
  </div>
  <div class="esm-field">
    <label for="esm-px-per-m">Pixels per meter (spec)</label>
    <input id="esm-px-per-m" type="number" min="0" step="1" placeholder="20" bind:value={pxPerM} disabled={saving} />
  </div>
  <div class="esm-field">
    <label for="esm-offset-x">Offset X (mm)</label>
    <input id="esm-offset-x" type="number" step="1" bind:value={offsetX} disabled={saving} />
  </div>
  <div class="esm-field">
    <label for="esm-offset-y">Offset Y (mm)</label>
    <input id="esm-offset-y" type="number" step="1" bind:value={offsetY} disabled={saving} />
  </div>
  <div class="esm-field">
    <label for="esm-position">Position</label>
    <select id="esm-position" bind:value={position} disabled={saving} onchange={onPositionChange}>
      <option value="top">Top edge</option>
      <option value="bottom">Bottom edge</option>
      <option value="left">Left edge</option>
      <option value="right">Right edge</option>
      <option value="custom">Custom (floating)</option>
    </select>
  </div>
  <div class="esm-field esm-wide">
    <label for="esm-layout">Orientation (pixel direction)</label>
    <select id="esm-layout" bind:value={layout} disabled={saving}>
      {#each layoutOptions as o (o.value)}
        <option value={o.value}>{o.label}</option>
      {/each}
    </select>
  </div>
  <p class="esm-offset-hint esm-wide" id="esm-offset-hint">{offsetHint}</p>
</div>
