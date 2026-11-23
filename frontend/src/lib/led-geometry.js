// Shared LED-strip dock geometry — the single source of truth for where a
// strip lands against a named edge of a container rect.
//
// The strip is physically attached to the container, so it docks FLUSH with
// the edge (no gap) and centres along it: top/bottom use the horizontal
// centre, left/right the vertical centre. A strip longer than the edge
// overhangs symmetrically (it stays centred) rather than clumping to a
// corner.
//
// Used by the Shelves canvas (ShelvesCanvas.svelte) and the container modal
// (ContainerCanvas.svelte); any future Konva canvas that draws containers +
// strips should use this too. All values are canvas units (mm on the Shelves
// canvas) relative to the container rect's top-left.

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
