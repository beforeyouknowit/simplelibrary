import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, fireEvent, waitFor } from '@testing-library/svelte/svelte5';

// jsdom does not implement ResizeObserver, which ContainerCanvas uses for canvas resize
if (!globalThis.ResizeObserver) {
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
}

// --- Shared Konva mock state (hoisted so the vi.mock factory can reference it) ---
const testState = vi.hoisted(() => {
  const instances = [];
  let activeLayer = null;

  // Get/set accessor mimicking Konva node accessors (node.x(), node.x(5))
  function makeAccessor(initial) {
    let v = initial;
    return function accessor(nv) {
      if (arguments.length > 0) v = nv;
      return v;
    };
  }

  function makeNode(config = {}) {
    const handlers = {};
    const node = {
      ...config,
      destroyed: false,
      children: [],
      add(child) {
        this.children.push(child);
        child.__parent = this;
        return this;
      },
      // Mimics Konva's z-order lift: move to the end of the parent's
      // children (paints on top). No-op when the node has no parent.
      moveToTop() {
        const kids = node.__parent && node.__parent.children;
        if (kids && kids.includes(node)) {
          kids.splice(kids.indexOf(node), 1);
          kids.push(node);
        }
        return this;
      },
      on(events, fn) {
        for (const ev of String(events).split(' ')) (handlers[ev] ||= []).push(fn);
        return this;
      },
      off() { return this; },
      emit(evt, payload) {
        (handlers[evt] || []).slice().forEach((fn) => fn(payload || { cancelBubble: false }));
      },
      destroy() { node.destroyed = true; },
      x: makeAccessor(config.x ?? 0),
      y: makeAccessor(config.y ?? 0),
      width: makeAccessor(config.width ?? 0),
      height: makeAccessor(config.height ?? 0),
      rotation: makeAccessor(config.rotation ?? 0),
      scaleX: makeAccessor(config.scaleX ?? 1),
      scaleY: makeAccessor(config.scaleY ?? 1),
      opacity: makeAccessor(config.opacity ?? 1),
      // Real Konva: scale accepts {x, y} or a number (both axes).
      scale(v) {
        if (v && typeof v === 'object') {
          if (v.x != null) this.scaleX(v.x);
          if (v.y != null) this.scaleY(v.y);
        } else if (v != null) {
          this.scaleX(v);
          this.scaleY(v);
        }
        return this;
      },
      // Rendered (scaled) box in parent space; the frame/strip are direct
      // layer children, so parent space == local space here. A 90°/270°
      // rotation swaps the axes, exactly like Konva's getClientRect.
      getClientRect() {
        const sx = Math.abs(this.scaleX());
        const sy = Math.abs(this.scaleY());
        const w = this.width() * sx;
        const h = this.height() * sy;
        const rot = ((this.rotation() % 360) + 360) % 360;
        const swapped = rot === 90 || rot === 270;
        return { x: this.x(), y: this.y(), width: swapped ? h : w, height: swapped ? w : h };
      },
      visible: vi.fn().mockReturnValue(true),
      getAbsolutePosition: () => ({ x: 100, y: 100 }),
      nodes: () => [],
      getLayer: () => null,
      findOne: () => null,
      size: () => {},
      batchDraw: () => {},
    };
    node.__handlers = () => handlers;
    instances.push(node);
    return node;
  }

  return { instances, makeNode, get activeLayer() { return activeLayer; }, setActiveLayer(l) { activeLayer = l; } };
});

// Mock the API module — ContainerCanvas imports locateContainer, getSettings
// + getWLEDLocateState (the locate re-seed fetch)
vi.mock('../lib/api.js', () => ({
  locateContainer: vi.fn(),
  getSettings: vi.fn(),
  getWLEDLocateState: vi.fn(),
}));

import { locateContainer, getSettings, getWLEDLocateState } from '../lib/api.js';

// Mock Konva — records every created node instance so tests can inspect / drive them
vi.mock('konva', () => {
  const { makeNode } = testState;
  return {
    default: {
      Stage: vi.fn((config) => makeNode(config)),
      Layer: vi.fn(() => {
        const layer = makeNode({ name: 'layer' });
        testState.setActiveLayer(layer);
        // Support the "name='...'" selector syntax used by ContainerCanvas,
        // searching recursively (strips are wrapped in Konva.Groups)
        const findDescendant = (children, name) => {
          for (const c of children) {
            if (c.destroyed) continue;
            if (c.name === name) return c;
            const found = findDescendant(c.children || [], name);
            if (found) return found;
          }
          return null;
        };
        layer.findOne = vi.fn((selector) => {
          // The ".name" selector form (valid in real Konva) plus the legacy
          // "name='...'" form both resolve to an exact node name.
          const s = String(selector);
          const m = s.match(/^\.[A-Za-z0-9_-]+$/) ? [null, s.slice(1)] : s.match(/name='([^']+)'/);
          return m ? findDescendant(layer.children, m[1]) : null;
        });
        return layer;
      }),
      Rect: vi.fn((config) => makeNode(config)),
      Text: vi.fn((config) => makeNode(config)),
      Circle: vi.fn((config) => makeNode(config)),
      Line: vi.fn((config) => makeNode(config)),
      Group: vi.fn((config) => makeNode(config)),
      Transformer: vi.fn((config) => {
        const t = makeNode(config);
        t.nodes = vi.fn(() => []);
        t.visible = vi.fn();
        t.getLayer = vi.fn(() => testState.activeLayer);
        return t;
      }),
    },
  };
});

import Konva from 'konva';
import ContainerCanvas from './ContainerCanvas.svelte';
import { activeColourScheme, canvasTextFill, canvasTextHalo } from '../lib/spine-colour.js';
import { theme } from '../lib/stores.js';

// Helpers ------------------------------------------------------------------
// With a 600x300 canvas and a 300x200mm container the fit-scale is
// min(540/300, 240/200) * 0.78 (CANVAS_ZOOM). Geometry assertions below
// derive the scale from the drawn container rect rather than hard-coding it.
function renderEditor(overrides = {}) {
  const onMappingChange = vi.fn();
  const onMappingSave = vi.fn();
  const onEditRequest = vi.fn();
  const onBookClick = vi.fn();

  const result = render(ContainerCanvas, {
    container: {
      container_uuid: 'container-uuid-123',
      display_label: 'A-1',
      width: 300,
      height: 200,
      depth: 150,
    },
    books: [],
    onBookClick,
    mappings: [
      {
        mapping_uuid: 'map-1',
        controller_uuid: 'ctrl-1',
        pixel_start: 0,
        pixel_end: 9,
        pixel_pitch_mm: 10,
        strip_width_mm: 12,
        mount_offset_x: 10,
        mount_offset_y: 10,
        position: 'custom',
        layout: 'horizontal',
      },
    ],
    onMappingChange,
    onMappingSave,
    onEditRequest,
    onBookClick, // eslint-disable-line no-dupe-keys
    ...overrides,
  });

  return { ...result, onMappingChange, onMappingSave, onEditRequest, onBookClick };
}

// Books for stack-layout assertions. book-2 was added first (earlier
// updated_at) so it sits left of book-1; book-1 is taller than the
// 200mm container (250mm) and must be clamped to it.
const stackBooks = [
  {
    book_uuid: 'book-1',
    title: 'Alpha',
    spine_depth: 30,
    spine_length: 250,
    is_checked_in: true,
    is_missing: false,
    updated_at: '2024-01-02T00:00:00Z',
  },
  {
    book_uuid: 'book-2',
    title: 'Beta',
    spine_depth: 20,
    spine_length: 180,
    is_checked_in: true,
    is_missing: false,
    updated_at: '2024-01-01T00:00:00Z',
  },
];

// Find the most recently created Konva instance with the given name
function latestInstance(name) {
  const found = testState.instances.filter((i) => i.name === name);
  return found.length ? found[found.length - 1] : null;
}

describe('ContainerCanvas', () => {
  beforeEach(() => {
    testState.instances.length = 0;

    // Give the canvas element real dimensions so the component's scaling math works
    Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
      configurable: true,
      get: () => 600,
    });
    Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
      configurable: true,
      get: () => 300,
    });

    locateContainer.mockResolvedValue({ success: true });
    // The editor fetches the persisted WLED settings on mount (status colours)
    getSettings.mockResolvedValue({ success: true, data: {} });
    // The locate-state re-seed fetch resolves empty by default (no animation
    // in flight); individual tests override with an entry.
    getWLEDLocateState.mockResolvedValue({ success: true, data: [] });
  });

  describe('Canvas setup', () => {
    it('renders the editor root and canvas mount point', () => {
      const { container } = renderEditor();
      expect(container.querySelector('.container-canvas')).toBeInTheDocument();
      expect(container.querySelector('.editor-canvas')).toBeInTheDocument();
    });

    it('creates a Konva Stage attached to the canvas element', () => {
      const { container } = renderEditor();
      const canvasEl = container.querySelector('.editor-canvas');
      expect(Konva.Stage).toHaveBeenCalledTimes(1);
      expect(Konva.Stage).toHaveBeenCalledWith(
        expect.objectContaining({ container: canvasEl, width: 600, height: 300 })
      );
    });

    it('draws the container rectangle and one strip rectangle per mapping', () => {
      renderEditor();
      expect(latestInstance('container-rect')).not.toBeNull();
      expect(latestInstance('strip-rect-map-1')).not.toBeNull();

      // Container label text node
      const labels = testState.instances.filter((i) => i.name === 'container-label');
      expect(labels.some((l) => l.text === 'A-1')).toBe(true);
    });

    it('places the container label above the rectangle, horizontally centred', () => {
      renderEditor();
      const label = latestInstance('container-label');
      const rect = latestInstance('container-rect');
      expect(label).not.toBeNull();
      expect(label.align).toBe('center');
      expect(label.x()).toBe(rect.x());
      expect(label.y()).toBeLessThan(rect.y());
    });

    it('includes the description in the label with a ": " separator when present', () => {
      renderEditor({
        container: {
          container_uuid: 'container-uuid-456',
          display_label: 'A-2',
          description: 'Comic books',
          width: 300,
          height: 200,
          depth: 150,
        },
      });
      const labels = testState.instances.filter((i) => i.name === 'container-label');
      expect(labels.some((l) => l.text === 'A-2: Comic books')).toBe(true);
    });

    it('never renders the in-canvas prototype action buttons', () => {
      renderEditor();
      expect(latestInstance('edit-btn-bg')).toBeNull();
      expect(latestInstance('locate-btn-bg')).toBeNull();
      // Container and strips are still drawn
      expect(latestInstance('container-rect')).not.toBeNull();
      expect(latestInstance('strip-rect-map-1')).not.toBeNull();
    });

    it('shifts the whole drawing down below a reserved top band (topInset)', () => {
      // A host with a top-left summary overlay over the canvas (the container
      // details modal for a WIDE container) reserves a band at the top: the
      // rect fits in, and centres within, the space BELOW the band. The host
      // grows the canvas height by the same amount in practice; here the
      // stage stays 600×300 to exercise the shift + the shrunken fit.
      renderEditor({ topInset: 60 });
      const ghost = latestInstance('container-ghost');
      expect(ghost).not.toBeNull();
      // 600×300 stage, 300×200 mm, band 60 + pad 30 top / 30 bottom:
      // scale = min(540/300, (300-90-30)/200) * 0.78 = min(1.8, 0.9) * 0.78
      const scale = 0.9 * 0.78;
      const ghostW = 300 * scale;
      const ghostH = 200 * scale;
      expect(ghost.width()).toBeCloseTo(ghostW, 1);
      expect(ghost.height()).toBeCloseTo(ghostH, 1);
      // Centred horizontally; centred within the space below the band.
      expect(ghost.x()).toBeCloseTo((600 - ghostW) / 2, 1);
      expect(ghost.y()).toBeCloseTo(90 + (180 - ghostH) / 2, 1);
      // Strictly below the no-band centred position for the same scale:
      // the un-banded centre would be (300 - ghostH) / 2.
      expect(ghost.y()).toBeGreaterThan((300 - ghostH) / 2);
    });
  });

  describe('Strip selection & edit modal request (onEditRequest)', () => {
    // The component's single Konva.Transformer — identified by its
    // boundBoxFunc config (no other node type has one).
    function transformerInstance() {
      return [...testState.instances].reverse().find((i) => typeof i.boundBoxFunc === 'function');
    }

    function stageInstance() {
      return [...testState.instances].reverse().find((i) => i.container);
    }

    it('selects the strip (attaches the transformer) on a first click, without onEditRequest', () => {
      const { onEditRequest } = renderEditor();
      const t = transformerInstance();

      const preClickStrip = latestInstance('strip-rect-map-1');
      preClickStrip.emit('click');

      // renderAll rebuilds the nodes; the transformer re-attaches to the new rect
      const strip = latestInstance('strip-rect-map-1');
      expect(strip).not.toBe(preClickStrip);
      expect(t.nodes).toHaveBeenLastCalledWith([strip]);
      expect(t.visible).toHaveBeenLastCalledWith(true);
      expect(onEditRequest).not.toHaveBeenCalled();
    });

    it('calls onEditRequest when an already-selected strip is re-clicked', () => {
      const { onEditRequest } = renderEditor();

      // First click selects the strip; the handler is re-created on rebuild.
      latestInstance('strip-rect-map-1').emit('click');
      const strip = latestInstance('strip-rect-map-1');
      strip.emit('click');

      expect(onEditRequest).toHaveBeenCalledTimes(1);
      expect(onEditRequest).toHaveBeenCalledWith(
        expect.objectContaining({ mapping_uuid: 'map-1' })
      );
    });

    it('keeps the transformer attached on a re-click when onEditRequest is not provided', () => {
      // The wizard preview (and any surface without a modal host) provides no
      // onEditRequest: re-clicking a selected strip is a no-op.
      renderEditor({ onEditRequest: null });
      const t = transformerInstance();

      latestInstance('strip-rect-map-1').emit('click');
      const strip = latestInstance('strip-rect-map-1');
      strip.emit('click');

      expect(t.nodes).toHaveBeenLastCalledWith([strip]);
      expect(t.visible).toHaveBeenLastCalledWith(true);
    });

    it('deselects the strip (hides the transformer) when clicking empty canvas space', () => {
      renderEditor();
      const t = transformerInstance();
      const stageNode = stageInstance();

      latestInstance('strip-rect-map-1').emit('click'); // select the strip
      stageNode.emit('click', { target: stageNode }); // click away

      expect(t.nodes).toHaveBeenLastCalledWith([]);
      expect(t.visible).toHaveBeenLastCalledWith(false);
    });

    it('lifts the transformer above the re-drawn container after a strip selection (z-order)', () => {
      renderEditor();
      const t = transformerInstance();
      const layer = testState.activeLayer;

      latestInstance('strip-rect-map-1').emit('click'); // select the strip

      // renderAll re-draws the ghost / frame / strips after the transformer
      // was added, so the re-attach must lift it back on top — otherwise its
      // border washes out beneath the 50% ghost and reads as a full-rect
      // highlight behind the selected strip.
      expect(t.visible).toHaveBeenLastCalledWith(true);
      expect(t.nodes).toHaveBeenLastCalledWith([latestInstance('strip-rect-map-1')]);
      const ghost = latestInstance('container-ghost');
      const rect = latestInstance('container-rect');
      const group = [...testState.instances].reverse().find((i) => i.name === 'strip-group-map-1');
      expect(layer.children.indexOf(t)).toBeGreaterThan(layer.children.indexOf(ghost));
      expect(layer.children.indexOf(t)).toBeGreaterThan(layer.children.indexOf(rect));
      expect(layer.children.indexOf(t)).toBeGreaterThan(layer.children.indexOf(group));
    });
  });

  describe('Selection glow', () => {
    it('draws a blurred white glow behind the strip body when selected', () => {
      renderEditor();

      // Unselected: no glow node at all
      expect(latestInstance('strip-glow-map-1')).toBeNull();

      latestInstance('strip-rect-map-1').emit('click'); // select

      const glow = latestInstance('strip-glow-map-1');
      expect(glow).not.toBeNull();
      expect(glow.shadowBlur).toBe(10);
      expect(glow.shadowColor).toBe('#ffffff');
      expect(glow.listening).toBe(false);

      // The glow is a copy of the strip body's geometry…
      const strip = latestInstance('strip-rect-map-1');
      expect(glow.x()).toBeCloseTo(strip.x());
      expect(glow.y()).toBeCloseTo(strip.y());
      expect(glow.width()).toBeCloseTo(strip.width());
      expect(glow.height()).toBeCloseTo(strip.height());

      // …and sits behind the body (first child of the strip group)
      const group = [...testState.instances].reverse().find((i) => i.name === 'strip-group-map-1');
      expect(group.children[0]).toBe(glow);
    });

    it('draws no glow for an unselected strip on a fresh render', () => {
      renderEditor();
      expect(latestInstance('strip-glow-map-1')).toBeNull();
    });

    it('drops the glow when the selection is cleared', () => {
      renderEditor();

      latestInstance('strip-rect-map-1').emit('click'); // select
      const glow = latestInstance('strip-glow-map-1');
      expect(glow).not.toBeNull();

      // Click away → deselect → renderAll rebuilds the strip (group + body)
      const stageNode = [...testState.instances].reverse().find((i) => i.container);
      stageNode.emit('click', { target: stageNode });

      // The rebuilt strip group must contain no glow node, and no new glow
      // instance may have been created (the original one is the only one).
      const group = [...testState.instances].reverse().find((i) => i.name === 'strip-group-map-1');
      expect(group.children.some((c) => String(c.name || '').startsWith('strip-glow-'))).toBe(false);
      expect(latestInstance('strip-glow-map-1')).toBe(glow);
    });
  });

  describe('Placement commits persist via onMappingSave', () => {
    function transformerInstance() {
      return [...testState.instances].reverse().find((i) => typeof i.boundBoxFunc === 'function');
    }

    it('persists a drag commit: onMappingSave receives the same payload as onMappingChange', () => {
      const { onMappingChange, onMappingSave } = renderEditor();

      const strip = latestInstance('strip-rect-map-1');
      const ghost = latestInstance('container-ghost');
      // Body inside the container, 4px from the top edge (in the 20% dock
      // band) — the body-proximity trigger selects the top edge
      strip.x(ghost.x() + 80 - strip.width() / 2);
      strip.y(ghost.y() + 4);
      strip.emit('dragend');

      const payload = expect.objectContaining({
        mapping_uuid: 'map-1',
        position: 'top',
        mount_offset_x: 0,
        mount_offset_y: 0,
      });
      expect(onMappingChange).toHaveBeenCalledWith(payload);
      expect(onMappingSave).toHaveBeenCalledTimes(1);
      expect(onMappingSave).toHaveBeenCalledWith(payload);
    });

    it('persists a transform (resize) commit via onMappingSave', () => {
      const { onMappingChange, onMappingSave } = renderEditor();
      const t = transformerInstance();

      // Select the strip, then drive a resize through the transformer.
      latestInstance('strip-rect-map-1').emit('click');
      const strip = latestInstance('strip-rect-map-1');
      t.nodes = vi.fn(() => [strip]);
      t.emit('transformstart');
      strip.width(200); // a longer strip
      t.emit('transformend');

      // 200px at the test scale (~0.936 px/mm) with a 10mm pitch is 21 pixels
      const payload = expect.objectContaining({
        mapping_uuid: 'map-1',
        pixel_start: 0,
        pixel_end: 20,
      });
      expect(onMappingSave).toHaveBeenCalledTimes(1);
      expect(onMappingSave).toHaveBeenCalledWith(payload);
      expect(onMappingChange).toHaveBeenCalledWith(payload);
    });

    it('does not throw on a drag commit when no onMappingSave is provided (wizard preview)', () => {
      renderEditor({ onMappingSave: null });

      const strip = latestInstance('strip-rect-map-1');
      strip.x(132);
      strip.y(32);
      expect(() => strip.emit('dragend')).not.toThrow();
    });

    it('bakes the transformer scale into a strip resize before recomputing the pixel count', () => {
      const { onMappingChange, onMappingSave } = renderEditor();
      const t = transformerInstance();

      latestInstance('strip-rect-map-1').emit('click');
      const strip = latestInstance('strip-rect-map-1');
      const ghost = latestInstance('container-ghost');
      const pxPerMm = ghost.width() / 300; // container is 300mm wide in the fixture
      t.nodes = vi.fn(() => [strip]);
      t.emit('transformstart');
      // Konva applies the resize as scale; the width attribute stays 93.6px.
      strip.scaleX(1.5);
      t.emit('transformend');

      // The count must come from the RENDERED length (140.4px = 150mm),
      // not the stale width attribute (93.6px = 100mm): 150mm at a 10mm
      // pitch is 15 pixels → pixel_end 14.
      const saved = onMappingSave.mock.calls[0][0];
      expect(saved.pixel_start).toBe(0);
      expect(saved.pixel_end).toBe(14);
      expect(pxPerMm).toBeGreaterThan(0); // keep the derivation visible/used
      // The node is normalized, so a stale scale cannot linger into the next render.
      expect(strip.scaleX()).toBe(1);
      expect(onMappingChange).toHaveBeenCalledWith(saved);
    });

    it('normalizes a rotated transformer drag via the rendered (swapped) box', () => {
      const { onMappingSave } = renderEditor();
      const t = transformerInstance();

      latestInstance('strip-rect-map-1').emit('click');
      const strip = latestInstance('strip-rect-map-1');
      t.nodes = vi.fn(() => [strip]);
      t.emit('transformstart');
      strip.rotation(90);
      strip.scaleX(1.2);
      t.emit('transformend');

      // Rotation preserves the pixel count; the stale scale must be baked away.
      const saved = onMappingSave.mock.calls[0][0];
      expect(saved.pixel_start).toBe(0);
      expect(saved.pixel_end).toBe(9);
      expect(String(saved.layout)).toMatch(/^vertical/);
      expect(strip.scaleX()).toBe(1);
      expect(strip.scaleY()).toBe(1);
    });
  });

  describe('Container frame transform commits', () => {
    function transformerInstance() {
      return [...testState.instances].reverse().find((i) => typeof i.boundBoxFunc === 'function');
    }

    it('lifts the transformer above the re-drawn container after a frame selection (z-order)', () => {
      const onContainerChange = vi.fn();
      renderEditor({ onContainerChange });
      const t = transformerInstance();
      const layer = testState.activeLayer;

      latestInstance('container-rect').emit('click'); // select the frame

      expect(t.visible).toHaveBeenLastCalledWith(true);
      const ghost = latestInstance('container-ghost');
      const rect = latestInstance('container-rect');
      const group = [...testState.instances].reverse().find((i) => i.name === 'strip-group-map-1');
      expect(layer.children.indexOf(t)).toBeGreaterThan(layer.children.indexOf(ghost));
      expect(layer.children.indexOf(t)).toBeGreaterThan(layer.children.indexOf(rect));
      expect(layer.children.indexOf(t)).toBeGreaterThan(layer.children.indexOf(group));
    });

    it('bakes the transformer scale into the committed frame geometry (no snap-back)', () => {
      const onContainerChange = vi.fn();
      renderEditor({ onContainerChange });

      const t = transformerInstance();
      latestInstance('container-rect').emit('click'); // select the frame
      const frame = latestInstance('container-rect');
      const ghost = latestInstance('container-ghost');
      const pxPerMm = ghost.width() / 300; // fixture container is 300mm wide
      t.nodes = vi.fn(() => [frame]);
      t.emit('transformstart');
      // Konva's transformer resizes via scaleX; the width attribute is untouched.
      frame.scaleX(0.85);
      t.emit('transformend');

      // The scale is baked into the width attribute and cleared.
      expect(frame.scaleX()).toBe(1);
      expect(frame.width()).toBeCloseTo(ghost.width() * 0.85, 1);

      // The commit reflects the rendered (scaled) size — 85% of 300mm —
      // not the stale pre-resize attributes.
      expect(onContainerChange).toHaveBeenCalledTimes(1);
      const call = onContainerChange.mock.calls[0][0];
      expect(call.adjustedWidthMM).toBe(Math.round((ghost.width() * 0.85) / pxPerMm)); // 255
      expect(call.adjustedHeightMM).toBe(200);
      expect(call.adjustedXMM).toBe(0);
      expect(call.adjustedYMM).toBe(0);

      // The re-rendered frame is drawn at the committed (smaller) size.
      const redrawn = latestInstance('container-rect');
      expect(redrawn).not.toBe(frame);
      expect(redrawn.width()).toBeCloseTo(ghost.width() * 0.85, 1);
    });

    it('commits a move + resize gesture (bakes the scale, honours the in-ghost clamp)', () => {
      const onContainerChange = vi.fn();
      renderEditor({ onContainerChange });

      const t = transformerInstance();
      latestInstance('container-rect').emit('click');
      const frame = latestInstance('container-rect');
      const ghost = latestInstance('container-ghost');
      const pxPerMm = ghost.width() / 300;
      t.nodes = vi.fn(() => [frame]);
      t.emit('transformstart');
      // A corner gesture: move 30px right AND shrink to 85% (a full-size frame
      // cannot move — the in-ghost clamp pins it — so the move needs the shrink).
      frame.x(ghost.x() + 30);
      frame.scaleX(0.85);
      t.emit('transformend');

      expect(frame.scaleX()).toBe(1);
      expect(onContainerChange).toHaveBeenCalledTimes(1);
      const call = onContainerChange.mock.calls[0][0];
      expect(call.adjustedXMM).toBe(Math.round(30 / pxPerMm)); // 32
      expect(call.adjustedWidthMM).toBe(Math.round((ghost.width() * 0.85) / pxPerMm)); // 255
      expect(call.adjustedYMM).toBe(0);
    });
  });

  describe('Drag & edge snapping', () => {
    it('snaps the strip to the top edge when dragged into the outer 20%', async () => {
      const { onMappingChange } = renderEditor();

      const strip = latestInstance('strip-rect-map-1');
      const ghost = latestInstance('container-ghost');
      // Body inside the container, 4px from the top edge (in the 20% dock
      // band) — the body-proximity trigger, not the centre, selects the edge
      strip.x(ghost.x() + 80 - strip.width() / 2);
      strip.y(ghost.y() + 4);
      strip.emit('dragend');

      // Docked: flush + centred on the edge, described by position alone
      // (zero offsets — no 5mm inset).
      expect(onMappingChange).toHaveBeenCalledWith(
        expect.objectContaining({
          position: 'top',
          mount_offset_x: 0,
          mount_offset_y: 0,
        })
      );

      // Docked geometry: flush with the top edge, horizontally centred
      const cRect = latestInstance('container-rect');
      expect(strip.y()).toBeCloseTo(cRect.y(), 6);
      expect(strip.x() + strip.width() / 2).toBeCloseTo(cRect.x() + cRect.width() / 2, 1);
    });

    it('snaps the strip to the left edge when dragged into the outer 20%', async () => {
      const { onMappingChange } = renderEditor();

      const strip = latestInstance('strip-rect-map-1');
      strip.x(126);
      strip.y(143); // vertical centre of the container
      strip.emit('dragend');

      // Docked: flush + centred on the edge, described by position alone.
      expect(onMappingChange).toHaveBeenCalledWith(
        expect.objectContaining({
          position: 'left',
          mount_offset_x: 0,
          mount_offset_y: 0,
        })
      );

      // Docked geometry: flush with the left edge, vertically centred
      const cRect = latestInstance('container-rect');
      expect(strip.x()).toBeCloseTo(cRect.x(), 6);
      expect(strip.y() + strip.height() / 2).toBeCloseTo(cRect.y() + cRect.height() / 2, 1);
    });

    it('renders a strip docked to each named edge flush with and centred on that edge', () => {
      const edges = ['top', 'bottom', 'left', 'right'];
      renderEditor({
        mappings: edges.map((pos, i) => ({
          mapping_uuid: `map-e${i}`,
          controller_uuid: 'ctrl-1',
          pixel_start: 0,
          pixel_end: 9,
          pixel_pitch_mm: 10,
          strip_width_mm: 12,
          mount_offset_x: 0,
          mount_offset_y: 0,
          position: pos,
          layout: 'horizontal',
        })),
      });

      const cRect = latestInstance('container-rect');
      const cCx = cRect.x() + cRect.width() / 2;
      const cCy = cRect.y() + cRect.height() / 2;

      edges.forEach((pos, i) => {
        const strip = latestInstance(`strip-rect-map-e${i}`);
        expect(strip).not.toBeNull();
        if (pos === 'top') {
          expect(strip.y()).toBeCloseTo(cRect.y(), 6);
          expect(strip.x() + strip.width() / 2).toBeCloseTo(cCx, 1);
        } else if (pos === 'bottom') {
          expect(strip.y() + strip.height()).toBeCloseTo(cRect.y() + cRect.height(), 6);
          expect(strip.x() + strip.width() / 2).toBeCloseTo(cCx, 1);
        } else if (pos === 'left') {
          expect(strip.x()).toBeCloseTo(cRect.x(), 6);
          expect(strip.y() + strip.height() / 2).toBeCloseTo(cCy, 1);
        } else {
          expect(strip.x() + strip.width()).toBeCloseTo(cRect.x() + cRect.width(), 6);
          expect(strip.y() + strip.height() / 2).toBeCloseTo(cCy, 1);
        }
      });
    });

    it('renders the pixel dots on top of the strip body (rect added before the dots)', () => {
      renderEditor();

      // The most recently created strip group is the live one
      const groups = testState.instances.filter((i) => i.name === 'strip-group-map-1');
      expect(groups.length).toBeGreaterThan(0);
      const group = groups[groups.length - 1];

      const isRect = (c) => String(c.name || '').startsWith('strip-rect-');
      const isDot = (c) => String(c.name || '').startsWith('strip-dot-');

      const rectIdx = group.children.findIndex(isRect);
      expect(rectIdx).toBe(0); // the body is the first (back-most) child

      const dots = group.children.map((c, i) => (isDot(c) ? i : -1)).filter((i) => i >= 0);
      expect(dots.length).toBe(10);
      dots.forEach((i) => expect(i).toBeGreaterThan(rectIdx));
    });

    it('counts the dots from the saved pixel density, not the pixel range', () => {
      // A confirmed 100 mm body holds 100 mm × 60 px/m = 6 virtual pixels —
      // the dots follow the density, not the 10-pixel range.
      renderEditor({
        mappings: [
          {
            mapping_uuid: 'map-1',
            controller_uuid: 'ctrl-1',
            pixel_start: 0,
            pixel_end: 9,
            pixel_pitch_mm: 10,
            strip_width_mm: 12,
            strip_length_mm: 100,
            mount_offset_x: 10,
            mount_offset_y: 10,
            position: 'custom',
            layout: 'horizontal',
            px_per_m: 60,
          },
        ],
      });

      const groups = testState.instances.filter((i) => i.name === 'strip-group-map-1');
      const group = groups[groups.length - 1];
      const dots = group.children.filter((c) => String(c.name || '').startsWith('strip-dot-'));
      expect(dots.length).toBe(6);
      // The tight-row rule: a 1px-diameter visibility floor, a 10px cap.
      dots.forEach((d) => expect(d.radius).toBeGreaterThanOrEqual(0.5));
      dots.forEach((d) => expect(d.radius).toBeLessThanOrEqual(5));
    });

    it('draws more dots for a denser strip of the same length', () => {
      // The SAME 100 mm body at 144 px/m → 14 dots (vs 6 at 60 px/m above).
      renderEditor({
        mappings: [
          {
            mapping_uuid: 'map-1',
            controller_uuid: 'ctrl-1',
            pixel_start: 0,
            pixel_end: 9,
            pixel_pitch_mm: 10,
            strip_width_mm: 12,
            strip_length_mm: 100,
            mount_offset_x: 10,
            mount_offset_y: 10,
            position: 'custom',
            layout: 'horizontal',
            px_per_m: 144,
          },
        ],
      });

      const groups = testState.instances.filter((i) => i.name === 'strip-group-map-1');
      const group = groups[groups.length - 1];
      const dots = group.children.filter((c) => String(c.name || '').startsWith('strip-dot-'));
      expect(dots.length).toBe(14);
    });

    it('follows a confirmed strip length over the range × default pitch', () => {
      // The user's case: a 40-px range (10 mm default pitch would draw 400 mm)
      // with a confirmed 280 mm length and 100 px/m → the body is 280 mm and
      // the dots are 280 mm × 100 = 28 — not the range's 40. The container is
      // widened to 500 mm so NEITHER body trips the containment clamp (the
      // width assertion must measure the length model, not the clamp).
      const wideContainer = { container_uuid: 'container-uuid-123', display_label: 'A-1', width: 500, height: 200, depth: 150 };
      renderEditor({
        container: wideContainer,
        mappings: [
          {
            mapping_uuid: 'map-1',
            controller_uuid: 'ctrl-1',
            pixel_start: 0,
            pixel_end: 39,
            pixel_pitch_mm: 10,
            strip_width_mm: 12,
            mount_offset_x: 10,
            mount_offset_y: 10,
            position: 'custom',
            layout: 'horizontal',
            strip_length_mm: 280,
            px_per_m: 100,
          },
        ],
      });

      const groups = testState.instances.filter((i) => i.name === 'strip-group-map-1');
      const group = groups[groups.length - 1];
      const rect = group.children.find((c) => String(c.name || '').startsWith('strip-rect-'));
      const dots = group.children.filter((c) => String(c.name || '').startsWith('strip-dot-'));
      expect(dots.length).toBe(28);

      // The body is the confirmed 280 mm, not the 400 mm the range × 10 mm
      // default pitch would draw: the same mapping WITHOUT the length is wider.
      renderEditor({
        container: wideContainer,
        mappings: [
          {
            mapping_uuid: 'map-1',
            controller_uuid: 'ctrl-1',
            pixel_start: 0,
            pixel_end: 39,
            pixel_pitch_mm: 10,
            strip_width_mm: 12,
            mount_offset_x: 10,
            mount_offset_y: 10,
            position: 'custom',
            layout: 'horizontal',
            px_per_m: 100,
          },
        ],
      });
      const rectDefault = latestInstance('strip-rect-map-1');
      // Same canvas scale in both renders, so the width ratio is exact.
      expect(rect.width() / rectDefault.width()).toBeCloseTo(280 / 400, 1);
    });

    it('clamps an oversized body to the container rect (no overhang)', () => {
      // A 350 mm body docked to the top of the 300 mm default container: the
      // drawn body clamps to the container's width (the dock then centres it
      // — equal widths mean it spans exactly the footprint) — the same rule
      // the Shelves summary canvas has always used.
      renderEditor({
        mappings: [
          {
            mapping_uuid: 'map-1',
            controller_uuid: 'ctrl-1',
            pixel_start: 0,
            pixel_end: 39,
            strip_width_mm: 12,
            strip_length_mm: 350,
            mount_offset_x: 0,
            mount_offset_y: 0,
            position: 'top',
            layout: 'horizontal-lefttoright',
            px_per_m: 144,
          },
        ],
      });
      const ghost = latestInstance('container-ghost');
      const rect = latestInstance('strip-rect-map-1');
      expect(ghost).not.toBeNull();
      expect(rect).not.toBeNull();
      expect(rect.width()).toBeCloseTo(ghost.width(), 5);
      expect(rect.x()).toBeCloseTo(ghost.x(), 5);
      expect(rect.y()).toBeCloseTo(ghost.y(), 5);
    });

    it('scales the body from the spec density when no length is confirmed', () => {
      // 40 px at 144 px/m: the implied pitch (1000 ÷ 144) gives a 278 mm body
      // (not the 400 mm the 10 mm default would) → 40 dots at 144 px/m.
      renderEditor({
        mappings: [
          {
            mapping_uuid: 'map-1',
            controller_uuid: 'ctrl-1',
            pixel_start: 0,
            pixel_end: 39,
            pixel_pitch_mm: 10,
            strip_width_mm: 12,
            mount_offset_x: 10,
            mount_offset_y: 10,
            position: 'custom',
            layout: 'horizontal',
            px_per_m: 144,
          },
        ],
      });

      const groups = testState.instances.filter((i) => i.name === 'strip-group-map-1');
      const group = groups[groups.length - 1];
      const dots = group.children.filter((c) => String(c.name || '').startsWith('strip-dot-'));
      // 278 mm × 144 / 1000 = 40.1 → 40
      expect(dots.length).toBe(40);
    });

    it('marks the strip as custom when left floating in the middle', async () => {
      const { onMappingChange } = renderEditor();

      const strip = latestInstance('strip-rect-map-1');
      strip.x(250);
      strip.y(143);
      strip.emit('dragend');

      expect(onMappingChange).toHaveBeenCalledWith(
        expect.objectContaining({ position: 'custom' })
      );
    });

    it('docks a short strip to the band edge even when its centre is in the square (a genuine pull beats the free zone)', async () => {
      const { onMappingChange } = renderEditor();

      const strip = latestInstance('strip-rect-map-1');
      const ghost = latestInstance('container-ghost');
      // Body 13.6px inside the left wall (a genuine pull — the strip does
      // not span that wall), centre 60.4px from the wall (in the central
      // square): the dock, not the free zone, wins.
      strip.x(ghost.x() + 13.6);
      strip.y(ghost.y() + ghost.height() / 2 - strip.height() / 2);
      strip.emit('dragend');

      expect(onMappingChange).toHaveBeenCalledWith(
        expect.objectContaining({ position: 'left' })
      );
    });

    it('lets a same-size strip rest free in the central square (custom, un-rotated, in place)', async () => {
      // A strip as tall as the container: its two spanning walls are always
      // flush (distance 0, within the overhang tolerance), so the centre
      // rule makes the dock decision null and the drop stays free — without
      // it, every release would re-dock the strip to an outer edge and it
      // could never rest in the square.
      const { onMappingChange } = renderEditor({
        container: {
          container_uuid: 'c3',
          display_label: 'C-3',
          width: 300,
          height: 300,
          depth: 150,
        },
        mappings: [
          {
            mapping_uuid: 'map-square',
            controller_uuid: 'ctrl-1',
            pixel_start: 0,
            pixel_end: 29, // 30 x 10mm = 300mm — the container's full height
            pixel_pitch_mm: 10,
            strip_width_mm: 12,
            mount_offset_x: 0,
            mount_offset_y: 0,
            position: 'left',
            layout: 'vertical-toptobottom',
          },
        ],
      });

      const strip = latestInstance('strip-rect-map-square');
      const ghost = latestInstance('container-ghost');
      const midX = ghost.x() + ghost.width() / 2;
      const midY = ghost.y() + ghost.height() / 2;
      strip.x(midX - strip.width() / 2);
      strip.y(midY - strip.height() / 2);
      strip.emit('dragend');

      // Free drop: custom, un-rotated, exactly where released
      expect(onMappingChange).toHaveBeenCalledWith(
        expect.objectContaining({ position: 'custom', layout: 'vertical-toptobottom' })
      );
      expect(strip.x() + strip.width() / 2).toBeCloseTo(midX, 1);
      expect(strip.y() + strip.height() / 2).toBeCloseTo(midY, 1);
    });

    it('lets a same-size strip released off-centre in the square rest free (spanning overhang is geometry, not aim)', async () => {
      // The retune: a same-size strip cannot move without overhanging one
      // spanning wall — the overhang must NOT count as an edge aim, or the
      // free square collapses to a pinprick around the exact centre. Centre
      // 75% across (inside the square, ~47px past the right wall) → free
      // drop: clamped back to the spanning position, dropped height kept,
      // un-rotated, custom.
      const { onMappingChange } = renderEditor({
        container: {
          container_uuid: 'c3r',
          display_label: 'C-3',
          width: 300,
          height: 300,
          depth: 150,
        },
        mappings: [
          {
            mapping_uuid: 'map-retune',
            controller_uuid: 'ctrl-1',
            pixel_start: 0,
            pixel_end: 29, // 30 x 10mm = 300mm — the container's full width
            pixel_pitch_mm: 10,
            strip_width_mm: 12,
            mount_offset_x: 0,
            mount_offset_y: 0,
            position: 'top',
            layout: 'horizontal-lefttoright',
          },
        ],
      });
      const strip = latestInstance('strip-rect-map-retune');
      const ghost = latestInstance('container-ghost');
      const cy = ghost.y() + ghost.height() / 2;
      strip.x(ghost.x() + 0.75 * ghost.width() - strip.width() / 2);
      strip.y(cy - strip.height() / 2);
      strip.emit('dragend');

      expect(onMappingChange).toHaveBeenCalledWith(
        expect.objectContaining({ position: 'custom', layout: 'horizontal-lefttoright' })
      );
      // Flushed back to the only valid spanning position, dropped height kept
      expect(strip.x()).toBeCloseTo(ghost.x(), 6);
      expect(strip.y() + strip.height() / 2).toBeCloseTo(cy, 1);
    });

    it('snaps the strip to the right edge when dragged into the outer 20%', async () => {
      const { onMappingChange } = renderEditor();

      const strip = latestInstance('strip-rect-map-1');
      const ghost = latestInstance('container-ghost');
      // Centre 95px inside the right edge: the body's near edge (~48px from
      // the wall — the hitbox is body-based) is in the 20% dock band (56px
      // for a 280.8px ghost) but outside the auto-rotate hitbox (ticket 73:
      // max(40px, 20% × min(ghostW, ghostH)) — this 280×187 ghost's 20% term
      // is ~37px, so the 40px floor governs and 48px is outside it) → plain
      // dock, no rotation
      strip.x(ghost.x() + ghost.width() - 95 - strip.width() / 2);
      strip.y(ghost.y() + ghost.height() / 2 - strip.height() / 2);
      strip.emit('dragend');

      expect(onMappingChange).toHaveBeenCalledWith(
        expect.objectContaining({
          position: 'right',
          mount_offset_x: 0,
          mount_offset_y: 0,
        })
      );
      // Docked flush with the right edge, vertically centred, unrotated
      expect(strip.x() + strip.width()).toBeCloseTo(ghost.x() + ghost.width(), 6);
      expect(strip.y() + strip.height() / 2).toBeCloseTo(ghost.y() + ghost.height() / 2, 1);
      expect(strip.width()).toBeGreaterThan(strip.height());
    });

    it('snaps the strip to the bottom edge when dragged into the outer 20%', async () => {
      const { onMappingChange } = renderEditor();

      const strip = latestInstance('strip-rect-map-1');
      const ghost = latestInstance('container-ghost');
      // Centre 20px above the bottom edge: in the band; the strip runs
      // parallel to the edge → plain dock, no rotation
      strip.x(ghost.x() + ghost.width() / 2 - strip.width() / 2);
      strip.y(ghost.y() + ghost.height() - 20 - strip.height() / 2);
      strip.emit('dragend');

      expect(onMappingChange).toHaveBeenCalledWith(
        expect.objectContaining({
          position: 'bottom',
          mount_offset_x: 0,
          mount_offset_y: 0,
        })
      );
      expect(strip.y() + strip.height()).toBeCloseTo(ghost.y() + ghost.height(), 6);
      expect(strip.x() + strip.width() / 2).toBeCloseTo(ghost.x() + ghost.width() / 2, 1);
      expect(strip.width()).toBeGreaterThan(strip.height());
    });

    it('resolves the top-right corner to the right edge when the centre is nearer it', async () => {
      const { onMappingSave } = renderEditor();

      const strip = latestInstance('strip-rect-map-1');
      const ghost = latestInstance('container-ghost');
      // Centre in the top-right corner: 20px below the top edge (top band)
      // AND 10px inside the right edge (right band, inside the 40px hitbox)
      strip.x(ghost.x() + ghost.width() - 10 - strip.width() / 2);
      strip.y(ghost.y() + 20 - strip.height() / 2);
      strip.emit('dragend');

      const saved = onMappingSave.mock.calls[0][0];
      expect(saved.position).toBe('right');
      expect(saved.layout).toMatch(/^vertical-/); // auto-rotated to run along it
      expect(strip.width()).toBeLessThan(strip.height()); // axes swapped
      expect(strip.x() + strip.width()).toBeCloseTo(ghost.x() + ghost.width(), 6);
    });

    it('resolves the bottom-left corner to the left edge when the centre is nearer it', async () => {
      const { onMappingSave } = renderEditor();

      const strip = latestInstance('strip-rect-map-1');
      const ghost = latestInstance('container-ghost');
      // 20px above the bottom edge (bottom band) AND 10px inside the left
      // edge (left band, inside the 40px hitbox) — the bottom → left case
      strip.x(ghost.x() + 10 - strip.width() / 2);
      strip.y(ghost.y() + ghost.height() - 20 - strip.height() / 2);
      strip.emit('dragend');

      const saved = onMappingSave.mock.calls[0][0];
      expect(saved.position).toBe('left');
      expect(saved.layout).toMatch(/^vertical-/);
      expect(strip.width()).toBeLessThan(strip.height());
      expect(strip.x()).toBeCloseTo(ghost.x(), 6);
    });

    it('keeps the top edge at the top-right corner when the centre is nearer the top edge', async () => {
      const { onMappingSave } = renderEditor();

      const strip = latestInstance('strip-rect-map-1');
      const ghost = latestInstance('container-ghost');
      // 10px below the top edge AND 60px inside the right edge: the body
      // stays fully inside the container (it crosses no wall) and both edges
      // sit in the dock bands, but the body is CLOSER to the top → stays
      // horizontal on the top edge. (A body that has crossed the right wall
      // is pushed past it instead — see the Rule F / crossing tests above.)
      strip.x(ghost.x() + ghost.width() - 60 - strip.width() / 2);
      strip.y(ghost.y() + 10 - strip.height() / 2);
      strip.emit('dragend');

      const saved = onMappingSave.mock.calls[0][0];
      expect(saved.position).toBe('top');
      expect(saved.layout).toBe('horizontal'); // parallel edge — never rotates
    });

    it('rotates clockwise for a top → right sweep so the pixel flow follows the drag', async () => {
      const { onMappingSave } = renderEditor();

      const strip = latestInstance('strip-rect-map-1');
      const ghost = latestInstance('container-ghost');
      // Start at the top-centre ...
      strip.x(ghost.x() + ghost.width() / 2 - strip.width() / 2);
      strip.y(ghost.y() + 10);
      strip.emit('dragstart');
      // ... then sweep clockwise into the right-edge hitbox
      strip.x(ghost.x() + ghost.width() - 13 - strip.width() / 2);
      strip.y(ghost.y() + ghost.height() / 2 - strip.height() / 2);
      strip.emit('dragend');

      const saved = onMappingSave.mock.calls[0][0];
      expect(saved.position).toBe('right');
      expect(saved.layout).toBe('vertical-toptobottom'); // +90° (CW)
    });

    it('rotates counter-clockwise for a top → left sweep so the pixel flow follows the drag', async () => {
      const { onMappingSave } = renderEditor();

      const strip = latestInstance('strip-rect-map-1');
      const ghost = latestInstance('container-ghost');
      // Start at the top-centre ...
      strip.x(ghost.x() + ghost.width() / 2 - strip.width() / 2);
      strip.y(ghost.y() + 10);
      strip.emit('dragstart');
      // ... then sweep counter-clockwise into the left-edge hitbox
      strip.x(ghost.x() + 13 - strip.width() / 2);
      strip.y(ghost.y() + ghost.height() / 2 - strip.height() / 2);
      strip.emit('dragend');

      const saved = onMappingSave.mock.calls[0][0];
      expect(saved.position).toBe('left');
      expect(saved.layout).toBe('vertical-bottomtotop'); // −90° (CCW)
    });

    it('does not attach drag handlers in readonly mode', () => {
      renderEditor({ readonly: true });

      const strip = latestInstance('strip-rect-map-1');
      expect(strip).not.toBeNull();
      expect(strip.__handlers()['dragend']).toBeUndefined();
      expect(strip.__handlers()['click']).toBeUndefined();
    });

    it('hands a corner to the OTHER edge when the strip left it (docked right, dragged into the top-right corner)', async () => {
      const { onMappingSave } = renderEditor({
        mappings: [{
          mapping_uuid: 'map-1',
          controller_uuid: 'ctrl-1',
          pixel_start: 0,
          pixel_end: 9,
          pixel_pitch_mm: 10,
          strip_width_mm: 12,
          mount_offset_x: 0,
          mount_offset_y: 0,
          position: 'right',
          layout: 'vertical-bottomtotop',
        }],
      });

      const strip = latestInstance('strip-rect-map-1');
      const ghost = latestInstance('container-ghost');
      // The strip is docked flush on the right edge; grab it there ...
      strip.emit('dragstart');
      // ... and lift its centre into the top-right corner: 13 px from the
      // right edge line, 15 px from the top edge line.
      strip.x(ghost.x() + ghost.width() - 13 - strip.width() / 2);
      strip.y(ghost.y() + 15 - strip.height() / 2);
      strip.emit('dragend');

      const saved = onMappingSave.mock.calls[0][0];
      // Rule F: it came off the right edge, so the top edge takes the whole
      // corner. Under the old nearest-edge bisector this would be 'right'
      // (13 px < 15 px) - the sliver case the user reported.
      expect(saved.position).toBe('top');
    });

    it('hands a corner to the OTHER edge when the strip left it (docked top, dragged into the top-left corner)', async () => {
      const { onMappingSave } = renderEditor({
        mappings: [{
          mapping_uuid: 'map-1',
          controller_uuid: 'ctrl-1',
          pixel_start: 0,
          pixel_end: 9,
          pixel_pitch_mm: 10,
          strip_width_mm: 12,
          mount_offset_x: 0,
          mount_offset_y: 0,
          position: 'top',
          layout: 'horizontal-lefttoright',
        }],
      });

      const strip = latestInstance('strip-rect-map-1');
      const ghost = latestInstance('container-ghost');
      // Docked on the top edge; grab it there and sweep into the top-left
      // corner: 15 px from the left edge line, 10 px from the top line.
      strip.emit('dragstart');
      strip.x(ghost.x() + 15 - strip.width() / 2);
      strip.y(ghost.y() + 10 - strip.height() / 2);
      strip.emit('dragend');

      const saved = onMappingSave.mock.calls[0][0];
      // Rule F: it came off the top edge, so the left edge takes the corner
      // (the old nearest-edge bisector would keep it on the top: 10 < 15).
      expect(saved.position).toBe('left');
    });
  });

  describe('Strip rotation & direction affordances', () => {
    function transformerInstance() {
      return [...testState.instances].reverse().find((i) => typeof i.boundBoxFunc === 'function');
    }

    function vertexList(points) {
      // A Konva Line's points are [x0, y0, x1, y1, x2, y2…]
      const xs = [];
      const ys = [];
      for (let i = 0; i < points.length; i += 2) {
        xs.push(points[i]);
        ys.push(points[i + 1]);
      }
      return { xs, ys };
    }

    it('draws a pixel-start chevron outside the strip, pointing in the flow direction', () => {
      renderEditor();

      const strip = latestInstance('strip-rect-map-1');
      const chevron = latestInstance('strip-start-map-1');
      expect(chevron).not.toBeNull();
      expect(chevron.listening).toBe(false);

      // Forward horizontal (left→right): the chevron sits entirely outside
      // the LEFT end, and its tip (the vertex furthest right) points right
      // into the strip, centred on the body's mid-height.
      const { xs, ys } = vertexList(chevron.points);
      expect(Math.max(...xs)).toBeLessThan(strip.x());
      const tipX = Math.max(...xs);
      expect(ys[xs.indexOf(tipX)]).toBeCloseTo((ys[0] + ys[1]) / 2, 0);
    });

    it('moves the chevron to the right end (pointing left) for a right→left strip', () => {
      renderEditor({
        mappings: [{
          mapping_uuid: 'map-1',
          controller_uuid: 'ctrl-1',
          pixel_start: 0,
          pixel_end: 9,
          pixel_pitch_mm: 10,
          strip_width_mm: 12,
          mount_offset_x: 10,
          mount_offset_y: 10,
          position: 'custom',
          layout: 'horizontal-righttoleft',
        }],
      });

      const strip = latestInstance('strip-rect-map-1');
      const chevron = latestInstance('strip-start-map-1');
      const { xs, ys } = vertexList(chevron.points);
      // Entirely outside the RIGHT end, tip (furthest left) points left in
      expect(Math.min(...xs)).toBeGreaterThan(strip.x() + strip.width());
      const tipX = Math.min(...xs);
      expect(ys[xs.indexOf(tipX)]).toBeCloseTo((ys[0] + ys[1]) / 2, 0);
    });

    it('points the chevron up/down at the pixel-start end for vertical strips', () => {
      renderEditor({
        mappings: [{
          mapping_uuid: 'map-1',
          controller_uuid: 'ctrl-1',
          pixel_start: 0,
          pixel_end: 9,
          pixel_pitch_mm: 10,
          strip_width_mm: 12,
          mount_offset_x: 10,
          mount_offset_y: 10,
          position: 'custom',
          layout: 'vertical-bottomtotop',
        }],
      });

      const strip = latestInstance('strip-rect-map-1');
      const chevron = latestInstance('strip-start-map-1');
      const { xs, ys } = vertexList(chevron.points);
      // bottom→top: the start is the BOTTOM end — the chevron sits below the
      // rect and points up into it
      expect(Math.min(...ys)).toBeGreaterThan(strip.y() + strip.height());
      const tipY = Math.min(...ys);
      expect(xs[ys.indexOf(tipY)]).toBeCloseTo((xs[0] + xs[1]) / 2, 1);
    });

    it('renders the chevron as a closed, scheme-coloured solid (Konva never fills an open line)', () => {
      renderEditor();

      const chevron = latestInstance('strip-start-map-1');
      expect(chevron).not.toBeNull();
      // The Konva open-line render bug: without closed: true the chevron was
      // stroked-only (no fill, no closing side) and read as a hollow hook.
      expect(chevron.closed).toBe(true);

      // Scheme-aware fill + a canvas-background halo outline (higher contrast)
      const scheme = activeColourScheme();
      expect(chevron.fill).toBe(canvasTextFill(scheme));
      expect(chevron.stroke).toBe(canvasTextHalo(scheme));
      expect(chevron.strokeWidth).toBe(2.5);

      // ~25% bigger than the old 5/4/7 constants: the LTR chevron spans
      // len (9 px) wide and 2 * half (10 px) tall.
      const strip = latestInstance('strip-rect-map-1');
      const { xs, ys } = vertexList(chevron.points);
      expect(Math.max(...xs) - Math.min(...xs)).toBeCloseTo(9, 5);
      expect(Math.max(...ys) - Math.min(...ys)).toBeCloseTo(10, 5);
      // Still entirely outside the strip body, pointing into it.
      expect(Math.max(...xs)).toBeLessThan(strip.x());
    });

    it('draws no "Rotate 90°" label on a selected strip (the old tooltip is gone)', () => {
      renderEditor();

      latestInstance('strip-rect-map-1').emit('click'); // select

      expect(latestInstance('strip-rotate-tip-map-1')).toBeNull();
    });

    it('snaps a mid-drag rotation to crisp 90° steps (four axis-aligned orientations only)', () => {
      renderEditor();
      const t = transformerInstance();
      latestInstance('strip-rect-map-1').emit('click');
      const strip = latestInstance('strip-rect-map-1');
      t.nodes = vi.fn(() => [strip]);
      t.emit('transformstart');

      strip.rotation(37);
      t.emit('transform');
      expect(strip.rotation()).toBe(0);

      strip.rotation(60);
      t.emit('transform');
      expect(strip.rotation()).toBe(90);
    });

    it('a clockwise rotation maps horizontal-lefttoright → vertical-toptobottom', () => {
      const { onMappingSave } = renderEditor({
        mappings: [{
          mapping_uuid: 'map-1',
          controller_uuid: 'ctrl-1',
          pixel_start: 0,
          pixel_end: 9,
          pixel_pitch_mm: 10,
          strip_width_mm: 12,
          mount_offset_x: 10,
          mount_offset_y: 10,
          position: 'custom',
          layout: 'horizontal-lefttoright',
        }],
      });

      const t = transformerInstance();
      latestInstance('strip-rect-map-1').emit('click');
      const strip = latestInstance('strip-rect-map-1');
      t.nodes = vi.fn(() => [strip]);
      t.emit('transformstart');
      strip.rotation(90);
      t.emit('transformend');

      // The pixel count is preserved (a rotation keeps the range)
      expect(onMappingSave).toHaveBeenCalledWith(
        expect.objectContaining({ mapping_uuid: 'map-1', layout: 'vertical-toptobottom', pixel_start: 0, pixel_end: 9 })
      );
      // Axes swapped: thickness wide, length tall
      expect(strip.width()).toBeLessThan(strip.height());
    });

    it('a counter-clockwise rotation maps horizontal-lefttoright → vertical-bottomtotop', () => {
      const { onMappingSave } = renderEditor({
        mappings: [{
          mapping_uuid: 'map-1',
          controller_uuid: 'ctrl-1',
          pixel_start: 0,
          pixel_end: 9,
          pixel_pitch_mm: 10,
          strip_width_mm: 12,
          mount_offset_x: 10,
          mount_offset_y: 10,
          position: 'custom',
          layout: 'horizontal-lefttoright',
        }],
      });

      const t = transformerInstance();
      latestInstance('strip-rect-map-1').emit('click');
      const strip = latestInstance('strip-rect-map-1');
      t.nodes = vi.fn(() => [strip]);
      t.emit('transformstart');
      strip.rotation(-90);
      t.emit('transformend');

      expect(onMappingSave).toHaveBeenCalledWith(
        expect.objectContaining({ layout: 'vertical-bottomtotop' })
      );
    });

    it('a 180° turn keeps the orientation but reverses the flow direction', () => {
      const { onMappingSave } = renderEditor({
        mappings: [{
          mapping_uuid: 'map-1',
          controller_uuid: 'ctrl-1',
          pixel_start: 0,
          pixel_end: 9,
          pixel_pitch_mm: 10,
          strip_width_mm: 12,
          mount_offset_x: 10,
          mount_offset_y: 10,
          position: 'custom',
          layout: 'horizontal-lefttoright',
        }],
      });

      const t = transformerInstance();
      latestInstance('strip-rect-map-1').emit('click');
      const strip = latestInstance('strip-rect-map-1');
      t.nodes = vi.fn(() => [strip]);
      t.emit('transformstart');
      strip.rotation(180);
      t.emit('transformend');

      expect(onMappingSave).toHaveBeenCalledWith(
        expect.objectContaining({ layout: 'horizontal-righttoleft' })
      );
    });

    it('a same-orientation resize keeps the stored flow direction (no short-form reset)', () => {
      const { onMappingSave } = renderEditor({
        mappings: [{
          mapping_uuid: 'map-1',
          controller_uuid: 'ctrl-1',
          pixel_start: 0,
          pixel_end: 9,
          pixel_pitch_mm: 10,
          strip_width_mm: 12,
          mount_offset_x: 10,
          mount_offset_y: 10,
          position: 'custom',
          layout: 'horizontal-righttoleft',
        }],
      });

      const t = transformerInstance();
      latestInstance('strip-rect-map-1').emit('click');
      const strip = latestInstance('strip-rect-map-1');
      t.nodes = vi.fn(() => [strip]);
      t.emit('transformstart');
      strip.width(150);
      t.emit('transformend');

      expect(onMappingSave).toHaveBeenCalledWith(
        expect.objectContaining({ layout: 'horizontal-righttoleft' })
      );
    });

    it('auto-rotates a horizontal strip dropped into the left-edge 40px hitbox', () => {
      const { onMappingSave } = renderEditor();

      const strip = latestInstance('strip-rect-map-1');
      const ghost = latestInstance('container-ghost');
      // Drop with its centre ~13px inside the left edge, at the vertical centre
      strip.x(ghost.x() + 13 - strip.width() / 2);
      strip.y(ghost.y() + ghost.height() / 2 - strip.height() / 2);
      strip.emit('dragend');

      // The strip rotates and re-docks flush + centred on the left edge
      expect(onMappingSave).toHaveBeenCalledWith(
        expect.objectContaining({
          mapping_uuid: 'map-1',
          position: 'left',
          mount_offset_x: 0,
          mount_offset_y: 0,
        })
      );

      const cRect = latestInstance('container-rect');
      const pxPerMm = cRect.width() / 300;
      expect(strip.width()).toBeCloseTo(12 * pxPerMm, 1); // thickness
      expect(strip.height()).toBeCloseTo(100 * pxPerMm, 1); // length
      expect(strip.x()).toBeCloseTo(cRect.x(), 6);
      expect(strip.y() + strip.height() / 2).toBeCloseTo(cRect.y() + cRect.height() / 2, 1);
    });

    it('does NOT auto-rotate when the drop is outside the 40px hitbox (plain overhang dock)', () => {
      const { onMappingSave } = renderEditor();

      const strip = latestInstance('strip-rect-map-1');
      const ghost = latestInstance('container-ghost');
      // Centre ~95px from the left edge: the body's near edge (~48px from
      // the wall) is inside the 20% dock band (56px for a 280.8px ghost)
      // but outside the 40px body-based auto-rotate hitbox
      strip.x(ghost.x() + 95 - strip.width() / 2);
      strip.y(ghost.y() + ghost.height() / 2 - strip.height() / 2);
      strip.emit('dragend');

      expect(onMappingSave).toHaveBeenCalledWith(
        expect.objectContaining({ position: 'left', layout: 'horizontal' })
      );
    });

    it('never auto-rotates onto a parallel edge (a top-edge drop stays horizontal)', () => {
      const { onMappingSave } = renderEditor();

      const strip = latestInstance('strip-rect-map-1');
      const ghost = latestInstance('container-ghost');
      // Centre ~16px below the top edge — inside the hitbox, but the strip is
      // parallel to that edge, so it just docks (horizontal overhang)
      strip.x(ghost.x() + ghost.width() / 2 - strip.width() / 2);
      strip.y(ghost.y() + 10);
      strip.emit('dragend');

      expect(onMappingSave).toHaveBeenCalledWith(
        expect.objectContaining({ position: 'top', layout: 'horizontal' })
      );
    });

    it('auto-rotates when a resize gesture ends in the perpendicular-edge hitbox', () => {
      const { onMappingSave } = renderEditor();

      const t = transformerInstance();
      latestInstance('strip-rect-map-1').emit('click'); // select
      const strip = latestInstance('strip-rect-map-1');
      const ghost = latestInstance('container-ghost');
      t.nodes = vi.fn(() => [strip]);
      t.emit('transformstart');
      // Move the horizontal strip so its centre sits 10px inside the left
      // edge, slightly below the centre (a clear CCW sweep)
      strip.x(ghost.x() + 10 - strip.width() / 2);
      strip.y(ghost.y() + ghost.height() / 2 + 30 - strip.height() / 2);
      t.emit('transformend');

      expect(onMappingSave).toHaveBeenCalledWith(
        expect.objectContaining({ position: 'left' })
      );
      const saved = onMappingSave.mock.calls[0][0];
      expect(saved.layout).toMatch(/^vertical-/);
    });

    it('does not auto-rotate after an explicit rotate gesture (the user\'s choice wins)', () => {
      const { onMappingSave } = renderEditor();

      const t = transformerInstance();
      latestInstance('strip-rect-map-1').emit('click'); // select
      const strip = latestInstance('strip-rect-map-1');
      const ghost = latestInstance('container-ghost');
      t.nodes = vi.fn(() => [strip]);
      t.emit('transformstart');
      // Rotate CW (horizontal → vertical) while the strip sits near the top
      // edge — the strip's new long axis is now perpendicular to the top
      // edge, but the explicit rotation must not be undone by the hitbox rule.
      strip.rotation(90);
      strip.x(ghost.x() + ghost.width() / 2 - strip.width() / 2);
      strip.y(ghost.y() + 10);
      t.emit('transformend');

      const saved = onMappingSave.mock.calls[0][0];
      expect(saved.layout).toMatch(/^vertical-/); // still vertical, not rotated back
    });
  });

  describe('Snap preview (edge landing ghost)', () => {
    function transformerInstance() {
      return [...testState.instances].reverse().find((i) => typeof i.boundBoxFunc === 'function');
    }

    it('shows a 50% white preview along a parallel edge while dragging', () => {
      renderEditor();
      const strip = latestInstance('strip-rect-map-1');
      const ghost = latestInstance('container-ghost');

      // Into the top 20% dock band, centred left-right so the body crosses
      // no wall — the strip runs parallel to that edge, so the preview keeps
      // its own (unrotated) shape.
      strip.x(ghost.x() + ghost.width() / 2 - strip.width() / 2);
      strip.y(ghost.y() + 10);
      strip.emit('dragmove');

      const preview = latestInstance('strip-snap-preview');
      expect(preview).not.toBeNull();
      expect(preview.fill).toBe('#ffffff');
      expect(preview.opacity()).toBeCloseTo(0.5, 6);
      expect(preview.listening).toBe(false);
      expect(preview.visible).toHaveBeenCalledWith(true);

      // Flush with the top edge, horizontally centred along it
      expect(preview.y()).toBeCloseTo(ghost.y(), 6);
      expect(preview.x() + preview.width() / 2).toBeCloseTo(ghost.x() + ghost.width() / 2, 1);
      expect(preview.width()).toBeCloseTo(strip.width(), 6);
      expect(preview.height()).toBeCloseTo(strip.height(), 6);
    });

    it('hides the preview when the strip leaves every dock band', () => {
      renderEditor();
      const strip = latestInstance('strip-rect-map-1');
      const ghost = latestInstance('container-ghost');

      // Into the top band (centred left-right, body crosses no wall) → the
      // preview appears
      strip.x(ghost.x() + ghost.width() / 2 - strip.width() / 2);
      strip.y(ghost.y() + 10);
      strip.emit('dragmove');
      const preview = latestInstance('strip-snap-preview');
      expect(preview).not.toBeNull();
      expect(preview.visible).toHaveBeenLastCalledWith(true);

      // To the middle of the container (outside all four 20% bands) → hidden
      strip.x(ghost.x() + ghost.width() / 2 - strip.width() / 2);
      strip.y(ghost.y() + ghost.height() / 2 - strip.height() / 2);
      strip.emit('dragmove');
      expect(preview.visible).toHaveBeenLastCalledWith(false);
    });

    it('shows the rotated (swapped-axes) preview in the perpendicular-edge hitbox', () => {
      renderEditor();
      const strip = latestInstance('strip-rect-map-1');
      const ghost = latestInstance('container-ghost');

      // The horizontal strip 13 px inside the LEFT edge (the 40 px auto-
      // rotate hitbox), at the vertical centre
      strip.x(ghost.x() + 13 - strip.width() / 2);
      strip.y(ghost.y() + ghost.height() / 2 - strip.height() / 2);
      strip.emit('dragmove');

      const preview = latestInstance('strip-snap-preview');
      expect(preview).not.toBeNull();
      expect(preview.visible).toHaveBeenLastCalledWith(true);
      // Swapped axes — the post-rotation shape (thickness wide, length tall)
      expect(preview.width()).toBeCloseTo(strip.height(), 6);
      expect(preview.height()).toBeCloseTo(strip.width(), 6);
      // ... docked flush + vertically centred on the left edge
      expect(preview.x()).toBeCloseTo(ghost.x(), 6);
      expect(preview.y() + preview.height() / 2).toBeCloseTo(ghost.y() + ghost.height() / 2, 1);
    });

    it('shows no preview for a mid-container drop (custom placement)', () => {
      renderEditor();
      const strip = latestInstance('strip-rect-map-1');
      const ghost = latestInstance('container-ghost');

      strip.x(ghost.x() + ghost.width() / 2 - strip.width() / 2);
      strip.y(ghost.y() + ghost.height() / 2 - strip.height() / 2);
      strip.emit('dragmove');

      expect(latestInstance('strip-snap-preview')).toBeNull();
    });

    it('hides the preview on release and lands the strip where it showed', () => {
      renderEditor();
      const strip = latestInstance('strip-rect-map-1');
      const ghost = latestInstance('container-ghost');

      // Grab in the middle of the container…
      strip.x(ghost.x() + ghost.width() / 2 - strip.width() / 2);
      strip.y(ghost.y() + ghost.height() / 2 - strip.height() / 2);
      strip.emit('dragstart');
      // …and sweep into the left-edge hitbox (the preview shows the rotated
      // landing)
      strip.x(ghost.x() + 13 - strip.width() / 2);
      strip.y(ghost.y() + ghost.height() / 2 - strip.height() / 2);
      strip.emit('dragmove');

      const preview = latestInstance('strip-snap-preview');
      expect(preview).not.toBeNull();
      const px = preview.x();
      const pw = preview.width();

      strip.emit('dragend');

      expect(preview.visible).toHaveBeenLastCalledWith(false);
      // The commit is WYSIWYG: the strip lands exactly where the ghost showed
      expect(strip.x()).toBeCloseTo(px, 6);
      expect(strip.width()).toBeCloseTo(pw, 6);
    });

    it('tracks the preview through a transform gesture (an explicit rotate hides it)', () => {
      renderEditor();
      const t = transformerInstance();
      latestInstance('strip-rect-map-1').emit('click'); // select
      const strip = latestInstance('strip-rect-map-1'); // re-rendered on selection
      const ghost = latestInstance('container-ghost');
      t.nodes = vi.fn(() => [strip]);
      t.emit('transformstart');

      // Move into the left hitbox (no rotation) → the rotated preview
      strip.x(ghost.x() + 13 - strip.width() / 2);
      strip.y(ghost.y() + ghost.height() / 2 + 30 - strip.height() / 2);
      t.emit('transform');
      const preview = latestInstance('strip-snap-preview');
      expect(preview).not.toBeNull();
      expect(preview.visible).toHaveBeenLastCalledWith(true);
      expect(preview.width()).toBeCloseTo(strip.height(), 6);

      // An explicit rotate gesture wins → the preview hides for good
      strip.rotation(90);
      t.emit('transform');
      expect(preview.visible).toHaveBeenLastCalledWith(false);

      t.emit('transformend');
      expect(preview.visible).toHaveBeenLastCalledWith(false);
    });

    it('drops the preview when the canvas rebuilds', async () => {
      const { rerender } = renderEditor();
      const strip = latestInstance('strip-rect-map-1');
      const ghost = latestInstance('container-ghost');

      strip.x(ghost.x() + 13 - strip.width() / 2);
      strip.y(ghost.y() + ghost.height() / 2 - strip.height() / 2);
      strip.emit('dragmove');
      const preview = latestInstance('strip-snap-preview');
      expect(preview).not.toBeNull();
      expect(preview.destroyed).toBe(false);

      await rerender({
        mappings: [{
          mapping_uuid: 'map-1',
          controller_uuid: 'ctrl-1',
          pixel_start: 0,
          pixel_end: 9,
          pixel_pitch_mm: 10,
          strip_width_mm: 12,
          mount_offset_x: 10,
          mount_offset_y: 10,
          position: 'custom',
          layout: 'horizontal',
        }],
      });
      expect(preview.destroyed).toBe(true);
    });

    it('flips the preview to the right edge (rotated) at the top-right corner', () => {
      renderEditor();
      const strip = latestInstance('strip-rect-map-1');
      const ghost = latestInstance('container-ghost');

      // 20px below the top edge AND 10px inside the right edge — a corner
      // where both bands apply; the right edge is nearer, so it wins
      strip.x(ghost.x() + ghost.width() - 10 - strip.width() / 2);
      strip.y(ghost.y() + 20 - strip.height() / 2);
      strip.emit('dragmove');

      const preview = latestInstance('strip-snap-preview');
      expect(preview).not.toBeNull();
      expect(preview.visible).toHaveBeenLastCalledWith(true);
      // Flush with the right edge, rotated shape (swapped axes)
      expect(preview.x() + preview.width()).toBeCloseTo(ghost.x() + ghost.width(), 6);
      expect(preview.width()).toBeCloseTo(strip.height(), 6);
      expect(preview.height()).toBeCloseTo(strip.width(), 6);
    });
  });

  describe('Snap-zone overlay', () => {
    function zoneGroupInstance() {
      const groups = testState.instances.filter((i) => i.name === 'snap-zone');
      return groups.length ? groups[groups.length - 1] : null;
    }

    function zoneInstance(name) {
      const found = testState.instances.filter((i) => i.name === name);
      return found.length ? found[found.length - 1] : null;
    }

    it('draws the five 35% regions (four trapezoid edge zones + the central square), all hidden when idle', () => {
      renderEditor();

      const group = zoneGroupInstance();
      expect(group).not.toBeNull();

      ['top', 'bottom', 'left', 'right'].forEach((region) => {
        const zone = zoneInstance(`snap-zone-${region}`);
        expect(zone).not.toBeNull();
        expect(zone.opacity()).toBeCloseTo(0.35);
        expect(zone.closed).toBe(true);
        expect(zone.listening).toBe(false);
        // Idle (nothing selected, no gesture): every region hidden.
        expect(zone.visible).toHaveBeenLastCalledWith(false);
      });
      // The centre (free-drop) zone is slightly more visible (0.5 + dashed
      // stroke) so the user can see the drop target.
      const centre = zoneInstance('snap-zone-centre');
      expect(centre).not.toBeNull();
      expect(centre.opacity()).toBeCloseTo(0.5);
      expect(centre.closed).toBe(true);
      expect(centre.visible).toHaveBeenLastCalledWith(false);

      // Trapezoid geometry, all four edge zones: the base runs the FULL
      // edge, the far side tapers at a 45° cut (d over, d in) at BOTH ends
      // toward the centre — wide at the edge, narrower inboard. ALL zones
      // share the single depth d = min(0.2 × W, 0.2 × H), so the corner
      // creases are always 45° at any aspect (no overlap).
      const ghost = latestInstance('container-ghost');
      const gx = ghost.x();
      const gy = ghost.y();
      const gw = ghost.width();
      const gh = ghost.height();
      const d = Math.min(0.2 * gw, 0.2 * gh);
      const expectZonePoints = (region, expected) => {
        const pts = zoneInstance(`snap-zone-${region}`).points;
        expect(pts).toHaveLength(expected.length);
        expected.forEach((v, i) => expect(pts[i]).toBeCloseTo(v, 5));
      };
      expectZonePoints('top', [gx, gy, gx + gw, gy, gx + gw - d, gy + d, gx + d, gy + d]);
      expectZonePoints('bottom', [gx + d, gy + gh - d, gx + gw - d, gy + gh - d, gx + gw, gy + gh, gx, gy + gh]);
      expectZonePoints('left', [gx + d, gy + d, gx + d, gy + gh - d, gx, gy + gh, gx, gy]);
      expectZonePoints('right', [gx + gw - d, gy + d, gx + gw - d, gy + gh - d, gx + gw, gy + gh, gx + gw, gy]);
      // The central free square: the ghost inset by the shared depth d.
      expectZonePoints('centre', [gx + d, gy + d, gx + gw - d, gy + d, gx + gw - d, gy + gh - d, gx + d, gy + gh - d]);
      // Every trapezoid strictly tapers: its far side is shorter than the
      // full-length base (a band of constant depth would fail this).
      expect(gw - 2 * d).toBeGreaterThan(0);
      expect(gh - 2 * d).toBeGreaterThan(0);
    });

    it('keeps all five regions hidden while a strip is selected, revealing them only during its drag', () => {
      renderEditor();
      const stageNode = [...testState.instances].reverse().find((i) => i.container);
      const vis = (region) => zoneInstance(`snap-zone-${region}`).visible;

      latestInstance('strip-rect-map-1').emit('click'); // select the strip
      // A selected-but-still strip must not wash the container rect — the
      // old static all-five affordance painted the whole footprint (read as
      // a full-rect highlight + a dashed inner rect). All stay hidden.
      ['top', 'bottom', 'left', 'right', 'centre'].forEach((r) => expect(vis(r)).toHaveBeenLastCalledWith(false));

      const strip = latestInstance('strip-rect-map-1');
      strip.emit('dragstart'); // the gesture reveals the zones
      expect(vis('top')).toHaveBeenLastCalledWith(true); // fixture centre is in the top band
      ['bottom', 'left', 'right', 'centre'].forEach((r) => expect(vis(r)).toHaveBeenLastCalledWith(false));

      strip.emit('dragend'); // release commits; the gesture is over
      ['top', 'bottom', 'left', 'right', 'centre'].forEach((r) => expect(vis(r)).toHaveBeenLastCalledWith(false));

      stageNode.emit('click', { target: stageNode }); // click away
      ['top', 'bottom', 'left', 'right', 'centre'].forEach((r) => expect(vis(r)).toHaveBeenLastCalledWith(false));
    });

    it('lights only the region the strip occupies during an unselected drag (edge, then centre), hiding all on release', () => {
      renderEditor();
      const strip = latestInstance('strip-rect-map-1');
      const vis = (region) => zoneInstance(`snap-zone-${region}`).visible;

      strip.emit('dragstart');
      // The fixture strip's centre starts inside the TOP band.
      expect(vis('top')).toHaveBeenLastCalledWith(true);
      ['bottom', 'left', 'right', 'centre'].forEach((r) => expect(vis(r)).toHaveBeenLastCalledWith(false));

      strip.x(250);
      strip.y(143);
      strip.emit('dragmove');
      // Its centre is now in the middle of the ghost — the central free square.
      expect(vis('centre')).toHaveBeenLastCalledWith(true);
      ['top', 'bottom', 'left', 'right'].forEach((r) => expect(vis(r)).toHaveBeenLastCalledWith(false));

      strip.emit('dragend');
      // An unselected strip's gesture is over — nothing stays lit.
      ['top', 'bottom', 'left', 'right', 'centre'].forEach((r) => expect(vis(r)).toHaveBeenLastCalledWith(false));
    });

    it('lights the central square for a full-length strip whose centre is in the square (body spanning the walls)', () => {
      // A strip as wide as the container: its two spanning walls are flush
      // (distance 0, within the overhang tolerance), so the centre rule
      // makes the dock decision null — the free-drop fallback (the centre
      // point) lights the central square.
      renderEditor({
        mappings: [
          {
            mapping_uuid: 'map-wide',
            controller_uuid: 'ctrl-1',
            pixel_start: 0,
            pixel_end: 29, // 30 x 10mm = 300mm — the container's full width
            pixel_pitch_mm: 10,
            strip_width_mm: 12,
            mount_offset_x: 0,
            mount_offset_y: 0,
            position: 'custom',
            layout: 'horizontal',
          },
        ],
      });
      const strip = latestInstance('strip-rect-map-wide');
      const ghost = latestInstance('container-ghost');
      const vis = (region) => zoneInstance(`snap-zone-${region}`).visible;

      strip.x(ghost.x() + ghost.width() / 2 - strip.width() / 2);
      strip.y(ghost.y() + ghost.height() / 2 - strip.height() / 2);
      strip.emit('dragstart');

      expect(vis('centre')).toHaveBeenLastCalledWith(true);
      ['top', 'bottom', 'left', 'right'].forEach((r) => expect(vis(r)).toHaveBeenLastCalledWith(false));
    });

    it('lights the decision edge (not the square) when a short strip\'s body is in a band and its centre is in the square', () => {
      renderEditor();
      const strip = latestInstance('strip-rect-map-1');
      const ghost = latestInstance('container-ghost');
      const vis = (region) => zoneInstance(`snap-zone-${region}`).visible;
      // Centre 14px inside the square's left edge, so the ~94px-wide body's
      // left end still reaches into the left band — a genuine pull, so the
      // decision (left) beats the centre region (square) in the union: the
      // lit zone tracks the dock, never the free zone.
      const cx = ghost.x() + 0.2 * ghost.width() + 14;
      const cy = ghost.y() + ghost.height() / 2;
      strip.x(cx - strip.width() / 2);
      strip.y(cy - strip.height() / 2);
      strip.emit('dragstart');

      expect(vis('left')).toHaveBeenLastCalledWith(true);
      ['top', 'bottom', 'right', 'centre'].forEach((r) => expect(vis(r)).toHaveBeenLastCalledWith(false));
    });

    it('falls back to the decision edge zone when the strip\'s centre is outside the ghost', () => {
      renderEditor();
      const strip = latestInstance('strip-rect-map-1');
      const ghost = latestInstance('container-ghost');
      const vis = (region) => zoneInstance(`snap-zone-${region}`).visible;
      // Straddling the right wall (right edge 60px past, left edge still
      // inside): the centre is outside the ghost (it owns no zone) and the
      // body has crossed the wall, so the crossing decision's edge takes over
      // the highlight.
      strip.x(ghost.x() + ghost.width() + 60 - strip.width());
      strip.y(ghost.y() + ghost.height() / 2 - strip.height() / 2);
      strip.emit('dragstart');

      expect(vis('right')).toHaveBeenLastCalledWith(true);
      ['top', 'bottom', 'left', 'centre'].forEach((r) => expect(vis(r)).toHaveBeenLastCalledWith(false));
    });

    it('lights the crossing edge (union) when a same-size strip\'s body is past a wall while its centre is in another band', () => {
      // The union, not centre-first: a full-width strip whose body has
      // crossed the right wall lights the RIGHT zone (the decision's edge —
      // in lockstep with the landing ghost) even though its centre still
      // sits in the top band. (The old centre-first union lit 'top' here,
      // the lag the user reported.)
      renderEditor({
        container: {
          container_uuid: 'c3',
          display_label: 'C-3',
          width: 300,
          height: 300,
          depth: 150,
        },
        mappings: [
          {
            mapping_uuid: 'map-wide2',
            controller_uuid: 'ctrl-1',
            pixel_start: 0,
            pixel_end: 29, // 30 x 10mm = 300mm — the container's full width
            pixel_pitch_mm: 10,
            strip_width_mm: 12,
            mount_offset_x: 0,
            mount_offset_y: 0,
            position: 'top',
            layout: 'horizontal-lefttoright',
          },
        ],
      });
      const strip = latestInstance('strip-rect-map-wide2');
      const ghost = latestInstance('container-ghost');
      const vis = (region) => zoneInstance(`snap-zone-${region}`).visible;
      // Body 30px PAST the right wall, top edge 10px below the top wall:
      // the centre (top band) owns the 'top' zone, but the crossing
      // decision's edge takes priority in the union.
      strip.x(ghost.x() + ghost.width() + 30 - strip.width());
      strip.y(ghost.y() + 10);
      strip.emit('dragstart');

      expect(vis('right')).toHaveBeenLastCalledWith(true);
      ['top', 'bottom', 'left', 'centre'].forEach((r) => expect(vis(r)).toHaveBeenLastCalledWith(false));
    });
  });

  describe('LED strip physical anchoring (strips follow the ghost, not the virtual frame)', () => {
    it('centres a docked strip on the physical rect, not the adjusted (narrower) frame', () => {
      renderEditor({
        container: {
          container_uuid: 'adj-strip-1',
          display_label: 'A-9',
          width: 300,
          height: 200,
          depth: 150,
          adjusted_width_mm: 200, // narrower than the physical footprint
          adjusted_height_mm: 150,
        },
        mappings: [
          {
            mapping_uuid: 'map-dock',
            controller_uuid: 'ctrl-1',
            pixel_start: 0,
            pixel_end: 9,
            pixel_pitch_mm: 10,
            strip_width_mm: 12,
            mount_offset_x: 0,
            mount_offset_y: 0,
            position: 'bottom',
            layout: 'horizontal',
          },
        ],
      });

      const ghost = latestInstance('container-ghost');
      const frame = latestInstance('container-rect');
      const strip = latestInstance('strip-rect-map-dock');

      // The frame has shrunk, so ghost and frame no longer coincide
      expect(frame.width()).toBeLessThan(ghost.width());

      // The strip docks flush with the ghost's bottom edge and is
      // horizontally centred on the PHYSICAL rect
      expect(strip.y() + strip.height()).toBeCloseTo(ghost.y() + ghost.height(), 6);
      expect(strip.x() + strip.width() / 2).toBeCloseTo(ghost.x() + ghost.width() / 2, 1);
    });

    it('derives a custom-offset strip from the physical rect origin when the frame is moved', () => {
      // Default mapping: position 'custom', 10 mm mount offsets
      renderEditor({
        container: {
          container_uuid: 'adj-strip-2',
          display_label: 'A-9',
          width: 300,
          height: 200,
          depth: 150,
          adjusted_width_mm: 200,
          adjusted_height_mm: 150,
          adjusted_x_mm: 40, // the frame no longer sits on the ghost origin
        },
      });

      const ghost = latestInstance('container-ghost');
      const frame = latestInstance('container-rect');
      const strip = latestInstance('strip-rect-map-1');
      const pxPerMm = ghost.width() / 300;

      expect(frame.x()).toBeCloseTo(ghost.x() + 40 * pxPerMm);
      // Offsets apply to the PHYSICAL rect's top-left, not the frame's
      expect(strip.x()).toBeCloseTo(ghost.x() + 10 * pxPerMm);
      expect(strip.y()).toBeCloseTo(ghost.y() + 10 * pxPerMm);
    });
  });

  describe('Book spines', () => {
    it('draws a bottom-aligned rect per book, group centred, in updated_at order', () => {
      renderEditor({ books: stackBooks });

      const cRect = latestInstance('container-rect');
      const pxPerMm = cRect.width() / 300; // the container is 300mm wide
      const bottom = cRect.y() + cRect.height();

      const b2 = latestInstance('book-rect-book-2');
      const b1 = latestInstance('book-rect-book-1');
      expect(b1).not.toBeNull();
      expect(b2).not.toBeNull();

      // Width from spine_depth (mm -> px)
      expect(b2.width()).toBeCloseTo(20 * pxPerMm); // 20mm
      expect(b1.width()).toBeCloseTo(30 * pxPerMm); // 30mm

      // Height from spine_length, clamped to the container
      expect(b2.height()).toBeCloseTo(180 * pxPerMm); // 180mm
      expect(b1.height()).toBeCloseTo(cRect.height()); // 250mm clamped to the 200mm container

      // Bottom-aligned to the container's bottom edge
      expect(b2.y() + b2.height()).toBeCloseTo(bottom);
      expect(b1.y() + b1.height()).toBeCloseTo(bottom);

      // Stack order: earlier updated_at (book-2) sits left of book-1, 2px gap
      expect(b2.x()).toBeLessThan(b1.x());
      expect(b1.x() - (b2.x() + b2.width())).toBe(2);

      // Group horizontally centred inside the container
      const totalW = 20 * pxPerMm + 30 * pxPerMm + 2;
      expect(b2.x()).toBeCloseTo(cRect.x() + (cRect.width() - totalW) / 2);
    });

    it('draws books that are not checked in (or missing) at 50% opacity', () => {
      renderEditor({
        books: [
          { ...stackBooks[0], is_checked_in: false },
          { ...stackBooks[1], is_missing: true },
        ],
      });
      expect(latestInstance('book-rect-book-1').opacity()).toBe(0.5);
      expect(latestInstance('book-rect-book-2').opacity()).toBe(0.5);
    });

    it('fills spines from the backend spine_colour, adjusted for the active scheme', () => {
      const books = [
        { book_uuid: 'spine-1', title: 'Coloured', is_checked_in: true, spine_colour: '#808080' },
        { book_uuid: 'spine-2', title: 'No Colour', is_checked_in: true },
      ];
      renderEditor({ books });

      // jsdom has no data-theme → dark scheme: B 50.2 × 0.6 → 30 → #4d4d4d
      // (the Konva mock records fill as a plain config property)
      const coloured = latestInstance('book-rect-spine-1');
      expect(coloured.fill).toBe('#4d4d4d');
      expect(latestInstance('book-text-spine-1').fill).toBe('#ffffff');

      // No spine_colour → neutral fallback gray (token unresolved in jsdom)
      const plain = latestInstance('book-rect-spine-2');
      expect(plain.fill).toBe('#6b7280');
      expect(latestInstance('book-text-spine-2').fill).toBe('#ffffff');
    });

    it('switches spine palette with the active colour scheme', () => {
      document.documentElement.setAttribute('data-theme', 'light');
      try {
        renderEditor({
          books: [
            { book_uuid: 'spine-3', title: 'Coloured', is_checked_in: true, spine_colour: '#808080' },
          ],
        });
        // light scheme: B 50.2 × 1.66 → 80 → #cccccc with black text
        expect(latestInstance('book-rect-spine-3').fill).toBe('#cccccc');
        expect(latestInstance('book-text-spine-3').fill).toBe('#000000');
      } finally {
        document.documentElement.removeAttribute('data-theme');
      }
    });

    it('re-renders the spines live when the theme flips while the canvas is open', async () => {
      renderEditor({
        books: [
          { book_uuid: 'spine-4', title: 'Coloured', is_checked_in: true, spine_colour: '#808080' },
        ],
      });
      // dark scheme (jsdom has no data-theme): B 50.2 × 0.6 → 30 → #4d4d4d
      expect(latestInstance('book-rect-spine-4').fill).toBe('#4d4d4d');
      expect(latestInstance('book-text-spine-4').fill).toBe('#ffffff');

      // Flip the theme the way the app does — the attribute first (what the
      // colour helpers read), then the store (what re-triggers the redraw).
      document.documentElement.setAttribute('data-theme', 'light');
      theme.set('light');
      try {
        await new Promise((r) => setTimeout(r, 50)); // let the $effect flush
        // light scheme: B 50.2 × 1.66 → 80 → #cccccc with black text
        expect(latestInstance('book-rect-spine-4').fill).toBe('#cccccc');
        expect(latestInstance('book-text-spine-4').fill).toBe('#000000');
      } finally {
        document.documentElement.removeAttribute('data-theme');
        theme.set('dark');
      }
    });

    it('uses placeholder dimensions when a book has no recorded size', () => {
      renderEditor({
        books: [{ book_uuid: 'book-x', title: 'No Dims', is_checked_in: true, is_missing: false }],
      });
      const cRect = latestInstance('container-rect');
      const pxPerMm = cRect.width() / 300;
      const rect = latestInstance('book-rect-book-x');
      expect(rect.width()).toBeCloseTo(15 * pxPerMm); // 15mm placeholder depth
      expect(rect.height()).toBeCloseTo(cRect.height()); // 200mm placeholder = container height
      expect(rect.y() + rect.height()).toBeCloseTo(cRect.y() + cRect.height());
    });

    it('draws the title rotated 90° CCW on desktop-sized canvases', () => {
      renderEditor({ books: stackBooks });
      const text = latestInstance('book-text-book-1');
      expect(text).not.toBeNull();
      expect(text.text).toBe('Alpha');
      expect(text.rotation()).toBe(-90);
      expect(text.ellipsis).toBe(true);
    });

    it('centres the rotated title on the spine rect', () => {
      renderEditor({ books: stackBooks });
      const rect = latestInstance('book-rect-book-1');
      const text = latestInstance('book-text-book-1');
      expect(rect).not.toBeNull();
      expect(text).not.toBeNull();
      // Konva 10 rotates about the node origin (top-left). After -90° the
      // box (text.width() tall, lineH wide) occupies [x, x+lineH] ×
      // [y-w, y] around the origin, so the origin must sit at the rect
      // centre + half extents for the band to be centred on the rect.
      // (The Konva mock reports no measured height; the component falls
      // back to BOOK_FONT_SIZE — keep the 16 in sync with the component.)
      const lineH = text.height() || 16;
      expect(text.x()).toBeCloseTo(rect.x() + rect.width() / 2 - lineH / 2);
      // Shifted up TITLE_BAND_CLEAR_PX (keep the 8 in sync with the
      // component) so the bottom edge clears the reserved status band.
      expect(text.y()).toBeCloseTo(rect.y() + rect.height() / 2 + text.width() / 2 - 8);
      // align centres short titles within the box (vertical after rotation)
      expect(text.align).toBe('center');
      // wrap:'none' is required for the ellipsis to truncate (otherwise an
      // overflowing title wraps to a second band beside the spine)
      expect(text.wrap).toBe('none');
    });

    it('calls onBookClick when a book rect is clicked', () => {
      const { onBookClick } = renderEditor({ books: stackBooks });
      const rect = latestInstance('book-rect-book-1');
      rect.emit('click');
      expect(onBookClick).toHaveBeenCalledTimes(1);
      expect(onBookClick).toHaveBeenCalledWith(stackBooks[0]);
    });

    it('does not attach a click handler to book rects in readonly mode', () => {
      renderEditor({ books: stackBooks, readonly: true });
      const rect = latestInstance('book-rect-book-1');
      expect(rect.__handlers()['click']).toBeUndefined();
    });

    it('draws nothing when the books list is empty', () => {
      renderEditor();
      expect(latestInstance('book-rect-book-1')).toBeNull();
    });

    it('uses a hover callout instead of spine text on compact canvases', () => {
      Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
        configurable: true,
        get: () => 350,
      });
      renderEditor({ books: stackBooks });

      // No per-spine text nodes in compact mode
      expect(latestInstance('book-text-book-1')).toBeNull();

      // Hovering the book shows a callout containing the title
      const rect = latestInstance('book-rect-book-1');
      rect.emit('mouseenter');
      const callout = latestInstance('book-callout-book-1');
      expect(callout).not.toBeNull();
      const texts = callout.children.filter((c) => c.text);
      expect(texts.some((t) => t.text === 'Alpha')).toBe(true);

      // Leaving hides the callout again
      rect.emit('mouseleave');
      expect(callout.destroyed).toBe(true);
    });
  });

  describe('Spine status indicator', () => {
    // Geometry for book-1: clamped to the container height, so the indicator
    // sits in the 20px bottom band with a 3px inset (14px tall).
    it('draws a red, 100%-opacity indicator for a missing book', () => {
      renderEditor({
        books: [
          { ...stackBooks[0], is_missing: true, is_checked_in: false },
          { ...stackBooks[1] },
        ],
      });
      const rect = latestInstance('book-rect-book-1');
      const ind = latestInstance('book-status-book-1');
      expect(ind).not.toBeNull();
      expect(ind.fill).toBe('#BF0000');
      expect(ind.opacity()).toBe(1);
      expect(ind.listening).toBe(false);
      // The book rect itself is faded — only the indicator is 100%
      expect(rect.opacity()).toBe(0.5);

      // 3px inset from left/right/bottom of the spine rect, ~14px tall
      const h = rect.height();
      expect(ind.width()).toBeCloseTo(rect.width() - 6);
      expect(ind.height()).toBeCloseTo(14);
      expect(ind.x()).toBeCloseTo(rect.x() + 3);
      expect(ind.y()).toBeCloseTo(rect.y() + h - 3 - 14);
      expect(ind.cornerRadius).toBe(3);

      // The clean book draws no indicator at all
      expect(latestInstance('book-status-book-2')).toBeNull();
    });

    it('draws an orange indicator for a fit-override book', () => {
      renderEditor({ books: [{ ...stackBooks[0], fit_override: true }] });
      const ind = latestInstance('book-status-book-1');
      expect(ind).not.toBeNull();
      expect(ind.fill).toBe('#BF5000');
    });

    it('draws no indicator for a clean, checked-in book', () => {
      renderEditor({ books: stackBooks });
      expect(latestInstance('book-status-book-1')).toBeNull();
      expect(latestInstance('book-status-book-2')).toBeNull();
    });

    it('skips the indicator when the spine rect is too short to host the band', () => {
      // 10mm spine ≈ 9px — below the 26px minimum (band + inset)
      renderEditor({
        books: [{ ...stackBooks[0], spine_length: 10, is_missing: true }],
      });
      expect(latestInstance('book-status-book-1')).toBeNull();
    });

    it('reserves the status band in the title layout', () => {
      renderEditor({ books: stackBooks });
      const rect = latestInstance('book-rect-book-1');
      const text = latestInstance('book-text-book-1');
      // availH = hPx - 6 (top inset) - 20 (status band)
      expect(text.width()).toBeCloseTo(rect.height() - 6 - 20);
    });

    it('draws the indicator in compact mode (no per-spine text)', () => {
      Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
        configurable: true,
        get: () => 350,
      });
      renderEditor({ books: [{ ...stackBooks[0], fit_override: true }] });
      const ind = latestInstance('book-status-book-1');
      expect(ind).not.toBeNull();
      expect(ind.fill).toBe('#BF5000');
    });

    it('turns the indicator yellow while the locate animation is active, then reverts', async () => {
      renderEditor({
        books: [{ ...stackBooks[0], is_missing: true, is_checked_in: false }],
      });
      expect(latestInstance('book-status-book-1').fill).toBe('#BF0000');

      window.dispatchEvent(
        new CustomEvent('led-highlight-active', {
          detail: { container_uuid: 'container-uuid-123', duration: 10 },
        })
      );
      await vi.waitFor(() => {
        expect(latestInstance('book-status-book-1').fill).toBe('#FFD500');
      });
      // The spine rect itself never changes colour — only the indicator
      expect(latestInstance('book-rect-book-1').fill).toBe('#6b7280');

      window.dispatchEvent(
        new CustomEvent('led-highlight-done', {
          detail: { container_uuid: 'container-uuid-123' },
        })
      );
      await vi.waitFor(() => {
        expect(latestInstance('book-status-book-1').fill).toBe('#BF0000');
      });
    });

    it('ignores highlight events targeted at other containers', () => {
      renderEditor({ books: [{ ...stackBooks[0], fit_override: true }] });
      window.dispatchEvent(
        new CustomEvent('led-highlight-active', {
          detail: { container_uuid: 'some-other-container' },
        })
      );
      expect(latestInstance('book-status-book-1').fill).toBe('#BF5000');
    });
  });

  describe('WLED settings colours & locate highlight', () => {
    it('drives the status indicator from the persisted WLED settings', async () => {
      getSettings.mockResolvedValue({
        success: true,
        data: {
          wled: { color_locate: '#123456', color_missing: '#224466', color_override: '#336699' },
        },
      });
      renderEditor({
        books: [{ ...stackBooks[0], is_missing: true, is_checked_in: false }],
      });

      // The settings fetch resolves after the initial render; the indicator
      // re-renders with the DB colour once it lands.
      await vi.waitFor(() => {
        expect(latestInstance('book-status-book-1').fill).toBe('#224466');
      });
    });

    it('updates the indicator colours live on wled-settings-updated', async () => {
      renderEditor({ books: [{ ...stackBooks[0], fit_override: true }] });
      // Token fallback until the (empty) settings fetch resolves
      await vi.waitFor(() => {
        expect(latestInstance('book-status-book-1').fill).toBe('#BF5000');
      });

      // The backend broadcasts the raw wled map on settings saves
      window.dispatchEvent(
        new CustomEvent('wled-settings-updated', {
          detail: { color_locate: '#123456', color_missing: '#224466', color_override: '#ABCD23' },
        })
      );
      await vi.waitFor(() => {
        expect(latestInstance('book-status-book-1').fill).toBe('#ABCD23');
      });
    });

    it('glows the container outline and LED strips in the locate colour while locating, then reverts', async () => {
      renderEditor({ books: [] });
      expect(latestInstance('container-rect').stroke).toBe('#4a90d9');
      expect(latestInstance('strip-rect-map-1').fill).toBe('#ffffff');

      window.dispatchEvent(
        new CustomEvent('led-highlight-active', {
          detail: { container_uuid: 'container-uuid-123', duration: 10 },
        })
      );
      await vi.waitFor(() => {
        // Token-fallback locate colour (#FFD500 — the re-aligned default)
        expect(latestInstance('container-rect').stroke).toBe('#FFD500');
        expect(latestInstance('strip-rect-map-1').fill).toBe('#FFD500');
      });

      window.dispatchEvent(
        new CustomEvent('led-highlight-done', {
          detail: { container_uuid: 'container-uuid-123' },
        })
      );
      await vi.waitFor(() => {
        expect(latestInstance('container-rect').stroke).toBe('#4a90d9');
        expect(latestInstance('strip-rect-map-1').fill).toBe('#ffffff');
      });
    });

    it('re-lights on mount when a locate is already in flight (locate-state seed)', async () => {
      // A locate begun while this canvas was unmounted (e.g. from the Books
      // page): the registry still holds it, so the canvas must re-light.
      getWLEDLocateState.mockResolvedValue({
        success: true,
        data: [
          {
            container_uuid: 'container-uuid-123',
            color_hex: '#FFD500',
            started_at: new Date().toISOString(),
            expires_at: new Date(Date.now() + 30000).toISOString(),
          },
        ],
      });
      renderEditor({ books: [] });
      expect(latestInstance('container-rect').stroke).toBe('#4a90d9');

      await vi.waitFor(() => {
        expect(latestInstance('container-rect').stroke).toBe('#FFD500');
        expect(latestInstance('strip-rect-map-1').fill).toBe('#FFD500');
      });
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
      renderEditor({ books: [] });
      await new Promise((r) => setTimeout(r, 50)); // let the seed fetch land
      expect(latestInstance('container-rect').stroke).toBe('#4a90d9');
    });

    it('self-clears a seeded highlight when its expiry passes (no done event)', async () => {
      // expires_at is near: the seed lights the rect, then the bounded safety
      // timer (expires_at + 2 s margin) must turn the glow off on its own —
      // the lost led_highlight_done case.
      getWLEDLocateState.mockResolvedValue({
        success: true,
        data: [
          {
            container_uuid: 'container-uuid-123',
            color_hex: '#FFD500',
            started_at: new Date().toISOString(),
            expires_at: new Date(Date.now() + 800).toISOString(),
          },
        ],
      });
      renderEditor({ books: [] });

      await vi.waitFor(() => {
        expect(latestInstance('container-rect').stroke).toBe('#FFD500');
      });
      await vi.waitFor(
        () => {
          expect(latestInstance('container-rect').stroke).toBe('#4a90d9');
        },
        { timeout: 8000 }
      );
    });
  });

  describe('Container dual-rect editing (physical ghost + virtual frame)', () => {
    // The single Konva.Transformer the component owns — identifiable by its
    // boundBoxFunc config property (no other node type has one).
    function transformerInstance() {
      return [...testState.instances].reverse().find((i) => typeof i.boundBoxFunc === 'function');
    }

    function stageInstance() {
      return [...testState.instances].reverse().find((i) => i.container);
    }

    it('draws a 50%-blue physical ghost beneath the virtual frame (coincident when unadjusted)', () => {
      renderEditor();
      const ghost = latestInstance('container-ghost');
      const frame = latestInstance('container-rect');
      expect(ghost).not.toBeNull();
      expect(ghost.fill).toBe('rgba(74, 144, 217, 0.5)');
      expect(ghost.listening).toBe(false);
      // Unadjusted: the frame coincides exactly with the physical footprint
      expect(frame.x()).toBeCloseTo(ghost.x());
      expect(frame.y()).toBeCloseTo(ghost.y());
      expect(frame.width()).toBeCloseTo(ghost.width());
      expect(frame.height()).toBeCloseTo(ghost.height());
    });

    it('keeps the orange tint hidden when unadjusted, and eases it in when adjusted', async () => {
      renderEditor();
      const unadjustedTint = latestInstance('container-tint');
      expect(unadjustedTint).not.toBeNull();
      expect(unadjustedTint.listening).toBe(false);
      expect(unadjustedTint.opacity()).toBe(0);

      renderEditor({
        container: {
          container_uuid: 'adj-1',
          display_label: 'A-9',
          width: 300,
          height: 200,
          depth: 150,
          adjusted_width_mm: 200,
          adjusted_height_mm: 150,
        },
      });
      const tint = latestInstance('container-tint');
      const frame = latestInstance('container-rect');
      const ghost = latestInstance('container-ghost');
      const pxPerMm = ghost.width() / 300;
      // The frame shrinks to the adjusted size, floor-anchored (bottom-left):
      // the bottom edge stays on the ghost's floor, so the top moves down.
      expect(frame.width()).toBeCloseTo(200 * pxPerMm);
      expect(frame.height()).toBeCloseTo(150 * pxPerMm);
      expect(frame.x()).toBeCloseTo(ghost.x());
      expect(frame.y() + frame.height()).toBeCloseTo(ghost.y() + ghost.height());
      // The tint eases in over ~0.5 s (vitest's jsdom runs a live rAF loop)
      await vi.waitFor(() => {
        expect(tint.opacity()).toBe(1);
      }, { timeout: 2000 });
    });

    it('clamps the virtual frame strictly inside the physical ghost', () => {
      // Adjusted size larger than the physical footprint → drawn clamped to it
      renderEditor({
        container: {
          container_uuid: 'big-1',
          display_label: 'A-9',
          width: 300,
          height: 200,
          depth: 150,
          adjusted_width_mm: 500,
          adjusted_height_mm: 400,
          adjusted_x_mm: 200,
          adjusted_y_mm: 100,
        },
      });
      const ghost = latestInstance('container-ghost');
      const frame = latestInstance('container-rect');
      expect(frame.width()).toBeCloseTo(ghost.width());
      expect(frame.height()).toBeCloseTo(ghost.height());
      expect(frame.x()).toBeCloseTo(ghost.x());
      expect(frame.y()).toBeCloseTo(ghost.y());
    });

    it('applies the persisted virtual offset, clamped to the ghost', () => {
      renderEditor({
        container: {
          container_uuid: 'off-1',
          display_label: 'A-9',
          width: 300,
          height: 200,
          depth: 150,
          adjusted_width_mm: 200,
          adjusted_height_mm: 150,
          adjusted_x_mm: 50,
          adjusted_y_mm: 20,
        },
      });
      const ghost = latestInstance('container-ghost');
      const frame = latestInstance('container-rect');
      const pxPerMm = ghost.width() / 300;
      expect(frame.x()).toBeCloseTo(ghost.x() + 50 * pxPerMm);
      // Floor-anchored: adjusted_y_mm is a LIFT from the ghost's floor, so the
      // frame's bottom edge sits 20mm above the ghost's floor.
      expect(frame.y() + frame.height()).toBeCloseTo(ghost.y() + ghost.height() - 20 * pxPerMm);
    });

    it('renders the frame inert (display-only) without onContainerChange — the wizard preview', () => {
      renderEditor(); // no onContainerChange
      const frame = latestInstance('container-rect');
      expect(frame.draggable).toBe(false);
      expect(frame.__handlers()['click']).toBeUndefined();
      expect(frame.__handlers()['dragend']).toBeUndefined();
    });

    it('selects the container on click: white transformer on the frame + mm tooltip', async () => {
      renderEditor({ onContainerChange: vi.fn() });
      const t = transformerInstance();
      const preClickFrame = latestInstance('container-rect');
      preClickFrame.emit('click', { cancelBubble: false });

      // The render rebuilds the frame; the transformer re-attaches to the new one
      const frame = latestInstance('container-rect');
      expect(frame).not.toBe(preClickFrame);
      expect(t.nodes).toHaveBeenLastCalledWith([frame]);
      expect(t.borderStroke).toBe('#ffffff');
      await vi.waitFor(() => expect(t.visible).toHaveBeenCalledWith(true));

      const tip = latestInstance('container-tip');
      expect(tip).not.toBeNull();
      expect(tip.text).toBe('300 × 200 mm');
      expect(tip.listening).toBe(false);
    });

    it('deselects the container (hides transformer + tooltip) when clicking empty canvas space', async () => {
      renderEditor({ onContainerChange: vi.fn() });
      const t = transformerInstance();
      const preClickFrame = latestInstance('container-rect');
      preClickFrame.emit('click', { cancelBubble: false });
      const frame = latestInstance('container-rect');
      const tip = latestInstance('container-tip');
      expect(t.nodes).toHaveBeenLastCalledWith([frame]);

      // Click on the stage itself (the click-away path)
      const stageNode = stageInstance();
      stageNode.emit('click', { target: stageNode });

      expect(t.nodes).toHaveBeenLastCalledWith([]);
      expect(t.visible).toHaveBeenLastCalledWith(false);
      expect(tip.destroyed).toBe(true);
    });

    it('commits a frame transform: clamps inside the ghost, mutates the container, emits mm values', () => {
      const c = {
        container_uuid: 'tr-1',
        display_label: 'A-9',
        width: 300,
        height: 200,
        depth: 150,
      };
      const onContainerChange = vi.fn();
      renderEditor({ container: c, onContainerChange });

      const ghost = latestInstance('container-ghost');
      const frame = latestInstance('container-rect');
      const t = transformerInstance();

      // Simulate a resize-drag to half the ghost size, offset to the lower right
      frame.x(ghost.x() + ghost.width() / 4);
      frame.y(ghost.y() + ghost.height() / 4);
      frame.width(ghost.width() / 2);
      frame.height(ghost.height() / 2);
      t.nodes = vi.fn(() => [frame]);
      t.emit('transformend');

      expect(onContainerChange).toHaveBeenCalledWith({
        adjustedWidthMM: 150,
        adjustedHeightMM: 100,
        adjustedXMM: 75,
        adjustedYMM: 50,
      });
      // The shared container object is updated in place
      expect(c.adjusted_width_mm).toBe(150);
      expect(c.adjusted_height_mm).toBe(100);
      expect(c.adjusted_x_mm).toBe(75);
      expect(c.adjusted_y_mm).toBe(50);
    });

    it('does not emit onContainerChange when a transform results in no mm change', () => {
      // Explicitly adjusted to exactly the physical size, zero offset — a
      // sub-mm nudge rounds back to the same values
      const onContainerChange = vi.fn();
      renderEditor({
        container: {
          container_uuid: 'noop-1',
          display_label: 'A-9',
          width: 300,
          height: 200,
          depth: 150,
          adjusted_width_mm: 300,
          adjusted_height_mm: 200,
        },
        onContainerChange,
      });
      const frame = latestInstance('container-rect');
      const t = transformerInstance();
      frame.x(frame.x() + 0.1);
      frame.width(frame.width() + 0.1);
      t.nodes = vi.fn(() => [frame]);
      t.emit('transformend');
      expect(onContainerChange).not.toHaveBeenCalled();
    });

    it('re-renders the frame from the container when its reference changes (refreshContainer contract)', async () => {
      const c = {
        container_uuid: 'rf-1',
        display_label: 'A-9',
        width: 300,
        height: 200,
        depth: 150,
      };
      const { rerender } = renderEditor({ container: c });

      // The modal mutates the shared container object in place after a
      // save/reset, then calls the canvas's public refreshContainer() to force
      // a re-render — in-place mutations don't re-trigger Svelte 5 $effects.
      // @testing-library/svelte v4 wraps the function component in a legacy
      // SvelteComponent that doesn't expose refreshContainer(), so we exercise
      // the same renderAll() geometry path via a reference change that carries
      // the mutated values (a fresh object re-triggers the $effect).
      c.adjusted_width_mm = 200;
      c.adjusted_height_mm = 150;
      await rerender({ container: { ...c } });

      const ghost = latestInstance('container-ghost');
      const frame = latestInstance('container-rect');
      const pxPerMm = ghost.width() / 300;
      expect(frame.width()).toBeCloseTo(200 * pxPerMm);
      expect(frame.height()).toBeCloseTo(150 * pxPerMm);
    });
  });

  describe('Span ghost subdivision (covered cells)', () => {
    // The span-heal regression shape (post-heal): C-5 spans 2×2
    // (600×600mm) over three 300×300 records.
    const spanContainer = {
      container_uuid: 'span-uuid-1',
      display_label: 'C-5',
      width: 600,
      height: 600,
      depth: 300,
      span_rows: 2,
      span_cols: 2,
    };
    const covered = [
      { row: 0, col: 1, label: 'C-6', w: 300, h: 300 },
      { row: 1, col: 0, label: 'C-7', w: 300, h: 300 },
      { row: 1, col: 1, label: 'C-8', w: 300, h: 300 },
    ];

    // renderAll re-runs within a test (settings fetches resolve post-mount),
    // so count the CURRENT group's children — never the global instance list
    // (the mock retains destroyed nodes; group.destroy() doesn't propagate).
    function currentLines() {
      const group = latestInstance('span-ghost');
      return (group ? group.children : []).filter((c) => c.name === 'span-ghost-line');
    }
    function currentLabels() {
      const group = latestInstance('span-ghost');
      return (group ? group.children : []).filter((c) => c.name === 'span-ghost-label');
    }

    it('subdivides the physical footprint: one line per internal boundary + one label per covered cell', () => {
      renderEditor({ container: spanContainer, coveredCells: covered });

      const ghost = latestInstance('span-ghost');
      expect(ghost).not.toBeNull();
      expect(ghost.listening).toBe(false);

      // Anchored to the physical (ghost) rect — not the virtual frame.
      const physical = latestInstance('container-ghost');
      expect(ghost.x()).toBeCloseTo(physical.x());
      expect(ghost.y()).toBeCloseTo(physical.y());
      expect(ghost.width()).toBeCloseTo(physical.width());
      expect(ghost.height()).toBeCloseTo(physical.height());

      // 2×2 grid → 1 vertical + 1 horizontal internal boundary.
      const lines = currentLines();
      expect(lines).toHaveLength(2);
      for (const line of lines) {
        expect(line.strokeWidth).toBe(1);
        expect(line.listening).toBe(false);
      }

      // The three absorbed cells, labelled, non-interactive.
      const labels = currentLabels();
      expect(labels.map((l) => l.text).sort()).toEqual(['C-6', 'C-7', 'C-8']);
      for (const label of labels) {
        expect(label.listening).toBe(false);
        expect(label.align).toBe('center');
      }
    });

    it('omits the subdivision entirely for a 1×1 container', () => {
      renderEditor(); // default container: no span fields → 1×1
      expect(latestInstance('span-ghost')).toBeNull();
      expect(testState.instances.filter((i) => i.name === 'span-ghost-line')).toHaveLength(0);
      expect(testState.instances.filter((i) => i.name === 'span-ghost-label')).toHaveLength(0);
    });

    it('still draws the boundary lines (even share) for a span with no covered records (wizard span)', () => {
      renderEditor({ container: { ...spanContainer }, coveredCells: [] });
      expect(currentLines()).toHaveLength(2); // even share: 1 vertical + 1 horizontal
      expect(currentLabels()).toHaveLength(0);
    });

    it('draws sc−1 + sr−1 lines, oriented per grid axis (1×3 span: two verticals, no horizontals)', () => {
      renderEditor({
        container: { ...spanContainer, width: 900, height: 300, span_rows: 1, span_cols: 3 },
        coveredCells: [
          { row: 0, col: 1, label: 'X-2', w: 300, h: 300 },
          { row: 0, col: 2, label: 'X-3', w: 300, h: 300 },
        ],
      });
      const lines = currentLines();
      expect(lines).toHaveLength(2);
      // Both boundaries vertical: the first and third points share an x.
      for (const line of lines) {
        const [x0, , x1] = line.points;
        expect(x0).toBeCloseTo(x1);
      }
    });

    it('normalises the subdivision to tile the ghost (a record a few mm off the union cannot overflow it)', () => {
      // Column 0 has no record → the even share (300mm); the 305mm record
      // would overflow the 600mm ghost unnormalised — the boundary must
      // still land strictly inside, and the line span the full ghost.
      renderEditor({
        container: { ...spanContainer, span_rows: 1, span_cols: 2 },
        coveredCells: [{ row: 0, col: 1, label: 'C-6', w: 305, h: 600 }],
      });
      const ghost = latestInstance('container-ghost');
      const lines = currentLines();
      expect(lines).toHaveLength(1);
      const [x0, y0, x1, y1] = lines[0].points;
      expect(x0).toBeGreaterThan(0);
      expect(x0).toBeLessThan(ghost.width());
      expect(x0).toBeCloseTo(x1); // vertical
      expect(y0).toBeCloseTo(0);
      expect(y1).toBeCloseTo(ghost.height());
    });
  });
});
