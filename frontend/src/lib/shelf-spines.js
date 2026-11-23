// Book-spine packing for the Shelves canvas (read-only summary).
//
// The ContainerDetail modal has its own richer renderer (per-spine text,
// status band, tap callouts) and is deliberately untouched; this is the
// simpler rect-only variant the all-shelves canvas uses. The packing
// semantics mirror the modal: bottom-aligned, side-by-side, 2mm gaps, the
// group horizontally centred, stack order by updated_at ascending.
//
// World units are millimetres (the canvas world is mm).

export const PLACEHOLDER_DEPTH_MM = 15;
export const PLACEHOLDER_LENGTH_MM = 200;
export const SPINE_GAP_MM = 2;

/** A book's spine footprint (mm) — placeholders for incomplete dimensions. */
export function bookDimsMM(book) {
  const w = book.spine_depth > 0 ? book.spine_depth : PLACEHOLDER_DEPTH_MM;
  const h = book.spine_length > 0 ? book.spine_length : PLACEHOLDER_LENGTH_MM;
  return { w, h };
}

/** Physically present = checked in and not flagged missing. */
export function isBookPresent(book) {
  return !!book.is_checked_in && !book.is_missing;
}

/**
 * Pack books side by side inside a box, bottom-aligned.
 *
 * @param {Array} books  The books to pack (any order — sorted internally).
 * @param {number} boxW  Box width (mm) — the effective container rect.
 * @param {number} boxH  Box height (mm).
 * @param {object} [opts]
 * @param {number} [opts.gapMM=2]   Gap between spines.
 * @param {boolean} [opts.presentOnly=false]  When true, not-present books
 *   (checked out / missing) are excluded entirely — the aggregate view draws
 *   a calmer summary; the single-shelf view keeps them as 50% ghosts.
 * @returns {Array<{book, x, y, w, h, faded}>}  Box-LOCAL coordinates
 *   (the caller offsets by the box origin); `faded` = draw at 50% opacity.
 */
export function packSpines(books, boxW, boxH, { gapMM = SPINE_GAP_MM, presentOnly = false } = {}) {
  const list = (books || []).filter((b) => b && (b.book_uuid || b.isbn13));
  const visible = presentOnly ? list.filter(isBookPresent) : list;

  const sorted = [...visible].sort((a, b) =>
    String(a.updated_at || '').localeCompare(String(b.updated_at || ''))
  );

  const dims = sorted.map(bookDimsMM);
  const totalW =
    dims.reduce((sum, d) => sum + d.w, 0) + gapMM * Math.max(0, dims.length - 1);

  // Centre the group; on overflow pin to the left edge (same rule as the modal).
  let cursorX = (boxW - totalW) / 2;
  if (cursorX < 0) cursorX = 0;

  const out = [];
  sorted.forEach((book, i) => {
    const d = dims[i];
    // Clamp to the box so oversized books still render inside it.
    const w = Math.min(d.w, boxW);
    const h = Math.min(d.h, boxH);
    out.push({ book, x: cursorX, y: boxH - h, w, h, faded: !isBookPresent(book) });
    cursorX += w + gapMM;
  });
  return out;
}
