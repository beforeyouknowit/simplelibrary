import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, waitFor } from '@testing-library/svelte/svelte5';

// jsdom does not implement ResizeObserver.
if (!globalThis.ResizeObserver) {
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
}

// --- Shared Konva mock state (hoisted so the vi.mock factory can reference it) ---
// Nodes are plain objects: the config is spread onto the node, then a superset
// of get/set accessors + no-op methods are layered on top so the component can
// drive geometry / visuals without a real Konva runtime (jsdom has no canvas).
// (Ported from the old CanvasArea.test.js — the Shelves canvas is its successor.)
const testState = vi.hoisted(() => {
  const instances = [];
  let activeLayer = null;

  // Get/set accessor (node.x(), node.x(5)); mirrors Konva's dual-mode API.
  function makeAccessor(initial) {
    let v = initial;
    return function accessor(nv) {
      if (arguments.length > 0) v = nv;
      return v;
    };
  }

  function makeNode(config = {}, type = 'Node') {
    const handlers = {};
    const node = {
      ...config,
      __nodeType: type,
      destroyed: false,
      children: [],
      add(child) {
        this.children.push(child);
        return this;
      },
      remove(child) {
        const i = this.children.indexOf(child);
        if (i >= 0) this.children.splice(i, 1);
        return this;
      },
      on(events, fn) {
        for (const ev of String(events).split(' ')) (handlers[ev] ||= []).push(fn);
        return this;
      },
      off() {
        return this;
      },
      emit(evt, payload) {
        (handlers[evt] || []).slice().forEach((fn) =>
          fn(payload || { cancelBubble: false, target: this, evt: { type: evt } })
        );
        return this;
      },
      destroy() {
        node.destroyed = true;
        // Real Konva cascades destroy through descendants; mirror that so
        // stale nodes from a previous render() stop reading as "alive".
        for (const child of node.children.slice()) child.destroy();
      },
      // Geometry / transform accessors (get + set)
      x: makeAccessor(config.x ?? 0),
      y: makeAccessor(config.y ?? 0),
      width: makeAccessor(config.width ?? 0),
      height: makeAccessor(config.height ?? 0),
      scale: makeAccessor(config.scale ?? { x: 1, y: 1 }),
      position: makeAccessor(config.position ?? { x: 0, y: 0 }),
      opacity: makeAccessor(config.opacity ?? 1),
      rotation: makeAccessor(config.rotation ?? 0),
      // Visual accessors
      fill: makeAccessor(config.fill ?? null),
      stroke: makeAccessor(config.stroke ?? null),
      strokeWidth: makeAccessor(config.strokeWidth ?? 0),
      dash: makeAccessor(config.dash ?? []),
      fontSize: makeAccessor(config.fontSize ?? 0),
      text: makeAccessor(config.text ?? ''),
      // State accessors
      visible: makeAccessor(config.visible ?? true),
      nodes: makeAccessor(config.nodes ?? []),
      // Derived getters
      scaleX: () => {
        const s = node.scale();
        return s && typeof s === 'object' ? s.x : 1;
      },
      scaleY: () => {
        const s = node.scale();
        return s && typeof s === 'object' ? s.y : 1;
      },
      // Pure no-op / getter methods (real-Konva-only; safe to stub)
      getAbsolutePosition: () => ({ x: 0, y: 0 }),
      getPointerPosition: () => ({ x: 100, y: 100 }),
      getLayer: () => activeLayer,
      findOne: () => null,
      moveToTop: () => node,
      moveToBottom: () => node,
      draggable: makeAccessor(config.draggable ?? false),
      listening: () => node,
      rotateEnabled: () => node,
      size: () => {},
      batchDraw: () => {},
      draw: () => {},
    };
    node.__handlers = () => handlers;
    instances.push(node);
    return node;
  }

  return {
    instances,
    makeNode,
    get activeLayer() {
      return activeLayer;
    },
    setActiveLayer(l) {
      activeLayer = l;
    },
  };
});

// The Save Layout + Edit Shelf backend calls — mocked so those
// flows are testable without a network; each test resolves its own
// { success, status } shape.
vi.mock('../lib/api.js', () => ({
  saveShelfLayout: vi.fn(),
  updateShelf: vi.fn(),
  uploadShelfImage: vi.fn(),
  deleteShelfPhoto: vi.fn(),
  duplicateShelf: vi.fn(),
  getSettings: vi.fn(() => Promise.resolve({ success: true, data: { wled: null } })),
  // The locate re-seed fetch — resolves empty by default (no animation in
  // flight); the seed test overrides with an in-flight entry.
  getWLEDLocateState: vi.fn(() => Promise.resolve({ success: true, data: [] })),
}));

// The container details modal opens on a slot click in the single-shelf view;
// stub it as a Svelte 5 function component that renders nothing but records
// each (re)render — a function component re-runs whenever the {#if} branch
// mounts, so this is the observable signal that "the modal opened".
//
// Svelte 5 invokes function components as (anchor, props) — the first
// argument is the template anchor node, the SECOND is the props object. (The
// compiled template confirms: `ContainerDetailsModal($$anchor, {...})`.)
vi.mock('./ContainerDetailsModal.svelte', () => ({
  default: (_anchor, props) => {
    (globalThis.__mockContainerModalRenders ||= []).push(
      (props && props.container && props.container.container_uuid) || null
    );
    return null;
  },
}));

// Mock Konva — records every created node so tests can inspect / drive it.
// Constructors MUST be function expressions (not arrows): the component calls
// them with `new`, and arrow functions are not constructable.
vi.mock('konva', () => {
  const { makeNode } = testState;
  return {
    default: {
      Stage: function (config) {
        return makeNode(config, 'Stage');
      },
      Layer: function () {
        const layer = makeNode({ name: 'layer' }, 'Layer');
        testState.setActiveLayer(layer);
        const findDescendant = (children, name) => {
          for (const c of children) {
            if (c.destroyed) continue;
            if (c.name === name) return c;
            const found = findDescendant(c.children || [], name);
            if (found) return found;
          }
          return null;
        };
        layer.findOne = (selector) => {
          const s = String(selector);
          const m = s.match(/^\.[A-Za-z0-9_-]+$/) ? [null, s.slice(1)] : s.match(/name='([^']+)'/);
          return m ? findDescendant(layer.children, m[1]) : null;
        };
        return layer;
      },
      Rect: function (config) {
        return makeNode(config, 'Rect');
      },
      Text: function (config) {
        return makeNode(config, 'Text');
      },
      Circle: function (config) {
        return makeNode(config, 'Circle');
      },
      Image: function (config) {
        return makeNode(config, 'Image');
      },
      Line: function (config) {
        return makeNode(config, 'Line');
      },
      Group: function (config) {
        return makeNode(config, 'Group');
      },
      Transformer: function (config) {
        return makeNode(config, 'Transformer');
      },
      Ease: { linear: (t) => t },
      // Real Konva 10's double-click window (Konva 10.7: 400 ms) — the
      // component reads it for the manual dbl detection + deferred deselect.
      dblClickWindow: 400,
    },
  };
});

import ShelvesCanvas from './ShelvesCanvas.svelte';
import { hexLuminance, slotLabelFill } from '../lib/shelf-colour.js';
import { saveShelfLayout, getWLEDLocateState, duplicateShelf } from '../lib/api.js';
import { theme } from '../lib/stores.js';

// --- Viewport sizing ---
// The stage reads `clientWidth`/`clientHeight` from the stage element in
// onMount, and the component's fill profile / reflow read `window.innerWidth`.
// Plain assignment to `window.innerWidth` throws in strict ESM, so we
// override with configurable defineProperty values.
function setViewport(innerW, innerH, clientW, clientH) {
  Object.defineProperty(window, 'innerWidth', { value: innerW, configurable: true, writable: true });
  Object.defineProperty(window, 'innerHeight', { value: innerH, configurable: true, writable: true });
  Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, get: () => clientW });
  Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, get: () => clientH });
}

// Fixtures: a 1000×300mm shelf with one 400×250 container, plus a smaller
// 800×200mm shelf — enough for aggregate layout / reflow assertions.
const SHELF_A = {
  shelf_uuid: 'shelf-1',
  letter: 'A',
  description: 'Science',
  width: 1000,
  height: 300,
  grid_columns: 1,
  grid_rows: 1,
  container_width: 400,
  container_height: 250,
  fill_colour: '#F5F5F5',
};
const SHELF_B = {
  shelf_uuid: 'shelf-2',
  letter: 'B',
  description: 'Art',
  width: 800,
  height: 200,
  grid_columns: 1,
  grid_rows: 1,
  container_width: 400,
  container_height: 200,
  fill_colour: '#202830',
};
const CONTAINER = {
  container_uuid: 'c-1',
  belongs_to_shelf: 'shelf-1',
  display_label: 'A-1',
  width: 400,
  height: 250,
  depth: 150,
  grid_row: 0,
  grid_column: 0,
};
const BOOK = {
  book_uuid: 'b-1',
  isbn13: '9780000000001',
  title: 'A Book',
  spine_depth: 20,
  spine_length: 150,
  spine_colour: '#a1b2c3',
  is_checked_in: true,
  is_missing: false,
  last_location: 'c-1',
  updated_at: '2026-01-01T00:00:00Z',
};
const LED_MAPPING = {
  mapping_uuid: 'm-1',
  belongs_to_container: 'c-1',
  pixel_start: 0,
  pixel_end: 9,
  position: 'top',
  layout: 'horizontal',
  pixel_pitch_mm: 10,
  strip_width_mm: 12,
};

function renderCanvas(overrides = {}) {
  globalThis.__mockContainerModalRenders = [];
  const result = render(ShelvesCanvas, {
    shelves: [SHELF_A, SHELF_B],
    containers: [CONTAINER],
    books: [BOOK],
    ledMappings: [LED_MAPPING],
    spineDisplay: 'selected',
    view: 'all',
    onDataChanged: () => {},
    onDiscarded: () => {},
    ...overrides,
  });
  return result;
}

// The most recently created, still-alive Konva node with the given name.
function latestInstance(name) {
  const found = testState.instances.filter((i) => i.name === name && !i.destroyed);
  return found.length ? found[found.length - 1] : null;
}

// The most recently created, still-alive node of a given Konva type.
function lastOf(type) {
  const found = testState.instances.filter((i) => i.__nodeType === type && !i.destroyed);
  return found.length ? found[found.length - 1] : null;
}

// render() runs on a 30 ms debounce inside the $effect; poll for a drawn
// sentinel with a generous real-time window. The default sentinel (shelf-1's
// label) only fits tests whose view renders shelf-1 — a test that mounts in
// a different view must pass that view's own sentinel, or the 2 s timeout
// throws the poll's last error (which reads like a scene assertion failure).
async function waitForRendered(sentinel = 'shelf-label-shelf-1') {
  await waitFor(() => expect(latestInstance(sentinel)).not.toBeNull(), { timeout: 2000 });
}

describe('ShelvesCanvas (all-shelves canvas)', () => {
  beforeEach(() => {
    testState.instances.length = 0;
    // Default desktop viewport; individual tests override via setViewport().
    setViewport(1024, 768, 1000, 600);
    localStorage.clear();
  });

  describe('aggregate render', () => {
    it('draws every shelf body with its own colour, full opacity', async () => {
      renderCanvas();
      await waitForRendered();
      const bodyA = latestInstance('shelf-body-shelf-1');
      const bodyB = latestInstance('shelf-body-shelf-2');
      expect(bodyA).not.toBeNull();
      expect(bodyB).not.toBeNull();
      expect(bodyA.fill()).toBe('#F5F5F5');
      expect(bodyB.fill()).toBe('#202830');
      expect(bodyA.opacity()).toBe(1);
      // Bottom-aligned per row (the mock Konva applies no group transforms,
      // so absolute = the shelf group's position + the body's local offset):
      // the shorter shelf (200mm) sits on the same floor line as the taller
      // one (300mm) — the taller shelf's floor is the row's floor.
      const groupA = latestInstance('shelf-shelf-1');
      const groupB = latestInstance('shelf-shelf-2');
      const bottomA = groupA.y() + bodyA.y() + bodyA.height();
      const bottomB = groupB.y() + bodyB.y() + bodyB.height();
      expect(bottomA).toBeCloseTo(bottomB, 5);
      expect(bottomA).toBeCloseTo(300, 5);
    });

    it('renders each shelf label above the shelf (with dimensions on desktop)', async () => {
      renderCanvas();
      await waitForRendered();
      expect(latestInstance('shelf-label-shelf-1').text()).toBe('A — Science (1000×300mm)');
      expect(latestInstance('shelf-label-shelf-2').text()).toBe('B — Art (800×200mm)');
    });

    it('drops the dimensions line from shelf labels on phones (<=600px)', async () => {
      setViewport(390, 844, 390, 500);
      renderCanvas();
      await waitForRendered();
      expect(latestInstance('shelf-label-shelf-1').text()).toBe('A — Science');
    });

    it('derives container slots as a contrast-shift of the shelf colour', async () => {
      renderCanvas();
      await waitForRendered();
      const slotLight = latestInstance('slot-c-1');
      // Light shelf (#F5F5F5) → slot is DARKER (the 80% B rule).
      expect(hexLuminance(slotLight.fill())).toBeLessThan(hexLuminance('#F5F5F5'));
    });

    it('lightens the slot of a dark shelf (instead of darkening it)', async () => {
      // A dark shelf's slots shift LIGHTER (brightness +30 points) so they
      // read as recesses — the slot must be lighter than the body itself.
      const { shelfSlotColour } = await import('../lib/shelf-colour.js');
      const slotHex = shelfSlotColour('#202830');
      expect(hexLuminance(slotHex)).toBeGreaterThan(hexLuminance('#202830'));
    });

    it('renders ignored shelves as 50% ghosts', async () => {
      renderCanvas({ shelves: [{ ...SHELF_A, ignored: true }, SHELF_B] });
      await waitForRendered();
      const group = latestInstance('shelf-shelf-1');
      expect(group.opacity()).toBeCloseTo(0.5, 5);
      expect(latestInstance('shelf-shelf-2').opacity()).toBe(1);
    });

    it('renders LED summaries as white rects docked flush to the configured edge', async () => {
      renderCanvas();
      await waitForRendered();
      const led = latestInstance('led-m-1');
      expect(led.fill()).toBe('#ffffff');
      // 10 pixels × 10mm pitch = 100mm, centred on the 400mm top edge,
      // flush with it (y == the cell's top edge, 25mm into the shelf).
      expect(led.width()).toBeCloseTo(100, 5);
      expect(led.height()).toBeCloseTo(12, 5);
      expect(led.x()).toBeCloseTo(300 + 150, 5); // 1000mm shelf: 300mm gap + centre
      expect(led.y()).toBeCloseTo(25, 5);
    });

    it('clamps an oversized LED summary to the cell edge instead of overhanging', async () => {
      renderCanvas({
        ledMappings: [{ ...LED_MAPPING, pixel_end: 500 }], // 5010mm of strip
      });
      await waitForRendered();
      const led = latestInstance('led-m-1');
      expect(led.width()).toBeCloseTo(400, 5); // clamped to the cell width
    });

    it('re-renders the shelf outline live when the theme flips while open', async () => {
      renderCanvas();
      await waitForRendered();
      // dark scheme (jsdom has no data-theme): the outline is a faint white.
      expect(latestInstance('shelf-body-shelf-1').stroke()).toBe('rgba(255, 255, 255, 0.35)');

      // Flip the theme the way the app does — the attribute first (what the
      // colour helpers read), then the store (what re-triggers the render).
      document.documentElement.setAttribute('data-theme', 'light');
      theme.set('light');
      try {
        await waitFor(() => {
          expect(latestInstance('shelf-body-shelf-1').stroke()).toBe('rgba(0, 0, 0, 0.55)');
        });
      } finally {
        document.documentElement.removeAttribute('data-theme');
        theme.set('dark');
      }
    });
  });

  describe('book spines', () => {
    it('packs present books bottom-aligned inside the container (single view)', async () => {
      renderCanvas({ view: 'shelf-1' });
      await waitForRendered();
      const spine = latestInstance('spine-b-1');
      expect(spine).not.toBeNull();
      // Cell: 300,25 (400×250). Book 20×150 centred, bottom-aligned.
      expect(spine.x()).toBeCloseTo(300 + 190, 5);
      expect(spine.y() + spine.height()).toBeCloseTo(25 + 250, 5);
      expect(spine.height()).toBeCloseTo(150, 5);
      expect(spine.opacity()).toBe(1); // present
    });

    it('renders container ID labels only in the single-shelf view', async () => {
      renderCanvas(); // aggregate
      await waitForRendered();
      expect(latestInstance('container-label-c-1')).toBeNull();

      const single = renderCanvas({ view: 'shelf-1' });
      await waitFor(() => expect(latestInstance('container-label-c-1')).not.toBeNull(), { timeout: 2000 });
      expect(latestInstance('container-label-c-1').text()).toBe('A-1');
      void single;
    });

    it('draws the container label bold, with no halo copy and no stroke', async () => {
      renderCanvas({ view: 'shelf-1' });
      await waitForRendered();
      const label = latestInstance('container-label-c-1');
      // Konva Text bolds via fontStyle — it has no fontWeight attribute.
      expect(label.fontStyle).toBe('bold');
      // No outline/halo: the label is plain luminance-derived fill on the
      // slot rect (the halo twin was removed — the stroke read as a dark
      // outline around the text).
      expect(label.stroke()).toBeNull();
      expect(
        testState.instances.filter((i) => i.name === 'container-label-halo-c-1')
      ).toHaveLength(0);
      expect(label.fill()).toBe(slotLabelFill(latestInstance('slot-c-1').fill()));
    });

    it('never renders spines in the aggregate view with spine_display "selected" (default)', async () => {
      renderCanvas();
      await waitForRendered();
      expect(latestInstance('spine-b-1')).toBeNull();
    });

    it('renders simplified spines in the aggregate view with spine_display "all"', async () => {
      renderCanvas({ spineDisplay: 'all' });
      await waitForRendered();
      const spine = latestInstance('spine-b-1');
      expect(spine).not.toBeNull();
      expect(spine.opacity()).toBe(1);
    });

    it('excludes not-present books in the aggregate "all" summary', async () => {
      renderCanvas({
        spineDisplay: 'all',
        books: [{ ...BOOK, is_checked_in: false }],
      });
      await waitForRendered();
      expect(latestInstance('spine-b-1')).toBeNull();
    });

    it('ghosts an ignored (turned off) container in the aggregate view, clicks still route to the shelf', async () => {
      // The dim must be view-independent: the ghost used to be zoom-gated, so
      // a turned-off compartment re-brightened at All-Shelves. The aggregate
      // now applies the same 50% ghost language as the zoomed view.
      renderCanvas({
        containers: [{ ...CONTAINER, ignored: true }],
        spineDisplay: 'all',
      });
      await waitForRendered();
      const slot = latestInstance('slot-c-1');
      expect(slot.opacity()).toBeCloseTo(0.5, 5);
      expect(slot.dash().length).toBeGreaterThan(0);
      // The slot's contents ghost with it (LED summary + spines).
      expect(latestInstance('led-m-1').opacity()).toBeCloseTo(0.5, 5);
      expect(latestInstance('spine-b-1').opacity()).toBeCloseTo(0.5, 5);
      // ...but the ghost is visual-only in the aggregate: clicking the slot
      // still selects the shelf (the zoom-view click-swallow must not leak in).
      expect(latestInstance('shelf-ring-shelf-1')).toBeNull();
      slot.emit('click');
      await waitFor(() => expect(latestInstance('shelf-ring-shelf-1')).not.toBeNull(), { timeout: 2000 });
    });

    it('fades not-present books to 50% in the single view', async () => {
      renderCanvas({ view: 'shelf-1', books: [{ ...BOOK, is_missing: true }] });
      await waitForRendered();
      expect(latestInstance('spine-b-1').opacity()).toBeCloseTo(0.5, 5);
    });

    it('renders no spines at all with spine_display "none"', async () => {
      renderCanvas({ view: 'shelf-1', spineDisplay: 'none' });
      await waitForRendered();
      expect(latestInstance('spine-b-1')).toBeNull();
    });

    it('packs spines inside the canvas-adjusted (virtual) box when it differs', async () => {
      // Adjusted to half the physical width, un-offset → the box is the left
      // half of the cell; the centred spine must track the smaller box.
      renderCanvas({
        view: 'shelf-1',
        containers: [{ ...CONTAINER, adjusted_width_mm: 200 }],
      });
      await waitForRendered();
      const spine = latestInstance('spine-b-1');
      expect(spine.x()).toBeCloseTo(300 + 90, 5); // centred in the 200mm box
      expect(spine.y() + spine.height()).toBeCloseTo(25 + 250, 5); // still floor-anchored
    });
  });

  describe('camera fit', () => {
    it('fits the whole aggregate to the viewport (desktop profile: 80%)', async () => {
      renderCanvas();
      await waitForRendered();
      // Bounds ≈ 2230×420mm (label headroom + margins);
      // min((1000−120)/2230, (600−120)/420) × 0.8 = 880/2230 × 0.8 ≈ 0.3157
      expect(lastOf('Stage').scale().x).toBeCloseTo(0.3157, 2);
    });

    it('fits a zoomed-in shelf to the viewport (90% width-first on phones)', async () => {
      setViewport(390, 844, 390, 500);
      renderCanvas({ view: 'shelf-1' });
      await waitForRendered();
      // min((390−48)/1000 × 0.9, (500−48)/300 × 2) = 0.342 × 0.9 ≈ 0.3078
      expect(lastOf('Stage').scale().x).toBeCloseTo(0.3078, 2);
    });

    it('restores the remembered camera from LocalStorage on mount', async () => {
      // The `sig` is the shelf-set membership at save time — it must match the
      // fixture (both shelves present) for the frame to be trusted.
      localStorage.setItem(
        'shelves.canvas.v1',
        JSON.stringify({ view: 'shelf-2', scale: 0.42, x: 11, y: 22, sig: 'shelf-1|shelf-2' })
      );
      renderCanvas();
      // The restored view is shelf-2's single view — shelf-1's label (the
      // default sentinel) is never drawn in it, so wait for shelf-2's own.
      await waitForRendered('shelf-label-shelf-2');
      // The saved single-shelf view: the sibling shelf-1 is drawn too, dimmed
      // to 25% by the mount-time focus-dim sync (no fade on the first paint).
      expect(latestInstance('shelf-body-shelf-2')).not.toBeNull();
      expect(latestInstance('shelf-shelf-1').opacity()).toBeCloseTo(0.25, 2);
      // And the saved camera is applied verbatim.
      expect(lastOf('Stage').scale().x).toBeCloseTo(0.42, 5);
      expect(lastOf('Stage').position().x).toBeCloseTo(11, 5);
      expect(lastOf('Stage').position().y).toBeCloseTo(22, 5);
    });

    it('re-fits instead of restoring a stale camera that would render the content as dust', async () => {
      // Layout changed after the save (shelves resized / re-arranged): the
      // remembered deep zoom-out (1%) would draw the aggregate as a few pixels
      // in a corner — it must be dropped in favour of the current fit.
      localStorage.setItem(
        'shelves.canvas.v1',
        JSON.stringify({ view: 'all', scale: 0.01, x: 0, y: 0 })
      );
      renderCanvas();
      await waitForRendered();
      // The desktop fit for the fixture aggregate (≈ 880/2230 × 0.8), NOT the stale 0.01.
      expect(lastOf('Stage').scale().x).toBeCloseTo(0.3157, 2);
    });

    it('re-fits instead of restoring a stale camera that panned the content off-screen', async () => {
      localStorage.setItem(
        'shelves.canvas.v1',
        JSON.stringify({ view: 'all', scale: 0.5, x: 0, y: -300 })
      );
      renderCanvas();
      await waitForRendered();
      // 0.5 is a sane scale (content ≈ 1115×210 px) but the saved pan puts the
      // content entirely above the viewport — the mount fit re-centres instead.
      expect(lastOf('Stage').scale().x).toBeCloseTo(0.3157, 2);
    });

    it('re-fits when the shelf set changed since the save (demo-data add/remove)', async () => {
      // The saved frame is sane (0.5, on-screen) and its view still exists,
      // but a shelf was added/removed ELSEWHERE since the save (the Settings
      // demo-data buttons unmount the canvas) — the membership sig no longer
      // matches, so the remembered frame must be dropped in favour of the fit.
      localStorage.setItem(
        'shelves.canvas.v1',
        JSON.stringify({ view: 'all', scale: 0.5, x: 10, y: 10, sig: 'shelf-1' })
      );
      renderCanvas();
      await waitForRendered();
      expect(lastOf('Stage').scale().x).toBeCloseTo(0.3157, 2);
    });

    it('persists the current camera on unmount (a pending debounced save must not die)', async () => {
      // The mount fit queues a 250 ms debounced camera save. If the component
      // unmounts before that fires (container modal close → parent data reload
      // → canvas re-mounts), the unmount must persist the camera synchronously
      // or the re-mount would silently restore the user's PREVIOUS view.
      const result = renderCanvas({ view: 'shelf-1' });
      await waitForRendered();
      result.unmount();
      const raw = localStorage.getItem('shelves.canvas.v1');
      expect(raw).not.toBeNull();
      expect(JSON.parse(raw).view).toBe('shelf-1');
    });

    it('ignores a saved camera whose shelf no longer exists (falls back to aggregate)', async () => {
      localStorage.setItem(
        'shelves.canvas.v1',
        JSON.stringify({ view: 'shelf-gone', scale: 0.42, x: 11, y: 22 })
      );
      renderCanvas();
      await waitForRendered();
      // Both shelves render again (the aggregate view).
      expect(latestInstance('shelf-body-shelf-1')).not.toBeNull();
      expect(latestInstance('shelf-body-shelf-2')).not.toBeNull();
    });
  });

  describe('sidebar occlusion (the docked panel)', () => {
    // jsdom's rAF passes `now` from its OWN internal clock (Node perf_hooks
    // minus the window-init instant) — offset from the `performance.now()`
    // the component reads by ≈ the process age when the env was created
    // (grows as a long-lived worker runs more files). The 350 ms camera
    // tween's t therefore starts NEGATIVE and the camera takes many seconds
    // of real time to settle. Shim rAF to pass a CONSISTENT timestamp (same
    // 16 ms cadence) so the eased tween completes on real time. Real
    // browsers share one clock — this is a test-environment artifact only.
    let realRAF = null;
    beforeEach(() => {
      realRAF = window.requestAnimationFrame;
      vi.stubGlobal(
        'requestAnimationFrame',
        (cb) => realRAF(() => cb(performance.now()))
      );
    });
    afterEach(() => vi.unstubAllGlobals());

    // The camera fits/centres the UN-OCCLUDED stage region, so a focused
    // shelf never hides behind the docked ShelfSidebar (a 320px column on
    // desktop, a full-width bottom sheet on phones).
    //
    // NOTE: the mock's position() does not forward to x()/y() (real Konva
    // does), so read the stage's position() object — NOT stage.x()/y() —
    // for the screen mapping. scaleX() DOES forward (derived from scale()).
    function screenCentre(stage, group, halfW, halfH) {
      const p = stage.position();
      return {
        x: p.x + (group.x() + halfW) * stage.scaleX(),
        y: p.y + (group.y() + halfH) * stage.scaleY(),
      };
    }
    const shelf1 = () => latestInstance('shelf-shelf-1');
    // Shelf-1 is 1000×300mm in the fixture — half-sizes for the centre math.
    const HALF = { w: 500, h: 150 };

    it('leaves the focused-shelf fit untouched when the sidebar is off', async () => {
      renderCanvas({ view: 'shelf-1' });
      await waitForRendered();
      const stage = lastOf('Stage');
      // min((1000−120)/1000, (600−120)/300) × 0.8 = 0.88 × 0.8
      expect(stage.scaleX()).toBeCloseTo(0.704, 2);
      const c = screenCentre(stage, shelf1(), HALF.w, HALF.h);
      expect(c.x).toBeCloseTo(500, 1); // the full stage centre (no occlusion)
      expect(c.y).toBeCloseTo(300, 1);
    });

    it('fits + centres clear of the docked column (right)', async () => {
      renderCanvas({ view: 'shelf-1', sidebarVisible: true }); // side defaults right
      await waitForRendered();
      const stage = lastOf('Stage');
      // availW = 1000−120−320 = 560 → (560/1000) × 0.8 = 0.448
      expect(stage.scaleX()).toBeCloseTo(0.448, 2);
      const c = screenCentre(stage, shelf1(), HALF.w, HALF.h);
      expect(c.x).toBeCloseTo(340, 1); // centre of the 680px un-occluded band
      expect(c.y).toBeCloseTo(300, 1);
    });

    it('fits + centres clear of the docked column (left)', async () => {
      renderCanvas({ view: 'shelf-1', sidebarVisible: true, sidebarSide: 'left' });
      await waitForRendered();
      const stage = lastOf('Stage');
      expect(stage.scaleX()).toBeCloseTo(0.448, 2);
      const c = screenCentre(stage, shelf1(), HALF.w, HALF.h);
      expect(c.x).toBeCloseTo(660, 1); // 320 + 340 — the mirrored band
      expect(c.y).toBeCloseTo(300, 1);
    });

    it('keeps the shelf fully above the phone bottom sheet', async () => {
      setViewport(390, 844, 390, 500);
      renderCanvas({ view: 'shelf-1', sidebarVisible: true }); // side is moot for the sheet
      await waitForRendered();
      const stage = lastOf('Stage');
      // Sheet occlusion = 500×0.6 + 160×0.6 = 396 → free band = the top
      // 104px. The fit is width-constrained (342/1000 × 0.9 = 0.3078), so the
      // scale equals the no-sheet phone fit — only the CENTRE shifts up.
      expect(stage.scaleX()).toBeCloseTo(0.3078, 2);
      const c = screenCentre(stage, shelf1(), HALF.w, HALF.h);
      expect(c.y).toBeCloseTo(52, 1); // centre of the free band (not the stage centre 250)
      // The shelf's bottom edge must stay above the sheet's top edge (104).
      const bottom = stage.position().y + (shelf1().y() + 300) * stage.scaleY();
      expect(bottom).toBeLessThan(500 - 396);
    });

    it('re-fits (eased) when the sidebar toggles / flips live', async () => {
      const { component } = renderCanvas({ view: 'shelf-1' });
      await waitForRendered();
      const stage = lastOf('Stage');
      const cx = () => screenCentre(stage, shelf1(), HALF.w, HALF.h).x;
      expect(stage.scaleX()).toBeCloseTo(0.704, 2);
      expect(cx()).toBeCloseTo(500, 1);

      // Edit Containers ON → the panel docks right: zoom out + shift left.
      // $set (NOT direct prop assignment — the legacy test wrapper only
      // proxies EXPORTS, not props) updates the props source reactively.
      component.$set({ sidebarVisible: true });
      await waitFor(() => expect(cx()).toBeCloseTo(340, 1), { timeout: 1500 });
      expect(stage.scaleX()).toBeCloseTo(0.448, 2);

      // Flip the panel to the left edge: the shelf shifts to the right band.
      component.$set({ sidebarSide: 'left' });
      await waitFor(() => expect(cx()).toBeCloseTo(660, 1), { timeout: 1500 });

      // Edit Containers OFF → the shelf re-centres in the full stage.
      component.$set({ sidebarVisible: false });
      await waitFor(() => expect(cx()).toBeCloseTo(500, 1), { timeout: 1500 });
      expect(stage.scaleX()).toBeCloseTo(0.704, 2);
    });
  });

  describe('selection + navigation gestures', () => {
    it('clicking a shelf in the aggregate view draws a selection ring', async () => {
      renderCanvas();
      await waitForRendered();
      expect(latestInstance('shelf-ring-shelf-1')).toBeNull();

      const body = latestInstance('shelf-body-shelf-1');
      body.emit('click');
      await waitFor(() => expect(latestInstance('shelf-ring-shelf-1')).not.toBeNull(), { timeout: 2000 });
    });

    it('double-clicking a shelf zooms in to the single-shelf view', async () => {
      renderCanvas();
      await waitForRendered();
      // The single-shelf view is the observable signal: the container ID
      // label is a single-view-only node.
      expect(latestInstance('container-label-c-1')).toBeNull();
      latestInstance('shelf-body-shelf-1').emit('dblclick');
      await waitFor(() => expect(latestInstance('container-label-c-1')).not.toBeNull(), { timeout: 2000 });
    });

    it('two clicks on a not-yet-selected shelf select AND zoom in (manual dbl detection)', async () => {
      // The expected motion: ONE double-click on an
      // unselected shelf must select + open. Konva's own dblclick dies in the
      // rebuild the first click triggers, so the manual pair detection has to
      // carry it — two plain clicks, no 'dblclick' event involved.
      renderCanvas();
      await waitForRendered();
      expect(latestInstance('container-label-c-1')).toBeNull();
      // Back-to-back emits: the pair must land inside the 400 ms window.
      // (In real Konva the rebuild from click 1 replaces the nodes; in the
      // mock both clicks share the listener — same state logic.)
      latestInstance('shelf-body-shelf-1').emit('click');
      latestInstance('shelf-body-shelf-1').emit('click');
      // Select + zoom in to the single-shelf view in one motion.
      await waitFor(() => expect(latestInstance('container-label-c-1')).not.toBeNull(), { timeout: 2000 });
    });

    it('double-clicking a shelf in a multi-selection zooms to it and drops the others', async () => {
      // All shelves other than the double-clicked one are
      // deselected, and the select-and-zoom motion still triggers.
      renderCanvas();
      await waitForRendered();
      latestInstance('shelf-body-shelf-1').emit('click');
      await waitFor(() => expect(latestInstance('shelf-ring-shelf-1')).not.toBeNull(), { timeout: 2000 });
      latestInstance('shelf-body-shelf-2').emit('click', {
        cancelBubble: false,
        evt: { type: 'click', shiftKey: true },
      });
      await waitFor(() => expect(latestInstance('shelf-ring-shelf-2')).not.toBeNull(), { timeout: 2000 });
      // Both selected → double-click shelf-1 (Konva's native dblclick is
      // intact here: a selected-shelf click causes no rebuild).
      latestInstance('shelf-body-shelf-1').emit('dblclick');
      await waitFor(() => expect(latestInstance('container-label-c-1')).not.toBeNull(), { timeout: 2000 });
      // The other shelf is gone from the scene (single view + deselected).
      expect(latestInstance('shelf-ring-shelf-2')).toBeNull();
    });

    it('a double-click on empty canvas in a multi-selection is ignored (group kept)', async () => {
      // The first empty click arms the deselect for one Konva
      // double-click window; the second cancels it.
      renderCanvas();
      await waitForRendered();
      latestInstance('shelf-body-shelf-1').emit('click');
      await waitFor(() => expect(latestInstance('shelf-ring-shelf-1')).not.toBeNull(), { timeout: 2000 });
      latestInstance('shelf-body-shelf-2').emit('click', {
        cancelBubble: false,
        evt: { type: 'click', shiftKey: true },
      });
      await waitFor(() => expect(latestInstance('shelf-ring-shelf-2')).not.toBeNull(), { timeout: 2000 });

      lastOf('Stage').emit('click'); // arms …
      lastOf('Stage').emit('click'); // …the second click of the pair cancels.
      await new Promise((r) => setTimeout(r, 500)); // past the 400 ms window
      expect(latestInstance('shelf-ring-shelf-1')).not.toBeNull();
      expect(latestInstance('shelf-ring-shelf-2')).not.toBeNull();
    });

    it('a single click on empty canvas in a multi-selection still clears it (deferred)', async () => {
      renderCanvas();
      await waitForRendered();
      latestInstance('shelf-body-shelf-1').emit('click');
      await waitFor(() => expect(latestInstance('shelf-ring-shelf-1')).not.toBeNull(), { timeout: 2000 });
      latestInstance('shelf-body-shelf-2').emit('click', {
        cancelBubble: false,
        evt: { type: 'click', shiftKey: true },
      });
      await waitFor(() => expect(latestInstance('shelf-ring-shelf-2')).not.toBeNull(), { timeout: 2000 });

      lastOf('Stage').emit('click');
      // The deferred deselect lands after the double-click window.
      await waitFor(() => expect(latestInstance('shelf-ring-shelf-1')).toBeNull(), { timeout: 2000 });
      await waitFor(() => expect(latestInstance('shelf-ring-shelf-2')).toBeNull(), { timeout: 2000 });
    });

    it('clicking the empty stage in the single view zooms back out to all', async () => {
      renderCanvas({ view: 'shelf-1' });
      await waitForRendered();
      // Single view: the sibling shelf-2 is drawn dimmed (25%). The click
      // releases the focus, and the fade brings it back to full brightness.
      expect(latestInstance('shelf-shelf-2').opacity()).toBeCloseTo(0.25, 2);
      lastOf('Stage').emit('click');
      await waitFor(() => expect(latestInstance('shelf-shelf-2').opacity()).toBeGreaterThan(0.9), {
        timeout: 2000,
      });
    });

    it('a slot click in the single view opens the container details modal', async () => {
      renderCanvas({ view: 'shelf-1' });
      await waitForRendered();
      expect(globalThis.__mockContainerModalRenders).toHaveLength(0);
      latestInstance('slot-c-1').emit('click');
      await waitFor(
        () => expect(globalThis.__mockContainerModalRenders.at(-1)).toBe('c-1'),
        { timeout: 2000 }
      );
    });

    it('locks the arrangement by default — shelves are not draggable until Edit Shelves is on', async () => {
      const { container } = renderCanvas();
      await waitForRendered();
      const findBtn = (label) =>
        [...container.querySelectorAll('button')].find((b) => b.textContent.includes(label));
      expect(findBtn('Edit Shelves')).not.toBeNull();
      expect(latestInstance('shelf-shelf-1').draggable()).toBe(false);
      // While the mode is OFF the arrange actions are hidden entirely.
      expect(findBtn('Auto-Align')).toBeUndefined();
      expect(findBtn('Undo')).toBeUndefined();
      expect(findBtn('Save Layout')).toBeUndefined();
      expect(findBtn('Discard Changes')).toBeUndefined();

      findBtn('Edit Shelves').click();
      await waitFor(() => expect(latestInstance('shelf-shelf-1').draggable()).toBe(true), {
        timeout: 2000,
      });
      expect(findBtn('Done')).not.toBeNull();
      expect(findBtn('Auto-Align')).not.toBeNull();
      expect(findBtn('Undo')).not.toBeNull();
      expect(findBtn('Save Layout')).not.toBeNull();
      expect(findBtn('Discard Changes')).not.toBeNull();

      findBtn('Done').click();
      await waitFor(() => expect(latestInstance('shelf-shelf-1').draggable()).toBe(false), {
        timeout: 2000,
      });
      expect(findBtn('Auto-Align')).toBeUndefined();
      expect(findBtn('Edit Shelves')).not.toBeNull();
    });

    it('forwards slot clicks and double-clicks to the shelf (the whole shelf responds)', async () => {
      renderCanvas();
      await waitForRendered();
      // A single click on a CONTAINER slot selects its shelf (the slots cover
      // most of the shelf body — before the fix only the peripheral body
      // responded, because the forwarded handlers were undefined on ctx).
      latestInstance('slot-c-1').emit('click');
      await waitFor(() => expect(latestInstance('shelf-ring-shelf-1')).not.toBeNull(), {
        timeout: 2000,
      });
      // A double click on the slot zooms into the shelf (the single view
      // draws the container ID label, which the aggregate does not).
      latestInstance('slot-c-1').emit('dblclick');
      await waitFor(() => expect(latestInstance('container-label-c-1')).not.toBeNull(), {
        timeout: 2000,
      });
      expect(globalThis.__mockContainerModalRenders).toHaveLength(0);
    });

    it('renders the selection as a blurred glow (shadow), not a flat ring', async () => {
      renderCanvas();
      await waitForRendered();
      latestInstance('shelf-body-shelf-1').emit('click');
      await waitFor(() => expect(latestInstance('shelf-ring-shelf-1')).not.toBeNull(), {
        timeout: 2000,
      });
      const ring = latestInstance('shelf-ring-shelf-1');
      expect(ring.shadowBlur).toBeGreaterThan(0);
      expect(ring.shadowOpacity).toBeCloseTo(0.66);
    });

    it('draws the shelf label centred at a constant screen size', async () => {
      renderCanvas();
      await waitForRendered();
      // Wait for the post-mount re-render (30 ms debounce) that draws at the
      // FITTED camera scale — the first render happens at the pre-fit scale.
      await new Promise((r) => setTimeout(r, 100));
      const label = latestInstance('shelf-label-shelf-1');
      expect(label.align).toBe('center');
      // Constant screen size: the world-mm font ÷ the stage scale is the
      // target on-screen size (14px on desktop).
      const stageScale = lastOf('Stage').scaleX();
      expect(label.fontSize() * stageScale).toBeCloseTo(14, 1);
    });

    it('settles the shelf label at its constant screen size after a view change', async () => {
      // jsdom ships an rAF, but its timestamps ride a different time base
      // than performance.now() (in real browsers both share the document
      // time origin) — the tween's t = (now - t0) would go wildly negative.
      // Give the tween one self-consistent clock so it progresses cleanly.
      const perfNow = performance.now.bind(performance);
      vi.stubGlobal('requestAnimationFrame', (fn) => setTimeout(() => fn(perfNow()), 16));
      try {
        renderCanvas(); // the all-shelves view
        await waitForRendered();
        await new Promise((r) => setTimeout(r, 100)); // settle the post-mount render
        const stage = lastOf('Stage');
        // Zoom into shelf A via the same gesture the app uses. The 350 ms
        // eased camera tween must be followed by a settle re-render, or the
        // labels keep the pre-zoom (wrong) on-screen size until the next
        // unrelated render (a "smaller labels" bug).
        latestInstance('slot-c-1').emit('dblclick');
        // The tween lands (e = 1 → scale exactly the target), then the
        // settle re-render fires on its 30 ms debounce.
        await new Promise((r) => setTimeout(r, 500));
        expect(stage.scaleX()).toBeCloseTo(0.7, 1);
        const label = latestInstance('shelf-label-shelf-1');
        expect(label.fontSize() * stage.scaleX()).toBeCloseTo(14, 1);
      } finally {
        vi.unstubAllGlobals();
      }
    });

    it('re-fits the current view to the viewport when the window resizes', async () => {
      renderCanvas(); // the all-shelves view
      await waitForRendered();
      await new Promise((r) => setTimeout(r, 100));
      const stage = lastOf('Stage');
      const before = stage.scaleX();
      setViewport(900, 700, 880, 680);
      window.dispatchEvent(new Event('resize'));
      await new Promise((r) => setTimeout(r, 150));
      expect(stage.width()).toBe(880);
      // The camera re-fitted the aggregate to the new (smaller) viewport.
      expect(stage.scaleX()).not.toBeCloseTo(before, 6);
      // …and the re-render drew the labels at the new scale (14px on screen;
      // 900px viewport is above the 600px phone breakpoint, so still 14).
      const label = latestInstance('shelf-label-shelf-1');
      expect(label.fontSize() * stage.scaleX()).toBeCloseTo(14, 1);
    });

    it('keeps the container label clear of a top-docked LED strip', async () => {
      renderCanvas({ view: 'shelf-1' });
      await waitForRendered();
      const led = latestInstance('led-m-1');
      const label = latestInstance('container-label-c-1');
      expect(led).not.toBeNull();
      expect(label).not.toBeNull();
      expect(label.y()).toBeGreaterThan(led.y() + led.height());
    });

    it('the Edit button flips from Edit Shelves to Edit Containers in the focused view (both enabled)', async () => {
      // The one unified edit mode — the label is
      // context-aware, never disabled. (The old version asserted a disabled
      // button here plus a vacuous waitFor on a button that no longer
      // exists — the All-Shelves button moved to the tab row.)
      const aggregate = renderCanvas();
      await waitForRendered();
      const findBtn = (c, label) =>
        [...c.querySelectorAll('button')].find((b) => b.textContent.includes(label));
      const editAgg = findBtn(aggregate.container, 'Edit Shelves');
      expect(editAgg).not.toBeNull();
      expect(editAgg.disabled).toBe(false);
      expect(findBtn(aggregate.container, 'Edit Containers')).toBeUndefined();
      // Auto-Align is hidden until the mode is on.
      expect(findBtn(aggregate.container, 'Auto-Align')).toBeUndefined();

      const single = renderCanvas({ view: 'shelf-1' });
      await waitForRendered();
      const editSingle = findBtn(single.container, 'Edit Containers');
      expect(editSingle).not.toBeNull();
      expect(editSingle.disabled).toBe(false);
      expect(findBtn(single.container, 'Edit Shelves')).toBeUndefined();
      // The aggregate-only arrange tools stay hidden in the focused view,
      // even with the mode on.
      editSingle.click();
      await new Promise((r) => setTimeout(r, 80));
      expect(findBtn(single.container, 'Auto-Align')).toBeUndefined();
      expect(findBtn(single.container, 'Undo')).toBeUndefined();
      expect(findBtn(single.container, 'Save Layout')).toBeUndefined();
      expect(findBtn(single.container, 'Discard Changes')).toBeUndefined();
    });
  });

  describe('toolbar (fresh state: nothing unsaved)', () => {
    it('hides Undo / Save Layout / Discard while Edit Shelves is off', async () => {
      const { container } = renderCanvas();
      await waitForRendered();
      const findBtn = (label) =>
        [...container.querySelectorAll('button')].find((b) => b.textContent.includes(label));
      expect(findBtn('Undo')).toBeUndefined();
      expect(findBtn('Save Layout')).toBeUndefined();
      expect(findBtn('Discard Changes')).toBeUndefined();
      expect(container.querySelector('.unsaved-indicator')).toBeNull();

      // …and reveals them (disabled, since nothing is unsaved) when it is on.
      findBtn('Edit Shelves').click();
      await waitFor(() => expect(findBtn('Undo')).not.toBeNull(), { timeout: 2000 });
      expect(findBtn('Undo').disabled).toBe(true);
      expect(findBtn('Save Layout').disabled).toBe(true);
      expect(findBtn('Discard Changes').disabled).toBe(true);
    });

    it('never shows the unsaved-changes indicator when nothing is unsaved (even with the mode on)', async () => {
      // The parent's bind:this contract (hasUnsavedChanges === false, so shelf
      // switches always proceed) is exercised in the app; here the observable
      // surface is the toolbar's indicator.
      const { container } = renderCanvas();
      await waitForRendered();
      const findBtn = (label) =>
        [...container.querySelectorAll('button')].find((b) => b.textContent.includes(label));
      expect(container.querySelector('.unsaved-indicator')).toBeNull();
      findBtn('Edit Shelves').click();
      await new Promise((r) => setTimeout(r, 80));
      expect(container.querySelector('.unsaved-indicator')).toBeNull();
    });

    it('rides the unsaved dot on the toggle while the mode is off (dirty layout)', async () => {
      // Dirty + mode OFF: the centre indicator is hidden with the mode, so the
      // toggle carries the "●" dot as the visible signal.
      const { container } = renderCanvas();
      await waitForRendered();
      const findBtn = (label) =>
        [...container.querySelectorAll('button')].find((b) => b.textContent.includes(label));
      findBtn('Edit Shelves').click();
      await waitFor(() => expect(latestInstance('shelf-shelf-1').draggable()).toBe(true), { timeout: 2000 });
      // A committed drag (the mock fires the Konva handlers directly).
      const g = latestInstance('shelf-shelf-1');
      const from = { x: g.x(), y: g.y() };
      g.emit('dragstart');
      g.x(from.x + 40);
      g.emit('dragend');
      await new Promise((r) => setTimeout(r, 80)); // let the override commit
      findBtn('Done').click(); // mode off — the dot takes over the signal
      await waitFor(() => {
        const toggle = [...container.querySelectorAll('button')].find((b) =>
          b.textContent.includes('Edit Shelves')
        );
        expect(toggle.querySelector('.unsaved-dot')).not.toBeNull();
      }, { timeout: 2000 });
      expect(container.querySelector('.unsaved-indicator')).toBeNull();
    });
  });

  describe('Edit Shelves mode', () => {
    it('double-clicking a shelf in Edit Shelves mode STILL zooms in (the modal was retired for the sidebar)', async () => {
      // The Edit Shelf modal no longer exists — the
      // double-click ALWAYS zooms, in every edit state.
      const { container } = renderCanvas();
      await waitForRendered();
      const findBtn = (label) =>
        [...container.querySelectorAll('button')].find((b) => b.textContent.includes(label));
      findBtn('Edit Shelves').click();
      await waitFor(() => expect(latestInstance('shelf-shelf-1').draggable()).toBe(true), { timeout: 2000 });
      // The single-view-only container ID label is the zoom-in signal.
      expect(latestInstance('container-label-c-1')).toBeNull();
      latestInstance('shelf-body-shelf-1').emit('dblclick');
      await waitFor(() => expect(latestInstance('container-label-c-1')).not.toBeNull(), { timeout: 2000 });
      expect(globalThis.__mockContainerModalRenders).toHaveLength(0);
    });

    it('a slot double-click in Edit Shelves mode still zooms in (whole-shelf gesture)', async () => {
      const { container } = renderCanvas();
      await waitForRendered();
      const findBtn = (label) =>
        [...container.querySelectorAll('button')].find((b) => b.textContent.includes(label));
      findBtn('Edit Shelves').click();
      await waitFor(() => expect(latestInstance('shelf-shelf-1').draggable()).toBe(true), { timeout: 2000 });
      latestInstance('slot-c-1').emit('dblclick');
      await waitFor(() => expect(latestInstance('container-label-c-1')).not.toBeNull(), { timeout: 2000 });
    });

    it('double-clicking a shelf STILL zooms in when the mode is off (the default)', async () => {
      renderCanvas();
      await waitForRendered();
      latestInstance('shelf-body-shelf-1').emit('dblclick');
      await waitFor(() => expect(latestInstance('container-label-c-1')).not.toBeNull(), { timeout: 2000 });
      // The container details modal never opens on a shelf double-click.
      expect(globalThis.__mockContainerModalRenders).toHaveLength(0);
    });
  });

  describe('aggregate arrange', () => {
    beforeEach(() => {
      vi.mocked(saveShelfLayout).mockReset();
    });

    const findBtn = (container, label) =>
      [...container.querySelectorAll('button')].find((b) => b.textContent.includes(label));

    // Ensures the REAL drag gate is open: a Konva shelf drag can only happen
    // while Edit Shelves mode is on, so every arrange-mechanics
    // test clicks the toolbar toggle first (the same path a user takes — a
    // direct instance-prop assignment does not propagate through this Svelte
    // version's proxy) and waits for the re-render that applies it to the
    // scene.
    async function ensureEditMode(container) {
      // The toggle only reads "Edit Shelves" while OFF (ON reads "Done"), so
      // finding it by that text means the mode is off and must be switched on.
      const btn = [...container.querySelectorAll('button')].find((b) =>
        b.textContent.includes('Edit Shelves')
      );
      if (btn) btn.click();
      await waitFor(() => expect(latestInstance('shelf-shelf-1').draggable()).toBe(true), {
        timeout: 2000,
      });
    }

    // Simulates a Konva shelf drag: dragstart at the group's current position,
    // the move, dragend — then the component records an override and the
    // debounced re-render draws the shelf at the new (world-mm) position.
    async function dragShelf(uuid, dx, dy, container) {
      await ensureEditMode(container);
      const g = latestInstance(`shelf-${uuid}`);
      const from = { x: g.x(), y: g.y() };
      g.emit('dragstart');
      g.x(from.x + dx);
      g.y(from.y + dy);
      g.emit('dragend');
      await waitFor(() => {
        const moved = latestInstance(`shelf-${uuid}`);
        expect(moved.x()).toBeCloseTo(from.x + dx, 5);
        expect(moved.y()).toBeCloseTo(from.y + dy, 5);
      }, { timeout: 2000 });
      return from;
    }

    it('dragging a shelf moves it, selects it, and raises the unsaved indicator', async () => {
      const { container } = renderCanvas();
      await waitForRendered();
      expect(container.querySelector('.unsaved-indicator')).toBeNull();
      // Mode off (default) → the arrange buttons are hidden, not disabled.
      expect(findBtn(container, 'Save Layout')).toBeUndefined();
      expect(findBtn(container, 'Discard Changes')).toBeUndefined();
      expect(findBtn(container, 'Undo')).toBeUndefined();

      // The drag itself requires the mode: dragShelf clicks the toggle first,
      // so AFTER the drag the buttons exist and are enabled (dirty layout).
      const from = await dragShelf('shelf-1', 120, -40, container);
      await waitFor(() => expect(findBtn(container, 'Save Layout')).not.toBeNull(), { timeout: 2000 });

      // The ring only appears after the debounced re-render (the drag selects
      // the shelf); wait for THAT, then assert the re-rendered shelf rests
      // where it was dropped (override > saved > computed reflow).
      await waitFor(() => expect(latestInstance('shelf-ring-shelf-1')).not.toBeNull(), { timeout: 2000 });
      const g = latestInstance('shelf-shelf-1');
      expect(g.x()).toBeCloseTo(from.x + 120, 5);
      expect(g.y()).toBeCloseTo(from.y - 40, 5);
      expect(container.querySelector('.unsaved-indicator')).not.toBeNull();
      expect(findBtn(container, 'Save Layout').disabled).toBe(false);
      expect(findBtn(container, 'Discard Changes').disabled).toBe(false);
      expect(findBtn(container, 'Undo').disabled).toBe(false);
    });

    it('treats a sub-mm drag as a tap (no override, no indicator)', async () => {
      const { container } = renderCanvas();
      await waitForRendered();
      await ensureEditMode(container);
      const g = latestInstance('shelf-shelf-1');
      const from = { x: g.x(), y: g.y() };
      g.emit('dragstart');
      g.x(from.x + 0.2);
      g.y(from.y);
      g.emit('dragend');
      // No state change → no re-render → the (unmoved) node is still live.
      expect(g.destroyed).toBe(false);
      expect(container.querySelector('.unsaved-indicator')).toBeNull();
    });

    it('shift+click toggles multi-select; a drag moves every selected shelf by the same delta', async () => {
      const { container } = renderCanvas();
      await waitForRendered();
      await ensureEditMode(container);

      // Plain click selects A only…
      latestInstance('shelf-body-shelf-1').emit('click');
      await waitFor(() => expect(latestInstance('shelf-ring-shelf-1')).not.toBeNull(), { timeout: 2000 });
      expect(latestInstance('shelf-ring-shelf-2')).toBeNull();

      // …shift+click adds B (the mock's bare payload has no modifier flags,
      // so the test supplies one).
      latestInstance('shelf-body-shelf-2').emit('click', {
        cancelBubble: false,
        evt: { type: 'click', shiftKey: true },
      });
      await waitFor(() => expect(latestInstance('shelf-ring-shelf-2')).not.toBeNull(), { timeout: 2000 });
      expect(latestInstance('shelf-ring-shelf-1')).not.toBeNull(); // still selected

      // Shift+click B again removes it.
      latestInstance('shelf-body-shelf-2').emit('click', {
        cancelBubble: false,
        evt: { type: 'click', shiftKey: true },
      });
      await waitFor(() => expect(latestInstance('shelf-ring-shelf-2')).toBeNull(), { timeout: 2000 });
      expect(latestInstance('shelf-ring-shelf-1')).not.toBeNull();

      // Re-add B, then drag A — BOTH follow.
      latestInstance('shelf-body-shelf-2').emit('click', {
        cancelBubble: false,
        evt: { type: 'click', shiftKey: true },
      });
      await waitFor(() => expect(latestInstance('shelf-ring-shelf-2')).not.toBeNull(), { timeout: 2000 });

      const a = latestInstance('shelf-shelf-1');
      const b = latestInstance('shelf-shelf-2');
      const a0 = { x: a.x(), y: a.y() };
      const b0 = { x: b.x(), y: b.y() };
      a.emit('dragstart');
      a.x(a0.x + 60);
      a.y(a0.y - 25);
      a.emit('dragend');
      await waitFor(() => {
        expect(latestInstance('shelf-shelf-1').x()).toBeCloseTo(a0.x + 60, 5);
        expect(latestInstance('shelf-shelf-1').y()).toBeCloseTo(a0.y - 25, 5);
        expect(latestInstance('shelf-shelf-2').x()).toBeCloseTo(b0.x + 60, 5);
        expect(latestInstance('shelf-shelf-2').y()).toBeCloseTo(b0.y - 25, 5);
      }, { timeout: 2000 });
    });

    it('Esc deselects (clearing the rings)', async () => {
      renderCanvas();
      await waitForRendered();
      latestInstance('shelf-body-shelf-1').emit('click');
      await waitFor(() => expect(latestInstance('shelf-ring-shelf-1')).not.toBeNull(), { timeout: 2000 });
      window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
      await waitFor(() => expect(latestInstance('shelf-ring-shelf-1')).toBeNull(), { timeout: 2000 });
    });

    it('undo reverts the last drag (and disables again once history is empty)', async () => {
      const { container } = renderCanvas();
      await waitForRendered();
      const from = await dragShelf('shelf-1', 120, -40, container);
      expect(latestInstance('shelf-shelf-1').x()).toBeCloseTo(from.x + 120, 5);

      findBtn(container, 'Undo').click();
      await waitFor(() => expect(latestInstance('shelf-shelf-1').x()).toBeCloseTo(from.x, 5), {
        timeout: 2000,
      });
      expect(latestInstance('shelf-shelf-1').y()).toBeCloseTo(from.y, 5);
      expect(container.querySelector('.unsaved-indicator')).toBeNull();
      expect(findBtn(container, 'Undo').disabled).toBe(true);
      expect(findBtn(container, 'Save Layout').disabled).toBe(true);
    });

    it('Auto-Align bottom-aligns each row (the tallest shelf sets the floor), preserving x', async () => {
      // Fixture at the default 1024px viewport: 4 columns, one row of A
      // (1000×300, computed (0,0)) and B (800×200, computed (1350,100));
      // row 0's floor is the tallest shelf's bottom = 300 — both shelves
      // already rest on it.
      const { container } = renderCanvas();
      await waitForRendered();

      // Lift B 50mm off the floor, then Auto-Align.
      await dragShelf('shelf-2', 0, -50, container);
      expect(latestInstance('shelf-shelf-2').y()).toBeCloseTo(50, 5);
      const bx = latestInstance('shelf-shelf-2').x();

      findBtn(container, 'Auto-Align').click();
      await waitFor(() => expect(latestInstance('shelf-shelf-2').y()).toBeCloseTo(100, 5), { timeout: 2000 });
      // x preserved; A untouched (it was already on the floor).
      expect(latestInstance('shelf-shelf-2').x()).toBeCloseTo(bx, 5);
      expect(latestInstance('shelf-shelf-1').y()).toBeCloseTo(0, 5);
      // A row back on its floor is a committed change (undoable) — the
      // indicator shows, and the shelf's bottom is exactly the row floor.
      expect(container.querySelector('.unsaved-indicator')).not.toBeNull();
      // Both shelves' bottoms sit exactly on the row floor (300 = A's height;
      // group nodes carry no dimensions — read the bodies, which have them).
      const a = latestInstance('shelf-shelf-1');
      const b2 = latestInstance('shelf-shelf-2');
      const aBody = latestInstance('shelf-body-shelf-1');
      const bBody = latestInstance('shelf-body-shelf-2');
      expect(a.y() + aBody.height()).toBeCloseTo(300, 5);
      expect(b2.y() + bBody.height()).toBeCloseTo(300, 5);
    });

    it('Auto-Align is a no-op when every shelf already rests on its floor', async () => {
      const { container } = renderCanvas();
      await waitForRendered();
      await ensureEditMode(container);
      findBtn(container, 'Auto-Align').click();
      // No overrides → no indicator, and (no re-render) the first node is
      // still the live one.
      await new Promise((r) => setTimeout(r, 60));
      expect(container.querySelector('.unsaved-indicator')).toBeNull();
      expect(latestInstance('shelf-shelf-1').y()).toBeCloseTo(0, 5);
      expect(latestInstance('shelf-shelf-2').y()).toBeCloseTo(100, 5);
    });

    it('Save Layout persists the dirty positions in one request and clears the indicator', async () => {
      vi.mocked(saveShelfLayout).mockResolvedValueOnce({ success: true, data: [], status: 200 });
      const { container } = renderCanvas();
      await waitForRendered();
      await ensureEditMode(container);

      // A computed (0,0) → dragged to (120,-40); B stays put (its effective
      // equals the computed default → the (0,0) sentinel with nothing saved
      // is skipped, so B is not in the payload).
      await dragShelf('shelf-1', 120, -40, container);

      const saveBtn = findBtn(container, 'Save Layout');
      expect(saveBtn.disabled).toBe(false);
      saveBtn.click();

      await waitFor(() => expect(saveShelfLayout).toHaveBeenCalledTimes(1), { timeout: 2000 });
      expect(saveShelfLayout).toHaveBeenCalledTimes(1);
      expect(saveShelfLayout).toHaveBeenCalledWith([
        { shelf_uuid: 'shelf-1', canvas_x: 120, canvas_y: -40 },
      ]);

      await waitFor(() => expect(container.querySelector('.unsaved-indicator')).toBeNull(), {
        timeout: 2000,
      });
      expect(findBtn(container, 'Save Layout').disabled).toBe(true);
      expect(findBtn(container, 'Discard Changes').disabled).toBe(true);
      expect(findBtn(container, 'Undo').disabled).toBe(true);
    });

    it('keeps the changes (indicator + enabled buttons) when Save Layout fails', async () => {
      const silent = vi.spyOn(console, 'error').mockImplementation(() => {});
      vi.mocked(saveShelfLayout).mockResolvedValueOnce({
        success: false,
        error: '1 of 1 positions saved: shelf-1: boom',
        status: 500,
      });
      const { container } = renderCanvas();
      await waitForRendered();
      await dragShelf('shelf-1', 120, -40, container);

      findBtn(container, 'Save Layout').click();
      await waitFor(() => expect(saveShelfLayout).toHaveBeenCalledTimes(1), { timeout: 2000 });
      await new Promise((r) => setTimeout(r, 60)); // let the save settle
      expect(container.querySelector('.unsaved-indicator')).not.toBeNull();
      expect(findBtn(container, 'Save Layout').disabled).toBe(false);
      // The shelf is still where the user dropped it.
      expect(latestInstance('shelf-shelf-1').x()).toBeCloseTo(120, 5);
      silent.mockRestore();
    });

    it('Discard Changes drops the overrides (shelves reflow back) and clears the indicator', async () => {
      const { container } = renderCanvas();
      await waitForRendered();
      const from = await dragShelf('shelf-1', 120, -40, container);
      expect(latestInstance('shelf-shelf-1').x()).toBeCloseTo(from.x + 120, 5);

      findBtn(container, 'Discard Changes').click();
      await waitFor(() => expect(latestInstance('shelf-shelf-1').x()).toBeCloseTo(from.x, 5), {
        timeout: 2000,
      });
      expect(latestInstance('shelf-shelf-1').y()).toBeCloseTo(from.y, 5);
      expect(container.querySelector('.unsaved-indicator')).toBeNull();
      expect(findBtn(container, 'Save Layout').disabled).toBe(true);
      expect(findBtn(container, 'Undo').disabled).toBe(true);
    });

    it('honours saved canvas positions (the (0,0) sentinel means “computed layout”)', async () => {
      // C has a SAVED position (111,222) → it renders there even though the
      // computed reflow would place it elsewhere; dragging it back on to the
      // computed default saves the (0,0) sentinel (clears the saved position).
      vi.mocked(saveShelfLayout).mockResolvedValueOnce({ success: true, data: [], status: 200 });
      const { container } = renderCanvas({ shelves: [SHELF_A, { ...SHELF_B, canvas_x: 111, canvas_y: 222 }] });
      await waitForRendered();
      // B's computed slot (1350,100) is NOT used — the saved position wins.
      const b = latestInstance('shelf-shelf-2');
      expect(b.x()).toBeCloseTo(111, 5);
      expect(b.y()).toBeCloseTo(222, 5);

      // Drag it back on to the computed default…
      await dragShelf('shelf-2', 1350 - 111, 100 - 222, container);
      // …and save → the sentinel entry clears the saved position.
      findBtn(document.querySelector('.canvas-toolbar'), 'Save Layout').click();
      await waitFor(() => expect(saveShelfLayout).toHaveBeenCalledTimes(1), { timeout: 2000 });
      expect(saveShelfLayout).toHaveBeenCalledWith([
        { shelf_uuid: 'shelf-2', canvas_x: 0, canvas_y: 0 },
      ]);
    });

    it('promptUnsavedChanges guards the parent: confirms, discards, reports', async () => {
      const confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(true);
      let discarded = false;
      const { container, component } = renderCanvas({ onDiscarded: () => { discarded = true; } });
      await waitForRendered();

      // Nothing unsaved → proceeds without prompting.
      expect(component.promptUnsavedChanges()).toBe(true);
      expect(confirmSpy).not.toHaveBeenCalled();
      expect(component.hasUnsavedChanges).toBe(false);

      // A drag makes the prompt fire; confirming discards + notifies the parent.
      await dragShelf('shelf-1', 10, 10, container);
      expect(component.hasUnsavedChanges).toBe(true);
      expect(component.promptUnsavedChanges()).toBe(true);
      expect(confirmSpy).toHaveBeenCalledTimes(1);
      expect(discarded).toBe(true);
      expect(component.hasUnsavedChanges).toBe(false);

      // …and declining keeps the changes.
      await dragShelf('shelf-1', 10, 10, container);
      confirmSpy.mockReturnValue(false);
      expect(component.promptUnsavedChanges()).toBe(false);
      expect(component.hasUnsavedChanges).toBe(true);

      confirmSpy.mockRestore();
    });
  });

  describe('reference photo', () => {
    // SHELF_A (1000×300mm) with a reference photo. The upload-default photo
    // geometry is 125% of the shelf rect, centred: x = y = -12.5% →
    // (-125, -37.5) at 1250×375mm.
    const SHELF_A_PHOTO = { ...SHELF_A, image_url: '/shelf-photos/A-Science.png' };
    const SHELF_A_SAVED_PHOTO = {
      ...SHELF_A,
      image_url: '/shelf-photos/A-Science.png',
      photo_x: 10,
      photo_y: 20,
      photo_w: 500,
      photo_h: 200,
    };

    const findBtn = (container, label) =>
      [...container.querySelectorAll('button')].find((b) => b.textContent.includes(label));

    // Same gate as the arrange block: a photo gesture is only possible while
    // Edit Shelves mode is on (click the toolbar toggle, wait for the
    // re-render that applies it).
    async function ensureEditMode(container) {
      const btn = [...container.querySelectorAll('button')].find((b) =>
        b.textContent.includes('Edit Shelves')
      );
      if (btn) btn.click();
      await waitFor(() => expect(latestInstance('shelf-shelf-1').draggable()).toBe(true), {
        timeout: 2000,
      });
    }

    it('renders no photo layer (and no slider) while Edit Shelves is off', async () => {
      const { container } = renderCanvas({ shelves: [SHELF_A_PHOTO, SHELF_B] });
      await waitForRendered();
      expect(latestInstance('photo-top-shelf-1')).toBeNull();
      expect(latestInstance('photo-bottom-shelf-1')).toBeNull();
      expect(container.querySelector('#photo-opacity-slider')).toBeNull();
    });

    it('renders both copies at the upload default (125% of the shelf, centred) in edit mode', async () => {
      const { container } = renderCanvas({ shelves: [SHELF_A_PHOTO, SHELF_B] });
      await waitForRendered();
      await ensureEditMode(container);
      const top = latestInstance('photo-top-shelf-1');
      const bottom = latestInstance('photo-bottom-shelf-1');
      expect(top).not.toBeNull();
      expect(bottom).not.toBeNull();
      for (const n of [top, bottom]) {
        expect(n.x()).toBeCloseTo(-125, 5);
        expect(n.y()).toBeCloseTo(-37.5, 5);
        expect(n.width()).toBeCloseTo(1250, 5);
        expect(n.height()).toBeCloseTo(375, 5);
      }
      // The bottom copy is opaque; the top copy is at the slider default.
      expect(bottom.opacity()).toBe(1);
      expect(top.opacity()).toBeCloseTo(0.25, 5);
    });

    it('prefers stored photo geometry over the upload default', async () => {
      const { container } = renderCanvas({ shelves: [SHELF_A_SAVED_PHOTO, SHELF_B] });
      await waitForRendered();
      await ensureEditMode(container);
      const top = latestInstance('photo-top-shelf-1');
      expect(top.x()).toBeCloseTo(10, 5);
      expect(top.y()).toBeCloseTo(20, 5);
      expect(top.width()).toBeCloseTo(500, 5);
      expect(top.height()).toBeCloseTo(200, 5);
    });

    it('selects the photo on a single click (66% floor, bottom hidden, handles + mm tip)', async () => {
      const { container } = renderCanvas({ shelves: [SHELF_A_PHOTO, SHELF_B] });
      await waitForRendered();
      await ensureEditMode(container);
      expect(latestInstance('photo-handle-br-shelf-1')).toBeNull();

      latestInstance('photo-top-shelf-1').emit('click');
      await waitFor(() => expect(latestInstance('photo-handle-br-shelf-1')).not.toBeNull(), {
        timeout: 2000,
      });
      expect(latestInstance('photo-top-shelf-1').opacity()).toBeCloseTo(0.66, 5);
      expect(latestInstance('photo-bottom-shelf-1').visible()).toBe(false);
      expect(latestInstance('photo-tip-shelf-1').text()).toBe('1250 × 375 mm');
      // Selecting the photo cleared the shelf selection (one target at a time).
      expect(latestInstance('shelf-ring-shelf-1')).toBeNull();
    });

    it('deselects the photo on a second click, on Esc, and on an empty-canvas click', async () => {
      const { container } = renderCanvas({ shelves: [SHELF_A_PHOTO, SHELF_B] });
      await waitForRendered();
      await ensureEditMode(container);

      // Second click toggles off.
      latestInstance('photo-top-shelf-1').emit('click');
      await waitFor(() => expect(latestInstance('photo-handle-br-shelf-1')).not.toBeNull(), {
        timeout: 2000,
      });
      latestInstance('photo-top-shelf-1').emit('click');
      await waitFor(() => expect(latestInstance('photo-handle-br-shelf-1')).toBeNull(), {
        timeout: 2000,
      });
      expect(latestInstance('photo-top-shelf-1').opacity()).toBeCloseTo(0.25, 5);
      expect(latestInstance('photo-bottom-shelf-1').visible()).toBe(true);

      // Esc deselects.
      latestInstance('photo-top-shelf-1').emit('click');
      await waitFor(() => expect(latestInstance('photo-handle-br-shelf-1')).not.toBeNull(), {
        timeout: 2000,
      });
      window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
      await waitFor(() => expect(latestInstance('photo-handle-br-shelf-1')).toBeNull(), {
        timeout: 2000,
      });

      // An empty-canvas click deselects.
      latestInstance('photo-top-shelf-1').emit('click');
      await waitFor(() => expect(latestInstance('photo-handle-br-shelf-1')).not.toBeNull(), {
        timeout: 2000,
      });
      lastOf('Stage').emit('click');
      await waitFor(() => expect(latestInstance('photo-handle-br-shelf-1')).toBeNull(), {
        timeout: 2000,
      });
    });

    it('double-clicking the photo zooms in to the shelf (the modal was retired for the sidebar)', async () => {
      const { container } = renderCanvas({ shelves: [SHELF_A_PHOTO, SHELF_B] });
      await waitForRendered();
      await ensureEditMode(container);
      // The single-view-only container label is the zoom-in signal.
      expect(latestInstance('container-label-c-1')).toBeNull();
      latestInstance('photo-top-shelf-1').emit('dblclick');
      await waitFor(() => expect(latestInstance('container-label-c-1')).not.toBeNull(), { timeout: 2000 });
    });

    it('a photo move drag writes an override (the shelf does not follow) and joins Save Layout', async () => {
      vi.mocked(saveShelfLayout).mockResolvedValueOnce({ success: true, data: [], status: 200 });
      const { container } = renderCanvas({ shelves: [SHELF_A_PHOTO, SHELF_B] });
      await waitForRendered();
      await ensureEditMode(container);

      const g0 = { x: latestInstance('shelf-shelf-1').x(), y: latestInstance('shelf-shelf-1').y() };
      const top = latestInstance('photo-top-shelf-1');
      const from = { x: top.x(), y: top.y() }; // (-125, -37.5)
      top.emit('dragstart');
      top.x(from.x + 50);
      top.y(from.y + 20);
      top.emit('dragend');
      await waitFor(() => {
        expect(latestInstance('photo-top-shelf-1').x()).toBeCloseTo(from.x + 50, 5);
        expect(latestInstance('photo-top-shelf-1').y()).toBeCloseTo(from.y + 20, 5);
      }, { timeout: 2000 });
      // The shelf group did NOT move with the photo.
      expect(latestInstance('shelf-shelf-1').x()).toBeCloseTo(g0.x, 5);
      expect(latestInstance('shelf-shelf-1').y()).toBeCloseTo(g0.y, 5);
      // The unsaved-changes indicator rides the photo override too.
      expect(container.querySelector('.unsaved-indicator')).not.toBeNull();

      findBtn(container, 'Save Layout').click();
      await waitFor(() => expect(saveShelfLayout).toHaveBeenCalledTimes(1), { timeout: 2000 });
      expect(saveShelfLayout).toHaveBeenCalledWith([
        // Shelf A sits on the computed reflow (no saved position) → the (0,0)
        // sentinel position + the adjusted photo geometry.
        {
          shelf_uuid: 'shelf-1',
          canvas_x: 0,
          canvas_y: 0,
          photo_x: -75,
          photo_y: -17.5,
          photo_w: 1250,
          photo_h: 375,
        },
      ]);
    });

    it('a corner resize drags against the opposite anchor (live mm tooltip)', async () => {
      const { container } = renderCanvas({ shelves: [SHELF_A_PHOTO, SHELF_B] });
      await waitForRendered();
      await ensureEditMode(container);

      // Select first (the handles only render while selected) …
      latestInstance('photo-top-shelf-1').emit('click');
      await waitFor(() => expect(latestInstance('photo-handle-br-shelf-1')).not.toBeNull(), {
        timeout: 2000,
      });

      // …then drag the BR corner to (437.5, 112.5) — the anchor is the TL
      // corner at (-125, -37.5), so the box becomes 562.5×150 anchored there.
      const hs = 8 / lastOf('Stage').scaleX(); // screen-constant handle size
      const h = latestInstance('photo-handle-br-shelf-1');
      h.emit('dragstart');
      h.x(437.5 - hs / 2);
      h.y(112.5 - hs / 2);
      h.emit('dragmove');
      h.emit('dragend');
      await waitFor(() => expect(latestInstance('photo-top-shelf-1').width()).toBeCloseTo(562.5, 5), {
        timeout: 2000,
      });
      expect(latestInstance('photo-top-shelf-1').height()).toBeCloseTo(150, 5);
      expect(latestInstance('photo-top-shelf-1').x()).toBeCloseTo(-125, 5);
      expect(latestInstance('photo-top-shelf-1').y()).toBeCloseTo(-37.5, 5);
      expect(latestInstance('photo-tip-shelf-1').text()).toBe('563 × 150 mm');
      expect(container.querySelector('.unsaved-indicator')).not.toBeNull();
    });

    it('undo reverts the last photo geometry change; discard throws it away', async () => {
      const { container } = renderCanvas({ shelves: [SHELF_A_PHOTO, SHELF_B] });
      await waitForRendered();
      await ensureEditMode(container);

      latestInstance('photo-top-shelf-1').emit('click');
      await waitFor(() => expect(latestInstance('photo-handle-br-shelf-1')).not.toBeNull(), {
        timeout: 2000,
      });
      const hs = 8 / lastOf('Stage').scaleX();
      const h = latestInstance('photo-handle-br-shelf-1');
      h.emit('dragstart');
      h.x(437.5 - hs / 2);
      h.y(112.5 - hs / 2);
      h.emit('dragmove');
      h.emit('dragend');
      await waitFor(() => expect(latestInstance('photo-top-shelf-1').width()).toBeCloseTo(562.5, 5), {
        timeout: 2000,
      });

      // Undo → back to the upload default.
      findBtn(container, 'Undo').click();
      await waitFor(() => expect(latestInstance('photo-top-shelf-1').width()).toBeCloseTo(1250, 5), {
        timeout: 2000,
      });
      expect(latestInstance('photo-top-shelf-1').height()).toBeCloseTo(375, 5);
      expect(container.querySelector('.unsaved-indicator')).toBeNull();

      // …and a second resize is discarded for good.
      latestInstance('photo-top-shelf-1').emit('click');
      await waitFor(() => expect(latestInstance('photo-handle-br-shelf-1')).not.toBeNull(), {
        timeout: 2000,
      });
      const h2 = latestInstance('photo-handle-br-shelf-1');
      h2.emit('dragstart');
      h2.x(437.5 - hs / 2);
      h2.y(112.5 - hs / 2);
      h2.emit('dragmove');
      h2.emit('dragend');
      await waitFor(() => expect(latestInstance('photo-top-shelf-1').width()).toBeCloseTo(562.5, 5), {
        timeout: 2000,
      });
      findBtn(container, 'Discard Changes').click();
      await waitFor(() => expect(latestInstance('photo-top-shelf-1').width()).toBeCloseTo(1250, 5), {
        timeout: 2000,
      });
      expect(container.querySelector('.unsaved-indicator')).toBeNull();
    });

    it('the photo follows its shelf when the shelf is dragged', async () => {
      const { container } = renderCanvas({ shelves: [SHELF_A_PHOTO, SHELF_B] });
      await waitForRendered();
      await ensureEditMode(container);
      const g0 = { x: latestInstance('shelf-shelf-1').x(), y: latestInstance('shelf-shelf-1').y() };
      const topLocalX = latestInstance('photo-top-shelf-1').x();

      const g = latestInstance('shelf-shelf-1');
      g.emit('dragstart');
      g.x(g0.x + 60);
      g.y(g0.y + 30);
      g.emit('dragend');
      await waitFor(() => {
        expect(latestInstance('shelf-shelf-1').x()).toBeCloseTo(g0.x + 60, 5);
        expect(latestInstance('shelf-shelf-1').y()).toBeCloseTo(g0.y + 30, 5);
      }, { timeout: 2000 });
      // The photo's shelf-LOCAL geometry is untouched (it rides the group).
      expect(latestInstance('photo-top-shelf-1').x()).toBeCloseTo(topLocalX, 5);
    });

    it('the opacity slider appears only in edit mode with a photo, drives the top copy, and is remembered', async () => {
      const { container } = renderCanvas({ shelves: [SHELF_A_PHOTO, SHELF_B] });
      await waitForRendered();
      expect(container.querySelector('#photo-opacity-slider')).toBeNull();

      await ensureEditMode(container);
      const slider = container.querySelector('#photo-opacity-slider');
      expect(slider).not.toBeNull();
      expect(slider.value).toBe('0.25'); // the default

      slider.value = '0.8';
      slider.dispatchEvent(new Event('input', { bubbles: true }));
      await waitFor(() => expect(latestInstance('photo-top-shelf-1').opacity()).toBeCloseTo(0.8, 5), {
        timeout: 2000,
      });
      expect(localStorage.getItem('shelves.photo.opacity.v1')).toBe('0.8');

      // A selected photo never renders below the 66% floor, even at 80%…
      // (80 > 66 → 80) — and a selected photo at the 25% default floors at 66.
      slider.value = '0.25';
      slider.dispatchEvent(new Event('input', { bubbles: true }));
      await waitFor(() => expect(latestInstance('photo-top-shelf-1').opacity()).toBeCloseTo(0.25, 5));
      latestInstance('photo-top-shelf-1').emit('click');
      await waitFor(() => expect(latestInstance('photo-top-shelf-1').opacity()).toBeCloseTo(0.66, 5), {
        timeout: 2000,
      });
    });
  });

  describe('Edit Containers (focused view)', () => {
    const findBtn = (container, label) =>
      [...container.querySelectorAll('button')].find((b) => b.textContent.includes(label));

    // The focused-view toggle reads "Edit Containers" — click it and wait for
    // the re-render that applies the mode to the scene.
    async function enableEditContainers(container) {
      findBtn(container, 'Edit Containers').click();
      await new Promise((r) => setTimeout(r, 80));
    }

    it('a slot click selects the container (glow) and does NOT open the details modal', async () => {
      const { container } = renderCanvas({ view: 'shelf-1' });
      await waitForRendered();
      await enableEditContainers(container);
      expect(globalThis.__mockContainerModalRenders).toHaveLength(0);
      expect(latestInstance('container-ring-c-1')).toBeNull();
      latestInstance('slot-c-1').emit('click');
      await waitFor(() => expect(latestInstance('container-ring-c-1')).not.toBeNull(), { timeout: 2000 });
      // The details modal must NOT open in edit mode.
      expect(globalThis.__mockContainerModalRenders).toHaveLength(0);
      // The ring is the blurred-edge selection glow, like the shelf ring.
      expect(latestInstance('container-ring-c-1').shadowBlur).toBeGreaterThan(0);
    });

    it('a second click on the same slot deselects the container', async () => {
      const { container } = renderCanvas({ view: 'shelf-1' });
      await waitForRendered();
      await enableEditContainers(container);
      latestInstance('slot-c-1').emit('click');
      await waitFor(() => expect(latestInstance('container-ring-c-1')).not.toBeNull(), { timeout: 2000 });
      latestInstance('slot-c-1').emit('click');
      await waitFor(() => expect(latestInstance('container-ring-c-1')).toBeNull(), { timeout: 2000 });
    });

    // A 1×2 shelf with two plain containers — the multi-select fixture.
    const SHELF_1X2 = { ...SHELF_A, grid_columns: 2 };
    const C2 = { ...CONTAINER, container_uuid: 'c-2', display_label: 'A-2', grid_column: 1 };
    const TWO = [CONTAINER, C2];
    const renderTwo = () =>
      renderCanvas({
        view: 'shelf-1',
        shelves: [SHELF_1X2, SHELF_B],
        containers: TWO,
        books: [],
        ledMappings: [],
      });

    it('a modifier-click adds a second container to the selection (both glow)', async () => {
      const { container } = renderTwo();
      await waitForRendered();
      await enableEditContainers(container);
      latestInstance('slot-c-1').emit('click');
      await waitFor(() => expect(latestInstance('container-ring-c-1')).not.toBeNull(), { timeout: 2000 });
      // A shift-click on the sibling ADDS it to the selection.
      latestInstance('slot-c-2').emit('click', { cancelBubble: false, evt: { shiftKey: true } });
      await waitFor(() => expect(latestInstance('container-ring-c-2')).not.toBeNull(), { timeout: 2000 });
      expect(latestInstance('container-ring-c-1')).not.toBeNull(); // still selected
    });

    it('a modifier-click on a selected container removes it from the selection', async () => {
      const { container } = renderTwo();
      await waitForRendered();
      await enableEditContainers(container);
      latestInstance('slot-c-1').emit('click');
      await waitFor(() => expect(latestInstance('container-ring-c-1')).not.toBeNull(), { timeout: 2000 });
      latestInstance('slot-c-2').emit('click', { cancelBubble: false, evt: { shiftKey: true } });
      await waitFor(() => expect(latestInstance('container-ring-c-2')).not.toBeNull(), { timeout: 2000 });
      // Shift-click c-1 again → it leaves; c-2 remains the (sole) selection.
      latestInstance('slot-c-1').emit('click', { cancelBubble: false, evt: { shiftKey: true } });
      await waitFor(() => expect(latestInstance('container-ring-c-1')).toBeNull(), { timeout: 2000 });
      expect(latestInstance('container-ring-c-2')).not.toBeNull();
    });

    it('a plain click on a member of a multi-selection collapses the selection to it', async () => {
      const { container } = renderTwo();
      await waitForRendered();
      await enableEditContainers(container);
      latestInstance('slot-c-1').emit('click');
      await waitFor(() => expect(latestInstance('container-ring-c-1')).not.toBeNull(), { timeout: 2000 });
      latestInstance('slot-c-2').emit('click', { cancelBubble: false, evt: { shiftKey: true } });
      await waitFor(() => expect(latestInstance('container-ring-c-2')).not.toBeNull(), { timeout: 2000 });
      // A plain click on c-2 while both are selected: collapse to c-2.
      latestInstance('slot-c-2').emit('click');
      await new Promise((r) => setTimeout(r, 80));
      expect(latestInstance('container-ring-c-2')).not.toBeNull();
      expect(latestInstance('container-ring-c-1')).toBeNull();
    });

    it('Esc clears a whole multi-selection (and stays in the focused view)', async () => {
      const { container } = renderTwo();
      await waitForRendered();
      await enableEditContainers(container);
      latestInstance('slot-c-1').emit('click');
      await waitFor(() => expect(latestInstance('container-ring-c-1')).not.toBeNull(), { timeout: 2000 });
      latestInstance('slot-c-2').emit('click', { cancelBubble: false, evt: { shiftKey: true } });
      await waitFor(() => expect(latestInstance('container-ring-c-2')).not.toBeNull(), { timeout: 2000 });
      window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
      await waitFor(() => expect(latestInstance('container-ring-c-1')).toBeNull(), { timeout: 2000 });
      await waitFor(() => expect(latestInstance('container-ring-c-2')).toBeNull(), { timeout: 2000 });
      // The view did NOT zoom out: shelf-2 is still dimmed.
      await new Promise((r) => setTimeout(r, 120));
      expect(latestInstance('shelf-shelf-2').opacity()).toBeLessThan(0.5);
    });

    describe('keyboard (arrows + Enter)', () => {
      // A 2×2 grid of four plain containers — the navigation fixture:
      // c-1 (0,0) · c-2 (0,1) / c-3 (1,0) · c-4 (1,1).
      const SHELF_2X2 = { ...SHELF_A, grid_columns: 2, grid_rows: 2 };
      const C3 = {
        ...CONTAINER,
        container_uuid: 'c-3',
        display_label: 'A-3',
        grid_row: 1,
        grid_column: 0,
      };
      const C4 = {
        ...CONTAINER,
        container_uuid: 'c-4',
        display_label: 'A-4',
        grid_row: 1,
        grid_column: 1,
      };
      const renderFour = (overrides = {}) =>
        renderCanvas({
          view: 'shelf-1',
          shelves: [SHELF_2X2, SHELF_B],
          containers: [CONTAINER, C2, C3, C4],
          books: [],
          ledMappings: [],
          editMode: true,
          ...overrides,
        });
      const key = (k, init = {}) =>
        window.dispatchEvent(new KeyboardEvent('keydown', { key: k, ...init }));
      const ring = (uuid) => latestInstance(`container-ring-${uuid}`);

      it('arrows move the selection around the grid (a plain press collapses)', async () => {
        renderFour();
        await waitForRendered();
        latestInstance('slot-c-1').emit('click');
        await waitFor(() => expect(ring('c-1')).not.toBeNull(), { timeout: 2000 });
        key('ArrowRight');
        await waitFor(() => expect(ring('c-2')).not.toBeNull(), { timeout: 2000 });
        expect(ring('c-1')).toBeNull(); // collapsed to the neighbour
        key('ArrowDown');
        await waitFor(() => expect(ring('c-4')).not.toBeNull(), { timeout: 2000 });
        expect(ring('c-2')).toBeNull();
        key('ArrowLeft');
        await waitFor(() => expect(ring('c-3')).not.toBeNull(), { timeout: 2000 });
        key('ArrowUp');
        await waitFor(() => expect(ring('c-1')).not.toBeNull(), { timeout: 2000 });
        // The view never left the focused shelf (arrows never zoom out).
        expect(latestInstance('shelf-shelf-2').opacity()).toBeLessThan(0.5);
      });

      it('shift+arrow toggles membership like a modifier-click', async () => {
        renderFour();
        await waitForRendered();
        latestInstance('slot-c-1').emit('click');
        await waitFor(() => expect(ring('c-1')).not.toBeNull(), { timeout: 2000 });
        key('ArrowRight', { shiftKey: true });
        await waitFor(() => expect(ring('c-2')).not.toBeNull(), { timeout: 2000 });
        expect(ring('c-1')).not.toBeNull(); // still in the multi
        // Shift+arrow back onto c-1 → it leaves (toggle), c-2 stays.
        key('ArrowLeft', { shiftKey: true });
        await waitFor(() => expect(ring('c-1')).toBeNull(), { timeout: 2000 });
        expect(ring('c-2')).not.toBeNull();
      });

      it('arrows without a selection do nothing (no anchor, no modal)', async () => {
        renderFour();
        await waitForRendered();
        key('ArrowRight');
        await new Promise((r) => setTimeout(r, 80));
        expect(ring('c-1')).toBeNull();
        expect(ring('c-2')).toBeNull();
        expect(globalThis.__mockContainerModalRenders).toHaveLength(0);
      });

      it('arrows do nothing with Edit Containers off', async () => {
        renderFour({ editMode: false });
        await waitForRendered();
        key('ArrowRight');
        await new Promise((r) => setTimeout(r, 80));
        expect(ring('c-1')).toBeNull();
      });

      it('Enter asks the parent to focus the sidebar (only with a selection)', async () => {
        const focusSidebar = vi.fn();
        renderFour({ onFocusSidebar: focusSidebar });
        await waitForRendered();
        key('Enter');
        expect(focusSidebar).not.toHaveBeenCalled();
        latestInstance('slot-c-1').emit('click');
        await waitFor(() => expect(ring('c-1')).not.toBeNull(), { timeout: 2000 });
        key('Enter');
        expect(focusSidebar).toHaveBeenCalledTimes(1);
      });

      it('never hijacks keys typed into a form control', async () => {
        const { container } = renderFour();
        await waitForRendered();
        latestInstance('slot-c-1').emit('click');
        await waitFor(() => expect(ring('c-1')).not.toBeNull(), { timeout: 2000 });
        // The toolbar's zoom slider: an arrow pressed there must not move
        // the selection (the window handler ignores editable targets).
        const zoomInput = container.querySelector('#zoom-slider');
        expect(zoomInput).not.toBeNull();
        zoomInput.dispatchEvent(
          new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true })
        );
        await new Promise((r) => setTimeout(r, 80));
        expect(ring('c-1')).not.toBeNull();
        expect(ring('c-2')).toBeNull();
      });
    });

    it('an empty-canvas click in edit mode deselects INSTEAD of zooming out', async () => {
      const { container } = renderCanvas({ view: 'shelf-1' });
      await waitForRendered();
      await enableEditContainers(container);
      latestInstance('slot-c-1').emit('click');
      await waitFor(() => expect(latestInstance('container-ring-c-1')).not.toBeNull(), { timeout: 2000 });
      lastOf('Stage').emit('click');
      await waitFor(() => expect(latestInstance('container-ring-c-1')).toBeNull(), { timeout: 2000 });
      // The view did NOT zoom out: shelf-2 is still dimmed (a zoom-out would
      // have started the 250 ms fade back to full, and 120 ms into it the
      // sibling would already read brighter than 0.5).
      await new Promise((r) => setTimeout(r, 120));
      expect(latestInstance('shelf-shelf-2').opacity()).toBeLessThan(0.5);
    });

    it('an ignored container is ghosted in the ZOOMED view (edit or not) and unclickable outside edit', async () => {
      const { container } = renderCanvas({
        view: 'shelf-1',
        containers: [{ ...CONTAINER, ignored: true }],
      });
      await waitForRendered();
      // Non-edit zoom: a turned-off cell is visibly off (dashed, 50% ghost)
      // even with Edit Containers off (the old behaviour let it render bright
      // + clickable after exiting edit).
      expect(latestInstance('slot-c-1').opacity()).toBeCloseTo(0.5, 5);
      expect(latestInstance('slot-c-1').dash().length).toBeGreaterThan(0);
      expect(latestInstance('container-label-c-1').opacity()).toBeCloseTo(0.5, 5);
      // ...and a click on it is swallowed — the details modal must NOT open.
      expect(globalThis.__mockContainerModalRenders).toHaveLength(0);
      latestInstance('slot-c-1').emit('click');
      await new Promise((r) => setTimeout(r, 50));
      expect(globalThis.__mockContainerModalRenders).toHaveLength(0);
      // Edit Containers: the same ghost is SELECTABLE (inspect / re-enable).
      await enableEditContainers(container);
      expect(latestInstance('slot-c-1').opacity()).toBeCloseTo(0.5, 5);
      latestInstance('slot-c-1').emit('click');
      await waitFor(() => expect(latestInstance('container-ring-c-1')).not.toBeNull(), { timeout: 2000 });
      expect(globalThis.__mockContainerModalRenders).toHaveLength(0);
    });

    // A 1×2 shelf: c-1 spans both cells (the union), c-2 was absorbed into it
    // (ignored + the spanned_by pointer the backend's resolveSpanCoverage sets).
    const SPANNED_SHELF = { ...SHELF_A, grid_columns: 2 };
    const SPANNER = {
      ...CONTAINER,
      display_label: 'A-1',
      grid_column: 0,
      span_rows: 1,
      span_cols: 2,
      width: 800, // the union (2 × 400)
    };
    const ABSORBED = {
      ...CONTAINER,
      container_uuid: 'c-2',
      display_label: 'A-2',
      grid_column: 1,
      ignored: true,
      spanned_by: 'c-1',
    };
    // A LED mapping on the ABSORBED container — its summary rect must follow
    // the cell's visibility (hidden outside edit, ghosted inside it).
    const ABSORBED_LED = { ...LED_MAPPING, belongs_to_container: 'c-2' };

    it('an absorbed (span-covered) cell is hidden in the zoomed view outside Edit Containers', async () => {
      renderCanvas({
        view: 'shelf-1',
        shelves: [SPANNED_SHELF, SHELF_B],
        containers: [SPANNER, ABSORBED],
        books: [],
        ledMappings: [ABSORBED_LED],
      });
      await waitForRendered('shelf-label-shelf-1');
      // The spanner renders (as its union)…
      expect(latestInstance('slot-c-1')).not.toBeNull();
      // …and the absorbed cell is INVISIBLE (no slot, no label, no LED) —
      // its space belongs to the span (invisible outside edit).
      expect(latestInstance('slot-c-2')).toBeNull();
      expect(latestInstance('container-label-c-2')).toBeNull();
      expect(latestInstance('led-m-1')).toBeNull();
    });

    it('an absorbed cell is ghosted (dashed, 50%) in the zoomed Edit Containers view', async () => {
      const { container } = renderCanvas({
        view: 'shelf-1',
        shelves: [SPANNED_SHELF, SHELF_B],
        containers: [SPANNER, ABSORBED],
        books: [],
        ledMappings: [ABSORBED_LED],
      });
      await waitForRendered('shelf-label-shelf-1');
      await enableEditContainers(container);
      const ghost = latestInstance('slot-c-2');
      expect(ghost).not.toBeNull();
      expect(ghost.opacity()).toBeCloseTo(0.5, 5);
      expect(ghost.dash().length).toBeGreaterThan(0);
      // The absorbed cell's LED summary ghosts with it.
      const led = latestInstance('led-m-1');
      expect(led).not.toBeNull();
      expect(led.opacity()).toBeCloseTo(0.5, 5);
      // Selectable in edit mode (the sidebar shows the span note).
      ghost.emit('click');
      await waitFor(() => expect(latestInstance('container-ring-c-2')).not.toBeNull(), { timeout: 2000 });
    });

    it('absorbed cells are hidden in the AGGREGATE view (the spanner stands in for them)', async () => {
      renderCanvas({
        view: 'all',
        shelves: [SPANNED_SHELF, SHELF_B],
        containers: [SPANNER, ABSORBED],
        books: [],
        ledMappings: [],
      });
      await waitForRendered();
      expect(latestInstance('slot-c-1')).not.toBeNull();
      expect(latestInstance('slot-c-2')).toBeNull();
      expect(latestInstance('container-label-c-2')).toBeNull();
    });
  });

  describe('toolbar zoom slider (ticket 68)', () => {
    // The same mock wheel event shape as the smart-zoom block below.
    const wheel = (stage, deltaY) =>
      stage.emit('wheel', {
        cancelBubble: false,
        target: stage,
        evt: { type: 'wheel', deltaY: deltaY * 100, deltaMode: 0, preventDefault() {} },
      });

    it('dragging the slider zooms the canvas and the number box tracks', async () => {
      const { container } = renderCanvas();
      await waitForRendered();
      await new Promise((r) => setTimeout(r, 100)); // settle the mount fit
      const slider = container.querySelector('input[type="range"].zoom-slider');
      const box = container.querySelector('input[type="number"].zoom-input');
      expect(slider).not.toBeNull();
      expect(box).not.toBeNull();
      // Slider position 50 → log-scale zoom ≈ 71% (0.05 × 200^0.5 ≈ 0.707)
      Object.defineProperty(slider, 'value', { configurable: true, writable: true, value: '50' });
      slider.dispatchEvent(new Event('input', { bubbles: true }));
      const stage = lastOf('Stage');
      await waitFor(() => expect(stage.scaleX()).toBeCloseTo(0.71, 1));
      await waitFor(() => expect(Number(box.value)).toBeGreaterThanOrEqual(65));
      await waitFor(() => expect(Number(box.value)).toBeLessThanOrEqual(75));
    });

    it('typing into the box jumps the slider to the log-mapped position', async () => {
      const { container } = renderCanvas();
      await waitForRendered();
      await new Promise((r) => setTimeout(r, 100));
      const slider = container.querySelector('input[type="range"].zoom-slider');
      const box = container.querySelector('input[type="number"].zoom-input');
      // Type 150% → scale 1.5 → slider pos = 100·ln(1.5/0.05)/ln(200) ≈ 64
      Object.defineProperty(box, 'value', { configurable: true, writable: true, value: '150' });
      box.dispatchEvent(new Event('input', { bubbles: true }));
      box.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
      await waitFor(() => {
        const pos = Number(slider.value);
        expect(pos).toBeGreaterThanOrEqual(60);
        expect(pos).toBeLessThanOrEqual(68);
      });
    });

    it('a wheel zoom moves the slider and the box together', async () => {
      const { container } = renderCanvas();
      await waitForRendered();
      await new Promise((r) => setTimeout(r, 100));
      const slider = container.querySelector('input[type="range"].zoom-slider');
      const box = container.querySelector('input[type="number"].zoom-input');
      const before = Number(slider.value);
      const stage = lastOf('Stage');
      stage.scale({ x: 2, y: 2 });
      stage.position({ x: -100, y: 0 });
      wheel(stage, -1);
      await waitFor(() => {
        expect(Number(slider.value)).toBeGreaterThan(before);
        // Slider (0–100 log pos) and box (5–1000 % zoom) are in different
        // units; they stay in sync via the shared scale state.
        const expectedSlider = Math.round(
          100 * Math.log(Number(box.value) / 100 / 0.05) / Math.log(200)
        );
        expect(Number(slider.value)).toBe(expectedSlider);
      });
    });
  });

  describe('smart zoom', () => {
    // A mock wheel event the stage handler can consume (jsdom's bare emit
    // payload has no deltaY / preventDefault). One "notch" = 100 normalised
    // pixel units of deltaY — a FULL zoom step (wheel-zoom.js scales the
    // per-event zoom by the delta magnitude), so the 1.03-per-tick
    // assertions in this block are unchanged.
    const wheel = (stage, deltaY) =>
      stage.emit('wheel', {
        cancelBubble: false,
        target: stage,
        evt: { type: 'wheel', deltaY: deltaY * 100, deltaMode: 0, preventDefault() {} },
      });

    it('snaps the view to a dominating shelf when a wheel zoom settles', async () => {
      renderCanvas();
      await waitForRendered();
      await new Promise((r) => setTimeout(r, 100)); // settle the mount fit
      const stage = lastOf('Stage');
      // A manual deep zoom onto shelf A (the mock stage is driven directly).
      stage.scale({ x: 2, y: 2 });
      stage.position({ x: -500, y: 0 });
      wheel(stage, -1); // one settled tick keeps the frame
      // The single-view-only container label is the zoom-in signal.
      await waitFor(() => expect(latestInstance('container-label-c-1')).not.toBeNull(), { timeout: 2000 });
      // The user's MANUAL camera is preserved (2.06 after the tick — NOT the
      // single-shelf fit of ~0.7).
      expect(stage.scaleX()).toBeCloseTo(2.06, 1);
    });

    it('snaps back out to the all-shelves view when the focused shelf no longer dominates', async () => {
      renderCanvas({ view: 'shelf-1' });
      await waitForRendered();
      await new Promise((r) => setTimeout(r, 100)); // settle the mount fit
      const stage = lastOf('Stage');
      // Zoom out so the focused shelf is dust — well past the 0.20 out
      // threshold — then one settled tick.
      stage.scale({ x: 0.05, y: 0.05 });
      stage.position({ x: 0, y: 0 });
      wheel(stage, 1);
      // The release to the all view fades the sibling back from 25% to full
      // brightness (proves the view actually changed).
      await waitFor(() => expect(latestInstance('shelf-shelf-2').opacity()).toBeGreaterThan(0.9), {
        timeout: 2000,
      });
      // Manual camera preserved (the tick's clamp floor — NOT the aggregate
      // re-fit of ~0.316).
      expect(stage.scaleX()).toBeCloseTo(0.05, 2);
    });

    it('does NOT snap while no shelf approaches the calibrated 0.25 in-threshold', async () => {
      renderCanvas();
      await waitForRendered();
      await new Promise((r) => setTimeout(r, 100));
      const stage = lastOf('Stage');
      // A mild zoom-in from the aggregate fit — nothing dominates.
      wheel(stage, -1);
      await new Promise((r) => setTimeout(r, 500)); // past the settle window
      expect(latestInstance('container-label-c-1')).toBeNull(); // still aggregate
      expect(latestInstance('shelf-body-shelf-2')).not.toBeNull();
    });

    // --- Snap-in trigger calibration ---

    // World-space centre of a shelf (the mock Konva applies no transforms,
    // so the drawn group position + local body offset IS the world rect).
    function shelfWorldCentre(uuid) {
      const group = latestInstance(`shelf-${uuid}`);
      const body = latestInstance(`shelf-body-${uuid}`);
      if (!group || !body) throw new Error(`no drawn shelf ${uuid}`);
      return {
        x: group.x() + body.x() + body.width() / 2,
        y: group.y() + body.y() + body.height() / 2,
      };
    }

    // Centre the camera on a shelf at a given scale (the manual deep-zoom the
    // wheel handler then refines). NOTE: the Konva mock's position() setter
    // does not forward to the x()/y() accessors, so drive them directly —
    // real Konva forwards internally.
    function frameOnShelf(stage, uuid, scale) {
      const c = shelfWorldCentre(uuid);
      stage.scale({ x: scale, y: scale });
      stage.x(stage.width() / 2 - c.x * scale);
      stage.y(stage.height() / 2 - c.y * scale);
    }

    it('snaps when a shelf becomes the dominant screen REGION (calibrated in ≥ 0.25 — the user\'s 0.265–0.391 triggers)', async () => {
      renderCanvas();
      await waitForRendered();
      await new Promise((r) => setTimeout(r, 100));
      const stage = lastOf('Stage');
      // Shelf A (1000×300mm) centred at 0.8 → 800×240px in the 1000×600
      // stage = 0.32 area — inside the calibration trigger band (0.265–0.391);
      // the old 0.7 threshold demanded cropping the shelf to reach it.
      frameOnShelf(stage, 'shelf-1', 0.8);
      wheel(stage, -1); // one settled tick keeps the manual frame
      // The single-view-only container label is the zoom-in signal.
      await waitFor(() => expect(latestInstance('container-label-c-1')).not.toBeNull(), { timeout: 2000 });
      // The manual camera is preserved (NOT re-fit to the shelf).
      expect(stage.scaleX()).toBeCloseTo(0.8 * 1.03, 2);
    });

    it('does NOT snap to a side-SLIVER (a shelf filling full height but 10% width) — area sees through it', async () => {
      // A wide, short viewport (a more extreme aspect than the calibration's):
      // shelf A (the 1000×300 fixture shelf) pokes in from the right edge —
      // full height, 10% width: max-axis 1.0, AREA 0.10.
      setViewport(1000, 300, 1000, 300);
      renderCanvas();
      await waitForRendered();
      const stage = lastOf('Stage');
      const body = latestInstance('shelf-body-shelf-1');
      const group = latestInstance('shelf-shelf-1');
      const c = { x: group.x() + body.x() + body.width() / 2, y: group.y() + body.y() + body.height() / 2 };
      // A at 1.5 = 1500×450px; left edge at x=900 (100px visible), top at
      // y=-150 (spans the full 300px height, cropped) → area 0.10 < 0.25.
      // (Mock nuance: position() doesn't forward to x()/y() — drive them.
      // Real Konva forwards internally, so the component is unaffected.)
      stage.scale({ x: 1.5, y: 1.5 });
      stage.x(900 - (c.x - body.width() / 2) * 1.5);
      stage.y(-150 - (c.y - body.height() / 2) * 1.5);
      wheel(stage, -1);
      await new Promise((r) => setTimeout(r, 500)); // past the settle window
      expect(latestInstance('container-label-c-1')).toBeNull(); // still aggregate
      expect(latestInstance('shelf-body-shelf-1')).not.toBeNull();
    });

    // --- ZOOM-OUT probes (C 0.399 / B 0.269 / A 0.192, all fully visible)
    // pinned the out-threshold to 0.20 ---
    // (Shelf A centred in the default 1000×600 stage covers s²×0.5 of the
    // viewport while fully visible, up to s = 1.0.)

    it('releases the focused view at the calibrated out-threshold (the user\'s A resting point, 0.192 < 0.20)', async () => {
      renderCanvas({ view: 'shelf-1' });
      await waitForRendered();
      await new Promise((r) => setTimeout(r, 100));
      const stage = lastOf('Stage');
      // Shelf A centred at area 0.19 (s = √0.38, fully visible); the
      // zoom-OUT tick lands it at 0.19/1.03² ≈ 0.179 < 0.20 — the
      // A rest, still fully visible.
      frameOnShelf(stage, 'shelf-1', Math.sqrt(0.19 / 0.5));
      wheel(stage, 1);
      // Release: the sibling fades back to full brightness (the view is all).
      await waitFor(() => expect(latestInstance('shelf-shelf-2').opacity()).toBeGreaterThan(0.9), {
        timeout: 2000,
      });
      // The manual camera is preserved (the release does NOT re-fit).
      expect(stage.scaleX()).toBeCloseTo(Math.sqrt(0.19 / 0.5) / 1.03, 2);
    });

    it('keeps the focused view in the dead-band (the user\'s B resting point, 0.269 > 0.20)', async () => {
      renderCanvas({ view: 'shelf-1' });
      await waitForRendered();
      await new Promise((r) => setTimeout(r, 100));
      const stage = lastOf('Stage');
      // Shelf A centred at area 0.269 (s = √0.538, fully visible); the tick
      // lands it at ≈ 0.253 — above the 0.20 release and below the 0.25
      // engage: the hysteresis band the calibration data requires.
      frameOnShelf(stage, 'shelf-1', Math.sqrt(0.269 / 0.5));
      wheel(stage, 1);
      await new Promise((r) => setTimeout(r, 500)); // past the settle window
      expect(latestInstance('shelf-shelf-2').opacity()).toBeCloseTo(0.25, 2); // still on A (sibling stays dimmed)
      expect(latestInstance('container-label-c-1')).not.toBeNull();
      expect(stage.scaleX()).toBeCloseTo(Math.sqrt(0.269 / 0.5) / 1.03, 2);
    });

    it('never releases a CROPPED focused shelf (visibility guard: release capped at the just-fits coverage)', async () => {
      // A tall portrait viewport (600×1000): the wide fixture shelf A
      // (aspect 3.33 vs the window's 0.6) is fully visible only at ≤ 0.18
      // area — BELOW the 0.20 release threshold. The guard (the min of the
      // two) must HOLD the focused view while the shelf is still cropped.
      setViewport(600, 1000, 600, 1000);
      renderCanvas({ view: 'shelf-1' });
      await waitForRendered();
      await new Promise((r) => setTimeout(r, 100));
      const stage = lastOf('Stage');
      // Frame at area 0.21 (s = √0.42 — just past A's 0.6 just-fits scale,
      // i.e. CROPPED); the tick lands it at ≈ 0.189: below the plain 0.20
      // threshold (which would wrongly release) but above the 0.18 cap.
      frameOnShelf(stage, 'shelf-1', Math.sqrt(0.21 / 0.5));
      wheel(stage, 1);
      await new Promise((r) => setTimeout(r, 500)); // past the settle window
      expect(latestInstance('shelf-shelf-2').opacity()).toBeCloseTo(0.25, 2); // still on A (sibling stays dimmed)
      expect(stage.scaleX()).toBeCloseTo(Math.sqrt(0.21 / 0.5) / 1.03, 2);
    });

    // --- Wheel-zoom sensitivity (proportional per-event zoom) ---

    it('zooms a FRACTION of a step for a small wheel delta (the sensitivity fix)', async () => {
      renderCanvas();
      await waitForRendered();
      await new Promise((r) => setTimeout(r, 100));
      const stage = lastOf('Stage');
      const before = stage.scaleX();
      // A 10-pixel event (one fragment of a macOS notch burst) → 1.03^0.55
      // ≈ 1.7% — finer than the old fixed 3% step, livelier than pure
      // proportionality (the "halfway" compromise).
      stage.emit('wheel', {
        cancelBubble: false,
        target: stage,
        evt: { type: 'wheel', deltaY: 10, deltaMode: 0, preventDefault() {} },
      });
      await new Promise((r) => setTimeout(r, 50));
      expect(stage.scaleX()).toBeCloseTo(before / Math.pow(1.03, 0.55), 4);
    });

    it('clamps a huge single wheel event to one full step (a fast flick can\'t jump the camera)', async () => {
      renderCanvas();
      await waitForRendered();
      await new Promise((r) => setTimeout(r, 100));
      const stage = lastOf('Stage');
      const before = stage.scaleX();
      stage.emit('wheel', {
        cancelBubble: false,
        target: stage,
        evt: { type: 'wheel', deltaY: 5000, deltaMode: 0, preventDefault() {} },
      });
      await new Promise((r) => setTimeout(r, 50));
      expect(stage.scaleX()).toBeCloseTo(before / 1.03, 4);
    });

    // --- The focus dim ---
    // Non-focused shelves fade to 25% opacity on the snap-in, and back to
    // full on the snap-out. The temporary calibration probe that pinned the
    // snap thresholds was retired along with the calibration.

    it('draws the sibling shelf at 25% opacity in a single-shelf view (mount sync, no fade)', async () => {
      renderCanvas({ view: 'shelf-1' });
      await waitForRendered();
      expect(latestInstance('shelf-shelf-1').opacity()).toBeCloseTo(1, 2); // focused: full
      expect(latestInstance('shelf-shelf-2').opacity()).toBeCloseTo(0.25, 2); // sibling: dimmed
      expect(latestInstance('shelf-body-shelf-2').opacity()).toBe(1); // the body itself stays 1
    });

    it('draws every shelf at full brightness in the all-shelves view', async () => {
      renderCanvas();
      await waitForRendered();
      expect(latestInstance('shelf-shelf-1').opacity()).toBeCloseTo(1, 2);
      expect(latestInstance('shelf-shelf-2').opacity()).toBeCloseTo(1, 2);
    });

    it('fades the sibling to 25% on the snap-in and back to full on the snap-out', async () => {
      renderCanvas();
      await waitForRendered();
      await new Promise((r) => setTimeout(r, 100)); // settle the mount fit
      const stage = lastOf('Stage');
      // Snap in: shelf A centred at area 0.32 (the 0.265-0.391 band).
      frameOnShelf(stage, 'shelf-1', 0.8);
      wheel(stage, -1);
      await waitFor(() => expect(latestInstance('container-label-c-1')).not.toBeNull(), { timeout: 2000 });
      // The 250 ms fade is well inside the 400 ms window.
      await new Promise((r) => setTimeout(r, 400));
      expect(latestInstance('shelf-shelf-2').opacity()).toBeCloseTo(0.25, 2);
      // Snap out: reframe to area 0.19; one tick lands 0.179 < 0.20 = release.
      frameOnShelf(stage, 'shelf-1', Math.sqrt(0.19 / 0.5));
      wheel(stage, 1);
      await waitFor(() => expect(latestInstance('shelf-shelf-2').opacity()).toBeGreaterThan(0.9), {
        timeout: 2000,
      });
    });

    it('keeps a shelf carrying an active held glow full-bright while its siblings dim', async () => {
      const c2 = { ...CONTAINER, container_uuid: 'c-2', belongs_to_shelf: 'shelf-2', display_label: 'B-1' };
      renderCanvas({ view: 'shelf-1', containers: [CONTAINER, c2] });
      await waitForRendered();
      expect(latestInstance('shelf-shelf-2').opacity()).toBeCloseTo(0.25, 2);
      // A "held" (highlight-available) glow on the sibling's container exempts
      // that shelf from the dim, so the LED indicator is never dimmed away.
      window.dispatchEvent(
        new CustomEvent('led-highlight-active', {
          detail: { container_uuid: 'c-2', kind: 'held', color_hex: '#4caf50' },
        })
      );
      await waitFor(() => expect(latestInstance('shelf-shelf-2').opacity()).toBeCloseTo(1, 2), {
        timeout: 2000,
      });
      // The focused shelf is of course untouched.
      expect(latestInstance('shelf-shelf-1').opacity()).toBeCloseTo(1, 2);
    });

    it('a click on a DIMMED sibling zooms out to the all view (click-away)', async () => {
      renderCanvas({ view: 'shelf-1' });
      await waitForRendered();
      latestInstance('shelf-body-shelf-2').emit('click');
      // The single-view-only container label is gone: we are back in all.
      await waitFor(() => expect(latestInstance('container-label-c-1')).toBeNull(), { timeout: 2000 });
      // ...and the sibling faded back to full brightness with the release.
      await new Promise((r) => setTimeout(r, 400));
      expect(latestInstance('shelf-shelf-2').opacity()).toBeCloseTo(1, 2);
    });
  });

  describe('Locate highlight re-seed (locate-state)', () => {
    it('re-lights the container slot + LED summary on mount when a locate is in flight', async () => {
      // A locate begun while this canvas was unmounted (e.g. the Books page's
      // Locate button, then navigating here): the registry still holds it.
      getWLEDLocateState.mockResolvedValue({
        success: true,
        data: [
          {
            container_uuid: 'c-1',
            color_hex: '#FFD500',
            started_at: new Date().toISOString(),
            expires_at: new Date(Date.now() + 30000).toISOString(),
          },
        ],
      });
      renderCanvas();
      await waitForRendered();

      await waitFor(
        () => {
          // Token-fallback locate colour (#FFD500)
          expect(latestInstance('slot-c-1').stroke()).toBe('#FFD500');
          expect(latestInstance('led-m-1').fill()).toBe('#FFD500');
        },
        { timeout: 2000 }
      );
    });

    it('ignores a locate-state seed targeted at a different container', async () => {
      getWLEDLocateState.mockResolvedValue({
        success: true,
        data: [
          {
            container_uuid: 'some-other-container',
            color_hex: '#FFD500',
            started_at: new Date().toISOString(),
            expires_at: new Date(Date.now() + 30000).toISOString(),
          },
        ],
      });
      renderCanvas();
      await waitForRendered();
      await new Promise((r) => setTimeout(r, 50)); // let the seed fetch land
      expect(latestInstance('slot-c-1').stroke()).not.toBe('#FFD500');
    });
  });
});

describe('Duplicate shelf (item 44) — toolbar button', () => {
  beforeEach(() => {
    testState.instances.length = 0;
    setViewport(1024, 768, 1000, 600);
    localStorage.clear();
    vi.mocked(duplicateShelf).mockReset();
  });

  const findBtn = (container, label) =>
    [...container.querySelectorAll('button')].find((b) => b.textContent.includes(label));

  it('is disabled with no selection, enables with exactly one selected shelf, and reports the copy to the parent', async () => {
    const onDuplicated = vi.fn();
    const { container } = renderCanvas({ onDuplicated });
    await waitForRendered();

    const btn = findBtn(container, 'Duplicate');
    expect(btn).not.toBeNull();
    expect(btn.disabled).toBe(true); // no shelf selected

    // A plain click selects shelf-1 (a single selection).
    latestInstance('shelf-body-shelf-1').emit('click');
    await waitFor(() => expect(btn.disabled).toBe(false));

    vi.mocked(duplicateShelf).mockResolvedValueOnce({
      success: true,
      status: 201,
      data: { shelf: { shelf_uuid: 'shelf-c', letter: 'C' }, containers: [] },
    });
    btn.click();
    await waitFor(() => expect(duplicateShelf).toHaveBeenCalledWith('shelf-1'));
    await waitFor(() => expect(onDuplicated).toHaveBeenCalledWith('shelf-c'));
  });

  it('stays disabled with a multi-selection, and a failed duplicate never reports to the parent', async () => {
    const onDuplicated = vi.fn();
    const { container } = renderCanvas({ onDuplicated });
    await waitForRendered();

    const btn = findBtn(container, 'Duplicate');
    // Select both shelves (plain click, then shift+click = multi-select).
    latestInstance('shelf-body-shelf-1').emit('click');
    await waitFor(() => expect(btn.disabled).toBe(false));
    latestInstance('shelf-body-shelf-2').emit('click', { evt: { shiftKey: true } });
    await waitFor(() => expect(btn.disabled).toBe(true));

    // Toggle shelf-2 back out (a plain click on an already-selected shelf is
    // deliberately a no-op — the dblclick pair owns that gesture) → one left.
    latestInstance('shelf-body-shelf-2').emit('click', { evt: { shiftKey: true } });
    await waitFor(() => expect(btn.disabled).toBe(false));
    const errSpy = vi.spyOn(console, 'error').mockImplementation(() => {});
    vi.mocked(duplicateShelf).mockResolvedValueOnce({ success: false, error: 'boom', status: 500 });
    btn.click();
    await waitFor(() => expect(errSpy).toHaveBeenCalled());
    expect(onDuplicated).not.toHaveBeenCalled();
    errSpy.mockRestore();
  });
});
