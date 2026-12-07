import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { render, fireEvent, waitFor } from '@testing-library/svelte/svelte5';

vi.mock('../lib/api.js', async (importOriginal) => {
  const actual = await importOriginal();
  return {
    ...actual,
    getSettings: vi.fn(),
    rerunSetup: vi.fn(),
    updateMDNSSettings: vi.fn(),
    destroyAndReset: vi.fn(),
    destroyAndResetStaged: vi.fn(),
    destroyStatus: vi.fn(),
    listBooks: vi.fn(),
    listLEDControllers: vi.fn(),
    listDiscoveredWLEDs: vi.fn(),
    inspectWLEDController: vi.fn(),
  };
});

// The four settings panels have their own test files; stub them so the view
// tests exercise the settings-page wiring only.
vi.mock('../components/LibrarySettingsPanel.svelte', () => ({ default: vi.fn(() => null) }));
vi.mock('../components/WLEDSettingsPanel.svelte', () => ({ default: vi.fn(() => null) }));
vi.mock('../components/CoverCachePanel.svelte', () => ({ default: vi.fn(() => null) }));
vi.mock('../components/ImportExportPanel.svelte', () => ({ default: vi.fn(() => null) }));

import {
  getSettings,
  rerunSetup,
  updateMDNSSettings,
  destroyAndReset,
  destroyAndResetStaged,
  destroyStatus,
  listBooks,
  listLEDControllers,
  listDiscoveredWLEDs,
  inspectWLEDController,
} from '../lib/api.js';
import Settings from './Settings.svelte';
import { DEV_WLED_CONTROLLER_URL } from '../lib/test-fixtures.js';
import { DEVICES_PANEL_OPEN_KEY } from '../lib/devices-panel-state.js';

const SETTINGS_DATA = {
  library: {
    name: 'Home Library',
    timezone: 'America/Vancouver',
    sort_by: 'title',
    setup_complete: true,
    fit_clearance_threshold_pct: 15,
    overflow_removal_mode: 'present',
    checkin_auto_navigate: false,
  },
  database: { type: 'sqlite' },
  wled: {
    brightness: 200,
    color_locate: '#123456',
    color_return: '#654321',
    highlight_duration: 20,
    color_missing: '#111111',
    color_override: '#222222',
  },
  mdns: { enabled: true, instance_name: 'simplelibrary', scan_interval_secs: 30 },
  home_assistant: { host: '', token_set: false },
  cover_cache: { enabled: false, path: './covers', cached_count: 0, ol_cached_count: 0, user_uploaded_count: 0, total_size_bytes: 0 },
};

function section(container, heading) {
  return [...container.querySelectorAll('.settings-section')].find(
    (s) => s.querySelector('.section-header h3')?.textContent.includes(heading),
  );
}

// Wait for the settings sections to be rendered, then settle so Svelte has
// fully flushed the async re-render before the test interacts with buttons.
async function loaded(view) {
  await waitFor(() => expect(view.container.textContent).not.toContain('Loading settings...'));
  await new Promise((r) => setTimeout(r, 50));
}

describe('Settings', () => {
  const DISCOVERED_CTRL = {
    controller_uuid: 'ctrl-1',
    name: 'Dev Test Controller',
    lan_url: 'http://localhost:8081',
    avahi_name: 'dev-test.local',
    pixel_count: 60,
    connected: true,
    configured: true,
  };

  // A box the scan verified but the user has not adopted yet.
  // (Keep this const above the destroy-flow tests' fixtures.)
  const DISCOVERED_ENTRY = {
    hostname: 'wled-89273c.local',
    name: 'wled-89273c',
    avahi_name: 'wled-89273c.local',
    lan_url: DEV_WLED_CONTROLLER_URL,
    version: '16.0.1',
  };

  beforeEach(() => {
    vi.clearAllMocks();
    // Each test starts from a fresh user's perspective — the saved
    // accordion choice (lib/devices-panel-state.js) must not leak across tests.
    localStorage.clear();
    window.confirm = vi.fn(() => true);
    window.alert = vi.fn();
    // jsdom makes Location.reload an unforgeable (non-configurable) property,
    // so it cannot be assigned or spied on in place. Replace the whole
    // location object instead (window.location is a configurable accessor).
    vi.stubGlobal('location', { hash: '', reload: vi.fn() });
    window.location.hash = '';
    getSettings.mockResolvedValue({ success: true, data: SETTINGS_DATA });
    // The LibraryDestroyModal's engine paths (hermetic — no real HTTP).
    destroyAndReset.mockResolvedValue({ success: true });
    destroyAndResetStaged.mockResolvedValue({ success: true, data: { active: true, step: 0, step_count: 12, label: 'Starting…' } });
    destroyStatus.mockResolvedValue({ success: true, data: { active: false, done: true, error: null } });
    listBooks.mockResolvedValue({ success: true, data: [] });
    listLEDControllers.mockResolvedValue({ success: true, data: [] });
    listDiscoveredWLEDs.mockResolvedValue({ success: true, data: [] });
    // Harmless inspect payload: the Adopt & Configure modal polls this when a
    // panel button is clicked; no outputs keeps the wiring test quiet.
    inspectWLEDController.mockResolvedValue({
      success: true,
      status: 200,
      data: { probe: { name: 'WLED', version: '16' }, outputs: { outputs_model: 'modern', pixel_count: 0, outputs: [] } },
    });
  });

  it('shows a loading state, then renders the database section from the API', async () => {
    let resolveSettings;
    getSettings.mockImplementation(
      () => new Promise((resolve) => (resolveSettings = resolve)),
    );
    const view = render(Settings);
    expect(view.container.textContent).toContain('Loading settings...');

    resolveSettings({ success: true, data: SETTINGS_DATA });
    await waitFor(() => expect(getSettings).toHaveBeenCalled());
    await waitFor(() => {
      expect(view.container.textContent).not.toContain('Loading settings...');
    });
    const db = section(view.container, 'Database');
    expect(db?.textContent).toContain('sqlite');
  });

  it('toggling the mDNS checkbox persists the new state', async () => {
    updateMDNSSettings.mockResolvedValue({ success: true });
    const view = render(Settings);
    const mdns = await waitFor(() => {
      const s = section(view.container, 'Network Discovery & WLED Controllers');
      if (!s) throw new Error('mdns section not ready');
      return s;
    });
    const checkbox = mdns.querySelector('input[type="checkbox"]');
    expect(checkbox.checked).toBe(true);
    fireEvent.change(checkbox, { target: { checked: false } });
    await waitFor(() => expect(updateMDNSSettings).toHaveBeenCalledWith({ enabled: false }));
    await waitFor(() => expect(checkbox.checked).toBe(false));
  });

  it('re-running the setup wizard confirms, calls the API, and routes to the wizard', async () => {
    rerunSetup.mockResolvedValue({ success: true });
    const view = render(Settings);
    await loaded(view);
    const btn = [...view.container.querySelectorAll('button')].find((b) =>
      b.textContent.includes('Re-run Setup Wizard'),
    );
    fireEvent.click(btn);
    expect(window.confirm).toHaveBeenCalledTimes(1);
    await waitFor(() => expect(rerunSetup).toHaveBeenCalled());
    // (jsdom does not apply location.hash changes, so the route itself is
    // covered by App-level/Playwright testing instead.)
  });

  // (The old bare double-window.confirm() flow was replaced by the shared
  // LibraryDestroyModal — the modal tests below cover both flavours.)

  it('renders the WLED controllers panel in Network Discovery & WLED Controllers, after the mDNS note', async () => {
    listLEDControllers.mockResolvedValue({ success: true, data: [DISCOVERED_CTRL] });
    listDiscoveredWLEDs.mockResolvedValue({ success: true, data: [DISCOVERED_ENTRY] });
    const view = render(Settings);
    await loaded(view);

    const sectionEl = section(view.container, 'Network Discovery & WLED Controllers');
    expect(sectionEl).toBeTruthy();
    const note = [...sectionEl.querySelectorAll('.info-note')].find((p) =>
      p.textContent.includes('mDNS settings'),
    );
    const panel = sectionEl.querySelector('.devices-panel');
    expect(note).toBeTruthy();
    expect(panel).toBeTruthy();
    // The toggle counts available + adopted controllers.
    expect(panel.querySelector('.panel-toggle').textContent).toContain(
      'Discovered WLED Controllers (2)',
    );
    // The panel must sit AFTER the mDNS note within the section.
    expect(note.compareDocumentPosition(panel) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  // A fresh user (no saved choice) lands with the accordion already
  // expanded — adoption is its main job, so no header click should be
  // needed first.
  it('lands the WLED controllers panel expanded when the user has never chosen', async () => {
    const view = render(Settings);
    await loaded(view);
    expect(view.container.querySelector('.devices-content')).not.toBeNull();
  });

  // …and a deliberate collapse survives a reload (the saved choice wins
  // over the default).
  it('honours a saved collapsed WLED controllers panel choice on load', async () => {
    localStorage.setItem(DEVICES_PANEL_OPEN_KEY, 'false');
    const view = render(Settings);
    await loaded(view);
    expect(view.container.querySelector('.devices-content')).toBeNull();
  });

  it('expands into separate Available and Adopted sections when toggled', async () => {
    listLEDControllers.mockResolvedValue({ success: true, data: [DISCOVERED_CTRL] });
    listDiscoveredWLEDs.mockResolvedValue({ success: true, data: [DISCOVERED_ENTRY] });
    // Start collapsed — the new default is open.
    localStorage.setItem(DEVICES_PANEL_OPEN_KEY, 'false');
    const view = render(Settings);
    await loaded(view);

    const toggle = view.container.querySelector('.devices-panel .panel-toggle');
    expect(toggle).toBeTruthy();
    fireEvent.click(toggle);
    await waitFor(() => expect(view.container.querySelector('.devices-content')).not.toBeNull());

    const labels = [...view.container.querySelectorAll('.devices-section-label')].map((l) => l.textContent);
    expect(labels).toContain('Available — not yet adopted');
    expect(labels).toContain('Adopted');

    // The available entry: name + green Available status.
    expect(view.container.textContent).toContain(DISCOVERED_ENTRY.name);
    expect(view.container.textContent).toContain('● Available');
    // The adopted row: name + live connection + pixel count.
    expect(view.container.textContent).toContain(DISCOVERED_CTRL.name);
    expect(view.container.textContent).toContain('● Connected');
    expect(view.container.textContent).toContain('60 pixels');
  });

  it('shows an empty state for each panel section when nothing is present', async () => {
    // Start collapsed — the new default is open.
    localStorage.setItem(DEVICES_PANEL_OPEN_KEY, 'false');
    const view = render(Settings);
    await loaded(view);

    const toggle = view.container.querySelector('.devices-panel .panel-toggle');
    expect(toggle.textContent).toContain('Discovered WLED Controllers (0)');
    fireEvent.click(toggle);
    await waitFor(() => expect(view.container.querySelector('.devices-content')).not.toBeNull());
    // The available section shows the scanning ghost (discovery on + list empty).
    expect(view.container.querySelector('.controller-card--scanning-ghost')).not.toBeNull();
    expect(view.container.textContent).toContain('Scanning for WLED controllers…');
    expect(view.container.textContent).toContain('no un-adopted WLED controllers were found on the network.');
    expect(view.container.textContent).toContain('No WLED controllers have been adopted yet.');
  });

  it('flags adopted controllers whose outputs were never confirmed', async () => {
    listLEDControllers.mockResolvedValue({ success: true, data: [{ ...DISCOVERED_CTRL, configured: false }] });
    // Start collapsed — the new default is open.
    localStorage.setItem(DEVICES_PANEL_OPEN_KEY, 'false');
    const view = render(Settings);
    await loaded(view);

    const toggle = view.container.querySelector('.devices-panel .panel-toggle');
    fireEvent.click(toggle);
    await waitFor(() => expect(view.container.textContent).toContain('⚠ outputs unconfirmed'));
  });

  it('disables the drawer and shows a zero count when mDNS discovery is off', async () => {
    getSettings.mockResolvedValue({
      success: true,
      data: { ...SETTINGS_DATA, mdns: { ...SETTINGS_DATA.mdns, enabled: false } },
    });
    listLEDControllers.mockResolvedValue({ success: true, data: [DISCOVERED_CTRL] });
    listDiscoveredWLEDs.mockResolvedValue({ success: true, data: [DISCOVERED_ENTRY] });
    const view = render(Settings);
    await loaded(view);

    const toggle = view.container.querySelector('.devices-panel .panel-toggle');
    expect(toggle).toBeDisabled();
    expect(toggle.textContent).toContain('Discovered WLED Controllers (0)');
    expect(view.container.querySelector('.devices-content')).toBeNull();
  });

  it('grays out the drawer when the mDNS switch is toggled off', async () => {
    updateMDNSSettings.mockResolvedValue({ success: true });
    listLEDControllers.mockResolvedValue({ success: true, data: [DISCOVERED_CTRL] });
    listDiscoveredWLEDs.mockResolvedValue({ success: true, data: [DISCOVERED_ENTRY] });
    const view = render(Settings);
    await loaded(view);

    const mdnsSection = section(view.container, 'Network Discovery & WLED Controllers');
    const checkbox = mdnsSection.querySelector('input[type="checkbox"]');
    expect(checkbox.checked).toBe(true);
    fireEvent.change(checkbox, { target: { checked: false } });

    await waitFor(() => expect(updateMDNSSettings).toHaveBeenCalledWith({ enabled: false }));
    const toggle = view.container.querySelector('.devices-panel .panel-toggle');
    await waitFor(() => expect(toggle).toBeDisabled());
    expect(toggle.textContent).toContain('Discovered WLED Controllers (0)');
  });

  it('opens the Adopt & Configure modal when a panel button is clicked', async () => {
    listLEDControllers.mockResolvedValue({ success: true, data: [] });
    listDiscoveredWLEDs.mockResolvedValue({ success: true, data: [DISCOVERED_ENTRY] });
    // Start collapsed — the new default is open.
    localStorage.setItem(DEVICES_PANEL_OPEN_KEY, 'false');
    const view = render(Settings);
    await loaded(view);

    const toggle = view.container.querySelector('.devices-panel .panel-toggle');
    fireEvent.click(toggle);
    await waitFor(() => expect(view.container.querySelector('.devices-content')).not.toBeNull());

    const buttons = [...view.container.querySelectorAll('.devices-panel .btn-primary--devices-panel')];
    expect(buttons).toHaveLength(1);
    expect(buttons[0].textContent).toContain('Adopt & Configure');
    fireEvent.click(buttons[0]);

    await waitFor(() => {
      const h3 = view.container.querySelector('.wcm-modal h3');
      expect(h3).not.toBeNull();
      expect(h3.querySelector('br')).not.toBeNull();
      expect(h3.textContent).toContain('Adopt & Configure');
      expect(h3.textContent).toContain(DISCOVERED_ENTRY.name);
    });
  });

  it('re-fetches the controller lists when the server nudges a live discovery change', async () => {
    // The first sweep finds nothing, so the panel counts zero…
    const view = render(Settings);
    await loaded(view);
    expect(listLEDControllers).toHaveBeenCalledTimes(1);
    expect(listDiscoveredWLEDs).toHaveBeenCalledTimes(1);
    expect(view.container.querySelector('.devices-panel .panel-toggle').textContent).toContain(
      'Discovered WLED Controllers (0)',
    );

    // …then the server's scan finds a box and broadcasts wled-discovery-changed
    // (App re-emits it as a window event).
    listDiscoveredWLEDs.mockResolvedValue({ success: true, data: [DISCOVERED_ENTRY] });
    window.dispatchEvent(
      new CustomEvent('wled-discovery-changed', { detail: { reason: 'discovered' } }),
    );

    // Both lists are re-fetched and the panel count updates live.
    await waitFor(() => expect(listDiscoveredWLEDs).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(listLEDControllers).toHaveBeenCalledTimes(2));
    await waitFor(() =>
      expect(view.container.querySelector('.devices-panel .panel-toggle').textContent).toContain(
        'Discovered WLED Controllers (1)',
      ),
    );
  });

  // --- "Destroy & Reset" (the shared LibraryDestroyModal, both flavours) ---
  function dangerButton(container) {
    return [...container.querySelectorAll('.danger-zone button')].find((b) =>
      b.textContent.includes('Destroy & Reset'),
    );
  }

  it('opens the destroy modal from [Destroy & Reset] — no native double-confirm', async () => {
    const view = render(Settings);
    await loaded(view);

    fireEvent.click(dangerButton(view.container));

    await waitFor(() => expect(view.container.querySelector('.destroy-modal')).not.toBeNull());
    expect(view.container.textContent).toContain('permanently deletes your existing library');
    // The modal replaces the old bare double window.confirm() — the trigger
    // must not call it.
    expect(window.confirm).not.toHaveBeenCalled();
  });

  it('gates [Confirm, Destroy] on the typed library name (case-insensitive)', async () => {
    const view = render(Settings);
    await loaded(view);
    fireEvent.click(dangerButton(view.container));

    const confirmBtn = await waitFor(() => {
      const b = [...view.container.querySelectorAll('.destroy-modal button')].find((x) =>
        x.textContent.includes('Confirm, Destroy'),
      );
      expect(b).toBeDefined();
      return b;
    });
    expect(confirmBtn.disabled).toBe(true);

    await fireEvent.input(view.container.querySelector('#destroy-confirm-name'), {
      target: { value: 'home library' },
    });
    // The named library matches case-insensitively — but a wrong name does not.
    await waitFor(() => expect(confirmBtn.disabled).toBe(false));
    await fireEvent.input(view.container.querySelector('#destroy-confirm-name'), {
      target: { value: 'Wrong Name' },
    });
    await waitFor(() => expect(confirmBtn.disabled).toBe(true));
  });

  it('sqlite flavour: a completed one-shot destroy re-reads settings, then lands in the wizard', async () => {
    const view = render(Settings);
    await loaded(view);
    const firstLoad = getSettings.mock.calls.length;

    fireEvent.click(dangerButton(view.container));
    const confirmBtn = await waitFor(() => {
      const b = [...view.container.querySelectorAll('.destroy-modal button')].find((x) =>
        x.textContent.includes('Confirm, Destroy'),
      );
      expect(b).toBeDefined();
      return b;
    });
    await fireEvent.input(view.container.querySelector('#destroy-confirm-name'), {
      target: { value: 'Home Library' },
    });
    await waitFor(() => expect(confirmBtn.disabled).toBe(false));

    // The destroy succeeded — but the library is now fresh + unwalked.
    getSettings.mockResolvedValue({
      success: true,
      data: { ...SETTINGS_DATA, library: { ...SETTINGS_DATA.library, setup_complete: false } },
    });
    fireEvent.click(confirmBtn);

    await waitFor(() => expect(destroyAndReset).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(getSettings).toHaveBeenCalledTimes(firstLoad + 1));
    await waitFor(() => expect(window.location.hash).toBe('wizard'));
    await waitFor(() => expect(window.location.reload).toHaveBeenCalled());
  });

  it('couchdb flavour: the staged destroy (not the one-shot) runs, then lands in the wizard', async () => {
    getSettings.mockResolvedValue({
      success: true,
      data: {
        ...SETTINGS_DATA,
        database: { type: 'couchdb' },
        library: { ...SETTINGS_DATA.library, setup_complete: false },
      },
    });
    const view = render(Settings);
    await loaded(view);
    const firstLoad = getSettings.mock.calls.length;

    fireEvent.click(dangerButton(view.container));
    // The couchdb flavour renders the staged progress bar.
    await waitFor(() => expect(view.container.querySelector('#destroy-confirm-name')).not.toBeNull());
    const confirmBtn = [...view.container.querySelectorAll('.destroy-modal button')].find((x) =>
      x.textContent.includes('Confirm, Destroy'),
    );
    await fireEvent.input(view.container.querySelector('#destroy-confirm-name'), {
      target: { value: 'Home Library' },
    });
    await waitFor(() => expect(confirmBtn.disabled).toBe(false));
    fireEvent.click(confirmBtn);

    await waitFor(() => expect(destroyAndResetStaged).toHaveBeenCalledTimes(1));
    expect(destroyAndReset).not.toHaveBeenCalled();
    await waitFor(() => expect(destroyStatus).toHaveBeenCalled());
    await waitFor(() => expect(getSettings).toHaveBeenCalledTimes(firstLoad + 1));
    await waitFor(() => expect(window.location.reload).toHaveBeenCalled());
  });

  it('cancelling the modal changes nothing (no wizard redirect)', async () => {
    const view = render(Settings);
    await loaded(view);
    const firstLoad = getSettings.mock.calls.length;

    fireEvent.click(dangerButton(view.container));
    const cancelBtn = await waitFor(() => {
      const b = [...view.container.querySelectorAll('.destroy-modal button')].find((x) =>
        x.textContent.trim() === 'Cancel',
      );
      expect(b).toBeDefined();
      return b;
    });
    fireEvent.click(cancelBtn);

    await waitFor(() => expect(view.container.querySelector('.destroy-modal')).toBeNull());
    // The re-read ran (setup_complete still true) — so no navigation.
    await waitFor(() => expect(getSettings).toHaveBeenCalledTimes(firstLoad + 1));
    expect(window.location.hash).toBe('');
    expect(window.location.reload).not.toHaveBeenCalled();
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });
});
