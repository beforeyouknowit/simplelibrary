// Aggregate (all-shelves) layout for the Shelves canvas.
//
// The canvas world is in millimetres. Shelves render at their TRUE physical
// scale, bottom-aligned on a per-row floor line, reflowing into rows whose
// column count tracks the viewport width (2 on phones, 3-4 on tablets,
// 10-12 on large desktops). The reference cell is the library's largest shelf
// (widest × tallest), with 25% horizontal padding after each shelf and 15%
// top + 15% bottom padding per row (a "fixed reference size" model).

/**
 * Proportional grid layout for the containers of ONE shelf (the algorithm the
 * Shelves canvas has always used): columns sized by their widest member, rows
 * by their tallest, with even gaps, floor-anchored.
 *
 * **Spans:** a container covering `span_rows` ×
 * `span_cols` cells (from its `grid_row`/`grid_column` origin) contributes
 * its SHARE to every covered row/column — the physical width spread across
 * the spanned columns, the height across the rows — so the grid advance (and
 * the containers in neighbouring cells) never overlap it. The container
 * itself renders as the **UNION of its covered cells** (their computed
 * widths/heights plus the inner gaps) — the "merge": one big container, with
 * the covered (absorbed) cells ghosted inside it by the canvas. A 1×1 (or
 * absent) span renders at its OWN physical size, anchored at the top-left of
 * its origin cell, reproducing the pre-span algorithm bit-for-bit (a narrow
 * container in a wide column does NOT stretch).
 *
 * Every container ALWAYS follows the computed grid cell — saved canvas_x/y
 * values have no layout effect (containers must resize and redistribute with
 * the shelf; there is no free-placement feature for container slots). The `forcePhysical` third parameter is retained for
 * signature compatibility but is a documented no-op.
 *
 * World units are mm (the canvas world is mm; the stage scale maps to screen).
 *
 * @returns {{layout: Object<string, {x,y,w,h}>, shelfWidthMM: number, shelfHeightMM: number}}
 */
export function layoutContainers(shelf, shelfContainers, forcePhysical = false) {
  void forcePhysical; // documented no-op — containers always use the grid cell
  const shelfWidthMM = shelf.width || (shelf.grid_columns * (shelf.container_width || 400));
  const shelfHeightMM = shelf.height || (shelf.grid_rows * (shelf.container_height || 250));

  // Standard per-cell size for a container with no recorded dimensions of its
  // own: the shelf's explicit standard, else the shelf's SHARE per grid cell —
  // so a shelf created with blank container sizes still tiles itself exactly.
  // (Legacy 0×0 records used to fall through to the 400×250 last resort,
  // which overflowed the frame on any shelf narrower than 4×400mm — the
  // "shelf renders one column short" bug.) 400×250 survives ONLY
  // for shelves that carry no dimensions at all.
  const stdW = shelf.container_width > 0 ? shelf.container_width
    : shelf.width > 0 && shelf.grid_columns > 0 ? shelf.width / shelf.grid_columns
    : 400;
  const stdH = shelf.container_height > 0 ? shelf.container_height
    : shelf.height > 0 && shelf.grid_rows > 0 ? shelf.height / shelf.grid_rows
    : 250;

  // A 0-dimension container takes the shelf's share — multiplied by its span,
  // so a spanning container claims exactly the union of its covered cells'
  // shares and the row/column maxes stay consistent with its 1×1 neighbours.
  const effective = (c) => {
    const sr = Math.max(1, Number(c.span_rows) || 1);
    const sc = Math.max(1, Number(c.span_cols) || 1);
    return { sr, sc, physW: c.width > 0 ? c.width : stdW * sc, physH: c.height > 0 ? c.height : stdH * sr };
  };

  const rows = {};
  const cols = {};

  for (const c of shelfContainers) {
    const r0 = c.grid_row;
    const c0 = c.grid_column;
    const { sr, sc, physW, physH } = effective(c);

    // A spanning container contributes a SHARE to every row/column it covers
    // (width ÷ spanned columns, height ÷ spanned rows), so the grid advance
    // — and every neighbour — reserves space around it instead of overlapping
    // it. A 1×1 container contributes its full dims: exactly today's layout.
    const wShare = physW / sc;
    const hShare = physH / sr;
    for (let r = r0; r < r0 + sr; r++) {
      if (!rows[r]) rows[r] = [];
      rows[r].push({ ...c, physW: wShare, physH: hShare });
    }
    for (let col = c0; col < c0 + sc; col++) {
      if (!cols[col]) cols[col] = [];
      cols[col].push({ ...c, physW: wShare, physH: hShare });
    }
  }

  const rowHeights = {};
  for (const r in rows) {
    rowHeights[r] = Math.max(...rows[r].map((c) => c.physH));
  }

  const colWidths = {};
  for (const c in cols) {
    colWidths[c] = Math.max(...cols[c].map((c2) => c2.physW));
  }

  const totalUsedWidth = Object.values(colWidths).reduce((a, b) => a + b, 0);
  const totalUsedHeight = Object.values(rowHeights).reduce((a, b) => a + b, 0);

  const numCols = shelf.grid_columns || Object.keys(cols).length;
  const numRows = shelf.grid_rows || Object.keys(rows).length;

  const hGap = Math.max(0, (shelfWidthMM - totalUsedWidth) / (numCols + 1));
  const vGap = Math.max(0, (shelfHeightMM - totalUsedHeight) / (numRows + 1));

  const layout = {};
  const sortedColIndices = Object.keys(cols).map(Number).sort((a, b) => a - b);
  let curX = hGap;
  const colXMap = {};
  for (const ci of sortedColIndices) {
    colXMap[ci] = curX;
    curX += colWidths[ci] + hGap;
  }

  const sortedRowIndices = Object.keys(rows).map(Number).sort((a, b) => a - b);
  let curY = vGap;
  const rowYMap = {};
  for (const ri of sortedRowIndices) {
    rowYMap[ri] = curY;
    curY += rowHeights[ri] + vGap;
  }

  for (const c of shelfContainers) {
    const { sr, sc, physW, physH } = effective(c);

    // A spanning container renders as the UNION of its covered cells (see the
    // doc above); a 1×1 container keeps its own physical size.
    let w = physW;
    let h = physH;
    if (sr > 1 || sc > 1) {
      w = 0;
      for (let col = c.grid_column; col < c.grid_column + sc; col++) {
        w += colWidths[col] ?? physW / sc;
        if (col < c.grid_column + sc - 1) w += hGap;
      }
      h = 0;
      for (let r = c.grid_row; r < c.grid_row + sr; r++) {
        h += rowHeights[r] ?? physH / sr;
        if (r < c.grid_row + sr - 1) h += vGap;
      }
    }

    // The cell footprint is at the computed grid position; the
    // canvas-adjusted (virtual) rect renders as a floor-anchored overlay
    // inside it. Saved canvas_x/y are deliberately ignored.
    layout[c.container_uuid] = {
      x: colXMap[c.grid_column] ?? hGap,
      y: rowYMap[c.grid_row] ?? vGap,
      w,
      h,
    };
  }

  return { layout, shelfWidthMM, shelfHeightMM };
}

// Fractional padding around the reference cell.
export const H_PADDING_FRACTION = 0.25; // 25% gap to the right of each shelf
export const V_PADDING_FRACTION = 0.3; // 15% top + 15% bottom → 1.3× row advance

// Headroom (mm) above the tallest shelf reserved for the shelf label text.
export const LABEL_HEADROOM_MM = 80;

/**
 * Columns per row in the aggregate view, by viewport width (px):
 *   phones ≤767 → 2 · tablets 768-1023 → 3 · laptops 1024-1535 → 4 ·
 *   large desktops 1536-2559 → 8 · 4K+ → 12.
 */
export function aggregateColumns(viewportWidthPx) {
  const w = typeof viewportWidthPx === 'number' ? viewportWidthPx : 1024;
  if (w <= 767) return 2;
  if (w <= 1023) return 3;
  if (w <= 1535) return 4;
  if (w <= 2559) return 8;
  return 12;
}

// A shelf's physical footprint (mm), with the same grid-derived fallback the
// canvases have always used when the outer dimensions are unset.
export function shelfDimsMM(shelf) {
  const w = shelf.width > 0 ? shelf.width : (shelf.grid_columns || 1) * (shelf.container_width || 400);
  const h = shelf.height > 0 ? shelf.height : (shelf.grid_rows || 1) * (shelf.container_height || 250);
  return { w: Math.max(1, w), h: Math.max(1, h) };
}

/**
 * Lay shelves out into reflowing rows.
 *
 * @param {Array} shelves  Shelf objects (ignored shelves are INCLUDED — they
 *   render as ghosts; filter on the caller side if you ever want to exclude).
 * @param {object} [opts]
 * @param {number} [opts.columns=4]  Shelves per row before wrapping.
 * @returns {{positions: Object<string, {x,y,row,col}>, rows: number, bounds: ?{x,y,width,height}}}
 *   Positions are the shelf top-left in mm (y grows downward; row 0 is the
 *   top row). `bounds` is the aggregate extent (with label headroom) for
 *   fit-to-view.
 */
export function layoutShelves(shelves, { columns = 4 } = {}) {
  const list = (shelves || []).filter((s) => s && s.shelf_uuid);
  const cols = Math.max(1, columns | 0);
  if (list.length === 0) return { positions: {}, rows: 0, bounds: null };

  const dims = list.map(shelfDimsMM);
  const refW = Math.max(...dims.map((d) => d.w));
  const refH = Math.max(...dims.map((d) => d.h));
  const colAdvance = refW * (1 + H_PADDING_FRACTION);
  const rowAdvance = refH * (1 + V_PADDING_FRACTION);

  const positions = {};
  list.forEach((shelf, i) => {
    const row = Math.floor(i / cols);
    const col = i % cols;
    const floorY = row * rowAdvance + refH; // row 0's floor is one cell down
    positions[shelf.shelf_uuid] = {
      // Centre the shelf inside its reference-width cell.
      x: col * colAdvance + (refW - dims[i].w) / 2,
      y: floorY - dims[i].h, // bottom-aligned on the row floor
      row,
      col,
    };
  });

  return { positions, rows: Math.ceil(list.length / cols), bounds: aggregateBounds(list, positions) };
}

/**
 * The aggregate's bounding box (mm), including label headroom above the
 * tallest shelf and a small margin around the content. For fit-to-view.
 */
export function aggregateBounds(shelves, positions) {
  let minX = Infinity;
  let minY = Infinity;
  let maxX = -Infinity;
  let maxY = -Infinity;
  for (const s of shelves || []) {
    const p = positions?.[s.shelf_uuid];
    if (!p) continue;
    const d = shelfDimsMM(s);
    minX = Math.min(minX, p.x);
    minY = Math.min(minY, p.y);
    maxX = Math.max(maxX, p.x + d.w);
    maxY = Math.max(maxY, p.y + d.h);
  }
  if (!Number.isFinite(minX)) return null;
  const margin = 40;
  return {
    x: minX - margin,
    y: minY - LABEL_HEADROOM_MM,
    width: maxX - minX + margin * 2,
    height: maxY - minY + LABEL_HEADROOM_MM + margin,
  };
}

/**
 * "Snap to ground": bottom-align every shelf in each row to that row's floor
 * (the row's tallest shelf sets the floor). Horizontal positions are
 * preserved. Row membership comes from `positions[uuid].row` when present,
 * otherwise from the shelf's index at the given column count (the layout
 * algorithm's own rowing) — keeping this a pure function of the data.
 */
export function snapToGround(shelves, positions, { columns = 4 } = {}) {
  const list = (shelves || []).filter((s) => s && s.shelf_uuid);
  const cols = Math.max(1, columns | 0);
  const out = {};

  const rows = new Map();
  list.forEach((shelf, i) => {
    const known = positions?.[shelf.shelf_uuid]?.row;
    const row = typeof known === 'number' ? known : Math.floor(i / cols);
    if (!rows.has(row)) rows.set(row, []);
    rows.get(row).push(shelf);
  });

  for (const members of rows.values()) {
    const floor = Math.max(...members.map((s) => {
      const p = positions?.[s.shelf_uuid];
      return p ? p.y + shelfDimsMM(s).h : 0;
    }));
    for (const s of members) {
      const p = positions?.[s.shelf_uuid];
      if (!p) continue;
      out[s.shelf_uuid] = { ...p, y: floor - shelfDimsMM(s).h };
    }
  }
  return out;
}

/**
 * A shelf's SAVED canvas position (mm, `canvas_x`/`canvas_y`), or `null` when
 * unset. (0,0) is the "no saved position" sentinel — a shelf dragged back on
 * to the computed reflow saves as (0,0) to clear itself.
 *
 * The Go model omits zero values from JSON (omitempty), so a saved (415, 0)
 * arrives as `{ canvas_x: 415 }` with `canvas_y` ABSENT — an absent axis is
 * read back as 0, never as "unset". Only when BOTH axes are absent is the
 * position unset.
 */
export function savedShelfPosition(shelf) {
  if (!shelf || (shelf.canvas_x == null && shelf.canvas_y == null)) return null;
  const x = shelf.canvas_x ?? 0;
  const y = shelf.canvas_y ?? 0;
  if (x === 0 && y === 0) return null;
  return { x, y };
}

/**
 * The fraction (0..1) of the viewport covered by ONE shelf's screen-space
 * rect under the given camera. Fully off-screen, or a missing
 * shelf/position/camera/viewport, = 0. The snap hysteresis thresholds live
 * on the caller — this reports facts only.
 *
 * @param {?object} shelf  A shelf with its physical dimensions.
 * @param {?{x: number, y: number}} position  World-space (mm) top-left.
 * @param {{scale: number, x: number, y: number}} camera  Stage scale + position (px per mm).
 * @param {{w: number, h: number}} viewport  Stage size (px).
 * @returns {number}
 */
export function shelfViewportCoverage(shelf, position, camera, viewport) {
  if (!shelf || !position || !camera || !viewport || viewport.w <= 0 || viewport.h <= 0) return 0;
  const d = shelfDimsMM(shelf);
  const rx = position.x * camera.scale + camera.x;
  const ry = position.y * camera.scale + camera.y;
  const ix = Math.min(viewport.w, rx + d.w * camera.scale) - Math.max(0, rx);
  const iy = Math.min(viewport.h, ry + d.h * camera.scale) - Math.max(0, ry);
  if (ix <= 0 || iy <= 0) return 0; // fully off-screen
  return (ix * iy) / (viewport.w * viewport.h);
}

/**
 * The fraction (0..1) of the viewport's DOMINANT screen axis covered by ONE
 * shelf's rect under the given camera:
 * the LARGER of the two per-axis intersection ratios (width ÷ viewport-w vs
 * height ÷ viewport-h). Fully off-screen, or a missing shelf/position/
 * camera/viewport, = 0.
 *
 * Why the axis (max) metric exists alongside the area one: a shelf's MAXIMUM
 * area coverage is bounded by the viewport's ASPECT ratio — a square shelf
 * fully visible in a 16:9 viewport caps at ~56% AREA (0.83 aspect at ~47%)
 * even while filling the full screen height. An area threshold therefore
 * silently depends on the shelf's aspect vs the window shape: snap-in too
 * deep / snap-out too early on a wide window is exactly this aspect
 * coupling. The axis metric answers the
 * perceptual question — "how much of the screen's dominant dimension does
 * this shelf fill?" — independent of aspect. The snap logic's metric of
 * record is chosen from the calibration data; this reports facts only.
 *
 * @param {?object} shelf  A shelf with its physical dimensions.
 * @param {?{x: number, y: number}} position  World-space (mm) top-left.
 * @param {{scale: number, x: number, y: number}} camera  Stage scale + position (px per mm).
 * @param {{w: number, h: number}} viewport  Stage size (px).
 * @returns {number}
 */
export function shelfAxisCoverage(shelf, position, camera, viewport) {
  if (!shelf || !position || !camera || !viewport || viewport.w <= 0 || viewport.h <= 0) return 0;
  const d = shelfDimsMM(shelf);
  const rx = position.x * camera.scale + camera.x;
  const ry = position.y * camera.scale + camera.y;
  const iw = Math.min(viewport.w, rx + d.w * camera.scale) - Math.max(0, rx);
  const ih = Math.min(viewport.h, ry + d.h * camera.scale) - Math.max(0, ry);
  if (iw <= 0 || ih <= 0) return 0; // fully off-screen
  return Math.max(iw / viewport.w, ih / viewport.h);
}

/**
 * The AREA coverage (0..1) at which a shelf's rect JUST fully fits the
 * viewport: a shelf is fully visible for
 * every coverage AT OR BELOW this value and cropped above it.
 *
 * Pure aspect geometry — with shelf aspect r = w/h and viewport aspect
 * R = W/H, the rect first fits when the relatively-long axis touches an
 * edge: a shelf wider than the viewport (r > R) fits width-first, capping
 * at R/r; a shelf taller (r < R) fits height-first, capping at r/R; an
 * aspect-matched shelf caps at 1.0. (Probe data: a near-viewport-aspect
 * shelf caps at ~0.97; tall shelves at ~0.34/0.43 in a wide window.)
 *
 * The snap-OUT guard uses min(SNAP_OUT_COVERAGE, this value): the focused
 * view must never release while the shelf is still CROPPED (a release while
 * cropped was the original complaint, for a tall shelf). For shelves whose cap is at/above the
 * threshold the min() is a no-op.
 *
 * @param {?object} shelf  A shelf with its physical dimensions.
 * @param {?{w: number, h: number}} viewport  Stage size (px).
 * @returns {number}  0 for degenerate input, else the just-fits area (0..1).
 */
export function shelfJustVisibleCoverage(shelf, viewport) {
  if (!shelf || !viewport || viewport.w <= 0 || viewport.h <= 0) return 0;
  const d = shelfDimsMM(shelf);
  if (d.w <= 0 || d.h <= 0) return 0;
  const r = d.w / d.h;
  const R = viewport.w / viewport.h;
  return Math.min(r / R, R / r);
}

/**
 * Smart-zoom detection: the shelf, if any, whose
 * screen-space rect covers the most of the viewport under the given camera.
 * Pure — the hysteresis policy (calibrated coverage thresholds: in ≥ 0.25,
 * out < 0.20, pan-follow; see ShelvesCanvas for the thresholds)
 * lives on the caller; this reports facts only.
 *
 * @param {Array} shelves
 * @param {Object<string, {x, y}>} positions  World-space (mm) top-lefts (the canvas' effectivePositions).
 * @param {{scale: number, x: number, y: number}} camera  Stage scale + position (px per mm).
 * @param {{w: number, h: number}} viewport  Stage size (px).
 * @returns {?{shelf_uuid: string, coverage: number}}  The best shelf + its viewport coverage (0..1), or null.
 */
export function dominantShelf(shelves, positions, camera, viewport) {
  if (!shelves?.length || !camera || !viewport || viewport.w <= 0 || viewport.h <= 0) return null;
  let best = null;
  for (const s of shelves || []) {
    const coverage = shelfViewportCoverage(s, positions?.[s.shelf_uuid], camera, viewport);
    if (coverage <= 0) continue; // no known position or fully off-screen
    if (!best || coverage > best.coverage) best = { shelf_uuid: s.shelf_uuid, coverage };
  }
  return best;
}

/**
 * Effective aggregate positions for the scene (mm, top-left anchor):
 * local (unsaved) drag `overrides` > saved canvas positions > the computed
 * reflow layout. Pure function of the data — safe to call from the render
 * loop, the camera fitters, and the fit-to-all bounds.
 *
 * @returns {Object<string, {x, y, row, col}>}
 */
export function resolveShelfPositions(shelves, { columns = 4, overrides = {} } = {}) {
  const computed = layoutShelves(shelves, { columns }).positions;
  const positions = {};
  for (const s of shelves || []) {
    const o = overrides?.[s.shelf_uuid];
    const saved = savedShelfPosition(s);
    const base = o || saved || computed[s.shelf_uuid] || { x: 0, y: 0 };
    // Carry the computed row/col through so snapToGround keeps working on
    // a partially-overridden set (the layout's rowing is the membership).
    const meta = computed[s.shelf_uuid] || {};
    positions[s.shelf_uuid] = { ...base, row: meta.row, col: meta.col };
  }
  return positions;
}
