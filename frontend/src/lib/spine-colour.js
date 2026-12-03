// Spine colour helpers for Konva canvas book rendering.
//
// The backend provides each book's raw average cover colour
// (`book.spine_colour`, a hex string like "#a1b2c3"). These helpers adapt that
// value to the active colour scheme so the spine fill stays readable, and fall
// back to a neutral theme gray when the book has no usable cover.
//
// Intentionally component-free: any Konva canvas that draws book spines
// (container details modal, shelves canvas, ...) should import from here.
//
// Konva canvas colours are JS-side (exempt from the CSS-token discipline), but
// the neutral fallback gray is read from the --color-spine-neutral token in
// colour-schemes.css so it stays in one adjustable place.

// Mirrors --color-schemes.css: --color-spine-neutral. Used when the token
// cannot be read (e.g. in unit tests, where no stylesheet is applied).
export const NEUTRAL_SPINE_FALLBACK = '#6b7280';
const NEUTRAL_TOKEN = '--color-spine-neutral';

// Adjusted brightness below this → black text would be unreadable; use white.
const B_LEGIBILITY_THRESHOLD = 40;

// The active colour scheme, from the source of truth:
// <html data-theme> ("light" / "dark"), defaulting to "dark".
export function activeColourScheme() {
  const theme = document.documentElement?.dataset?.theme;
  return theme === 'light' ? 'light' : 'dark';
}

// Parse a "#rrggbb" (or "#rgb") hex string. Returns { r, g, b } or null.
export function hexToRgb(hex) {
  if (typeof hex !== 'string') return null;
  let h = hex.trim();
  if (h.startsWith('#')) h = h.slice(1);
  if (h.length === 3) h = h.split('').map((c) => c + c).join('');
  if (!/^[0-9a-fA-F]{6}$/.test(h)) return null;
  return {
    r: parseInt(h.slice(0, 2), 16),
    g: parseInt(h.slice(2, 4), 16),
    b: parseInt(h.slice(4, 6), 16),
  };
}

export function rgbToHex(r, g, b) {
  const c = (v) =>
    Math.round(Math.max(0, Math.min(255, v)))
      .toString(16)
      .padStart(2, '0');
  return `#${c(r)}${c(g)}${c(b)}`;
}

// HSB with h in [0, 360) and s, b in [0, 100].
export function rgbToHsb({ r, g, b }) {
  const rn = r / 255;
  const gn = g / 255;
  const bn = b / 255;
  const max = Math.max(rn, gn, bn);
  const min = Math.min(rn, gn, bn);
  const delta = max - min;

  let h = 0;
  if (delta !== 0) {
    if (max === rn) h = 60 * (((gn - bn) / delta) % 6);
    else if (max === gn) h = 60 * ((bn - rn) / delta + 2);
    else h = 60 * ((rn - gn) / delta + 4);
  }
  if (h < 0) h += 360;

  const s = max === 0 ? 0 : (delta / max) * 100;
  return { h, s, b: max * 100 };
}

export function hsbToRgb({ h, s, b }) {
  const v = b / 100;
  const c = v * (s / 100);
  const hp = (((h / 60) % 6) + 6) % 6;
  const x = c * (1 - Math.abs((hp % 2) - 1));
  const m = v - c;

  let r, g, bl;
  if (hp < 1) [r, g, bl] = [c, x, 0];
  else if (hp < 2) [r, g, bl] = [x, c, 0];
  else if (hp < 3) [r, g, bl] = [0, c, x];
  else if (hp < 4) [r, g, bl] = [0, x, c];
  else if (hp < 5) [r, g, bl] = [x, 0, c];
  else [r, g, bl] = [c, 0, x];

  return {
    r: (r + m) * 255,
    g: (g + m) * 255,
    b: (bl + m) * 255,
  };
}

// Brightness-adjusted spine fill for the given scheme:
//   light: B × 1.66   dark: B × 0.6
// the result is rounded to a multiple of 10 and clamped to [0, 100].
// Returns { hex, b } or null when the input is not a usable hex colour.
export function adjustedSpineFill(spineColour, scheme = activeColourScheme()) {
  const rgb = hexToRgb(spineColour);
  if (!rgb) return null;
  const { h, s, b } = rgbToHsb(rgb);
  const factor = scheme === 'light' ? 1.66 : 0.6;
  const adjusted = Math.min(100, Math.round((b * factor) / 10) * 10);
  const out = hsbToRgb({ h, s, b: adjusted });
  return { hex: rgbToHex(out.r, out.g, out.b), b: adjusted };
}

// Neutral fallback fill: the --color-spine-neutral token when resolvable
// (browser), otherwise the hard-coded mirror of it.
export function neutralSpineFill() {
  try {
    const value = getComputedStyle(document.documentElement)
      .getPropertyValue(NEUTRAL_TOKEN)
      .trim();
    if (value) return value;
  } catch {
    // Non-browser environment (unit tests) — fall through to the constant.
  }
  return NEUTRAL_SPINE_FALLBACK;
}

// Final palette for one book's spine on a Konva canvas:
//   - usable spine_colour → theme-adjusted fill; black text in the light
//     scheme, white in the dark (plus a legibility guard that keeps white
//     text whenever the adjusted fill is dark).
//   - no / invalid / re-downloading cover → neutral gray fill, white text.
export function spinePalette(book, scheme = activeColourScheme()) {
  const adjusted = book && book.spine_colour ? adjustedSpineFill(book.spine_colour, scheme) : null;
  if (!adjusted) {
    return { fill: neutralSpineFill(), textFill: '#ffffff', isNeutral: true };
  }

  let textFill = '#ffffff';
  if (scheme === 'light' && adjusted.b >= B_LEGIBILITY_THRESHOLD) {
    textFill = '#000000';
  }
  return { fill: adjusted.hex, textFill, isNeutral: false };
}

// Thin outline around each book-spine rect: a spine whose cover colour is
// close to the container/shelf fill (e.g. pale blue) is otherwise nearly
// invisible. One width constant + one theme-aware colour is the single knob
// the improved-contrast setting (v2 ticket 62) scales up to a 2px outline.
// strokeScaleEnabled:false keeps it a constant on-screen pixel width
// regardless of the canvas' zoom scale.
export const SPINE_OUTLINE_WIDTH = 0.5;
export function spineOutline(scheme = activeColourScheme()) {
  return {
    stroke: scheme === 'light' ? 'rgba(15, 23, 42, 0.45)' : 'rgba(255, 255, 255, 0.25)',
    strokeWidth: SPINE_OUTLINE_WIDTH,
    strokeScaleEnabled: false,
  };
}

// Status-indicator colours for the small rounded rect drawn inside a book's
// spine rect (bottom-anchored). Read from the --color-spine-status-* tokens in
// colour-schemes.css so they stay in one adjustable place, with hard-coded
// mirrors for environments where the stylesheet isn't applied (unit tests).
const STATUS_TOKENS = {
  locating: ['--color-spine-status-locating', '#FFD500'],
  missing: ['--color-spine-status-missing', '#BF0000'],
  override: ['--color-spine-status-override', '#BF5000'],
  // The held "highlight available" light, split by flow context (ticket 74):
  // suggestion = fit-suggestion candidates, return = the return-confirmation
  // / inbox destination. Each mirrors its persisted setting's default, so a
  // spine/strip and its LED always match within a flow.
  heldReturn: ['--color-spine-status-held-return', '#00FF66'],
  heldSuggestion: ['--color-spine-status-held-suggestion', '#00FF66'],
};

// The two held-highlight contexts (mirrors the backend's HeldContext* values).
export const HELD_CONTEXT_SUGGESTION = 'suggestion';
export const HELD_CONTEXT_RETURN = 'return';

// Read one status colour from the CSS tokens (with hard-coded mirrors for
// non-browser environments, where no stylesheet is applied).
function statusTokenColour(key) {
  const [token, fallback] = STATUS_TOKENS[key];
  try {
    const value = getComputedStyle(document.documentElement).getPropertyValue(token).trim();
    if (value) return value;
  } catch {
    // Non-browser environment (unit tests) — fall through to the constant.
  }
  return fallback;
}

// Resolve the status-indicator colours from the persisted WLED settings
// (GET /api/settings → data.wled: color_locate also drives the locating state).
// Missing/empty values fall back to the --color-spine-status-* CSS tokens, so
// the canvas keeps working before or without a settings fetch.
export function statusColoursFromSettings(wled) {
  const resolve = (key, value) => (value ? value : statusTokenColour(key));
  return {
    locating: resolve('locating', wled?.color_locate),
    missing: resolve('missing', wled?.color_missing),
    override: resolve('override', wled?.color_override),
    heldReturn: resolve('heldReturn', wled?.color_return),
    // Old backends/settings responses carry no suggestion field — the token
    // (same default) keeps the suggestion flow working unchanged.
    heldSuggestion: resolve('heldSuggestion', wled?.colour_suggested_return),
  };
}

// Resolve the held-highlight fill for a flow context (ticket 74): the
// suggestion colour for suggestion surfaces, the return colour for return
// surfaces. An absent/unknown context is "return" (the pre-split behaviour),
// so canvases that never learn a context keep today's look.
export function heldStatusFill(statusColours, context = HELD_CONTEXT_RETURN) {
  const colours = statusColours || statusColoursFromSettings(null);
  return context === HELD_CONTEXT_SUGGESTION ? colours.heldSuggestion : colours.heldReturn;
}

// Returns the status fill for a book's indicator, or null when no indicator
// should be drawn. Priority: locating (locate animation active) > missing >
// fit override. Only the small indicator rect uses this — the spine fill and
// text keep the palette from spinePalette().
//
// `colours` (from statusColoursFromSettings) takes precedence over the CSS
// tokens, which remain the fallback.
export function spineStatusFill(book, highlightActive = false, colours = null) {
  if (!book) return null;
  let key = null;
  if (highlightActive) key = 'locating';
  else if (book.is_missing) key = 'missing';
  else if (book.fit_override) key = 'override';
  if (!key) return null;

  if (colours && colours[key]) return colours[key];
  return statusTokenColour(key);
}

// Text fill for canvas labels (shelf titles, container labels, measure
// tooltips) that sit on the canvas background: dark text on the light scheme,
// light text on the dark scheme. Konva fills can't use CSS custom properties,
// so the --color-text-heading token is read with hard-coded mirrors of it for
// environments where no stylesheet is applied (unit tests).
const CANVAS_TEXT_TOKEN = '--color-text-heading';
const CANVAS_TEXT_FALLBACK = { light: '#424e5a', dark: '#f1f1f1' };

export function canvasTextFill(scheme = activeColourScheme()) {
  try {
    const value = getComputedStyle(document.documentElement)
      .getPropertyValue(CANVAS_TEXT_TOKEN)
      .trim();
    if (value) return value;
  } catch {
    // Non-browser environment (unit tests) — fall through to the constant.
  }
  return CANVAS_TEXT_FALLBACK[scheme] || CANVAS_TEXT_FALLBACK.dark;
}

// Halo colour behind canvas text (Konva Text `stroke` outline): the canvas
// background token (--color-bg-inset, mirrors the .canvas-area background),
// with hard-coded mirrors for non-browser environments.
const CANVAS_HALO_TOKEN = '--color-bg-inset';
const CANVAS_HALO_FALLBACK = { light: '#f8f9fa', dark: '#242b33' };

export function canvasTextHalo(scheme = activeColourScheme()) {
  try {
    const value = getComputedStyle(document.documentElement)
      .getPropertyValue(CANVAS_HALO_TOKEN)
      .trim();
    if (value) return value;
  } catch {
    // Non-browser environment (unit tests) — fall through to the constant.
  }
  return CANVAS_HALO_FALLBACK[scheme] || CANVAS_HALO_FALLBACK.dark;
}

// Geometry for the status-indicator band inside a spine rect (all in px).
// A fixed-height band is reserved at the spine's bottom edge; the indicator
// rect is centred inside it — a ~14px-tall rect in the default 20px band —
// with a 3px inset from the spine's left/right/bottom edges. Very thin
// spines scale the insets down so the indicator never inverts. Returns null
// when the spine is too short to host the band.
export function statusBandGeometry(wPx, hPx, bandH = 20) {
  if (hPx < bandH + 6) return null; // too short — skip the indicator
  const inset = Math.min(3, wPx / 2, (hPx - bandH) / 2);
  const indicatorH = Math.max(2, Math.min(bandH - inset * 2, hPx - inset * 2));
  const indicatorW = Math.max(1, wPx - inset * 2);
  return {
    x: inset,
    y: hPx - inset - indicatorH,
    width: indicatorW,
    height: indicatorH,
    cornerRadius: Math.min(3, indicatorW / 2, indicatorH / 2),
  };
}
