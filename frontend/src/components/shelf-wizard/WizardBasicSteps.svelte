<script>
  import MaskedIcon from '../icons/MaskedIcon.svelte';

  let {
    localData = $bindable({}),
    wizardStep,
    photoInputRef,
    onImageUpload,
  } = $props();

  function handleImageUpload(event) {
    const file = event.target.files[0];
    if (file) {
      localData.imageFile = file;
      onImageUpload(file);
    }
  }
</script>

{#if wizardStep === 0}
  <div class="wizard-step">
    <h4><MaskedIcon name="tag" size="16px" colorVar="--color-text-heading" /> Description & Letter</h4>
    <div class="form-group form-group--shelf-wizard-modal">
      <label for="wizard-letter">Shelf Letter</label>
      <input id="wizard-letter" type="text" bind:value={localData.shelfLetter} maxlength="4" placeholder="A" />
      <p class="form-help form-help--shelf-wizard-modal">Each shelf gets a unique 1–4 letter identifier (A–Z, then AA–ZZ).</p>
    </div>
    <div class="form-group form-group--shelf-wizard-modal">
      <label for="wizard-description">Description</label>
      <input id="wizard-description" type="text" bind:value={localData.description} placeholder="e.g., White IKEA Bekant bookshelf" />
      <p class="form-help form-help--shelf-wizard-modal">Optional: a friendly name to help you identify this shelf.</p>
    </div>
    <div class="form-group form-group--shelf-wizard-modal">
      <label for="wizard-colour">Canvas Colour</label>
      <div class="colour-input-row">
        <input id="wizard-colour" type="color" bind:value={localData.fillColour} />
        <input id="wizard-colour-hex" type="text" bind:value={localData.fillColour} maxlength="7" placeholder="#F5F5F5" class="hex-input" />
      </div>
      <p class="form-help form-help--shelf-wizard-modal">The colour the shelf is drawn in on the Shelves canvas.</p>
    </div>
  </div>
{:else if wizardStep === 1}
  <div class="wizard-step">
    <h4><MaskedIcon name="camera" size="16px" colorVar="--color-text-heading" /> Shelf Photo (Optional)</h4>
    <p class="step-description">Take or upload a photo of your bookshelf.</p>
    <div class="photo-upload-area">
      {#if localData.imageFile}
        <img src={URL.createObjectURL(localData.imageFile)} alt="Preview" class="photo-preview photo-preview--shelf-wizard-modal" />
        <p class="file-name">{localData.imageFile.name}</p>
      {:else}
        <div class="upload-placeholder">
          <span class="upload-icon"><MaskedIcon name="camera" size="32px" colorVar="--color-text-muted" /></span>
          <p>Click to upload a photo of your bookshelf</p>
          <p class="hint">JPG, PNG up to 10MB</p>
        </div>
      {/if}
      <input type="file" accept="image/*" onchange={handleImageUpload} class="hidden-file-input" id="wizard-photo-input" bind:this={photoInputRef} />
      <button type="button" class="btn btn-secondary btn-secondary--shelf-wizard-modal" onclick={() => photoInputRef?.click()}>Choose Photo</button>
    </div>
    <p class="optional-note">This step is optional. You can add a photo later.</p>
  </div>
{:else if wizardStep === 2}
  <div class="wizard-step">
    <h4><MaskedIcon name="3d-box" size="16px" colorVar="--color-text-heading" /> Overall Shelf Dimensions</h4>
    <p class="step-description">Measure the outer dimensions of your bookshelf furniture.</p>
    <div class="dimension-inputs">
      <div class="form-group form-group--shelf-wizard-modal">
        <label for="wizard-ow">Overall Width (mm)</label>
        <input id="wizard-ow" type="number" bind:value={localData.outerWidth} placeholder="1200" />
      </div>
      <div class="form-group form-group--shelf-wizard-modal">
        <label for="wizard-oh">Overall Height (mm)</label>
        <input id="wizard-oh" type="number" bind:value={localData.outerHeight} placeholder="1800" />
      </div>
      <div class="form-group form-group--shelf-wizard-modal">
        <label for="wizard-od">Overall Depth (mm)</label>
        <input id="wizard-od" type="number" bind:value={localData.outerDepth} placeholder="300" />
      </div>
    </div>
  </div>
{:else}
  {@const rows = localData.gridRows || 1}
  {@const cols = localData.gridColumns || 1}
  {@const totalCells = rows * cols}
  {@const spanCount = (localData.spans || []).filter((s) => {
    const sr = Math.max(1, Number(s.span_rows) || 1);
    const sc = Math.max(1, Number(s.span_cols) || 1);
    return s.grid_row >= 0 && s.grid_col >= 0 && s.grid_row + sr <= rows && s.grid_col + sc <= cols;
  }).length}
  {@const absorbed = (localData.spans || []).filter((s) => {
    const sr = Math.max(1, Number(s.span_rows) || 1);
    const sc = Math.max(1, Number(s.span_cols) || 1);
    return s.grid_row >= 0 && s.grid_col >= 0 && s.grid_row + sr <= rows && s.grid_col + sc <= cols;
  }).reduce((sum, s) => {
    const sr = Math.max(1, Number(s.span_rows) || 1);
    const sc = Math.max(1, Number(s.span_cols) || 1);
    return sum + sr * sc - 1;
  }, 0)}
  {@const containerCount = totalCells - absorbed}
  {@const disabledCount = (localData.disabledCells || []).filter((key) => {
    const [r, c] = key.split(',').map(Number);
    return r < rows && c < cols;
  }).length}
  <div class="wizard-step">
    <h4>✅ Ready to Create</h4>
    <p class="step-description">
      Your shelf <strong>{localData.shelfLetter}</strong> will have a {rows}×{cols} grid —
      {totalCells} cell{totalCells === 1 ? '' : 's'}
      {#if absorbed > 0}
        ({absorbed} merged into {spanCount} larger container{spanCount === 1 ? '' : 's'})
      {/if}
      → <strong>{containerCount} container{containerCount === 1 ? '' : 's'}</strong>.
    </p>
    {#if disabledCount > 0}
      <p class="step-description">
        {disabledCount} of {containerCount} compartment{containerCount === 1 ? '' : 's'} disabled (reserved) — they won't hold books.
      </p>
    {/if}
    <div class="canvas-hint">
      <h5>After creation, you can:</h5>
      <p><MaskedIcon name="mouse-scroll" size="1em" colorVar="--color-text-muted" /> Click and drag containers to reposition them</p>
      <p><MaskedIcon name="resize" size="1em" colorVar="--color-text-muted" /> Use corner/edge handles to resize</p>
      <p><MaskedIcon name="cursor" size="1em" colorVar="--color-text-muted" /> Scroll to zoom, drag background to pan</p>
      <p><MaskedIcon name="lightbulb" size="1em" colorVar="--color-text-muted" /> Map LED strips to containers in a later step</p>
    </div>
  </div>
{/if}
