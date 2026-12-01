<!-- WLEDIdentifyButton — the reusable "press to identify" button for a WLED
     controller, or one of its declared outputs (output -1 = the whole
     device). Each press animates a temporary segment in a RANDOM hue with a
     two-brightness pulse (the vendor build drops palette fields, so the look
     is brightness-driven — a hue at full + half brightness — not a palette);
     the button's outline + swatch echo that hue, so the user can match the
     physical strip to the right button even across several.

     Re-pressing while a run is playing STOPS it (a toggle); the run's stop
     sequence (fade + neutral resting state + temp-segment removal) then
     completes on the server. With `countless`, the run HOLDS — no auto-stop,
     no countdown (a server-side backstop covers a dead browser) — and a
     committed change of `pixelStart`/`pixelEnd` while it plays re-fires it
     on the new range with the same hue (direct visual feedback of where the
     range now sits on the physical strip). A crossed or out-of-space range
     is a mid-edit partial: the run holds on the last valid range instead of
     arming it (the host's fit corrects the anchors first). With `autoStart`
     the run fires once on mount (no press) and a manual stop is respected
     (no re-fire). Shared by the Adopt & Configure modal and the LED strip
     wizard. -->
<script>
  import './WLEDIdentifyButton.css';
  import { onMount } from 'svelte';
  import { identifyWLEDController, stopIdentifyLEDController } from '../lib/api.js';

  let {
    controllerUuid = '', // an adopted controller (uuid-based identify)
    lanUrl = '',         // or an address directly (pre-adopt identify)
    output = -1,         // -1 = the whole device; >= 0 = one declared output
    label = 'Identify',
    // Timed runs: the animation plays this long, then stops itself.
    durationSecs = 15,
    // "Countless" runs (the LED wizard): the animation HOLDS — no auto-stop,
    // no seconds countdown. The host stops it (step exit / close / save)
    // via the button's unmount, or the user re-presses; a server-side
    // backstop keeps a dead browser from leaving the strip lit.
    countless = false,
    // An optional 1-based sub-range WITHIN the output (the wizard's range
    // step passes its live values): the run lights only that range, and a
    // committed change while it plays re-fires it on the new range.
    // 0 = no range → the whole targeted output / device.
    pixelStart = 0,
    pixelEnd = 0,
    // The output's pixel space (the wizard passes its maxPixels): a range
    // that has crossed, or walked outside this space, is a mid-edit
    // partial — the host's fit will correct it, so the run holds instead
    // of arming it. 0 = unknown (the adopt modal) — no range validation.
    maxPixels = 0,
    // Fire once, automatically, when a valid target first becomes available
    // (the wizard's range step — the identify IS the range tool's visual
    // feedback, so it shouldn't wait for a second press).
    autoStart = false,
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

  let lastHue = $state(null);   // the most recent hue — the min-separation baseline
  let activeHue = $state(null); // the hue of the in-flight run — the outline + swatch echo
  let running = $state(false);  // the animation is (physically) in flight
  let pressing = $state(false); // a start / re-fire request is in flight
  let countdown = $state(0);
  let error = $state('');

  let seq = 0;        // generation guard: a superseded response never lands
  let pressAt = 0;    // the 100 ms debounce stamp
  let tick = null;    // the 1 s countdown interval (timed runs only)
  let rearm = null;   // the range-change re-fire debounce timer
  let sentRange = { start: 0, end: 0 }; // the range the in-flight run covers

  // A present-but-invalid range: non-finite, crossed (start after end), or
  // outside the output's pixel space. A number-field keystroke emits these
  // briefly (entering "60" passes through "6"; the host's fit settles them
  // after its quiet window); arming the device with one would fail — and
  // kill the held run — for no reason.
  function rangeIsInvalid() {
    if (pixelStart < 1 && pixelEnd < 1) return false; // no range = whole output
    if (!Number.isFinite(pixelStart) || !Number.isFinite(pixelEnd)) return true;
    if (pixelStart > pixelEnd) return true;
    if (maxPixels > 0 && (pixelStart < 1 || pixelEnd > maxPixels)) return true;
    return false;
  }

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
  // colour-int format the c1 slot takes).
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

  function requestPayload(hue, range) {
    const payload = {
      ...target,
      output,
      // The identify hue (the swatch echoes it): the run pulses in it.
      c1: hsbToInt(hue, 100, 100),
      // 0 = hold (countless): the run persists until the stop endpoint;
      // otherwise the fixed length the UI counts down.
      duration_secs: countless ? 0 : durationSecs,
    };
    // The pixel fields are 1-based sub-ranges within the targeted output.
    // They must be omitted entirely when no range is given — the server
    // treats absence as "the whole output" and rejects 0 as malformed,
    // so a zero default must never ride along.
    if (range.start >= 1 && range.end >= 1) {
      payload.pixel_start = range.start;
      payload.pixel_end = range.end;
    }
    return payload;
  }

  // Start (or re-fire) a run in `hue` over `range`.
  async function arm(hue, range) {
    const mySeq = ++seq;
    pressing = true;
    error = '';
    sentRange = range;

    const res = await identifyWLEDController(requestPayload(hue, range));

    if (mySeq !== seq) return; // a newer press / re-fire superseded this one
    pressing = false;

    if (res?.success && res.status === 200) {
      activeHue = hue;
      running = true;
      onRunningChange?.(true);
      if (countless) {
        // A held run shows no countdown — it plays until stopped.
        countdown = 0;
        stopTick();
      } else {
        const secs = Math.max(1, Math.round(Number(res.data?.duration) || durationSecs));
        countdown = secs;
        stopTick();
        tick = setInterval(() => {
          countdown -= 1;
          if (countdown <= 0) {
            stopTick();
            running = false;
            countdown = 0;
            activeHue = null;
            onRunningChange?.(false);
          }
        }, 1000);
      }
    } else {
      if (running) {
        // A re-fire failed after the old run was superseded: the backend
        // stopped the old one and the new one never started — reset.
        running = false;
        countdown = 0;
        activeHue = null;
        onRunningChange?.(false);
      }
      error = res?.error || 'could not start the identify animation';
    }
  }

  // Stop the in-flight run (the re-press toggle, and the unmount path).
  async function stop() {
    if (!running && !pressing) return;
    const mySeq = ++seq; // invalidate any in-flight arm / re-fire
    stopTick();
    await stopIdentifyLEDController({ ...target, output }).catch(() => {});
    if (mySeq !== seq) return; // a newer press won the race; its state rules
    running = false;
    pressing = false;
    countdown = 0;
    activeHue = null;
    sentRange = { start: 0, end: 0 };
    onRunningChange?.(false);
  }

  // Start a fresh run in a new random hue over the current range (the shared
  // tail of press() and the auto-start effect below).
  async function fireNow() {
    if (rangeIsInvalid()) {
      // A mid-edit partial (a crossed or out-of-space range): don't arm the
      // device with it — the host's fit corrects the anchors, and a held run
      // then re-fires on the corrected range.
      error = 'the selected range is not valid yet — adjust the anchors first';
      return;
    }
    const hue = nextHue();
    lastHue = hue;
    activeHue = hue; // show the swatch while the start request is in flight
    await arm(hue, { start: pixelStart, end: pixelEnd });
  }

  async function press() {
    if (disabled) return;
    if (Date.now() - pressAt < 100) return; // debounce a double-click
    pressAt = Date.now();

    if (running || pressing) {
      await stop(); // re-press = toggle off
      return;
    }

    await fireNow();
  }

  // `autoStart`: fire once, on the first tick that has a valid target and no
  // run in flight — the wizard's range step shouldn't wait for a second
  // press, the identify is the tool's visual feedback. One fire per mount:
  // a manual stop is respected (the flag never resets), and the range-change
  // re-fire above covers the rest while it plays.
  let autoFired = $state(false);
  $effect(() => {
    if (!autoStart || autoFired || disabled) return;
    if (!controllerUuid && !lanUrl) return; // no target → nothing to identify
    autoFired = true;
    fireNow(); // unawaited: arm() drives the button state; unmount stops it
  });

  // While a held run is playing, a committed range change (a drag, a typed
  // value, or the [Horizontal swap]) re-fires the run on the NEW range with
  // the same hue — direct visual feedback of where the range now sits.
  // Debounced: slider drags emit continuously, so the last committed value
  // wins.
  $effect(() => {
    const start = pixelStart;
    const end = pixelEnd;
    const max = maxPixels;
    if (!running || !countless) return;
    if (start === 0 && end === 0) return; // no range props (step-1 buttons)
    if (start === sentRange.start && end === sentRange.end) return;
    if (rearm) clearTimeout(rearm);
    const invalid =
      !Number.isFinite(start) ||
      !Number.isFinite(end) ||
      start > end ||
      (max > 0 && (start < 1 || end > max));
    if (invalid) {
      // A mid-edit partial (a crossed or out-of-space range): keep the last
      // valid run playing — the host's fit corrects the anchors, and the
      // corrected value re-fires through this same effect.
      rearm = null;
      return;
    }
    rearm = setTimeout(() => {
      rearm = null;
      const hue = activeHue ?? lastHue ?? 0;
      arm(hue, { start, end });
    }, 300);
  });

  // If the host unmounts while a run is in flight (a step change or the
  // modal closed), stop it: the temporary segment is removed and the box
  // returns to its neutral resting state. Works for uuid AND address-only
  // targets (the stop endpoint resolves both server-side).
  onMount(() => {
    return () => {
      stopTick();
      if (rearm) clearTimeout(rearm);
      if (running || pressing) {
        stopIdentifyLEDController({ ...target, output }).catch(() => {});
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
  title={running ? 'Press again to stop' : undefined}
  onclick={press}
>
  {#if activeHue !== null}
    <span
      class="identify-swatch"
      style={`background: repeating-linear-gradient(90deg, hsl(${activeHue} 100% 50%) 0 10px, hsl(${activeHue} 100% 25%) 10px 20px);`}
      aria-hidden="true"
    ></span>
  {/if}
  {#if pressing && !running}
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
