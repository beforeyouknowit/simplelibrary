<!--
  ShelvesCanvas — the all-shelves (aggregate) canvas for the Shelves page.

  The canvas world is in millimetres; every shelf renders at its TRUE
  physical scale:

    • aggregate view ("all"): every shelf, bottom-aligned per row, reflowing
      into a column count that tracks the viewport width. Each shelf is its
      own hex colour (full opacity) with container slots in a
      contrast-shifted version of it; simplified spines only when the
      spine_display setting is "all".
    • single-shelf view: the one shelf at its aggregate position, with the
      same 80%-brightness slots + full spines (non-present books at 50%
      ghosts, never text) + container ID labels.

  The ContainerDetail modal keeps the old blue/orange dual-rect scheme — this
  canvas is the summary surface. Book spines never render text here.

  Gestures (aggregate view): single click/tap = select (glow) — the body AND
  the container slots forward the gesture, so the whole shelf responds;
  Shift/⌘/Ctrl+click = toggle multi-select for group moves; a drag (while
  Edit Shelves mode is on) moves the whole selection — or just the clicked
  shelf, which then becomes the selection; double click/tap = animated
  zoom-in in BOTH views (the Edit Shelf modal was retired for the sidebar);
  the All-Shelves tab / Esc / an empty-canvas click =
  zoom back out + deselect (an empty click in the focused Edit-Containers
  view DESELECTS the container instead). The camera (view + scale +
  position) is remembered in LocalStorage. Smart zoom: a settled
  manual wheel-zoom or pan that makes one shelf dominate the viewport snaps
  the `view` to it (coverage hysteresis in, the user's manual camera
  preserved).

  The unified edit mode: ONE `editMode` state
  across both views (OFF by default — a fresh load starts locked).
    • aggregate view — the toolbar button reads "Edit Shelves": shelves are
      freely draggable (free 2D, world mm); Auto-Align (bottom-align each
      row, "snap to ground") + Undo appear right of the toggle (hidden while
      OFF); Save Layout / Discard Changes + the unsaved indicator appear in
      the toolbar centre (hidden while OFF; a "●" dot rides the toggle
      instead). The aggregate-only tools are HIDDEN (not disabled) in the
      focused view.
    • focused view — the button reads "Edit Containers": a single click
      selects a container (glow) for the sidebar's "Grid & containers"
      section (span / label / ignored); the shelf itself is not
      draggable; double-click still zooms in.
  Double-click ALWAYS zooms (the Edit Shelf modal was RETIRED in favour of
  the ShelfSidebar — its fields live there now; the sidebar saves via
  PATCH /shelves/:uuid + POST /containers/config). Shelf positions layer as:
  local unsaved drag overrides > saved canvas positions > the computed
  reflow. Save Layout bulk-persists the positions ((0,0) clears a shelf back
  to the computed reflow) and Discard throws them away. The unsaved-changes
  state (hasUnsavedChanges) is also the parent's shelf-switch guard (it
  protects against another browser instance clobbering a layout) and
  survives the mode being toggled off. The legend's Shelf swatch follows the
  selected shelf's colour.

  The reference-photo layer (aggregate view, Edit Shelves
  mode ON only): a shelf that has a photo (image_url) draws TWO Konva.Image
  copies of the decoded photo in shelf-LOCAL mm (so they follow shelf moves):
  a fully-opaque BOTTOM copy behind the body (visible in the overhang) and a
  TOP copy at the toolbar slider's opacity (LocalStorage, default 25%;
  selected/active photos never render below 66%). Photo geometry layers as:
  local unsaved overrides > stored photo_* > the upload default (125% of the
  shelf rect, centred). A single click on the top copy selects the photo
  (corner handles + an mm tooltip in the ContainerDetail canvas' style
  appear; click again / Esc / click away deselects); the top copy moves by
  drag, and the corners resize against the opposite corner. Adjusted photo
  geometry joins the unsaved-changes signal, the undo stack, Discard, and
  the Save Layout payload (photo_x/y/w/h per shelf).
-->
<script>
  import './ShelvesCanvas.css';
  import MaskedIcon from './icons/MaskedIcon.svelte';
  import { onMount, onDestroy } from 'svelte';
  import { IS_DEBUG_BUILD } from '../lib/dev-gate.js';
  import { SvelteMap } from 'svelte/reactivity';
  import Konva from 'konva';
  import ContainerDetailsModal from './ContainerDetailsModal.svelte';
  import {
    activeColourScheme,
    canvasTextFill,
    canvasTextHalo,
    spinePalette,
    spineOutline,
    neutralSpineFill,
    statusColoursFromSettings,
    heldStatusFill,
  } from '../lib/spine-colour.js';
  import { theme } from '../lib/stores.js';
  import {
    DEFAULT_SHELF_COLOUR,
    shelfSlotColour,
    slotLabelFill,
    shelfOutlineStroke,
  } from '../lib/shelf-colour.js';
  import {
    aggregateColumns,
    shelfDimsMM,
    layoutShelves,
    layoutContainers,
    aggregateBounds,
    savedShelfPosition,
    resolveShelfPositions,
    snapToGround,
    dominantShelf,
    shelfViewportCoverage,
    shelfJustVisibleCoverage,
  } from '../lib/shelf-grid.js';
  import { wheelZoomFactor } from '../lib/wheel-zoom.js';
  import { touchDistance, touchMidpoint, pinchScale } from '../lib/pinch-zoom.js';
  import { saveShelfLayout, getSettings, getWLEDLocateState, duplicateShelf } from '../lib/api.js';
  import { packSpines } from '../lib/shelf-spines.js';
  import { dockedStripOrigin, isHorizontalLayout, stripBodyMM, containedStripSize } from '../lib/led-geometry.js';

  let {
    shelves = [],
    containers = [],
    books = [],
    ledMappings = [],
    spineDisplay = 'selected', // "all" | "selected" | "none" (Settings > Display)
    view = $bindable('all'), // "all" (aggregate) or a shelf UUID
    // The unified edit mode: ONE state across both
    // views. In the aggregate view it is "Edit Shelves" (shelves drag,
    // Auto-Align / Undo / Save Layout / Discard appear); when a shelf is
    // focused it is "Edit Containers" (click a container to select it for
    // the sidebar's Grid & containers section). OFF by default — a fresh load
    // starts locked. Double-click ALWAYS zooms (the Edit Shelf modal was
    // retired for the sidebar). Unsaved changes survive toggling the mode —
    // the toggle carries a "●" dot while dirty.
    editMode = $bindable(false),
    // The container selection in the zoomed view while edit mode is on:
    // a multi-selection (an array of UUIDs) plus its PRIMARY member
    // (`selectedContainerUUID`, the last one touched). The canvas glows
    // every member; the parent's sidebar "Grid & containers" section edits
    // the primary. Both are exposed two-way so the Shelves page can read /
    // clear the selection without touching Konva.
    selectedContainerUUID = $bindable(null),
    containerSelection = $bindable([]),
    // The docked sidebar's occlusion (the parent's sidebarVisible / side):
    // the camera fits the UN-OCCLUDED stage region so a focused shelf never
    // hides behind the panel.
    sidebarVisible = false,
    sidebarSide = 'right', // 'left' | 'right' (only meaningful when sidebarVisible)
    navigate = () => {}, // app view switcher (passed through to the container modal's Inbox CTA)
    onDataChanged = () => {}, // container modal closed → parent refreshes data
    onDiscarded = () => {}, // layout discarded from a guard prompt → parent completes its pending switch
    onDuplicated = () => {}, // [Duplicate] succeeded (new shelf UUID) → parent re-loads + focuses the copy
    // Enter (with a container selected) → focus the parent's docked sidebar.
    onFocusSidebar = () => {},
  } = $props();

  // --- Konva runtime refs ---
  let stageEl = null;
  let stage = null;
  let layer = null;

  // Reactive zoom display (the only Konva-derived UI state).
  let scale = $state(1);
  let zoomInputValue = $state('100');

  // Aggregate selection: single click selects, Shift/⌘/Ctrl+click
  // toggles multi-select for group moves. Double click zooms in.
  let selection = $state([]);

  // Local position overrides (uuid → {x, y}, world mm) that sit on top of the
  // saved canvas positions and the computed reflow; Save Layout persists them,
  // Discard throws them away.
  let posOverrides = $state({});
  // Reference-photo geometry overrides:
  // uuid → {x, y, w, h} in world mm, RELATIVE TO THE SHELF'S TOP-LEFT (the
  // photo renders inside the shelf's Konva group, so it follows every shelf
  // move for free). Save Layout persists them alongside the positions.
  let photoOverrides = $state({});
  // The shelf whose reference photo is selected on the canvas ([] or [uuid]).
  // A single click on the photo's top copy selects it (and clears the shelf's
  // selection — one active edit target at a time); while selected, the top
  // copy brightens, the bottom copy hides, and corner handles + the mm
  // tooltip appear for resizing. Click the photo again / Esc / click away to
  // deselect.
  let photoSelection = $state([]);
  // Undo history: deep-copied {pos, photo} snapshot pairs, one per committed
  // change (a shelf move, a photo move/resize, or an Auto-Align that moved).
  let posHistory = $state([]);
  let layoutSaving = $state(false);

  // Locate-animation highlight (ported from the ContainerDetail modal canvas):
  // the uuid of the container whose WLED locate animation is currently running
  // (null = none). App re-emits the backend's led-highlight-active / _done
  // WebSocket events as window events; while set, THIS canvas glows that
  // container's slot outline + LED strip in the locate colour (both views),
  // so the locate indicator stays visible after the modal closes.
  let locatingContainerUUID = $state(null);
  // Held "highlight available" glow: the uuids of the
  // containers whose LED strips are pulsing for a fit-suggestion / return
  // flow. App re-emits the backend's led-highlight-active / _done events as
  // window events; the kind "held" entries land here (the locate entries land
  // in locatingContainerUUID). While listed, the canvas glows each container's
  // slot outline + LED summaries in the held colour (the persisted
  // colour_suggested_return / color_return by flow context, or the payload's
  // colour when the server sends one).
  let heldContainerUUIDs = $state([]);
  let heldColour = $state(null);
  // The flow context of the held light: "suggestion" (fit
  // candidates) or "return" (the pre-split default when the backend predates
  // the context field) — picks the matching status token as fallback.
  let heldContext = $state('return');
  // Status colours from the persisted WLED settings (DB = source of truth),
  // with the CSS tokens as the fallback until/without a settings fetch.
  let statusColours = $state(statusColoursFromSettings(null));

  function applyStatusColours(wled) {
    statusColours = statusColoursFromSettings(wled);
  }
  function onStatusSettingsUpdated(e) {
    applyStatusColours(e.detail);
  }
  // Bounded safety timer for the locate glow: the server's led_highlight_done
  // event is the normal turn-off, but if that event is ever lost (a WebSocket
  // reconnect gap, a stalled write) the glow must still self-clear. Armed
  // slightly PAST the animation's real end so it never fights the real
  // lifecycle — it only catches the lost done event.
  let locateSafetyTimer = null;
  function armLocateSafetyMs(ms) {
    if (locateSafetyTimer) clearTimeout(locateSafetyTimer);
    if (ms > 0) {
      locateSafetyTimer = setTimeout(() => {
        locateSafetyTimer = null;
        locatingContainerUUID = null;
      }, ms);
    }
  }
  function disarmLocateSafety() {
    if (locateSafetyTimer) {
      clearTimeout(locateSafetyTimer);
      locateSafetyTimer = null;
    }
  }
  // The held glow's bounded safety timer: the server releases the light (and
  // broadcasts done) when the flow resolves; if that event is ever lost, the
  // backstop from the event's duration bounds how long the glow can linger.
  let heldSafetyTimer = null;
  function armHeldSafetyMs(ms) {
    if (heldSafetyTimer) clearTimeout(heldSafetyTimer);
    if (ms > 0) {
      heldSafetyTimer = setTimeout(() => {
        heldSafetyTimer = null;
        heldContainerUUIDs = [];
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
  function onLocateHighlightActive(e) {
    const uuid = e.detail?.container_uuid;
    if (!uuid) return;
    // kind "held" = the held suggestion/return light; everything
    // else is the timed locate animation.
    if (e.detail?.kind === 'held') {
      if (!heldContainerUUIDs.includes(uuid)) {
        heldContainerUUIDs = [...heldContainerUUIDs, uuid];
      }
      if (e.detail?.color_hex) heldColour = e.detail.color_hex;
      heldContext = e.detail?.context === 'suggestion' ? 'suggestion' : 'return';
      const durationSecs = Number(e.detail?.duration) > 0 ? Number(e.detail.duration) : 300;
      armHeldSafetyMs((durationSecs + 5) * 1000);
      return;
    }
    locatingContainerUUID = uuid;
    const durationSecs = Number(e.detail?.duration) > 0 ? Number(e.detail.duration) : 10;
    armLocateSafetyMs((durationSecs + 5) * 1000);
  }
  function onLocateHighlightDone(e) {
    const uuid = e.detail?.container_uuid;
    if (e.detail?.kind === 'held') {
      heldContainerUUIDs = heldContainerUUIDs.filter((u) => u !== uuid);
      if (heldContainerUUIDs.length === 0) {
        heldColour = null;
        heldContext = 'return';
        disarmHeldSafety();
      }
      return;
    }
    if (uuid === locatingContainerUUID) {
      locatingContainerUUID = null;
      disarmLocateSafety();
    }
  }
  // The unsaved-changes signal: position OR photo-geometry overrides.
  const hasUnsavedChanges = $derived(
    Object.keys(posOverrides).length > 0 || Object.keys(photoOverrides).length > 0
  );

  // The container selection only exists in the zoomed
  // Edit-Containers view: the mode toggling off (or the view leaving the
  // focused shelf, however that happens — tabs, smart-zoom, Esc) clears the
  // whole selection (every member + the primary) with it, so a stale
  // target can't outlive its context.
  function clearContainerSelection() {
    if (containerSelection.length === 0 && selectedContainerUUID === null) return;
    containerSelection = [];
    selectedContainerUUID = null;
  }

  // Toggle a container's membership in the multi-selection; the primary
  // follows the last touch (shared by modifier-clicks and shift+arrows).
  function toggleContainerSelection(uuid) {
    const next = containerSelection.includes(uuid)
      ? containerSelection.filter((u) => u !== uuid)
      : [...containerSelection, uuid];
    containerSelection = next;
    selectedContainerUUID = next.includes(uuid) ? uuid : (next[next.length - 1] ?? null);
  }

  // Move the primary container selection to the nearest neighbour in the
  // given grid direction — the keyboard twin of a slot click. Plain acts
  // like a plain click (collapse the selection to the neighbour); additive
  // (shift) acts like a modifier-click (toggle membership, primary follows).
  // Nothing in the direction → no move. Absorbed (span-covered) cells keep
  // their own grid coordinates, so they are navigable exactly as clickable.
  function moveContainerSelection(dr, dc, additive) {
    const shelf = shelves.find((s) => s.shelf_uuid === view);
    if (!shelf) return;
    const cells = containers.filter((c) => c.belongs_to_shelf === shelf.shelf_uuid);
    const anchor = cells.find((c) => c.container_uuid === selectedContainerUUID);
    if (!anchor) return;
    const ar = Number(anchor.grid_row) || 0;
    const ac = Number(anchor.grid_column) || 0;
    let best = null;
    let bestKey = null;
    for (const c of cells) {
      if (c.container_uuid === anchor.container_uuid) continue;
      const r = Number(c.grid_row) || 0;
      const col = Number(c.grid_column) || 0;
      // Strictly ahead in the pressed direction (origin-cell coordinates).
      const ahead =
        dr !== 0 ? (dr > 0 ? r > ar : r < ar) : dc > 0 ? col > ac : col < ac;
      if (!ahead) continue;
      // Nearest in the pressed axis, then nearest in the cross axis.
      const key =
        dr !== 0
          ? [Math.abs(r - ar), Math.abs(col - ac)]
          : [Math.abs(col - ac), Math.abs(r - ar)];
      if (!bestKey || key[0] < bestKey[0] || (key[0] === bestKey[0] && key[1] < bestKey[1])) {
        best = c;
        bestKey = key;
      }
    }
    if (!best) return;
    if (additive) toggleContainerSelection(best.container_uuid);
    else {
      containerSelection = [best.container_uuid];
      selectedContainerUUID = best.container_uuid;
    }
  }

  $effect(() => {
    const mode = editMode; // tracked
    const v = view; // tracked
    if (!mode || v === 'all') clearContainerSelection();
  });

  // The photo overlay opacity: a toolbar slider (visible
  // while Edit Shelves is on and any shelf has a photo), remembered per user
  // in LocalStorage, defaulting to 25%. A selected/active photo never renders
  // below 66% (Math.max at draw time), so the slider is a floor, not a cap.
  const PHOTO_OPACITY_KEY = 'shelves.photo.opacity.v1';
  function readPhotoOpacity() {
    try {
      const v = parseFloat(localStorage.getItem(PHOTO_OPACITY_KEY));
      if (Number.isFinite(v)) return Math.max(0, Math.min(1, v));
    } catch {
      // Storage unavailable (private mode) — fall through to the default.
    }
    return 0.25;
  }
  let photoOpacity = $state(readPhotoOpacity());
  $effect(() => {
    const v = photoOpacity; // tracked
    try {
      localStorage.setItem(PHOTO_OPACITY_KEY, String(v));
    } catch {
      // non-fatal
    }
  });
  // Exposed on the component instance (Svelte 5 exports → bind:this) so the
  // parent's shelf-switch guard can read it live (and the tab row's
  // "All Shelves" button can drive the same deselect + zoom-out).
  export { hasUnsavedChanges, promptUnsavedChanges, goToAll };

  // Viewport width drives the aggregate reflow column count.
  let viewportWidth = $state(typeof window !== 'undefined' ? window.innerWidth : 1024);
  const columns = $derived(aggregateColumns(viewportWidth));
  const isAggregate = $derived(view === 'all');

  // Books keyed by their container (Book.last_location is a ContainerUUID),
  // and LED mappings keyed by their container — one pass each per render.
  //
  // VALUE-form $derived (the IIFE) on purpose: the getter form
  // ($derived(() => obj)) does not resolve member access (map[uuid]) from
  // non-reactive contexts such as the render loop — it reads back as an
  // opaque object. The value form computes the real object, so both tracked
  // and plain reads behave identically.
  const booksByContainer = $derived(
    (() => {
      const map = {};
      for (const b of books) {
        if (!b.last_location) continue;
        (map[b.last_location] ||= []).push(b);
      }
      return map;
    })()
  );

  const mappingsByContainer = $derived(
    (() => {
      const map = {};
      for (const m of ledMappings) {
        if (!m.belongs_to_container) continue;
        (map[m.belongs_to_container] ||= []).push(m);
      }
      return map;
    })()
  );

  // Legend swatch colours (the canonical shelf colour + its slot derivation).
  const defaultSlotFill = shelfSlotColour(DEFAULT_SHELF_COLOUR);
  // The Shelf swatch follows the most-recently-selected shelf's own
  // colour (the canonical default when nothing is selected).
  const legendShelfFill = $derived(
    (shelves.find((s) => s.shelf_uuid === selection[selection.length - 1]) || {}).fill_colour ||
      DEFAULT_SHELF_COLOUR
  );

  // --- Container details modal (single-shelf view: click a slot) ---
  let showContainerModal = $state(false);
  let selectedContainer = $state(null);

  // The parent's switch guard: real — the prompt covers the
  // multi-user case (another browser instance editing the same layout).
  function promptUnsavedChanges() {
    if (!hasUnsavedChanges) return true;
    if (!window.confirm('Hold on, you have unsaved layout changes. Do you want to discard them?')) return false;
    discardLayout();
    onDiscarded(); // the parent completes its pending shelf switch
    return true;
  }

  // --- Plain (non-reactive) bookkeeping ---
  let renderTimer = 0;
  let saveTimer = 0;
  let cameraToken = 0; // cancels in-flight camera animations
  let initialFitDone = false; // the one-time mount fit / saved-camera apply
  let savedCamera = null; // { view, scale, x, y } read from LocalStorage
  let lastView = view;
  // Last seen shelf-UUID set (membership, order-insensitive) — the
  // added/removed re-fit effect compares against it.
  let lastShelfSig = null;
  // The last selection-CHANGING shelf click { time, uuid } — feeds the manual
  // double-click detection in shelfSelect (Konva's own dblclick dies in the
  // rebuild click 1 triggers; see the comment there).
  let lastShelfClick = null;
  // Deferred multi-selection deselect (empty-canvas click) — pending while a
  // Konva double-click window is open, so a double-click on EMPTY canvas can
  // cancel it (a double-click outside any shelf is ignored).
  let emptyDeselectTimer = null;
  // In-flight shelf drag (aggregate): the start position (node accessors)
  // + the member UUIDs the delta applies to on dragend.
  let dragState = null; // { startX, startY, members: [uuid, ...] } | null
  // In-flight reference-photo gesture: the top-copy position move
  // or a corner resize — the pre-gesture geometry + what it needs to commit.
  // While set, render() is suppressed (a rebuild would destroy the very node
  // Konva is dragging, exactly as with shelf drags).
  let photoDragState = null; // { uuid, kind, box, anchor?, startX, startY, selectedBefore, widgets? } | null
  // Decoded reference photos (uuid → { url, img: HTMLImageElement }). Loading
  // is fire-and-forget: an onload queues a re-render, and a photo still
  // decoding simply paints nothing until it is ready.
  let imageCache = new SvelteMap();

  // --- Camera fit (ported from the old CanvasArea) ---
  // How much of the stage the content should fill when fitted, by viewport:
  // phones/tablets are width-first and fill 90% (85% landscape) so a short
  // mobile canvas never shrinks the content below the width target; desktop
  // fills 80% of the tight fit (the historical behaviour).
  function viewportFillProfile() {
    const w = window.innerWidth || 1024;
    const landscape = window.innerWidth > window.innerHeight;
    if (w <= 767) return { fill: landscape ? 0.85 : 0.9, padding: 24, widthFirst: true };
    if (w <= 1023) return { fill: landscape ? 0.85 : 0.9, padding: 24, widthFirst: true };
    return { fill: 0.8, padding: 60, widthFirst: false };
  }

  // --- Sidebar occlusion (the docked ShelfSidebar panel) ---
  // The panel's dimensions mirror ShelfSidebar.css (kept in sync there):
  // a 320px column docked to the canvas's left or right edge (full height);
  // at <=767px it becomes a full-width BOTTOM SHEET, max-height 60% of the
  // whole canvas AREA (tabs + toolbar band + stage). The camera fits and
  // centres the UN-OCCLUDED stage region instead, so a focused shelf is never
  // hidden behind the panel.
  const SIDEBAR_COLUMN = 320; // ShelfSidebar.css .shelf-sidebar { width: 320px }
  const SIDEBAR_SHEET_BREAKPOINT = 767; // ShelfSidebar.css @media (max-width: 767px)
  const SIDEBAR_SHEET_FRACTION = 0.6; // the sheet's max-height: 60% of the area
  // The tabs + toolbar band above the stage (a fudge — the parent measures
  // the toolbar, not the band): the sheet's 60% is of the whole area, so
  // only the part of it BELOW the stage top occludes the stage.
  const SIDEBAR_SHEET_BAND = 160;
  function sidebarInset(stageW, stageH) {
    if (!sidebarVisible) return { top: 0, right: 0, bottom: 0, left: 0 };
    if (viewportWidth > SIDEBAR_SHEET_BREAKPOINT) {
      // The docked column. A full-height estimate is safe: it can only
      // over-zoom-out, never let the shelf sit under the panel.
      return sidebarSide === 'left'
        ? { top: 0, right: 0, bottom: 0, left: SIDEBAR_COLUMN }
        : { top: 0, right: SIDEBAR_COLUMN, bottom: 0, left: 0 };
    }
    // The phone bottom sheet: 60% of (stage + band); the 40% of the area
    // above the sheet top sits over the band, so the stage occlusion is
    // 0.6 * stage + 0.6 * band (capped at the stage height).
    const bottom = Math.min(
      stageH,
      stageH * SIDEBAR_SHEET_FRACTION + SIDEBAR_SHEET_BAND * SIDEBAR_SHEET_FRACTION
    );
    return { top: 0, right: 0, bottom, left: 0 };
  }

  // Centre of the un-occluded stage region (replaces the raw
  // stage.width()/2 + stage.height()/2 centring; identical when the sidebar
  // is off). The parent only ever shows the sidebar in a FOCUSED view, so
  // this never affects the All-shelves aggregate view.
  function fitCentre(stageW, stageH) {
    const inset = sidebarInset(stageW, stageH);
    return {
      x: inset.left + (stageW - inset.left - inset.right) / 2,
      y: inset.top + (stageH - inset.top - inset.bottom) / 2,
    };
  }

  function fitScaleFor(contentW, contentH, stageW, stageH) {
    const { fill, padding, widthFirst } = viewportFillProfile();
    const inset = sidebarInset(stageW, stageH);
    const availW = Math.max(1, stageW - padding * 2 - inset.left - inset.right);
    const availH = Math.max(1, stageH - padding * 2 - inset.top - inset.bottom);
    const widthFit = availW / Math.max(1, contentW);
    const heightFit = availH / Math.max(1, contentH);
    return widthFirst ? Math.min(widthFit * fill, heightFit * 2) : Math.min(widthFit, heightFit) * fill;
  }

  // Wheel / button zoom is clamped to [0.05, 10]; fitted scales may legally
  // go deeper (a wide aggregate zooms out to "see everything").
  function clampScale(s) {
    return Math.max(0.005, Math.min(10, s));
  }

  // --- Camera control ---
  function setCamera(newScale, newX, newY) {
    cameraToken++; // cancel any in-flight animation
    stage.scale({ x: newScale, y: newScale });
    stage.position({ x: newX, y: newY });
    scale = newScale;
    zoomInputValue = String(Math.round(newScale * 100));
    layer.batchDraw();
    queueSaveView();
  }

  // Ease the camera to a target (used for every view change: tabs, canvas
  // gestures, the All-shelves button, Esc).
  function animateCameraTo(target, duration = 350) {
    const token = ++cameraToken;
    const from = { scale: stage.scaleX(), x: stage.x(), y: stage.y() };
    if (typeof requestAnimationFrame !== 'function') {
      // Non-visual environments (unit tests without pretendToBeVisual).
      setCamera(target.scale, target.x, target.y);
      queueRender(); // screen-constant geometry must settle at the new scale
      return;
    }
    const t0 = performance.now();
    const frame = (now) => {
      if (token !== cameraToken) return; // superseded
      const t = Math.min(1, (now - t0) / duration);
      const e = 1 - Math.pow(1 - t, 3); // ease-out cubic
      const s = from.scale + (target.scale - from.scale) * e;
      stage.scale({ x: s, y: s });
      stage.position({
        x: from.x + (target.x - from.x) * e,
        y: from.y + (target.y - from.y) * e,
      });
      scale = s;
      zoomInputValue = String(Math.round(s * 100));
      layer.batchDraw();
      if (t < 1) requestAnimationFrame(frame);
      else {
        queueSaveView();
        // Screen-constant geometry (labels, glow, strokes) was drawn at the
        // scale the render happened at, not the target — re-render once the
        // tween lands or the labels settle at the wrong on-screen size.
        queueRender();
      }
    };
    requestAnimationFrame(frame);
  }

  // Effective aggregate positions (overrides > saved > computed reflow) — the
  // one source for the scene AND the camera, so a dragged shelf tracks the
  // camera fitters (fit-to-all includes its new position).
  function effectivePositions() {
    return resolveShelfPositions(shelves, { columns, overrides: posOverrides });
  }

  // --- The reference-photo layer ---

  // The upload default geometry: 125% of the shelf rect, centred on it
  // (x = y = -12.5% of the shelf's dimensions, so the photo overhangs every
  // edge equally and the user must resize it to taste). Shelf-local mm,
  // relative to the shelf's top-left corner.
  function photoDefaultGeometry(shelf) {
    const { w, h } = shelfDimsMM(shelf);
    return { x: -w * 0.125, y: -h * 0.125, w: w * 1.25, h: h * 1.25 };
  }

  // Does the shelf carry EXPLICIT stored photo geometry? The backend clears
  // photo_* to zeros on photo upload/delete, so all-zero = "use the default"
  // (and a zero is impossible for a real photo, since w/h must be > 0).
  function photoHasStoredGeometry(shelf) {
    return (shelf.photo_w ?? 0) > 0 && (shelf.photo_h ?? 0) > 0;
  }

  // The effective photo geometry the scene renders: the local (unsaved)
  // override > the stored geometry > the upload default.
  function effectivePhotoGeometry(shelf) {
    const o = photoOverrides[shelf.shelf_uuid];
    if (o) return o;
    if (photoHasStoredGeometry(shelf)) {
      return { x: shelf.photo_x ?? 0, y: shelf.photo_y ?? 0, w: shelf.photo_w, h: shelf.photo_h };
    }
    return photoDefaultGeometry(shelf);
  }

  // Decode a shelf's reference photo into the cache (idempotent per URL).
  // Loading is fire-and-forget: onload queues a re-render (the photo pops in
  // when ready); a decode failure drops the entry (an undecodable HEIC in a
  // browser without HEIC support simply renders no photo).
  function ensureShelfImage(shelf) {
    const url = shelf.image_url;
    if (!url) return;
    const existing = imageCache.get(shelf.shelf_uuid);
    if (existing && existing.url === url) return;
    const img = new Image();
    img.onload = () => queueRender();
    img.onerror = () => imageCache.delete(shelf.shelf_uuid);
    img.src = url;
    imageCache.set(shelf.shelf_uuid, { url, img });
  }

  // The minimum reference-photo size (mm) a corner resize can shrink to (kept
  // just above the 8px screen-constant handle so the handle never covers the
  // whole box).
  const MIN_PHOTO_SIZE = 20;

  // The four resize corners: each is dragged against the OPPOSITE corner (the
  // fixed anchor), which resizes AND repositions the box in one gesture.
  const PHOTO_CORNERS = [
    { id: 'tl', cursor: 'nwse-resize', anchor: (b) => ({ x: b.x + b.w, y: b.y + b.h }) },
    { id: 'tr', cursor: 'nesw-resize', anchor: (b) => ({ x: b.x, y: b.y + b.h }) },
    { id: 'bl', cursor: 'nesw-resize', anchor: (b) => ({ x: b.x + b.w, y: b.y }) },
    { id: 'br', cursor: 'nwse-resize', anchor: (b) => ({ x: b.x, y: b.y }) },
  ];

  // A resize box from the fixed anchor + the dragged corner (both shelf-local
  // mm): the two points' bounding box, clamped so it never flips across the
  // anchor or shrinks below MIN_PHOTO_SIZE.
  function photoBoxFromAnchorCorner(anchor, corner) {
    let x = Math.min(anchor.x, corner.x);
    let y = Math.min(anchor.y, corner.y);
    let w = Math.abs(corner.x - anchor.x);
    let h = Math.abs(corner.y - anchor.y);
    if (w < MIN_PHOTO_SIZE) {
      x = corner.x < anchor.x ? anchor.x - MIN_PHOTO_SIZE : anchor.x;
      w = MIN_PHOTO_SIZE;
    }
    if (h < MIN_PHOTO_SIZE) {
      y = corner.y < anchor.y ? anchor.y - MIN_PHOTO_SIZE : anchor.y;
      h = MIN_PHOTO_SIZE;
    }
    return { x, y, w, h };
  }

  // Screen-constant corner-handle layout (the ContainerDetail canvas'
  // transformer handles, same look: white squares with a dark outline).
  const PHOTO_HANDLE_SIZE = 8; // px on screen (÷ stage scale → world mm)

  function placePhotoHandles(handles, box, strokeScale) {
    const hs = PHOTO_HANDLE_SIZE / strokeScale;
    const pts = {
      tl: { x: box.x, y: box.y },
      tr: { x: box.x + box.w, y: box.y },
      bl: { x: box.x, y: box.y + box.h },
      br: { x: box.x + box.w, y: box.y + box.h },
    };
    for (const hw of handles) {
      const p = pts[hw.id];
      hw.node.x(p.x - hs / 2);
      hw.node.y(p.y - hs / 2);
    }
  }

  // The mm readout shown while a photo is selected — the ContainerDetail
  // canvas' adjusted-rect tooltip, same style (12px on screen, scheme-aware
  // fill + halo): follows the photo's top-right corner, flipping inside near
  // the stage edges. `groupPos` is the shelf group's world position (the tip
  // renders inside the group; the edge test needs the stage-space point).
  function placePhotoTip(tip, box, groupPos, strokeScale) {
    const pad = 8 / strokeScale;
    const fs = 12 / strokeScale;
    tip.text(`${Math.round(box.w)} × ${Math.round(box.h)} mm`);
    const approxW = tip.text().length * fs * 0.6 + 10;
    let x = box.x + box.w + pad;
    let y = box.y - fs - pad;
    if (stage && stage.scaleX() > 0) {
      const right = stage.x() + (groupPos.x + x + approxW) * stage.scaleX();
      if (right > stage.width() - 4) x = box.x - approxW - pad;
      const top = stage.y() + (groupPos.y + y) * stage.scaleX();
      if (top < 4) y = box.y + pad;
    }
    tip.x(x);
    tip.y(y);
  }

  // Camera that centres the (single) shelf, fitted to its physical size —
  // centred on the un-occluded region (clear of the docked sidebar).
  function shelfCentredCamera(shelf) {
    const { w, h } = shelfDimsMM(shelf);
    const pos = effectivePositions()[shelf.shelf_uuid] ?? { x: 0, y: 0 };
    const c = fitCentre(stage.width(), stage.height());
    const s = clampScale(fitScaleFor(w, h, stage.width(), stage.height()));
    return {
      scale: s,
      x: c.x - (pos.x + w / 2) * s,
      y: c.y - (pos.y + h / 2) * s,
    };
  }

  // Camera that fits the whole aggregate (label headroom included) —
  // centred on the un-occluded region (a no-op in practice: the sidebar is
  // never visible in the All-shelves view).
  function allShelvesCamera() {
    if (!shelves.length) return null;
    const bounds = aggregateBounds(shelves, effectivePositions());
    if (!bounds) return null;
    const c = fitCentre(stage.width(), stage.height());
    const s = clampScale(fitScaleFor(bounds.width, bounds.height, stage.width(), stage.height()));
    return {
      scale: s,
      x: c.x - (bounds.x + bounds.width / 2) * s,
      y: c.y - (bounds.y + bounds.height / 2) * s,
    };
  }

  function cameraForView() {
    if (view === 'all') return allShelvesCamera();
    const shelf = shelves.find((s) => s.shelf_uuid === view);
    return shelf ? shelfCentredCamera(shelf) : allShelvesCamera();
  }

  // --- Smart zoom (focused-shelf snap) ---
  //
  // The `view` and the camera were two independent dials: wheel-zooming deep
  // into one shelf left the app in aggregate mode (the tabs, click routing,
  // and the Edit-Containers sidebar all key off `view`). These policies close
  // that gap: when a manual wheel-zoom or pan SETTLES, the shelf that now
  // dominates the viewport becomes the `view` — the camera itself is never
  // touched (the one-shot suppressReFit flag makes the view effect below skip
  // its fit animation), so the user keeps exactly the frame they built.
  // --- Thresholds (calibrated against real-world probe data) ---
  // The perceived snap-in moments measured 0.265 / 0.327 / 0.391 AREA across
  // the calibration library's three shelves — because a shelf's maximum AREA
  // coverage is bounded by the viewport's ASPECT ratio (a square shelf fully
  // visible in the calibration's 2.31-wide window caps at ~0.42), the old
  // 0.7 in-threshold was unreachable without cropping the shelf. AREA stays
  // the metric of record (the calibration data: it correctly ranked the
  // studied shelf as dominant in all three samples — including one where a
  // side-sliver had the higher max-axis but only 8% area). in = 0.25: the
  // lowest trigger, so focus engages within a couple of wheel ticks of the
  // all-shelves frame; safe from self-snapping because evaluation only runs
  // after a USER gesture (never on the landing frame). out = 0.20: pinned in
  // the final calibration from the ZOOM-OUT probes — the resting points
  // measured C 0.399, B 0.269, A 0.192 AREA (all fully visible, at a
  // consistent ~0.4–0.6× each shelf's just-fits area). 0.20 releases at the
  // A rest (0.192 < 0.20) while HOLDING at the B/C rests (0.269/0.399 >
  // 0.20); every release lands with the shelf fully visible (0.20 < all
  // three just-fits caps — 0.34/0.43/0.97 in the calibration window — so the
  // original "released before I could even see the whole shelf" complaint
  // stays fixed); the [0.20, 0.25] dead-band is a 25% linear hysteresis, so
  // no flapping. A visibility guard (snapOutThreshold) additionally caps the
  // release at the shelf's just-fully-visible coverage, so an extreme-aspect
  // shelf can never release while still cropped.
  const SNAP_IN_COVERAGE = 0.25;
  const SNAP_OUT_COVERAGE = 0.20;
  const SNAP_SETTLE_MS = 250;
  // One-shot, consumed by the view effect: "this view change came from a
  // smart-zoom snap — do NOT re-fit the camera".
  let suppressReFit = false;
  // The settle timer — the evaluation runs only after the gesture pauses.
  let snapSettleTimer = 0;

  // The snap-OUT release threshold for a FOCUSED shelf at this frame: the
  // coverage threshold, capped by the shelf's just-fully-visible coverage —
  // the focused view must never release while the shelf is still CROPPED.
  // For a shelf whose just-fits cap sits at/above the threshold the min()
  // is a no-op (typical shelves all cap ≥ 0.34); for an extreme-aspect
  // shelf (very tall in a wide window, or the reverse) the cap DEFERS the
  // release until the whole shelf is visible. A null shelf (a dead view)
  // falls back to the plain threshold.
  function snapOutThreshold(shelf, viewport) {
    return shelf
      ? Math.min(SNAP_OUT_COVERAGE, shelfJustVisibleCoverage(shelf, viewport))
      : SNAP_OUT_COVERAGE;
  }

  function requestSnapEvaluation() {
    clearTimeout(snapSettleTimer);
    snapSettleTimer = setTimeout(() => {
      snapSettleTimer = 0;
      if (!stage || !layer) return;
      if (dragState || photoDragState) return; // never mid-gesture
      if (showContainerModal) return; // the modal covers the canvas
      const camera = { scale: stage.scaleX(), x: stage.x(), y: stage.y() };
      const viewport = { w: stage.width(), h: stage.height() };
      const positions = effectivePositions();
      const best = dominantShelf(shelves, positions, camera, viewport);
      if (!best) return;
      let target = null;
      if (view === 'all') {
        // Snap IN: a shelf now dominates the viewport.
        if (best.coverage >= SNAP_IN_COVERAGE) target = best.shelf_uuid;
      } else {
        const current = shelves.find((s) => s.shelf_uuid === view);
        const curCov = current
          ? shelfViewportCoverage(current, positions[view], camera, viewport)
          : 0;
        // Snap OUT: the focused shelf has shrunk enough to hand the view
        // back (panned away / zoomed out past it) — the release threshold
        // is the coverage threshold capped by the just-fully-visible
        // coverage, so the focused view never releases while the shelf is
        // still cropped (a no-op for normal shelves).
        if (current && curCov < snapOutThreshold(current, viewport)) {
          target = 'all';
        } else if (best.shelf_uuid !== view && best.coverage >= SNAP_IN_COVERAGE) {
          // Pan-FOLLOW: a DIFFERENT shelf now dominates.
          target = best.shelf_uuid;
        }
      }
      if (!target || target === view) return;
      // A view change clears the active edit targets (one focus at a time).
      selection = [];
      photoSelection = [];
      clearContainerSelection();
      suppressReFit = true; // the view effect consumes this — no re-fit
      view = target;
    }, SNAP_SETTLE_MS);
  }

  // --- The focus DIM — non-focused shelves fade to
  // 25% opacity while the view is a single shelf (snapped-in or tabbed-in),
  // and fade back on the way out (250 ms smoothstep). The user's manual
  // camera is untouched — only the sibling groups' opacity moves.
  //
  // `dimT` is a PLAIN value, not $state: the Konva scene is rebuilt by the
  // 30 ms render cycle, and the fade loop animates the drawn groups' opacity
  // directly between rebuilds. A rebuild mid-fade re-creates the nodes at
  // the SAME dimT, so the loop continues seamlessly on the new nodes.
  const DIMMED_SHELF_OPACITY = 0.25;
  const DIM_FADE_MS = 250;
  let dimT = 0; // 0 = all bright … 1 = non-focused shelves fully dimmed
  let dimAnimToken = 0; // cancels a superseded fade
  let dimRaf = 0;
  // shelf_uuid → its drawn group (rebuilt every render): the fade's targets.
  let shelfNodeMap = new SvelteMap();

  // The opacity of ONE drawn shelf group under the current view + fade: the
  // focused shelf (and every shelf in the all view) is full-bright; a
  // non-focused sibling sits between 1 and DIMMED_SHELF_OPACITY by dimT; an
  // ignored shelf keeps its 50% ghost base either way. A shelf carrying an
  // ACTIVE locate/held glow stays full-bright so the indicator is never
  // dimmed away.
  function shelfGroupOpacity(shelf) {
    const base = shelf.ignored ? 0.5 : 1;
    if (view === 'all' || view === shelf.shelf_uuid) return base;
    for (const c of containers) {
      if (c.belongs_to_shelf !== shelf.shelf_uuid) continue;
      if (c.container_uuid === locatingContainerUUID || heldContainerUUIDs.includes(c.container_uuid)) {
        return base;
      }
    }
    return base * (1 - dimT * (1 - DIMMED_SHELF_OPACITY));
  }

  // Ease the dim between the current dimT and `target`, live-updating the
  // drawn shelf groups (a render rebuild picks the same value up, so the two
  // never disagree).
  function startDimTransition(target, duration = DIM_FADE_MS) {
    if (dimT === target) return;
    const from = dimT;
    const token = ++dimAnimToken;
    const start = performance.now();
    cancelAnimationFrame(dimRaf);
    const step = () => {
      if (token !== dimAnimToken) return; // superseded by a newer view change
      // Measure elapsed time against performance.now() (the SAME clock as
      // `start` above), not the rAF timestamp: real browsers agree between
      // the two, but the vitest/jsdom rAF timestamp sits on a different time
      // base and would drive `t` far outside [0, 1].
      const t = Math.min(1, (performance.now() - start) / duration);
      dimT = from + (target - from) * (t * t * (3 - 2 * t)); // smoothstep
      for (const [uuid, node] of shelfNodeMap) {
        if (!node || node.destroyed) continue;
        const shelf = shelves.find((s) => s.shelf_uuid === uuid);
        if (shelf) node.opacity(shelfGroupOpacity(shelf));
      }
      if (layer) layer.batchDraw();
      if (t < 1) dimRaf = requestAnimationFrame(step);
      else dimT = target;
    };
    dimRaf = requestAnimationFrame(step);
  }

  // The remembered camera is trusted only if the view's CURRENT content still
  // displays sanely under it. The layout may have changed since the save (a
  // shelf resized or re-arranged, shelves added or deleted, a window resized)
  // — restored verbatim, a stale deep zoom-out renders the content as
  // invisible dust in a corner (it read as a broken canvas), and a stale pan
  // can put it off-screen entirely. Dust = < 60 px on a side.
  function savedCameraUsable(saved) {
    if (!saved || !stage) return false;
    let box = null;
    if (saved.view === 'all') {
      box = aggregateBounds(shelves, effectivePositions());
    } else {
      const shelf = shelves.find((s) => s.shelf_uuid === saved.view);
      if (shelf) {
        const { w, h } = shelfDimsMM(shelf);
        const p = effectivePositions()[shelf.shelf_uuid] ?? { x: 0, y: 0 };
        box = { x: p.x, y: p.y, width: w, height: h };
      }
    }
    if (!box) return true; // no content yet (data still loading) — keep prior behaviour
    const onW = box.width * saved.scale;
    const onH = box.height * saved.scale;
    if (onW < 60 || onH < 60) return false;
    // The content box must intersect the (possibly resized) viewport.
    const cx = saved.x + (box.x + box.width / 2) * saved.scale;
    const cy = saved.y + (box.y + box.height / 2) * saved.scale;
    return cx > -onW / 2 && cx < stage.width() + onW / 2 && cy > -onH / 2 && cy < stage.height() + onH / 2;
  }

  // Mount-time restore: keep the remembered view; keep the remembered
  // camera ONLY while it still displays the current content sanely (above) —
  // otherwise the one-time mount fit re-fits.
  function restoreSavedCamera() {
    const saved = readSavedCamera();
    if (!saved) return;
    const shelfExists = saved.view === 'all' || shelves.some((s) => s.shelf_uuid === saved.view);
    if (!shelfExists) return;
    if (saved.view !== 'all') {
      view = saved.view; // two-way: the parent's tabs sync too
      lastView = saved.view;
    }
    // The remembered *frame* is only valid for the shelf SET that existed
    // when it was saved. An add/remove elsewhere — the Settings demo-data
    // buttons, a wizard save, a CSV import (adding demo data on the Settings
    // page and returning here — the stale frame won over the fit) — makes any
    // old frame stale even if it still displays sanely.
    // Keep the remembered view for continuity, drop the camera → the one-time
    // mount fit re-fits the new arrangement. Pre-sig storage entries (no
    // `sig` field) fail the check once and self-heal on the next save.
    if (saved.sig !== shelfSig()) return;
    if (savedCameraUsable(saved)) savedCamera = saved;
  }

  // Navigation — everything funnels through `view`; the camera effect below
  // animates to the new target. (Konva handlers read `view` as a plain
  // value — current at call time, no reactivity needed.)
  function goToShelf(uuid) {
    if (!shelves.some((s) => s.shelf_uuid === uuid)) return;
    selection = [];
    photoSelection = []; // photos never render in the single-shelf view
    clearContainerSelection();
    if (view !== uuid) view = uuid;
  }

  function goToAll() {
    selection = [];
    photoSelection = [];
    clearContainerSelection();
    if (view !== 'all') view = 'all';
  }

  // --- Duplicate shelf ---
  let duplicating = $state(false);

  // The duplicate target: in the aggregate view exactly ONE selected shelf
  // (the button stays disabled for no / multi selections); in the focused
  // view the focused shelf itself. null = the button is disabled.
  function duplicateTargetUUID() {
    if (view === 'all') return selection.length === 1 ? selection[0] : null;
    return view !== 'all' ? view : null;
  }

  async function handleDuplicate() {
    const target = duplicateTargetUUID();
    if (!target || duplicating) return;
    duplicating = true;
    try {
      const res = await duplicateShelf(target);
      if (res.status === 201 && res.success) {
        // The parent re-loads + focuses the copy; on the canvas it lands at
        // the end of the shelf row (the server's SuggestCanvasPosition).
        onDuplicated(res.data && res.data.shelf ? res.data.shelf.shelf_uuid : null);
      } else {
        console.error('[ShelvesCanvas] Duplicate failed:', res.status, res.error || res);
      }
    } finally {
      duplicating = false;
    }
  }

  function doResetView() {
    if (!stage || !layer) return;
    const cam = cameraForView();
    if (cam) {
      setCamera(cam.scale, cam.x, cam.y);
      queueRender(); // settle screen-constant geometry at the new scale
    }
  }

  function doZoomIn() {
    if (!stage) return;
    zoomCentered(Math.min(10, stage.scaleX() * 1.15));
  }

  function doZoomOut() {
    if (!stage) return;
    zoomCentered(Math.max(0.05, stage.scaleX() / 1.15));
  }

  function zoomCentered(newScale) {
    const stageW = stage.width();
    const stageH = stage.height();
    const oldScale = stage.scaleX();
    const worldX = (stageW / 2 - stage.x()) / oldScale;
    const worldY = (stageH / 2 - stage.y()) / oldScale;
    stage.scale({ x: newScale, y: newScale });
    stage.position({
      x: stageW / 2 - worldX * newScale,
      y: stageH / 2 - worldY * newScale,
    });
    scale = newScale;
    zoomInputValue = String(Math.round(newScale * 100));
    layer.batchDraw();
    queueSaveView();
    queueRender(); // settle screen-constant geometry at the new scale
    // The ± buttons and the typed % are manual zoom sources too:
    // a settled step can cross a snap threshold (the wheel/pan paths already
    // evaluate; this keeps the app's own zoom controls smart as well).
    requestSnapEvaluation();
  }

  // Apply zoom from the typed input field (on Enter or blur).
  function applyZoomInput() {
    if (!stage) return;
    const pct = parseInt(zoomInputValue, 10);
    if (isNaN(pct) || pct < 5 || pct > 1000) {
      zoomInputValue = String(Math.round(scale * 100));
      return;
    }
    zoomCentered(pct / 100);
  }

  // The toolbar zoom slider: a linear 5–1000% range
  // input, two-way synced with the number box. Its value derives from the
  // same `scale` state every zoom source writes, so wheel / double-click /
  // [Reset View] / the step buttons move it for free; dragging it runs the
  // SAME centered-zoom path (clamped to the existing 5–1000% floor/cap), so
  // the number box, the saved view and the smart-zoom snap all follow.
  // Log-scale slider mapping: the slider's 0–100 position maps
  // exponentially to the 5–1000 % zoom range. This makes the left edge
  // (low zoom) fine-grained and the right edge (high zoom) coarse,
  // matching perceptual zoom sensitivity.
  const ZOOM_MIN = 0.05;
  const ZOOM_MAX = 10;
  const ZOOM_RATIO = Math.log(ZOOM_MAX / ZOOM_MIN);

  const zoomSliderValue = $derived(
    Math.round(100 * Math.log(Math.min(ZOOM_MAX, Math.max(ZOOM_MIN, scale)) / ZOOM_MIN) / ZOOM_RATIO)
  );

  function onZoomSliderInput(e) {
    if (!stage) return;
    const pos = parseInt(e.target.value, 10);
    if (Number.isNaN(pos) || pos < 0 || pos > 100) return;
    const newScale = ZOOM_MIN * Math.exp((pos / 100) * ZOOM_RATIO);
    zoomCentered(newScale);
  }

  // --- LocalStorage view persistence (shelves.canvas.v1) ---
  const STORAGE_KEY = 'shelves.canvas.v1';

  // The shelf-set membership signature (order-insensitive). Stored with the
  // remembered camera so a mount can detect that the shelf set changed since
  // the save (demo-data buttons, wizard, CSV import) and re-fit instead of
  // restoring a stale frame.
  function shelfSig() {
    return shelves.map((s) => s.shelf_uuid).sort().join('|');
  }

  function queueSaveView() {
    clearTimeout(saveTimer);
    saveTimer = setTimeout(saveViewNow, 250);
  }

  function saveViewNow() {
    if (!stage) return;
    try {
      localStorage.setItem(
        STORAGE_KEY,
        JSON.stringify({ view, scale: stage.scaleX(), x: stage.x(), y: stage.y(), sig: shelfSig() })
      );
    } catch {
      // Storage unavailable (private mode) — non-fatal.
    }
  }

  function readSavedCamera() {
    try {
      const raw = localStorage.getItem(STORAGE_KEY);
      if (!raw) return null;
      const saved = JSON.parse(raw);
      if (!saved || typeof saved !== 'object') return null;
      if (!Number.isFinite(saved.scale) || !Number.isFinite(saved.x) || !Number.isFinite(saved.y)) return null;
      if (saved.view !== 'all' && typeof saved.view !== 'string') return null;
      return saved;
    } catch {
      return null;
    }
  }

  // --- Scene drawing (world units = mm) ---
  //
  // NOTE: the render() below sources shelf positions from effectivePositions()
  // (overrides > saved > computed reflow), never from a raw layoutShelves() call.

  // The "effective" box book spines pack inside: the canvas-adjusted (virtual)
  // rect when set, else the physical cell. Bottom-left anchored, clamped
  // inside the physical cell (mirrors the ContainerDetail modal + fit logic).
  function effectiveBox(container, cell) {
    const vW = Math.min(Math.max(container.adjusted_width_mm ?? cell.w, 1), cell.w);
    const vH = Math.min(Math.max(container.adjusted_height_mm ?? cell.h, 1), cell.h);
    const offX = Math.min(Math.max(container.adjusted_x_mm ?? 0, 0), Math.max(0, cell.w - vW));
    const lift = Math.min(Math.max(container.adjusted_y_mm ?? 0, 0), Math.max(0, cell.h - vH));
    return { x: cell.x + offX, y: cell.y + cell.h - lift - vH, w: vW, h: vH };
  }

  // The summary LED strip: a plain white rect (no pixel dots — those are the
  // ContainerDetail canvas's), docked flush to the configured edge of the
  // PHYSICAL cell and clamped to it (oversized strips clamp rather than
  // overhang on the summary canvas). Returns box-local geometry or null.
  function ledSummaryGeometry(mapping, cellW, cellH) {
    const numPixels = Math.max(0, mapping.pixel_end - mapping.pixel_start + 1);
    if (numPixels <= 0) return null;
    const thick = mapping.strip_width_mm > 0 ? mapping.strip_width_mm : 12;
    // The one model (lib/led-geometry.js) — the same body length the
    // ContainerDetail canvas draws: a confirmed strip length wins, else the
    // span × the effective pitch (a confirmed spec density implies it).
    const length = stripBodyMM(mapping);
    // The shared containment rule (lib/led-geometry.js): the body clamps to
    // the cell (the long side to its edge, the thickness to the other) —
    // the same rule the ContainerDetail canvas applies to the ghost rect.
    const { w, h } = containedStripSize(length, thick, cellW, cellH, isHorizontalLayout(mapping.layout));
    const origin = dockedStripOrigin(mapping.position || 'top', cellW, cellH, w, h);
    return { x: origin.x, y: origin.y, w, h };
  }

  // Bright, high-luminance blue — the selection glow colour (kept brighter
  // than the old flat ring so the glow reads on any shelf colour).
  const SELECTION_GLOW = '#8fd0ff';

  function drawContainer(group, shelf, container, cell, ctx) {
    const slotStroke = 1 / ctx.strokeScale;
    // The locate-animation highlight for THIS container (both views): a
    // brighter outline in the locate colour + LED strips glowing in it, the
    // same indication the ContainerDetail modal canvas draws.
    const isLocating = locatingContainerUUID === container.container_uuid;
    // The held "highlight available" glow (suggestion candidates / the return
    // container) uses the persisted held colour for its context (or the
    // payload's).
    const isHeld = heldContainerUUIDs.includes(container.container_uuid);
    const heldFill = isHeld ? (heldColour || heldStatusFill(statusColours, heldContext)) : null;
    const locateColour = (isLocating ? statusColours.locating : null) || heldFill;
    // A cell ABSORBED into a span
    // (the `spanned_by` pointer) is INVISIBLE outside the zoomed
    // Edit-Containers view: the spanner's union rect covers it, and drawing
    // it (even ghosted) underneath would just add noise. In the zoomed Edit
    // view it still draws as a ghost (it is ignored=true, so the isGhost
    // path below covers it) so the user can select it and see the
    // "part of the span of …" note.
    const isAbsorbed = !!container.spanned_by;
    if (isAbsorbed && (ctx.aggregate || !ctx.editMode)) {
      return;
    }
    // An ignored (turned off) container renders as a GHOST (dashed slot,
    // 50%) in EVERY view — zoomed and aggregate: reserved space, visibly off,
    // in the aggregate too (a turned-off compartment must not read as usable
    // shelf space once zoomed out). In the ZOOMED view it can only be
    // SELECTED/inspected while the Edit mode is on (the click handler below
    // swallows non-edit clicks); in the AGGREGATE view the ghost is
    // visual-only — slot clicks still select / zoom the shelf.
    const isGhost = !!container.ignored;
    const ghostOpacity = isGhost ? 0.5 : 1;
    // A container in the zoomed Edit-Containers view's multi-selection
    // (the sidebar edits the primary member): a glow in the
    // shelf-selection colour, drawn on every member.
    const isContainerSelected =
      !ctx.aggregate &&
      ctx.editMode &&
      ctx.containerSelection.includes(container.container_uuid);

    // 1. Container slot — the contrast-shifted shelf colour.
    const slot = new Konva.Rect({
      x: cell.x,
      y: cell.y,
      width: cell.w,
      height: cell.h,
      fill: ctx.slotFill,
      stroke: locateColour || ctx.outline,
      strokeWidth: isLocating || isHeld ? 4 / ctx.strokeScale : slotStroke,
      dash: isGhost ? [8 / ctx.strokeScale, 6 / ctx.strokeScale] : [],
      opacity: ghostOpacity,
      listening: true,
      name: `slot-${container.container_uuid}`,
    });
    group.add(slot);

    // 2. LED strip summaries (white, docked + clamped to the physical edge).
    for (const mapping of mappingsByContainer[container.container_uuid] || []) {
      const geo = ledSummaryGeometry(mapping, cell.w, cell.h);
      if (!geo) continue;
      group.add(
        new Konva.Rect({
          x: cell.x + geo.x,
          y: cell.y + geo.y,
          width: geo.w,
          height: geo.h,
          fill: locateColour || '#ffffff',
          stroke: 'rgba(0, 0, 0, 0.45)',
          strokeWidth: slotStroke,
          opacity: ghostOpacity,
          listening: false,
          name: `led-${mapping.mapping_uuid}`,
        })
      );
    }

    // 3. Book spines — packed inside the effective (virtual) box. Never text
    //    on this canvas; non-present books draw at 50% (single view only).
    const containerBooks = booksByContainer[container.container_uuid] || [];
    const drawSpines = ctx.aggregate ? ctx.spineDisplay === 'all' : ctx.spineDisplay !== 'none';
    if (drawSpines && containerBooks.length > 0) {
      const box = effectiveBox(container, cell);
      const presentOnly = ctx.aggregate && ctx.spineDisplay === 'all';
      for (const p of packSpines(containerBooks, box.w, box.h, { presentOnly })) {
        group.add(
          new Konva.Rect({
            x: box.x + p.x,
            y: box.y + p.y,
            width: p.w,
            height: p.h,
            fill: spinePalette(p.book, ctx.scheme).fill,
            ...spineOutline(ctx.scheme),
            opacity: (p.faded ? 0.5 : 1) * ghostOpacity,
            cornerRadius: Math.min(2, p.w / 4),
            listening: false,
            name: `spine-${p.book.book_uuid || p.book.isbn13 || 'x'}`,
          })
        );
      }
    }

    // 4. Container ID label — single-shelf view only (the aggregate keeps the
    //    calm summary; the ContainerDetail modal shows the full numbers).
    //    Constant screen size, padded from the top-left, and pushed clear of
    //    a top/left-docked LED strip so it never sits on the white summary
    //    rect. No halo copy and no stroke: the fill is luminance-derived
    //    from the slot (dark text on light slots, light on dark) and bold,
    //    which reads cleanly on its own — the stroked/haloed version read
    //    like white text with a black outline.
    if (!ctx.aggregate && container.display_label) {
      const labelSize = 12 / ctx.strokeScale;
      let leftPad = 8 / ctx.strokeScale;
      let topPad = 8 / ctx.strokeScale;
      for (const mapping of mappingsByContainer[container.container_uuid] || []) {
        const geo = ledSummaryGeometry(mapping, cell.w, cell.h);
        if (!geo) continue;
        if (mapping.position === 'top') {
          topPad = Math.max(topPad, geo.y + geo.h + 6 / ctx.strokeScale);
        } else if (mapping.position === 'left') {
          leftPad = Math.max(leftPad, geo.x + geo.w + 6 / ctx.strokeScale);
        }
      }
      group.add(
        new Konva.Text({
          x: cell.x + leftPad,
          y: cell.y + topPad,
          text: container.display_label,
          fontSize: labelSize,
          fontFamily: 'Inter Display, sans-serif',
          // Konva Text has no fontWeight attribute — fontStyle is the
          // bold switch (a fontWeight config would be silently ignored).
          fontStyle: 'bold',
          fill: slotLabelFill(ctx.slotFill),
          opacity: ghostOpacity,
          listening: false,
          name: `container-label-${container.container_uuid}`,
        })
      );
    }

    // 5. Container selection glow (zoomed Edit-Containers view)
    //    — the same blurred-edge treatment as the shelf-selection ring.
    if (isContainerSelected) {
      group.add(
        new Konva.Rect({
          x: cell.x - 4 / ctx.strokeScale,
          y: cell.y - 4 / ctx.strokeScale,
          width: cell.w + 8 / ctx.strokeScale,
          height: cell.h + 8 / ctx.strokeScale,
          stroke: SELECTION_GLOW,
          strokeWidth: 4 / ctx.strokeScale,
          shadowColor: SELECTION_GLOW,
          shadowBlur: 10 / ctx.strokeScale,
          shadowOpacity: 0.66,
          listening: false,
          name: `container-ring-${container.container_uuid}`,
        })
      );
    }

    // 6. Slot events — aggregate: forward to the shelf selection handlers;
    //    single + Edit Containers: SELECT the container for the sidebar —
    //    a plain click selects it (collapsing any multi-selection to it, or
    //    deselecting it if it is the sole member), and a modifier-click
    //    toggles its membership; single, non-edit: open the container
    //    details modal — EXCEPT an ignored (turned off) container, which is
    //    only inspectable in the Edit mode (a non-edit click on it is
    //    swallowed: no modal, no zoom-out, it simply does nothing).
    if (ctx.aggregate) {
      slot.on('click tap', ctx.shelfSelect);
      slot.on('dblclick dbltap', ctx.shelfDbl);
    } else {
      slot.on('click tap', (e) => {
        e.cancelBubble = true;
        if (view !== shelf.shelf_uuid) {
          // A DIMMED sibling's slot is inert context — the click-away above.
          if (editMode) clearContainerSelection();
          else goToAll();
          return;
        }
        if (editMode) {
          const uuid = container.container_uuid;
          // (e.evt is absent/bare on synthetic events from the unit-test
          // Konva mock — treat that as a plain click.)
          const mod = !!(e.evt && (e.evt.shiftKey || e.evt.metaKey || e.evt.ctrlKey));
          if (mod) {
            toggleContainerSelection(uuid);
          } else if (containerSelection.length > 1) {
            // Plain click on a member of a multi: collapse to this one.
            containerSelection = [uuid];
            selectedContainerUUID = uuid;
          } else {
            // Sole member (or none selected): plain click toggles it.
            containerSelection = containerSelection.includes(uuid) ? [] : [uuid];
            selectedContainerUUID = containerSelection.includes(uuid) ? uuid : null;
          }
        } else if (!container.ignored) {
          openContainerModal(container);
        }
      });
    }
  }

  function drawShelf(shelf, pos, ctx) {
    const fill = shelf.fill_colour || DEFAULT_SHELF_COLOUR;
    const slotFill = ctx.slotFills.get(shelf.shelf_uuid) ?? shelfSlotColour(fill);
    const { w, h } = shelfDimsMM(shelf);

    // The group's opacity carries every per-shelf dim: ignored shelves
    // render as 50% ghosts, and a non-focused sibling fades to 25% in a
    // single-shelf view (the focus dim) — its containers,
    // spines, labels and LED summaries all inherit the fade.
    const group = new Konva.Group({
      x: pos.x,
      y: pos.y,
      opacity: shelfGroupOpacity(shelf),
      name: `shelf-${shelf.shelf_uuid}`,
      // Draggable in the aggregate view only while Edit Shelves
      // mode is on (off by default — the arrangement starts locked).
      draggable: ctx.aggregate && ctx.editMode,
    });
    layer.add(group);
    // The dim-fade's live-update target (re-registered every render, so the
    // loop always addresses the CURRENTLY drawn group, not a destroyed one).
    shelfNodeMap.set(shelf.shelf_uuid, group);

    // 0. Reference photo. Rendered only in the
    // ALL-SHELVES view while Edit Shelves mode is ON, and only for shelves
    // that have a photo (never in the zoomed single-shelf view, never with
    // the mode off — zero visual noise). Two copies of the same decoded image,
    // both in shelf-LOCAL mm inside this group (so the photo follows every
    // shelf move for free):
    //   • bottom copy — behind the body, fully opaque; the photo is visible
    //     exactly where it overhangs the shelf's edges (hidden while the top
    //     copy is selected/active, to avoid the double image);
    //   • top copy — above everything in the shelf at the toolbar slider's
    //     opacity; the interactive one (select / move / corner-resize).
    const photoVisible = ctx.aggregate && ctx.editMode && !!shelf.image_url;
    const photoActive = photoVisible && ctx.photoSelection.includes(shelf.shelf_uuid);
    const imgEl = photoVisible ? (imageCache.get(shelf.shelf_uuid)?.img ?? null) : null;
    const photoGeo = photoVisible ? effectivePhotoGeometry(shelf) : null;
    let photoBottom = null;
    if (photoGeo) {
      photoBottom = new Konva.Image({
        x: photoGeo.x,
        y: photoGeo.y,
        width: photoGeo.w,
        height: photoGeo.h,
        image: imgEl,
        opacity: 1,
        visible: !photoActive,
        listening: false,
        name: `photo-bottom-${shelf.shelf_uuid}`,
      });
      group.add(photoBottom);
    }

    // 1. Shelf body — full opacity in the shelf's own colour.
    const body = new Konva.Rect({
      x: 0,
      y: 0,
      width: w,
      height: h,
      fill,
      stroke: ctx.outline,
      strokeWidth: 2 / ctx.strokeScale,
      listening: true,
      name: `shelf-body-${shelf.shelf_uuid}`,
    });
    group.add(body);

    // 2. Shelf label above the shelf — constant SCREEN size (÷ stage scale)
    //    so it stays legible at the fitted zoom, centred on the shelf; phones
    //    drop the dimensions line. A halo copy sits behind the main text:
    //    a single node stroked 3px wide paints the stroke OVER the fill and
    //    read as an illegible blob at fit scale.
    const phone = viewportWidth <= 600;
    let labelSize = (phone ? 11 : 14) / ctx.strokeScale;
    const labelText =
      `${shelf.letter} — ${shelf.description || 'Untitled'}` +
      (phone ? '' : ` (${Math.round(w)}×${Math.round(h)}mm)`);
    const labelHalo = canvasTextHalo(ctx.scheme);
    const LABEL_LINE_H = 1.3;
    const makeShelfLabel = (halo) =>
      new Konva.Text({
        x: 0,
        y: 0, // re-anchored below: the BOTTOM edge sits a fixed pad above the shelf
        width: w,
        align: 'center',
        text: labelText,
        fontSize: labelSize,
        lineHeight: LABEL_LINE_H,
        fontFamily: 'Inter Display, sans-serif',
        fill: halo ? labelHalo : canvasTextFill(ctx.scheme),
        stroke: halo ? labelHalo : null,
        strokeWidth: halo ? 2 / ctx.strokeScale : 0,
        shadowForStrokeEnabled: true,
        listening: false,
        name: `shelf-label-${halo ? 'halo-' : ''}${shelf.shelf_uuid}`,
      });
    const shelfLabel = makeShelfLabel(false);
    // Never let the label outgrow its shelf (the fitted zoom is the target).
    const textW = typeof shelfLabel.getTextWidth === 'function' ? shelfLabel.getTextWidth() : 0;
    if (textW > w * 0.96) {
      labelSize *= (w * 0.92) / textW;
      shelfLabel.fontSize(labelSize);
    }
    // BOTTOM-ANCHOR the label: measure its (possibly wrapped) height and place
    // it so the bottom edge sits a constant screen pad above the shelf top. A
    // two-line label therefore grows UPWARD and can never collide with the
    // shelf rect (the old fixed top-offset let wrapped lines overflow down
    // into it), and its size no longer depends on the line count.
    const labelPad = (phone ? 4 : 6) / ctx.strokeScale;
    const labelH =
      typeof shelfLabel.height === 'function' && shelfLabel.height() > 0
        ? shelfLabel.height()
        : labelSize * LABEL_LINE_H;
    const labelY = -labelH - labelPad;
    shelfLabel.y(labelY);
    const labelHaloNode = makeShelfLabel(true);
    labelHaloNode.y(labelY);
    group.add(labelHaloNode); // halo behind…
    group.add(shelfLabel); // …main text on top.

    // 3. Shelf-level events — defined BEFORE the container loop so the slots
    //    (which cover most of the shelf) can forward them; without forwarding
    //    only the peripheral body would respond to select / double-click.
    const shelfSelect = (e) => {
      e.cancelBubble = true;
      if (view !== 'all') {
        if (view !== shelf.shelf_uuid) {
          // A DIMMED sibling is "away" from the focused shelf: the same
          // action as an empty-canvas click (edit mode deselects the
          // container instead of zooming out).
          if (editMode) clearContainerSelection();
          else goToAll();
        }
        return;
      }
      // Modifier keys toggle membership (multi-select for group moves); a
      // plain click replaces the selection with this shelf. (e.evt is
      // absent/bare on synthetic events from the unit-test Konva mock.)
      const mod = !!(e.evt && (e.evt.shiftKey || e.evt.metaKey || e.evt.ctrlKey));
      if (mod) {
        selection = selection.includes(shelf.shelf_uuid)
          ? selection.filter((u) => u !== shelf.shelf_uuid)
          : [...selection, shelf.shelf_uuid];
        lastShelfClick = null; // modifier gestures don't start a double-click
        disarmEmptyDeselect();
        return;
      }
      disarmEmptyDeselect(); // a shelf click supersedes any pending empty-click
      if (selection.includes(shelf.shelf_uuid)) {
        // Already selected → this click changes nothing, so NO rebuild →
        // Konva's native dblclick (same-node identity within its window)
        // still works and owns the gesture — unless THIS is the second click
        // of a double-click on a shelf that was NOT selected before: click 1
        // changed the selection, the ~30 ms render rebuild replaced every
        // node, and Konva's dblclick requires BOTH clicks on the same node
        // instance (Stage: lastClick.shape === clickTarget), so it can never
        // fire — the user was forced into a triple-click (select, then double-
        // click). The expected motion is ONE double-click = select + open, in
        // both the normal view and Edit Mode. Detect that pair manually, on the same
        // window Konva uses, and run the double-click action ourselves.
        if (
          lastShelfClick &&
          lastShelfClick.uuid === shelf.shelf_uuid &&
          performance.now() - lastShelfClick.time < Konva.dblClickWindow
        ) {
          lastShelfClick = null;
          return shelfDbl(e);
        }
        lastShelfClick = null;
        return;
      }
      selection = [shelf.shelf_uuid];
      lastShelfClick = { time: performance.now(), uuid: shelf.shelf_uuid };
    };
    const shelfDbl = (e) => {
      e.cancelBubble = true;
      if (view !== 'all') return;
      // The Edit Shelf modal was retired for the sidebar: double-click
      // ALWAYS zooms in, in every edit state — the shelf's fields live in
      // the sidebar, and the sidebar only exists in the focused view.
      goToShelf(shelf.shelf_uuid);
    };
    body.on('click tap', shelfSelect);
    body.on('dblclick dbltap', shelfDbl);

    // 4. Containers (slots + LED summaries + spines + ID labels; the slots
    //    forward the shelf events above in the aggregate view).
    const shelfContainers = containers.filter((c) => c.belongs_to_shelf === shelf.shelf_uuid);
    // `layout` maps container_uuid → {x, y, w, h} (the cell; w/h are the
    // PHYSICAL size — the virtual rect packs inside it, not the other way).
    const { layout: cellLayout } = layoutContainers(shelf, shelfContainers);
    for (const container of shelfContainers) {
      const cell = cellLayout[container.container_uuid];
      if (!cell) continue;
      drawContainer(group, shelf, container, cell, { ...ctx, slotFill, shelfSelect, shelfDbl });
    }

    // 5. Selection glow (aggregate view) — a bright edge plus a blurred
    //    shadow (10px, 66% opacity) so the shelf reads as GLOWING when
    //    selected; constant screen-width; multi-select draws one on every
    //    selected shelf.
    if (ctx.aggregate && ctx.selection.includes(shelf.shelf_uuid)) {
      group.add(
        new Konva.Rect({
          x: -4 / ctx.strokeScale,
          y: -4 / ctx.strokeScale,
          width: w + 8 / ctx.strokeScale,
          height: h + 8 / ctx.strokeScale,
          stroke: SELECTION_GLOW,
          strokeWidth: 4 / ctx.strokeScale,
          shadowColor: SELECTION_GLOW,
          shadowBlur: 10 / ctx.strokeScale,
          shadowOpacity: 0.66,
          listening: false,
          name: `shelf-ring-${shelf.shelf_uuid}`,
        })
      );
    }

    // 7. Reference photo — the top copy + (while selected) the corner handles
    //    + the mm tooltip.
    if (photoGeo) {
      // A selected/active photo never renders below 66% (the in-gesture look);
      // otherwise it sits at the toolbar slider value.
      const topOpacity = photoActive ? Math.max(ctx.photoOpacity, 0.66) : ctx.photoOpacity;
      const photoTop = new Konva.Image({
        x: photoGeo.x,
        y: photoGeo.y,
        width: photoGeo.w,
        height: photoGeo.h,
        image: imgEl,
        opacity: topOpacity,
        listening: true,
        draggable: true,
        cursor: 'pointer',
        name: `photo-top-${shelf.shelf_uuid}`,
      });
      group.add(photoTop);

      // A single click TOGGLES the photo's selection (and clears the shelf's
      // selection — one active edit target at a time). Konva fires click
      // after a tap but suppresses it after a real drag, so this coexists
      // with the position move below. A double click zooms in, exactly like
      // the shelf body (the Edit Shelf modal was retired for the sidebar).
      photoTop.on('click tap', (e) => {
        e.cancelBubble = true;
        if (view !== 'all') return;
        if (photoSelection.includes(shelf.shelf_uuid)) {
          photoSelection = [];
        } else {
          photoSelection = [shelf.shelf_uuid];
          if (selection.includes(shelf.shelf_uuid)) selection = [];
        }
      });
      photoTop.on('dblclick dbltap', shelfDbl);

      // Position move: Konva moves the image within the group. The group is
      // suspended for the gesture (the shelf must not follow the photo, and
      // the stage must not pan either); the world-mm delta commits to the
      // override on dragend. A negligible move is a tap — Konva snaps the
      // node back on the next render and the click above takes over.
      photoTop.on('dragstart', () => {
        if (view !== 'all') return;
        if (stage) stage.draggable(false);
        group.draggable(false);
        if (photoBottom && !photoBottom.destroyed) photoBottom.visible(false);
        photoTop.opacity(Math.max(ctx.photoOpacity, 0.66));
        photoDragState = {
          uuid: shelf.shelf_uuid,
          kind: 'move',
          box: { ...effectivePhotoGeometry(shelf) },
          startX: photoTop.x(),
          startY: photoTop.y(),
          widgets: { top: photoTop, bottom: photoBottom, handles: [], tip: null },
        };
      });
      photoTop.on('dragend', () => {
        if (stage) stage.draggable(true); // free-pan back on
        const ds = photoDragState;
        if (!ds || ds.uuid !== shelf.shelf_uuid || ds.kind !== 'move') return;
        photoDragState = null;
        const dx = photoTop.x() - ds.startX;
        const dy = photoTop.y() - ds.startY;
        if (Math.abs(dx) < 1 && Math.abs(dy) < 1) {
          // Negligible — a tap. No override written; re-render snaps the
          // node back (and settles the opacity for the selected state).
          queueRender();
          return;
        }
        pushHistory();
        photoOverrides = {
          ...photoOverrides,
          [shelf.shelf_uuid]: { x: ds.box.x + dx, y: ds.box.y + dy, w: ds.box.w, h: ds.box.h },
        };
        queueRender();
      });

      if (photoActive) {
        // Corner resize handles (white squares, dark outline — the
        // ContainerDetail canvas' transformer handle look) + the mm tooltip.
        const hs = PHOTO_HANDLE_SIZE / ctx.strokeScale;
        const handles = [];
        const cornerDs = [];
        for (const c of PHOTO_CORNERS) {
          const cornerPt = {
            tl: { x: photoGeo.x, y: photoGeo.y },
            tr: { x: photoGeo.x + photoGeo.w, y: photoGeo.y },
            bl: { x: photoGeo.x, y: photoGeo.y + photoGeo.h },
            br: { x: photoGeo.x + photoGeo.w, y: photoGeo.y + photoGeo.h },
          }[c.id];
          const handle = new Konva.Rect({
            x: cornerPt.x - hs / 2,
            y: cornerPt.y - hs / 2,
            width: hs,
            height: hs,
            fill: '#ffffff',
            stroke: '#000000',
            strokeWidth: 1 / ctx.strokeScale,
            draggable: true,
            cursor: c.cursor,
            listening: true,
            name: `photo-handle-${c.id}-${shelf.shelf_uuid}`,
          });
          // Each corner is dragged against the OPPOSITE corner (the anchor):
          // one gesture resizes AND repositions the box. The shelf group +
          // the stage are suspended for the duration; the live box is pushed
          // straight onto the top copy / handles / tooltip (no re-render
          // mid-gesture — render() is suppressed anyway).
          const ds = {
            uuid: shelf.shelf_uuid,
            kind: c.id,
            box: { ...photoGeo },
            anchor: c.anchor(photoGeo),
            startX: handle.x(),
            startY: handle.y(),
            widgets: { top: photoTop, bottom: photoBottom, handles, tip: null },
          };
          cornerDs.push(ds);
          handle.on('dragstart', () => {
            if (view !== 'all') return;
            if (stage) stage.draggable(false);
            group.draggable(false);
            if (photoBottom && !photoBottom.destroyed) photoBottom.visible(false);
            photoDragState = ds;
          });
          handle.on('dragmove', () => {
            if (photoDragState !== ds) return;
            const hsNow = PHOTO_HANDLE_SIZE / ctx.strokeScale;
            // The dragged corner = the handle's centre (Konva tracks the
            // pointer with the handle node; the unit-test mock sets x/y).
            const corner = { x: handle.x() + hsNow / 2, y: handle.y() + hsNow / 2 };
            const box = photoBoxFromAnchorCorner(ds.anchor, corner);
            ds.widgets.top.x(box.x);
            ds.widgets.top.y(box.y);
            ds.widgets.top.width(box.w);
            ds.widgets.top.height(box.h);
            placePhotoHandles(handles, box, ctx.strokeScale);
            if (ds.widgets.tip) placePhotoTip(ds.widgets.tip, box, pos, ctx.strokeScale);
          });
          handle.on('dragend', () => {
            if (stage) stage.draggable(true);
            if (photoDragState !== ds) return;
            photoDragState = null;
            // The top copy carries the live (mock-updated) box.
            const box = {
              x: ds.widgets.top.x(),
              y: ds.widgets.top.y(),
              w: ds.widgets.top.width(),
              h: ds.widgets.top.height(),
            };
            const unchanged =
              Math.abs(box.x - ds.box.x) < 1 &&
              Math.abs(box.y - ds.box.y) < 1 &&
              Math.abs(box.w - ds.box.w) < 1 &&
              Math.abs(box.h - ds.box.h) < 1;
            if (!unchanged) {
              pushHistory();
              photoOverrides = { ...photoOverrides, [shelf.shelf_uuid]: box };
            }
            queueRender(); // re-sync the node to the committed geometry
          });
          group.add(handle);
          handles.push({ node: handle, id: c.id });
        }

        // The mm tooltip (same style as the ContainerDetail canvas' adjusted-
        // rect readout) — drawn last so it sits above the handles.
        const tip = new Konva.Text({
          text: '',
          fontSize: 12 / ctx.strokeScale,
          fontFamily: 'Inter Display, sans-serif',
          fill: canvasTextFill(ctx.scheme),
          stroke: canvasTextHalo(ctx.scheme),
          strokeWidth: 3 / ctx.strokeScale,
          padding: 3 / ctx.strokeScale,
          shadowForStrokeEnabled: true,
          listening: false,
          name: `photo-tip-${shelf.shelf_uuid}`,
        });
        placePhotoTip(tip, photoGeo, pos, ctx.strokeScale);
        group.add(tip);
        // Wire the tip into every corner gesture (the ds objects were created
        // before the tip existed) so dragmove live-updates the readout.
        for (const ds of cornerDs) ds.widgets.tip = tip;
      }
    }


    // 6. Drag (aggregate arrange) — Konva only fires these because the group
    //    is draggable in the aggregate view (single-shelf Edit-mode dragging
    //    is a separate feature). dragstart captures the members (the selection, or just
    //    this shelf) + the start position from the node's live accessors;
    //    dragend applies the world-mm delta to every member's override and
    //    records a history snapshot. Konva suppresses the click after a real
    //    drag, so select-on-click and move-on-drag stay exclusive.
    group.on('dragstart', () => {
      if (view !== 'all') return;
      if (photoSelection.length && photoSelection[0] === shelf.shelf_uuid) photoSelection = [];
      const selected = selection.includes(shelf.shelf_uuid);
      dragState = {
        startX: group.x(),
        startY: group.y(),
        members: selected ? [...selection] : [shelf.shelf_uuid],
      };
      if (!selected) selection = [shelf.shelf_uuid]; // moving it selects it
      // The stage is draggable too (free-pan) — while a SHELF is being
      // dragged the pointer delta must move the shelf, not also pan the
      // camera. Suspend the stage pan for the duration of the drag.
      if (stage) stage.draggable(false);
    });
    group.on('dragend', () => {
      if (stage) stage.draggable(true); // restore free-pan
      if (!dragState || view !== 'all') {
        dragState = null;
        queueRender(); // Konva nudged the node — re-sync it to its resolved spot
        return;
      }
      const dx = group.x() - dragState.startX;
      const dy = group.y() - dragState.startY;
      const members = dragState.members;
      dragState = null;
      if (Math.abs(dx) < 1 && Math.abs(dy) < 1) {
        // Negligible — a tap. No override written, so queue the re-render
        // explicitly (nothing else will) to snap the node back.
        queueRender();
        return;
      }
      pushHistory();
      const effective = resolveShelfPositions(shelves, { columns, overrides: posOverrides });
      const next = { ...posOverrides };
      for (const uuid of members) {
        const base = effective[uuid] || { x: 0, y: 0 };
        next[uuid] = { x: base.x + dx, y: base.y + dy };
      }
      posOverrides = next;
    });
  }

  // (Re)draw the whole scene for the current `view`. The camera is only moved
  // here for the one-time mount fit — afterwards the view-change effect owns
  // camera moves, so data reloads keep the user's current camera.
  function render() {
    if (!stage || !layer) return;
    // Never rebuild the scene while a drag is in flight (shelf OR photo): the
    // rebuild would destroy the very node Konva is dragging (the drag dies
    // silently — Konva stops moving a destroyed node, and its dragend never
    // fires, so the move is lost and the stage pan never restores). The
    // scene re-syncs on dragend (queued there) or the next state change.
    if (dragState || photoDragState) return;

    // One-time mount camera FIRST (the saved camera when a valid one was
    // restored, else the default fit for the current view) — screen-constant
    // geometry (labels, strokes, glow) is computed from the stage scale, so
    // the fit must land before the first draw or that first paint renders
    // at the pre-fit scale (tiny labels until the next re-render).
    if (!initialFitDone) {
      initialFitDone = true;
      // One-shot mount sync of the focus dim: a mount straight into a
      // single-shelf view (a tab, a reload, a restored camera) starts fully
      // dimmed — no fade on the first paint.
      dimT = view === 'all' ? 0 : 1;
      // A saved camera that no longer displays the current content sanely was
      // never assigned (restoreSavedCamera) — fall through to the fit.
      const cam = savedCamera
        ? { scale: clampScale(savedCamera.scale), x: savedCamera.x, y: savedCamera.y }
        : cameraForView();
      savedCamera = null;
      if (cam && stage.width() > 0) setCamera(cam.scale, cam.x, cam.y);
    }

    for (const child of layer.children.slice()) child.destroy();

    // Decode every shelf's reference photo (fire-and-forget; onload re-queues
    // a render so the photo pops in when ready) — before the shelf nodes are
    // built, so a ready image is used on the first pass.
    for (const s of shelves) ensureShelfImage(s);

    // Prune photo overrides whose photo no longer exists (deleted in the
    // sidebar between renders) so the unsaved-changes signal can't go
    // stale, and drop a photo selection that points at one.
    if (Object.keys(photoOverrides).length) {
      const stillHasPhoto = new Set(
        shelves.filter((s) => s.image_url).map((s) => s.shelf_uuid)
      );
      const stale = Object.keys(photoOverrides).filter((u) => !stillHasPhoto.has(u));
      if (stale.length) {
        const next = { ...photoOverrides };
        for (const u of stale) delete next[u];
        photoOverrides = next;
      }
    }
    if (photoSelection.length && !shelves.some((s) => s.shelf_uuid === photoSelection[0] && s.image_url)) {
      photoSelection = [];
    }

    const aggregate = view === 'all';
    const positions = effectivePositions();
    const scheme = activeColourScheme();
    const strokeScale = Math.max(0.01, stage.scaleX());
    const outline = shelfOutlineStroke(scheme);

    // Per-shelf slot colour (cached once per shelf per render).
    const slotFills = new SvelteMap();
    for (const s of shelves) slotFills.set(s.shelf_uuid, shelfSlotColour(s.fill_colour || DEFAULT_SHELF_COLOUR));

    const ctx = {
      aggregate,
      scheme,
      strokeScale,
      outline,
      slotFills,
      spineDisplay,
      selection,
      editMode,
      selectedContainerUUID,
      containerSelection,
      photoSelection,
      photoOpacity,
    };

    // Every view draws EVERY shelf — in a single-shelf view the siblings are
    // the DIMMED context (the focus dim: they fade to 25%
    // opacity on the snap-in, back to full on the snap-out).
    shelfNodeMap.clear();
    for (const shelf of shelves) {
      const pos = positions[shelf.shelf_uuid] ?? { x: 0, y: 0 };
      drawShelf(shelf, pos, ctx);
    }

    layer.batchDraw();
  }

  // Debounced re-render queue (shared by the render effect + onMount).
  function queueRender() {
    if (!stage || !layer) return;
    clearTimeout(renderTimer);
    renderTimer = setTimeout(render, 30);
  }

  // --- Toolbar actions (aggregate arrange) ---

  // Push a {pos, photo} snapshot onto the undo stack (one per committed
  // change: a shelf drag-end, a photo move/resize, or an Auto-Align that
  // actually moved something). Capped at the last 30.
  function pushHistory() {
    posHistory = [
      ...posHistory,
      { pos: JSON.parse(JSON.stringify(posOverrides)), photo: JSON.parse(JSON.stringify(photoOverrides)) },
    ].slice(-30);
  }

  // Discard — throw away every local override (positions AND photo geometry;
  // the saved canvas positions, the stored photo geometry / the 125% default,
  // and the computed reflow take over); also clears the undo stack + the photo
  // selection.
  function discardLayout() {
    posOverrides = {};
    photoOverrides = {};
    photoSelection = [];
    posHistory = [];
  }

  // Undo — restore the previous {pos, photo} snapshot.
  function handleUndo() {
    if (!posHistory.length) return;
    const snap = posHistory[posHistory.length - 1];
    posOverrides = snap.pos || {};
    photoOverrides = snap.photo || {};
    photoSelection = [];
    posHistory = posHistory.slice(0, -1);
  }

  // Auto-Align — "snap to ground": bottom-align every shelf in each row to
  // the row's floor (the row's tallest shelf sets it), preserving x. Shelves
  // already resting on the floor are left alone; only what actually moves
  // gets an override, so the action is idempent otherwise.
  function handleAutoAlign() {
    if (!isAggregate || !shelves.length) return;
    const effective = effectivePositions();
    const aligned = snapToGround(shelves, effective, { columns });
    const changed = {};
    for (const s of shelves) {
      const before = effective[s.shelf_uuid];
      const after = aligned[s.shelf_uuid];
      if (!before || !after) continue;
      // "Changed" = moved by at least 0.5 mm in EITHER axis (a shelf already
      // resting on its floor moves nothing and stays out of the overrides).
      if (Math.abs(after.x - before.x) >= 0.5 || Math.abs(after.y - before.y) >= 0.5) {
        changed[s.shelf_uuid] = after;
      }
    }
    if (!Object.keys(changed).length) {
      return;
    }
    pushHistory();
    posOverrides = { ...posOverrides, ...changed };
  }

  // The Save Layout payload: one entry per shelf whose target differs from
  // what's already saved (1 mm tolerance) — for the position AND
  // for the reference-photo geometry. A shelf dragged back onto the computed
  // reflow serialises as the (0,0) sentinel, which the backend clears back to
  // the computed layout. Photo geometry is sent only for a shelf whose photo
  // the user actually adjusted (an override exists); the backend's nil = keep
  // semantics means untouched photos are never re-serialized.
  function collectLayoutPayload() {
    const computed = layoutShelves(shelves, { columns }).positions;
    const effective = effectivePositions();
    const positions = [];
    for (const s of shelves) {
      const eff = effective[s.shelf_uuid];
      if (!eff) continue;
      const saved = savedShelfPosition(s);
      const def = computed[s.shelf_uuid] || { x: 0, y: 0 };
      const atDefault = Math.abs(eff.x - def.x) < 1 && Math.abs(eff.y - def.y) < 1;
      const target = atDefault ? { x: 0, y: 0 } : { x: eff.x, y: eff.y };
      const photoAdjusted = s.image_url ? photoOverrides[s.shelf_uuid] : null;
      const positionUnchanged = saved
        ? Math.abs(saved.x - target.x) < 1 && Math.abs(saved.y - target.y) < 1
        : target.x === 0 && target.y === 0;
      if (positionUnchanged && !photoAdjusted) continue;
      const entry = { shelf_uuid: s.shelf_uuid, canvas_x: target.x, canvas_y: target.y };
      if (photoAdjusted) {
        const geo = effectivePhotoGeometry(s);
        entry.photo_x = geo.x;
        entry.photo_y = geo.y;
        entry.photo_w = geo.w;
        entry.photo_h = geo.h;
      }
      positions.push(entry);
    }
    return positions;
  }

  // Save Layout — persist the dirty shelf positions in one request. On
  // success the overrides are cleared and the parent reloads (the saved
  // canvas_x/y become the source of truth); on failure the overrides survive
  // and the unsaved-changes indicator stays up as the visible signal.
  async function handleSaveLayout() {
    if (!isAggregate || layoutSaving || !hasUnsavedChanges) return;
    layoutSaving = true;
    try {
      const positions = collectLayoutPayload();
      if (!positions.length) {
        // Every override landed back on the computed reflow — nothing to
        // persist; just drop the overrides (the layout looks identical).
        discardLayout();
        onDataChanged();
        return;
      }
      const res = await saveShelfLayout(positions);
      if (res.status !== 200) {
        console.error('[ShelvesCanvas] Save Layout failed:', res.status, res.error || res);
        return;
      }
      discardLayout();
      onDataChanged(); // parent refresh: the saved positions now come from the DB
    } finally {
      layoutSaving = false;
    }
  }

  function openContainerModal(container) {
    selectedContainer = container;
    showContainerModal = true;
  }

  function handleContainerModalClose() {
    showContainerModal = false;
    selectedContainer = null;
    onDataChanged(); // the modal may have edited dimensions/mappings — refresh
  }

  // --- Window-level handlers ---

  function disarmEmptyDeselect() {
    if (emptyDeselectTimer) {
      clearTimeout(emptyDeselectTimer);
      emptyDeselectTimer = null;
    }
  }

  function onKeydown(e) {
    // Keys typed into a form control (the sidebar's label / ignore inputs,
    // the toolbar's zoom-% field) belong to that control — never hijack
    // them. (Window-level dispatches — a bare key press — have a
    // non-HTMLElement target and fall through.)
    if (
      e.target instanceof HTMLElement &&
      e.target.closest('input, textarea, select, [contenteditable="true"]')
    )
      return;
    if (showContainerModal) return; // the modal owns the keyboard (Esc closes it)
    if (e.key === 'Escape') {
      if (photoSelection.length) photoSelection = []; // deselect the photo
      if (view === 'all') {
        if (selection.length) selection = []; // deselect
      } else if (editMode && (containerSelection.length || selectedContainerUUID)) {
        clearContainerSelection(); // Edit Containers: deselect, stay put
      } else {
        goToAll();
      }
      return;
    }
    // Arrow keys + Enter: container editing in the focused Edit view only.
    if (!editMode || view === 'all') return;
    if (e.key === 'Enter') {
      // Move keyboard focus into the sidebar's Grid & containers control;
      // a selection must exist to have something to edit.
      if (!selectedContainerUUID) return;
      e.preventDefault();
      onFocusSidebar();
      return;
    }
    const move =
      { ArrowUp: [-1, 0], ArrowDown: [1, 0], ArrowLeft: [0, -1], ArrowRight: [0, 1] }[e.key];
    if (!move) return;
    if (!selectedContainerUUID) return; // a move needs an anchor — click first
    e.preventDefault();
    moveContainerSelection(move[0], move[1], e.shiftKey);
  }

  function onResize() {
    if (stage && stageEl) {
      stage.width(stageEl.clientWidth);
      stage.height(stageEl.clientHeight);
      // Keep the scene proportionally fitted: re-fit the current view to the
      // new viewport (the canvas must fill the resized area). This
      // intentionally snaps manual zoom/pan back to fit.
      if (initialFitDone) {
        const cam = cameraForView();
        if (cam) setCamera(cam.scale, cam.x, cam.y);
      }
    }
    const w = window.innerWidth;
    if (w && w !== viewportWidth) viewportWidth = w; // reflow the aggregate
    if (layer) layer.batchDraw();
    if (initialFitDone) queueRender(); // re-draw at the new scale + reflow
  }

  // --- Lifecycle ---
  onMount(() => {
    if (!stageEl) return;

    stage = new Konva.Stage({
      container: stageEl,
      width: stageEl.clientWidth,
      height: stageEl.clientHeight,
    });
    layer = new Konva.Layer();
    stage.add(layer);

    // Pan with the mouse / finger.
    stage.draggable(true);
    // A settled PAN can change which shelf dominates the viewport
    // (the user dragged the world) — evaluate the smart-zoom snap when the
    // drag ends. (A SHELF drag never fires this: the stage is suspended for
    // the duration of a shelf drag.)
    stage.on('dragend', () => requestSnapEvaluation());

    // Empty-canvas click: aggregate → deselect (photo + shelves); single →
    // zoom back out.
    //
    // MULTI shelf-selections are deferred by one Konva double-click window:
    // the first empty click arms the deselect, and a
    // second empty click inside the window — the double-click — cancels it,
    // so the group survives an accidental double-click on empty canvas. A
    // lone (single) shelf still clears immediately, and the photo deselect is
    // never deferred; a shelf click disarms the pending timer.
    stage.on('click tap', (e) => {
      if (e.target === stage || e.target.getClassName() === 'Stage') {
        if (view !== 'all') {
          // Edit Containers: an empty click DESELECTS the
          // container(s) — it must NOT zoom out (a misclick would abandon
          // the grid the user is editing). The non-edit single view keeps
          // the zoom-out.
          if (editMode) clearContainerSelection();
          disarmEmptyDeselect();
          if (!editMode) goToAll();
          return;
        }
        if (photoSelection.length) photoSelection = [];
        if (selection.length > 1) {
          if (emptyDeselectTimer) {
            // Second empty click inside the window = the double-click:
            // ignore it — keep the whole group selected.
            disarmEmptyDeselect();
            return;
          }
          emptyDeselectTimer = setTimeout(() => {
            emptyDeselectTimer = null;
            if (selection.length > 1) selection = [];
          }, Konva.dblClickWindow);
        } else {
          disarmEmptyDeselect();
          if (selection.length) selection = [];
        }
      }
    });

    // Scroll-wheel zoom, centred on the pointer. The per-event zoom is a
    // FRACTION of a full step, proportional to the scroll amount
    // (wheel-zoom.js): one notch streams a burst of wheel events, so the
    // old fixed 3%-per-event jumped the camera past the intended target.
    stage.on('wheel', (e) => {
      e.evt.preventDefault();
      const zoomFactor = wheelZoomFactor(e.evt, stage.height());
      const oldScale = stage.scaleX();
      let newScale = e.evt.deltaY > 0 ? oldScale / zoomFactor : oldScale * zoomFactor;
      newScale = Math.max(0.05, Math.min(10, newScale));
      const pointerPos = stage.getPointerPosition();
      if (!pointerPos) return;
      const worldX = (pointerPos.x - stage.x()) / oldScale;
      const worldY = (pointerPos.y - stage.y()) / oldScale;
      stage.scale({ x: newScale, y: newScale });
      stage.position({
        x: pointerPos.x - worldX * newScale,
        y: pointerPos.y - worldY * newScale,
      });
      scale = newScale;
      // Defer the input update out of Konva's event processing.
      requestAnimationFrame(() => {
        zoomInputValue = String(Math.round(newScale * 100));
      });
      layer.batchDraw();
      queueSaveView();
      // Wheel zoom breaks the screen-constant geometry (labels, glow) — the
      // 30 ms debounce coalesces bursts, so the scene only re-renders once
      // the wheeling pauses, settling the labels at the new scale.
      queueRender();
      // Once the wheeling SETTLES, check for a smart-zoom snap.
      requestSnapEvaluation();
    });

    // Two-finger pinch zoom: native touch listeners on the
    // wrapper. ONE finger = Konva's drag-pan (untouched); the moment a
    // SECOND finger lands, stage-drag is suspended and the pinch owns the
    // gesture — scale = live ÷ start × the scale at pinch-start, re-centred
    // so the world point under the START midpoint tracks the live midpoint
    // (generalising the wheel handler's pointer-centred re-aim). The first
    // lift ends the pinch and re-arms pan. The math lives in
    // lib/pinch-zoom.js; the zoom state (number box + the toolbar slider),
    // the saved view and the source-agnostic smart-zoom snap all follow
    // exactly as with the wheel.
    let pinch = null;
    const touchPoint = (t) => {
      const r = stageEl.getBoundingClientRect();
      return { x: t.clientX - r.left, y: t.clientY - r.top };
    };
    const endPinch = () => {
      pinch = null;
      stage.draggable(true); // re-arm the one-finger pan
    };
    const onPinchStart = (e) => {
      if (e.touches.length < 2) return; // one finger stays Konva's drag-pan
      const a = touchPoint(e.touches[0]);
      const b = touchPoint(e.touches[1]);
      const mid = touchMidpoint(a, b);
      const s0 = stage.scaleX();
      pinch = {
        startDist: touchDistance(a, b),
        startScale: s0,
        // The world point under the start midpoint, pinned to the (moving)
        // live midpoint for the rest of the gesture.
        worldX: (mid.x - stage.x()) / s0,
        worldY: (mid.y - stage.y()) / s0,
      };
      stage.draggable(false); // suspend Konva's drag-pan while pinching
      e.preventDefault();
    };
    const onPinchMove = (e) => {
      if (!pinch || e.touches.length < 2) return;
      e.preventDefault(); // stop the browser's own page zoom/pan
      const a = touchPoint(e.touches[0]);
      const b = touchPoint(e.touches[1]);
      const newScale = pinchScale(pinch.startDist, touchDistance(a, b), pinch.startScale);
      const mid = touchMidpoint(a, b);
      stage.scale({ x: newScale, y: newScale });
      stage.position({ x: mid.x - pinch.worldX * newScale, y: mid.y - pinch.worldY * newScale });
      scale = newScale;
      zoomInputValue = String(Math.round(newScale * 100));
      layer.batchDraw();
      queueSaveView();
      // Same coalescing as the wheel: re-render + snap when the pinch pauses.
      queueRender();
      requestSnapEvaluation();
    };
    const onPinchEnd = (e) => {
      if (!pinch) return;
      if (e.touches.length < 2) endPinch();
      else e.preventDefault();
    };
    stageEl.addEventListener('touchstart', onPinchStart, { passive: false });
    stageEl.addEventListener('touchmove', onPinchMove, { passive: false });
    stageEl.addEventListener('touchend', onPinchEnd, { passive: false });
    stageEl.addEventListener('touchcancel', onPinchEnd, { passive: false });

    // Restore the remembered view + camera (a saved shelf that no longer
    // exists falls back to the aggregate view; a saved camera that no longer
    // displays the current content sanely is dropped in favour of a re-fit).
    restoreSavedCamera();

    window.addEventListener('resize', onResize);
    window.addEventListener('keydown', onKeydown);
    window.addEventListener('wled_settings_updated', onStatusSettingsUpdated);
    window.addEventListener('led-highlight-active', onLocateHighlightActive);
    window.addEventListener('led-highlight-done', onLocateHighlightDone);
    // The locate highlight colour comes from the persisted WLED settings.
    getSettings()
      .then((res) => applyStatusColours(res?.data?.wled))
      .catch(() => {
        // Keep the CSS-token fallbacks.
      });
    // Re-seed the locate glow if an animation is already in flight: the
    // one-shot led_highlight_active WebSocket event may have fired while this
    // canvas was unmounted (e.g. locate triggered from the Books page or the
    // Edit Book modal before navigating here). The backend's registry is the
    // source of truth; expires_at bounds the safety timer. Best-effort — a
    // failed fetch simply leaves the canvas un-highlighted. The optional chain
    // also guards unit tests whose api mock resolves no value at all.
    getWLEDLocateState()?.then((res) => {
      const entries = (res?.data || []).filter((h) => h?.container_uuid);
      if (!entries.length) return;
      // Locate entries: re-light the most recently started one.
      const locateEntries = entries.filter((h) => h.kind !== 'held');
      if (locateEntries.length) {
        const latest = locateEntries.reduce((a, b) =>
          new Date(a.started_at) >= new Date(b.started_at) ? a : b
        );
        const expiresMs = new Date(latest.expires_at).getTime() - Date.now();
        if (expiresMs > 0) {
          locatingContainerUUID = latest.container_uuid;
          armLocateSafetyMs(expiresMs + 2000);
        }
      }
      // Held entries: re-light every unexpired suggestion/return container.
      const heldEntries = entries.filter((h) => h.kind === 'held');
      const futureHeld = heldEntries.filter((h) => new Date(h.expires_at).getTime() > Date.now());
      if (futureHeld.length) {
        heldContainerUUIDs = futureHeld.map((h) => h.container_uuid);
        const colour = futureHeld.find((h) => h.color_hex)?.color_hex;
        if (colour) heldColour = colour;
        heldContext = futureHeld.find((h) => h.context)?.context === 'suggestion' ? 'suggestion' : 'return';
        const latest = futureHeld.reduce((a, b) =>
          new Date(a.started_at) >= new Date(b.started_at) ? a : b
        );
        armHeldSafetyMs(new Date(latest.expires_at).getTime() - Date.now() + 2000);
      }
    }).catch(() => {});

    // First draw (the render effect also queues one; the debounce coalesces).
    queueRender();

    // Dev/staging-build-only inspection handle (Konva exposes no
    // DOM-to-stage back-reference, so browser-side debugging reads through
    // this). Excluded from unit tests (vitest runs with MODE "test") and
    // production builds.
    if (IS_DEBUG_BUILD()) {
      window.__shelvesCanvasDebug = {
        get stage() {
          return stage;
        },
        get layer() {
          return layer;
        },
        get view() {
          return view;
        },
        get selection() {
          return selection;
        },
        get posOverrides() {
          return posOverrides;
        },
        get photoOverrides() {
          return photoOverrides;
        },
        get photoSelection() {
          return photoSelection;
        },
        get photoOpacity() {
          return photoOpacity;
        },
        // Alias for verification scripts (the most-recently-selected shelf).
        get selectedUUID() {
          return selection[selection.length - 1] ?? null;
        },
        get editMode() {
          return editMode;
        },
        get selectedContainerUUID() {
          return selectedContainerUUID;
        },
        get containerSelection() {
          return containerSelection;
        },
      };
    }
  });

  // Re-render when any scene input changes (30 ms debounce coalesces the
  // burst of prop updates after a data load; Svelte 5 flushes async, so the
  // Konva scene is rebuilt a tick later by design).
  $effect(() => {
    const deps = [
      view,
      shelves,
      containers,
      books,
      ledMappings,
      spineDisplay,
      selection,
      posOverrides,
      photoOverrides,
      photoSelection,
      photoOpacity,
      editMode,
      selectedContainerUUID,
      containerSelection,
      viewportWidth,
      locatingContainerUUID,
      heldContainerUUIDs,
      heldColour,
      statusColours,
      // Theme flip: the shelf outline / slot / spine colours resolve from
      // the document attribute at draw time, so a redraw is all it needs.
      $theme,
    ];
    void deps;
    queueRender();
    return () => clearTimeout(renderTimer);
  });

  // The camera follows every view change (tabs, canvas gestures, the
  // All-shelves button, Esc) with an eased animation.
  $effect(() => {
    const v = view;
    if (!initialFitDone) {
      lastView = v; // the mount fit (render) owns the first camera move
      return;
    }
    if (!stage || !layer || v === lastView) {
      lastView = v;
      return;
    }
    lastView = v;
    // Fade the sibling shelves to / from their 25% dim
    // on every view change (smart-zoom snaps, tabs, Esc, All-shelves).
    startDimTransition(v === 'all' ? 0 : 1);
    if (suppressReFit) {
      // A smart-zoom snap changed the view: the user's MANUAL
      // camera is preserved (no fit animation). Settle the screen-constant
      // geometry at the current scale + persist the new view (a reload
      // returns to the studied shelf).
      suppressReFit = false;
      queueRender();
      queueSaveView();
      return;
    }
    const cam = cameraForView();
    if (cam) animateCameraTo(cam);
  });

  // Re-fit when the docked sidebar appears, disappears, or flips sides: the
  // focused shelf must sit clear of the panel (its fit + centre account for
  // the occluded region). Keyed on DID-THE-SIDEBAR-INPUTS-CHANGE, not on
  // `view`: a smart-zoom snap (view change, sidebar unchanged) must keep the
  // user's manual frame — the same invariant as suppressReFit above.
  // Sentinel seeds: the first pass reads them as "changed", but the
  // initialFitDone guard in the effect below keeps that a no-op.
  let lastSidebarVisible = null;
  let lastSidebarSide = '';
  $effect(() => {
    const v = view; // tracked
    const visible = sidebarVisible; // tracked
    const side = sidebarSide; // tracked
    const changed = visible !== lastSidebarVisible || side !== lastSidebarSide;
    lastSidebarVisible = visible;
    lastSidebarSide = side;
    if (!changed || !initialFitDone || !stage || !layer || v === 'all') return;
    const cam = cameraForView();
    if (cam) animateCameraTo(cam);
  });

  // A shelf added or removed while the All-shelves view is ACTIVE: re-run the
  // Reset View fit so the camera re-centres/resizes around the new arrangement
  // (a post-hook). The view-change effect above already re-fits
  // whenever the user *switches to* All-shelves; this covers staying in it
  // (the `view` value doesn't change, so that effect skips). Gated to the
  // aggregate view on purpose — it must never yank the camera while the user
  // is zoomed into a single shelf. Background data refreshes keep the same
  // UUID set, so they never trigger this.
  $effect(() => {
    const sig = shelfSig();
    const inAll = initialFitDone && stage && layer && view === 'all';
    if (inAll && lastShelfSig !== null && sig !== lastShelfSig) {
      const cam = allShelvesCamera();
      if (cam) animateCameraTo(cam);
    }
    lastShelfSig = sig;
  });

  onDestroy(() => {
    window.removeEventListener('resize', onResize);
    window.removeEventListener('keydown', onKeydown);
    window.removeEventListener('wled_settings_updated', onStatusSettingsUpdated);
    window.removeEventListener('led-highlight-active', onLocateHighlightActive);
    window.removeEventListener('led-highlight-done', onLocateHighlightDone);
    disarmLocateSafety();
    if (dimRaf) cancelAnimationFrame(dimRaf);
    clearTimeout(renderTimer);
    clearTimeout(saveTimer);
    // The debounced save may still be pending (250 ms). Persist the camera
    // synchronously NOW: an unmount within that window (the container modal
    // close → parent data reload → this canvas re-mounts) must not lose the
    // user's current view — the re-mounted canvas restores from this value.
    saveViewNow();
    cameraToken++; // cancel in-flight camera animation frames (stage goes null)
    if (stage) {
      try {
        stage.destroy();
      } catch {
        // already destroyed
      }
      stage = null;
      layer = null;
    }
  });
</script>

<!-- Toolbar (the arrange actions are gated behind Edit Shelves mode) -->
<div class="canvas-toolbar shelves-canvas">
  <div class="toolbar-group toolbar-left">
    <button
      class="btn btn-sm"
      class:btn-primary={editMode} class:btn-primary--shelves-canvas={editMode}
      title={
        isAggregate
          ? editMode
            ? 'Finish editing — the arrangement locks again'
            : 'Edit Shelves: drag shelves, auto-align rows, double-click a shelf to edit it'
          : editMode
            ? 'Finish editing — the container grid locks again'
            : 'Edit Containers: select a container to edit its span, label and availability'
      }
      onclick={() => (editMode = !editMode)}>
      {#if editMode}<MaskedIcon name="check" size="1em" /> Done Editing{:else if isAggregate}<MaskedIcon name="3d-box" size="1em" /> Edit Shelves{:else}<MaskedIcon name="3d-box" size="1em" /> Edit Containers{/if}
      {#if hasUnsavedChanges && !editMode}
        <span class="unsaved-dot" title="Unsaved layout changes"></span>
      {/if}
    </button>
    {#if editMode}
      <!-- The aggregate-only arrange tools: hidden (not disabled) in the
           focused view, where the Edit mode governs the container grid. -->
      {#if isAggregate}
      <button
        class="btn btn-sm"
        disabled={shelves.length === 0}
        title="Bottom-align every shelf row (snap to ground)"
        onclick={handleAutoAlign}><MaskedIcon name="anchor" size="1em" /> Auto-Align</button>
      <button
        class="btn btn-sm"
        disabled={posHistory.length === 0}
        title="Undo the last change (a shelf move, a photo move/resize, or Auto-Align)"
        onclick={handleUndo}><MaskedIcon name="undo" size="1em" /> Undo</button>
      {#if shelves.some((s) => s.image_url)}
        <label
          class="photo-opacity-ctl"
          for="photo-opacity-slider"
          title="Reference-photo overlay opacity — applies to every photo on the canvas and is remembered for your user">
          <span>Photo</span>
          <input
            id="photo-opacity-slider"
            class="photo-opacity"
            type="range"
            min="0"
            max="1"
            step="0.01"
            bind:value={photoOpacity} />
          <span class="photo-opacity-value">{Math.round(photoOpacity * 100)}%</span>
        </label>
      {/if}
      {/if}
    {/if}
  </div>

  <div class="toolbar-group toolbar-center">
    {#if editMode}
      <!-- Aggregate-only: the layout (shelf positions + photo geometry) is a
           whole-canvas concern — hidden in the focused view. -->
      {#if isAggregate}
      {#if hasUnsavedChanges}
        <span class="unsaved-indicator">● Unsaved changes</span>
      {/if}
      <button
        class="btn btn-sm btn-primary btn-primary--shelves-canvas"
        disabled={layoutSaving || !hasUnsavedChanges}
        onclick={handleSaveLayout}>
        {#if layoutSaving}Saving…{:else}<MaskedIcon name="save" size="1em" /> Save Layout{/if}
      </button>
      <button
        class="btn btn-sm btn-warning btn-warning--shelves-canvas"
        disabled={!hasUnsavedChanges}
        title="Throw away the unsaved position changes (reload from the saved layout)"
        onclick={discardLayout}>
        <MaskedIcon name="close" size="1em" /> Discard Changes
      </button>
      {/if}
    {/if}
  </div>

  <div class="toolbar-group toolbar-right">
    <!-- Duplicate: sits between [Discard Changes] (the center
         group) and [Reset View]. Enabled only with exactly one shelf
         selected — the focused shelf in a single-shelf view. -->
    <button
      class="btn btn-sm"
      disabled={duplicating || !duplicateTargetUUID()}
      title="Duplicate this shelf — hardware only: containers, spans and dimensions are copied; no books, no LED strips, no photo"
      onclick={handleDuplicate}>
      {#if duplicating}Duplicating…{:else}Duplicate{/if}
    </button>
    <button class="btn btn-sm" onclick={doResetView}>Reset View</button>
    <input
      id="zoom-slider"
      class="zoom-slider"
      type="range"
      min="0"
      max="100"
      step="1"
      value={zoomSliderValue}
      oninput={onZoomSliderInput}
      aria-label="Zoom level" />
    <input
      class="zoom-input"
      type="number"
      bind:value={zoomInputValue}
      min="5"
      max="1000"
      onchange={() => applyZoomInput()}
      onblur={() => applyZoomInput()}
      onkeydown={(e) => {
        if (e.key === 'Enter') applyZoomInput();
      }} />
    <button class="btn btn-sm" onclick={doZoomIn}>Zoom In</button>
    <button class="btn btn-sm" onclick={doZoomOut}>Zoom Out</button>
  </div>

  <div class="toolbar-group toolbar-legend">
    <span class="legend-item">
      <span class="swatch" style={`background:${legendShelfFill}`}></span>Shelf
    </span>
    <span class="legend-item">
      <span class="swatch" style={`background:${defaultSlotFill}`}></span>Container
    </span>
    <span class="legend-item">
      <span class="swatch" style="background:#ffffff"></span>LED strip
    </span>
    <span class="legend-item">
      <span class="swatch" style={`background:${neutralSpineFill()}`}></span>Books
    </span>
  </div>
</div>

<!-- Canvas -->
<div class="canvas-container canvas-container--shelves-canvas shelves-canvas">
  <div bind:this={stageEl} class="konva-stage"></div>
</div>

<!-- Container details modal (single-shelf view: click a container slot) -->
{#if showContainerModal && selectedContainer}
  <ContainerDetailsModal
    bind:container={selectedContainer}
    containers={containers}
    onClose={handleContainerModalClose}
    navigate={navigate}
    onDataChanged={onDataChanged}
  />
{/if}

<style>
  /* Kept scoped: bare element/attribute selectors must stay component-scoped. */
button[disabled] {
    opacity: 0.45;
    cursor: not-allowed;
}

</style>

