<script>
  let {
    position = $bindable('top'),
    customPosition = $bindable(''),
    layout = $bindable('horizontal-lefttoright'),
  } = $props();

  const orientation = $derived(layout.startsWith('vertical') ? 'vertical' : 'horizontal');

  // Edge position selection: sets the orientation, keeping the strip's
  // DIRECTION when the orientation doesn't change (a Top strip that runs
  // right-to-left stays so when re-mounted on the Bottom edge).
  function handlePositionSelect(pos) {
    if (pos === 'custom') {
      position = customPosition || 'Custom';
    } else {
      position = pos;
    }
    const newOrientation = pos === 'custom' ? 'horizontal' : (pos === 'left' || pos === 'right') ? 'vertical' : 'horizontal';
    if (newOrientation !== orientation) {
      layout = newOrientation === 'vertical' ? 'vertical-toptobottom' : 'horizontal-lefttoright';
    }
  }
</script>

<div class="position-selector">
  <h5 class="edge-heading">Choose Edge Position</h5>
  <p class="edge-description">Select which edge of the container this LED strip is mounted on.</p>

  <div class="edge-grid">
    <button
      class="edge-btn edge-btn--top"
      class:selected={position === 'top'}
      onclick={() => handlePositionSelect('top')}
    >
      Top
    </button>
    <button
      class="edge-btn edge-btn--left"
      class:selected={position === 'left'}
      onclick={() => handlePositionSelect('left')}
    >
      Left
    </button>
    <button
      class="edge-btn edge-btn--right"
      class:selected={position === 'right'}
      onclick={() => handlePositionSelect('right')}
    >
      Right
    </button>
    <button
      class="edge-btn edge-btn--bottom"
      class:selected={position === 'bottom'}
      onclick={() => handlePositionSelect('bottom')}
    >
      Bottom
    </button>
  </div>

  <div class="custom-position">
    <label for="custom-pos">Or enter custom position:</label>
    <input
      id="custom-pos"
      type="text"
      bind:value={customPosition}
      placeholder='e.g., "Rear", "Abstract"'
      onkeydown={(e) => { if (e.key === 'Enter') handlePositionSelect('custom'); }}
    />
    <button
      class="btn btn--ledstrip-wizard btn-secondary btn-secondary--ledstrip-wizard"
      onclick={() => handlePositionSelect('custom')}
    >Set Custom</button>
  </div>
</div>
