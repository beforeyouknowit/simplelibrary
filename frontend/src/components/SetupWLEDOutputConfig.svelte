<!-- SetupWLEDOutputConfig — the W1c wizard's output-layout fields as a
     self-contained block: LED type, length, mA/LED (+Custom), the live
     power estimate + PSU recommendation, and the save action.

     The parent owns WHICH output it describes (one open at a time) and
     receives onSaved({ note, warn }) after a successful write so it can
     re-read the box, surface a card-level confirmation, and close the
     block. adopt=true (a fresh, not-yet-adopted controller) makes the save
     ALSO adopt the controller into the library — the button reads
     "Save & Adopt Controller".
-->
<script>
  import './SetupWLEDOutputConfig.css';
  import { applyLEDOutput, adoptWLEDController } from '../lib/api.js';

  let {
    types = [],
    output = null,
    controllerUrl = '',
    deviceName = '',
    adopt = false,
    onClose = null,
    onSaved = null,
  } = $props();

  // WLED's own mA/LED presets (the dropdown offers them verbatim; Custom
  // reveals a number entry). 0 = custom.
  const MA_PRESETS = [
    { value: 55, label: '55mA (typ. 5V WS281x)' },
    { value: 35, label: '35mA (eco WS2812)' },
    { value: 30, label: '30mA (typ. 12V)' },
    { value: 12, label: '12mA (WS2815)' },
    { value: 15, label: '15mA (seed/fairy pixels)' },
    { value: 0, label: 'Custom' },
  ];

  let wizType = $state(0); // LED type code
  let wizLen = $state('');
  let wizMA = $state(55);
  let wizCustomMA = $state('');
  let saving = $state(false);
  let saveError = $state('');

  // Prefill from the described output (the W1c wizard's openWizard
  // semantics): the current type if the catalog knows it, the current
  // length, the family's suggested mA. Re-runs when the parent swaps the
  // output in (a post-save re-read lands here too — the parent closes the
  // block on success, so the user's unsaved edits never get clobbered).
  $effect(() => {
    const o = output;
    if (!o) return;
    const inCatalog = types.find((t) => t.code === o.type);
    wizType = inCatalog ? o.type : (types[0]?.code ?? 0);
    wizLen = String(o.pixel_len || '');
    wizMA = inCatalog?.suggested_ma || 55;
    wizCustomMA = '';
    saveError = '';
  });

  const wizLenNum = $derived(Math.max(0, parseInt(wizLen, 10) || 0));
  const wizEffectiveMA = $derived(wizMA === 0 ? (parseInt(wizCustomMA, 10) || 0) : wizMA);
  const wizVoltage = $derived(types.find((t) => t.code === wizType)?.voltage ?? 5);
  const wizWatts = $derived((wizLenNum * wizEffectiveMA * wizVoltage) / 1000);
  const canSave = $derived(!saving && wizLenNum >= 1 && wizEffectiveMA >= 1);

  // The recommended supply: total wattage + 25% margin, rounded UP to the
  // nearest 5W (under 10W) or 10W typical PSU rating (at/over 10W). A plain
  // function called from the template, not a $derived: with a function body
  // in $derived the getter can leak into the render and print its own source
  // where the number belongs (the W1c wizard hit exactly this).
  function wizPsuWatts() {
    if (!(wizWatts > 0)) return 0;
    const target = wizWatts * 1.25;
    return target <= 10 ? Math.ceil(target / 5) * 5 : Math.ceil(target / 10) * 10;
  }

  async function save() {
    if (!canSave || !output) return;
    const len = wizLenNum;
    const ma = wizEffectiveMA;
    saving = true;
    saveError = '';
    const res = await applyLEDOutput({
      url: controllerUrl,
      output_index: output.index,
      type: wizType,
      // Start stays where the device already has this output — the wizard
      // infers it from the current layout (the W1c wizard's rule).
      start: output.pixel_start || 0,
      length: len,
      ma_per_led: ma,
    });
    if (!(res?.success && res.status === 200)) {
      saving = false;
      saveError = res?.error || "Sorry, couldn't write the strip configuration.";
      return;
    }
    let note = 'Saved the strip layout.';
    let warn = false;
    if (adopt) {
      // A fresh controller: the save is also the adoption — confirm the
      // just-written output (the backend re-verifies it against a fresh
      // device read).
      const adoptRes = await adoptWLEDController({
        name: deviceName,
        lan_url: controllerUrl,
        confirmed_outputs: [
          { index: output.index, label: output.label, pixel_start: output.pixel_start, pixel_end: output.pixel_start + len - 1, type: wizType, pixel_len: len },
        ],
      });
      if (adoptRes?.success && adoptRes?.status === 200 && !adoptRes.data?.configure_error) {
        note = `Saved the strip layout and added ${deviceName || 'this controller'} to your library.`;
      } else {
        warn = true;
        note = adoptRes?.data?.configure_error
          ? `Saved the strip layout. The controller was added, but its saved configuration could not be verified: ${adoptRes.data.configure_error}`
          : 'Saved the strip layout, but adding the controller to your library failed — you can adopt it from Settings.';
      }
    }
    saving = false;
    onSaved?.({ note, warn });
  }
</script>

{#if output}
  <div class="swoc">
    <p class="swoc-title">
      {output.label || 'Output ' + (output.index + 1)}
      {#if output.pixel_len === 0} has no LED strip configured yet.
      {:else} — strip layout
      {/if}
    </p>
    {#if output.pixel_len === 0}
      <p class="swoc-hint">
        Please read from the strip's packaging and/or the manufacturer's product info to
        identify your LED strip type and length.
      </p>
    {/if}
    <div class="swoc-grid">
      <label class="swoc-field">LED type
        <select
          bind:value={wizType}
          onchange={() => {
            wizType = Number(wizType);
            const suggested = types.find((t) => t.code === wizType)?.suggested_ma;
            if (suggested) wizMA = suggested;
          }}
        >
          {#each types as t (t.code)}
            <option value={t.code}>{t.name}</option>
          {/each}
          {#if !types.some((t) => t.code === wizType)}
            <option value={wizType}>Current: {output.type_name || `Type ${wizType}`}</option>
          {/if}
        </select>
      </label>
      <label class="swoc-field">Length (pixels)
        <input id="sws-config-len" type="number" min="1" bind:value={wizLen} />
      </label>
      <label class="swoc-field">mA per LED
        <select bind:value={wizMA} onchange={() => (wizMA = Number(wizMA))}>
          {#each MA_PRESETS as p (p.value)}
            <option value={p.value}>{p.label}</option>
          {/each}
        </select>
      </label>
      {#if wizMA === 0}
        <label class="swoc-field">Custom (mA)
          <input type="number" min="1" max="255" bind:value={wizCustomMA} />
        </label>
      {/if}
    </div>
    {#if wizWatts > 0}
      <p class="swoc-power">
        Estimated max power draw: <strong>{wizWatts.toFixed(1)} W</strong> ({wizLenNum} px × {wizEffectiveMA} mA @ {wizVoltage}V)
      </p>
      {#if wizWatts > 10}
        <p class="swoc-power">
          Recommended power supply: ≥ {wizPsuWatts()} W @ {wizVoltage}V — consider multiple power injection points along the strip.
        </p>
      {/if}
    {/if}
    {#if saveError}
      <p class="swoc-error" role="alert">{saveError}</p>
    {/if}
    <div class="swoc-actions">
      <button class="btn btn-secondary" onclick={() => onClose?.()} disabled={saving}>Cancel</button>
      <button class="btn btn-success" onclick={save} disabled={!canSave}>
        {saving ? 'Saving…' : adopt ? 'Save & Adopt Controller' : 'Save'}
      </button>
    </div>
  </div>
{/if}
