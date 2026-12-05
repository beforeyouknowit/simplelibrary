<script>
  import './ShelfWizardModal.css';
  import { untrack } from 'svelte';
  import { trapFocus } from '../lib/focus-trap.js';
  import MaskedIcon from './icons/MaskedIcon.svelte';
  import WizardGridStep from './shelf-wizard/WizardGridStep.svelte';
  import WizardSizingStep from './shelf-wizard/WizardSizingStep.svelte';
  import WizardBasicSteps from './shelf-wizard/WizardBasicSteps.svelte';

  let {
    wizardOpen = false,
    wizardStep = 0,
    wizardData = {},
    onClose = () => {},
    onStepChange = () => {},
    onFinish = () => {},
    onImageUpload = () => {},
  } = $props();

  function readWizardData() { return { ...wizardData }; }
  let localData = $state(readWizardData());
  let prevWizardOpen = false;

  let wizardEl = $state(null);
  $effect(() => {
    const el = wizardEl;
    if (wizardOpen && el) return trapFocus(el);
  });

  let photoInputRef = $state(null);

  $effect(() => {
    const isOpen = wizardOpen;
    if (isOpen && !prevWizardOpen) {
      const parentData = untrack(() => wizardData);
      localData = { ...parentData };
      rebuildDimArrays();
      sizingModeTouched = false;
      sizingModeAuto = false;
    }
    prevWizardOpen = isOpen;
  });

  function rebuildDimArrays() {
    const rows = localData.gridRows || 1;
    const cols = localData.gridColumns || 1;
    localData.rowHeights = Array.from({ length: rows }, (_, r) => Number(localData.rowHeights?.[r]) || 0);
    localData.colWidths = Array.from({ length: cols }, (_, c) => Number(localData.colWidths?.[c]) || 0);
    localData.cellDims = Array.from({ length: rows }, (_, r) =>
      Array.from({ length: cols }, (_, c) => ({ w: Number(localData.cellDims?.[r]?.[c]?.w) || 0, h: Number(localData.cellDims?.[r]?.[c]?.h) || 0 }))
    );
  }

  const wizardSteps = [
    'Description & Letter',
    'Shelf Photo (Optional)',
    'Overall Shelf Dimensions',
    'Grid Layout',
    'Container Sizing',
    'Ready to Create',
  ];

  const progressLabels = ['Description', 'Photo', 'Dimensions', 'Grid', 'Containers', 'Finish'];

  function handleOverlayClick(e) {
    if (e.target === e.currentTarget) handleClose();
  }

  function handleClose() {
    onClose();
  }

  function handleNext() {
    if (wizardStep < wizardSteps.length - 1) onStepChange(wizardStep + 1);
  }

  function handlePrev() {
    if (wizardStep > 0) onStepChange(wizardStep - 1);
  }

  function handleFinish() {
    const dataToSend = {
      shelfLetter: String(localData.shelfLetter || ''),
      description: String(localData.description || ''),
      gridRows: Number(localData.gridRows || 0),
      gridColumns: Number(localData.gridColumns || 0),
      fillOrder: String(localData.fillOrder || 'reading'),
      uniformity: String(localData.uniformity || 'same'),
      outerWidth: Number(localData.outerWidth || 0),
      outerHeight: Number(localData.outerHeight || 0),
      outerDepth: Number(localData.outerDepth || 0),
      containerWidth: Number(localData.containerWidth || 0),
      containerHeight: Number(localData.containerHeight || 0),
      containerDepth: Number(localData.containerDepth || 0),
      imageFile: localData.imageFile || null,
      uploadedImageURL: String(localData.uploadedImageURL || ''),
      fillColour: /^#[0-9a-fA-F]{6}$/.test(localData.fillColour || '') ? localData.fillColour : '#F5F5F5',
      spans: (localData.spans || []).map((s) => ({
        grid_row: Number(s.grid_row) || 0,
        grid_column: Number(s.grid_col) || 0,
        span_rows: Number(s.span_rows) || 1,
        span_cols: Number(s.span_cols) || 1,
      })),
      ignoredCells: (localData.disabledCells || []).map((key) => {
        const [r, c] = key.split(',').map(Number);
        return { grid_row: r, grid_column: c };
      }),
      containerDims: buildContainerDims(),
    };
    onFinish(dataToSend);
  }

  function buildContainerDims() {
    const rows = Number(localData.gridRows) || 1;
    const cols = Number(localData.gridColumns) || 1;
    const mode = localData.uniformity || 'same';
    const dims = [];
    const push = (r, c, w, h) => {
      const entry = { grid_row: r, grid_column: c };
      let any = false;
      if (Number(w) > 0) { entry.width = Number(w); any = true; }
      if (Number(h) > 0) { entry.height = Number(h); any = true; }
      if (any) dims.push(entry);
    };
    for (let r = 0; r < rows; r++) {
      for (let c = 0; c < cols; c++) {
        if (mode === 'vary-height') push(r, c, 0, localData.rowHeights?.[r] || 0);
        else if (mode === 'vary-width') push(r, c, localData.colWidths?.[c] || 0, 0);
        else if (mode === 'all-different') {
          const d = localData.cellDims?.[r]?.[c] || {};
          push(r, c, d.w || 0, d.h || 0);
        }
      }
    }
    return dims;
  }

  // Sizing mode auto-default: when spans exist, default to per-cell
  let sizingModeTouched = $state(false);
  let sizingModeAuto = $state(false);
  $effect(() => {
    const hasSpans = (localData.spans || []).length > 0;
    if (sizingModeTouched) return;
    if (hasSpans && localData.uniformity === 'same') {
      localData.uniformity = 'all-different';
      sizingModeAuto = true;
    } else if (!hasSpans && sizingModeAuto && localData.uniformity === 'all-different') {
      localData.uniformity = 'same';
      sizingModeAuto = false;
    }
  });

  function onSizingModeTouched() { sizingModeTouched = true; }
  function onSizingModeAuto(v) { sizingModeAuto = v; }
</script>

{#if wizardOpen}
  <div class="modal-overlay modal-overlay--shelf-wizard-modal shelf-wizard-modal" role="presentation" onclick={handleOverlayClick}>
    <div class="wizard-modal" bind:this={wizardEl} role="dialog" aria-label="Add new shelf" tabindex="-1">
      <div class="wizard-header wizard-header--shelf-wizard-modal">
        <h3>Add New Shelf — Step {wizardStep + 1} of {wizardSteps.length}</h3>
        <button class="btn-close" onclick={handleClose}><MaskedIcon name="close" size="1em" /></button>
      </div>

      <div class="wizard-progress">
        {#each wizardSteps as step, i (step)}
          <div class="progress-step progress-step--shelf-wizard-modal {i <= wizardStep ? 'active' : ''} {i === wizardStep ? 'current' : ''}">
            <span class="progress-step-num">{i + 1}</span>
            <div class="progress-step-bar"></div>
            <span class="progress-step-label">{progressLabels[i]}</span>
          </div>
        {/each}
      </div>

      <div class="wizard-content wizard-content--shelf-wizard-modal">
        {#if wizardStep === 3}
          <WizardGridStep bind:localData />
        {:else if wizardStep === 4}
          <WizardSizingStep
            bind:localData
            {sizingModeTouched}
            {sizingModeAuto}
            onSizingModeTouched={onSizingModeTouched}
            onSizingModeAuto={onSizingModeAuto}
          />
        {:else}
          <WizardBasicSteps
            bind:localData
            {wizardStep}
            {photoInputRef}
            {onImageUpload}
          />
        {/if}
      </div>

      <div class="wizard-footer wizard-footer--shelf-wizard-modal">
        <button class="btn btn-secondary btn-secondary--shelf-wizard-modal" onclick={handlePrev} disabled={wizardStep === 0}>← Previous</button>
        {#if wizardStep < wizardSteps.length - 1}
          <button class="btn btn-primary btn-primary--shelf-wizard-modal" onclick={handleNext}>Next →</button>
        {:else}
          <button class="btn btn-success" onclick={handleFinish}>Create Shelf <MaskedIcon name="check" size="1em" /></button>
        {/if}
      </div>
    </div>
  </div>
{/if}
