// range-fit.js — the mutual-consistency rule for the wizard's pixel-range
// anchors (1-based, in the output's 1..max space). Shared by the range
// selector (the live fit after an edit) and the save path (a [Save] inside
// the debounce window commits the fitted range, never a partial one).

// The range a completed selection may be: a cleared anchor (NaN) collapses
// to the other, both anchors are held inside 1..max, and a crossed pair
// collapses to a single pixel (Start follows End — the resolution the fit
// has always used). Total and idempotent: running it on already-fitted
// values is a no-op.
export function fittedAnchors(start, end, max) {
  const hi = Math.max(1, max);
  let s = Number.isFinite(start) ? start : 1;
  let e = Number.isFinite(end) ? end : s;
  s = Math.min(Math.max(s, 1), hi);
  e = Math.min(Math.max(e, 1), hi);
  if (s > e) s = e;
  return { s, e };
}
