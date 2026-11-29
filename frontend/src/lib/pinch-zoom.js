// Two-finger pinch → zoom conversion for the Shelves canvas (ticket 75).
//
// Mirrors `wheel-zoom.js` as the pure, unit-testable half of the pinch
// gesture: the distance→scale math, the midpoint, and the clamp live here;
// the thin native touch-listener wiring stays in ShelvesCanvas.svelte
// (untestable in jsdom — the field-test checklist covers real-device feel).
//
// The gesture contract (75-D1): one finger = Konva drag-pan (untouched); the
// moment a SECOND finger lands, stage-drag is suspended and the pinch owns
// the gesture — `scale = liveDistance ÷ startDistance × scaleAtPinchStart`,
// re-centred on the fingers' midpoint (generalising the wheel handler's
// pointer-centred re-aim). The first lift ends the pinch and re-arms pan.
//
// Shelves canvas only (75-D3): ContainerCanvas always fits its container
// with no free pan, so it has no pinch problem.

/** Floor/cap of the manual zoom — the same [5%, 1000%] bounds the wheel and
 *  the In/Out step buttons honour. */
export const PINCH_MIN_SCALE = 0.05;
export const PINCH_MAX_SCALE = 10;

/**
 * Euclidean distance in px between two touch points
 * (`{x, y}` in the canvas wrapper's local coordinates).
 *
 * @param {{x: number, y: number}} a
 * @param {{x: number, y: number}} b
 * @returns {number}
 */
export function touchDistance(a, b) {
  return Math.hypot(b.x - a.x, b.y - a.y);
}

/**
 * Midpoint between two touch points.
 *
 * @param {{x: number, y: number}} a
 * @param {{x: number, y: number}} b
 * @returns {{x: number, y: number}}
 */
export function touchMidpoint(a, b) {
  return { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 };
}

/**
 * Clamp a manual zoom scale to the shared [5%, 1000%] bounds. ±∞ clamps to
 * the bound in its direction; NaN (a degenerate input) falls back to the
 * floor.
 *
 * @param {number} s
 * @returns {number}
 */
export function clampPinchScale(s) {
  if (Number.isNaN(s)) return PINCH_MIN_SCALE;
  return Math.max(PINCH_MIN_SCALE, Math.min(PINCH_MAX_SCALE, s));
}

/**
 * The camera scale for a pinch move: the scale at the moment the pinch began,
 * scaled by the finger-distance ratio (live ÷ start) and clamped to the
 * shared bounds. Degenerate inputs keep the (clamped) start scale: a zero
 * start distance (both fingers on one point) makes the first spread the
 * reference, and a non-finite live distance is a no-op rather than a jump.
 *
 * @param {number} startDistance  Fingers' distance when the pinch began (px).
 * @param {number} liveDistance   Fingers' distance now (px).
 * @param {number} scaleAtPinchStart  The camera scale when the pinch began.
 * @returns {number}
 */
export function pinchScale(startDistance, liveDistance, scaleAtPinchStart) {
  if (!(startDistance > 0) || !Number.isFinite(liveDistance)) {
    return clampPinchScale(scaleAtPinchStart);
  }
  return clampPinchScale(scaleAtPinchStart * (liveDistance / startDistance));
}
