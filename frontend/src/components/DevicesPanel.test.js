import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, fireEvent, waitFor } from '@testing-library/svelte/svelte5';
import DevicesPanel from './DevicesPanel.svelte';

// The panel (and the WLEDIdentifyButton each row hosts) talks to the
// backend only through api.js — mock every call that surface makes.
vi.mock('../lib/api.js', () => ({
  getLEDControllerOutputs: vi.fn(),
  identifyWLEDController: vi.fn(),
  stopIdentifyLEDController: vi.fn(),
}));

import { getLEDControllerOutputs, identifyWLEDController, stopIdentifyLEDController } from '../lib/api.js';

describe('DevicesPanel', () => {
  const mockControllers = [
    { controller_uuid: '1', name: 'Living Room WLED', lan_url: 'http://wled-1.local', connected: true, pixel_count: 300 },
    { controller_uuid: '2', name: 'Bedroom WLED', lan_url: null, connected: false, pixel_count: 150 },
  ];

  beforeEach(() => {
    vi.clearAllMocks();
    // No live outputs by default: the adopted rows render their identity
    // without per-output lines (the panel tolerates an empty report).
    getLEDControllerOutputs.mockImplementation(() =>
      Promise.resolve({ success: true, status: 200, data: { source: 'live', outputs: { outputs: [] } } }),
    );
    identifyWLEDController.mockResolvedValue({ success: true, status: 200, data: { duration: 2 } });
    stopIdentifyLEDController.mockResolvedValue({ success: true, status: 200, data: { stopped: true } });
  });

  it('renders the toggle button with controller count', () => {
    const { getByText } = render(DevicesPanel, {
      controllers: mockControllers,
      showPanel: false,
    });

    expect(getByText(/Discovered WLED Controllers \(2\)/)).toBeInTheDocument();
  });

  it('shows collapse arrow when panel is open', () => {
    const { getByText } = render(DevicesPanel, {
      controllers: mockControllers,
      showPanel: true,
    });

    expect(getByText(/▲/)).toBeInTheDocument();
  });

  it('shows expand arrow when panel is closed', () => {
    const { getByText } = render(DevicesPanel, {
      controllers: mockControllers,
      showPanel: false,
    });

    expect(getByText(/▼/)).toBeInTheDocument();
  });

  it('defaults to open when no showPanel is provided', () => {
    // Adoption is the panel's main job — a consumer that doesn't pass an
    // explicit state lands expanded (content visible without a click).
    const { container } = render(DevicesPanel, {
      controllers: [],
      discovered: [],
    });

    expect(container.querySelector('.devices-content')).not.toBeNull();
    expect(container.querySelector('.panel-toggle').textContent).toContain('▲');
  });

  it('dispatches toggle event when button is clicked', async () => {
    const { component } = render(DevicesPanel, {
      controllers: mockControllers,
      showPanel: false,
    });

    let dispatchedEvent = null;
    component.$on('toggle', (e) => { dispatchedEvent = e; });

    const button = document.querySelector('.panel-toggle');
    await fireEvent.click(button);

    expect(dispatchedEvent).toBeDefined();
  });

  it('hides content when panel is closed', () => {
    const { container } = render(DevicesPanel, {
      controllers: mockControllers,
      showPanel: false,
    });

    expect(container.querySelector('.devices-content')).toBeNull();
  });

  it('renders one row per adopted controller in the adopted table', async () => {
    const { container } = render(DevicesPanel, {
      controllers: mockControllers,
      showPanel: true,
    });

    const rows = await waitFor(() => {
      const r = container.querySelectorAll('.dp-table .dp-row');
      if (r.length !== 2) throw new Error('rows not ready');
      return r;
    });
    expect(rows[0].textContent).toContain('Living Room WLED');
    expect(rows[1].textContent).toContain('Bedroom WLED');
  });

  it('renders the live per-output lines and totals from the report', async () => {
    getLEDControllerOutputs.mockImplementation((uuid) =>
      Promise.resolve(
        uuid === '1'
          ? {
              success: true,
              status: 200,
              data: {
                source: 'live',
                outputs: {
                  outputs: [
                    { index: 0, label: 'Output 1', type: 30, type_name: 'SK6812/WS2814 RGBW', addressable: true, pins: [16], pixel_start: 1, pixel_len: 144 },
                    { index: 1, label: 'Output 2', type: 42, type_name: 'PWM CCT', addressable: false, pins: [2], pixel_start: 0, pixel_len: 1 },
                  ],
                },
              },
            }
          : { success: true, status: 200, data: { source: 'live', outputs: { outputs: [] } } },
      ),
    );
    const { container } = render(DevicesPanel, {
      controllers: mockControllers,
      showPanel: true,
    });

    const row = await waitFor(() => {
      const r = container.querySelector('.dp-row');
      if (!r || !r.textContent.includes('SK6812')) throw new Error('report not rendered yet');
      return r;
    });
    expect(row.textContent).toContain('Output 1 — SK6812/WS2814 RGBW · px 1–144 · GPIO 16');
    expect(row.textContent).toContain('Output 2 — PWM CCT · not managed');
    expect(row.textContent).toContain('2 output(s)');
  });

  it('renders a friendly error line (with the HTTP status) when the outputs read fails', async () => {
    getLEDControllerOutputs.mockImplementation((uuid) =>
      Promise.resolve(
        uuid === '1'
          ? { success: false, status: 502, error: 'cannot reach the controller at http://192.0.2.50: dial tcp i/o timeout' }
          : { success: true, status: 200, data: { source: 'live', outputs: { outputs: [] } } },
      ),
    );
    const { container } = render(DevicesPanel, {
      controllers: mockControllers,
      showPanel: true,
    });
    await waitFor(() => {
      expect(container.textContent).toContain("Sorry, couldn't read the controller (HTTP 502)");
    });
    // The raw server error (URLs, TCP details) is logged, not shown.
    expect(container.textContent).not.toContain('dial tcp');
  });

  it('displays connected status correctly', () => {
    const { getByText } = render(DevicesPanel, {
      controllers: mockControllers,
      showPanel: true,
    });

    expect(getByText('● Connected')).toBeInTheDocument();
    expect(getByText('○ Offline')).toBeInTheDocument();
  });

  it('shows the scanning ghost for the available section when nothing is discovered', () => {
    const { getByText } = render(DevicesPanel, {
      controllers: [],
      discovered: [],
      showPanel: true,
    });

    expect(getByText(/Scanning for WLED controllers/)).toBeInTheDocument();
    // The pre-existing empty-state sentence survives as the ghost's sub-line.
    expect(getByText(/no un-adopted WLED controllers were found/)).toBeInTheDocument();
    expect(getByText(/No WLED controllers have been adopted yet/)).toBeInTheDocument();
  });

  it('clears the scanning ghost the moment a discovered controller lands', () => {
    const { queryByText, getByText } = render(DevicesPanel, {
      controllers: [],
      discovered: [
        { hostname: 'wled-x.local', name: 'New Box', avahi_name: 'wled-x.local', lan_url: 'http://192.0.2.5' },
      ],
      showPanel: true,
    });

    expect(queryByText(/Scanning for WLED controllers/)).not.toBeInTheDocument();
    expect(getByText('New Box')).toBeInTheDocument();
  });

  it('counts available + adopted in the toggle label', () => {
    const discovered = [
      { hostname: 'wled-x.local', name: 'New Box', avahi_name: 'wled-x.local', lan_url: 'http://192.0.2.5' },
    ];
    const { getByText } = render(DevicesPanel, {
      controllers: mockControllers,
      discovered,
      showPanel: false,
    });

    expect(getByText(/Discovered WLED Controllers \(3\)/)).toBeInTheDocument();
  });

  it('hides a discovered entry that duplicates an already-adopted controller', () => {
    const discovered = [
      // Same address as the adopted row (scheme/port differences ignored).
      { hostname: 'wled-1.local', name: 'Dup By URL', avahi_name: 'wled-1.local', lan_url: 'http://wled-1.local:80' },
      // Same mDNS name as the adopted row.
      { hostname: 'other.local', name: 'Dup By Name', avahi_name: 'wled-1.local', lan_url: 'http://192.0.2.9' },
      // Genuinely new.
      { hostname: 'wled-x.local', name: 'Fresh Box', avahi_name: 'wled-x.local', lan_url: 'http://192.0.2.5' },
    ];
    const { container, queryByText } = render(DevicesPanel, {
      controllers: [{ controller_uuid: '1', name: 'Living Room WLED', lan_url: 'http://wled-1.local', avahi_name: 'wled-1.local', connected: true }],
      discovered,
      showPanel: true,
    });

    expect(queryByText('Dup By URL')).not.toBeInTheDocument();
    expect(queryByText('Dup By Name')).not.toBeInTheDocument();
    expect(getByTextSafe(container, 'Fresh Box')).toBeInTheDocument();
  });

  it('renders available entries with an Adopt & Configure button that fires onOpenConfig', async () => {
    const discovered = [
      { hostname: 'wled-x.local', name: 'New Box', avahi_name: 'wled-x.local', lan_url: 'http://192.0.2.5', version: '16.0.1' },
    ];
    let seen = null;
    const { container, getByText } = render(DevicesPanel, {
      controllers: [],
      discovered,
      showPanel: true,
      onOpenConfig: (t) => { seen = t; },
    });

    expect(getByText('● Available')).toBeInTheDocument();
    const buttons = container.querySelectorAll('.devices-panel .btn-primary--devices-panel');
    expect(buttons).toHaveLength(1);
    await fireEvent.click(buttons[0]);
    expect(seen).not.toBeNull();
    expect(seen.adopted).toBe(false);
    expect(seen.controller.hostname).toBe('wled-x.local');
  });

  it('fires [Configure] with the adopted flag and [Abandon] with autoAbandon', async () => {
    const controllers = [{ controller_uuid: '1', name: 'Living Room WLED', lan_url: 'http://wled-1.local', connected: true, configured: true }];
    const seen = [];
    const { container } = render(DevicesPanel, {
      controllers,
      discovered: [],
      showPanel: true,
      onOpenConfig: (t) => seen.push(t),
    });

    const labels = await waitFor(() => {
      const l = [...container.querySelectorAll('.dp-row-actions button')].map((b) => b.textContent.trim());
      if (!l.includes('Configure') || !l.includes('Abandon')) throw new Error('actions not ready');
      return l;
    });
    expect(labels).toContain('Identify');
    expect(labels).toContain('Re-provision');

    const [configureBtn, identifyBtn, reprovBtn, abandonBtn] = container.querySelectorAll('.dp-row-actions button');
    await fireEvent.click(configureBtn);
    expect(seen[0]).toEqual({ adopted: true, controller: expect.objectContaining({ controller_uuid: '1' }) });
    // [Abandon] opens the same dialog but straight onto the confirm step.
    await fireEvent.click(abandonBtn);
    expect(seen[1]).toEqual({ adopted: true, autoAbandon: true, controller: expect.objectContaining({ controller_uuid: '1' }) });
    // [Re-provision] is the reserved slot: rendered but inert.
    expect(reprovBtn).toBeDisabled();
    expect(identifyBtn).not.toBeDisabled();
  });

  it('shows the unconfirmed badge for unconfigured adopted controllers', () => {
    const controllers = [{ controller_uuid: '9', name: 'X', connected: true, pixel_count: 10, configured: false }];
    const { getByText } = render(DevicesPanel, {
      controllers,
      discovered: [],
      showPanel: true,
    });

    expect(getByText('⚠ outputs unconfirmed')).toBeInTheDocument();
  });

  it('uses lan_url when name is missing', () => {
    const controllers = [{ controller_uuid: '1', lan_url: 'http://unknown.local', connected: false, pixel_count: 0 }];
    const { getByText } = render(DevicesPanel, {
      controllers,
      showPanel: true,
    });

    expect(getByText('http://unknown.local')).toBeInTheDocument();
  });

  it('shows "Unknown Controller" when both name and lan_url are missing', () => {
    const controllers = [{ controller_uuid: '1', connected: false, pixel_count: 0 }];
    const { getByText } = render(DevicesPanel, {
      controllers,
      showPanel: true,
    });

    expect(getByText('Unknown Controller')).toBeInTheDocument();
  });

  it('is disabled and shows (0) when disabled', () => {
    const { container } = render(DevicesPanel, {
      controllers: mockControllers,
      showPanel: false,
      disabled: true,
    });

    const button = container.querySelector('.panel-toggle');
    expect(button).toBeDisabled();
    expect(button.textContent).toContain('Discovered WLED Controllers (0)');
  });

  it('stays collapsed (and shows 0) when disabled while open', () => {
    const { container } = render(DevicesPanel, {
      controllers: mockControllers,
      showPanel: true,
      disabled: true,
    });

    expect(container.querySelector('.devices-content')).toBeNull();
    expect(container.querySelector('.panel-toggle').textContent).toContain('(0)');
    expect(container.querySelector('.panel-toggle').textContent).toContain('▼');
  });

  it('does not dispatch toggle when disabled', async () => {
    const { component, container } = render(DevicesPanel, {
      controllers: mockControllers,
      showPanel: false,
      disabled: true,
    });

    let dispatched = null;
    component.$on('toggle', (e) => { dispatched = e; });
    await fireEvent.click(container.querySelector('.panel-toggle'));
    expect(dispatched).toBeNull();
  });
});

// testing-library's getByText throws when the text is split across several
// nodes; a direct container search keeps the duplicate-hiding test readable.
function getByTextSafe(container, text) {
  const el = [...container.querySelectorAll('*')].find((n) => n.childElementCount === 0 && n.textContent === text);
  if (!el) throw new Error(`no element with text ${text}`);
  return el;
}
