<!-- WLEDIdentifyButton — the reusable "press to identify" button for a WLED
     controller, or one of its declared outputs (output -1 = the whole
     device). Each press plays the identify animation in a RANDOM hue with a
     two-brightness band (full-brightness hue + half of the same hue on the
     Rainbow wave), and the button's outline + swatch echo that hue, so the
     user can match the physical strip to the right button even across
     several. Re-pressing while a run is in flight supersedes it (a fresh
     hue, a fresh run — the backend cancels the older run so its fade cannot
     kill the newer one). Shared by the Adopt & Configure modal and the LED
     strip wizard. -->
<script>
  import './WLEDIdentifyButton.css';
  import { onMount } from 'svelte';
  import { identifyWLEDController, stopAllAnimations } from '../lib/api.js';

  let {
    controllerUuid = '', // an adopted controller (uuid-based identify)
    lanUrl = '',         // or an address directly (pre-adopt identify)
    output = -1,         // -1 = the whole device; >= 0 = one declared output
    label = 'Identify',
    durationSecs = 15,
    // "Countless" runs (the LED wizard's range step): the animation keeps
    // playing for the life of the step — no seconds countdown on the button.
    // durationSecs then reads as a SAFETY BACKSTOP for dead browsers (the
    // host stops the run on step exit / close / save via the unmount hook).
    countless = false,
    disabled = false,
    buttonClass = '', // extra class(es) for host-context styling hooks
    errorClass = '',  // extra class(es) for the error line
    onRunningChange = null, // fn(running: boolean) — lets a parent gate other controls
  } = $props();

  // The identify request targets an adopted controller by UUID (the backend
  // resolves its address) or a bare address (the pre-adopt path).
  const target = $derived(
    controllerUuid ? { controller_uuid: controllerUuid } : { lan_url: lanUrl }
  );

  let lastHue = $state(null);  // the most recent hue — the min-separation baseline
  let activeHue = $state(null); // the hue of the last run — the outline + swatch echo
  let running = $state(false);  // the animation is (physically) in flight
  let pressing = $state(false); // the start request is in flight
  let countdown = $state(0);
  let error = $state('');

  let seq = 0;        // generation guard: a superseded response never lands
  let pressAt = 0;    // the 100 ms debounce stamp
  let tick = null;    // the 1 s countdown interval

  // Smallest angle between two hues (0-360) — the separation rule's metric.
  function angularDistance(a, b) {
    const d = Math.abs(a - b) % 360;
    return Math.min(d, 360 - d);
  }

  // A hue at least 60° from the last one: two consecutive identifies must
  // read as clearly different colours on the physical strip.
  function nextHue() {
    let h;
    do {
      h = Math.floor(Math.random() * 360);
    } while (lastHue !== null && angularDistance(h, lastHue) < 60);
    return h;
  }

  // HSB (hue 0-360, saturation/brightness 0-100) → 0xRRGGBB int (the WLED
  // colour-int format the c1/c2 palette slots take).
  function hsbToInt(h, s, b) {
    const S = s / 100;
    const B = b / 100;
    const k = (n) => (n + h / 60) % 6;
    const f = (n) => B * (1 - S * Math.max(0, Math.min(k(n), 4 - k(n), 1)));
    return (Math.round(f(5) * 255) << 16) | (Math.round(f(3) * 255) << 8) | Math.round(f(1) * 255);
  }

  function stopTick() {
    if (tick) {
      clearInterval(tick);
      tick = null;
    }
  }

  async function press() {
    if (disabled || pressing) return;
    if (Date.now() - pressAt < 100) return; // debounce a double-click
    pressAt = Date.now();
    pressing = true;
    error = '';

    const hue = nextHue();
    lastHue = hue;
    activeHue = hue;
    const mySeq = ++seq;

    const res = await identifyWLEDController({
      ...target,
      output,
      effect: 'Rainbow',
      // The two-brightness band: the same hue at full + half brightness on
      // the "Fixed" (two-stop) palette, so the wave reads as ONE hue.
      c1: hsbToInt(hue, 100, 100),
      c2: hsbToInt(hue, 100, 50),
      palette: 2,
      duration_secs: durationSecs,
    });

    if (mySeq !== seq) return; // a newer press superseded this one
    pressing = false;

    if (res?.success && res.status === 200) {
      const secs = Math.max(1, Math.round(Number(res.data?.duration) || durationSecs));
      running = true;
      countdown = secs;
      onRunningChange?.(true);
      stopTick();
      tick = setInterval(() => {
        countdown -= 1;
        if (countdown <= 0) {
          stopTick();
          running = false;
          countdown = 0;
          onRunningChange?.(false);
        }
      }, 1000);
    } else {
      running = false;
      error = res?.error || 'could not start the identify animation';
    }
  }

  // If the host unmounts while a run is in flight (the modal closed), switch
  // the strip off: the 15 s fade would otherwise outlive the UI that started
  // it. Address-only (pre-adopt) runs cannot be stopped via the manager —
  // their fade self-terminates.
  onMount(() => {
    return () => {
      stopTick();
      if (running && controllerUuid) {
        stopAllAnimations(controllerUuid).catch(() => {});
      }
    };
  });
</script>

<button
  class="btn btn-secondary wled-identify-btn {buttonClass}"
  class:active={running || pressing}
  style={activeHue !== null ? `outline: 5px solid hsl(${activeHue} 100% 50% / 0.85); outline-offset: 1px;` : ''}
  disabled={disabled}
  aria-pressed={running || pressing}
  onclick={press}
>
  {#if activeHue !== null}
    <span
      class="identify-swatch"
      style={`background: repeating-linear-gradient(90deg, hsl(${activeHue} 100% 50%) 0 10px, hsl(${activeHue} 100% 25%) 10px 20px);`}
      aria-hidden="true"
    ></span>
  {/if}
  {#if pressing}
    {label}…
  {:else if running}
    {#if countless}
      Identifying…
    {:else}
      Identifying… {countdown}s
    {/if}
  {:else}
    {label}
  {/if}
</button>
{#if error}
  <p class="wled-identify-error {errorClass}" role="alert">{error}</p>
{/if}
