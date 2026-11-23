import { describe, it, expect } from 'vitest';
import { dockedStripOrigin, isEdgePosition, isHorizontalLayout, LED_EDGES } from './led-geometry.js';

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
