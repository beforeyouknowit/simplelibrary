import { describe, it, expect } from 'vitest';
import {
  aggregateColumns,
  shelfDimsMM,
  layoutContainers,
  layoutShelves,
  aggregateBounds,
  snapToGround,
  savedShelfPosition,
  resolveShelfPositions,
  dominantShelf,
  shelfViewportCoverage,
  shelfAxisCoverage,
  shelfJustVisibleCoverage,
  H_PADDING_FRACTION,
  V_PADDING_FRACTION,
} from './shelf-grid.js';

const shelf = (uuid, width, height, extra = {}) => ({
  shelf_uuid: uuid,
  letter: uuid,
  width,
  height,
  ...extra,
});

describe('aggregateColumns', () => {
  it('2 columns on phones, 3 on tablets, 4 on laptops, 8 on large desktops, 12 on 4K', () => {
    expect(aggregateColumns(375)).toBe(2); // iPhone portrait
    expect(aggregateColumns(767)).toBe(2);
    expect(aggregateColumns(768)).toBe(3);
    expect(aggregateColumns(1023)).toBe(3);
    expect(aggregateColumns(1024)).toBe(4);
    expect(aggregateColumns(1536)).toBe(8);
    expect(aggregateColumns(2560)).toBe(12);
    expect(aggregateColumns(3840)).toBe(12); // 4K
  });

  it('defaults to 4 columns for missing/invalid input', () => {
    expect(aggregateColumns(undefined)).toBe(4);
    expect(aggregateColumns(null)).toBe(4);
  });
});

describe('shelfDimsMM', () => {
  it('uses the outer dimensions when present', () => {
    expect(shelfDimsMM({ width: 1300, height: 700 })).toEqual({ w: 1300, h: 700 });
  });

  it('falls back to grid × uniform container dimensions', () => {
    const d = shelfDimsMM({ width: 0, height: 0, grid_rows: 2, grid_columns: 3, container_width: 200, container_height: 150 });
    expect(d).toEqual({ w: 600, h: 300 });
  });

  it('never returns zero-sized shelves', () => {
    const d = shelfDimsMM({});
    expect(d.w).toBeGreaterThan(0);
    expect(d.h).toBeGreaterThan(0);
  });
});

describe('layoutShelves', () => {
  const shelves = [
    shelf('a', 2000, 1000),
    shelf('b', 1000, 500),
    shelf('c', 800, 600),
    shelf('d', 600, 400),
  ];

  it('reflows 4 shelves into 2 rows of 2, bottom-aligned per row', () => {
    const { positions, rows } = layoutShelves(shelves, { columns: 2 });
    expect(rows).toBe(2);

    // Reference cell = the largest shelf (2000×1000).
    const refW = 2000;
    const refH = 1000;

    // Row 0: floor at refH; tall shelf sits on it, short one bottom-aligned.
    expect(positions.a).toMatchObject({ row: 0, col: 0 });
    expect(positions.a.y).toBe(0); // 1000 floor − 1000 height
    expect(positions.b.y).toBe(500); // 1000 floor − 500 height
    expect(positions.a.x).toBe(0); // centred in a cell equal to its own width
    expect(positions.b.x).toBe(refW * (1 + H_PADDING_FRACTION) + (refW - 1000) / 2);

    // Row 1: floor advances by refH × (1 + V padding).
    const row1Floor = refH * (1 + V_PADDING_FRACTION) + refH;
    expect(positions.c.y).toBe(row1Floor - 600);
    expect(positions.d.y).toBe(row1Floor - 400);
  });

  it('keeps ignored shelves in the layout (they render as ghosts)', () => {
    const { positions } = layoutShelves([...shelves, shelf('e', 500, 500, { ignored: true })], { columns: 2 });
    expect(positions.e).toBeDefined();
    expect(positions.e.row).toBe(2);
  });

  it('returns an empty layout for no shelves', () => {
    expect(layoutShelves([])).toEqual({ positions: {}, rows: 0, bounds: null });
  });
});

describe('aggregateBounds', () => {
  it('wraps the content with label headroom above and a margin around', () => {
    const shelves = [shelf('a', 2000, 1000), shelf('b', 1000, 500)];
    const { positions, bounds } = layoutShelves(shelves, { columns: 2 });
    expect(bounds).not.toBeNull();
    const a = positions.a; // top-left of the tallest shelf, at the layout origin
    // 80mm of label headroom above the content, no top margin…
    expect(bounds.y).toBe(a.y - 80);
    // …and a 40mm margin on the other three sides.
    expect(bounds.x).toBe(a.x - 40);
    // The box must fully contain every shelf.
    for (const s of shelves) {
      const p = positions[s.shelf_uuid];
      const d = shelfDimsMM(s);
      expect(p.x).toBeGreaterThanOrEqual(bounds.x);
      expect(p.y).toBeGreaterThanOrEqual(bounds.y);
      expect(p.x + d.w).toBeLessThanOrEqual(bounds.x + bounds.width);
      expect(p.y + d.h).toBeLessThanOrEqual(bounds.y + bounds.height);
    }
  });

  it('is null when nothing is laid out', () => {
    expect(aggregateBounds([], {})).toBeNull();
  });
});

describe('snapToGround', () => {
  it('bottom-aligns a floated shelf back to its row floor', () => {
    const shelves = [shelf('a', 2000, 1000), shelf('b', 1000, 500)];
    const { positions } = layoutShelves(shelves, { columns: 2 });
    // Drag shelf b 300mm "up" (off the floor) and snap.
    const floated = { ...positions, b: { ...positions.b, y: positions.b.y - 300 } };
    const snapped = snapToGround(shelves, floated, { columns: 2 });
    expect(snapped.b.y).toBe(positions.b.y); // back on the floor
    expect(snapped.a.y).toBe(positions.a.y); // untouched
    expect(snapped.b.x).toBe(positions.b.x); // horizontal position preserved
  });

  it('the row floor rises with the lowest member, and the others follow', () => {
    const shelves = [shelf('a', 2000, 1000), shelf('b', 1000, 500)];
    const { positions } = layoutShelves(shelves, { columns: 2 }); // floor at 1000: a.y=0, b.y=500
    // Float shelf a up 100mm — its bottom (1100) is now the row floor.
    const lifted = { ...positions, a: { ...positions.a, y: 100 } };
    const snapped = snapToGround(shelves, lifted, { columns: 2 });
    expect(snapped.a.y).toBe(100); // a stays where the user left it
    expect(snapped.b.y).toBe(600); // b re-seats on the new floor (1100 − 500)
  });
});

describe('savedShelfPosition', () => {
  it('returns the saved canvas position', () => {
    expect(savedShelfPosition(shelf('a', 100, 100, { canvas_x: 10, canvas_y: 20 }))).toEqual({
      x: 10,
      y: 20,
    });
  });

  it('treats (0,0) as the “no saved position” sentinel', () => {
    expect(savedShelfPosition(shelf('a', 100, 100, { canvas_x: 0, canvas_y: 0 }))).toBeNull();
  });

  it('treats a missing position as unset', () => {
    expect(savedShelfPosition(shelf('a', 100, 100))).toBeNull();
    expect(savedShelfPosition(null)).toBeNull();
  });

  it('allows a single zero coordinate (only (0,0) is the sentinel)', () => {
    expect(savedShelfPosition(shelf('a', 100, 100, { canvas_x: 0, canvas_y: 5 }))).toEqual({
      x: 0,
      y: 5,
    });
  });

  it('survives the Go omitempty round-trip (a saved zero axis arrives ABSENT)', () => {
    // The backend marshals (415, 0) as { canvas_x: 415 } — canvas_y is absent,
    // NOT null. An absent axis must read back as 0 so the saved X is not lost
    // on reload (a row-0 shelf resting on the floor has y = 0…).
    expect(savedShelfPosition({ shelf_uuid: 'a', canvas_x: 415 })).toEqual({
      x: 415,
      y: 0,
    });
    expect(savedShelfPosition({ shelf_uuid: 'a', canvas_y: 7 })).toEqual({ x: 0, y: 7 });
  });
});

describe('resolveShelfPositions', () => {
  const shelves = [shelf('a', 1000, 300), shelf('b', 800, 200)];

  it('falls back to the computed reflow with no overrides or saves', () => {
    const computed = layoutShelves(shelves, { columns: 4 }).positions;
    const resolved = resolveShelfPositions(shelves, { columns: 4 });
    for (const s of shelves) {
      expect(resolved[s.shelf_uuid]).toMatchObject(computed[s.shelf_uuid]);
    }
  });

  it('layers local overrides over saved positions over the computed layout', () => {
    const withSaved = [
      shelf('a', 1000, 300, { canvas_x: 11, canvas_y: 22 }),
      { ...shelf('b', 800, 200), canvas_x: 0, canvas_y: 0 }, // sentinel → computed
    ];
    const computed = layoutShelves(withSaved, { columns: 4 }).positions;
    const resolved = resolveShelfPositions(withSaved, {
      columns: 4,
      overrides: { a: { x: 111, y: 222 } },
    });
    expect(resolved.a).toMatchObject({ x: 111, y: 222 }); // the override wins
    expect(resolved.b).toMatchObject(computed.b); // (0,0) sentinel → the computed slot
  });

  it('carries the computed row/col through so snapToGround keeps working', () => {
    const computed = layoutShelves(shelves, { columns: 4 }).positions;
    const resolved = resolveShelfPositions(shelves, {
      columns: 4,
      overrides: { a: { x: 5, y: 6 } },
    });
    expect(resolved.a.row).toBe(computed.a.row);
    expect(resolved.a.col).toBe(computed.a.col);
    expect(resolved.b.row).toBe(computed.b.row);
    expect(resolved.b.col).toBe(computed.b.col);
  });

  it('returns a complete {x, y} entry for every shelf', () => {
    const resolved = resolveShelfPositions(shelves, { columns: 4 });
    for (const s of shelves) {
      expect(resolved[s.shelf_uuid]).toBeDefined();
      expect(typeof resolved[s.shelf_uuid].x).toBe('number');
      expect(typeof resolved[s.shelf_uuid].y).toBe('number');
    }
  });
});

describe('layoutContainers', () => {
  const container = (uuid, row, col, w, h, extra = {}) => ({
    container_uuid: uuid,
    grid_row: row,
    grid_column: col,
    width: w,
    height: h,
    ...extra,
  });
  const shelfOf = (width, height) =>
    shelf('s1', width, height, { grid_rows: 1, grid_columns: 2, container_width: 300, container_height: 200 });

  it('lays containers out by their grid row/column', () => {
    const { layout } = layoutContainers(
      shelfOf(1000, 200),
      [container('c1', 0, 0, 300, 200), container('c2', 0, 1, 300, 200)]
    );
    expect(layout.c1.x).toBeLessThan(layout.c2.x);
    expect(layout.c1.w).toBe(300);
  });

  it('uses the computed grid cell even when a saved canvas position exists', () => {
    const { layout } = layoutContainers(
      shelfOf(1000, 200),
      [container('c1', 0, 0, 300, 200, { canvas_x: 111, canvas_y: 11 }), container('c2', 0, 1, 300, 200)]
    );
    // hGap = (1000 - 600) / 3 = 133.33…; the saved values are ignored.
    expect(layout.c1.x).toBeCloseTo(133.333, 2);
    expect(layout.c1.y).toBeCloseTo(0, 2);
  });

  it('re-flows a container with a stale saved position when its shelf is resized', () => {
    const withSaved = [container('c1', 0, 0, 300, 200, { canvas_x: 350, canvas_y: 0 }), container('c2', 0, 1, 300, 200)];
    const before = layoutContainers(shelfOf(1000, 200), withSaved).layout;
    // c1's grid cell on the 1000mm shelf: hGap = (1000 - 600) / 3 = 133.33…
    expect(before.c1.x).toBeCloseTo(133.333, 2);
    // … on the shrunken 500mm shelf the same cell re-centres: hGap = (500 - 600) / 3 → clamped to 0.
    const after = layoutContainers(shelfOf(500, 200), withSaved).layout;
    expect(after.c1.x).toBe(0);
  });

  it('treats forcePhysical as a no-op (the grid cell is always used)', () => {
    const c1 = container('c1', 0, 0, 300, 200, { canvas_x: 111, canvas_y: 11 });
    const [a, b] = [
      layoutContainers(shelfOf(1000, 200), [c1]).layout.c1,
      layoutContainers(shelfOf(1000, 200), [c1], true).layout.c1,
    ];
    expect(b).toEqual(a);
  });

  it('a column span contributes its share to every covered column', () => {
    // 1×2 grid: a 600-wide box spanning BOTH columns shares 300 per column —
    // the same advance a pair of 300-wide boxes would make.
    const { layout } = layoutContainers(
      shelfOf(1000, 200),
      [container('wide', 0, 0, 600, 200, { span_cols: 2 })]
    );
    // hGap = (1000 - 600) / 3 = 133.33…; anchored at its origin cell…
    expect(layout.wide.x).toBeCloseTo(133.333, 2);
    // …and renders as the UNION of its covered cells: 300 + 133.33 + 300.
    expect(layout.wide.w).toBeCloseTo(733.333, 2);
    expect(layout.wide.h).toBe(200); // single row — the physical height
  });

  it('span shares keep neighbours out of the spanned cells', () => {
    const s3 = shelf('s1', 1000, 200, { grid_rows: 1, grid_columns: 3, container_width: 300, container_height: 200 });
    const wide = container('wide', 0, 0, 600, 200, { span_cols: 2 });
    const right = container('right', 0, 2, 300, 200);
    const { layout } = layoutContainers(s3, [wide, right]);
    // Columns: 300 + 300 + 300 = 900 → hGap = (1000 - 900) / 4 = 25.
    expect(layout.wide.x).toBe(25);
    expect(layout.right.x).toBe(675); // 25 + 300 + 25 + 300 + 25
    // The union (300 + 25 + 300 = 625, from x=25) ends at 650 — the third
    // column starts at 675: the span never overlaps the neighbour.
    expect(layout.wide.x + layout.wide.w).toBeLessThan(layout.right.x);
  });

  it('a row span contributes its share to every covered row', () => {
    const s2 = shelf('s1', 300, 400, { grid_rows: 2, grid_columns: 1, container_width: 300, container_height: 200 });
    const tall = container('tall', 0, 0, 300, 400, { span_rows: 2 });
    const { layout } = layoutContainers(s2, [tall]);
    // Rows: 200 + 200 = 400 → vGap = 0; the box sits at its origin row.
    expect(layout.tall.y).toBe(0);
    expect(layout.tall.h).toBe(400);
  });

  it('a 2×2 span renders as the union of its covered cells', () => {
    const s4 = shelf('s1', 800, 500, { grid_rows: 2, grid_columns: 2, container_width: 300, container_height: 200 });
    const big = container('big', 0, 0, 600, 400, { span_rows: 2, span_cols: 2 });
    const { layout } = layoutContainers(s4, [big]);
    // cols 300+300 → hGap = (800-600)/3 = 66.67; rows 200+200 → vGap = (500-400)/3 = 33.33.
    expect(layout.big.x).toBeCloseTo(66.667, 2);
    expect(layout.big.y).toBeCloseTo(33.333, 2);
    // The union: 300 + 66.67 + 300 wide, 200 + 33.33 + 200 tall — the inner
    // gaps included, exactly the region its cells occupy.
    expect(layout.big.w).toBeCloseTo(666.667, 2);
    expect(layout.big.h).toBeCloseTo(433.333, 2);
  });

  it('a span over a live neighbour: the union fully contains the covered cell', () => {
    // The real-shelf case: a 2×4 grid (8 cells, all 300²) with C-6 at (1,2)
    // spanning 2 cols over the live C-8 at (1,3) — the union must fully
    // contain the covered cell (the canvas ghosts it inside the span).
    const s = shelf('s1', 1400, 700, { grid_rows: 2, grid_columns: 4, container_width: 300, container_height: 300 });
    const c1 = container('c1', 0, 0, 300, 300);
    const c3 = container('c3', 0, 1, 300, 300);
    const c5 = container('c5', 0, 2, 300, 300);
    const c7 = container('c7', 0, 3, 300, 300);
    const c2 = container('c2', 1, 0, 300, 300);
    const c4 = container('c4', 1, 1, 300, 300);
    const c6 = container('c6', 1, 2, 300, 300, { span_cols: 2 });
    const c8 = container('c8', 1, 3, 300, 300);
    const { layout } = layoutContainers(s, [c1, c3, c5, c7, c2, c4, c6, c8]);
    // Every column resolves to 300 (the live members beat the 150 shares) →
    // hGap = (1400-1200)/5 = 40.
    expect(layout.c6.x).toBe(720);
    expect(layout.c6.w).toBe(640); // the union: 300 + 40 + 300
    expect(layout.c8.x).toBe(1060); // inside the union
    expect(layout.c8.x + layout.c8.w).toBe(layout.c6.x + layout.c6.w); // same right edge
  });

  it('treats explicit 1×1 spans exactly like absent ones (pre-span behaviour)', () => {
    const { layout } = layoutContainers(
      shelfOf(1000, 200),
      [container('a', 0, 0, 300, 200, { span_rows: 1, span_cols: 1 }), container('b', 0, 1, 300, 200)]
    );
    // hGap = (1000 - 600) / 3 = 133.33…; identical to the span-free layout.
    expect(layout.a.x).toBeCloseTo(133.333, 2);
    expect(layout.a.w).toBe(300);
    expect(layout.b.x).toBeCloseTo(566.667, 2);
  });

  it('an ignored (reserved) cell keeps its grid space — supports do not reflow', () => {
    // A disabled/support column is a record that EXISTS, so the layout must
    // advance over it exactly like any other cell (delete = reflow, ignore = reserve).
    const { layout } = layoutContainers(
      shelf('s1', 1000, 200, { grid_rows: 1, grid_columns: 3, container_width: 300, container_height: 200 }),
      [container('a', 0, 0, 300, 200), container('support', 0, 1, 300, 200, { ignored: true }), container('b', 0, 2, 300, 200)]
    );
    // All three 300-wide columns → hGap = (1000 - 900) / 4 = 25 — the support
    // column occupies its 300mm between a and b.
    expect(layout.a.x).toBe(25);
    expect(layout.b.x).toBe(675);
    expect(layout.support.x).toBe(350);
    expect(layout.support.w).toBe(300);
  });

  it('tiles a shelf exactly when its containers have 0×0 dims (wizard blank entries)', () => {
    // Regression: the wizard's per-cell entries can all be blank
    // (all-different mode, no standard) → records stored 0×0. The layout must
    // take the shelf's share per cell (1200/4 = 300) so nothing overflows the
    // frame — NOT the old 400×250 last resort (1600mm of containers in a
    // 1200mm shelf).
    const s = shelf('s1', 1200, 1200, { grid_rows: 4, grid_columns: 4, container_width: 0, container_height: 0 });
    const cells = [];
    for (let r = 0; r < 4; r++) {
      for (let c = 0; c < 4; c++) cells.push(container(`c${r}-${c}`, r, c, 0, 0));
    }
    const { layout, shelfWidthMM, shelfHeightMM } = layoutContainers(s, cells);
    expect(shelfWidthMM).toBe(1200);
    expect(shelfHeightMM).toBe(1200);
    for (const cell of cells) {
      const box = layout[cell.container_uuid];
      expect(box.x).toBeGreaterThanOrEqual(0);
      expect(box.y).toBeGreaterThanOrEqual(0);
      expect(box.w).toBeCloseTo(300);
      expect(box.h).toBeCloseTo(300);
      expect(box.x + box.w).toBeLessThanOrEqual(shelfWidthMM); // no overflow
      expect(box.y + box.h).toBeLessThanOrEqual(shelfHeightMM); // no overflow
    }
  });

  it('keeps 0-dim spanning containers inside the frame (shelf D repro)', () => {
    // The reported shelf: 1200×1200, 4×4, two 1×2 vertical spans (D-6/D-7),
    // every record 0×0. Spans claim the union of their covered cells' shares.
    const s = shelf('s1', 1200, 1200, { grid_rows: 4, grid_columns: 4, container_width: 0, container_height: 0 });
    const cells = [];
    for (let r = 0; r < 4; r++) {
      for (let c = 0; c < 4; c++) {
        if ((r === 2 && c === 1) || (r === 2 && c === 2)) continue; // absorbed
        const span = r === 1 && (c === 1 || c === 2) ? { span_rows: 2 } : {};
        cells.push(container(`d-${r}-${c}`, r, c, 0, 0, span));
      }
    }
    const { layout, shelfWidthMM, shelfHeightMM } = layoutContainers(s, cells);
    for (const cell of cells) {
      const box = layout[cell.container_uuid];
      expect(box.x + box.w).toBeLessThanOrEqual(shelfWidthMM);
      expect(box.y + box.h).toBeLessThanOrEqual(shelfHeightMM);
    }
    // A 1×2 span renders as the union of its two 300-tall rows.
    expect(layout['d-1-1'].w).toBeCloseTo(300);
    expect(layout['d-1-1'].h).toBeCloseTo(600);
  });
});

describe('dominantShelf', () => {
  const twoShelves = [shelf('a', 1000, 1000), shelf('b', 1000, 1000)];
  const positions = { a: { x: 0, y: 0 }, b: { x: 1500, y: 0 } };

  it('reports the shelf filling the viewport (coverage 1)', () => {
    const best = dominantShelf(twoShelves, positions, { scale: 1, x: 0, y: 0 }, { w: 1000, h: 1000 });
    expect(best).toEqual({ shelf_uuid: 'a', coverage: 1 });
  });

  it('reports the largest partial overlap (a 60% a, b off-screen)', () => {
    // Viewport spans x 400..1400: a covers 400..1000 of it, b (1500+) is out.
    const best = dominantShelf(twoShelves, positions, { scale: 1, x: 400, y: 0 }, { w: 1000, h: 1000 });
    expect(best.shelf_uuid).toBe('a');
    expect(best.coverage).toBeCloseTo(0.6, 5);
  });

  it('picks the larger of two partially-visible shelves', () => {
    const pos = { a: { x: 0, y: 0 }, b: { x: 1200, y: 0 } };
    // Viewport 400..1400: a → 0.6, b → 1200..1400 = 0.2.
    const best = dominantShelf(twoShelves, pos, { scale: 1, x: 400, y: 0 }, { w: 1000, h: 1000 });
    expect(best.shelf_uuid).toBe('a');
    expect(best.coverage).toBeCloseTo(0.6, 5);
  });

  it('skips shelves without a position and returns null when nothing is in view', () => {
    expect(dominantShelf(twoShelves, { a: { x: 0, y: 0 } }, { scale: 1, x: 0, y: 0 }, { w: 1000, h: 1000 }))
      .toEqual({ shelf_uuid: 'a', coverage: 1 });
    expect(dominantShelf(twoShelves, positions, { scale: 1, x: 9000, y: 0 }, { w: 1000, h: 1000 })).toBeNull();
    expect(dominantShelf([], positions, { scale: 1, x: 0, y: 0 }, { w: 1000, h: 1000 })).toBeNull();
  });

  it('a deep zoom-out (aggregate fit) yields small coverage — below any snap threshold', () => {
    const best = dominantShelf(twoShelves, positions, { scale: 0.2, x: 0, y: 0 }, { w: 1000, h: 1000 });
    // Each 1000mm shelf is 200px → 200×200 / 1,000,000 = 0.04.
    expect(best.coverage).toBeLessThan(0.05);
  });
});

describe('shelfViewportCoverage', () => {
  const s = shelf('a', 1000, 300);

  it('covers the full viewport when the rect envelops it', () => {
    // 2000×600 rect over a 1000×600 viewport → everything covered.
    expect(shelfViewportCoverage(s, { x: -500, y: 0 }, { scale: 2, x: 0, y: 0 }, { w: 1000, h: 600 })).toBeCloseTo(1, 5);
  });

  it('reports the visible fraction for a partial overlap', () => {
    // 500×150 rect fully inside a 1000×600 viewport → 75,000 / 600,000.
    expect(shelfViewportCoverage(s, { x: 0, y: 0 }, { scale: 0.5, x: 0, y: 0 }, { w: 1000, h: 600 })).toBeCloseTo(0.125, 5);
  });

  it('is 0 when fully off-screen or any input is missing', () => {
    expect(shelfViewportCoverage(s, { x: 100000, y: 0 }, { scale: 1, x: 0, y: 0 }, { w: 1000, h: 600 })).toBe(0);
    expect(shelfViewportCoverage(null, { x: 0, y: 0 }, { scale: 1, x: 0, y: 0 }, { w: 1000, h: 600 })).toBe(0);
    expect(shelfViewportCoverage(s, null, { scale: 1, x: 0, y: 0 }, { w: 1000, h: 600 })).toBe(0);
    expect(shelfViewportCoverage(s, { x: 0, y: 0 }, null, { w: 1000, h: 600 })).toBe(0);
    expect(shelfViewportCoverage(s, { x: 0, y: 0 }, { scale: 1, x: 0, y: 0 }, { w: 0, h: 600 })).toBe(0);
  });
});

describe('shelfAxisCoverage (calibration metric)', () => {
  it('a fully-visible, height-constrained shelf covers 1.0 of the dominant axis even at ~67% area', () => {
    // 800×800 shelf centred in a 1200×800 (1.5) viewport: full height,
    // 200px side margins — area 0.667, but the axis metric is 1.0.
    const s = shelf('a', 800, 800);
    expect(shelfAxisCoverage(s, { x: 0, y: 0 }, { scale: 1, x: 200, y: 0 }, { w: 1200, h: 800 })).toBe(1);
    // And the area metric on the same frame reports the aspect coupling:
    expect(shelfViewportCoverage(s, { x: 0, y: 0 }, { scale: 1, x: 200, y: 0 }, { w: 1200, h: 800 }))
      .toBeCloseTo(800 / 1200, 5);
  });

  it('a wide, width-constrained shelf also covers 1.0 (the width axis dominates)', () => {
    // 2000×600 shelf centred in a 1200×800 viewport: iw = 1200 (1.0), ih = 600 (0.75).
    const s = shelf('b', 2000, 600);
    expect(shelfAxisCoverage(s, { x: 0, y: 0 }, { scale: 1, x: -400, y: 100 }, { w: 1200, h: 800 })).toBe(1);
  });

  it('a partially off-screen shelf reports the larger per-axis intersection fraction', () => {
    // Screen rect x −200..600 → iw 600 (0.5 of 1200); y 100..900 → ih 700 (0.875 of 800).
    const s = shelf('c', 800, 800);
    expect(shelfAxisCoverage(s, { x: 0, y: 0 }, { scale: 1, x: -200, y: 100 }, { w: 1200, h: 800 }))
      .toBeCloseTo(0.875, 5);
  });

  it('is 0 when fully off-screen or any input is missing', () => {
    const s = shelf('a', 1000, 300);
    expect(shelfAxisCoverage(s, { x: 100000, y: 0 }, { scale: 1, x: 0, y: 0 }, { w: 1000, h: 600 })).toBe(0);
    expect(shelfAxisCoverage(null, { x: 0, y: 0 }, { scale: 1, x: 0, y: 0 }, { w: 1000, h: 600 })).toBe(0);
    expect(shelfAxisCoverage(s, null, { scale: 1, x: 0, y: 0 }, { w: 1000, h: 600 })).toBe(0);
    expect(shelfAxisCoverage(s, { x: 0, y: 0 }, null, { w: 1000, h: 600 })).toBe(0);
    expect(shelfAxisCoverage(s, { x: 0, y: 0 }, { scale: 1, x: 0, y: 0 }, { w: 0, h: 600 })).toBe(0);
  });
});

describe('shelfJustVisibleCoverage (visibility guard)', () => {
  it('a wide shelf (wider than the viewport) fits width-first: cap = R/r', () => {
    // 1000×300 (r ≈ 3.33) in a 1000×600 viewport (R ≈ 1.67): the width
    // touches the edge first — just-fits at 0.5 area.
    expect(shelfJustVisibleCoverage(shelf('a', 1000, 300), { w: 1000, h: 600 })).toBeCloseTo(0.5, 5);
  });

  it('a tall shelf (taller than the viewport) fits height-first: cap = r/R', () => {
    // 300×1000 (r = 0.3) in a 1000×600 viewport (R ≈ 1.67): the height
    // touches the edge first — just-fits at 0.18 area.
    expect(shelfJustVisibleCoverage(shelf('a', 300, 1000), { w: 1000, h: 600 })).toBeCloseTo(0.18, 5);
  });

  it('an aspect-matched shelf caps at 1.0 (fully visible only when it fills the screen)', () => {
    // 1600×900 in a 1600×900 viewport — same shape, so it only ever fits
    // at ~100% coverage.
    expect(shelfJustVisibleCoverage(shelf('a', 1600, 900), { w: 1600, h: 900 })).toBeCloseTo(1, 5);
  });

  it('a near-viewport-aspect shelf geometry caps near 1.0 (a calibration sample was fully visible at 0.399)', () => {
    // Probe data: C at axis 0.639/0.623 in the 1330×692
    // window → aspect ≈ 1.97 vs the window's 1.92 → cap ≈ 0.97.
    const s = shelf('c', 790, 400); // r = 1.975
    expect(shelfJustVisibleCoverage(s, { w: 1330, h: 692 })).toBeCloseTo(0.973, 2);
  });

  it('is 0 for degenerate input', () => {
    expect(shelfJustVisibleCoverage(null, { w: 1000, h: 600 })).toBe(0);
    expect(shelfJustVisibleCoverage(shelf('a', 1000, 300), null)).toBe(0);
    expect(shelfJustVisibleCoverage(shelf('a', 1000, 300), { w: 0, h: 600 })).toBe(0);
  });
});
