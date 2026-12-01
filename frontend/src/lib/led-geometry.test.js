import { describe, it, expect } from 'vitest';
import { dockedStripOrigin, isEdgePosition, isHorizontalLayout, LED_EDGES, stripPitchMM, stripBodyMM, dotCount, dotRadius, containedStripSize, DEFAULT_PITCH_MM } from './led-geometry.js';

// A 300×300 container (the C-3 example) with a 12mm-thick strip rendered at
// these canvas-px sizes: 100×12 horizontal, 12×100 vertical.
const CW = 300;
const CH = 300;

describe('isEdgePosition', () => {
  it('accepts exactly the four edge names', () => {
    expect(LED_EDGES).toEqual(['top', 'bottom', 'left', 'right']);
    for (const edge of LED_EDGES) expect(isEdgePosition(edge)).toBe(true);
  });

  it('rejects custom and unknown positions', () => {
    expect(isEdgePosition('custom')).toBe(false);
    expect(isEdgePosition('centre')).toBe(false);
    expect(isEdgePosition(undefined)).toBe(false);
    expect(isEdgePosition('TOP')).toBe(false);
  });
});

describe('dockedStripOrigin — top / bottom', () => {
  it('docks a short strip flush with the top edge, centred horizontally', () => {
    expect(dockedStripOrigin('top', CW, CH, 100, 12)).toEqual({ x: 100, y: 0 });
  });

  it('docks a short strip flush with the bottom edge, centred horizontally', () => {
    expect(dockedStripOrigin('bottom', CW, CH, 100, 12)).toEqual({ x: 100, y: 288 });
  });

  it('overhangs symmetrically when the strip is wider than the edge', () => {
    // 350 px strip in a 300 px container: centred → 25 px past each side.
    expect(dockedStripOrigin('top', CW, CH, 350, 12)).toEqual({ x: -25, y: 0 });
    expect(dockedStripOrigin('bottom', CW, CH, 350, 12)).toEqual({ x: -25, y: 288 });
  });

  it('sits exactly on the edge when the strip spans the full width', () => {
    expect(dockedStripOrigin('top', CW, CH, 300, 12)).toEqual({ x: 0, y: 0 });
  });
});

describe('dockedStripOrigin — left / right', () => {
  it('docks a short strip flush with the left edge, centred vertically', () => {
    expect(dockedStripOrigin('left', CW, CH, 12, 100)).toEqual({ x: 0, y: 100 });
  });

  it('docks a short strip flush with the right edge, centred vertically', () => {
    expect(dockedStripOrigin('right', CW, CH, 12, 100)).toEqual({ x: 288, y: 100 });
  });

  it('overhangs symmetrically when the strip is taller than the edge', () => {
    expect(dockedStripOrigin('left', CW, CH, 12, 350)).toEqual({ x: 0, y: -25 });
    expect(dockedStripOrigin('right', CW, CH, 12, 350)).toEqual({ x: 288, y: -25 });
  });

  it('sits exactly on the edge when the strip spans the full height', () => {
    expect(dockedStripOrigin('left', CW, CH, 12, 300)).toEqual({ x: 0, y: 0 });
  });
});

describe('isHorizontalLayout', () => {
  it('treats all three horizontal variants as horizontal', () => {
    expect(isHorizontalLayout('horizontal')).toBe(true);
    expect(isHorizontalLayout('horizontal-lefttoright')).toBe(true);
    expect(isHorizontalLayout('horizontal-righttoleft')).toBe(true);
  });

  it('treats the vertical variants as vertical', () => {
    expect(isHorizontalLayout('vertical-toptobottom')).toBe(false);
    expect(isHorizontalLayout('vertical-bottomtotop')).toBe(false);
  });

  it('defaults a missing layout to horizontal; unknown values are vertical (historical behaviour)', () => {
    expect(isHorizontalLayout(null)).toBe(true);
    expect(isHorizontalLayout(undefined)).toBe(true);
    expect(isHorizontalLayout('diagonal')).toBe(false);
  });
});

describe('dockedStripOrigin — custom / unknown positions', () => {
  it('centres the strip in the container', () => {
    expect(dockedStripOrigin('custom', CW, CH, 100, 12)).toEqual({ x: 100, y: 144 });
    expect(dockedStripOrigin('anything-else', CW, CH, 100, 12)).toEqual({ x: 100, y: 144 });
  });

  it('keeps a strip exactly the container size pinned to the top-left', () => {
    expect(dockedStripOrigin('custom', CW, CH, 300, 300)).toEqual({ x: 0, y: 0 });
  });
});

// --- The one model: length ↔ pitch ↔ count ↔ density (ticket 70) ---

describe('stripPitchMM (the read-only derivation)', () => {
  it('derives from a confirmed spec density (1000 ÷ px/m)', () => {
    expect(stripPitchMM({ px_per_m: 144 })).toBeCloseTo(1000 / 144, 8);
    expect(stripPitchMM({ px_per_m: 60 })).toBeCloseTo(16.6667, 4);
  });

  it('a confirmed density BEATS a stale stored pitch (the C-2 self-heal case)', () => {
    // 280 mm over 40 px reads like a 7 mm pitch, but the confirmed 144 px/m
    // spec density implies 6.94 mm — the density wins.
    expect(stripPitchMM({ px_per_m: 144, pixel_pitch_mm: 7 })).toBeCloseTo(1000 / 144, 8);
    expect(stripPitchMM({ px_per_m: 144, pixel_pitch_mm: 10 })).toBeCloseTo(1000 / 144, 8);
  });

  it('consults the stored pitch only when px/m is unset', () => {
    expect(stripPitchMM({ px_per_m: 0, pixel_pitch_mm: 7.5 })).toBe(7.5);
    expect(stripPitchMM({ pixel_pitch_mm: 5 })).toBe(5);
  });

  it('falls back to the 10 mm drawing default when neither is set', () => {
    expect(stripPitchMM({})).toBe(10);
    expect(stripPitchMM({ px_per_m: 0, pixel_pitch_mm: 0 })).toBe(DEFAULT_PITCH_MM);
    expect(stripPitchMM({ px_per_m: undefined, pixel_pitch_mm: undefined })).toBe(DEFAULT_PITCH_MM);
  });

  it('normalises string values (draft fields arrive as strings)', () => {
    expect(stripPitchMM({ px_per_m: '144', pixel_pitch_mm: '7' })).toBeCloseTo(1000 / 144, 8);
    expect(stripPitchMM({ px_per_m: '', pixel_pitch_mm: '7.5' })).toBe(7.5);
  });
});

describe('stripBodyMM', () => {
  it('a confirmed strip length wins outright', () => {
    expect(stripBodyMM({ pixel_start: 0, pixel_end: 39, pixel_pitch_mm: 10, strip_length_mm: 280 })).toBe(280);
    // …even when the range × pitch would say otherwise.
    expect(stripBodyMM({ pixel_start: 0, pixel_end: 39, px_per_m: 100, strip_length_mm: 280 })).toBe(280);
  });

  it('derives range × the effective pitch when no length is confirmed', () => {
    // 40 px at the 10 mm default → 400 mm (the historical behaviour).
    expect(stripBodyMM({ pixel_start: 0, pixel_end: 39, pixel_pitch_mm: 10 })).toBe(400);
    // 40 px at a confirmed 144 px/m → the implied 6.94 mm pitch → ≈277.8 mm.
    expect(stripBodyMM({ pixel_start: 0, pixel_end: 39, px_per_m: 144, pixel_pitch_mm: 10 })).toBeCloseTo(40 * (1000 / 144), 8);
  });

  it('an invalid range yields a zero body', () => {
    expect(stripBodyMM({ pixel_start: 9, pixel_end: 0, pixel_pitch_mm: 10 })).toBe(0);
  });
});

describe('dotCount', () => {
  const body = (mm) => mm;
  it('a confirmed density draws the virtual pixels the body holds (rounded, min 1)', () => {
    expect(dotCount({ pixel_start: 0, pixel_end: 9, px_per_m: 60 }, body(100))).toBe(6);
    expect(dotCount({ pixel_start: 0, pixel_end: 9, px_per_m: 144 }, body(100))).toBe(14);
    // A 280 mm body at 100 px/m → 28.
    expect(dotCount({ pixel_start: 0, pixel_end: 39, px_per_m: 100 }, body(280))).toBe(28);
    // A sub-pixel body at a density still draws 1 dot (never 0).
    expect(dotCount({ pixel_start: 5, pixel_end: 5, px_per_m: 60 }, body(1))).toBe(1);
  });

  it('without a density it keeps one dot per virtual pixel in the range', () => {
    expect(dotCount({ pixel_start: 0, pixel_end: 9, px_per_m: 0 }, body(100))).toBe(10);
    expect(dotCount({ pixel_start: 0, pixel_end: 39 }, body(400))).toBe(40);
    expect(dotCount({ pixel_start: 5, pixel_end: 0 }, body(100))).toBe(0);
  });

  it('rounds the 144 px/m case the field test cares about: 277.8 mm → 40 dots', () => {
    const length = 40 * (1000 / 144); // 277.78…
    expect(dotCount({ pixel_start: 0, pixel_end: 39, px_per_m: 144 }, body(length))).toBe(40);
  });
});

describe('dotRadius — the tight-row dot rule', () => {
  it('fills the cell minus a 1px gutter (the tight even row)', () => {
    // A 7 px cell, a 12 px-tall body: diameter = min(6, 12, 10) = 6 → r3,
    // leaving exactly the 1 px gutters between neighbours.
    expect(dotRadius(7, 12)).toBe(3);
    // A 20 px cell: diameter = min(19, 12, 10) = 10 (the chunky cap) → r5.
    expect(dotRadius(20, 12)).toBe(5);
  });

  it('caps the diameter at the strip height when the cell is wider', () => {
    // A 30 px cell but a 4 px-tall strip: the dots fill the 4 px height
    // (r2) — the tightest possible without leaving the body silhouette.
    expect(dotRadius(30, 4)).toBe(2);
  });

  it('keeps a 1px visibility floor on tiny cells', () => {
    // A sub-1px cell (an extreme dot count): the diameter floors at 1 px.
    expect(dotRadius(0.4, 12)).toBe(0.5);
    expect(dotRadius(1, 12)).toBe(0.5);
  });
});

describe('containedStripSize — the container fit', () => {
  it('passes through a strip that fits', () => {
    expect(containedStripSize(200, 12, 300, 200, true)).toEqual({ w: 200, h: 12 });
    expect(containedStripSize(200, 12, 300, 200, false)).toEqual({ w: 12, h: 200 });
  });

  it('clamps an oversized long side to the edge (no overhang)', () => {
    // A 350 unit body in a 300×200 container: 300 wide, full thickness.
    expect(containedStripSize(350, 12, 300, 200, true)).toEqual({ w: 300, h: 12 });
    // Vertical: the long side is the height.
    expect(containedStripSize(350, 12, 300, 200, false)).toEqual({ w: 12, h: 200 });
  });

  it('clamps the thickness to the other side too', () => {
    expect(containedStripSize(300, 250, 300, 200, true)).toEqual({ w: 300, h: 200 });
  });
});
