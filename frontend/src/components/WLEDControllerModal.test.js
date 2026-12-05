import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, fireEvent, waitFor } from '@testing-library/svelte/svelte5';

import WLEDControllerModal from './WLEDControllerModal.svelte';

// The modal (and the WLEDIdentifyButton it hosts) talks to the backend only
// through api.js — mock every call that surface makes and assert on them.
vi.mock('../lib/api.js', () => ({
  inspectWLEDController: vi.fn(),
  adoptWLEDController: vi.fn(),
  abandonWLEDController: vi.fn(),
  identifyWLEDController: vi.fn(),
  stopIdentifyLEDController: vi.fn(),
  configureWLEDController: vi.fn(),
  stopAllAnimations: vi.fn(),
  applyLEDOutput: vi.fn(),
}));

import {
  inspectWLEDController,
  adoptWLEDController,
  abandonWLEDController,
  identifyWLEDController,
  stopIdentifyLEDController,
  configureWLEDController,
  stopAllAnimations,
  applyLEDOutput,
} from '../lib/api.js';
import { DEV_WLED_CONTROLLER_URL } from '../lib/test-fixtures.js';

// --- Fixtures -------------------------------------------------------------

// A box the scan verified but the user has not adopted yet (what the panel's
// "Available" section hands to the modal).
const DISCOVERED = {
  hostname: 'wled-89273c.local',
  name: 'wled-89273c',
  avahi_name: 'wled-89273c.local',
  lan_url: DEV_WLED_CONTROLLER_URL,
  version: '16.0.1',
};

// An already-adopted controller whose outputs were confirmed at index 1 only.
const ADOPTED = {
  controller_uuid: 'ctrl-1',
  name: 'Living Room WLED',
  avahi_name: 'wled-89273c.local',
  lan_url: DEV_WLED_CONTROLLER_URL,
  connected: true,
  pixel_count: 120,
  configured: true,
  confirmed_outputs: [{ index: 1, label: 'Output 2', pixel_start: 60, pixel_end: 119 }],
};

// A modern box with a PWM output (non-addressable) beside a real strip —
// the shape of the box that first exposed the over-count: the firmware
// total (441) includes 1 pixel of PWM output that can never carry a mapping.
const PWM_BOX_INFO = {
  outputs_model: 'modern',
  name: 'WLED-Vendor',
  version: '16.0.1',
  pixel_count: 441,
  seg_count: 1,
  outputs: [
    { index: 0, label: 'Output 1', type: 42, type_name: 'PWM CCT', pins: [2, 4], pixel_start: 0, pixel_len: 1, addressable: false },
    { index: 1, label: 'Output 2', type: 30, type_name: 'SK6812/WS2814 RGBW', pins: [16], pixel_start: 1, pixel_len: 440, addressable: true },
  ],
};

function pwmBoxOk() {
  return {
    success: true,
    status: 200,
    data: { probe: { name: 'WLED-Vendor', version: '16.0.1' }, outputs: JSON.parse(JSON.stringify(PWM_BOX_INFO)) },
  };
}

// A device that declares two WS2812 outputs of 60 pixels each.
const OUTPUTS_INFO = {
  outputs_model: 'modern',
  name: 'WLED',
  version: '16.0.1',
  pixel_count: 120,
  seg_count: 2,
  segment_out_supported: true,
  outputs: [
    { index: 0, label: 'Output 1', type: 22, type_name: 'WS2812', pins: [32], pixel_start: 0, pixel_len: 60 },
    { index: 1, label: 'Output 2', type: 22, type_name: 'WS2812', pins: [33], pixel_start: 60, pixel_len: 60 },
  ],
};

function inspectOk() {
  return {
    success: true,
    status: 200,
    data: { probe: { name: 'WLED', version: '16.0.1' }, outputs: JSON.parse(JSON.stringify(OUTPUTS_INFO)) },
  };
}

// The adopt endpoint: row created + both outputs confirmed and saved.
function adoptOk() {
  return {
    success: true,
    status: 200,
    data: {
      controller: {
        ...ADOPTED,
        controller_uuid: 'ctrl-1',
        configured: true,
        confirmed_outputs: [
          { index: 0, label: 'Output 1', pixel_start: 0, pixel_end: 59 },
          { index: 1, label: 'Output 2', pixel_start: 60, pixel_end: 119 },
        ],
      },
      configured: true,
      probe: { name: 'WLED', version: '16.0.1' },
    },
  };
}

function renderModal(overrides = {}) {
  const onAdopted = vi.fn();
  const onAbandoned = vi.fn();
  // The wrapper treats a top-level `target` key as Svelte's mount option,
  // so the modal's own `target` prop must travel inside `props`.
  const result = render(WLEDControllerModal, {
    props: {
      open: true,
      target: { adopted: false, controller: { ...DISCOVERED } },
      onAdopted,
      onAbandoned,
      ...overrides,
    },
  });
  return { ...result, onAdopted, onAbandoned };
}

const footerButtons = (container) => [...container.querySelectorAll('.wcm-footer button')];

// Let a resolved mock promise propagate through Svelte's (microtask-based)
// reactivity. Real timers: a macrotask hop. Fake timers: a 0 ms async advance.
async function flush(settled) {
  if (settled) await vi.advanceTimersByTimeAsync(0);
  else await new Promise((r) => setTimeout(r, 0));
}

describe('WLEDControllerModal', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    inspectWLEDController.mockImplementation((url) => Promise.resolve(url === DEV_WLED_CONTROLLER_URL ? inspectOk() : { success: false, status: 400, error: 'bad address' }));
    adoptWLEDController.mockImplementation(() => Promise.resolve(adoptOk()));
    abandonWLEDController.mockImplementation(() => Promise.resolve({ success: true, status: 200, data: { removed_mappings: 0 } }));
    identifyWLEDController.mockImplementation(() => Promise.resolve({ success: true, status: 200, data: { duration: 2 } }));
    stopAllAnimations.mockImplementation(() => Promise.resolve({ success: true }));
    stopIdentifyLEDController.mockImplementation(() => Promise.resolve({ success: true, status: 200, data: { stopped: false } }));
    configureWLEDController.mockImplementation(() => Promise.resolve({ success: true, status: 200, data: { ...ADOPTED, configured: true } }));
    applyLEDOutput.mockImplementation(() =>
      Promise.resolve({ success: true, status: 200, data: { outputs: JSON.parse(JSON.stringify(OUTPUTS_INFO)), types: [] } }),
    );
  });

  describe('Rendering', () => {
    it('renders nothing when closed', () => {
      const { container } = renderModal({ open: false });
      expect(container.querySelector('.wcm-overlay')).toBeNull();
    });

    it('renders nothing without a target', () => {
      const { container } = renderModal({ target: null });
      expect(container.querySelector('.wcm-overlay')).toBeNull();
    });

    it('titles itself after the controller (two lines: action, then name)', async () => {
      const { container } = renderModal({ target: { adopted: true, controller: { ...ADOPTED } } });
      await waitFor(() => {
        const h3 = container.querySelector('.wcm-modal h3');
        expect(h3).not.toBeNull();
        expect(h3.querySelector('br')).not.toBeNull();
        expect(h3.textContent).toContain('Adopt & Configure');
        expect(h3.textContent).toContain('Living Room WLED');
      });
    });

    it('exposes a dialog to assistive tech', async () => {
      const { container } = renderModal();
      await waitFor(() => expect(container.querySelector('[role="dialog"]')).not.toBeNull());
    });
  });

  describe('Inspect (polling the controller)', () => {
    it('polls the controller with its LAN URL when opened', async () => {
      renderModal();
      await flush(false);
      expect(inspectWLEDController).toHaveBeenCalledTimes(1);
      // Not adopted → no UUID argument (undefined keeps the endpoint address-only).
      expect(inspectWLEDController).toHaveBeenCalledWith(DEV_WLED_CONTROLLER_URL, undefined);
    });

    it('shows the polled configuration as static text', async () => {
      const { container } = renderModal();
      await waitFor(() => expect(container.querySelectorAll('.wcm-output-row')).toHaveLength(2));

      const body = container.querySelector('.wcm-body').textContent;
      expect(body).toContain('Firmware: WLED 16.0.1');
      expect(body).toContain(DEV_WLED_CONTROLLER_URL);
      expect(body).toContain('120 pixels');
      expect(body).toContain('modern (0.11+)');

      const rows = [...container.querySelectorAll('.wcm-output-row')].map((r) => r.textContent);
      expect(rows[0]).toContain('Output 1');
      expect(rows[0]).toContain('WS2812 · GPIO 32');
      expect(rows[0]).toContain('0–59 (60 px)');
      expect(rows[1]).toContain('Output 2');
      expect(rows[1]).toContain('60–119 (60 px)');
    });

    it('surfaces a not-a-WLED error and keeps the Adopt button disabled', async () => {
      inspectWLEDController.mockResolvedValueOnce({
        success: false,
        status: 400,
        error: 'that address does not look like a WLED controller',
      });
      const { container } = renderModal();
      await waitFor(() => expect(container.querySelector('.wcm-error')?.textContent).toContain('does not look like a WLED'));
      expect(container.querySelectorAll('.wcm-output-row')).toHaveLength(0);
      expect(footerButtons(container)[0]).toBeDisabled();
    });

    it('surfaces a reachability error when the probe rejects', async () => {
      inspectWLEDController.mockRejectedValueOnce(new Error('fetch failed'));
      const { container } = renderModal();
      await waitFor(() =>
        expect(container.querySelector('.wcm-error')?.textContent).toContain('could not reach the controller'),
      );
      expect(container.querySelectorAll('.wcm-output-row')).toHaveLength(0);
    });

    it('tells the user when the controller declares no outputs', async () => {
      inspectWLEDController.mockResolvedValueOnce({
        success: true,
        status: 200,
        data: { probe: { name: 'WLED', version: '16' }, outputs: { ...OUTPUTS_INFO, outputs: [] } },
      });
      const { container } = renderModal();
      await waitFor(() =>
        expect(container.querySelector('.wcm-body')?.textContent).toContain('declares no LED outputs'),
      );
      expect(container.querySelectorAll('.wcm-output-row')).toHaveLength(0);
      expect(footerButtons(container)[0]).toBeDisabled();
    });
  });

  describe('Refresh', () => {
    it('re-polls the controller when pressed', async () => {
      const { container } = renderModal();
      expect(container.querySelector('.wcm-refresh .masked-icon[data-icon="refresh"]')).toBeTruthy();
      await flush(false); // let the open-time auto-poll settle
      expect(inspectWLEDController).toHaveBeenCalledTimes(1);
      await fireEvent.click(container.querySelector('.wcm-refresh'));
      await flush(false);
      expect(inspectWLEDController).toHaveBeenCalledTimes(2);
      expect(inspectWLEDController).toHaveBeenLastCalledWith(DEV_WLED_CONTROLLER_URL, undefined);
    });

    it('picks up configuration the device changed in the meantime', async () => {
      // The device grew two outputs on its own (a hardware change in WLED's
      // UI): the first poll (open) sees the old config, the refresh the new.
      const changed = {
        success: true,
        status: 200,
        data: {
          probe: { name: 'WLED', version: '17.0.0' },
          outputs: {
            ...OUTPUTS_INFO,
            version: '17.0.0',
            pixel_count: 240,
            seg_count: 4,
            outputs: [
              ...OUTPUTS_INFO.outputs,
              { index: 2, label: 'Output 3', type: 22, type_name: 'WS2812', pins: [35], pixel_start: 120, pixel_len: 60 },
              { index: 3, label: 'Output 4', type: 22, type_name: 'WS2812', pins: [36], pixel_start: 180, pixel_len: 60 },
            ],
          },
        },
      };
      let calls = 0;
      inspectWLEDController.mockImplementation(() =>
        Promise.resolve(++calls === 1 ? inspectOk() : changed),
      );
      const { container } = renderModal();
      await waitFor(() => expect(container.querySelectorAll('.wcm-output-row')).toHaveLength(2));
      await fireEvent.click(container.querySelector('.wcm-refresh'));
      await waitFor(() => expect(container.querySelectorAll('.wcm-output-row')).toHaveLength(4));
      expect(container.querySelector('.wcm-identity')).toHaveTextContent('17.0.0');
      expect(container.querySelector('.wcm-identity')).toHaveTextContent('240 pixels');
    });

    it('shows the refreshing state while the round-trip is in flight', async () => {
      const { container } = renderModal();
      await flush(false); // the open-time auto-poll settles
      let resolvePoll;
      inspectWLEDController.mockImplementationOnce(
        () => new Promise((resolve) => { resolvePoll = resolve; }),
      );
      const btn = container.querySelector('.wcm-refresh');
      await fireEvent.click(btn);
      await flush(false);
      expect(btn).toHaveTextContent('Refreshing…');
      expect(btn).toBeDisabled();
      resolvePoll(inspectOk());
      await flush(false);
      expect(btn).toHaveTextContent('Refresh');
      expect(btn).not.toBeDisabled();
    });
  });

  describe('Output confirmation', () => {
    it('counts every data output the device declares a real type on, with no checkboxes', async () => {
      const { container } = renderModal();
      await waitFor(() => expect(container.querySelectorAll('.wcm-output-row')).toHaveLength(2));
      // The checkbox world is gone: a real device type IS the confirmation.
      expect(container.querySelector('input[type="checkbox"]')).toBeNull();
      const labels = [...container.querySelectorAll('.wcm-wiz-btn')].map((b) => b.textContent);
      expect(labels).toEqual(['Re-configure', 'Re-configure']);
      await waitFor(() => expect(footerButtons(container)[0]).not.toBeDisabled());
    });

    it('trusts the device, not the saved binding, for what is configured', async () => {
      // The device now declares output 0 as None (the strip was removed on
      // the box) even though the saved binding still lists it: the row must
      // read "needs a layout" + [Adopt Output] and not count toward the
      // confirmed set.
      inspectWLEDController.mockImplementation(() =>
        Promise.resolve({
          success: true,
          status: 200,
          data: {
            probe: { name: 'WLED', version: '16.0.1' },
            outputs: {
              ...OUTPUTS_INFO,
              outputs: OUTPUTS_INFO.outputs.map((o) =>
                o.index === 0 ? { ...o, type: 0, type_name: 'None', pixel_len: 0 } : { ...o },
              ),
            },
          },
        }),
      );
      const { container } = renderModal({
        target: {
          adopted: true,
          controller: {
            ...ADOPTED,
            confirmed_outputs: [{ index: 0, label: 'Output 1', pixel_start: 0, pixel_end: 59 }],
          },
        },
      });
      await waitFor(() => expect(container.querySelectorAll('.wcm-output-row')).toHaveLength(2));
      const [row0, row1] = container.querySelectorAll('.wcm-output-row');
      expect(row0.textContent).toContain('needs a layout');
      expect(row0.querySelector('.wcm-wiz-btn')?.textContent).toContain('Adopt Output');
      expect(row1.querySelector('.wcm-wiz-btn')?.textContent).toContain('Re-configure');
      // The stale saved binding is ignored: only the strip's 60 px count.
      expect(container.querySelector('.wcm-identity')).toHaveTextContent('60 pixels');
    });

    it('keeps [Adopt Controller] disabled while no output is configured', async () => {
      // A freshly flashed box: every output declares None.
      inspectWLEDController.mockImplementation(() =>
        Promise.resolve({
          success: true,
          status: 200,
          data: {
            probe: { name: 'WLED', version: '16.0.1' },
            outputs: {
              ...OUTPUTS_INFO,
              outputs: OUTPUTS_INFO.outputs.map((o) => ({ ...o, type: 0, type_name: 'None' })),
            },
          },
        }),
      );
      const { container } = renderModal();
      await waitFor(() => expect(container.querySelectorAll('.wcm-output-row')).toHaveLength(2));
      expect(footerButtons(container)[0]).toBeDisabled();
    });

    it('re-enables [Adopt Controller] after a layout is applied to an unconfigured output', async () => {
      // Both outputs declare None until the wizard's apply writes the cfg;
      // the re-poll after the apply then sees the real type and the output
      // joins the confirmed set.
      let applied = false;
      inspectWLEDController.mockImplementation(() =>
        Promise.resolve({
          success: true,
          status: 200,
          data: {
            probe: { name: 'WLED', version: '16.0.1' },
            types: [{ code: 22, name: 'WS2812', voltage: 5, suggested_ma: 55 }],
            outputs: {
              ...OUTPUTS_INFO,
              outputs: OUTPUTS_INFO.outputs.map((o) =>
                o.index === 1
                  ? { ...o, type: applied ? 22 : 0, type_name: applied ? 'WS2812' : 'None' }
                  : { ...o, type: 0, type_name: 'None' },
              ),
            },
          },
        }),
      );
      applyLEDOutput.mockImplementation(() => {
        applied = true;
        return Promise.resolve({ success: true, status: 200, data: {} });
      });
      const { container } = renderModal();
      await waitFor(() => expect(container.querySelectorAll('.wcm-output-row')).toHaveLength(2));
      expect(footerButtons(container)[0]).toBeDisabled();

      // Open the wizard on the strip output, set a length, apply.
      await fireEvent.click(container.querySelectorAll('.wcm-wiz-btn')[1]);
      await waitFor(() => expect(container.querySelector('.wcm-wizard')).not.toBeNull());
      const lenInput = container.querySelector('.wcm-wizard input[type="number"]');
      await fireEvent.input(lenInput, { target: { value: '60' } });
      const applyBtn = [...container.querySelectorAll('.wcm-wiz-actions button')].find((b) =>
        b.textContent.includes('Adopt this output'),
      );
      await fireEvent.click(applyBtn);
      await flush(false);

      expect(applyLEDOutput).toHaveBeenCalledTimes(1);
      expect(applyLEDOutput).toHaveBeenCalledWith(
        expect.objectContaining({
          url: DEV_WLED_CONTROLLER_URL,
          output_index: 1,
          type: 22,
          start: 60,
          length: 60,
          // The row's type was None, so openWizard keeps the safe 55mA
          // default (the select's change handler is what re-infers it).
          ma_per_led: 55,
        }),
      );
      // The wizard closed and the applied output now counts.
      expect(container.querySelector('.wcm-wizard')).toBeNull();
      await waitFor(() => expect(footerButtons(container)[0]).not.toBeDisabled());
    });
  });

  describe('Addressability (non-addressable outputs)', () => {
    beforeEach(() => {
      inspectWLEDController.mockImplementation(() => Promise.resolve(pwmBoxOk()));
    });

    it('dims the PWM row — no wizard, no Identify, tagged non-addressable — while the strip row keeps its wizard', async () => {
      const { container } = renderModal();
      const rows = await waitFor(() => {
        const r = [...container.querySelectorAll('.wcm-output-row')];
        if (r.length !== 2) throw new Error('rows not ready');
        return r;
      });

      const [pwmRow, stripRow] = rows;
      expect(pwmRow.className).toContain('wcm-output-row--dimmed');
      expect(pwmRow.querySelector('.wcm-wiz-btn')).toBeNull();
      expect(pwmRow.querySelector('.wcm-identify')).toBeDisabled();
      expect(pwmRow.textContent).toContain('non-addressable');
      expect(pwmRow.textContent).toContain('LED type: PWM CCT');

      expect(stripRow.className).not.toContain('wcm-output-row--dimmed');
      // The strip declares a real type on the device → configured → Re-configure.
      expect(stripRow.querySelector('.wcm-wiz-btn')?.textContent).toContain('Re-configure');
      expect(stripRow.textContent).toContain('LED type: SK6812/WS2814 RGBW');
      expect(stripRow.textContent).not.toContain('non-addressable');
    });

    it('never counts the non-addressable row, even a stale saved binding', async () => {
      const { container } = renderModal({
        target: {
          adopted: true,
          controller: {
            ...ADOPTED,
            configured: true,
            confirmed_outputs: [
              { index: 0, label: 'Output 1', pixel_start: 0, pixel_end: 0 },
              { index: 1, label: 'Output 2', pixel_start: 1, pixel_end: 440 },
            ],
          },
        },
      });
      await waitFor(() => expect(container.querySelectorAll('.wcm-output-row')).toHaveLength(2));
      const [pwmRow, stripRow] = container.querySelectorAll('.wcm-output-row');
      // No checkbox world: the dimmed row simply has nothing to confirm.
      expect(pwmRow.querySelector('.wcm-wiz-btn')).toBeNull();
      expect(stripRow.querySelector('.wcm-wiz-btn')?.textContent).toContain('Re-configure');
      // The stale saved binding listed the PWM output; the save must not.
      const saveBtn = footerButtons(container).find((b) => b.textContent.includes('Save Configuration'));
      await waitFor(() => expect(saveBtn.disabled).toBe(false));
      await fireEvent.click(saveBtn);
      await flush(false);
      const payload = configureWLEDController.mock.calls[0][0];
      expect(payload.confirmed_outputs).toEqual([{ index: 1, label: 'Output 2', pixel_start: 1, pixel_end: 440 }]);
    });

    it('reports the sum of the CONFIRMED outputs, not the firmware total', async () => {
      const { container } = renderModal();
      await waitFor(() => expect(container.querySelector('.wcm-identity')?.textContent).toContain('440 pixels'));
      // The firmware's own 441 (which counts the PWM pixel) is not the figure
      // the user maps against.
      expect(container.querySelector('.wcm-identity').textContent).not.toContain('441');
    });

    it('omits the dimmed row from the adopt payload', async () => {
      const { container } = renderModal();
      await waitFor(() => expect(container.querySelectorAll('.wcm-output-row')).toHaveLength(2));
      const [adoptBtn] = footerButtons(container);
      await waitFor(() => expect(adoptBtn.disabled).toBe(false));
      await fireEvent.click(adoptBtn);
      await flush(false);
      expect(adoptWLEDController).toHaveBeenCalledWith(
        expect.objectContaining({
          confirmed_outputs: [expect.objectContaining({ index: 1 })],
        }),
      );
    });
  });

  describe('Drift warning (the strip changed on the device)', () => {
    it('passes the controller UUID on the poll for an adopted box', async () => {
      renderModal({ target: { adopted: true, controller: { ...ADOPTED } } });
      await flush(false);
      expect(inspectWLEDController).toHaveBeenCalledWith(DEV_WLED_CONTROLLER_URL, 'ctrl-1');
    });

    it('renders the warning panel when the poll reports changes', async () => {
      inspectWLEDController.mockImplementation(() =>
        Promise.resolve({
          success: true,
          status: 200,
          data: {
            probe: { name: 'WLED', version: '16.0.1' },
            outputs: { ...OUTPUTS_INFO, outputs: [OUTPUTS_INFO.outputs[1]] },
            changes: [
              {
                index: 1,
                label: 'Output 2',
                type_changed: true,
                old_type_name: 'WS281x RGB',
                new_type_name: 'SK6812/WS2814 RGBW',
                old_len: 30,
                new_len: 10,
                mappings: 2,
                reset: 1,
              },
            ],
          },
        }),
      );
      const { container } = renderModal({ target: { adopted: true, controller: { ...ADOPTED } } });
      const panel = await waitFor(() => {
        const p = container.querySelector('.wcm-changes');
        if (!p) throw new Error('no panel yet');
        return p;
      });
      expect(panel.textContent).toContain('WS281x RGB → SK6812/WS2814 RGBW');
      expect(panel.textContent).toContain('30 → 10 pixels');
      expect(panel.textContent).toContain('1 of 2 LED mapping(s)');
      expect(panel.textContent).toContain('will remove them');
    });

    it('leaves the panel hidden when nothing changed', async () => {
      const { container } = renderModal({ target: { adopted: true, controller: { ...ADOPTED } } });
      await waitFor(() => expect(container.querySelectorAll('.wcm-output-row')).toHaveLength(2));
      expect(container.querySelector('.wcm-changes')).toBeNull();
    });

    it('reports removed mappings in the save note', async () => {
      configureWLEDController.mockResolvedValueOnce({
        success: true,
        status: 200,
        data: { ...ADOPTED, configured: true, removed_mappings: 1 },
      });
      const { container } = renderModal({ target: { adopted: true, controller: { ...ADOPTED } } });
      await waitFor(() => expect(container.querySelectorAll('.wcm-output-row')).toHaveLength(2));
      const saveBtn = footerButtons(container).find((b) => b.textContent.includes('Save Configuration'));
      await waitFor(() => expect(saveBtn.disabled).toBe(false));
      await fireEvent.click(saveBtn);
      await flush(false);
      const note = container.querySelector('.wcm-success')?.textContent;
      expect(note).toContain('1 stale LED mapping(s) removed');
    });
  });

  describe('Adopt', () => {
    it('sends the checked outputs as confirmed pixel ranges', async () => {
      const { container } = renderModal();
      await waitFor(() => expect(footerButtons(container)[0]).not.toBeDisabled());
      await fireEvent.click(footerButtons(container)[0]);
      await flush(false);

      expect(adoptWLEDController).toHaveBeenCalledTimes(1);
      expect(adoptWLEDController).toHaveBeenCalledWith({
        name: 'wled-89273c',
        lan_url: DEV_WLED_CONTROLLER_URL,
        avahi_name: 'wled-89273c.local',
        confirmed_outputs: [
          { index: 0, label: 'Output 1', pixel_start: 0, pixel_end: 59 },
          { index: 1, label: 'Output 2', pixel_start: 60, pixel_end: 119 },
        ],
      });
    });

    it('omits unconfigured outputs from the request', async () => {
      // The device declares output 1 as None: only the strip with a real
      // type joins the confirmed set.
      inspectWLEDController.mockImplementation(() =>
        Promise.resolve({
          success: true,
          status: 200,
          data: {
            probe: { name: 'WLED', version: '16.0.1' },
            outputs: {
              ...OUTPUTS_INFO,
              outputs: OUTPUTS_INFO.outputs.map((o) =>
                o.index === 1 ? { ...o, type: 0, type_name: 'None' } : { ...o },
              ),
            },
          },
        }),
      );
      const { container } = renderModal();
      await waitFor(() => expect(container.querySelectorAll('.wcm-output-row')).toHaveLength(2));
      const [adoptBtn] = footerButtons(container);
      await waitFor(() => expect(adoptBtn.disabled).toBe(false));
      await fireEvent.click(adoptBtn);
      await flush(false);

      const payload = adoptWLEDController.mock.calls[0][0];
      expect(payload.confirmed_outputs).toEqual([{ index: 0, label: 'Output 1', pixel_start: 0, pixel_end: 59 }]);
    });

    it('flips to the adopted view and notifies the parent on success', async () => {
      const { container, onAdopted } = renderModal();
      await waitFor(() => expect(footerButtons(container)[0]).not.toBeDisabled());
      await fireEvent.click(footerButtons(container)[0]);
      await waitFor(() => expect(container.textContent).toContain('Controller adopted'));

      const labels = footerButtons(container).map((b) => b.textContent);
      expect(labels).toContain('Save Configuration');
      expect(labels).toContain('Abandon Controller');
      expect(onAdopted).toHaveBeenCalledTimes(1);
    });

    it('surfaces a configuration failure without losing the adoption', async () => {
      adoptWLEDController.mockResolvedValueOnce({
        success: true,
        status: 200,
        data: {
          controller: { ...ADOPTED, configured: false, confirmed_outputs: [] },
          configured: false,
          configure_error: 'output 0 pixel range out of bounds',
        },
      });
      const { container, onAdopted } = renderModal();
      await waitFor(() => expect(footerButtons(container)[0]).not.toBeDisabled());
      await fireEvent.click(footerButtons(container)[0]);
      await waitFor(() =>
        expect(container.querySelector('.wcm-success')?.textContent).toContain('could not be saved'),
      );
      // The adoption itself held — the view flipped and the parent refreshed.
      expect(footerButtons(container).map((b) => b.textContent)).toContain('Save Configuration');
      expect(onAdopted).toHaveBeenCalledTimes(1);
    });

    it('never calls the API while no output is configured', async () => {
      // Every output declares None: nothing to confirm, so a press must do
      // nothing at all.
      inspectWLEDController.mockImplementation(() =>
        Promise.resolve({
          success: true,
          status: 200,
          data: {
            probe: { name: 'WLED', version: '16.0.1' },
            outputs: {
              ...OUTPUTS_INFO,
              outputs: OUTPUTS_INFO.outputs.map((o) => ({ ...o, type: 0, type_name: 'None' })),
            },
          },
        }),
      );
      const { container } = renderModal();
      await waitFor(() => expect(container.querySelectorAll('.wcm-output-row')).toHaveLength(2));
      const btn = footerButtons(container)[0];
      expect(btn).toBeDisabled();
      await fireEvent.click(btn);
      await flush(false);
      expect(adoptWLEDController).not.toHaveBeenCalled();
    });
  });

  describe('Identify', () => {
    it('sends output -1 for the whole-device button (by address, pre-adopt)', async () => {
      const { getByText } = renderModal();
      await waitFor(() => expect(getByText('Identify (whole device)')).toBeInTheDocument());
      await fireEvent.click(getByText('Identify (whole device)'));
      await flush(false);
      // The module sends the identify hue (the swatch echoes it); the run
      // is a 15 s pulse, whole device, no range.
      expect(identifyWLEDController).toHaveBeenCalledWith(
        expect.objectContaining({
          lan_url: DEV_WLED_CONTROLLER_URL,
          output: -1,
          duration_secs: 15,
        }),
      );
      const call = identifyWLEDController.mock.calls[0][0];
      // Whole-device run: no pixel range — absence means "the whole strip".
      expect(call).not.toHaveProperty('pixel_start');
      expect(call).not.toHaveProperty('pixel_end');
      expect(call.c1).toBeGreaterThan(0);
      expect(call.c1).toBeLessThanOrEqual(0xffffff);
      // The old two-band palette payload is gone (the vendor build drops it).
      expect(call).not.toHaveProperty('c2');
      expect(call).not.toHaveProperty('palette');
      expect(call).not.toHaveProperty('effect');
    });

    it('sends the declared index for a per-output button', async () => {
      const { container } = renderModal();
      await waitFor(() => expect(container.querySelectorAll('.wcm-output-row .wcm-identify')).toHaveLength(2));
      await fireEvent.click(container.querySelectorAll('.wcm-output-row .wcm-identify')[1]);
      await flush(false);
      expect(identifyWLEDController).toHaveBeenCalledWith(
        expect.objectContaining({ lan_url: DEV_WLED_CONTROLLER_URL, output: 1 }),
      );
    });

    it('shows an error when the animation fails to start', async () => {
      identifyWLEDController.mockResolvedValueOnce({
        success: false,
        status: 502,
        error: `cannot reach the controller at ${DEV_WLED_CONTROLLER_URL}`,
      });
      const { container, getByText } = renderModal();
      await waitFor(() => expect(getByText('Identify (whole device)')).toBeInTheDocument());
      await fireEvent.click(getByText('Identify (whole device)'));
      await waitFor(() =>
        expect(container.querySelector('.wcm-identify-error')?.textContent).toContain('cannot reach the controller'),
      );
    });

    it('counts the animation down and resets the button when it finishes', async () => {
      vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
      try {
        const { container, getByText } = renderModal();
        await vi.advanceTimersByTimeAsync(0); // let the inspect promise settle
        await vi.advanceTimersByTimeAsync(0);

        await fireEvent.click(getByText('Identify (whole device)'));
        await vi.advanceTimersByTimeAsync(0);
        let btn = container.querySelector('.wcm-identify-all');
        expect(btn.textContent.trim()).toBe('Identifying… 2s'); // duration: 2 in the mock

        await vi.advanceTimersByTimeAsync(1000);
        btn = container.querySelector('.wcm-identify-all');
        expect(btn.textContent.trim()).toBe('Identifying… 1s');

        await vi.advanceTimersByTimeAsync(1100);
        btn = container.querySelector('.wcm-identify-all');
        expect(btn.textContent.trim()).toBe('Identify (whole device)');
        expect(btn).not.toBeDisabled();
      } finally {
        vi.useRealTimers();
      }
    });
  });

  describe('Save Configuration (adopted view)', () => {
    it('saves every configured range and reports success', async () => {
      const { container, onAdopted } = renderModal({ target: { adopted: true, controller: { ...ADOPTED } } });
      // The saved binding lists output 1 only, but the confirmation is
      // device-derived: the device declares both outputs, so both go.
      await waitFor(() => expect(container.querySelectorAll('.wcm-output-row')).toHaveLength(2));
      await waitFor(() => expect(footerButtons(container).map((b) => b.textContent)).toContain('Save Configuration'));
      await fireEvent.click(footerButtons(container).find((b) => b.textContent.includes('Save Configuration')));
      await flush(false);

      expect(configureWLEDController).toHaveBeenCalledWith({
        controller_uuid: 'ctrl-1',
        confirmed_outputs: [
          { index: 0, label: 'Output 1', pixel_start: 0, pixel_end: 59 },
          { index: 1, label: 'Output 2', pixel_start: 60, pixel_end: 119 },
        ],
      });
      await waitFor(() => expect(container.textContent).toContain('Output configuration saved'));
      expect(onAdopted).toHaveBeenCalledTimes(1);
    });

    it('opens a confirmation overlay on success that the user dismisses (no timeout)', async () => {
      const { container } = renderModal({ target: { adopted: true, controller: { ...ADOPTED } } });
      await waitFor(() => expect(container.querySelectorAll('.wcm-output-row')).toHaveLength(2));
      const saveBtn = footerButtons(container).find((b) => b.textContent.includes('Save Configuration'));
      await waitFor(() => expect(saveBtn.disabled).toBe(false));
      await fireEvent.click(saveBtn);
      const overlay = await waitFor(() => {
        const o = container.querySelector('.wcm-confirm-overlay');
        if (!o) throw new Error('no overlay yet');
        return o;
      });
      expect(overlay.querySelector('.wcm-confirm h3').textContent).toBe('Configuration saved');
      // It stays until dismissed: no timer of its own, so it is still here
      // a beat later.
      await flush(false);
      expect(container.querySelector('.wcm-confirm-overlay')).not.toBeNull();
      // [OK] closes it and the dialog itself remains open.
      await fireEvent.click(overlay.querySelector('.wcm-confirm .btn-success'));
      await flush(false);
      expect(container.querySelector('.wcm-confirm-overlay')).toBeNull();
      expect(container.querySelector('.wcm-modal')).not.toBeNull();
    });

    it('closes the confirmation on a backdrop click', async () => {
      const { container } = renderModal({ target: { adopted: true, controller: { ...ADOPTED } } });
      await waitFor(() => expect(container.querySelectorAll('.wcm-output-row')).toHaveLength(2));
      const saveBtn = footerButtons(container).find((b) => b.textContent.includes('Save Configuration'));
      await waitFor(() => expect(saveBtn.disabled).toBe(false));
      await fireEvent.click(saveBtn);
      const overlay = await waitFor(() => {
        const o = container.querySelector('.wcm-confirm-overlay');
        if (!o) throw new Error('no overlay yet');
        return o;
      });
      await fireEvent.click(overlay); // the backdrop, not the box
      await waitFor(() => expect(container.querySelector('.wcm-confirm-overlay')).toBeNull());
      // The result note remains in the body behind where the overlay was.
      expect(container.querySelector('.wcm-success')?.textContent).toContain('Output configuration saved');
    });
  });

  describe('Abandon', () => {
    it('opens straight onto the confirmation when autoAbandon is set', async () => {
      const { container } = renderModal({
        target: { adopted: true, controller: { ...ADOPTED } },
        autoAbandon: true,
      });
      await waitFor(() => expect(container.querySelector('.wcm-abandon')).not.toBeNull());
      expect(container.querySelector('.wcm-abandon h3').textContent).toBe('Abandon Living Room WLED?');
    });

    it('is only offered for adopted controllers', async () => {
      const { container } = renderModal(); // discovered, not adopted
      await waitFor(() => expect(container.querySelectorAll('.wcm-output-row')).toHaveLength(2));
      expect(container.querySelector('.wcm-abandon-btn')).toBeNull();
    });

    it('gates the confirmation behind re-typing the mDNS name', async () => {
      const { container } = renderModal({ target: { adopted: true, controller: { ...ADOPTED } } });
      await waitFor(() => expect(container.querySelector('.wcm-abandon-btn')).not.toBeNull());
      fireEvent.click(container.querySelector('.wcm-abandon-btn'));

      await waitFor(() => expect(container.querySelector('.wcm-abandon')).not.toBeNull());
      expect(container.querySelector('.wcm-abandon h3').textContent).toBe('Abandon Living Room WLED?');

      const confirmBtn = container.querySelector('.wcm-abandon .btn-danger');
      expect(confirmBtn).toBeDisabled();
      fireEvent.input(container.querySelector('.wcm-abandon-input'), { target: { value: 'wled-89273c' } });
      await flush(false);
      expect(confirmBtn).toBeDisabled(); // a partial / wrong name is not enough
      fireEvent.input(container.querySelector('.wcm-abandon-input'), { target: { value: 'wled-89273c.local' } });
      await waitFor(() => expect(confirmBtn).not.toBeDisabled());
    });

    it('deletes the controller and its mappings, then closes', async () => {
      const { container, onAbandoned } = renderModal({ target: { adopted: true, controller: { ...ADOPTED } } });
      await waitFor(() => expect(container.querySelector('.wcm-abandon-btn')).not.toBeNull());
      fireEvent.click(container.querySelector('.wcm-abandon-btn'));
      await waitFor(() => expect(container.querySelector('.wcm-abandon')).not.toBeNull());
      fireEvent.input(container.querySelector('.wcm-abandon-input'), { target: { value: 'wled-89273c.local' } });
      await waitFor(() => expect(container.querySelector('.wcm-abandon .btn-danger')).not.toBeDisabled());
      await fireEvent.click(container.querySelector('.wcm-abandon .btn-danger'));
      await flush(false);

      expect(abandonWLEDController).toHaveBeenCalledWith('ctrl-1');
      expect(onAbandoned).toHaveBeenCalledTimes(1);
      expect(container.querySelector('.wcm-overlay')).toBeNull();
    });

    it('keeps the dialog open and shows the error when the abandon fails', async () => {
      abandonWLEDController.mockResolvedValueOnce({ success: false, status: 500, error: 'could not delete the controller' });
      const { container } = renderModal({ target: { adopted: true, controller: { ...ADOPTED } } });
      await waitFor(() => expect(container.querySelector('.wcm-abandon-btn')).not.toBeNull());
      fireEvent.click(container.querySelector('.wcm-abandon-btn'));
      await waitFor(() => expect(container.querySelector('.wcm-abandon')).not.toBeNull());
      fireEvent.input(container.querySelector('.wcm-abandon-input'), { target: { value: 'wled-89273c.local' } });
      await waitFor(() => expect(container.querySelector('.wcm-abandon .btn-danger')).not.toBeDisabled());
      await fireEvent.click(container.querySelector('.wcm-abandon .btn-danger'));
      await flush(false);

      expect(container.querySelector('.wcm-overlay')).not.toBeNull();
      expect(container.querySelector('.wcm-error')?.textContent).toContain('could not delete the controller');
    });

    it('cancels with Escape without closing the whole dialog', async () => {
      const { container } = renderModal({ target: { adopted: true, controller: { ...ADOPTED } } });
      await waitFor(() => expect(container.querySelector('.wcm-abandon-btn')).not.toBeNull());
      fireEvent.click(container.querySelector('.wcm-abandon-btn'));
      await waitFor(() => expect(container.querySelector('.wcm-abandon')).not.toBeNull());

      fireEvent.keyDown(container.querySelector('.wcm-abandon-input'), { key: 'Escape' });
      await waitFor(() => expect(container.querySelector('.wcm-abandon')).toBeNull());
      expect(container.querySelector('.wcm-modal')).not.toBeNull(); // main dialog still open
    });
  });

  describe('Closing', () => {
    it('closes with the ✕ button', async () => {
      const { container } = renderModal();
      await waitFor(() => expect(container.querySelector('.wcm-modal')).not.toBeNull());
      fireEvent.click(container.querySelector('.wcm-close'));
      await waitFor(() => expect(container.querySelector('.wcm-overlay')).toBeNull());
    });

    it('closes with Escape', async () => {
      const { container } = renderModal();
      await waitFor(() => expect(container.querySelector('.wcm-modal')).not.toBeNull());
      fireEvent.keyDown(container.querySelector('.wcm-modal'), { key: 'Escape' });
      await waitFor(() => expect(container.querySelector('.wcm-overlay')).toBeNull());
    });

    it('closes when the backdrop is clicked', async () => {
      const { container } = renderModal();
      await waitFor(() => expect(container.querySelector('.wcm-overlay')).not.toBeNull());
      fireEvent.click(container.querySelector('.wcm-overlay'));
      await waitFor(() => expect(container.querySelector('.wcm-overlay')).toBeNull());
    });
  });
});
