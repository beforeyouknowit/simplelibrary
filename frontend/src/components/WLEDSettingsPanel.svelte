<script>
  import './WLEDSettingsPanel.css';
  import { updateWLEDSettings } from '../lib/api.js';
  import MaskedIcon from './icons/MaskedIcon.svelte';

  // Props from parent (read-only)
  let { wledBrightness: wledBrightnessProp = 128, colorLocate: colorLocateProp = '#FFD500', colorReturn: colorReturnProp = '#00FF66', colourSuggestedReturn: colourSuggestedReturnProp = '#00FF66', highlightDuration: highlightDurationProp = 10, colorMissing: colorMissingProp = '#BF0000', colorOverride: colorOverrideProp = '#BF5000' } = $props();

  // Local state for form inputs (bind:value needs writable state)
  let brightness = $state(128);
  let locateColor = $state('#FFD500');
  let returnColor = $state('#00FF66');
  let suggestedReturnColor = $state('#00FF66');
  let duration = $state(10);
  let missingColor = $state('#BF0000');
  let overrideColor = $state('#BF5000');

  // Sync local state when props change (e.g. on page reload)
  $effect(() => {
    brightness = wledBrightnessProp;
    locateColor = colorLocateProp;
    returnColor = colorReturnProp;
    suggestedReturnColor = colourSuggestedReturnProp;
    duration = highlightDurationProp;
    missingColor = colorMissingProp;
    overrideColor = colorOverrideProp;
  });

  let savingWLED = $state(false);
  let wledSaved = $state(false);

  const brightnessPercent = $derived(Math.round((brightness / 255) * 100));

  async function handleSave() {
    savingWLED = true;
    wledSaved = false;

    try {
      const ctrl = new AbortController();
      const timer = setTimeout(() => ctrl.abort(), 10000);

      try {
        const result = await updateWLEDSettings({
          brightness: brightness,
          color_locate: locateColor,
          color_return: returnColor,
          colour_suggested_return: suggestedReturnColor,
          highlight_duration: duration,
          color_missing: missingColor,
          color_override: overrideColor,
        }, ctrl.signal);

        if (result.success) {
          wledSaved = true;
          setTimeout(() => { wledSaved = false; }, 3000);
        }
      } finally {
        clearTimeout(timer);
      }
    } catch (err) {
      console.error('Settings: failed to save WLED settings', err);
      if (err.name === 'AbortError') {
        alert('Save timed out. Please try again.');
      }
    } finally {
      savingWLED = false;
    }
  }
</script>

<section class="settings-section settings-section--wled-settings-panel">
  <div class="section-header">
    <h3 class="icon-heading"><MaskedIcon name="lightbulb" size="48px" colorVar="--color-text-heading" /> LED Lighting &amp; Status Indicators</h3>
    <span class="section-description">WLED controller behavior, animations, and the canvas status-indicator colours</span>
  </div>

  <div class="form-group form-group--wledsettings-panel">
    <label for="brightness">Global Brightness: {brightnessPercent}% ({brightness}/255)</label>
    <input id="brightness" type="range" min="0" max="255" bind:value={brightness} />
    <div class="range-labels">
      <span>Off</span>
      <span>50%</span>
      <span>Full</span>
    </div>
  </div>

  <div class="form-group form-group--wledsettings-panel">
    <label for="color-locate">Locate Highlight Color</label>
    <div class="color-input-group">
      <input id="color-locate" type="color" bind:value={locateColor} />
      <input type="text" bind:value={locateColor} class="color-text" />
    </div>
  </div>

  <div class="form-group form-group--wledsettings-panel">
    <label for="color-return">Return Highlight Color</label>
    <div class="color-input-group">
      <input id="color-return" type="color" bind:value={returnColor} />
      <input type="text" bind:value={returnColor} class="color-text" />
    </div>
  </div>

  <div class="form-group form-group--wledsettings-panel">
    <label for="colour-suggested-return">Suggestion Highlight Color</label>
    <div class="color-input-group">
      <input id="colour-suggested-return" type="color" bind:value={suggestedReturnColor} />
      <input type="text" bind:value={suggestedReturnColor} class="color-text" />
    </div>
  </div>

  <div class="form-group form-group--wledsettings-panel">
    <label for="highlight-duration">Highlight Duration: {duration}s</label>
    <input id="highlight-duration" type="range" min="1" max="60" bind:value={duration} />
    <div class="range-labels">
      <span>1s</span>
      <span>30s</span>
      <span>60s</span>
    </div>
  </div>

  <p class="subsection-label">Status Indicators (book spine rects on the container canvas)</p>

  <div class="form-group form-group--wledsettings-panel">
    <label for="color-missing">Missing Indicator Color</label>
    <div class="color-input-group">
      <input id="color-missing" type="color" bind:value={missingColor} />
      <input type="text" bind:value={missingColor} class="color-text" />
    </div>
  </div>

  <div class="form-group form-group--wledsettings-panel">
    <label for="color-override">Size Override Indicator Color</label>
    <div class="color-input-group">
      <input id="color-override" type="color" bind:value={overrideColor} />
      <input type="text" bind:value={overrideColor} class="color-text" />
    </div>
  </div>

  <p class="info-note">The Locate Highlight Color above also drives the small status indicator's "locating" state, the container/LED highlight on the canvas, and the WLED strip animation.</p>

  <div class="form-actions form-actions--wledsettings-panel">
    <button class="btn btn-primary btn-primary--wledsettings-panel" onclick={handleSave} disabled={savingWLED}>
      {#if savingWLED}Saving...{:else}Save LED Settings{/if}
    </button>
    {#if wledSaved}<span class="save-confirmation"><MaskedIcon name="check" size="1em" /> Saved!</span>{/if}
  </div>

  <p class="info-note">Note: WLED controllers are adopted and configured from the Network Discovery &amp; WLED Controllers section; LED strip mappings are created per container on the Shelves page.</p>
</section>

