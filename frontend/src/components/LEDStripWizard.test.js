import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, fireEvent, waitFor } from '@testing-library/svelte/svelte5';

// jsdom does not implement ResizeObserver, which the hosted ContainerCanvas
// (the summary step) uses for canvas resize.
if (!globalThis.ResizeObserver) {
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
}

// --- Shared Konva mock state (hoisted so the vi.mock factory can reference
// it) — the instance-recording pattern from the ContainerCanvas suite: the
// summary step renders the real ContainerCanvas against a mocked Konva
// (jsdom has no canvas). ---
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
      add(child) { this.children.push(child); return this; },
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
      draw: () => {},
    };
    node.__handlers = () => handlers;
    instances.push(node);
    return node;
  }

  return { instances, makeNode, get activeLayer() { return activeLayer; }, setActiveLayer(l) { activeLayer = l; } };
});

// Mock the API module — every function the wizard's component tree imports:
// the wizard itself, the hosted WLEDIdentifyButton, and the hosted
// ContainerCanvas (the summary step).
vi.mock('../lib/api.js', () => ({
  listLEDControllers: vi.fn(),
  listContainers: vi.fn(),
  getLEDMappingsByContainer: vi.fn(),
  getLEDControllerOutputs: vi.fn(),
  saveOutputRatio: vi.fn(),
  scanNetworkDevices: vi.fn(),
  listLEDMappings: vi.fn(),
  identifyWLEDController: vi.fn(),
  stopIdentifyLEDController: vi.fn(),
  refreshLEDEffectTable: vi.fn(),
  getSettings: vi.fn(),
  getWLEDLocateState: vi.fn(),
}));

import {
  listLEDControllers,
  listContainers,
  getLEDMappingsByContainer,
  getLEDControllerOutputs,
  saveOutputRatio,
  scanNetworkDevices,
  listLEDMappings,
  identifyWLEDController,
  stopIdentifyLEDController,
  getSettings,
  getWLEDLocateState,
} from '../lib/api.js';

// Mock Konva — records every created node instance (see above).
vi.mock('konva', () => {
  const { makeNode } = testState;
  return {
    default: {
      Stage: vi.fn((config) => makeNode(config)),
      Layer: vi.fn(() => {
        const layer = makeNode({ name: 'layer' });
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
        layer.findOne = vi.fn((selector) => {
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

import LEDStripWizard from './LEDStripWizard.svelte';

describe('LEDStripWizard', () => {
  const mockContainer = {
    container_uuid: 'container-uuid-123',
    display_label: 'A-1',
    belongs_to_shelf: 'shelf-1',
    width: 300,
    height: 200,
    depth: 150,
  };

  const mockControllers = [
    { controller_uuid: 'ctrl-1', name: 'Living Room WLED', lan_url: 'http://wled-1.local', connected: true },
    { controller_uuid: 'ctrl-2', name: 'Bedroom WLED', lan_url: 'http://wled-2.local', connected: false },
  ];

  // The per-output shape the outputs endpoint reports: index / label /
  // type / type_name / addressable / pixel_start / pixel_len / ratio / era.
  // `ratio: 3` = the type-30 output's ratio is ALREADY CONFIRMED (the
  // server's join) — so these fixtures describe the 3-step world; the
  // Strip Ratio step tests use a ratio-less variant (the unknown world).
  const OUTPUTS_STRIP_AND_PWM = [
    { index: 0, label: 'Output 1', type: 30, type_name: 'SK6812/WS2814 RGBW', addressable: true, pixel_start: 0, pixel_len: 400, ratio: 3, era: 'modern' },
    { index: 1, label: 'Output 2', type: 41, type_name: 'PWM White', addressable: false, pixel_start: 400, pixel_len: 5, era: 'modern' },
  ];
  const OUTPUTS_TWO_STRIPS = [
    { index: 0, label: 'Output 1', type: 22, type_name: 'WS281x RGB', addressable: true, pixel_start: 0, pixel_len: 100 },
    { index: 1, label: 'Output 2', type: 22, type_name: 'WS281x RGB', addressable: true, pixel_start: 100, pixel_len: 60 },
  ];
  // A strip wired mid-buffer: the range step must not clamp it to 0-255.
  const OUTPUTS_SINGLE_MID = [
    { index: 1, label: 'Output 2', type: 30, type_name: 'SK6812/WS2814 RGBW', addressable: true, pixel_start: 100, pixel_len: 300, ratio: 3, era: 'modern' },
  ];
  // The UNKNOWN world: the same box, but the type-30 output's ratio was
  // never confirmed (ratio 0 — the Strip Ratio step must appear).
  const OUTPUTS_STRIP_AND_PWM_UNKNOWN_RATIO = OUTPUTS_STRIP_AND_PWM.map((o) => ({
    ...o,
    ratio: 0,
  }));
  // A two-STRIP box (the manual-pick flow test): output 0 is 1:1, output 1
  // is the type needing the ratio step.
  const OUTPUTS_TWO_STRIPS_MID_RATIO = [
    { index: 0, label: 'Output 1', type: 22, type_name: 'WS281x RGB', addressable: true, pixel_start: 0, pixel_len: 100, era: 'modern' },
    { index: 1, label: 'Output 2', type: 30, type_name: 'SK6812/WS2814 RGBW', addressable: true, pixel_start: 100, pixel_len: 60, ratio: 0, era: 'modern' },
  ];

  // jsdom reports 0 for clientWidth/Height; give the hosted ContainerCanvas
  // a browser-like size so the summary canvas renders as it would in the app.
  function stubElementSize() {
    Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, get: () => 600 });
    Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, get: () => 260 });
  }

  beforeEach(() => {
    vi.clearAllMocks();

    saveOutputRatio.mockResolvedValue({ success: true, status: 200, data: { controller: {} } });
    listLEDControllers.mockResolvedValue({ success: true, data: mockControllers });
    listContainers.mockResolvedValue({ success: true, data: [] });
    getLEDMappingsByContainer.mockResolvedValue({ success: true, data: [] });
    getLEDControllerOutputs.mockResolvedValue({
      success: true,
      data: { outputs: { name: 'box', outputs: OUTPUTS_STRIP_AND_PWM }, source: 'live' },
    });
    scanNetworkDevices.mockResolvedValue({ success: true });
    listLEDMappings.mockResolvedValue({ success: true, data: [] });
    identifyWLEDController.mockResolvedValue({ success: true, status: 200, data: { duration: 15 } });
    stopIdentifyLEDController.mockResolvedValue({ success: true, status: 200, data: { stopped: false } });
    getSettings.mockResolvedValue({ success: true, data: {} });
    getWLEDLocateState.mockResolvedValue({ success: true, data: [] });
  });

  // Renders with the default outputs fixture, or with a custom one (set
  // BEFORE render so the preselected controller's load consumes it).
  function renderWizard(outputs = OUTPUTS_STRIP_AND_PWM, source = 'live') {
    if (outputs !== OUTPUTS_STRIP_AND_PWM || source !== 'live') {
      getLEDControllerOutputs.mockResolvedValue({
        success: true,
        data: { outputs: { name: 'box', outputs }, source },
      });
    }
    const handleCompleted = vi.fn();
    const handleCancelled = vi.fn();
    const result = render(LEDStripWizard, {
      container: mockContainer,
      controllers: [],
      onCompleted: handleCompleted,
      onCancelled: handleCancelled,
    });
    return { ...result, handleCompleted, handleCancelled };
  }

  // The footer's Next button (the step content carries its own
  // .btn-secondary — the identify buttons — so never select unscoped).
  function nextButton(root) {
    return root.querySelector('.wizard-footer .btn-primary');
  }

  // The wizard's current step, read from the progress bar's active step.
  function currentStepOf(root) {
    const steps = root.querySelectorAll('.progress-step');
    for (let i = 0; i < steps.length; i++) {
      if (steps[i].className.includes('active')) return i;
    }
    return -1;
  }

  // Advances the wizard toward `targetStep` (a no-op when already there):
  // one Next click, then waits for the step change to land in the DOM,
  // so each click advances exactly one step.
  async function reachStep(root, targetStep) {
    for (let guard = 0; guard < 8; guard++) {
      const active = currentStepOf(root);
      if (active < 0 || active >= targetStep) return;
      await waitFor(() => {
        const btn = nextButton(root);
        expect(btn, `Next button (advancing toward step ${targetStep})`).not.toBeNull();
        expect(btn).not.toBeDisabled();
        fireEvent.click(btn);
      }, { timeout: 3000 });
      await waitFor(() => expect(currentStepOf(root)).toBeGreaterThan(active), { timeout: 3000 });
    }
  }

  // The selected controller's card (the preselect lands on the first
  // connected controller, ctrl-1).
  async function selectedCard(root) {
    return await waitFor(() => {
      const card = root.querySelector('.controller-card.selected');
      expect(card).not.toBeNull();
      return card;
    }, { timeout: 3000 });
  }

  describe('Initial rendering', () => {
    it('renders wizard header with title', async () => {
      const { getByText } = renderWizard();

      await waitFor(() => {
        expect(getByText('LED Strip Configuration')).toBeInTheDocument();
      });
    });

    it('shows close button and calls onCancelled when clicked', async () => {
      const { container, handleCancelled } = renderWizard();

      await waitFor(() => {
        const closeBtn = container.querySelector('.close-btn');
        expect(closeBtn).not.toBeNull();
        fireEvent.click(closeBtn);
      });

      expect(handleCancelled).toHaveBeenCalled();
    });

    it('displays a 3-step progress bar with step 0 active', async () => {
      const { container } = renderWizard();

      await waitFor(() => {
        const steps = container.querySelectorAll('.progress-step');
        expect(steps).toHaveLength(3);
        expect(steps[0]).toHaveClass('active');
      });
    });

    it('shows the merged step labels (the edge step is part of the range step)', async () => {
      const { container } = renderWizard();

      await waitFor(() => {
        const labels = [...container.querySelectorAll('.step-label')].map((el) => el.textContent);
        expect(labels[0]).toBe('Controller & Strip');
        expect(labels[1]).toContain('Pixel Range');
        expect(labels[1]).toContain('Edge Position');
        expect(labels[2]).toBe('Summary');
      });
    });

    it('shows loading state initially on step 0', async () => {
      const { container } = renderWizard();

      expect(container.querySelector('.loading-state')).toBeInTheDocument();
    });

    it('Cancel button on step 0 calls onCancelled', async () => {
      const { container, handleCancelled } = renderWizard();

      await waitFor(() => {
        const cancelBtn = container.querySelector('.wizard-footer .btn-secondary');
        expect(cancelBtn).not.toBeNull();
        fireEvent.click(cancelBtn);
      });

      expect(handleCancelled).toHaveBeenCalled();
    });

    it('does not auto-scan the network on mount (no mDNS auto-import)', async () => {
      renderWizard();

      await waitFor(() => expect(listLEDControllers).toHaveBeenCalled());
      expect(scanNetworkDevices).not.toHaveBeenCalled();
    });
  });

  describe('Step 0: Select Controller & Output', () => {
    it('shows each controller LAN URL (the mDNS name alone is not identifying enough)', async () => {
      const { container } = renderWizard();
      await waitFor(() => {
        expect(container.querySelector('.controller-ip').textContent).toBe('http://wled-1.local');
      }, { timeout: 3000 });
    });

    it('selecting a controller fetches its declared outputs', async () => {
      const { container } = renderWizard();

      const cards = await waitFor(() => {
        const c = container.querySelectorAll('.controller-card');
        expect(c.length).toBe(2);
        return c;
      }, { timeout: 3000 });

      // The preselect (first connected = ctrl-1) fires the first fetch once
      // its async chain lands.
      await waitFor(() => {
        expect(getLEDControllerOutputs).toHaveBeenCalledWith('ctrl-1');
      }, { timeout: 3000 });

      fireEvent.click(cards[1]);
      await waitFor(() => {
        expect(getLEDControllerOutputs).toHaveBeenCalledWith('ctrl-2');
        expect(cards[1].className).toContain('selected');
      }, { timeout: 3000 });
    });

    it('renders a nested tile per output, with its LED type + pixel span', async () => {
      const { container } = renderWizard();

      const card = await selectedCard(container);
      await waitFor(() => {
        const tiles = card.querySelectorAll('.output-tile');
        expect(tiles).toHaveLength(2);
        expect(tiles[0].textContent).toContain('Output 1');
        expect(tiles[0].textContent).toContain('LED type: SK6812/WS2814 RGBW');
        expect(tiles[0].textContent).toContain('0–399 (400px)');
      }, { timeout: 3000 });
    });

    it('auto-selects a single addressable output (no tile click needed)', async () => {
      const { container } = renderWizard(); // one addressable + one PWM

      const card = await selectedCard(container);
      await waitFor(() => {
        const tiles = card.querySelectorAll('.output-tile');
        expect(tiles[0]).toHaveClass('selected'); // the addressable one
        expect(tiles[1]).not.toHaveClass('selected'); // the PWM one
      }, { timeout: 3000 });
    });

    it('dims non-addressable outputs and ignores clicks on them', async () => {
      const { container } = renderWizard();

      const card = await selectedCard(container);
      const tiles = await waitFor(() => {
        const t = card.querySelectorAll('.output-tile');
        expect(t).toHaveLength(2);
        return t;
      }, { timeout: 3000 });

      expect(tiles[1]).toHaveClass('dimmed');

      fireEvent.click(tiles[1]); // the non-addressable PWM output
      await new Promise((r) => setTimeout(r, 50));
      expect(tiles[1]).not.toHaveClass('selected');
      expect(tiles[0]).toHaveClass('selected'); // the pick stands
    });

    it('selects an output by clicking its tile (multi-addressable: no auto-select)', async () => {
      const { container } = renderWizard(OUTPUTS_TWO_STRIPS);

      const card = await selectedCard(container);
      const tiles = await waitFor(() => {
        const t = card.querySelectorAll('.output-tile');
        expect(t).toHaveLength(2);
        return t;
      }, { timeout: 3000 });

      // Two addressable outputs: nothing is picked yet, Next is disarmed.
      expect(tiles[0]).not.toHaveClass('selected');
      expect(nextButton(container)).toBeDisabled();

      fireEvent.click(tiles[1]);
      await waitFor(() => {
        expect(tiles[1]).toHaveClass('selected');
        expect(nextButton(container)).not.toBeDisabled();
      });
    });

    it('shows the saved-configuration note when the read fell back to a snapshot', async () => {
      const { container } = renderWizard(OUTPUTS_STRIP_AND_PWM, 'snapshot');

      const card = await selectedCard(container);
      await waitFor(() => {
        const note = card.querySelector('.snapshot-note');
        expect(note).not.toBeNull();
        expect(note.textContent).toBe("Couldn't reach the controller — showing its saved configuration.");
      }, { timeout: 3000 });
    });

    it('disarms Next and surfaces the error when the outputs cannot be read', async () => {
      getLEDControllerOutputs.mockResolvedValue({
        success: false,
        error: 'cannot reach the controller at http://wled-1.local: no route to host',
      });
      const { container } = renderWizard();

      const card = await selectedCard(container);
      await waitFor(() => {
        const err = card.querySelector('.outputs-error');
        expect(err).not.toBeNull();
        expect(err.textContent).toContain('couldn\u2019t connect to the WLED controller');
        expect(nextButton(container)).toBeDisabled();
      }, { timeout: 3000 });
    });

    it('disables the per-output Identify button until its tile is selected', async () => {
      const { container } = renderWizard(OUTPUTS_TWO_STRIPS);

      const card = await selectedCard(container);
      const tiles = await waitFor(() => {
        const t = card.querySelectorAll('.output-tile');
        expect(t).toHaveLength(2);
        return t;
      }, { timeout: 3000 });

      const btn = tiles[1].querySelector('.wled-identify-btn');
      expect(btn).toBeDisabled();

      fireEvent.click(tiles[1]);
      await waitFor(() => expect(btn).not.toBeDisabled());
    });

    it('sends the output index in the per-output Identify request', async () => {
      const { container } = renderWizard(); // output 0 auto-selected

      const card = await selectedCard(container);
      const btn = await waitFor(() => {
        const b = card.querySelectorAll('.output-tile')[0].querySelector('.wled-identify-btn');
        expect(b).not.toBeDisabled();
        return b;
      }, { timeout: 3000 });

      fireEvent.click(btn);
      await waitFor(() => {
        expect(identifyWLEDController).toHaveBeenCalledWith(
          expect.objectContaining({
            controller_uuid: 'ctrl-1',
            output: 0,
            duration_secs: 0, // countless: the run holds until [Next]
          })
        );
      });
      // Per-output step-1 run: no pixel range — absence means "whole output".
      expect(identifyWLEDController.mock.calls[0][0]).not.toHaveProperty('pixel_start');
      expect(identifyWLEDController.mock.calls[0][0]).not.toHaveProperty('pixel_end');
      const call = identifyWLEDController.mock.calls[0][0];
      expect(call.c1).toBeGreaterThan(0); // the identify hue is always sent
    });
  });

  describe('Step 0: output pre-select from the container mapping', () => {
    // Give the (mock) container one saved mapping on `ctrl-1` / `output` —
    // set before render so the mount-time pre-selection consumes it.
    const ownMapping = (output) =>
      getLEDMappingsByContainer.mockResolvedValue({
        success: true,
        data: [
          {
            mapping_uuid: 'map-1',
            controller_uuid: 'ctrl-1',
            belongs_to_container: 'container-uuid-123',
            output,
          },
        ],
      });

    it('pre-selects the output the mapping occupies when the box has several addressable outputs', async () => {
      ownMapping(1);
      const { container } = renderWizard(OUTPUTS_TWO_STRIPS);

      const card = await selectedCard(container);
      await waitFor(() => {
        const tiles = card.querySelectorAll('.output-tile');
        expect(tiles[1]).toHaveClass('selected'); // the mapping's output
        expect(tiles[0]).not.toHaveClass('selected');
      }, { timeout: 3000 });
    });

    it('still selects nothing when the container has no mappings (the existing default)', async () => {
      const { container } = renderWizard(OUTPUTS_TWO_STRIPS); // default mock: none

      const card = await selectedCard(container);
      await waitFor(() => {
        const tiles = card.querySelectorAll('.output-tile');
        expect(tiles).toHaveLength(2);
        expect(tiles[0]).not.toHaveClass('selected');
        expect(tiles[1]).not.toHaveClass('selected');
      }, { timeout: 3000 });
    });

    it('does not pre-select once the user switches to another controller', async () => {
      ownMapping(1);
      const { container } = renderWizard(OUTPUTS_TWO_STRIPS);

      const first = await selectedCard(container);
      await waitFor(() => {
        expect(first.querySelectorAll('.output-tile')[1]).toHaveClass('selected');
      }, { timeout: 3000 });

      const cards = container.querySelectorAll('.controller-card');
      fireEvent.click(cards[1]); // ctrl-2

      const second = await waitFor(() => {
        const c = container.querySelector('.controller-card.selected');
        expect(c).not.toBeNull();
        expect(c.querySelector('.controller-ip').textContent).toBe('http://wled-2.local');
        return c;
      }, { timeout: 3000 });

      await waitFor(() => {
        const tiles = second.querySelectorAll('.output-tile');
        expect(tiles).toHaveLength(2);
        expect(tiles[0]).not.toHaveClass('selected');
        expect(tiles[1]).not.toHaveClass('selected');
      }, { timeout: 3000 });
    });

    it('does not pre-select an output the mapping occupies when that output is non-addressable', async () => {
      ownMapping(2);
      const { container } = renderWizard([
        { index: 0, label: 'Output 1', type: 22, type_name: 'WS281x RGB', addressable: true, pixel_start: 0, pixel_len: 100 },
        { index: 1, label: 'Output 2', type: 22, type_name: 'WS281x RGB', addressable: true, pixel_start: 100, pixel_len: 60 },
        { index: 2, label: 'Output 3', type: 41, type_name: 'PWM White', addressable: false, pixel_start: 160, pixel_len: 5 },
      ]);

      const card = await selectedCard(container);
      await waitFor(() => {
        const tiles = card.querySelectorAll('.output-tile');
        expect(tiles).toHaveLength(3);
        expect(tiles[0]).not.toHaveClass('selected');
        expect(tiles[1]).not.toHaveClass('selected');
      }, { timeout: 3000 });
    });
  });

  describe('Step 1: Pixel Range + Edge Position (merged)', () => {
    it('clamps the range to the selected output pixel_len (a 400-px output is not clamped to 255)', async () => {
      const { container } = renderWizard(); // output 0: 1..400
      await reachStep(container, 1);

      const inputs = container.querySelectorAll('.range-input');
      expect(inputs).toHaveLength(2);

      fireEvent.input(inputs[1], { target: { value: '999' } });
      await waitFor(() => expect(inputs[1].value).toBe('400'));
    });

    it('keeps the two range fields mutually consistent', async () => {
      const { container } = renderWizard(); // output 0: 0..399
      await reachStep(container, 1);

      const inputs = container.querySelectorAll('.range-input');

      // Narrow End to 30…
      fireEvent.input(inputs[1], { target: { value: '30' } });
      await waitFor(() => expect(inputs[1].value).toBe('30'));

      // …then Start cannot walk past it.
      fireEvent.input(inputs[0], { target: { value: '50' } });
      await waitFor(() => expect(inputs[0].value).toBe('30'));
    });

    it('derives the range space from a strip wired mid-buffer', async () => {
      // A single output at 100..399: the range step is LOCAL (1..300), so
      // the ceiling is the output len, not the device's total.
      const { container } = renderWizard(OUTPUTS_SINGLE_MID);
      await reachStep(container, 1);

      const inputs = container.querySelectorAll('.range-input');
      fireEvent.input(inputs[1], { target: { value: '999' } });
      await waitFor(() => expect(inputs[1].value).toBe('300'));
    });

    it('falls back to a 256-px range space when the output reports no pixels', async () => {
      const { container } = renderWizard([
        // ratio: 3 keeps this in the 3-step world (the type-30 output's
        // ratio is already confirmed — otherwise the Strip Ratio step would
        // push the range step to index 2 and this reachStep(1) would land
        // on the controller step).
        { index: 0, label: 'Output 1', type: 30, type_name: 'SK6812/WS2814 RGBW', addressable: true, pixel_start: 0, pixel_len: 0, ratio: 3, era: 'modern' },
      ]);
      await reachStep(container, 1);

      const inputs = container.querySelectorAll('.range-input');
      fireEvent.input(inputs[1], { target: { value: '999' } });
      await waitFor(() => expect(inputs[1].value).toBe('256'));
    });

    it('shows the range inputs AND the edge-position buttons on one step', async () => {
      const { container } = renderWizard();
      await reachStep(container, 1);

      expect(container.querySelectorAll('.range-input')).toHaveLength(2);
      expect(container.querySelectorAll('.edge-btn')).toHaveLength(4);
      expect(container.querySelector('.custom-position')).not.toBeNull();
    });

    it('keeps the core sentence visible and folds the long help text into the accordion', async () => {
      const { container } = renderWizard();
      await reachStep(container, 1);

      const description = container.querySelector('.step-description');
      expect(description.textContent).toContain('Adjust the sliders to select which pixels');

      const help = container.querySelector('.step-help');
      expect(help).not.toBeNull();
      expect(help.textContent).toContain('unspooled the strip from any reel(s)');
      expect(help.textContent).toContain('[A-1]');
      // collapsed by default
      expect(help.hasAttribute('open')).toBe(false);
    });

    it('mirrors the range to the opposite end via [Horizontal swap] (and back)', async () => {
      const { container } = renderWizard(); // output 0: 1..400
      await reachStep(container, 1);

      const inputs = container.querySelectorAll('.range-input');
      // End first, then Start — with the initial 1..10 range, entering
      // Start=10 first would correctly be clamped back down to 10 by the
      // mutual-consistency guard.
      fireEvent.input(inputs[1], { target: { value: '50' } });
      await waitFor(() => expect(inputs[1].value).toBe('50'));
      fireEvent.input(inputs[0], { target: { value: '10' } });
      await waitFor(() => expect(inputs[0].value).toBe('10'));

      const swapBtn = container.querySelector('.range-swap-btn');
      expect(swapBtn).not.toBeNull();
      fireEvent.click(swapBtn);
      await waitFor(() => {
        expect(inputs[0].value).toBe('351');
        expect(inputs[1].value).toBe('391');
      });

      // The mirror of the mirror restores the original.
      fireEvent.click(swapBtn);
      await waitFor(() => {
        expect(inputs[0].value).toBe('10');
        expect(inputs[1].value).toBe('50');
      });
    });

    it('paints the active range as a real lit bar div (not input pseudo-tracks)', async () => {
      const { container } = renderWizard();
      await reachStep(container, 1);

      const track = container.querySelector('.slider-track');
      expect(track).not.toBeNull();
      // The grey base line is present.
      expect(container.querySelector('.slider-line')).not.toBeNull();
      // The lit selection bar is a real div with left/width %.
      const hit = container.querySelector('.lit-range-hit');
      expect(hit).not.toBeNull();
      const hitStyle = hit.getAttribute('style') || '';
      expect(hitStyle).toContain('left:');
      expect(hitStyle).toContain('width:');
      const litBar = hit.querySelector('.lit-range');
      expect(litBar).not.toBeNull();
      // The two range inputs are on top (z 2) for thumb interaction.
      const sliders = container.querySelectorAll('.slider-track input[type="range"]');
      expect(sliders).toHaveLength(2);
    });

    it('labels the slider 1..maxPixels (there is no 0th pixel)', async () => {
      const { container } = renderWizard(); // output 0: 400px
      await reachStep(container, 1);

      const labels = [...container.querySelectorAll('.slider-labels span')].map((el) => el.textContent);
      expect(labels).toEqual(['1', '400']);
    });

    it('hosts a range-step Identify button centred on the lit line (clamped to the track)', async () => {
      const { container } = renderWizard();
      await reachStep(container, 1);

      const anchor = container.querySelector('.range-identify-anchor');
      expect(anchor).not.toBeNull();
      const left = anchor.style.left;
      expect(left).toMatch(/%$/);
      const pct = parseFloat(left);
      expect(pct).toBeGreaterThanOrEqual(12);
      expect(pct).toBeLessThanOrEqual(88);
      expect(container.querySelector('.range-identify-row .wled-identify-btn')).not.toBeNull();
    });

    it('saves the clicked edge as the mapping position + orientation', async () => {
      stubElementSize();
      const { container, handleCompleted } = renderWizard();
      await reachStep(container, 1);

      const edgeBtns = container.querySelectorAll('.edge-btn');
      // DOM order is top / left / right / bottom — Left is the second.
      fireEvent.click(edgeBtns[1]);
      await waitFor(() => expect(edgeBtns[1]).toHaveClass('selected'));

      await reachStep(container, 2);
      const saveBtn = await waitFor(() => {
        const b = container.querySelector('.wizard-footer .btn-success');
        expect(b).not.toBeNull();
        return b;
      });
      fireEvent.click(saveBtn);

      await waitFor(() => {
        expect(handleCompleted).toHaveBeenCalledWith(
          expect.objectContaining({
            position: 'left',
            // The direction-carrying enum (the [Horizontal swap] toggles
            // its direction half; a fresh Left mount is top-to-bottom).
            layout: 'vertical-toptobottom',
          })
        );
      });
    });

    it('saves a typed custom position via [Set Custom]', async () => {
      stubElementSize();
      const { container, handleCompleted } = renderWizard();
      await reachStep(container, 1);

      const input = container.querySelector('#custom-pos');
      expect(input).not.toBeNull();
      fireEvent.input(input, { target: { value: 'Rear' } });
      fireEvent.click(container.querySelector('.custom-position .btn-secondary'));

      await reachStep(container, 2);
      const saveBtn = await waitFor(() => {
        const b = container.querySelector('.wizard-footer .btn-success');
        expect(b).not.toBeNull();
        return b;
      });
      fireEvent.click(saveBtn);

      await waitFor(() => {
        expect(handleCompleted).toHaveBeenCalledWith(
          expect.objectContaining({
            position: 'Rear',
            layout: 'horizontal-lefttoright',
          })
        );
      });
    });
  });

  describe('Mapped sections + conflicts (range step)', () => {
    it('renders existing mapped sections as black bars with handles + labels', async () => {
      listLEDMappings.mockResolvedValue({
        success: true,
        data: [
          {
            mapping_uuid: 'map-existing-1',
            controller_uuid: 'ctrl-1',
            output: 0,
            pixel_start: 10,
            pixel_end: 49, // global; local = 11..50
            belongs_to_container: 'other-container',
          },
        ],
      });
      // Provide the container list so the label lookup resolves.
      listContainers.mockResolvedValue({
        success: true,
        data: [{ container_uuid: 'other-container', display_label: 'C-1' }],
      });
      const { container } = renderWizard();
      await reachStep(container, 1);

      await waitFor(() => {
        const layer = container.querySelector('.mapped-layer');
        expect(layer).not.toBeNull();
        const sections = layer.querySelectorAll('.mapped-section');
        expect(sections).toHaveLength(1);
        expect(sections[0].title).toContain('C-1');
        // Two icon handles per section: the positioned wrapper + the glyph span
        expect(sections[0].querySelectorAll('.mapped-handle')).toHaveLength(2);
        expect(sections[0].querySelectorAll('.masked-icon')).toHaveLength(2);
      });
    });

    it('renders a truncated section with the grey-striped class + Truncated label', async () => {
      // A section that extends beyond the strip's max (output pixel_len = 400
      // but the mapping goes to pixel 500 global, local 501 which exceeds 400).
      listLEDMappings.mockResolvedValue({
        success: true,
        data: [
          {
            mapping_uuid: 'map-trunc',
            controller_uuid: 'ctrl-1',
            output: 0,
            pixel_start: 380,
            pixel_end: 500, // local 381..501, clipped to 381..400 → truncated
            belongs_to_container: 'other-container',
          },
        ],
      });
      const { container } = renderWizard();
      await reachStep(container, 1);

      await waitFor(() => {
        const section = container.querySelector('.mapped-section');
        expect(section).not.toBeNull();
        expect(section).toHaveClass('truncated');
        const label = container.querySelector('.section-label');
        expect(label).not.toBeNull();
        expect(label.textContent).toContain('Truncated');
      });
    });

    it('shows a red conflict warning + arrow when the selection overlaps another container section', async () => {
      // Section at local 5..14 (global 4..13). Default selection is 1..10, which
      // overlaps 5..10.
      listLEDMappings.mockResolvedValue({
        success: true,
        data: [
          {
            mapping_uuid: 'map-conflict',
            controller_uuid: 'ctrl-1',
            output: 0,
            pixel_start: 4,
            pixel_end: 13, // local 5..14
            belongs_to_container: 'other-container',
          },
        ],
      });
      const { container } = renderWizard();
      await reachStep(container, 1);

      await waitFor(() => {
        const warning = container.querySelector('.range-conflict');
        expect(warning).not.toBeNull();
        expect(warning.textContent).toContain('overlaps');
        // Conflict stripes are present
        expect(container.querySelector('.conflict-stripes')).not.toBeNull();
      });
    });

    it('hides the conflict warning when the selection moves off the section', async () => {
      // Section at local 5..14. Move the selection to 20..30 (no overlap).
      listLEDMappings.mockResolvedValue({
        success: true,
        data: [
          {
            mapping_uuid: 'map-conflict2',
            controller_uuid: 'ctrl-1',
            output: 0,
            pixel_start: 4,
            pixel_end: 13,
            belongs_to_container: 'other-container',
          },
        ],
      });
      const { container } = renderWizard();
      await reachStep(container, 1);

      // Wait for the initial (overlapping) state, then move the range.
      await waitFor(() => expect(container.querySelector('.range-conflict')).not.toBeNull());

      const inputs = container.querySelectorAll('.range-input');
      fireEvent.input(inputs[0], { target: { value: '20' } });
      fireEvent.input(inputs[1], { target: { value: '30' } });

      await waitFor(() => {
        expect(container.querySelector('.range-conflict')).toBeNull();
        expect(container.querySelector('.conflict-stripes')).toBeNull();
      });
    });

    it('shows a conflict for the wizard own container existing mapping', async () => {
      // The wizard's own container has a mapping on the same output. An overlap
      // still means the same physical pixels are driven twice, so the warning
      // shows (re-configuring the same strip is expected — the save overwrites
      // it, but the user sees the overlap while choosing).
      listLEDMappings.mockResolvedValue({
        success: true,
        data: [
          {
            mapping_uuid: 'map-own',
            controller_uuid: 'ctrl-1',
            output: 0,
            pixel_start: 0,
            pixel_end: 9, // local 1..10 — exactly the default selection
            belongs_to_container: 'container-uuid-123', // the wizard's own container
          },
        ],
      });
      const { container } = renderWizard();
      await reachStep(container, 1);

      await waitFor(() => {
        // The section renders AND the conflict warning + stripes are present.
        expect(container.querySelector('.mapped-section')).not.toBeNull();
        expect(container.querySelector('.range-conflict')).not.toBeNull();
        expect(container.querySelector('.range-conflict').textContent).toContain('overlaps');
        expect(container.querySelector('.conflict-stripes')).not.toBeNull();
      });
    });

    it('keeps the wizard own mapped section in place while the [Horizontal swap] moves the selection', async () => {
      // Output 0: 1..400. Own section at local 11..50 (global 10..49).
      listLEDMappings.mockResolvedValue({
        success: true,
        data: [
          {
            mapping_uuid: 'map-own',
            controller_uuid: 'ctrl-1',
            output: 0,
            pixel_start: 10,
            pixel_end: 49, // local 11..50
            belongs_to_container: 'container-uuid-123', // the wizard's own container
          },
        ],
      });
      const { container } = renderWizard();
      await reachStep(container, 1);

      const sectionLeftPct = () => {
        const section = container.querySelector('.mapped-section');
        expect(section).not.toBeNull();
        return parseFloat((section.getAttribute('style') || '').match(/left: ([\d.]+)%/)[1]);
      };

      // Local 11 of 400: left = (11-1)/(400-1)*100 = 2.506...%
      await waitFor(() => expect(sectionLeftPct()).toBeCloseTo(2.506, 1));

      const inputs = container.querySelectorAll('.range-input');
      const swapBtn = container.querySelector('.range-swap-btn');
      fireEvent.click(swapBtn);
      // The swap moves the SELECTION to the far end (the default 1..10 →
      // 391..400); the own section is the stored mapping and stays where its
      // pixels actually are — a 2D strip `layout` orientation never
      // re-positions a 1D section.
      await waitFor(() => {
        expect(inputs[0].value).toBe('391');
        expect(inputs[1].value).toBe('400');
      });
      expect(sectionLeftPct()).toBeCloseTo(2.506, 1); // still at its stored span
    });

    it('clears the conflict warning when the swap moves the selection away from the own section', async () => {
      // Own section at local 11..50; the selection 10..50 overlaps it.
      // After the swap the SELECTION moves (351..391) but the own section
      // stays (11..50), so they no longer overlap — the warning clears.
      listLEDMappings.mockResolvedValue({
        success: true,
        data: [
          {
            mapping_uuid: 'map-own-sync',
            controller_uuid: 'ctrl-1',
            output: 0,
            pixel_start: 10,
            pixel_end: 49,
            belongs_to_container: 'container-uuid-123',
          },
        ],
      });
      const { container } = renderWizard();
      await reachStep(container, 1);

      const inputs = container.querySelectorAll('.range-input');
      // End first, then Start (the mutual-consistency guard order).
      fireEvent.input(inputs[1], { target: { value: '50' } });
      await waitFor(() => expect(inputs[1].value).toBe('50'));
      fireEvent.input(inputs[0], { target: { value: '10' } });
      await waitFor(() => expect(inputs[0].value).toBe('10'));

      // Overlapping the own section now warns.
      await waitFor(() => expect(container.querySelector('.range-conflict')).not.toBeNull());

      fireEvent.click(container.querySelector('.range-swap-btn'));
      await waitFor(() => {
        expect(inputs[0].value).toBe('351');
        expect(inputs[1].value).toBe('391');
        // The selection moved to the far end; the own section stayed at
        // 11..50, so the overlap — and the warning — is gone.
        expect(container.querySelector('.range-conflict')).toBeNull();
      });
    });

    it('notes a failed mappings load instead of a silently bare line', async () => {
      listLEDMappings.mockRejectedValue(new Error('network'));
      const { container } = renderWizard();
      await reachStep(container, 1);

      await waitFor(() => {
        const note = container.querySelector('.range-sections-note');
        expect(note).not.toBeNull();
        expect(note.textContent).toContain('could not be loaded');
        expect(note).toHaveClass('error');
      });
    });

    it('notes an output that has no existing mappings yet', async () => {
      listLEDMappings.mockResolvedValue({ success: true, data: [] });
      const { container } = renderWizard();
      await reachStep(container, 1);

      await waitFor(() => {
        const note = container.querySelector('.range-sections-note');
        expect(note).not.toBeNull();
        expect(note.textContent).toContain('No existing mappings on this output yet');
        expect(note).not.toHaveClass('error');
      });
    });

    it('hides the note once mapped sections are present', async () => {
      listLEDMappings.mockResolvedValue({
        success: true,
        data: [
          {
            mapping_uuid: 'map-note',
            controller_uuid: 'ctrl-1',
            output: 0,
            pixel_start: 10,
            pixel_end: 49,
            belongs_to_container: 'other-container',
          },
        ],
      });
      const { container } = renderWizard();
      await reachStep(container, 1);

      await waitFor(() => {
        expect(container.querySelector('.mapped-section')).not.toBeNull();
        expect(container.querySelector('.range-sections-note')).toBeNull();
      });
    });
  });

  describe('Whole-bar drag', () => {
    it('preserves the pixel count when the bar is dragged horizontally', async () => {
      // Stub getBoundingClientRect on the .slider-line (jsdom returns zeros).
      const { container } = renderWizard();
      await reachStep(container, 1);

      const line = container.querySelector('.slider-line');
      vi.spyOn(line, 'getBoundingClientRect').mockReturnValue({
        left: 0, top: 0, right: 400, bottom: 10, width: 400, height: 10, x: 0, y: 0,
      });

      const hit = container.querySelector('.lit-range-hit');
      expect(hit).not.toBeNull();

      // Default: start=1, end=10, maxPixels=400. Width = 10 px.
      // Drag 50px right: 50 / (400/399) ≈ 50 pixels shift → new start ≈ 51.
      const inputs = container.querySelectorAll('.range-input');
      const startBefore = parseInt(inputs[0].value, 10);
      const endBefore = parseInt(inputs[1].value, 10);

      fireEvent.pointerDown(hit, { clientX: 100, clientY: 5, pointerId: 1 });
      fireEvent.pointerMove(hit, { clientX: 150, clientY: 5, pointerId: 1 });
      fireEvent.pointerUp(hit, { clientX: 150, clientY: 5, pointerId: 1 });

      await waitFor(() => {
        const startAfter = parseInt(inputs[0].value, 10);
        const endAfter = parseInt(inputs[1].value, 10);
        // Width preserved
        expect(endAfter - startAfter).toBe(endBefore - startBefore);
        // Both shifted right
        expect(startAfter).toBeGreaterThan(startBefore);
        expect(endAfter).toBeGreaterThan(endBefore);
      });
    });

    it('clamps the bar at the edges (does not go below 1 or above maxPixels)', async () => {
      const { container } = renderWizard();
      await reachStep(container, 1);

      const line = container.querySelector('.slider-line');
      vi.spyOn(line, 'getBoundingClientRect').mockReturnValue({
        left: 0, top: 0, right: 400, bottom: 10, width: 400, height: 10, x: 0, y: 0,
      });

      // Drag far left (negative) — should clamp start to 1.
      const hit = container.querySelector('.lit-range-hit');
      fireEvent.pointerDown(hit, { clientX: 10, clientY: 5, pointerId: 1 });
      fireEvent.pointerMove(hit, { clientX: -500, clientY: 5, pointerId: 1 });
      fireEvent.pointerUp(hit, { clientX: -500, clientY: 5, pointerId: 1 });

      await waitFor(() => {
        const inputs = container.querySelectorAll('.range-input');
        expect(parseInt(inputs[0].value, 10)).toBe(1);
      });
    });
  });

  describe('Step 2: Summary', () => {
    it('shows the selected controller + output in the details', async () => {
      stubElementSize();
      const { container } = renderWizard(); // output 0 of ctrl-1
      await reachStep(container, 2);

      await waitFor(() => {
        const values = [...container.querySelectorAll('.summary-details .detail-value')].map((el) => el.textContent);
        expect(values[0]).toContain('Living Room WLED');
        expect(values[1]).toContain('Output 1');
      });
    });

    it('saves the range in GLOBAL device space, shifted by the output pixel_start', async () => {
      stubElementSize();
      // A strip wired mid-buffer: local 6..10 (1-based) must save as global 105..109.
      const { container, handleCompleted } = renderWizard(OUTPUTS_SINGLE_MID);
      await reachStep(container, 1);

      const inputs = container.querySelectorAll('.range-input');
      fireEvent.input(inputs[0], { target: { value: '6' } });
      await waitFor(() => expect(inputs[0].value).toBe('6'));
      fireEvent.input(inputs[1], { target: { value: '10' } });
      await waitFor(() => expect(inputs[1].value).toBe('10'));

      await reachStep(container, 2);

      const saveBtn = await waitFor(() => {
        const b = container.querySelector('.wizard-footer .btn-success');
        expect(b).not.toBeNull();
        return b;
      });
      fireEvent.click(saveBtn);

      await waitFor(() => {
        expect(handleCompleted).toHaveBeenCalledWith(
          expect.objectContaining({
            container_uuid: 'container-uuid-123',
            controller_uuid: 'ctrl-1',
            pixel_start: 105,
            pixel_end: 109,
            output: 1,
          })
        );
      });
    });
  });

  describe('Strip Ratio step (the 64(e) core)', () => {
    it('appears as step 0 (before Controller & Strip) when the preselected output needs a confirmed ratio', async () => {
      const { container } = renderWizard(OUTPUTS_STRIP_AND_PWM_UNKNOWN_RATIO);

      await waitFor(() => {
        const steps = container.querySelectorAll('.progress-step');
        expect(steps).toHaveLength(4);
        expect(steps[0]).toHaveClass('active');
        const labels = [...container.querySelectorAll('.step-label')].map((el) => el.textContent);
        expect(labels[0]).toBe('Strip Ratio');
        expect(labels[1]).toBe('Controller & Strip');
      }, { timeout: 3000 });
      expect(container.querySelector('.ratio-select')).not.toBeNull();
    });

    it('never appears for a 1:1 type (the wizard stays 3 steps)', async () => {
      const { container } = renderWizard(OUTPUTS_TWO_STRIPS);
      await waitFor(() => expect(container.querySelectorAll('.progress-step')).toHaveLength(3));
      await waitFor(() => expect(container.querySelector('.ratio-select')).toBeNull());
    });

    it('renders the helper paragraphs + one dropdown option per plausible ratio (+ [Custom]) + one illustration row each', async () => {
      const { container } = renderWizard(OUTPUTS_STRIP_AND_PWM_UNKNOWN_RATIO);
      await waitFor(() => expect(container.querySelector('.ratio-select')).not.toBeNull(), { timeout: 3000 });

      const content = container.querySelector('.step-content');
      expect(content.textContent).toContain('Your WLED output is configured for');
      expect(content.textContent).toContain('SK6812/WS2814 RGBW');
      expect(content.textContent).toContain('typically configured with groups of');
      expect(content.textContent).toContain('confirm your number of physical LEDs to virtual');

      const options = [...container.querySelectorAll('.ratio-select option')].map((o) => o.textContent);
      expect(options).toEqual(['1x LEDs', '3x LEDs', '6x LEDs', 'Custom']);
      // One 100px row per option (Custom included), and the first option is
      // preselected — dropdown + row in sync.
      const rows = container.querySelectorAll('.ratio-illustration');
      expect(rows).toHaveLength(4);
      expect(container.querySelector('.ratio-select').value).toBe('1');
      expect(rows[0]).toHaveClass('selected');
      expect(rows[0].querySelector('.ratio-illustration-placeholder').textContent).toContain('illustration coming soon');
    });

    it('keeps the dropdown and the illustration rows in sync (a row click selects)', async () => {
      const { container } = renderWizard(OUTPUTS_STRIP_AND_PWM_UNKNOWN_RATIO);
      const rows = await waitFor(() => {
        const els = container.querySelectorAll('.ratio-illustration');
        expect(els.length).toBe(4);
        return els;
      }, { timeout: 3000 });

      fireEvent.click(rows[2]); // 6x LEDs
      await waitFor(() => {
        expect(container.querySelector('.ratio-select').value).toBe('6');
        expect(rows[2]).toHaveClass('selected');
        expect(rows[1]).not.toHaveClass('selected');
        // The summary line tracks the choice.
        expect(container.querySelector('.ratio-summary').textContent).toContain('6 physical LEDs on your strip');
      });
    });

    it('a [Custom] selection reveals the entry, and the number feeds the summary', async () => {
      const { container } = renderWizard(OUTPUTS_STRIP_AND_PWM_UNKNOWN_RATIO);
      const select = await waitFor(() => {
        const el = container.querySelector('.ratio-select');
        expect(el).not.toBeNull();
        return el;
      }, { timeout: 3000 });

      fireEvent.change(select, { target: { value: 'custom' } });
      // Svelte 5 flushes the resulting DOM update on a microtask.
      const entry = await waitFor(() => {
        const el = container.querySelector('.ratio-custom');
        expect(el, 'the custom entry').not.toBeNull();
        return el;
      });
      fireEvent.input(entry, { target: { value: '4' } });
      await waitFor(() => {
        expect(container.querySelector('.ratio-summary').textContent).toContain('4 physical LEDs on your strip');
      });
    });

    it('[Save] persists the confirmed ratio on the output binding', async () => {
      const { container } = renderWizard(OUTPUTS_STRIP_AND_PWM_UNKNOWN_RATIO);
      const select = await waitFor(() => {
        const el = container.querySelector('.ratio-select');
        expect(el).not.toBeNull();
        return el;
      }, { timeout: 3000 });
      fireEvent.change(select, { target: { value: '3' } });

      const saveBtn = container.querySelector('.ratio-save-btn');
      expect(saveBtn).not.toBeNull();
      fireEvent.click(saveBtn);

      await waitFor(() => expect(saveOutputRatio).toHaveBeenCalledWith('ctrl-1', 0, 3));
      await waitFor(() => expect(saveBtn.textContent).toContain('Saved'));
    });

    it('[Next] auto-saves an unsaved choice before advancing (and the save failure blocks the step)', async () => {
      const { container } = renderWizard(OUTPUTS_STRIP_AND_PWM_UNKNOWN_RATIO);
      await waitFor(() => expect(container.querySelector('.ratio-select')).not.toBeNull(), { timeout: 3000 });

      const next = container.querySelector('.wizard-footer .btn-primary');
      fireEvent.click(next);
      await waitFor(() => expect(saveOutputRatio).toHaveBeenCalled());
      await waitFor(() => {
        const steps = container.querySelectorAll('.progress-step');
        expect(steps[1]).toHaveClass('active'); // the controller step
      });
    });

    it('moves the step to just before the range step after a MANUAL output pick', async () => {
      const { container } = renderWizard(OUTPUTS_TWO_STRIPS_MID_RATIO);
      // The box has two addressable outputs: no preselect until a tile is clicked.
      const tiles = await waitFor(() => {
        const els = container.querySelectorAll('.output-tile');
        expect(els.length).toBe(2);
        return els;
      }, { timeout: 3000 });
      fireEvent.click(tiles[1]); // the type-30 one — a manual pick

      await waitFor(() => {
        // The range label renders as two <br/>-separated lines (no real
        // newline in textContent), so check the parts.
        const labels = [...container.querySelectorAll('.step-label')].map((el) => el.textContent);
        expect(labels).toHaveLength(4);
        expect(labels[0]).toBe('Controller & Strip');
        expect(labels[1]).toBe('Strip Ratio');
        expect(labels[2]).toContain('Pixel Range');
        expect(labels[2]).toContain('Edge Position');
        expect(labels[3]).toBe('Summary');
      });
    });

    it('soft-warns an off-table packaging density in the step (the migrated stress test)', async () => {
      const { container } = renderWizard(OUTPUTS_STRIP_AND_PWM_UNKNOWN_RATIO);
      const select = await waitFor(() => {
        const el = container.querySelector('.density-select');
        expect(el, 'the density block').not.toBeNull();
        return el;
      }, { timeout: 3000 });
      fireEvent.change(select, { target: { value: '100' } }); // off-table for type 30

      const warning = await waitFor(() => {
        const el = container.querySelector('.density-warning');
        expect(el).not.toBeNull();
        return el;
      });
      expect(warning.textContent).toContain('Are you sure this is the correct number');
      fireEvent.click(container.querySelector('.density-warning-btn'));
      await waitFor(() => expect(container.querySelector('.density-warning')).toBeNull());
    });

    it('the range step renders the (dimmed) density block for 1:1 types only', async () => {
      // 1:1 world: two type-22 strips — pick one, walk to the range step.
      const { container } = renderWizard(OUTPUTS_TWO_STRIPS);
      const tiles = await waitFor(() => {
        const els = container.querySelectorAll('.output-tile');
        expect(els.length).toBe(2);
        return els;
      }, { timeout: 3000 });
      fireEvent.click(tiles[0]);
      await reachStep(container, 1);

      expect(container.querySelector('.density-fields')).not.toBeNull();
      expect(container.querySelector('.density-fields')).toHaveClass('dimmed');

      // Non-1:1 world: the block moved to the ratio step — the range step
      // carries no density inputs of its own.
      const r2 = renderWizard(OUTPUTS_STRIP_AND_PWM_UNKNOWN_RATIO);
      await waitFor(() => expect(r2.container.querySelector('.ratio-select')).not.toBeNull(), { timeout: 3000 });
      await reachStep(r2.container, 1); // controller
      await reachStep(r2.container, 2); // range
      expect(r2.container.querySelector('.density-fields')).toBeNull();
    });

    it('persists the [Horizontal swap] direction on the saved mapping (the layout round-trip)', async () => {
      stubElementSize();
      const { container, handleCompleted } = renderWizard(); // the known-ratio 3-step world
      await reachStep(container, 1);

      const swapBtn = container.querySelector('.range-swap-btn');
      fireEvent.click(swapBtn);

      await reachStep(container, 2);
      const saveBtn = await waitFor(() => {
        const b = container.querySelector('.wizard-footer .btn-success');
        expect(b).not.toBeNull();
        return b;
      });
      fireEvent.click(saveBtn);

      await waitFor(() => {
        expect(handleCompleted).toHaveBeenCalledWith(
          expect.objectContaining({ layout: 'horizontal-righttoleft' })
        );
      });
    });

    it('shows the confirmed ratio + spec density as summary rows', async () => {
      stubElementSize();
      const { container, handleCompleted } = renderWizard(OUTPUTS_STRIP_AND_PWM_UNKNOWN_RATIO);
      const select = await waitFor(() => {
        const el = container.querySelector('.ratio-select');
        expect(el).not.toBeNull();
        return el;
      }, { timeout: 3000 });
      fireEvent.change(select, { target: { value: '6' } });
      fireEvent.click(container.querySelector('.ratio-save-btn'));

      // The spec density (the packaging select is the first density field).
      const densitySelect = container.querySelector('.density-select');
      fireEvent.change(densitySelect, { target: { value: '60' } });

      await reachStep(container, 1); // controller
      await reachStep(container, 2); // range
      await reachStep(container, 3); // summary

      await waitFor(() => {
        const values = [...container.querySelectorAll('.summary-details .detail-value')].map((el) => el.textContent);
        expect(values.some((v) => v.includes('6 physical LEDs per addressable pixel'))).toBe(true);
        expect(values.some((v) => v.includes('60 LEDs/m'))).toBe(true);
      });
      // The save still carries the mapping fields (the ratio lives on the output binding).
      fireEvent.click(container.querySelector('.wizard-footer .btn-success'));
      await waitFor(() => {
        expect(handleCompleted).toHaveBeenCalledWith(
          expect.objectContaining({ controller_uuid: 'ctrl-1', output: 0 })
        );
      });
    });

    it('carries the confirmed densities into the saved mapping payload', async () => {
      stubElementSize();
      const { container, handleCompleted } = renderWizard(OUTPUTS_STRIP_AND_PWM_UNKNOWN_RATIO);
      const select = await waitFor(() => {
        const el = container.querySelector('.ratio-select');
        expect(el).not.toBeNull();
        return el;
      }, { timeout: 3000 });
      fireEvent.change(select, { target: { value: '6' } });

      // 60 LEDs/m + 10 virtual px/m (60 ÷ 6 — the cross-check passes clean).
      const [ledsSelect, pxSelect] = container.querySelectorAll('.density-select');
      expect(ledsSelect).not.toBeNull();
      expect(pxSelect).not.toBeNull();
      fireEvent.change(ledsSelect, { target: { value: '60' } });
      fireEvent.change(pxSelect, { target: { value: '10' } });

      await reachStep(container, 1); // controller
      await reachStep(container, 2); // range
      await reachStep(container, 3); // summary

      fireEvent.click(container.querySelector('.wizard-footer .btn-success'));
      await waitFor(() => {
        expect(handleCompleted).toHaveBeenCalledWith(
          expect.objectContaining({ leds_per_m: 60, px_per_m: 10 })
        );
      });
    });
  });

  describe('Range anchor entry — the debounced fit (the 300 ms quiet window)', () => {
    // The ground truth from the bench: on the range step, entering a new End
    // that passes through a partial below Start must not drag Start onto the
    // partial — the completed number wins. Fake timers make the quiet window
    // observable mid-keystroke; the wizard's real-timer setup (render + step
    // travel) happens first, above the switch.
    const FAKE = ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'];

    it('typing "60" into End mid-entry does not drag Start onto the partial', async () => {
      const { container } = renderWizard(); // output 0: 1..400
      await reachStep(container, 1);
      const inputs = container.querySelectorAll('.range-input');

      // Settle on 41..80 with real timers (the fit allowed to run).
      fireEvent.input(inputs[1], { target: { value: '80' } });
      await waitFor(() => expect(inputs[1].value).toBe('80'));
      fireEvent.input(inputs[0], { target: { value: '41' } });
      await waitFor(() => expect(inputs[0].value).toBe('41'));

      vi.useFakeTimers({ toFake: FAKE });
      try {
        // "6" — the partial of "60": crossed, but the quiet window is open.
        fireEvent.input(inputs[1], { target: { value: '6' } });
        await vi.advanceTimersByTimeAsync(100);
        expect(inputs[0].value).toBe('41'); // Start never moved
        expect(inputs[1].value).toBe('6');

        // "60" completes before the window closes: the fit finds a
        // consistent range and has nothing to correct.
        fireEvent.input(inputs[1], { target: { value: '60' } });
        await vi.advanceTimersByTimeAsync(400);
        expect(inputs[0].value).toBe('41');
        expect(inputs[1].value).toBe('60');
      } finally {
        vi.useRealTimers();
      }
    });

    it('collapses a committed cross once the quiet window closes (the old resolution, deferred)', async () => {
      const { container } = renderWizard(); // output 0: 1..400
      await reachStep(container, 1);
      const inputs = container.querySelectorAll('.range-input');

      // Settle on 41..80 first (a cross needs Start above 1).
      fireEvent.input(inputs[1], { target: { value: '80' } });
      await waitFor(() => expect(inputs[1].value).toBe('80'));
      fireEvent.input(inputs[0], { target: { value: '41' } });
      await waitFor(() => expect(inputs[0].value).toBe('41'));

      vi.useFakeTimers({ toFake: FAKE });
      try {
        // Enter an End BELOW Start and pause past the quiet window: the fit
        // runs and collapses Start onto End (a 1-pixel range — the same
        // resolution the instant fit always used, only deferred).
        fireEvent.input(inputs[1], { target: { value: '6' } });
        await vi.advanceTimersByTimeAsync(350);
        expect(inputs[0].value).toBe('6');
        expect(inputs[1].value).toBe('6');
      } finally {
        vi.useRealTimers();
      }
    });

    it('defers an out-of-space keystroke, then clamps to the output length', async () => {
      const { container } = renderWizard(); // output 0: 1..400
      await reachStep(container, 1);
      const inputs = container.querySelectorAll('.range-input');

      vi.useFakeTimers({ toFake: FAKE });
      try {
        fireEvent.input(inputs[1], { target: { value: '999' } });
        await vi.advanceTimersByTimeAsync(100);
        expect(inputs[1].value).toBe('999'); // the partial shows, uncorrected
        await vi.advanceTimersByTimeAsync(250);
        expect(inputs[1].value).toBe('400'); // the fit clamped at the close
      } finally {
        vi.useRealTimers();
      }
    });

    it('keeps the INSTANT fit for slider thumbs (a drag never waits on the window)', async () => {
      const { container } = renderWizard(); // output 0: 1..400, range 1..10
      await reachStep(container, 1);
      const inputs = container.querySelectorAll('.range-input');
      const startThumb = container.querySelector('.slider-start');
      expect(startThumb).not.toBeNull();

      vi.useFakeTimers({ toFake: FAKE });
      try {
        // Drag the Start thumb PAST End: pointer input fits instantly — no
        // debounce window, the anchor stops at the other one.
        fireEvent.input(startThumb, { target: { value: '20' } });
        await vi.advanceTimersByTimeAsync(0);
        expect(startThumb.value).toBe('10');
        expect(inputs[0].value).toBe('10');
      } finally {
        vi.useRealTimers();
      }
    });
  });
});
