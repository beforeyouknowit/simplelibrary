<script>
  import { getLEDControllerOutputs } from '../../lib/api.js';
  import WLEDIdentifyButton from '../WLEDIdentifyButton.svelte';

  let {
    selectedControllerUUID = '',
    controllers = [],
    containerMappings = [],
    isConnected = () => false,
    outputs = $bindable([]),
    selectedOutputIndex = $bindable(null),
    loadingControllers = $bindable(true),
    onPickController = () => {},
    onPickOutput = () => {},
    onScanNetwork = () => {},
  } = $props();

  // The selected controller's declared outputs (live read, or the saved
  // snapshot when the box is unreachable).
  let outputsSource = $state(''); // "live" | "snapshot" ("" = unknown / errored)
  let outputsError = $state('');
  let loadingOutputs = $state(false);

  // The selected controller's declared outputs: a live read of the device,
  // falling back (server-side) to the saved confirmed-outputs snapshot when
  // the box is unreachable. Re-runs whenever the picked controller changes.
  $effect(() => {
    const uuid = selectedControllerUUID;
    if (!uuid) {
      outputs = [];
      selectedOutputIndex = null;
      outputsSource = '';
      outputsError = '';
      return;
    }
    let cancelled = false;
    loadingOutputs = true;
    outputsError = '';
    outputs = [];
    selectedOutputIndex = null;
    getLEDControllerOutputs(uuid)
      .then((res) => {
        if (cancelled) return;
        if (res?.success && res.data?.outputs) {
          outputs = res.data.outputs.outputs || [];
          outputsSource = res.data.source || 'live';
          const addressable = outputs.filter((o) => o.addressable);
          if (addressable.length === 1) {
            // A single addressable output needs no further choice.
            selectedOutputIndex = addressable[0].index;
          } else if (addressable.length > 1) {
            // A choice to make: land on the output this container's existing
            // mapping already occupies — but only while we are on that
            // mapping's own controller (a manual switch to another box gets a
            // fresh, unpreselected choice). The range step's mapped-section
            // context only shows for that output, so opening anywhere else
            // lands on a bare line.
            const mapped = containerMappings[0];
            if (mapped?.controller_uuid === uuid) {
              const target = addressable.find((o) => o.index === (mapped.output ?? 0));
              if (target) selectedOutputIndex = target.index;
            }
          }
        } else {
          outputsSource = '';
          // Log the raw server error for diagnostics; show the user a
          // friendly message (the raw text includes URLs, TCP details, etc.).
          if (res?.error) console.error('[LEDStripWizard] outputs fetch failed:', res.error);
          outputsError = 'Sorry, couldn\u2019t connect to the WLED controller.';
        }
      })
      .catch(() => {
        if (!cancelled) outputsError = 'could not read the controller outputs';
      })
      .finally(() => {
        if (!cancelled) loadingOutputs = false;
      });
    return () => {
      cancelled = true;
    };
  });
</script>

<div class="step-content">
  <h4>Select the Controller &amp; Output</h4>
  <p class="step-description">Choose the controller that drives this container's LED strip, then the output the strip is wired to. Use the Identify buttons to light each one and match it to the physical strip.</p>

  {#if loadingControllers}
    <div class="loading-state loading-state--ledstrip-wizard">Loading controllers...</div>
  {:else if controllers.length === 0}
    <div class="empty-state empty-state--ledstrip-wizard">
      <p>No WLED controllers in your library yet.</p>
      <button class="btn btn--ledstrip-wizard btn-secondary btn-secondary--ledstrip-wizard" onclick={onScanNetwork}>Scan Network</button>
    </div>
  {:else}
    <div class="controller-list">
      {#each controllers as controller (controller.controller_uuid)}
        {@const isSelected = selectedControllerUUID === controller.controller_uuid}
        <div
          class="controller-card controller-card--ledstrip-wizard"
          class:selected={isSelected}
          onclick={() => onPickController(controller.controller_uuid)}
        >
          <div class="controller-card-top">
            <div class="controller-info">
              <h5>{controller.name || 'Unnamed Controller'}</h5>
              <p class="controller-ip">{controller.lan_url}</p>
            </div>
            <div class="controller-status">
              {#if isConnected(controller)}
                <span class="status-dot connected"></span>
                <span>Connected</span>
              {:else}
                <span class="status-dot disconnected"></span>
                <span>Offline</span>
              {/if}
            </div>
            <!-- Countless: the run holds until [Next] (the button's
                 unmount stops it) — a server backstop covers a dead
                 browser. -->
            <WLEDIdentifyButton
              controllerUuid={controller.controller_uuid}
              output={-1}
              buttonClass="lszw-identify-all"
              countless
            />
          </div>

          {#if isSelected && outputs.length > 1}
            <div class="output-tiles">
              {#each outputs as output (output.index)}
                {@const tileSelected = selectedOutputIndex === output.index}
                <div
                  class="output-tile"
                  class:selected={tileSelected}
                  class:dimmed={!output.addressable}
                  title={output.addressable ? 'Select this output' : 'Non-addressable output — cannot take an LED mapping'}
                  onclick={output.addressable ? () => onPickOutput(output.index) : undefined}
                >
                  <span class="output-label">{output.label || 'Output ' + (output.index + 1)}</span>
                  <span class="output-type">LED type: {output.type_name}</span>
                  <span class="output-px">{output.pixel_start}–{output.pixel_start + Math.max(output.pixel_len - 1, 0)} ({output.pixel_len}px)</span>
                  {#if !output.addressable}
                    <span class="output-flag">non-addressable</span>
                  {/if}
                  <WLEDIdentifyButton
                    controllerUuid={controller.controller_uuid}
                    output={output.index}
                    disabled={!output.addressable || !tileSelected}
                    buttonClass="lszw-identify"
                    countless
                  />
                </div>
              {/each}
            </div>
          {/if}

          {#if isSelected && outputsSource === 'snapshot'}
            <p class="snapshot-note">Couldn't reach the controller — showing its saved configuration.</p>
          {/if}
          {#if isSelected && outputsError}
            <p class="outputs-error" role="alert">{outputsError}</p>
          {/if}
        </div>
      {/each}
    </div>
  {/if}
</div>
