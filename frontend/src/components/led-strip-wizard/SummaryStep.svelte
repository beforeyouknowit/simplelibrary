<script>
  import ContainerCanvas from '../ContainerCanvas.svelte';

  let {
    container = null,
    controllers = [],
    selectedControllerUUID = '',
    selectedOutput = null,
    pixelStart = 1,
    pixelEnd = 10,
    position = 'top',
    customPosition = '',
    layout = 'horizontal-lefttoright',
    summaryRatioValue = null,
    ratioLedsPerM = null,
    ratioPxPerM = null,
    mountOffsetX = 0,
    mountOffsetY = 0,
    edgeLength = 0,
    editorMappings = [],
    onMappingChange = () => {},
  } = $props();

  // The canvas re-emits edited mappings up through this wrapper so the wizard
  // can keep its editor state in step (template shorthand can't be referenced
  // from the script).
  function handleCanvasChange(updated) {
    onMappingChange(updated);
  }

  const orientation = $derived(layout.startsWith('vertical') ? 'vertical' : 'horizontal');
  const swapped = $derived(layout === 'horizontal-righttoleft' || layout === 'vertical-bottomtotop');

  function getControllerName() {
    const ctrl = controllers.find(c => c.controller_uuid === selectedControllerUUID);
    return ctrl ? ctrl.name : 'Unknown Controller';
  }
</script>

<div class="step-content">
  <h4>Configuration Summary</h4>

  <div class="summary-content">
    <!-- Interactive Visual Editor -->
    {#if editorMappings.length > 0}
      <div class="editor-wrap">
        <ContainerCanvas
          {container}
          mappings={editorMappings}
          onMappingChange={handleCanvasChange}
          canvasHeight={260}
        />
      </div>
    {/if}

    <!-- Details -->
    <div class="summary-details">
      <div class="detail-row">
        <span class="detail-label">Controller:</span>
        <span class="detail-value">{getControllerName()}</span>
      </div>
      <div class="detail-row">
        <span class="detail-label">Output:</span>
        <span class="detail-value">{selectedOutput ? selectedOutput.label || 'Output ' + (selectedOutput.index + 1) : '—'}</span>
      </div>
      <div class="detail-row">
        <span class="detail-label">Pixel Range:</span>
        <span class="detail-value">{pixelStart}–{pixelEnd} ({pixelEnd - pixelStart + 1} pixels)</span>
      </div>
      <div class="detail-row">
        <span class="detail-label">Position:</span>
        <span class="detail-value">{position === 'custom' ? customPosition : position}</span>
      </div>
      <div class="detail-row">
        <span class="detail-label">Orientation:</span>
        <span class="detail-value">{orientation === 'vertical' ? 'Vertical' : 'Horizontal'}{swapped ? ' (reversed)' : ''}</span>
      </div>
      {#if summaryRatioValue}
        <div class="detail-row">
          <span class="detail-label">Physical:Virtual:</span>
          <span class="detail-value">{summaryRatioValue} physical LED{summaryRatioValue > 1 ? 's' : ''} per addressable pixel</span>
        </div>
      {/if}
      {#if ratioLedsPerM || ratioPxPerM}
        <div class="detail-row">
          <span class="detail-label">Density (spec):</span>
          <span class="detail-value">{ratioLedsPerM ? `${ratioLedsPerM} LEDs/m` : '—'} · {ratioPxPerM ? `${ratioPxPerM} px/m` : '—'}</span>
        </div>
      {/if}
      <div class="detail-row">
        <span class="detail-label">Mount Offset:</span>
        <span class="detail-value">X {Math.round(mountOffsetX)}mm · Y {Math.round(mountOffsetY)}mm</span>
      </div>

      {#if edgeLength > 0}
        <div class="detail-row">
          <span class="detail-label">Edge Length:</span>
          <span class="detail-value">{Math.round(edgeLength)}mm</span>
        </div>
        <div class="detail-row">
          <span class="detail-label">Density:</span>
          <span class="detail-value">~{Math.round(((pixelEnd - pixelStart + 1) / edgeLength) * 1000)}px/m</span>
        </div>
      {/if}
    </div>
  </div>
</div>
