// Scroll-wheel → zoom conversion, shared by every canvas in the app.
//
// History of the scaling policy:
//
// The original fixed 3%-per-wheel-EVENT zoom was uncontrollable — a small
// wheel movement translated into a huge change of zoom. The cause: one
// physical notch (especially on macOS, where every input device reports a
// BURST of small pixel-delta events) fired a dozen events, each applying a
// FULL 3% step — a single notch jumped the camera 30–70% past the intended
// target. A second revision made each event's zoom PROPORTIONAL to the
// scroll amount (a fraction of one full step, the fraction being the
// normalised delta ÷ WHEEL_ZOOM_PIXELS_PER_STEP).
//
// The pure proportionality was too sluggish and slow, so the current policy
// sits HALF-WAY between it and the original. Each event therefore moves
// between HALF a step (a tiny delta) and a FULL step (a large one): in log
// space that is the midpoint of the two behaviours, so a burst of small
// events (one macOS notch) covers roughly half of what the original
// fixed-step zoom covered — and a single large event still moves exactly one
// 3% step, the way a normal mouse expects. Zoom is a function of how far you
// scrolled (× the step), not how many events fired; a single huge delta
// clamps to one full step so a fast flick can never jump the camera.
//
// Delta normalisation follows the WheelEvent `deltaMode`:
//   0 (pixels — macOS) — used as-is;
//   1 (lines — many Windows mice) — 1 line ≈ 33px (a notch is ±3 lines);
//   2 (pages — rare) — 1 page ≈ the viewport height.

/** One full zoom step = 3%. */
export const WHEEL_ZOOM_STEP = 1.03;
/** Scroll distance (normalised pixels) that constitutes one full step. */
export const WHEEL_ZOOM_PIXELS_PER_STEP = 100;

/**
 * The zoom ratio (≥ 1) for one wheel event: between half a step and a full
 * step (see the header), scaled by the event's normalised delta. The caller
 * applies the DIRECTION from `evt.deltaY` (positive = zoom out).
 *
 * @param {?{delta?: number, deltaY?: number, deltaMode?: number}} evt  The raw WheelEvent.
 * @param {number} [viewportHeightPx=600]  Page-size fallback for deltaMode 2.
 * @returns {number}  1 = no movement … WHEEL_ZOOM_STEP = one full step.
 */
export function wheelZoomFactor(evt, viewportHeightPx = 600) {
  if (!evt) return 1;
  const delta = Number(evt.delta ?? evt.deltaY) || 0;
  if (delta === 0) return 1; // no vertical movement (a horizontal scroll)
  let pixels = delta;
  if (evt.deltaMode === 1) pixels = delta * 33; // lines ≈ 33px each
  else if (evt.deltaMode === 2) {
    const page = viewportHeightPx > 0 ? viewportHeightPx : 600;
    pixels = delta * page;
  }
  const fraction = Math.min(1, Math.abs(pixels) / WHEEL_ZOOM_PIXELS_PER_STEP);
  return Math.pow(WHEEL_ZOOM_STEP, (1 + fraction) / 2);
}
