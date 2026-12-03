<!-- Container Canvas — the container details modal's Konva surface. Renders the
     container's dual rect (blue *physical* footprint + *adjusted* virtual rect,
     strictly clamped inside the physical one, with an orange tint that eases in
     while adjusted), its LED strips, and its book spines. The virtual rect is
     editable (click → white transformer + mm tooltip) when an onContainerChange
     callback is provided; the Add LED Strip wizard embeds this canvas without
     one, so its container rect is display-only there. -->
<script>
  import './ContainerCanvas.css';
  import { onMount, onDestroy } from 'svelte';
  import Konva from 'konva';
  import { locateContainer, getSettings, getWLEDLocateState } from '../lib/api.js';
  import { theme } from '../lib/stores.js';
  import {
    activeColourScheme,
    canvasTextFill,
    canvasTextHalo,
    spinePalette,
    spineOutline,
    spineStatusFill,
    statusBandGeometry,
    statusColoursFromSettings,
    heldStatusFill,
  } from '../lib/spine-colour.js';
  import { dockedStripOrigin, isEdgePosition, isHorizontalLayout, stripBodyMM, stripPitchMM, dotCount, dotRadius, containedStripSize, DEFAULT_PITCH_MM } from '../lib/led-geometry.js';

  // The installed Konva build exposes no `Konva.Ease` namespace — `to()`
  // needs an easing FUNCTION, so keep a local linear one for the frame/tint
  // geometry tweens (referencing Konva.Ease.linear threw in the browser and
  // aborted the render the tween was part of).
  const LINEAR_EASE = (t) => t;

  let {
    container = null,
    mappings = [],
    onMappingChange = () => {},
    onMappingSave = null,
    // Asks the parent to open the standalone EditLEDStrip modal when an
    // already-SELECTED strip is re-clicked. Null in the wizard's
    // display-only preview.
    onEditRequest = null,
    readonly = false,
    canvasHeight = 300,
    // Reserved band at the TOP of the stage (px, above the normal fit
    // padding): a host whose top-left summary overlay (name / description /
    // dimensions) floats over the canvas passes the overlay's height here,
    // because a WIDE container's rect — fitted against the short edge —
    // would otherwise rise into that text. The host grows the canvas height
    // by the same amount, so the rect keeps its size and simply shifts down
    // clear of the overlay. 0 (the default) centres the rect as before —
    // every other host (the LED wizard's summary, …) is unaffected.
    topInset = 0,
    books = [],
    onBookClick = null,
    // When provided (the Container Details modal), the container's virtual rect
    // becomes editable: select it to resize/move it, clamped strictly inside
    // the physical footprint. The callback receives
    // { adjustedWidthMM, adjustedHeightMM, adjustedXMM, adjustedYMM } after
    // every committed change. IMPORTANT: a commit is an
    // UNSAVED ("dirty") state — the callback must NOT persist; the values are
    // saved only when the user clicks the modal's Save button. When null (the
    // LED wizard's preview) the container rect is display-only.
    onContainerChange = null,
    // The cells this container's span absorbs, derived by the parent
    // (ContainerDetailsModal) from its full container list: { row, col,
    // label, w, h } per covered cell, row/col RELATIVE to the span origin;
    // [] for a 1×1 container, or for parents that don't pass it (the LED
    // wizard's preview is unaffected by the default). The canvas subdivides
    // the PHYSICAL footprint into these cells — muted boundary lines + a
    // small label per covered record — so the user can see which grid cells
    // the span occupies.
    coveredCells = [],
  } = $props();

  // --- Canvas refs ---
  let canvasEl = null;
  let editorWrap = null;
  let stage = null;
  let layer = null;
  let transformer = null;

  // --- Sizing (canvas-px per mm) ---
  // Zoom-out factor for the fit-scale: the container rect occupies ~78% of
  // the available canvas space, leaving headroom for the label above the
  // rect and the top-left summary overlay. Compact canvases (<500px wide,
  // i.e. portrait phones) hide that in-canvas label and fit to 100% of the
  // (shrunk) available space, so the rect fills ~90-95% of the canvas.
  const CANVAS_ZOOM = 0.78;
  const CANVAS_ZOOM_COMPACT = 1.0;
  const COMPACT_ZOOM_WIDTH_PX = 500;

  function isCompactCanvas() {
    return (canvasEl?.clientWidth || 0) < COMPACT_ZOOM_WIDTH_PX;
  }

  function fitZoom() {
    return isCompactCanvas() ? CANVAS_ZOOM_COMPACT : CANVAS_ZOOM;
  }
  let scale = 1;
  let containerCX = 0;
  let containerCY = 0;
  let containerW = 0;
  let containerH = 0;
  let physW = 300;
  let physH = 200;

  // Physical (ghost) geometry, in canvas px. The stage always fits the
  // PHYSICAL footprint (stable canvas size); the virtual frame sits inside it.
  let ghostX = 0;
  let ghostY = 0;
  let ghostW = 0;
  let ghostH = 0;

  // The virtual rect's last drawn geometry — used to ease frame + tint between
  // sizes when the container's dimensions change (adjust / reset / physical).
  let lastFrameBox = null;

  // --- Container selection (mutually exclusive with strip selection) ---
  let containerSelected = $state(false);
  let frameNode = null; // live Konva.Rect — the interactive virtual rect
  let tintNode = null;  // live Konva.Rect — the orange fill overlay

  // The adjusted-rect hatch tile (a 20×20 px canvas): 1.5 px lines at a 45°
  // diagonal (bottom-left → top-right), 20 px horizontal pitch, in the orange
  // tint colour (#FF8C00) over a quiet warm-beige base (#CBC5B6, opaque — a
  // reference sample; the earlier bright-peach base read as
  // an invisible pattern next to it). Generated once; null in environments
  // without 2D canvas support (unit tests), where the plain solid base fill
  // below is used instead. The three offset line copies make the tile repeat
  // seamlessly.
  const HATCH_PITCH = 20;
  let hatchTile = null;
  let hatchTileTried = false;
  const HATCH_BASE_FILL = '#CBC5B6';
  const HATCH_LINE_FILL = '#FF8C00';
  function adjustedHatchTile() {
    if (hatchTileTried) return hatchTile;
    hatchTileTried = true;
    try {
      const tile = document.createElement('canvas');
      tile.width = HATCH_PITCH;
      tile.height = HATCH_PITCH;
      const g = tile.getContext('2d');
      if (!g) return null;
      g.fillStyle = HATCH_BASE_FILL;
      g.fillRect(0, 0, HATCH_PITCH, HATCH_PITCH);
      g.strokeStyle = HATCH_LINE_FILL;
      g.lineWidth = 1.5;
      g.beginPath();
      for (const off of [-HATCH_PITCH, 0, HATCH_PITCH]) {
        g.moveTo(off, HATCH_PITCH);
        g.lineTo(off + HATCH_PITCH, 0);
      }
      g.stroke();
      hatchTile = tile;
    } catch {
      hatchTile = null;
    }
    return hatchTile;
  }
  let tipNode = null;   // live Konva.Text — the mm readout while selected
  // Live snap preview: a 50% white copy of the strip at the edge it will
  // land on (see updateSnapPreview). Gesture-scoped — renderAll destroys it.
  let snapPreviewNode = null;

  // Current (possibly mid-animation) opacity of the orange tint; eases
  // 0 ↔ 1 over ~0.5 s whenever the adjusted state flips.
  let tintOpacity = 0;
  let tintTweenFrame = 0;
  // The virtual rect may not shrink below this (mm) — keeps books/strips usable.
  const MIN_FRAME_MM = 50;

  // Minimum drawable frame size (px): 50 mm, floored at 8 px, and never more
  // than the whole ghost axis (a tiny physical container keeps its size).
  function minFrameSize(axisPx) {
    return Math.min(Math.max(MIN_FRAME_MM * scale, 8), axisPx);
  }

  function cancelTintTween() {
    if (tintTweenFrame && typeof cancelAnimationFrame === 'function') {
      cancelAnimationFrame(tintTweenFrame);
    }
    tintTweenFrame = 0;
  }

  // --- Book spine rendering ---
  // Spine fill + title text colour come from lib/spine-colour.js: the
  // backend-provided spine_colour is brightness-adjusted for the active
  // colour scheme, with a neutral gray fallback when the book has no usable
  // cover. 2px gap between adjacent spines.
  // Spine title size (16px: the 1.5× 20px proved too large for narrow
  // spines, where the rotated title overflowed onto neighbouring spines).
  // The text band's width equals this, so keep it ≤ the typical spine width;
  // the centring maths below is generic in the line height.
  const BOOK_FONT_SIZE = 16;
  const BOOK_GAP_PX = 2;
  // Placeholder dimensions (mm) when the book has no recorded size
  const PLACEHOLDER_DEPTH_MM = 15;
  const PLACEHOLDER_LENGTH_MM = 200;
  // Below this canvas width we skip per-spine text and use tap/hover callouts
  const COMPACT_WIDTH_PX = 400;
  // Reserved band at the bottom of every spine rect for the status indicator
  // (missing / fit-override / locate). The title's available height excludes
  // it, and the centred title is additionally shifted up by TITLE_BAND_CLEAR_PX
  // so its bottom edge clears the band (pure centring would leave it ~7px
  // inside, visually colliding with the indicator).
  const STATUS_BAND_PX = 20;
  const TITLE_BAND_CLEAR_PX = 8;

  let activeBookCallout = null;

  // --- Editing state ---
  let editingUUID = $state(null);
  let locating = $state(false);
  // Transient "locating" state: set by the backend's led_highlight_active /
  // led_highlight_done WebSocket events (re-emitted as window events by App)
  // while the WLED locate animation for THIS container is running. Drives the
  // yellow status indicator; the rect reverts to its static state on done.
  let highlightActive = $state(false);

  // Bounded safety timer for the highlight: the server's led_highlight_done
  // event is the normal turn-off, but if that event is ever lost (a WebSocket
  // reconnect gap, a stalled write) the highlight must still self-clear. Armed
  // slightly PAST the animation's real end (duration + the 2s fade + a 3s
  // margin) so it never fights the real lifecycle — it only catches the lost
  // done event.
  let highlightSafetyTimer = null;
  function armHighlightSafetyMs(ms) {
    if (highlightSafetyTimer) clearTimeout(highlightSafetyTimer);
    if (container && ms > 0) {
      highlightSafetyTimer = setTimeout(() => {
        highlightSafetyTimer = null;
        highlightActive = false;
      }, ms);
    }
  }
  function disarmHighlightSafety() {
    if (highlightSafetyTimer) {
      clearTimeout(highlightSafetyTimer);
      highlightSafetyTimer = null;
    }
  }

  // --- Held "highlight available" state ---
  // Set when the backend reports kind "held" for THIS container: its WLED
  // strip is pulsing (fit-suggestion candidate / the return destination).
  // The container outline and the LED strip rects glow in the held colour
  // (colour_suggested_return for suggestion flows, color_return for returns
  // — ticket 74) so the user can SEE which container the (already-open or
  // not-yet-open) flow is referring to, even in this modal canvas. The book
  // spines are deliberately NOT touched — the spine status band stays
  // locate-only (a held glow is about the CONTAINER, not the books).
  let heldActive = $state(false);
  // The colour the server is pulsing with (its persisted held colour);
  // null → the context's status token (same default, live-updated).
  let heldColour = $state(null);
  // The flow context of the held light (ticket 74): "suggestion" (fit
  // candidates) or "return" (the pre-split default when the backend predates
  // the context field) — picks the matching status token as fallback.
  let heldContext = $state('return');

  // Same bounded-safety idea as the locate timer: the server releases the
  // pulse (and broadcasts done) on resolve/unmount/backstop, but a lost
  // event must never leave the outline glowing. Armed past the registry's
  // remaining TTL.
  let heldSafetyTimer = null;
  function armHeldSafetyMs(ms) {
    if (heldSafetyTimer) clearTimeout(heldSafetyTimer);
    if (container && ms > 0) {
      heldSafetyTimer = setTimeout(() => {
        heldSafetyTimer = null;
        heldActive = false;
        heldColour = null;
        heldContext = 'return';
      }, ms);
    }
  }
  function disarmHeldSafety() {
    if (heldSafetyTimer) {
      clearTimeout(heldSafetyTimer);
      heldSafetyTimer = null;
    }
  }

  // Follow the WLED highlight lifecycle for this container. App re-emits the
  // backend's led_highlight_active / _done WebSocket events as window
  // CustomEvents; only act on events targeting our container. The kind field
  // distinguishes the locate flash from the held "highlight available" pulse;
  // events without a kind (a pre-held-kind backend) are locate.
  function onHighlightActive(e) {
    if (!container || e.detail?.container_uuid !== container.container_uuid) return;
    if (e.detail?.kind === 'held') {
      heldActive = true;
      heldColour = e.detail?.color_hex || null;
      heldContext = e.detail?.context === 'suggestion' ? 'suggestion' : 'return';
      const durationSecs = Number(e.detail?.duration) > 0 ? Number(e.detail.duration) : 300;
      armHeldSafetyMs((durationSecs + 5) * 1000);
      return;
    }
    highlightActive = true;
    const durationSecs = Number(e.detail?.duration) > 0 ? Number(e.detail.duration) : 10;
    armHighlightSafetyMs((durationSecs + 5) * 1000);
  }
  function onHighlightDone(e) {
    if (!container || e.detail?.container_uuid !== container.container_uuid) return;
    if (e.detail?.kind === 'held') {
      heldActive = false;
      heldColour = null;
      heldContext = 'return';
      disarmHeldSafety();
      return;
    }
    highlightActive = false;
    disarmHighlightSafety();
  }

  // Status-indicator + highlight colours, resolved from the persisted WLED
  // settings (DB = source of truth). The CSS tokens are the fallback until /
  // without a successful settings fetch. Driven live by the backend's
  // wled_settings_updated broadcast (re-emitted as a window event by App).
  let statusColours = $state(statusColoursFromSettings(null));

  function applySettingsWLED(wled) {
    if (wled) statusColours = statusColoursFromSettings(wled);
  }
  function onSettingsUpdated(e) {
    applySettingsWLED(e.detail);
  }

  // Fetch the persisted WLED settings once on mount (the canvas needs the
  // status colours for the spine indicators and the locate highlight).
  function loadStatusColours() {
    getSettings()
      .then((res) => applySettingsWLED(res?.data?.wled))
      .catch(() => {
        // Keep the CSS-token fallbacks.
      });
  }

  // Development/staging-only observation: a console trace of the snap
  // decision and a window handle for browser-side inspection (Konva 10.x
  // offers no DOM to stage back-reference). Gated on vite DEV (vite dev
  // servers and non-production builds, e.g. --mode staging) and excluded
  // from unit tests (vitest runs with MODE "test") and production builds.
  const DEV_TRACE = import.meta.env.DEV && import.meta.env.MODE !== 'test';
  function snapTrace(label, payload) {
    if (DEV_TRACE) console.debug(`[snap:${label}]`, JSON.stringify(payload));
  }

  // Pre-transform geometry captured on transformstart (distinguishes rotate vs resize)
  let preTransform = null;
  // The strip's centre when a drag started (the auto-rotation sweep origin).
  let dragStart = null;

  // Draft values for the strip being edited
  let draft = $state({
    pixel_start: 0,
    pixel_end: 0,
    mount_offset_x: 0,
    mount_offset_y: 0,
    position: 'custom',
    layout: 'horizontal',
  });

  // --- Helpers ---
  function mmToPx(mm) { return mm * scale; }
  function pxToMm(px) { return Math.round(px / scale); }

  function isHorizontal(layout) {
    return isHorizontalLayout(layout); // shared vocabulary in lib/led-geometry.js
  }

  function orientationIsVertical(rotation) {
    const n = ((rotation % 360) + 360) % 360;
    return n === 90 || n === 270;
  }

  // --- Layout direction helpers (the rotation affordances) ---
  // The canvas offers the four axis-aligned orientations only; the model
  // keeps the zigzag/diagonal enums (the EditLEDStrip modal exposes an
  // "Other (…)" fallback for them). Rotation results always land on one of
  // the four axis-aligned values.
  function normDeg(deg) {
    return ((deg % 360) + 540) % 360 - 180; // [-180, 180)
  }

  // Any stored layout → its pixel-flow direction vector (screen coords,
  // y-down): +x left→right, −x right→left, +y top→bottom, −y bottom→top.
  // Short forms take the "forward" direction; non-axis-aligned layouts
  // (zigzag / diagonals) fall back to their family's forward form.
  function layoutVector(layout) {
    if (layout === 'horizontal-righttoleft') return [-1, 0];
    if (isHorizontal(layout)) return [1, 0];
    if (layout === 'vertical-bottomtotop') return [0, -1];
    return [0, 1];
  }

  function vectorToLayout([x, y]) {
    if (x === 1) return 'horizontal-lefttoright';
    if (x === -1) return 'horizontal-righttoleft';
    if (y === 1) return 'vertical-toptobottom';
    return 'vertical-bottomtotop';
  }

  // Rotate a layout by a multiple of 90°. Screen coords (y-down): a positive
  // angle is visually clockwise, rotating (x, y) → (−y, x) per +90° — so
  // horizontal-lefttoright → vertical-toptobottom (CW) /
  // vertical-bottomtotop (CCW).
  function rotateLayout(layout, degrees) {
    let v = layoutVector(layout);
    const steps = ((Math.round(degrees / 90) % 4) + 4) % 4;
    for (let i = 0; i < steps; i++) v = [-v[1], v[0]];
    return vectorToLayout(v);
  }

  // --- Perpendicular-edge auto-rotation ---
  // A strip dropped (or transformed) into this many px of an edge its long
  // axis runs perpendicular to rotates 90° so it can run along that edge.
  // The auto-90°-rotation trigger's FLOOR (ticket 73, 73-D1): the hitbox is
  // scale-relative — `max(40 px, 20% × min(ghostW, ghostH))` — matching the
  // dock bands' 0.20 so the whole dock system speaks one number, and the
  // trigger is never narrower than the bands it serves. Computed at decision
  // time (autoRotateHitboxPx) so it tracks the live ghost at every zoom /
  // container size; a large ghost grows the hitbox, a tiny one keeps 40.
  const AUTO_ROTATE_HITBOX_FLOOR_PX = 40;

  function autoRotateHitboxPx() {
    return Math.max(AUTO_ROTATE_HITBOX_FLOOR_PX, 0.2 * Math.min(ghostW, ghostH));
  }

  // Distance from a point to one ghost edge line (clamped at 0 for points
  // outside the ghost).
  function edgeDistance(edge, x, y) {
    let d;
    if (edge === 'top') d = y - ghostY;
    else if (edge === 'bottom') d = ghostY + ghostH - y;
    else if (edge === 'left') d = x - ghostX;
    else d = ghostX + ghostW - x;
    return Math.max(0, d);
  }

  // Distance from the strip BODY's near edge to one ghost wall line, for a
  // dock edge. cx/cy are the body centre ghost-relative; sw/sh the body
  // size in canvas px. 0 = flush with the wall; positive = a gap between
  // body and wall; negative = the body has passed that wall (part of it is
  // outside the container).
  function bodyEdgeDistance(edge, cx, cy, sw, sh) {
    if (edge === 'top') return cy - sh / 2;
    if (edge === 'bottom') return ghostH - (cy + sh / 2);
    if (edge === 'left') return cx - sw / 2;
    return ghostW - (cx + sw / 2); // right
  }

  // CW vs CCW: the signed angular sweep of the strip's centre around the
  // ghost centre (top → left sweeps CCW). A sweep under 45° — or a degenerate
  // centre on the ghost centre itself — defaults to CCW.
  function rotationDirection(startX, startY, endX, endY) {
    // The callers pass STAGE-space centres, so the sweep origin must be the
    // ghost's centre in stage space (offset by the ghost origin) — the bare
    // half-sizes are a point off the top-left of a centred ghost.
    const gcx = ghostX + ghostW / 2;
    const gcy = ghostY + ghostH / 2;
    const ox = startX - gcx;
    const oy = startY - gcy;
    const nx = endX - gcx;
    const ny = endY - gcy;
    const oR = Math.hypot(ox, oy);
    const nR = Math.hypot(nx, ny);
    if (oR < 8 || nR < 8) {
      // One centre sits on the ghost centre — its angle is degenerate; fall
      // back to which half-plane the other centre is in.
      const refX = oR < 8 ? nx : ox;
      const refY = oR < 8 ? ny : oy;
      const a = Math.atan2(refY, refX);
      return (a > Math.PI / 2 || a < -Math.PI / 2) ? -90 : 90;
    }
    let delta = Math.atan2(ny, nx) - Math.atan2(oy, ox);
    while (delta > Math.PI) delta -= 2 * Math.PI;
    while (delta <= -Math.PI) delta += 2 * Math.PI;
    if (Math.abs(delta) < Math.PI / 4) return -90;
    return delta > 0 ? 90 : -90;
  }

  // Returns { edge, dir, layout } when the drop point is inside the
  // scale-relative hitbox of a docked edge the strip's long axis is
  // perpendicular to; null otherwise (a strip running parallel to its dock
  // edge never rotates).
  function autoRotatePerpendicular(layout, dropX, dropY, sw, sh, startX, startY, dockedEdge) {
    if (!dockedEdge || dockedEdge === 'custom') return null;
    const horizontal = isHorizontal(layout);
    const perpendicular = horizontal ? ['left', 'right'] : ['top', 'bottom'];
    if (!perpendicular.includes(dockedEdge)) return null;
    // BODY distance (not centre): a full-length strip's centre can sit far
    // from an edge its body is already touching, so the hitbox is measured
    // from the body's near edge to the wall.
    const cx = dropX - ghostX;
    const cy = dropY - ghostY;
    if (bodyEdgeDistance(dockedEdge, cx, cy, sw, sh) > autoRotateHitboxPx()) return null;
    const dir = rotationDirection(startX, startY, dropX, dropY);
    return { edge: dockedEdge, dir, layout: rotateLayout(layout, dir) };
  }

  // The release/preview decision, shared by the live snap preview and BOTH
  // commit paths (drag + transform), so the ghost and the landing spot can
  // never disagree: the 20% dock target, the scale-relative perpendicular-
  // edge auto-rotate (gated by allowRotate — an explicit rotate gesture
  // never auto-rotates), and the final docked (possibly post-rotation)
  // geometry.
  // The centre/size are the strip's CURRENT (mid-gesture) values in canvas
  // px; start is the gesture's centre (the rotation sweep origin).
  // sourceEdge is the strip's PRE-gesture dock edge (the Rule F corner rule).
  // Returns null when the strip lands FREE: a plain custom drop (clamped), or
  // its centre in the central free square with no genuine edge pull (the
  // centre rule below — a same-size strip floats instead of re-docking).
  function snapDecision(layout, centerX, centerY, sw, sh, startX, startY, allowRotate = true, sourceEdge = null) {
    const cx = centerX - ghostX;
    const cy = centerY - ghostY;
    const threshold = 0.20; // 20% from edge

    // Candidate edges are decided by the strip BODY, not its centre: an
    // edge is in range while the body's near edge is within the 20% dock
    // band of that wall (bandH/bandW mirror the zone overlay), and it
    // stays a candidate - now with a NEGATIVE distance - until the body
    // has fully passed through that wall. The old centre-band test made a
    // full-length strip travel deep outside the container before its
    // centre reached the band (the "dragged top to left" failures); the
    // body test engages once the body is near the wall. relX/relY/inside
    // stay in the trace payload below for diagnostics only.
    const relX = cx / ghostW;
    const relY = cy / ghostH;
    const inside = cx >= 0 && cy >= 0 && cx <= ghostW && cy <= ghostH;
    // Per-edge 20% bands — the VERIFIED dock trigger (the user field-tested
    // the 95 px-inside behaviour against these), so they are NOT the shared
    // depth: the drawn zone overlay uses min(0.2 × W, 0.2 × H) for its 45°
    // creases, which is the visual shorthand, while this trigger keeps its
    // per-axis depth at every aspect.
    const bandH = threshold * ghostH;
    const bandW = threshold * ghostW;
    const candidates = [
      { edge: 'top', dist: bodyEdgeDistance('top', cx, cy, sw, sh) },
      { edge: 'bottom', dist: bodyEdgeDistance('bottom', cx, cy, sw, sh) },
      { edge: 'left', dist: bodyEdgeDistance('left', cx, cy, sw, sh) },
      { edge: 'right', dist: bodyEdgeDistance('right', cx, cy, sw, sh) },
    ]
      .map((c) => {
        const band = c.edge === 'top' || c.edge === 'bottom' ? bandH : bandW;
        const extent = c.edge === 'top' || c.edge === 'bottom' ? sh : sw;
        return { ...c, in: c.dist <= band && c.dist >= -extent };
      })
      .filter((c) => c.in);

    const EPS = 1; // px of hysteresis around "flush"
    // Direction of the gesture (its start to the drop). A full-length strip
    // spans the container, so the two walls of its long axis are ALWAYS
    // within the dock band (distance 0) no matter where the strip sits -
    // distance-only rules cannot tell which edge the user is going to, but
    // the motion axis can. A dominant axis (max > 8 px, the other axis under
    // 70% of it) whose wall is a candidate wins; in-place / diagonal /
    // non-dominant releases fall through to the distance rules below.
    const ddx = centerX - startX;
    const ddy = centerY - startY;
    const maxD = Math.max(Math.abs(ddx), Math.abs(ddy));
    const minD = Math.min(Math.abs(ddx), Math.abs(ddy));
    const motionEdge = (maxD > 8 && minD < maxD * 0.7)
      ? (Math.abs(ddx) > Math.abs(ddy)
        ? (ddx < 0 ? 'left' : 'right')
        : (ddy < 0 ? 'top' : 'bottom'))
      : null;
    let rule = null;
    let edge = null;
    let ruleF = false;
    // --- Central free square (the custom/float zone) ---
    // A drop whose CENTRE is in the square lands free (no dock, no rotation)
    // UNLESS a GENUINE edge is pulling — a wall the strip does NOT span: its
    // body sitting inside that wall's band is aim (a short strip near a wall
    // still docks, as the verified 95px-inside behaviour requires).
    // A wall the strip DOES span can never be genuine: a same-size strip
    // cannot move at all without overhanging one spanning wall (and
    // underlapping the other) — that overhang is geometry, not intent. The
    // free-drop clamp resolves it (back to the only valid position: spanning,
    // at the dropped height), so it must not pull the dock. Without this, a
    // same-size strip's effective free zone would collapse to a jitter-toler-
    // ance pinprick around the exact centre; with it, the whole drawn square
    // (minus slivers where the thin body enters a non-spanning band) is free
    // — matching the overlay geometry.
    const spansH = sw >= ghostW - EPS;
    const spansV = sh >= ghostH - EPS;
    const inCentre = cx >= bandW && cx <= ghostW - bandW && cy >= bandH && cy <= ghostH - bandH;
    const genuine = candidates.some((c) => {
      const spanning = c.edge === 'left' || c.edge === 'right' ? spansH : spansV;
      return !spanning;
    });
    if (inCentre && !genuine) {
      edge = null;
      rule = 'centre';
    } else if (candidates.length > 0) {
      const src = candidates.find((c) => c.edge === sourceEdge);
      const allTied = candidates.every((c) => Math.abs(c.dist) <= EPS);
      if (allTied && src) {
        // At-rest tie: the body is flush with every candidate wall (a
        // full-length strip hugs two or three walls at once). Stay on the
        // edge it came from instead of re-docking to an arbitrary one.
        edge = sourceEdge;
        rule = 'at-rest';
      } else if (motionEdge && candidates.some((c) => c.edge === motionEdge)) {
        // The gesture is clearly going somewhere - the wall on its dominant
        // axis wins, even over a nearer flush wall of the strip's long axis.
        edge = motionEdge;
        rule = 'motion';
      } else if (candidates.some((c) => c.dist < -EPS)) {
        // Direction of motion wins: the wall the body is pushing PAST (the
        // most negative distance) is the one it is going to - a full-width
        // strip dragged left exits through the left wall even though its
        // centre may still sit in another edge's band.
        edge = candidates
          .filter((c) => c.dist < -EPS)
          .sort((a, b) => a.dist - b.dist)[0].edge;
        rule = 'crossing';
      } else if (candidates.length === 2 && src) {
        // Rule F: the strip came off one of this corner's two edges (its
        // pre-gesture dock edge) and ends near the corner without crossing
        // a wall, so the other edge takes the corner. A strip not docked on
        // either (custom, or a third edge) keeps the nearest-edge bisector
        // below.
        edge = candidates.find((c) => c.edge !== sourceEdge).edge;
        ruleF = true;
        rule = 'rule-F';
      } else {
        edge = candidates.reduce((best, c) => (c.dist < best.dist ? c : best), candidates[0]).edge;
        rule = 'nearest';
      }
    }
    if (!edge) {
      snapTrace('decision', { relX: +relX.toFixed(3), relY: +relY.toFixed(3), inside, candidates: candidates.map((c) => c.edge), edge: null, rule, region: 'centre', dx: +ddx.toFixed(1), dy: +ddy.toFixed(1) });
      return null;
    }

    let w = sw;
    let h = sh;
    let rotated = false;
    let newLayout = null;
    if (allowRotate) {
      const rot = autoRotatePerpendicular(layout, centerX, centerY, sw, sh, startX, startY, edge);
      if (rot) {
        w = sh;
        h = sw; // axes swapped — the preview/commit show the rotated shape
        rotated = true;
        newLayout = rot.layout;
      }
    }

    // The auto-rotate never changes the docked edge (it rotates the strip to
    // RUN ALONG it), so the docked geometry uses `edge` either way.
    const box = dockedGeometry(edge, w, h);
    if (!box) {
      snapTrace('decision', { edge, dropped: 'no-dock-geometry' });
      return null;
    }
    snapTrace('decision', {
      region: edge,
      relX: +relX.toFixed(3), relY: +relY.toFixed(3), inside,
      candidates: candidates.map((c) => `${c.edge}:${c.dist.toFixed(1)}`),
      edge, rule, ruleF, rotated, sourceEdge,
      dx: +ddx.toFixed(1), dy: +ddy.toFixed(1),
    });
    return { edge, rotated, layout: newLayout, x: box.x, y: box.y, w, h };
  }

  // --- Live snap preview (the 50% white "landing ghost") ---
  // A copy of the strip body at the edge it will snap to on release: for a
  // parallel dock the current shape, for an auto-rotate the POST-rotation
  // shape (swapped axes) — exactly where the commit will place it. The node
  // lives at layer level (like the container tip), is re-used while the
  // gesture continues, and renderAll destroys it (any rebuild supersedes a
  // stale preview).
  function updateSnapPreview(decision) {
    if (!layer) return;
    if (!decision) {
      hideSnapPreview();
      return;
    }
    if (!snapPreviewNode || snapPreviewNode.destroyed) {
      snapPreviewNode = new Konva.Rect({
        fill: '#ffffff',
        opacity: 0.5,
        listening: false,
        name: 'strip-snap-preview',
      });
      layer.add(snapPreviewNode);
    }
    snapPreviewNode.x(decision.x);
    snapPreviewNode.y(decision.y);
    snapPreviewNode.width(decision.w);
    snapPreviewNode.height(decision.h);
    snapPreviewNode.visible(true);
  }

  function hideSnapPreview() {
    if (snapPreviewNode && !snapPreviewNode.destroyed) {
      snapPreviewNode.visible(false);
      layer?.batchDraw();
    }
  }

  // --- Snap-region overlay (trapezoid edge zones + the central free square) ---
  // Five explicit regions, the way the user expects: four edge trapezoids
  // (one dock band each — wide along the container edge, tapering toward the
  // centre at a 45° cut) plus one central "free" square (a drop there stays
  // custom).
  // While a gesture is in flight the lit region is the snap decision's edge
  // (a dock is pending — the trapezoid lights TOGETHER with the 50% landing
  // ghost, so the two indicators can never disagree), falling back to the
  // strip's CENTRE region (snapZoneFromCentre) when the drop is free: the
  // central square for a same-size strip resting in the free zone, an edge
  // band for a short strip whose centre is in a band with no genuine pull,
  // or nothing when the centre is outside the ghost. A merely selected strip
  // shows all five as a static affordance.
  // The 50% landing preview remains the source of truth for the dock itself.
  // The group lives at layer level (like the snap preview); renderAll's
  // rebuild destroys it and the next draw re-creates it.
  let zoneGroup = null;
  const zoneNodes = {};
  // True while a strip drag/transform gesture is in flight (the zones are
  // revealed by it even for a never-selected strip).
  let gestureActive = false;

  // Polygon for one dock band drawn as a trapezoid. ALL FOUR bands share a
  // single depth d = min(0.2 × W, 0.2 × H): the base runs the full edge and
  // the far side tapers at a 45° cut (d over, d in). On a SQUARE ghost, d
  // equals both 20% band depths, so the shapes are pixel-identical to the
  // corner behaviour the user has verified. On WIDE/TALL ghosts a per-edge
  // depth (0.2 of the other axis) made the adjacent zones' corner creases
  // diverge (a 45° top crease against a shallow side crease), double-filling
  // the corner as a dark wedge; with one shared depth every crease is 45°
  // and each corner square is split diagonally between the two zones — zero
  // overlap at any aspect.
  function snapZonePoints(edge) {
    const d = Math.min(0.2 * ghostW, 0.2 * ghostH);
    const x = ghostX;
    const y = ghostY;
    const w = ghostW;
    const h = ghostH;
    if (edge === 'top') {
      return [x, y, x + w, y, x + w - d, y + d, x + d, y + d];
    }
    if (edge === 'bottom') {
      return [x + d, y + h - d, x + w - d, y + h - d, x + w, y + h, x, y + h];
    }
    if (edge === 'left') {
      return [x + d, y + d, x + d, y + h - d, x, y + h, x, y];
    }
    // Mirror of the left zone: the base runs the FULL edge and the far side
    // tapers at BOTH ends. (The old version cut only the bottom corner, so
    // base length === far-side length and the zone rendered as a rectangle.)
    return [x + w - d, y + d, x + w - d, y + h - d, x + w, y + h, x + w, y];
  }

  // The central "free" region: the ghost inset by the shared band depth d
  // on all four sides (a drop here is not near any edge — it stays where
  // released, as a custom spot). Mirrors snapZonePoints exactly.
  function snapCentrePoints() {
    const d = Math.min(0.2 * ghostW, 0.2 * ghostH);
    return [
      ghostX + d, ghostY + d,
      ghostX + ghostW - d, ghostY + d,
      ghostX + ghostW - d, ghostY + ghostH - d,
      ghostX + d, ghostY + ghostH - d,
    ];
  }

  // The zone the strip's CENTRE point sits in, by pure geometry mirroring the
  // drawn overlay (the shared-depth edge bands + the central square): one of
  // the four edges, 'centre', or null when the centre is outside the ghost.
  // This is the FREE-drop fallback for the highlight: callers light the
  // decision's edge when a dock decision exists, else this. It drives the
  // zone HIGHLIGHT only — the body-proximity decision and the preview are
  // untouched, so verified snap behaviour is preserved.
  function snapZoneFromCentre(centerX, centerY) {
    const cx = centerX - ghostX;
    const cy = centerY - ghostY;
    if (cx < 0 || cy < 0 || cx > ghostW || cy > ghostH) return null;
    const d = Math.min(0.2 * ghostW, 0.2 * ghostH);
    const bandH = d;
    const bandW = d;
    if (cy <= bandH) return 'top';
    if (cy >= ghostH - bandH) return 'bottom';
    if (cx <= bandW) return 'left';
    if (cx >= ghostW - bandW) return 'right';
    return 'centre';
  }

  // (Re)draw the five regions. Scheme-aware fill (light on dark / dark on
  // light) keeps them readable on either scheme. Per-node visibility — the
  // minimal wizard Konva mock has no visible() method, so each is guarded.
  function ensureSnapZones() {
    if (!layer) return;
    if (!zoneGroup || zoneGroup.destroyed) {
      zoneGroup = new Konva.Group({ name: 'snap-zone', listening: false });
      const scheme = activeColourScheme();
      for (const edge of ['top', 'bottom', 'left', 'right']) {
        zoneNodes[edge] = new Konva.Line({
          points: snapZonePoints(edge),
          closed: true,
          fill: canvasTextFill(scheme),
          opacity: 0.35,
          listening: false,
          visible: false,
          name: `snap-zone-${edge}`,
        });
        zoneGroup.add(zoneNodes[edge]);
      }
      zoneNodes.centre = new Konva.Line({
        points: snapCentrePoints(),
        closed: true,
        fill: canvasTextFill(scheme),
        opacity: 0.5,
        stroke: canvasTextFill(scheme),
        strokeWidth: 1,
        dash: [6, 4],
        listening: false,
        visible: false,
        name: 'snap-zone-centre',
      });
      zoneGroup.add(zoneNodes.centre);
      layer.add(zoneGroup);
    }
  }

  // Set per-region visibility. `activeEdge` is the region to light during a
  // gesture: the decision's edge when a dock decision exists (the trapezoid
  // tracks the landing ghost), else the strip's centre region
  // (snapZoneFromCentre) — 'centre' for the central free square, an edge
  // band, or null to light nothing (centre outside the ghost); `null` also
  // lights the central square. `undefined` = no gesture region: all five
  // light only while a gesture is in flight (a mid-drag re-render must not
  // drop the landing hint for a frame); a selected-but-still strip lights
  // nothing, so the container rect stays quiet until the drag starts (the
  // static all-five wash read as a full-rect highlight + dashed inner rect).
  function updateSnapZones(activeEdge) {
    if (!layer) return;
    ensureSnapZones();
    const idle = !readonly && gestureActive;
    for (const key of Object.keys(zoneNodes)) {
      const z = zoneNodes[key];
      if (!z || z.destroyed || typeof z.visible !== 'function') continue;
      let show = false;
      if (!readonly) {
        if (activeEdge === undefined) show = idle;
        else show = key === (activeEdge === null ? 'centre' : activeEdge);
      }
      z.visible(show);
    }
    layer.batchDraw();
  }

  function stripThicknessMM(mapping) {
    return mapping.strip_width_mm || 12;
  }

  // Geometry of a strip docked against a named edge of the PHYSICAL (ghost)
  // rect: flush with the edge (no gap) and centred along it — top/bottom use
  // the horizontal centre, left/right the vertical centre. The strip is
  // physically attached to the container, so it follows the ghost, never the
  // virtual frame. A docked strip is fully described
  // by its position (offsets stay 0), so its centring re-derives on every
  // render and follows container resizes. Returns null for non-edge (custom)
  // positions. effW/effH must match the rect's 10px floor.
  function dockedGeometry(position, effW, effH) {
    if (!isEdgePosition(position)) return null;
    // Shared dock rule (lib/led-geometry.js): flush + centred, relative to the
    // ghost rect's top-left — the same geometry the Shelves canvas uses.
    const o = dockedStripOrigin(position, ghostW, ghostH, effW, effH);
    return { x: ghostX + o.x, y: ghostY + o.y };
  }

  // --- Initialize canvas ---
  function initCanvas() {
    if (!canvasEl || !container) return;

    stage = new Konva.Stage({
      container: canvasEl,
      width: canvasEl.clientWidth,
      height: canvasEl.clientHeight,
    });

    layer = new Konva.Layer();
    stage.add(layer);

    transformer = new Konva.Transformer({
      rotateEnabled: !readonly,
      enabledAnchors: [
        'top-left', 'top-center', 'top-right',
        'middle-left', 'middle-right',
        'bottom-left', 'bottom-center', 'bottom-right',
      ],
      rotateAnchorOffset: 24,
      rotateAnchorSize: 14,
      rotateAnchorCursor: 'grab',
      anchorSize: 10,
      anchorCornerRadius: 2,
      // White border/anchors: read as a crisp selection outline on
      // either colour scheme.
      borderStroke: '#ffffff',
      borderStrokeWidth: 2,
      anchorStroke: '#ffffff',
      anchorFill: '#fff',
      keepRatio: false,
      boundBoxFunc: (oldBox, newBox) => {
        if (newBox.width < 8 || newBox.height < 8) return oldBox;
        return newBox;
      },
    });

    // Tapping empty canvas space dismisses the active book callout (compact
    // mode) and deselects the container. Book rects, strips and the container
    // frame all cancelBubble, so their taps never reach this handler; the
    // target guard keeps transformer-anchor taps from deselecting mid-gesture.
    stage.on('click tap', (e) => {
      hideBookCallout();
      if (e.target === stage || (e.target && e.target.getClassName && e.target.getClassName() === 'Stage')) {
        deselectContainer();
        deselectStrip();
      }
    });

    // Transformer events
    transformer.on('transformstart', () => {
      const node = transformer.nodes()[0];
      if (node) preTransform = { x: node.x(), y: node.y(), w: node.width(), h: node.height(), rotation: node.rotation() };
      // A strip gesture (not the container frame) reveals the snap zones.
      const nodeName = node ? (typeof node.name === 'function' ? node.name() : node.name) : null;
      if (nodeName && nodeName !== 'container-rect') {
        gestureActive = true;
        const mapping = mappings.find(m => (m.mapping_uuid || 'new') === editingUUID);
        const layout = editingUUID ? draft.layout : mapping?.layout;
        const sourceEdge = editingUUID ? draft.position : mapping?.position;
        const decision = layout != null ? snapDecision(
          layout,
          node.x() + node.width() / 2,
          node.y() + node.height() / 2,
          node.width(),
          node.height(),
          node.x() + node.width() / 2,
          node.y() + node.height() / 2,
          true,
          sourceEdge,
        ) : null;
        updateSnapZones(
          (decision ? decision.edge : null) ??
          snapZoneFromCentre(node.x() + node.width() / 2, node.y() + node.height() / 2),
        );
      }
    });
    transformer.on('transformend', handleTransformEnd);
    // Crisp 90° steps while the rotate handle is dragged: the canvas offers
    // the four axis-aligned orientations only, so a free angle snaps live
    // (the rotate anchor itself is labelled by the corner tooltip drawn in
    // drawStrip).
    transformer.on('transform', () => {
      if (!preTransform) return;
      const node = transformer.nodes()[0];
      if (!node) return;
      const nodeName = typeof node.name === 'function' ? node.name() : node.name;
      if (nodeName === 'container-rect') {
        // The transformer resizes via scale — bake it so the live mm tooltip
        // reads the new (rendered) size while the anchor is still held.
        normalizeNodeBox(node);
        if (containerSelected) drawContainerTip();
        layer?.batchDraw();
        return;
      }
      // Live path: bake a scale-less… no — bake the scale only; a rotation in
      // flight is left alone (see normalizeNodeBox). Keeps the strip's live
      // preview on the rendered box during a resize.
      normalizeNodeBox(node, false);
      const current = node.rotation();
      const snapped = Math.round(current / 90) * 90;
      if (snapped !== current) node.rotation(snapped);

      // Live snap preview for a resize/move that will (or won't) auto-rotate
      // on release. An explicit rotate gesture hides it — the user's rotation
      // wins over the hitbox rule, same rule as the commit below.
      const rotDelta = Math.abs(snapped - preTransform.rotation);
      let decision = null;
      if (rotDelta >= 45) {
        hideSnapPreview();
      } else {
        const mapping = mappings.find(m => (m.mapping_uuid || 'new') === editingUUID);
        const layout = editingUUID ? draft.layout : mapping?.layout;
        const sourceEdge = editingUUID ? draft.position : mapping?.position;
        if (layout != null) {
          decision = snapDecision(
            layout,
            node.x() + node.width() / 2,
            node.y() + node.height() / 2,
            node.width(),
            node.height(),
            preTransform.x + preTransform.w / 2,
            preTransform.y + preTransform.h / 2,
            true,
            sourceEdge,
          );
          updateSnapPreview(decision);
        }
      }
      updateSnapZones(
        (decision ? decision.edge : null) ??
        snapZoneFromCentre(node.x() + node.width() / 2, node.y() + node.height() / 2),
      );
      layer?.batchDraw();
    });
    layer.add(transformer);
    transformer.visible(false);

    renderAll();
  }

  // --- Main render ---
  function renderAll() {
    if (!layer || !container) return;

    // Remove everything except transformer (the snap preview is a layer
    // child too — the loop above destroys it; any rebuild supersedes a stale
    // preview, and the next dragmove/transform re-creates it if needed).
    for (const child of layer.children.slice()) {
      if (child !== transformer) child.destroy();
    }
    snapPreviewNode = null;
    zoneGroup = null;
    activeBookCallout = null; // callout nodes are destroyed above

    const stageW = stage.width();
    const stageH = stage.height();
    physW = container.width || 300;
    physH = container.height || 200;

    // Compact canvases hide the in-canvas name label (the modal header and
    // the DOM overlay already show it), so the fit padding can shrink to
    // leave maximum room for the rect — ~90-95% fill of the binding edge.
    const pad = isCompactCanvas() ? 10 : 30;
    // The top band (the host's summary-overlay text) reserves extra space
    // above the normal padding; the rect fits in, and centres within, the
    // space BELOW it. Everything downstream (frame, strips, books, snap
    // zones) derives from the ghost, so the whole drawing shifts down as
    // one and the relative geometry is untouched.
    const topPad = pad + (topInset || 0);
    scale = Math.min((stageW - pad * 2) / physW, (stageH - topPad - pad) / physH) * fitZoom();

    // Physical (ghost) rect: centred horizontally, centred within the space
    // below the top band, fitted to the stage.
    ghostW = physW * scale;
    ghostH = physH * scale;
    ghostX = (stageW - ghostW) / 2;
    ghostY = topPad + (stageH - topPad - pad - ghostH) / 2;

    // Virtual (frame) rect: the effective (canvas-adjusted) size, clamped
    // strictly INSIDE the physical footprint (v1 rule) and anchored to the
    // bottom-left corner (books stack up from the floor; the persisted
    // adjusted_y_mm is a LIFT from the floor). The frame drives
    // containerCX/CY/W/H, so books, the label and the buttons follow the
    // virtual rect when adjusted. LED strips, however, are physically
    // attached to the container — they always anchor to the physical (ghost)
    // rect, even when the virtual rect is adjusted.
    const effW = container.adjusted_width_mm ?? physW;
    const effH = container.adjusted_height_mm ?? physH;
    const adjXMM = container.adjusted_x_mm ?? 0;
    const adjYMM = container.adjusted_y_mm ?? 0;
    let frameW = Math.min(Math.max(effW, 1), physW) * scale;
    let frameH = Math.min(Math.max(effH, 1), physH) * scale;
    frameW = Math.min(Math.max(frameW, minFrameSize(ghostW)), ghostW);
    frameH = Math.min(Math.max(frameH, minFrameSize(ghostH)), ghostH);
    const frameX = ghostX + Math.min(Math.max(adjXMM * scale, 0), Math.max(0, ghostW - frameW));
    // Bottom-left anchor: adjYMM is a lift from the floor (the physical rect's
    // bottom edge). Unlifted (0) → the frame rests on the floor.
    const liftY = Math.min(Math.max(adjYMM * scale, 0), Math.max(0, ghostH - frameH));
    const frameY = ghostY + (ghostH - liftY) - frameH;

    containerW = frameW;
    containerH = frameH;
    containerCX = frameX;
    containerCY = frameY;

    // While the locate animation runs, the container outline and the LED
    // strip rects glow in the configured locate colour (the same colour the
    // physical WLED strip uses).
    // Locate wins over held; held glows in the server's colour (or the
    // context's status token — ticket 74) when no locate animation is in flight.
    const highlightColour =
      (highlightActive ? statusColours.locating : null) ||
      (heldActive ? heldColour || heldStatusFill(statusColours, heldContext) : null);
    drawContainer(highlightColour);
    drawSpanGhost();
    updateSnapZones();
    for (const m of mappings) drawStrip(m, highlightColour);
    drawBooks(books);

    // Re-attach the (single) transformer to whatever is selected: the strip
    // being edited, or the container frame.
    if (editingUUID) {
      // Konva's valid NAME selector form is ".name" — the legacy
      // name='...' string is NOT a valid selector (real Konva matches
      // nothing with it, so the transformer never re-attached).
      const node = layer.findOne(`.strip-rect-${editingUUID}`);
      if (node) {
        if (typeof transformer.rotateEnabled === 'function') transformer.rotateEnabled(!readonly);
        transformer.nodes([node]);
        transformer.visible(true);
        // renderAll re-draws the ghost / frame / strips above the transformer
        // in z-order; lift it back on top so the selection border + anchors
        // paint over the drawing instead of washing out beneath the 50% ghost
        // (the frame branch below does the same).
        if (typeof transformer.moveToTop === 'function') transformer.moveToTop();
        transformer.getLayer().batchDraw();
      }
    } else if (containerSelected) {
      const frame = layer.findOne('.container-rect');
      if (frame) {
        if (typeof transformer.rotateEnabled === 'function') transformer.rotateEnabled(false);
        transformer.nodes([frame]);
        transformer.visible(true);
        if (typeof transformer.moveToTop === 'function') transformer.moveToTop();
        transformer.getLayer().batchDraw();
      }
    }

    if (containerSelected) drawContainerTip();

    layer.batchDraw();

    // Ease the frame + tint between geometries when the drawn size changed
    // (a saved adjust, a reset, a physical resize). Real Konva nodes tween;
    // the unit-test Konva mock (no `to`) snaps instantly.
    if (lastFrameBox) {
      const prev = lastFrameBox;
      const moved =
        Math.abs(prev.x - frameX) > 0.5 || Math.abs(prev.y - frameY) > 0.5 ||
        Math.abs(prev.w - frameW) > 0.5 || Math.abs(prev.h - frameH) > 0.5;
      if (moved && typeof frameNode?.to === 'function' && frameNode && !frameNode.destroyed) {
        const targets = { x: frameX, y: frameY, width: frameW, height: frameH };
        frameNode.x(prev.x); frameNode.y(prev.y);
        frameNode.width(prev.w); frameNode.height(prev.h);
        frameNode.to(targets, { duration: 300, easing: LINEAR_EASE });
        if (tintNode && !tintNode.destroyed) {
          tintNode.x(prev.x); tintNode.y(prev.y);
          tintNode.width(prev.w); tintNode.height(prev.h);
          tintNode.to(targets, { duration: 300, easing: LINEAR_EASE });
        }
      }
    }
    lastFrameBox = { x: frameX, y: frameY, w: frameW, h: frameH };

    // The orange tint eases in while the container is adjusted, out otherwise.
    setTintTarget(isCanvasAdjusted() ? 1 : 0);
  }

  // --- Draw the container: physical ghost + virtual frame + orange tint ---
  // The ghost (50% blue, non-interactive) shows the physical footprint and
  // never moves or resizes. The frame is the interactive *virtual* rect
  // (adjusted geometry, strictly inside the ghost); books, the label and the
  // buttons lay out against it (LED strips anchor to the physical ghost
  // instead). The tint is the orange fill that
  // eases in whenever the container is adjusted (anything other than the
  // match-to-physical rect enables the adjusted rect's visibility).
  function drawContainer(highlightColour = null) {
    // 1) Physical footprint ghost (50% blue, behind everything).
    const ghost = new Konva.Rect({
      x: ghostX,
      y: ghostY,
      width: ghostW,
      height: ghostH,
      fill: 'rgba(74, 144, 217, 0.5)',
      stroke: '#4a90d9',
      strokeWidth: 1.5,
      listening: false,
      name: 'container-ghost',
    });
    layer.add(ghost);

    // 2) Virtual frame — interactive only when the parent wired
    //    onContainerChange (the modal); display-only in the wizard preview.
    const editable = !readonly && typeof onContainerChange === 'function';
    const rect = new Konva.Rect({
      x: containerCX,
      y: containerCY,
      width: containerW,
      height: containerH,
      fill: 'rgba(74, 144, 217, 0.08)',
      // While locating, the outline thickens and takes the locate colour.
      stroke: highlightColour || '#4a90d9',
      strokeWidth: highlightColour ? 4 : 2,
      name: 'container-rect',
      draggable: editable,
    });
    if (editable) {
      rect.on('click tap', (e) => {
        e.cancelBubble = true;
        selectContainer();
      });
      rect.on('dragmove', () => {
        if (containerSelected) drawContainerTip();
      });
      rect.on('dragend', () => commitContainerGeometry(rect));
    }
    layer.add(rect);
    frameNode = rect;

    // 3) Adjusted tint: overlays the frame (drawn before books/strips, so the
    //    spines and strips render on top of it) and eases 0 → 1. While the
    //    adjusted size is active it reads as a 45° diagonal hatch (1.5 px
    //    #FF8C00 lines at 20 px pitch over the quiet #CBC5B6 base — a
    //    reference sample) — the pattern tile when the browser can build one,
    //    else the solid base fill.
    const hatch = adjustedHatchTile();
    const tint = new Konva.Rect({
      x: containerCX,
      y: containerCY,
      width: containerW,
      height: containerH,
      fill: HATCH_BASE_FILL, // solid fallback (no-canvas environments) — see below
      fillPatternImage: hatch || undefined,
      fillPatternScale: hatch ? { x: 1, y: 1 } : undefined,
      // Konva 10 gotcha: when BOTH fill and fillPatternImage are set, the
      // default `fillPriority: 'color'` makes the solid colour win and the
      // pattern is silently never painted (the node ATTRIBUTES still claim a
      // pattern exists — attribute-level checks cannot catch this; verify
      // pixels). 'pattern' lets the tile (base + lines) paint, and with no
      // tile the fill fallback below still applies.
      fillPriority: hatch ? 'pattern' : 'color',
      opacity: Math.max(0, Math.min(1, tintOpacity)),
      listening: false,
      name: 'container-tint',
    });
    layer.add(tint);
    tintNode = tint;

    // Label above the container rect: "A-3" or "A-3: description".
    // Kept out of the rect itself so strips along the top/left edges stay
    // readable (the rect's interior is precious screen real estate).
    const labelText =
      [container.display_label, container.description].filter(Boolean).join(': ') ||
      'Container';
    const label = new Konva.Text({
      x: containerCX,
      y: Math.max(containerCY - 24, 2),
      width: containerW,
      align: 'center',
      ellipsis: true,
      text: labelText,
      fontSize: 13,
      fontFamily: 'Inter Display, sans-serif',
      fill: '#4a90d9',
      name: 'container-label',
      // Compact canvases: the modal header + DOM overlay carry the name,
      // so the in-canvas label is hidden to free its headroom for the rect.
      visible: !isCompactCanvas(),
      listening: false,
    });
    layer.add(label);

    // (The old in-canvas Edit/Locate action buttons were early-prototype
    // leftovers — every host that needs them renders its own DOM overlay
    // buttons, and the Locate flash is driven by the server's state channel,
    // not a button. Re-clicking a SELECTED strip still fires onEditRequest.)
  }

  // --- Span-ghost subdivision ---
  // A container whose span covers several grid cells gets its PHYSICAL
  // (ghost) footprint subdivided into those cells: muted 1px lines at every
  // internal boundary + a small label per covered record, so the user can
  // see what the span absorbed (the "C-6/7/8 live inside C-5" shape).
  //
  // Geometry anchors to the GHOST rect — the span's true physical footprint
  // after the union sync — never to the virtual frame: an adjusted rect is a
  // virtual carve-out inside the span, and the cells don't move with it.
  // Cell sizes come from the covered records' own dimensions (mm → px
  // against the physical footprint); cells with no record (wizard spans)
  // take an even share; every row/column is then normalised so the lines
  // fill the ghost exactly (hand-edited records may be a few mm off).
  const GHOST_LINE_FILL = 'rgba(128,128,128,0.6)'; // theme-safe mid-grey
  const GHOST_LABEL_FILL = 'rgba(128,128,128,0.9)';
  const GHOST_LABEL_MIN_PX = 40; // cells smaller than this can't hold a label

  function drawSpanGhost() {
    const sr = Math.max(1, Number(container?.span_rows) || 1);
    const sc = Math.max(1, Number(container?.span_cols) || 1);
    if (sr === 1 && sc === 1 || !ghostW || !ghostH) return;

    const group = new Konva.Group({
      x: ghostX,
      y: ghostY,
      width: ghostW,
      height: ghostH,
      listening: false,
      name: 'span-ghost',
    });

    // The covered record sitting at grid cell (r, c), relative to the span
    // origin (the parent derives exactly these).
    const rec = (r, c) =>
      coveredCells.find((cell) => cell.row === r && cell.col === c);

    // Per-column width / per-row height (mm): the widest/tallest member
    // record in that line, else the even share of the PHYSICAL footprint
    // (the wizard-span case, where the covered cells have no records).
    const colW = Array.from({ length: sc }, (_, c) => {
      let w = 0;
      for (let r = 0; r < sr; r++) {
        const cell = rec(r, c);
        if (cell && cell.w > 0) w = Math.max(w, cell.w);
      }
      return w > 0 ? w : physW / sc;
    });
    const rowH = Array.from({ length: sr }, (_, r) => {
      let h = 0;
      for (let c = 0; c < sc; c++) {
        const cell = rec(r, c);
        if (cell && cell.h > 0) h = Math.max(h, cell.h);
      }
      return h > 0 ? h : physH / sr;
    });

    // Normalise: the ghost rect is the source of truth — scale the mm grid
    // into it so the subdivision tiles it exactly.
    const totalW = colW.reduce((a, b) => a + b, 0);
    const totalH = rowH.reduce((a, b) => a + b, 0);
    const kx = totalW > 0 ? ghostW / totalW : 1;
    const ky = totalH > 0 ? ghostH / totalH : 1;

    // Cumulative internal-boundary positions (px from the group origin).
    const colX = [0];
    for (let c = 0; c < sc - 1; c++) colX.push(colX[colX.length - 1] + colW[c] * kx);
    const rowY = [0];
    for (let r = 0; r < sr - 1; r++) rowY.push(rowY[rowY.length - 1] + rowH[r] * ky);

    for (let c = 1; c < sc; c++) {
      group.add(
        new Konva.Line({
          points: [colX[c], 0, colX[c], ghostH],
          stroke: GHOST_LINE_FILL,
          strokeWidth: 1,
          listening: false,
          name: 'span-ghost-line',
        })
      );
    }
    for (let r = 1; r < sr; r++) {
      group.add(
        new Konva.Line({
          points: [0, rowY[r], ghostW, rowY[r]],
          stroke: GHOST_LINE_FILL,
          strokeWidth: 1,
          listening: false,
          name: 'span-ghost-line',
        })
      );
    }

    // A label per covered record — the absorbed cell's identity ("C-6"…).
    // Hidden on compact canvases (phones hide all in-canvas labels) and for
    // cells too small to hold one.
    if (!isCompactCanvas()) {
      for (let r = 0; r < sr; r++) {
        for (let c = 0; c < sc; c++) {
          const cell = rec(r, c);
          if (!cell || !cell.label) continue;
          const w = colW[c] * kx;
          const h = rowH[r] * ky;
          if (w < GHOST_LABEL_MIN_PX || h < GHOST_LABEL_MIN_PX) continue;
          group.add(
            new Konva.Text({
              x: colX[c],
              y: rowY[r],
              width: w,
              height: h,
              align: 'center',
              verticalAlign: 'middle',
              text: cell.label,
              fontSize: 14,
              fontFamily: 'Inter Display, sans-serif',
              fill: GHOST_LABEL_FILL,
              listening: false,
              name: 'span-ghost-label',
            })
          );
        }
      }
    }

    layer.add(group);
  }

  // --- Draw book spines inside the container ---
  // Books are bottom-aligned to the container's bottom edge, side-by-side
  // with 2px gaps, the group horizontally centred. Stack order follows
  // updated_at ascending (the "when added to this stack" sequence). Books
  // that are not checked in (or are flagged missing) are drawn at 50%
  // opacity; placeholders still reserve their width.
  function bookDimsMM(book) {
    const w = book.spine_depth > 0 ? book.spine_depth : PLACEHOLDER_DEPTH_MM;
    const h = book.spine_length > 0 ? book.spine_length : PLACEHOLDER_LENGTH_MM;
    return { w, h };
  }

  function drawBooks(list) {
    if (!list || list.length === 0) return;

    const sorted = [...list].sort((a, b) =>
      String(a.updated_at || '').localeCompare(String(b.updated_at || ''))
    );

    const dims = sorted.map(bookDimsMM);
    const totalW =
      dims.reduce((sum, d) => sum + d.w * scale, 0) + BOOK_GAP_PX * (dims.length - 1);
    let cursorX = containerCX + (containerW - totalW) / 2;
    if (cursorX < containerCX) cursorX = containerCX; // overflow: pin to left edge

    const compact = (canvasEl?.clientWidth || 0) < COMPACT_WIDTH_PX;

    sorted.forEach((book, i) => {
      const d = dims[i];
      // Clamp to the container so oversized books still render inside it
      // (the fit warning / override flow lands in a later phase).
      const wPx = Math.min(d.w * scale, containerW);
      const hPx = Math.min(d.h * scale, containerH);
      const x = cursorX;
      const y = containerCY + containerH - hPx; // bottom-aligned
      cursorX += wPx + BOOK_GAP_PX;

      const faded = !book.is_checked_in || book.is_missing;

      const palette = spinePalette(book);

      const rect = new Konva.Rect({
        x,
        y,
        width: wPx,
        height: hPx,
        fill: palette.fill,
        // Theme-aware 0.5px outline keeps spines visible against same-colour
        // container/shelf fills (single knob in spine-colour.js).
        ...spineOutline(),
        opacity: faded ? 0.5 : 1,
        cornerRadius: 2,
        name: `book-rect-${book.book_uuid}`,
      });
      if (!readonly && onBookClick) {
        rect.on('click tap', (e) => {
          e.cancelBubble = true;
          onBookClick(book);
        });
      }
      layer.add(rect);

      if (compact) {
        // Mobile: no per-spine text; show a callout on tap / hover
        if (book.title) attachBookCallout(book, rect);
      } else if (book.title) {
        // Desktop: title rotated 90° CCW running up the spine, centred on the
        // spine rect. availH = hPx - 6 (top inset) - STATUS_BAND_PX (reserved
        // indicator band) keeps the insets and ellipsis-curtails titles that
        // would overflow; the centred band is then shifted up
        // TITLE_BAND_CLEAR_PX so its bottom edge clears the indicator.
        const availH = Math.max(1, hPx - 6 - STATUS_BAND_PX);
        const text = new Konva.Text({
          width: availH,
          rotation: -90,
          fontSize: BOOK_FONT_SIZE,
          fontFamily: 'Inter Display, sans-serif',
          // align centres the (possibly short) single line inside the box —
          // after the -90° rotation that reads as vertical centring on the
          // spine; a full/ellipsised line fills the box, so it is a no-op.
          align: 'center',
          // wrap:'none' is REQUIRED for the ellipsis: with the default
          // 'word' wrap, a title that overflows the box wraps to a second
          // band (offset beside the spine) instead of truncating with '…'.
          wrap: 'none',
          fill: palette.textFill,
          opacity: faded ? 0.5 : 1,
          ellipsis: true,
          text: book.title,
          listening: false,
          name: `book-text-${book.book_uuid}`,
        });
        // Konva 10 rotates a node about its ORIGIN (top-left corner), not
        // its centre. After a -90° rotation the un-rotated box (availH wide,
        // lineH tall) occupies [x, x+lineH] × [y-availH, y] around that
        // origin, so place the origin at the rect centre + half extents:
        // the (possibly ellipsised) title band ends up centred on the rect,
        // reading bottom → top. Single-line auto height = fontSize (the ||
        // fallback keeps tests deterministic — the Konva mock reports 0).
        const lineH = text.height() || BOOK_FONT_SIZE;
        text.x(x + wPx / 2 - lineH / 2);
        text.y(y + hPx / 2 + availH / 2 - TITLE_BAND_CLEAR_PX);
        layer.add(text);
      }

      // Status indicator: a small rounded rect inside the spine rect, anchored
      // to its bottom edge (drawn in desktop AND compact modes). Only this
      // rect changes colour — the spine fill and text keep their palette.
      // 100% opacity even when the book itself is faded.
      const statusFill = spineStatusFill(book, highlightActive, statusColours);
      const band = statusBandGeometry(wPx, hPx, STATUS_BAND_PX);
      if (statusFill && band) {
        const indicator = new Konva.Rect({
          x: x + band.x,
          y: y + band.y,
          width: band.width,
          height: band.height,
          fill: statusFill,
          cornerRadius: band.cornerRadius,
          opacity: 1,
          listening: false,
          name: `book-status-${book.book_uuid}`,
        });
        layer.add(indicator);
      }
    });
  }

  // --- Compact-mode callout: rounded rect + speech-bubble triangle ---
  function attachBookCallout(book, rect) {
    const show = () => showBookCallout(book, rect);
    rect.on('mouseenter', show);
    rect.on('mouseleave', hideBookCallout);
    // When onBookClick is wired, a tap opens the Edit Book modal instead;
    // hover / drag-over still shows the callout in either case.
    if (!onBookClick) rect.on('tap', show);
  }

  function showBookCallout(book, rect) {
    hideBookCallout();
    const title = book.title || '';
    if (!title || !stage) return;

    const fontSize = 12;
    const stageW = stage.width();
    const approxTextW = Math.min(title.length * (fontSize * 0.55), stageW - 32);
    const boxW = approxTextW + 16;
    const boxH = fontSize + 10;
    const triH = 6;

    const bookCX = rect.x() + rect.width() / 2;
    let boxX = Math.max(4, Math.min(bookCX - boxW / 2, stageW - boxW - 4));

    // Prefer above the book; fall back to just inside its top edge
    let boxY = rect.y() - boxH - triH - 4;
    let triUp = false;
    if (boxY < 4) {
      boxY = rect.y() + 6;
      triUp = true; // triangle points up out of the box towards the book top
    }

    const g = new Konva.Group({
      name: `book-callout-${book.book_uuid}`,
      listening: false,
      opacity: rect.opacity() < 1 ? 0.75 : 1,
    });

    g.add(new Konva.Rect({
      x: boxX,
      y: boxY,
      width: boxW,
      height: boxH,
      fill: '#1f2937',
      cornerRadius: 6,
    }));

    // Speech-bubble triangle, pointing at the book's centre x
    const tipX = Math.max(boxX + 8, Math.min(bookCX, boxX + boxW - 8));
    const baseY = triUp ? boxY : boxY + boxH;
    const tipY = triUp ? boxY - triH : boxY + boxH + triH;
    g.add(new Konva.Line({
      points: [tipX - 5, baseY, tipX + 5, baseY, tipX, tipY],
      fill: '#1f2937',
      stroke: '#1f2937',
      strokeWidth: 1,
      lineJoin: 'round',
    }));

    g.add(new Konva.Text({
      x: boxX + 8,
      y: boxY + (boxH - fontSize) / 2 - 1,
      width: boxW - 16,
      fontSize,
      fontFamily: 'Inter Display, sans-serif',
      fill: '#ffffff',
      ellipsis: true,
      text: title,
    }));

    layer.add(g);
    activeBookCallout = g;
    layer.batchDraw();
  }

  function hideBookCallout() {
    if (activeBookCallout && !activeBookCallout.destroyed) {
      activeBookCallout.destroy();
    }
    activeBookCallout = null;
    layer?.batchDraw();
  }

  // --- Draw a single LED strip ---
  function drawStrip(mapping, highlightColour = null) {
    // The body length follows the one model in lib/led-geometry.js: a
    // user-confirmed strip length wins; otherwise the span × the effective
    // pitch (a confirmed SPEC density implies 1000 ÷ px/m and beats the
    // stored pitch, which beats the 10 mm default).
    const lengthMM = stripBodyMM(mapping);
    const thickMM = stripThicknessMM(mapping);
    const horizontal = isHorizontal(mapping.layout);

    // Dot count (lib/led-geometry.js): a confirmed px/m draws the VIRTUAL
    // (addressable) pixels along the body — a 144 px/m strip draws 14 dots
    // over 100 mm; mappings without a saved density keep one dot per virtual
    // pixel in the range.
    const count = dotCount(mapping, lengthMM);

    const stripW = mmToPx(horizontal ? lengthMM : thickMM);
    const stripH = mmToPx(horizontal ? thickMM : lengthMM);

    // Containment (the shared rule — the Shelves summary canvas uses the
    // same helper): the drawn body never extends past the container rect.
    // An oversized strip CLAMPS to it (the dock rule then centres it) rather
    // than overhang; a 144 px/m body wider than a narrow cell is contained.
    const contained = containedStripSize(stripW, stripH, ghostW, ghostH, horizontal);

    // Position: mount_offset is from the PHYSICAL rect's top-left in mm —
    // the strip is attached to the container itself, not the virtual frame.
    // The rect's 10px floor applies to both the size and the docking geometry.
    const effW = Math.max(contained.w, 10);
    const effH = Math.max(contained.h, 10);
    let sx = ghostX + mmToPx(mapping.mount_offset_x || 0);
    let sy = ghostY + mmToPx(mapping.mount_offset_y || 0);

    // A strip docked to a named edge (zero offsets) sits flush against that
    // edge — no gap — centred along it.
    if (!mapping.mount_offset_x && !mapping.mount_offset_y) {
      const docked = dockedGeometry(mapping.position || 'top', effW, effH);
      if (docked) { sx = docked.x; sy = docked.y; }
    }

    const group = new Konva.Group({
      name: `strip-group-${mapping.mapping_uuid || 'new'}`,
    });

    // Strip body
    const isEditing = editingUUID === mapping.mapping_uuid;

    // Selection glow: a blurred white copy of the strip body, added BEHIND it
    // (the shadow halo spreads ~10 px past the silhouette; the body covers the
    // middle). The white transformer border alone is nearly invisible on a
    // white strip, so the glow is what makes the selection readable.
    let glow = null;
    if (isEditing) {
      glow = new Konva.Rect({
        x: sx,
        y: sy,
        width: effW,
        height: effH,
        fill: '#ffffff',
        shadowColor: '#ffffff',
        shadowBlur: 10,
        shadowOffset: { x: 0, y: 0 },
        listening: false,
        name: `strip-glow-${mapping.mapping_uuid || 'new'}`,
      });
      group.add(glow);
    }

    const stripRect = new Konva.Rect({
      x: sx,
      y: sy,
      width: effW,
      height: effH,
      // While locating, the strip body fills with the locate colour (the
      // pixels would be lit that colour on the physical WLED strip).
      fill: highlightColour || '#ffffff',
      stroke: isEditing ? '#4a90d9' : '#333',
      strokeWidth: isEditing ? 2.5 : 1.5,
      name: `strip-rect-${mapping.mapping_uuid || 'new'}`,
      draggable: !readonly,
      shadowForGestureEnabled: true,
    });

    // Add the strip body first so the pixel dots below render on top of it —
    // the dots are the visible "LEDs", the rect is their backing plate (they
    // have listening:false, so the rect keeps the drag/click gestures).
    group.add(stripRect);

    // Pixel circles
    const minDim = Math.min(effW, effH);
    for (let i = 0; i < count; i++) {
      let cx, cy;
      const spacing = horizontal ? effW / count : effH / count;
      if (horizontal) {
        cx = sx + spacing * i + spacing / 2;
        cy = sy + effH / 2;
      } else {
        cx = sx + effW / 2;
        cy = sy + spacing * i + spacing / 2;
      }
      // The shared dot rule (lib/led-geometry.js): each dot fills its cell
      // minus a 1 px gutter — a tight even row, like the physical strip's
      // LED elements — capped by the body's short side, a 10 px chunky cap,
      // a 1 px visibility floor.
      const radius = dotRadius(spacing, minDim);
      const dot = new Konva.Circle({
        x: cx, y: cy, radius,
        fill: '#888', stroke: '#555', strokeWidth: 0.5,
        listening: false,
        name: `strip-dot-${mapping.mapping_uuid || 'new'}-${i}`,
      });
      group.add(dot);
    }

    // Pixel-start direction arrow: a small chevron just OUTSIDE the strip at
    // the pixel-start end, pointing in the flow direction (toward the strip).
    // It marks the shift-register start without padding the rect, so the body
    // keeps reflecting the true physical dimensions + exact pixel count.
    {
      const midX = sx + effW / 2;
      const midY = sy + effH / 2;
      const gap = 6;
      const half = 5;
      const len = 9;
      let points;
      if (!horizontal) {
        if (mapping.layout === 'vertical-bottomtotop') {
          // Start = bottom end; the chevron points up into the strip
          const baseY = sy + effH + gap + len;
          points = [midX - half, baseY, midX + half, baseY, midX, sy + effH + gap];
        } else {
          // Forward (top→bottom) / short form / non-axis-aligned: start =
          // top end, chevron points down into the strip
          const baseY = sy - gap - len;
          points = [midX - half, baseY, midX + half, baseY, midX, sy - gap];
        }
      } else if (mapping.layout === 'horizontal-righttoleft') {
        // Start = right end; the chevron points left into the strip
        const baseX = sx + effW + gap + len;
        points = [baseX, midY - half, baseX, midY + half, sx + effW + gap, midY];
      } else {
        // Forward (left→right) / short form / zigzag: start = left end,
        // chevron points right into the strip
        const baseX = sx - gap - len;
        points = [baseX, midY - half, baseX, midY + half, sx - gap, midY];
      }
      // Konva only FILLS a Line when closed: true. The chevron was an OPEN
      // line, so it rendered as a hollow two-sided hook with no fill and no
      // closing side, which read as pointing the wrong way. A closed, scheme-
      // aware filled chevron with a canvas-background halo outline gives the
      // solid, higher-contrast arrow.
      const chevronScheme = activeColourScheme();
      group.add(new Konva.Line({
        points,
        closed: true,
        fill: canvasTextFill(chevronScheme),
        stroke: canvasTextHalo(chevronScheme),
        strokeWidth: 2.5,
        lineJoin: 'round',
        listening: false,
        name: `strip-start-${mapping.mapping_uuid || 'new'}`,
      }));
    }

    if (!readonly) {
      stripRect.on('click tap', (e) => {
        e.cancelBubble = true;
        // A first click selects the strip (white transformer). Re-clicking an
        // already-selected strip asks the parent to open the standalone
        // EditLEDStrip modal — the canvas keeps placement only.
        const uuid = mapping.mapping_uuid || 'new';
        if (editingUUID === uuid) {
          onEditRequest?.(mapping);
        } else {
          selectStrip(mapping);
        }
      });
      // Keep the selection glow glued to the strip body while dragging (the
      // glow node isn't transformer-managed, so it follows via dragmove), and
      // track the live snap preview — the same decision the release commit
      // will make, so the ghost and the landing spot can never disagree.
      stripRect.on('dragmove', () => {
        if (glow && !glow.destroyed) {
          glow.x(stripRect.x());
          glow.y(stripRect.y());
        }
        const dragUUID = mapping.mapping_uuid || 'new';
        const layout = editingUUID === dragUUID ? draft.layout : mapping.layout;
        const sourceEdge = editingUUID === dragUUID ? draft.position : mapping.position;
        const cx = stripRect.x() + stripRect.width() / 2;
        const cy = stripRect.y() + stripRect.height() / 2;
        const decision = snapDecision(
          layout, cx, cy,
          stripRect.width(), stripRect.height(),
          dragStart ? dragStart.cx : cx,
          dragStart ? dragStart.cy : cy,
          true,
          sourceEdge,
        );
        updateSnapPreview(decision);
        updateSnapZones((decision ? decision.edge : null) ?? snapZoneFromCentre(cx, cy));
        layer?.batchDraw();
      });
      // The drag's centre is the auto-rotation sweep origin (top → left = CCW)
      stripRect.on('dragstart', () => {
        const cx = stripRect.x() + stripRect.width() / 2;
        const cy = stripRect.y() + stripRect.height() / 2;
        dragStart = { cx, cy };
        gestureActive = true;
        const dragUUID = mapping.mapping_uuid || 'new';
        const layout = editingUUID === dragUUID ? draft.layout : mapping.layout;
        const sourceEdge = editingUUID === dragUUID ? draft.position : mapping.position;
        const decision = snapDecision(layout, cx, cy, stripRect.width(), stripRect.height(), cx, cy, true, sourceEdge);
        updateSnapZones((decision ? decision.edge : null) ?? snapZoneFromCentre(cx, cy));
      });
      stripRect.on('dragend', () => handleDragEnd(mapping, stripRect));
    }

    layer.add(group);
  }

  // --- Selection ---
  function selectStrip(mapping) {
    // The transformer hosts a single selection: drop the container selection
    // (and its tooltip) before attaching to the strip.
    if (containerSelected) {
      containerSelected = false;
      if (tipNode && !tipNode.destroyed) tipNode.destroy();
      tipNode = null;
    }
    editingUUID = mapping.mapping_uuid || 'new';
    draft = {
      pixel_start: mapping.pixel_start ?? 0,
      pixel_end: mapping.pixel_end ?? 0,
      mount_offset_x: mapping.mount_offset_x ?? 0,
      mount_offset_y: mapping.mount_offset_y ?? 0,
      position: mapping.position || 'custom',
      layout: mapping.layout || 'horizontal',
    };

    renderAll();
  }

  function deselectStrip() {
    editingUUID = null;
    transformer.nodes([]);
    transformer.visible(false);
    renderAll();
  }

  // --- Container selection (white transformer + mm tooltip) ---
  function selectContainer() {
    // The transformer hosts a single selection: drop an in-progress strip edit
    // before attaching to the frame.
    if (editingUUID) {
      editingUUID = null;
    }
    containerSelected = true;
    if (typeof transformer.rotateEnabled === 'function') transformer.rotateEnabled(false);
    renderAll(); // rebuild, re-attach the transformer to the frame, draw the tip
  }

  function deselectContainer() {
    if (!containerSelected) return;
    containerSelected = false;
    transformer.nodes([]);
    transformer.visible(false);
    if (tipNode && !tipNode.destroyed) tipNode.destroy();
    tipNode = null;
    layer?.batchDraw();
  }

  // The mm readout shown while the container is selected: follows the
  // virtual rect's top-right corner (flipping inside near the stage edge).
  function drawContainerTip() {
    if (!containerSelected || !layer) return;
    if (tipNode && !tipNode.destroyed) tipNode.destroy();
    tipNode = null;
    const frame = frameNode || layer.findOne('.container-rect');
    if (!frame || !stage) return;
    const wMM = pxToMm(frame.width());
    const hMM = pxToMm(frame.height());
    const fs = 12;
    const text = `${wMM} × ${hMM} mm`;
    const scheme = activeColourScheme();
    const approxW = text.length * fs * 0.6 + 10;
    let x = frame.x() + frame.width() + 8;
    if (x + approxW > stage.width() - 4) x = Math.max(4, frame.x() - approxW - 8);
    let y = frame.y() - fs - 8;
    if (y < 4) y = frame.y() + 8;
    tipNode = new Konva.Text({
      text,
      fontSize: fs,
      fontFamily: 'Inter Display, sans-serif',
      // Scheme-aware text + a canvas-background halo (Konva Text stroke).
      fill: canvasTextFill(scheme),
      stroke: canvasTextHalo(scheme),
      strokeWidth: 3,
      padding: 3,
      shadowForStrokeEnabled: true,
      listening: false,
      name: 'container-tip',
    });
    tipNode.x(x);
    tipNode.y(y);
    layer.add(tipNode);
    layer.batchDraw();
  }

  // Whether the drawn virtual rect differs from the physical footprint — in
  // size or position. This drives the orange tint's visibility.
  function isCanvasAdjusted() {
    if (!container) return false;
    const eps = 0.5; // mm
    const w = container.adjusted_width_mm;
    const h = container.adjusted_height_mm;
    const x = container.adjusted_x_mm ?? 0;
    const y = container.adjusted_y_mm ?? 0;
    const wDiffers = w != null && Math.abs(w - (container.width || 0)) > eps;
    const hDiffers = h != null && Math.abs(h - (container.height || 0)) > eps;
    return wDiffers || hDiffers || x > eps || y > eps;
  }

  // Ease the orange tint between fully hidden and fully shown (~0.5 s,
  // smoothstep). Uses requestAnimationFrame when available; environments
  // without it (unit tests / jsdom) snap instantly, keeping assertions
  // deterministic.
  function setTintTarget(target) {
    cancelTintTween();
    const from = tintOpacity;
    if (Math.abs(from - target) < 0.01) {
      tintOpacity = target;
      applyTintOpacity();
      return;
    }
    if (typeof requestAnimationFrame !== 'function') {
      tintOpacity = target;
      applyTintOpacity();
      return;
    }
    const start = performance.now();
    const duration = 500;
    const step = (now) => {
      const t = Math.min(1, (now - start) / duration);
      const eased = t * t * (3 - 2 * t);
      tintOpacity = from + (target - from) * eased;
      applyTintOpacity();
      tintTweenFrame = t < 1 ? requestAnimationFrame(step) : 0;
    };
    tintTweenFrame = requestAnimationFrame(step);
  }

  function applyTintOpacity() {
    if (tintNode && !tintNode.destroyed) {
      tintNode.opacity(Math.max(0, Math.min(1, tintOpacity)));
      layer?.batchDraw();
    }
  }

  // --- Normalize a transformer-resized node ---
  // Konva's Transformer applies a resize as scaleX/scaleY: the node's
  // width/height ATTRIBUTES keep their pre-drag values while the rendered
  // box follows the anchor. Any code that reads node.width()/height() right
  // after a transform gesture therefore sees the OLD size — the commit used
  // to persist that pre-resize box, and renderAll() snapped the rect back to
  // its full outline (the "resize tools snap back, no orange rect" bug).
  // Bake the rendered box back into width/height and clear the scale and
  // rotation so every reader (commit, tooltip, snap) sees canonical geometry.
  // `bakeRotation` (commit paths): also zero a finished rotation. Live
  // transform paths pass false: while a rotation gesture is in flight the
  // rotation must be left alone (the snap/delta bookkeeping needs it), and
  // a scale-less gesture is a complete no-op.
  function normalizeNodeBox(node, bakeRotation = true) {
    if (!node || node.destroyed) return;
    const sx = Math.abs(node.scaleX());
    const sy = Math.abs(node.scaleY());
    const rot = normDeg(node.rotation());
    // 0°/180° leave the box's axes unswapped; 90°/270° swap them.
    const straight = Math.abs(rot % 180) < 0.01;
    const noScale = Math.abs(sx - 1) < 0.001 && Math.abs(sy - 1) < 0.001;
    if (!bakeRotation) {
      if (!straight || noScale) return;
    } else if (noScale && Math.abs(rot) < 0.01) {
      return; // nothing to bake
    }
    let bw;
    let bh;
    if (!straight) {
      // A rotated node's box is read from the rendered (client) rect, which
      // already has the axes swapped.
      const r = node.getClientRect({ skipStroke: true, skipShadow: true });
      bw = r.width;
      bh = r.height;
    } else {
      bw = node.width() * sx;
      bh = node.height() * sy;
    }
    if (bakeRotation) node.rotation(0);
    node.scale({ x: 1, y: 1 });
    node.width(bw);
    node.height(bh);
  }

  // Commit the virtual rect's geometry (from a drag or a transform): clamp it
  // strictly inside the physical footprint, round to whole mm, write the
  // result back onto the (shared) container object in place (the UNSAVED
  // pending values), emit onContainerChange so the parent syncs its dirty
  // state (NOT a save — the modal persists only on its Save button), and
  // re-render.
  function commitContainerGeometry(node) {
    if (!container) return;
    normalizeNodeBox(node); // a transformer resize lives in scaleX/scaleY — bake it first
    const fw = Math.min(Math.max(node.width(), minFrameSize(ghostW)), ghostW);
    const fh = Math.min(Math.max(node.height(), minFrameSize(ghostH)), ghostH);
    const fx = Math.min(Math.max(node.x(), ghostX), ghostX + ghostW - fw);
    const fy = Math.min(Math.max(node.y(), ghostY), ghostY + ghostH - fh);
    node.x(fx);
    node.y(fy);
    node.width(fw);
    node.height(fh);

    const wMM = pxToMm(fw);
    const hMM = pxToMm(fh);
    const xMM = pxToMm(fx - ghostX);
    // Bottom-left anchor: the lift from the physical rect's floor (bottom edge).
    const yMM = pxToMm(ghostY + ghostH - (fy + fh));

    const unchanged =
      Math.abs((container.adjusted_width_mm ?? 0) - wMM) < 1 &&
      Math.abs((container.adjusted_height_mm ?? 0) - hMM) < 1 &&
      Math.abs((container.adjusted_x_mm ?? 0) - xMM) < 1 &&
      Math.abs((container.adjusted_y_mm ?? 0) - yMM) < 1;

    // Mutate in place: this is the shared container object the modal and the
    // parent's containers array also hold, so they all see the new values.
    container.adjusted_width_mm = wMM;
    container.adjusted_height_mm = hMM;
    container.adjusted_x_mm = xMM;
    container.adjusted_y_mm = yMM;

    if (!unchanged && typeof onContainerChange === 'function') {
      onContainerChange({
        adjustedWidthMM: wMM,
        adjustedHeightMM: hMM,
        adjustedXMM: xMM,
        adjustedYMM: yMM,
      });
    }
    renderAll();
  }

  // Public (the modal calls this via bind:this): re-render from the current
  // container prop. The parent mutates the shared container object in place
  // after a save/reset — Svelte 5 in-place mutations don't re-trigger the
  // $effect below, so the canvas needs this explicit refresh.
  function refreshContainer() {
    renderAll();
  }

  // --- Drag end: edge snapping (+ perpendicular-edge auto-rotation) ---
  function handleDragEnd(mapping, stripRect) {
    const sx = stripRect.x();
    const sy = stripRect.y();
    let sw = stripRect.width();
    let sh = stripRect.height();

    const dropCX = sx + sw / 2;
    const dropCY = sy + sh / 2;
    const startCX = dragStart ? dragStart.cx : dropCX;
    const startCY = dragStart ? dragStart.cy : dropCY;
    dragStart = null;

    const uuid = mapping.mapping_uuid || 'new';
    const isSelected = editingUUID === uuid;
    const layoutSource = isSelected ? draft.layout : mapping.layout;
    // The strip's PRE-gesture dock edge (Rule F: a corner it left is handed
    // to the corner's other edge).
    const sourceEdge = isSelected ? draft.position : mapping.position;

    // The SAME decision the live preview used (the 20% dock target + the
    // 40 px perpendicular-edge auto-rotate): the strip lands exactly where
    // the ghost showed — possibly rotated with swapped axes.
    const decision = snapDecision(layoutSource, dropCX, dropCY, sw, sh, startCX, startCY, true, sourceEdge);

    // A strip that snaps to an edge docks flush + centred on it (fully
    // described by its position; symmetric overhang is allowed, so no
    // in-container clamp). Custom placements stay where dropped, clamped.
    let newX = sx;
    let newY = sy;
    if (decision) {
      sw = decision.w;
      sh = decision.h;
      stripRect.width(sw);
      stripRect.height(sh);
      newX = decision.x;
      newY = decision.y;
      if (decision.rotated) {
        draft.layout = decision.layout;
        if (!isSelected) {
          // A never-selected drag carries a stale draft — re-seed the pixel
          // range so the (rotated) dots re-derive from the real mapping.
          draft.pixel_start = mapping.pixel_start;
          draft.pixel_end = mapping.pixel_end;
        }
      }
    } else {
      newX = Math.max(ghostX, Math.min(newX, ghostX + ghostW - sw));
      newY = Math.max(ghostY, Math.min(newY, ghostY + ghostH - sh));
    }

    stripRect.x(newX);
    stripRect.y(newY);

    // Move pixel dots
    moveDots(mapping, stripRect);

    // Update draft. Docked strips keep zero offsets — the position field
    // alone describes them and centring re-derives on the next render.
    draft.mount_offset_x = decision ? 0 : pxToMm(newX - ghostX);
    draft.mount_offset_y = decision ? 0 : pxToMm(newY - ghostY);
    draft.position = decision ? decision.edge : 'custom';

    // The preview's job is done — the strip is now where the ghost showed.
    hideSnapPreview();
    gestureActive = false;
    updateSnapZones();

    // Emit the drag result to the parent AND persist it. This must work even
    // when the strip was never selected (emitDraft() is gated on editingUUID),
    // otherwise a plain drag would snap back to the stale position on the next
    // render.
    const existing = mappings.find(m => (m.mapping_uuid || 'new') === uuid) || mapping;
    const updated = {
      ...existing,
      mapping_uuid: existing.mapping_uuid || uuid,
      pixel_start: isSelected ? draft.pixel_start : existing.pixel_start,
      pixel_end: isSelected ? draft.pixel_end : existing.pixel_end,
      mount_offset_x: decision ? 0 : pxToMm(newX - ghostX),
      mount_offset_y: decision ? 0 : pxToMm(newY - ghostY),
      position: decision ? decision.edge : 'custom',
      layout: decision?.rotated ? decision.layout : mapping.layout,
    };
    snapTrace('drag-commit', updated);
    onMappingChange(updated);
    onMappingSave?.(updated);
    layer.batchDraw();
  }

  // --- Move pixel circles to follow the strip rect ---
  function moveDots(mapping, stripRect) {
    const uuid = mapping.mapping_uuid || 'new';
    const rect = stripRect;
    const horizontal = isHorizontal(draft.layout);
    const count = draft.pixel_end - draft.pixel_start + 1;
    if (count <= 0) return;

    const dots = [];
    for (let i = 0; i < count; i++) {
      const d = layer.findOne(`.strip-dot-${uuid}-${i}`);
      if (d) dots.push(d);
    }

    dots.forEach((d, i) => {
      let cx, cy;
      if (horizontal) {
        const spacing = rect.width() / count;
        cx = rect.x() + spacing * i + spacing / 2;
        cy = rect.y() + rect.height() / 2;
      } else {
        const spacing = rect.height() / count;
        cx = rect.x() + rect.width() / 2;
        cy = rect.y() + spacing * i + spacing / 2;
      }
      d.x(cx);
      d.y(cy);
    });
  }

  // --- Transform end: resize + rotate snap ---
  function handleTransformEnd() {
    const node = transformer.nodes()[0];
    if (!node) return;

    // Container frame transform: clamp strictly inside the physical footprint
    // and commit the mm dimensions/offset (no rotate — it is disabled for the
    // frame; no pixel bookkeeping — that is strip-only).
    const nodeName = typeof node.name === 'function' ? node.name() : node.name;
    if (nodeName === 'container-rect') {
      preTransform = null;
      commitContainerGeometry(node);
      gestureActive = false;
      updateSnapZones();
      return;
    }

    if (!editingUUID) return;

    // --- Rotation snap (always to the nearest 90°: the canvas offers the
    // four axis-aligned orientations only — free angles never persist) ---
    const snapped = Math.round(normDeg(node.rotation()) / 90) * 90;
    node.rotation(snapped);

    // Signed rotation since the gesture started (the drawn rect always
    // renders at rotation 0, so preTransform.rotation is normally 0).
    const preRot = preTransform ? normDeg(preTransform.rotation) : 0;
    let delta = normDeg(snapped) - preRot;

    // Determine post-orientation from the snapped rotation
    const vertical = orientationIsVertical(snapped);

    // --- Resolve geometry: a rotation preserves the pixel count (swaps axes);
    //     a same-orientation resize recomputes the count from the long axis. ---
    const mapping = mappings.find(m => (m.mapping_uuid || 'new') === editingUUID);
    // The one model (lib/led-geometry.js): a confirmed spec density implies
    // the pitch (1000 ÷ px/m) and beats a stale stored pitch — the resize
    // math must track the pitch the drawing uses, not the raw stored field.
    const actualPitch = mapping ? stripPitchMM(mapping) : DEFAULT_PITCH_MM;
    const thickMM = mapping?.strip_width_mm || 12;

    const preVertical = preTransform ? orientationIsVertical(preRot) : vertical;
    const rotated = preVertical !== vertical;

    // A 90° family change re-maps the pixel flow direction (LTR →
    // vertical-toptobottom CW / vertical-bottomtotop CCW …); a full 180°
    // turn keeps the orientation but reverses the flow; a same-orientation
    // resize keeps the stored direction untouched.
    const didRotate = rotated || Math.abs(delta) >= 179;
    if (didRotate) {
      draft.layout = rotateLayout(draft.layout, delta || 180);
    }

    // NOW bake the transformer's scale (and the snapped rotation) into
    // width/height, before the geometry math below: node.width()/height()
    // alone would still hold the pre-resize attributes. (The rotation is
    // read back through the client rect, so its zeroing here is safe.)
    normalizeNodeBox(node);

    if (rotated) {
      // Rotation: keep the pixel count, move the long axis to the new direction.
      const count = Math.max(1, draft.pixel_end - draft.pixel_start + 1);
      const lengthPx = count * actualPitch * scale;
      const thickPx = thickMM * scale;
      if (vertical) { node.width(thickPx); node.height(lengthPx); }
      else { node.width(lengthPx); node.height(thickPx); }
      // Keep the strip centred where it was before the rotation.
      if (preTransform) {
        const preCX = preTransform.x + preTransform.w / 2;
        const preCY = preTransform.y + preTransform.h / 2;
        node.x(preCX - node.width() / 2);
        node.y(preCY - node.height() / 2);
      }
    } else {
      // Same orientation: resize the length axis -> recompute the pixel count.
      const start = draft.pixel_start;
      if (vertical) {
        const newCount = Math.max(1, Math.round((node.height() / scale) / actualPitch));
        draft.pixel_end = start + newCount - 1;
        node.height(newCount * actualPitch * scale);
        node.width(thickMM * scale);
      } else {
        const newCount = Math.max(1, Math.round((node.width() / scale) / actualPitch));
        draft.pixel_end = start + newCount - 1;
        node.width(newCount * actualPitch * scale);
        node.height(thickMM * scale);
      }
    }

    // The strip's centre before this gesture (the auto-rotation sweep origin)
    const preCX = preTransform ? preTransform.x + preTransform.w / 2 : node.x() + node.width() / 2;
    const preCY = preTransform ? preTransform.y + preTransform.h / 2 : node.y() + node.height() / 2;
    preTransform = null;

    // Update position (edge snap logic) — the SAME decision the live preview
    // used, so the strip lands where the ghost showed: reposition the node
    // onto the docked geometry (rotated + swapped axes when the hitbox rule
    // fired) and zero the offsets (centring re-derives on every render).
    // An explicit rotate gesture wins (allowRotate = !didRotate): the user
    // already chose the orientation, so only a pure resize/move gesture
    // can auto-rotate.
    const decision = snapDecision(
      draft.layout,
      node.x() + node.width() / 2,
      node.y() + node.height() / 2,
      node.width(),
      node.height(),
      preCX, preCY,
      !didRotate,
      draft.position,
    );
    if (decision) {
      if (decision.rotated) {
        const ow = node.width();
        const oh = node.height();
        node.width(oh);
        node.height(ow);
        draft.layout = decision.layout;
      }
      node.x(decision.x);
      node.y(decision.y);
    }
    draft.position = decision ? decision.edge : 'custom';
    draft.mount_offset_x = decision ? 0 : pxToMm(node.x() - ghostX);
    draft.mount_offset_y = decision ? 0 : pxToMm(node.y() - ghostY);

    // The preview's job is done — the strip is now where the ghost showed.
    hideSnapPreview();
    gestureActive = false;
    updateSnapZones();

    // Redraw pixel dots
    const finalMapping = { ...mapping, mapping_uuid: editingUUID };
    moveDots(finalMapping, node);

    // Persist the committed geometry (resize / rotate / reposition all land
    // here) — the parent writes the mapping to the database.
    const updated = emitDraft();
    if (updated) onMappingSave?.(updated);
    renderAll();
  }

  // --- Emit current draft to parent (live) ---
  // Returns the emitted mapping object (null when nothing is selected) so a
  // commit site can persist it via onMappingSave.
  function emitDraft() {
    if (!editingUUID) return null;
    const existing = mappings.find(m => (m.mapping_uuid || 'new') === editingUUID);
    const updated = {
      ...(existing || { mapping_uuid: editingUUID }),
      pixel_start: draft.pixel_start,
      pixel_end: draft.pixel_end,
      mount_offset_x: draft.mount_offset_x,
      mount_offset_y: draft.mount_offset_y,
      position: draft.position,
      layout: draft.layout,
    };
    onMappingChange(updated);
    return updated;
  }

  // --- Lifecycle ---
  onMount(() => {
    initCanvas();
    window.addEventListener('led-highlight-active', onHighlightActive);
    window.addEventListener('led-highlight-done', onHighlightDone);
    window.addEventListener('wled-settings-updated', onSettingsUpdated);
    loadStatusColours();
    // Re-seed the locate highlight if an animation is already in flight: the
    // one-shot led_highlight_active WebSocket event fired while this canvas
    // was unmounted (e.g. locate triggered from the Books page or the Edit
    // Book modal before opening the details modal). The backend's registry is
    // the source of truth; expires_at bounds the safety timer. Best-effort —
    // a failed fetch simply leaves the canvas in its static state.
    if (container?.container_uuid) {
      getWLEDLocateState()
        .then((res) => {
          const entry = (res?.data || []).find((h) => h?.container_uuid === container.container_uuid);
          if (!entry) return;
          const expiresMs = new Date(entry.expires_at).getTime() - Date.now();
          if (expiresMs <= 0) return;
          if (entry.kind === 'held') {
            heldActive = true;
            heldColour = entry.color_hex || null;
            heldContext = entry.context === 'suggestion' ? 'suggestion' : 'return';
            armHeldSafetyMs(expiresMs + 2000);
            return;
          }
          highlightActive = true;
          armHighlightSafetyMs(expiresMs + 2000);
        })
        .catch(() => {});
    }
    const observer = new ResizeObserver(() => {
      if (stage && canvasEl) {
        stage.size({ width: canvasEl.clientWidth, height: canvasEl.clientHeight });
        renderAll();
      }
    });
    if (canvasEl) observer.observe(canvasEl);
  });

  onDestroy(() => {
    window.removeEventListener('led-highlight-active', onHighlightActive);
    window.removeEventListener('led-highlight-done', onHighlightDone);
    window.removeEventListener('wled-settings-updated', onSettingsUpdated);
    disarmHighlightSafety();
    disarmHeldSafety();
    cancelTintTween();
    if (stage) stage.destroy();
  });

  // Re-render when mappings, container, the locate highlight state, or the
  // resolved status colours change
  $effect(() => {
    const c = container;
    const m = mappings;
    const highlight = highlightActive; // read for tracking → redraw on change
    const held = heldActive; // read for tracking → redraw on change
    const heldCol = heldColour; // read for tracking → redraw on change
    const colours = statusColours; // read for tracking → redraw on change
    // Theme flip: the spine/shelf colours are resolved from the document
    // attribute at draw time, so a redraw is all the flip needs.
    const scheme = $theme; // read for tracking → redraw on theme flip
    void highlight, held, heldCol, colours, scheme;
    if (m && stage && c) {
      renderAll();
    }
  });

  // DEV-only inspection handle (development mode / vite dev servers only):
  // Konva 10.x exposes no DOM to stage back-reference, so browser-side
  // debugging of the canvas internals reads through this.
  if (DEV_TRACE) {
    window.__ccDebug = {
      get stage() { return stage; },
      get layer() { return layer; },
      get transformer() { return transformer; },
      get frameNode() { return frameNode; },
      get zoneGroup() { return zoneGroup; },
      get mappings() { return mappings; },
      get state() { return { editingUUID, containerSelected, gestureActive, readonly }; },
    };
  }
</script>

<div class="container-canvas" bind:this={editorWrap}>
  <div class="editor-canvas" style="height: {canvasHeight}px;" bind:this={canvasEl}></div>
</div>


