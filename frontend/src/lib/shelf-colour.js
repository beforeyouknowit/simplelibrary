// Shelf canvas colour helpers for the all-shelves (aggregate) Shelves canvas.
//
// The new Shelves canvas renders each shelf body in the shelf's own hex colour
// (full opacity) and each container slot in a contrast-shifted version of that
// same colour, so slots read as slightly lighter or darker "recesses" in the
// furniture. The ContainerDetail modal keeps the old blue/orange scheme; this
// module is only used by the Shelves canvas.
//
// Konva canvas colours are JS-side (exempt from the CSS-token discipline).

import {
  hexToRgb,
  rgbToHsb,
  hsbToRgb,
  rgbToHex,
  activeColourScheme,
} from './spine-colour.js';

// The canonical default shelf body colour (mirrors models.DefaultShelfFillColour
// on the Go side) — a neutral light gray matching the pre-aggregate canvas.
export const DEFAULT_SHELF_COLOUR = '#F5F5F5';

// WCAG relative luminance of the slot colour below this is "dark" → the slot
// shifts LIGHTER (above it the slot shifts darker). Same threshold family as
// the spine-text recolouring logic in spine-colour.js.
export const LUMINANCE_THRESHOLD = 0.5;

// Dark shelves: slots lighten by this many HSB brightness POINTS (clamped at
// 100) — an absolute shift, so a near-black shelf gets clearly lighter slots.
export const DARK_SHELF_LIGHTEN_POINTS = 30;

// Light shelves: slots keep hue/saturation but drop to 80% of their current
// brightness (a proportional dim → "slightly darker").
export const LIGHT_SHELF_BRIGHTNESS_FRACTION = 0.8;

// Text fills drawn ON TOP of a slot (container IDs). Konva cannot use CSS
// custom properties, so these are constants; they contrast with either the
// lightened or the dimmed slot variant.
const SLOT_TEXT_LIGHT = '#f1f1f1';
const SLOT_TEXT_DARK = '#424e5a';

/**
 * WCAG relative luminance of a hex colour, in [0, 1].
 * Returns 1 for unparseable input so callers fail safe to "light" treatment.
 */
export function hexLuminance(hex) {
  const rgb = hexToRgb(hex);
  if (!rgb) return 1;
  const chan = (v) => {
    const c = v / 255;
    return c <= 0.03928 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4);
  };
  return 0.2126 * chan(rgb.r) + 0.7152 * chan(rgb.g) + 0.0722 * chan(rgb.b);
}

/**
 * Fill for a container slot on a shelf with the given body colour.
 *
 *   dark shelf  (luminance < threshold) → brightness +30 points (lighter slots)
 *   light shelf (luminance >= threshold)→ brightness × 0.8 (darker slots)
 *
 * Hue and saturation are preserved. Invalid/missing input falls back to
 * DEFAULT_SHELF_COLOUR. Returns a "#rrggbb" hex string.
 */
export function shelfSlotColour(shelfHex) {
  const source = hexToRgb(shelfHex) ? shelfHex : DEFAULT_SHELF_COLOUR;
  const { h, s, b } = rgbToHsb(hexToRgb(source));
  let targetB;
  if (hexLuminance(source) < LUMINANCE_THRESHOLD) {
    targetB = Math.min(100, b + DARK_SHELF_LIGHTEN_POINTS);
  } else {
    targetB = b * LIGHT_SHELF_BRIGHTNESS_FRACTION;
  }
  const out = hsbToRgb({ h, s, b: targetB });
  return rgbToHex(out.r, out.g, out.b);
}

/**
 * Text fill for labels drawn on top of a slot rect (container IDs): light
 * text on dark slots, dark text on light slots (minimum-contrast rule, the
 * same approach the spine-text recolouring uses).
 */
export function slotLabelFill(slotHex) {
  return hexLuminance(slotHex) < LUMINANCE_THRESHOLD ? SLOT_TEXT_LIGHT : SLOT_TEXT_DARK;
}

/**
 * Stroke for the shelf body outline: a scheme-aware edge that stays visible
 * whether the shelf is dark or light and the canvas scheme is the opposite
 * (e.g. a white shelf on the dark canvas).
 */
export function shelfOutlineStroke(scheme = activeColourScheme()) {
  return scheme === 'light' ? 'rgba(0, 0, 0, 0.55)' : 'rgba(255, 255, 255, 0.35)';
}
