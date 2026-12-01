// Shared LED-strip geometry — the single source of truth for how a strip
// SIZES (the length ↔ pitch ↔ count ↔ density model) and where it LANDS
// (the dock rule against a named edge of a container rect).
//
// Sizing (ticket 70, D1–D5 — "one model instead of three"): the user enters
// three things — the pixel range, the strip length, and the spec's pixels
// per metre. The PIXEL PITCH is a read-only derivation from that model,
// never an independent input: a confirmed px/m implies the physical pitch
// (1000 ÷ px/m) and wins; the stored pitch is consulted only when px/m is
// unset; the 10 mm default is the last resort. Every canvas and the Edit
// modal consume the three functions below instead of keeping their own
// precedence chain (a stale stored pitch self-heals on read, zero migration).
//
// Docking: the strip is physically attached to the container, so it docks
// FLUSH with the edge (no gap) and centres along it: top/bottom use the
// horizontal centre, left/right the vertical centre. A strip longer than the
// edge overhangs symmetrically (it stays centred) rather than clumping to a
// corner.
//
// Used by the Shelves canvas (ShelvesCanvas.svelte), the container canvas
// (ContainerCanvas.svelte), the wizard and the Edit modal; any future Konva
// canvas that draws containers + strips should use this too. All values are
// mm (canvas units relative to the container rect's top-left for docking).

export const LED_EDGES = ['top', 'bottom', 'left', 'right'];

export function isEdgePosition(position) {
  return LED_EDGES.includes(position);
}

// The app's layout vocabulary (see ContainerCanvas's direction-vector code):
// 'horizontal', 'horizontal-lefttoright', 'horizontal-righttoleft',
// 'vertical-toptobottom', 'vertical-bottomtotop'. All three horizontal
// variants (plus the legacy bare 'horizontal') have a HORIZONTAL long axis;
// a missing/empty layout defaults to horizontal, and any other unknown value
// is treated as vertical — matching the historical helper in ContainerCanvas.
export function isHorizontalLayout(layout) {
  if (!layout) return true;
  return (
    layout === 'horizontal' ||
    layout === 'horizontal-lefttoright' ||
    layout === 'horizontal-righttoleft'
  );
}

/**
 * Origin of a strip docked to `position`.
 *
 * @param {string} position  'top' | 'bottom' | 'left' | 'right', or any
 *   other value (a "custom" position) — the strip then centres in the box.
 * @param {number} containerW  Container rect width in canvas px.
 * @param {number} containerH  Container rect height in canvas px.
 * @param {number} stripW  Strip body width in canvas px.
 * @param {number} stripH  Strip body height in canvas px.
 * @returns {{x: number, y: number}} Top-left origin of the strip.
 */
export function dockedStripOrigin(position, containerW, containerH, stripW, stripH) {
  if (position === 'top') {
    return { x: (containerW - stripW) / 2, y: 0 };
  }
  if (position === 'bottom') {
    return { x: (containerW - stripW) / 2, y: containerH - stripH };
  }
  if (position === 'left') {
    return { x: 0, y: (containerH - stripH) / 2 };
  }
  if (position === 'right') {
    return { x: containerW - stripW, y: (containerH - stripH) / 2 };
  }
  // Custom: centred in the container.
  return { x: (containerW - stripW) / 2, y: (containerH - stripH) / 2 };
}

// ---------------------------------------------------------------------------
// Strip dimensioning — the one model (ticket 70).
//
// The mapping object shape (frontend casing; the API returns these fields):
//   pixel_start / pixel_end  0-based inclusive range on the device
//   px_per_m                 the confirmed SPEC addressable pixels per metre
//                            (the wizard's Strip Ratio step); 0/absent = unset
//   pixel_pitch_mm           the stored pitch (mm per virtual pixel)
//   strip_length_mm          the user-confirmed physical strip length (mm)
// ---------------------------------------------------------------------------

// The drawing default: mappings with no confirmed density and no stored
// pitch are drawn at 10 mm per pixel (the historical canvas constant).
export const DEFAULT_PITCH_MM = 10;

// The pixel span a mapping addresses, clamped at 0 for invalid/missing
// ranges (an invalid range draws an empty strip, same as before).
function pixelRange(m) {
  const s = Number(m.pixel_start);
  const e = Number(m.pixel_end);
  if (!Number.isFinite(s) || !Number.isFinite(e) || s > e) return 0;
  return e - s + 1;
}

/**
 * The strip's effective pixel pitch in mm (the read-only derivation).
 *
 * Precedence (the source-of-truth rule): a confirmed px/m implies the
 * physical pitch (1000 ÷ px/m) and wins; else the stored pitch; else the
 * 10 mm default.
 *
 * @param {{px_per_m?: number, pixel_pitch_mm?: number}} m  a mapping (or a
 *   draft carrying the same fields)
 * @returns {number} mm per virtual pixel
 */
export function stripPitchMM(m) {
  const pxPerM = Number(m.px_per_m) || 0;
  if (pxPerM > 0) return 1000 / pxPerM;
  const stored = Number(m.pixel_pitch_mm) || 0;
  return stored > 0 ? stored : DEFAULT_PITCH_MM;
}

/**
 * The strip body length in mm. A user-confirmed strip_length_mm wins
 * outright; otherwise the pixel span × the effective pitch.
 *
 * @param {object} m  a mapping
 * @returns {number} mm
 */
export function stripBodyMM(m) {
  const saved = Number(m.strip_length_mm) || 0;
  if (saved > 0) return saved;
  return pixelRange(m) * stripPitchMM(m);
}

/**
 * The number of pixel dots the canvas draws along the body.
 *
 * A confirmed px/m draws the virtual (addressable) pixels the body holds —
 * a 100 mm body at 144 px/m draws 14 dots, never a solid bar; mappings
 * without a density keep the historical one-dot-per-range-pixel behaviour.
 *
 * @param {object} m  a mapping (needs px_per_m + the range)
 * @param {number} bodyMM  the body length in mm (stripBodyMM(m))
 * @returns {number} dot count (≥ 1 when a density is set; may be 0 for an
 *   invalid range without a density)
 */
export function dotCount(m, bodyMM) {
  const pxPerM = Number(m.px_per_m) || 0;
  if (pxPerM > 0) {
    return Math.max(1, Math.round((bodyMM / 1000) * pxPerM));
  }
  return pixelRange(m);
}

// ---------------------------------------------------------------------------
// Canvas-space drawing rules (screen px — the one home for the dot geometry
// so every canvas that draws strips renders them the same way).

/**
 * The radius of one pixel dot, in canvas px.
 *
 * The dot fills its cell (the body's long side ÷ the dot count) minus a 1 px
 * gutter — a tight, even row, like the physical strip's LED elements — but
 * never exceeds the strip's short side (the dots stay inside the body), a 10
 * px chunky cap, or a 1 px visibility floor.
 *
 * @param {number} cellPx  one dot's share of the body's long side (canvas px)
 * @param {number} minDimPx  the strip body's short side (canvas px)
 * @returns {number} dot radius (canvas px)
 */
export function dotRadius(cellPx, minDimPx) {
  const diameter = Math.min(Math.max(cellPx - 1, 1), minDimPx, 10);
  return diameter / 2;
}

/**
 * The strip body clamped to its container — the containment rule shared by
 * the Shelves summary canvas and the ContainerDetail canvas: an oversized
 * strip CLAMPS to the container (it stays centred by the dock rule) rather
 * than overhang it, so the drawing never extends past the container rect.
 *
 * Unit-agnostic (mm or canvas px — whatever the caller's space is): the long
 * side clamps to the container's corresponding side, the thickness to the
 * other side.
 *
 * @param {number} lengthU  the body's long side (container units)
 * @param {number} thickU  the body's short side (container units)
 * @param {number} containerWU  the container's width (container units)
 * @param {number} containerHU  the container's height (container units)
 * @param {boolean} horizontal  true = the long axis is horizontal
 * @returns {{w: number, h: number}} the clamped body size
 */
export function containedStripSize(lengthU, thickU, containerWU, containerHU, horizontal) {
  const w = horizontal ? Math.min(lengthU, containerWU) : Math.min(thickU, containerWU);
  const h = horizontal ? Math.min(thickU, containerHU) : Math.min(lengthU, containerHU);
  return { w, h };
}
