// Form-level helpers for the Edit LED Strip modal. Pure functions and
// constants extracted from the component so the Svelte file stays navigable.

import { isEdgePosition, dockedStripOrigin, stripBodyMM } from './led-geometry.js';

// --- Numeric formatting / parsing ---

export const r2 = (n) => Math.round(n * 100) / 100;

export function parseNum(v) {
  if (v === '' || v === null) return null;
  const n = parseFloat(v);
  return Number.isFinite(n) ? n : NaN;
}

export function numStr(v) {
  return v === 0 || v ? String(v) : '';
}

// A length always reads with at least one trailing decimal.
export function fmtLength(mm) {
  const rounded = Math.round(mm * 100) / 100;
  return Number.isInteger(rounded) ? rounded.toFixed(1) : rounded.toFixed(2);
}

export function estimateLength(start, end, pitch) {
  const s = parseInt(start, 10);
  const e = parseInt(end, 10);
  const p = parseNum(pitch);
  if (Number.isNaN(s) || Number.isNaN(e) || s > e) return null;
  if (p === null || Number.isNaN(p) || p <= 0) return null;
  return fmtLength((e - s + 1) * p);
}

// --- Position ↔ orientation constraint ---

export const ORIENTATIONS = [
  { value: 'horizontal-lefttoright', label: 'Horizontal, left → right' },
  { value: 'horizontal-righttoleft', label: 'Horizontal, right → left' },
  { value: 'vertical-toptobottom', label: 'Vertical, top → bottom' },
  { value: 'vertical-bottomtotop', label: 'Vertical, bottom → top' },
];

export const AXIS_ALIGNED = new Set(ORIENTATIONS.map((o) => o.value));

const HORIZONTAL = ['horizontal-lefttoright', 'horizontal-righttoleft'];
const VERTICAL = ['vertical-toptobottom', 'vertical-bottomtotop'];
const FORWARDED = new Set(['horizontal-lefttoright', 'vertical-toptobottom']);

export function normaliseLayout(layout) {
  if (layout === 'horizontal') return 'horizontal-lefttoright';
  if (layout === 'vertical') return 'vertical-toptobottom';
  return layout || 'horizontal-lefttoright';
}

export function validLayouts(positionValue) {
  if (positionValue === 'left' || positionValue === 'right') return VERTICAL;
  if (positionValue === 'top' || positionValue === 'bottom') return HORIZONTAL;
  return [...HORIZONTAL, ...VERTICAL];
}

export function normaliseForPosition(layoutValue, positionValue) {
  const valid = validLayouts(positionValue);
  if (valid.includes(layoutValue)) return layoutValue;
  if (AXIS_ALIGNED.has(layoutValue)) {
    const forward = FORWARDED.has(layoutValue);
    const match = valid.find((v) => FORWARDED.has(v) === forward);
    if (match) return match;
  }
  return valid[0];
}

// --- Mount offset geometry ---

// The inboard-axis sign per edge (canvas +X = right, +Y = down).
export const EDGE_AXES = {
  top: { x: 1, y: 1 },
  bottom: { x: 1, y: -1 },
  left: { x: 1, y: 1 },
  right: { x: -1, y: 1 },
};

// stored (top-left) → the fields' edge-anchored view. Pure over its args.
export function uiViewFor(v) {
  const { sx, sy, pos, m, width, cW, cH } = v;
  if (!isEdgePosition(pos)) return { x: r2(sx), y: r2(sy) };
  if (sx === 0 && sy === 0) return { x: 0, y: 0 };
  const body = stripBodyMM(m);
  const thickness = parseNum(width) ?? 12;
  const sw = pos === 'left' || pos === 'right' ? thickness : body;
  const sh = pos === 'left' || pos === 'right' ? body : thickness;
  const d = dockedStripOrigin(pos, cW, cH, sw, sh);
  const a = EDGE_AXES[pos];
  return { x: r2(a.x * (sx - d.x)), y: r2(a.y * (sy - d.y)) };
}

export function offsetAnchorHint(position) {
  if (position === 'top') return 'X from the horizontal centre (+ right) · Y from the top edge (+ into the container, − outside it)';
  if (position === 'bottom') return 'X from the horizontal centre (+ right) · Y from the bottom edge (+ into the container, − outside it)';
  if (position === 'left') return 'X from the left edge (+ into the container, − outside it) · Y from the vertical centre (+ down)';
  if (position === 'right') return 'X from the right edge (+ into the container, − outside it) · Y from the vertical centre (+ down)';
  return "From the container's top-left corner (free placement)";
}

// --- Validation ---

export function validateForm({ pixelStart, pixelEnd, stripWidth, stripHeight, stripLength, offsetX, offsetY, ledsPerM, pxPerM, maxPixels }) {
  const s = parseInt(pixelStart, 10);
  const e = parseInt(pixelEnd, 10);
  if (isNaN(s) || s < 0) return 'Sorry, the Pixel Start must be a whole number of 0 or more.';
  if (isNaN(e) || e < 0) return 'Sorry, the Pixel End must be a whole number of 0 or more.';
  if (s > e) return 'Sorry, the Pixel Start must be ≤ Pixel End.';
  if (maxPixels > 0 && e >= maxPixels) {
    return `Sorry, the Pixel End must be below ${maxPixels} — this controller has ${maxPixels} pixels.`;
  }
  for (const [label, raw] of [
    ['Strip Width', stripWidth],
    ['Strip Thickness', stripHeight],
    ['Strip Length', stripLength],
  ]) {
    if (raw === '') continue;
    const n = parseNum(raw);
    if (Number.isNaN(n)) return `${label} must be a number (mm).`;
    if (n < 0) return `${label} must be 0 or more.`;
  }
  for (const [label, raw] of [['Offset X', offsetX], ['Offset Y', offsetY]]) {
    if (raw === '') continue;
    if (Number.isNaN(parseNum(raw))) return `${label} must be a number (mm).`;
  }
  for (const [label, raw] of [
    ['LED count per meter', ledsPerM],
    ['Pixels per meter', pxPerM],
  ]) {
    if (raw === '') continue;
    const n = parseNum(raw);
    if (Number.isNaN(n)) return `${label} must be a number.`;
    if (n < 0) return `${label} must be 0 or more.`;
  }
  return '';
}
