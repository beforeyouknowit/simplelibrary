<script>
  import MaskedIcon from '../icons/MaskedIcon.svelte';
  import { wledControllerStatus } from '../../lib/stores.js';

  // Read-only view of the container's LED mappings (the "LED Settings"
  // accordion section of the container details modal). The parent owns the
  // data + the write paths (wizard, edit modal, canvas); this section only
  // displays the mappings and forwards its three buttons to the parent.
  let {
    container = null,
    ledMappings = [],
    controllers = [],
    onOpenWizard = () => {},
    onLocate = () => {},
    onEditRequest = () => {},
  } = $props();

  // Get controller name by UUID
  function getControllerName(uuid) {
    const ctrl = controllers.find(c => c.controller_uuid === uuid);
    return ctrl ? ctrl.name : 'Unknown Controller';
  }

  // Every strip's controller must be connected for the mappings list's
  // left-edge highlight to be green. The live store (kept current by App
  // from the backend's wled_controller_status channel) wins; the `connected`
  // flag on the listed controllers is the fallback until the first snapshot
  // lands. An unknown / missing controller counts as not connected.
  function stripControllersConnected() {
    if (ledMappings.length === 0) return true;
    const live = $wledControllerStatus;
    return ledMappings.every((m) => {
      if (!m.controller_uuid) return false;
      if (m.controller_uuid in live) return live[m.controller_uuid];
      const ctrl = controllers.find((c) => c.controller_uuid === m.controller_uuid);
      return !!ctrl?.connected;
    });
  }

  // Format position label for display
  function formatPosition(mapping) {
    return mapping.position || 'Custom';
  }

  function getEdgeLength(position) {
    switch (position) {
      case 'top':
      case 'bottom':
        return container.width || 300;
      case 'left':
      case 'right':
        return container.height || 200;
      default:
        return 0; // Custom position, unknown length
    }
  }

  // Calculate pixel density for a mapping
  function calculatePixelDensity(mapping) {
    const pixelCount = mapping.pixel_end - mapping.pixel_start + 1;
    // Use container dimensions to estimate edge length
    const edgeLength = getEdgeLength(mapping.position || 'custom');
    if (edgeLength > 0) {
      return Math.round((pixelCount / edgeLength) * 1000); // pixels per meter
    }
    return pixelCount;
  }
</script>

<details class="accordion-section">
  <summary>LED Settings</summary>
  <div class="wled-grid-inner">
    <div class="wled-grid">
      <div class="led-mappings-list"
           class:led-edge-ok={ledMappings.length > 0 && stripControllersConnected()}
           class:led-edge-down={ledMappings.length > 0 && !stripControllersConnected()}>
        {#if ledMappings.length > 0}
          {#each ledMappings as mapping (mapping.mapping_uuid)}
            <div class="led-mapping-card">
              <div class="mapping-header">
                <span class="controller-name">{getControllerName(mapping.controller_uuid)}</span>
                <span class="pixel-range">Pixels {mapping.pixel_start}–{mapping.pixel_end}</span>
                <button
                  class="mapping-edit-btn"
                  title="Edit this strip"
                  aria-label="Edit this strip"
                  onclick={() => onEditRequest(mapping)}
                >
                  <MaskedIcon name="scroll-all" size="1em" />
                </button>
              </div>
              <div class="mapping-details">
                <span class="position-label">{formatPosition(mapping)}</span>
                <span class="pixel-density">
                  {mapping.pixel_end - mapping.pixel_start + 1} pixels
                  · ~{calculatePixelDensity(mapping)}px/m
                </span>
              </div>
            </div>
          {/each}
        {:else}
          <p class="empty-state empty-state--container-details-modal">No LED strips configured for this container.</p>
        {/if}
      </div>
      <button class="btn btn--container-details-modal btn-primary btn-primary--container-details-modal wled-grid-add" onclick={onOpenWizard}>+ Add LED Strip</button>
      <button class="btn btn--container-details-modal btn-secondary btn-secondary--container-details-modal wled-grid-locate" onclick={onLocate}>Locate This Container</button>
    </div>
  </div>
</details>
