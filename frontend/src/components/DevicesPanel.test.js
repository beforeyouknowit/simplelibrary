import { describe, it, expect, vi } from 'vitest';
import { render, fireEvent } from '@testing-library/svelte/svelte5';
import DevicesPanel from './DevicesPanel.svelte';

describe('DevicesPanel', () => {
  const mockControllers = [
    { controller_uuid: '1', name: 'Living Room WLED', lan_url: 'http://wled-1.local', connected: true, pixel_count: 300 },
    { controller_uuid: '2', name: 'Bedroom WLED', lan_url: null, connected: false, pixel_count: 150 },
  ];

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

  it('shows controller cards when panel is open', () => {
    const { container } = render(DevicesPanel, {
      controllers: mockControllers,
      showPanel: true,
    });

    // The scanning ghost (empty discovered list) is a placeholder, not a card.
    const cards = container.querySelectorAll('.controller-card:not(.controller-card--scanning-ghost)');
    expect(cards).toHaveLength(2);
  });

  it('displays connected status correctly', () => {
    const { getByText, container } = render(DevicesPanel, {
      controllers: mockControllers,
      showPanel: true,
    });

    expect(getByText('● Connected')).toBeInTheDocument();
    expect(getByText('○ Offline')).toBeInTheDocument();
  });

  it('displays pixel count when available', () => {
    const { getByText } = render(DevicesPanel, {
      controllers: mockControllers,
      showPanel: true,
    });

    expect(getByText('300 pixels')).toBeInTheDocument();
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
        { hostname: 'wled-x.local', name: 'New Box', avahi_name: 'wled-x.local', lan_url: 'http://10.0.0.5' },
      ],
      showPanel: true,
    });

    expect(queryByText(/Scanning for WLED controllers/)).not.toBeInTheDocument();
    expect(getByText('New Box')).toBeInTheDocument();
  });

  it('counts available + adopted in the toggle label', () => {
    const discovered = [
      { hostname: 'wled-x.local', name: 'New Box', avahi_name: 'wled-x.local', lan_url: 'http://10.0.0.5' },
    ];
    const { getByText } = render(DevicesPanel, {
      controllers: mockControllers,
      discovered,
      showPanel: false,
    });

    expect(getByText(/Discovered WLED Controllers \(3\)/)).toBeInTheDocument();
  });

  it('renders available entries with an Adopt & Configure button that fires onOpenConfig', async () => {
    const discovered = [
      { hostname: 'wled-x.local', name: 'New Box', avahi_name: 'wled-x.local', lan_url: 'http://10.0.0.5', version: '16.0.1' },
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
