import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, fireEvent, waitFor, act } from '@testing-library/svelte/svelte5';
import SetupWizard from './SetupWizard.svelte';
import FullLibraryBackup from '../components/FullLibraryBackup.svelte';

// The Import Existing Library pane embeds FullLibraryBackup, whose restore
// flow goes through the API module + the hash/upload transport: mock both
// so the pane tests exercise the wizard's pane wiring, not the network.
vi.mock('../lib/api.js', () => ({
  backupDownloadUrl: (format = 'zip') => `/api/backup/export?format=${format}`,
  backupUploadUrl: () => '/api/backup/upload/',
  prepareBackupRestore: vi.fn(),
  commitBackupRestore: vi.fn(),
  // The destroy modal's confirm paths (the wizard's own destroy triggers
  // use raw fetch for verify; the modal component uses the module).
  destroyAndReset: vi.fn(),
  destroyAndResetStaged: vi.fn(),
  destroyStatus: vi.fn(),
  listBooks: vi.fn(async () => ({ success: true, data: [] })),
  // The LED Discovery step's component tree (SetupWLEDStep + the identify
  // buttons) — defaults return empty success envelopes so the step renders
  // its empty/manual state without network traffic.
  listLEDControllers: vi.fn(async () => ({ success: true, data: [] })),
  listDiscoveredWLEDs: vi.fn(async () => ({ success: true, data: [] })),
  scanNetworkDevices: vi.fn(async () => ({ success: true })),
  getLEDControllerOutputsByURL: vi.fn(async () => ({ success: true, data: null })),
  getLEDControllerOutputs: vi.fn(async () => ({ success: true, data: null })),
  applyLEDOutput: vi.fn(async () => ({ success: true, data: null, status: 200 })),
  adoptWLEDController: vi.fn(async () => ({ success: true, data: null, status: 200 })),
  identifyWLEDController: vi.fn(async () => ({ success: true, data: { mode: 'timed' } })),
  stopIdentifyLEDController: vi.fn(async () => ({ success: true, data: { mode: 'timed' } })),
}));

vi.mock('../lib/backup-upload.js', () => ({
  hashFile: vi.fn(),
  uploadBackupFile: vi.fn(),
  UPLOAD_CHUNK_SIZE: 1024 * 1024,
}));

import {
  prepareBackupRestore,
  commitBackupRestore,
  destroyAndReset,
  listLEDControllers,
  listDiscoveredWLEDs,
  getLEDControllerOutputsByURL,
  getLEDControllerOutputs,
  applyLEDOutput,
  adoptWLEDController,
  identifyWLEDController,
} from '../lib/api.js';
import { hashFile, uploadBackupFile } from '../lib/backup-upload.js';

// SetupWizard talks to the API via raw fetch (the global fetch mock comes
// from src/tests/setup.js) — helpers below drive and inspect it.
function mockConfig(data = { library_name: '', timezone: 'America/Vancouver', setup_complete: false }) {
  fetch.mockResolvedValueOnce({
    ok: true,
    status: 200,
    json: () => Promise.resolve({ success: true, data }),
  });
}

// onMount fetches /api/settings SECOND (after /api/config), so this helper
// must always be queued after mockConfig. `database` is the settings
// `database` object shape (the wizard pre-fill contract).
function mockSettings(database = { type: 'sqlite', path: '', host: '', port: '', user: '', pass: '', pass_set: false, charset: 'utf-8' }) {
  fetch.mockResolvedValueOnce({
    ok: true,
    status: 200,
    json: () => Promise.resolve({ success: true, data: { database } }),
  });
}

// onMount fetches /api/stats THIRD (after /api/config + /api/settings) for
// the "existing library" content probe — queue it LAST. Any content flips
// the wizard into re-run mode (the pill, the check-in card, no demo box).
function mockStats(totalBooks = 0, totalShelves = 0) {
  fetch.mockResolvedValueOnce({
    ok: true,
    status: 200,
    json: () => Promise.resolve({ success: true, data: { total_books: totalBooks, total_shelves: totalShelves } }),
  });
}

function setupFetchCalls() {
  return fetch.mock.calls.filter((c) => String(c[0]).includes('/api/setup'));
}

function settingsFetchCalls() {
  return fetch.mock.calls.filter((c) => String(c[0]).includes('/api/settings'));
}

function configFetchCalls() {
  return fetch.mock.calls.filter((c) => String(c[0]).includes('/api/database/config'));
}

function verifyFetchCalls() {
  return fetch.mock.calls.filter((c) => String(c[0]).includes('/api/database/verify'));
}

function setupBody(call) {
  return JSON.parse(call[1].body);
}

function databaseBody(call) {
  return JSON.parse(call[1].body);
}

// Svelte 5 flushes DOM updates asynchronously, so every step transition is
// awaited on the DOM state itself (not a fixed tick count).
async function goToDbStep(view) {
  fireEvent.click(view.getByText('Get Started'));
  await waitFor(() => expect(view.container.textContent).toContain('Choose Your Database'));
  // onMount fetches /api/settings AFTER /api/config and applies the pre-fill
  // (which overwrites the form state) when it resolves — settle that first so
  // step-1 interactions and assertions run against the final form values.
  await waitFor(() => expect(settingsFetchCalls()).toHaveLength(1));
  await new Promise((resolve) => setTimeout(resolve, 0));
}

async function goToDetailsStep(view) {
  await goToDbStep(view);
  fireEvent.click(view.getByText('Next'));
  await waitFor(() => expect(view.container.querySelector('#wizard-library-name')).not.toBeNull());
}

// Advances to the LED step and waits for the card's async controller-list
// load to settle. The existing-mode card has no select, so the wait is on
// the card text only.
async function goToLEDStep(view, existing = false) {
  await goToDetailsStep(view);
  fireEvent.click(view.getByText('Next'));
  await waitFor(() =>
    expect(view.container.textContent).toContain(
      existing ? 'Your WLED controllers' : 'Adopt your first LED controller',
    ),
  );
  if (!existing) {
    await waitFor(() => expect(view.container.querySelector('#sws-controller')).not.toBeNull());
  }
  await new Promise((resolve) => setTimeout(resolve, 0));
}

// Selects the CouchDB option and awaits the connection form.
async function selectCouchDb(view) {
  const couch = [...view.container.querySelectorAll('.db-option')].find((b) =>
    b.textContent.includes('CouchDB'),
  );
  fireEvent.click(couch);
  await waitFor(() => expect(view.container.querySelector('#wizard-db-host')).not.toBeNull());
}

// Fills the connection form with a syntactically valid (unreachable) CouchDB.
function fillDbForm(view, { host = '192.0.2.20', port = '5984', user = 'admin', pass = '' } = {}) {
  fireEvent.input(view.container.querySelector('#wizard-db-host'), { target: { value: host } });
  fireEvent.input(view.container.querySelector('#wizard-db-port'), { target: { value: port } });
  fireEvent.input(view.container.querySelector('#wizard-db-user'), { target: { value: user } });
  if (pass !== undefined && pass !== '') {
    fireEvent.input(view.container.querySelector('#wizard-db-pass'), { target: { value: pass } });
  }
}

// Routes the wizard's database endpoints (verify/config); everything else
// resolves the generic success envelope.
function mockDatabaseEndpoints({ verifyOk = true, verifyError = '', configOk = true } = {}) {
  fetch.mockImplementation((url) => {
    const u = String(url);
    if (u.includes('/api/database/verify')) {
      return Promise.resolve({
        ok: true,
        status: 200,
        json: () => Promise.resolve({ success: true, data: { ok: verifyOk, error: verifyError } }),
      });
    }
    if (u.includes('/api/database/config')) {
      return Promise.resolve({
        ok: configOk,
        status: configOk ? 200 : 500,
        json: () => Promise.resolve({ success: configOk, error: configOk ? '' : 'save failed' }),
      });
    }
    return Promise.resolve({ ok: true, status: 200, json: () => Promise.resolve({ success: true }) });
  });
}

describe('SetupWizard', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    // clearAllMocks keeps implementations, so re-pin the LED-step mock
    // defaults on every test.
    listLEDControllers.mockResolvedValue({ success: true, data: [] });
    listDiscoveredWLEDs.mockResolvedValue({ success: true, data: [] });
    getLEDControllerOutputsByURL.mockResolvedValue({ success: true, data: null });
    getLEDControllerOutputs.mockResolvedValue({ success: true, data: null });
    applyLEDOutput.mockResolvedValue({ success: true, data: null, status: 200 });
    adoptWLEDController.mockResolvedValue({ success: true, data: null, status: 200 });
    identifyWLEDController.mockResolvedValue({ success: true, data: { mode: 'timed' } });
    fetch.mockReset();
    fetch.mockResolvedValue({ ok: true, status: 200, json: () => Promise.resolve({ success: true }) });
    window.alert = vi.fn();
  });

  it('pre-fills library details from /api/config', async () => {
    mockConfig({ library_name: 'Home Lib', timezone: 'UTC', setup_complete: false });
    const view = render(SetupWizard);
    await goToDetailsStep(view);
    await waitFor(() => expect(view.container.querySelector('#wizard-library-name')?.value).toBe('Home Lib'));
    expect(view.container.querySelector('#wizard-timezone')?.value).toBe('UTC');
  });

  it('a re-run shows the "already got an active library" pill', async () => {
    mockConfig({ setup_complete: false });
    mockSettings({ type: 'couchdb', path: '', host: '', port: '', user: '', pass: '', pass_set: false, charset: 'utf-8' });
    // The Re-run button clears setup_complete on purpose (the boot gate), so
    // the pill keys off the content probe instead: a populated library.
    mockStats(1, 1);
    const view = render(SetupWizard);
    await goToDbStep(view);
    await waitFor(() => expect(view.container.querySelector('.wizard-alert-pill')).not.toBeNull());
    const pill = view.container.querySelector('.wizard-alert-pill');
    expect(pill.textContent).toContain("It looks like you've already got an active library on:");
    await waitFor(() => expect(pill.querySelector('strong').textContent).toBe('CouchDB'));
  });

  it('a fresh install shows no existing-library pill', async () => {
    mockConfig();
    mockSettings({ type: 'sqlite', path: '', host: '', port: '', user: '', pass: '', pass_set: false, charset: 'utf-8' });
    const view = render(SetupWizard);
    await goToDbStep(view);
    expect(view.container.querySelector('.wizard-alert-pill')).toBeNull();
  });

  it('the SQLite option shows the resolved path as a non-editable box', async () => {
    mockConfig();
    mockSettings({ type: 'sqlite', path: '/data/simplelibrary.db', host: '', port: 5984, user: '', pass: '', pass_set: false, charset: 'utf-8' });
    const view = render(SetupWizard);
    await goToDbStep(view);
    await waitFor(() => expect(view.container.querySelector('#wizard-db-path')?.value).toBe('/data/simplelibrary.db'));
    const pathBox = view.container.querySelector('#wizard-db-path');
    expect(pathBox.disabled).toBe(true);
  });

  it('selecting CouchDB reveals the connection form, pre-filled from settings', async () => {
    mockConfig();
    mockSettings({ type: 'sqlite', path: '/data/simplelibrary.db', host: '192.0.2.5', port: 5984, user: 'envuser', pass: '', pass_set: false, charset: 'utf-8' });
    const view = render(SetupWizard);
    await goToDbStep(view);
    await selectCouchDb(view);
    await waitFor(() => expect(view.container.querySelector('#wizard-db-host')?.value).toBe('192.0.2.5'));
    expect(view.container.querySelector('#wizard-db-port').value).toBe('5984');
    expect(view.container.querySelector('#wizard-db-user').value).toBe('envuser');
    const passInput = view.container.querySelector('#wizard-db-pass');
    expect(passInput.value).toBe('');
    expect(passInput.placeholder).toBe('(Enter password here)');
    // the charset note renders from the server value
    expect(view.container.textContent).toContain('Host and user names: utf-8');
    // ...and the restart caveat is visible on the CouchDB branch
    expect(view.container.textContent).toContain('takes effect the next time the server restarts');
  });

  it('masks a stored password and reveals it on request', async () => {
    mockConfig();
    mockSettings({ type: 'couchdb', path: '', host: '192.0.2.5', port: 5984, user: 'admin', pass: '••••••', pass_set: true, charset: 'utf-8' });
    const view = render(SetupWizard);
    await goToDbStep(view);
    // type couchdb pre-selects the CouchDB option, so the form is already up
    await waitFor(() => expect(view.container.querySelector('#wizard-db-pass')).not.toBeNull());
    const passInput = view.container.querySelector('#wizard-db-pass');
    expect(passInput.value).toBe('••••••');
    expect(passInput.type).toBe('password');
    expect(passInput.placeholder).toBe('leave blank to keep the stored password');

    const showBox = view.container.querySelector('.checkbox-label--inline input[type="checkbox"]');
    fireEvent.click(showBox);
    await waitFor(() => expect(passInput.type).toBe('text'));
  });

  it('invalid fields show inline errors and block the connection check', async () => {
    mockConfig();
    mockSettings({ type: 'couchdb', path: '', host: '', port: '', user: '', pass: '', pass_set: false, charset: 'utf-8' });
    const view = render(SetupWizard);
    await goToDbStep(view);
    await waitFor(() => expect(view.container.querySelector('#wizard-db-host')).not.toBeNull());
    // The form is pre-filled empty (the env has nothing): every field fails.
    fireEvent.click(view.getByText('Check connection'));
    await waitFor(() => expect(view.container.textContent).toContain('Host is required'));
    expect(view.container.textContent).toContain('Enter a port between 1 and 65535');
    expect(view.container.textContent).toContain('Username is required');
    // ...and no probe request went out (validation is a hard gate).
    expect(verifyFetchCalls()).toHaveLength(0);
  });

  it('step 1: a valid CouchDB check-then-save advances, without touching /api/setup', async () => {
    mockConfig();
    mockSettings({ type: 'sqlite', path: '/data/simplelibrary.db', host: '', port: '', user: '', pass: '', pass_set: false, charset: 'utf-8' });
    mockDatabaseEndpoints({ verifyOk: true });
    const view = render(SetupWizard);
    await goToDbStep(view);
    await selectCouchDb(view);
    fillDbForm(view);
    fireEvent.click(view.getByText('Next'));
    // The one-shot save lands on the dedicated endpoint (verify ran first).
    await waitFor(() => expect(configFetchCalls()).toHaveLength(1));
    expect(databaseBody(configFetchCalls()[0])).toEqual({
      type: 'couchdb',
      host: '192.0.2.20',
      port: '5984',
      user: 'admin',
      pass: '',
    });
    // The old /api/setup database post is gone from this step.
    expect(setupFetchCalls()).toHaveLength(0);
    await waitFor(() => expect(view.container.querySelector('#wizard-library-name')).not.toBeNull());
  });

  it('step 1: the SQLite choice saves its one-shot row and advances', async () => {
    mockConfig();
    mockSettings({ type: 'sqlite', path: '/data/simplelibrary.db', host: '', port: '', user: '', pass: '', pass_set: false, charset: 'utf-8' });
    mockDatabaseEndpoints();
    const view = render(SetupWizard);
    await goToDbStep(view);
    fireEvent.click(view.getByText('Next'));
    await waitFor(() => expect(configFetchCalls()).toHaveLength(1));
    expect(databaseBody(configFetchCalls()[0])).toEqual({ type: 'sqlite' });
    await waitFor(() => expect(view.container.querySelector('#wizard-library-name')).not.toBeNull());
  });

  it('step 1: a failed connection check blocks Next (stays on the step, no save)', async () => {
    mockConfig();
    mockSettings({ type: 'couchdb', path: '', host: '192.0.2.5', port: 5984, user: 'admin', pass: '', pass_set: false, charset: 'utf-8' });
    mockDatabaseEndpoints({ verifyOk: false, verifyError: 'authentication failed' });
    const view = render(SetupWizard);
    await goToDbStep(view);
    // The form is pre-filled with valid-looking values from settings.
    await waitFor(() => expect(view.container.querySelector('#wizard-db-host')).not.toBeNull());
    fireEvent.click(view.getByText('Next'));
    await waitFor(() => expect(view.container.textContent).toContain('authentication failed'));
    expect(view.container.querySelector('#wizard-library-name')).toBeNull();
    expect(configFetchCalls()).toHaveLength(0);
  });

  it('step 1: a stale ok re-runs the probe when the form changed', async () => {
    mockConfig();
    mockSettings({ type: 'couchdb', path: '', host: '192.0.2.5', port: 5984, user: 'admin', pass: '', pass_set: false, charset: 'utf-8' });
    // Every check passes, but the save always fails — the wizard therefore
    // stays on the step, letting us mutate the form and try again.
    let verifyCount = 0;
    fetch.mockImplementation((url) => {
      const u = String(url);
      if (u.includes('/api/database/verify')) {
        verifyCount += 1;
        return Promise.resolve({ ok: true, status: 200, json: () => Promise.resolve({ success: true, data: { ok: true, error: '' } }) });
      }
      if (u.includes('/api/database/config')) {
        return Promise.resolve({ ok: false, status: 500, json: () => Promise.resolve({ success: false, error: 'save failed' }) });
      }
      return Promise.resolve({ ok: true, status: 200, json: () => Promise.resolve({ success: true }) });
    });
    const view = render(SetupWizard);
    await goToDbStep(view);
    await waitFor(() => expect(view.container.querySelector('#wizard-db-host')).not.toBeNull());

    // First Next: idle state → probe (ok) → save fails → alert + stay.
    fireEvent.click(view.getByText('Next'));
    await waitFor(() => expect(window.alert).toHaveBeenCalledTimes(1));
    expect(verifyCount).toBe(1);

    // The check is already "ok" — an unchanged Next must NOT re-probe.
    fireEvent.click(view.getByText('Next'));
    await waitFor(() => expect(window.alert).toHaveBeenCalledTimes(2));
    expect(verifyCount).toBe(1);

    // Edit the host (formDirty) → the next Next must probe AGAIN first.
    fireEvent.input(view.container.querySelector('#wizard-db-host'), { target: { value: '192.0.2.9' } });
    fireEvent.click(view.getByText('Next'));
    await waitFor(() => expect(window.alert).toHaveBeenCalledTimes(3));
    expect(verifyCount).toBe(2);
  });

  it('step 2 saves the library name and timezone', async () => {
    mockConfig();
    const view = render(SetupWizard);
    await goToDetailsStep(view);
    fireEvent.input(view.container.querySelector('#wizard-library-name'), { target: { value: 'My Lib' } });
    // The timezone is a preset <select> — Svelte binds it on change.
    fireEvent.change(view.container.querySelector('#wizard-timezone'), { target: { value: 'UTC' } });
    fireEvent.click(view.getByText('Next'));
    // ONE /api/setup POST: the database step no longer posts there (it uses
    // the dedicated database endpoints), so the details save is the only one.
    await waitFor(() => expect(setupFetchCalls()).toHaveLength(1));
    const body = setupBody(setupFetchCalls()[0]);
    expect(body.name).toBe('My Lib');
    expect(body.timezone).toBe('UTC');
  });

  it('step 4 [Go to Dashboard] finalizes setup with the mDNS preference', async () => {
    mockConfig();
    const onComplete = vi.fn();
    const view = render(SetupWizard, { props: { onComplete } });
    await goToLEDStep(view);
    // Uncheck mDNS (default checked)
    const checkbox = view.container.querySelector('input[type="checkbox"]');
    expect(checkbox.checked).toBe(true);
    fireEvent.change(checkbox, { target: { checked: false } });
    fireEvent.click(view.getByText('Next'));
    // The LED step no longer finalizes: only the details save has gone out.
    await waitFor(() => expect(view.container.textContent).toContain('Setup Complete'));
    expect(setupFetchCalls()).toHaveLength(1);
    fireEvent.click(view.getByText('Go to Dashboard'));
    await waitFor(() => expect(setupFetchCalls()).toHaveLength(2));
    const body = setupBody(setupFetchCalls()[1]);
    expect(body).toEqual({ complete: true, mdns_enabled: false, add_demo_data: false });
    await waitFor(() => expect(onComplete).toHaveBeenCalledTimes(1));
  });

  it('step 4 carries the demo-data checkbox into the finalization call', async () => {
    mockConfig();
    const view = render(SetupWizard);
    await goToLEDStep(view);
    fireEvent.click(view.getByText('Next'));
    await waitFor(() => expect(view.container.textContent).toContain('Setup Complete'));
    // The demo checkbox now lives on step 4 (the mDNS one stays on step 3).
    const checkboxes = view.container.querySelectorAll('input[type="checkbox"]');
    expect(checkboxes.length).toBe(1);
    expect(checkboxes[0].checked).toBe(false);
    fireEvent.change(checkboxes[0], { target: { checked: true } });
    fireEvent.click(view.getByText('Go to Dashboard'));
    await waitFor(() => expect(setupFetchCalls()).toHaveLength(2));
    const body = setupBody(setupFetchCalls()[1]);
    expect(body).toEqual({ complete: true, mdns_enabled: true, add_demo_data: true });
  });

  describe('LED Discovery step', () => {
    it('shows the fresh-install adopt card: friendly copy, cleaned select, one checkbox, pill helper', async () => {
      mockConfig();
      const view = render(SetupWizard);
      await goToLEDStep(view);
      expect(view.container.textContent).toContain("Let's find and adopt your first WLED controller.");
      const wifi = view.container.querySelector('a[href="https://kno.wled.ge/basics/getting-started/#wifi-setup"]');
      expect(wifi?.textContent).toBe('Wi-Fi');
      // The select: bare options only — no placeholder row and no "In your
      // library" optgroup label (both removed as visual noise).
      const select = view.container.querySelector('#sws-controller');
      expect([...select.querySelectorAll('option')].map((o) => o.textContent)).toEqual(['Enter a URL manually…']);
      expect(view.container.textContent).not.toContain('In your library');
      // The range inputs and their button are gone from the wizard card.
      expect(view.container.querySelector('#sws-range-start')).toBeNull();
      expect(view.queryByText('Identify Range')).toBeNull();
      // One checkbox: Auto-discover, now in the card. The demo-data
      // checkbox moved to step 4.
      expect(view.container.querySelectorAll('input[type="checkbox"]').length).toBe(1);
      expect(view.getByText('Scan Network')).not.toBeNull();
      expect(view.container.textContent).toContain('You can always manage your controllers later');
    });

    it('unchecking Auto-discover hides the discovered controllers from the select', async () => {
      mockConfig();
      listDiscoveredWLEDs.mockResolvedValueOnce({
        success: true,
        data: [{ name: 'Found Box', lan_url: 'http://192.0.2.51' }],
      });
      const view = render(SetupWizard);
      await goToLEDStep(view);
      // It lands on the discovered box, listed in the select.
      await waitFor(() => expect(view.container.textContent).toContain('Found Box'));
      const select = view.container.querySelector('#sws-controller');
      expect(select.querySelector('optgroup')).not.toBeNull();
      const checkbox = view.container.querySelector('.sws-checkbox input[type="checkbox"]');
      fireEvent.change(checkbox, { target: { checked: false } });
      await waitFor(() => expect(select.querySelector('optgroup')).toBeNull());
      // The manual entry remains the discovery path.
      expect([...select.querySelectorAll('option')].some((o) => o.textContent.includes('manually'))).toBe(true);
    });

    it('picking a discovered controller lists its outputs, dims non-addressable ones, and auto-selects the lone addressable', async () => {
      mockConfig();
      listDiscoveredWLEDs.mockResolvedValueOnce({
        success: true,
        data: [{ name: 'Bench Box', avahi_name: 'gledopto.local', lan_url: '${DEV_WLED_CONTROLLER_URL}' }],
      });
      // mockResolvedValue (not Once): the step reads the address twice (the
      // report job + the lone-output auto-select read).
      getLEDControllerOutputsByURL.mockResolvedValue({
        success: true,
        data: {
          source: 'live',
          outputs: {
            name: 'Bench Box',
            outputs_model: 'modern',
            outputs: [
              { index: 0, label: 'PWM Out', type_name: 'PWM White', addressable: false, pixel_start: 1, pixel_len: 1 },
              { index: 1, label: 'Data Out', type_name: 'SK6812 RGBW', addressable: true, pixel_start: 1, pixel_len: 144 },
            ],
          },
        },
      });
      const view = render(SetupWizard);
      await goToLEDStep(view);
      // It lands on the sole discovered box and reads its outputs live.
      await waitFor(() => expect(getLEDControllerOutputsByURL).toHaveBeenCalledWith('${DEV_WLED_CONTROLLER_URL}'));
      await waitFor(() => expect(view.container.textContent).toContain('SK6812 RGBW'));
      expect(view.container.textContent).toContain('non-addressable');
      const selected = view.container.querySelector('.sws-output-tile.selected');
      expect(selected?.textContent).toContain('Data Out');
      // The whole-output [Identify] replaced the removed range row.
      expect(view.container.querySelector('#sws-range-start')).toBeNull();
      await waitFor(() => expect(view.queryByText(/Identify/)).not.toBeNull());
    });

    it('a re-run (existing library) shows the adopted list, one Identify per controller, no select', async () => {
      mockConfig({ library_name: 'Home', timezone: 'UTC', setup_complete: false });
      mockSettings();
      mockStats(1, 1);
      listLEDControllers.mockResolvedValueOnce({
        success: true,
        data: [
          { controller_uuid: 'uuid-bench', name: 'Bench Box', lan_url: '${DEV_WLED_CONTROLLER_URL}', connected: true },
        ],
      });
      listDiscoveredWLEDs.mockResolvedValueOnce({
        success: true,
        data: [{ name: 'Found Box', avahi_name: 'found.local', lan_url: 'http://192.0.2.51' }],
      });
      getLEDControllerOutputs.mockResolvedValue({
        success: true,
        data: {
          source: 'live',
          outputs: {
            name: 'Bench Box',
            outputs: [
              { index: 1, label: 'Data Out', type_name: 'SK6812 RGBW', addressable: true, pixel_start: 1, pixel_len: 144 },
              { index: 0, label: 'PWM Out', type_name: 'PWM White', addressable: false, pixel_start: 1, pixel_len: 1 },
            ],
          },
        },
      });
      const view = render(SetupWizard);
      await goToLEDStep(view, true);
      await waitFor(() => expect(view.container.textContent).toContain('Bench Box'));
      await waitFor(() => expect(view.container.textContent).toContain('SK6812 RGBW'));
      expect(getLEDControllerOutputs).toHaveBeenCalledWith('uuid-bench');
      expect(view.container.querySelector('#sws-controller')).toBeNull();
      expect(view.container.textContent).toContain('● Connected');
      // Scope to the button: the card's helper copy also contains the word.
      await waitFor(() => expect(view.container.querySelector('.wled-identify-btn')).not.toBeNull());
      expect(view.container.querySelector('#sws-range-start')).toBeNull();
      // The address links to the box's WLED web UI.
      await waitFor(() => {
        const link = view.container.querySelector('a.sws-url');
        expect(link).not.toBeNull();
        expect(link.getAttribute('href')).toBe('${DEV_WLED_CONTROLLER_URL}');
      });
      // A configured output exposes the strip-layout entry point.
      await waitFor(() => expect(view.getByText('Re-configure')).not.toBeNull());
      // The manual row and the Auto-discover toggle live in the card.
      expect(view.container.querySelector('#sws-existing-manual')).not.toBeNull();
      const checkbox = view.container.querySelector('.sws-checkbox input[type="checkbox"]');
      expect(checkbox.checked).toBe(true);
      // Auto-discovery on → the discovered box appears as a row.
      await waitFor(() => expect(view.container.textContent).toContain('Found Box'));
      // ...off → it disappears (manual entry is the only discovery path left).
      fireEvent.change(checkbox, { target: { checked: false } });
      await waitFor(() => expect(view.container.textContent).not.toContain('Found Box'));
      expect(view.container.textContent).toContain('You can always manage your controllers later');
    });

    it('the manual address row checks in on a controller mDNS never found', async () => {
      mockConfig({ library_name: 'Home', timezone: 'UTC', setup_complete: false });
      mockSettings();
      mockStats(1, 1);
      listLEDControllers.mockResolvedValueOnce({ success: true, data: [] });
      getLEDControllerOutputsByURL.mockImplementation(async () => ({
        success: true,
        data: {
          source: 'live',
          outputs: {
            name: 'Quiet Box',
            outputs: [{ index: 0, label: 'Strip', type_name: 'SK6812', addressable: true, pixel_start: 1, pixel_len: 60 }],
          },
        },
      }));
      const view = render(SetupWizard);
      await goToLEDStep(view, true);
      const input = view.container.querySelector('#sws-existing-manual');
      expect(input).not.toBeNull();
      fireEvent.input(input, { target: { value: 'http://192.0.2.77' } });
      fireEvent.click(view.getByText('Go'));
      await waitFor(() => expect(getLEDControllerOutputsByURL).toHaveBeenCalledWith('http://192.0.2.77'));
      await waitFor(() => expect(view.container.textContent).toContain('Quiet Box'));
      expect(view.container.textContent).toContain('SK6812');
    });

    it('re-configuring an existing output writes the layout without re-adopting', async () => {
      mockConfig({ library_name: 'Home', timezone: 'UTC', setup_complete: false });
      mockSettings();
      mockStats(1, 1);
      listLEDControllers.mockResolvedValueOnce({
        success: true,
        data: [{ controller_uuid: 'uuid-bench', name: 'Bench Box', lan_url: '${DEV_WLED_CONTROLLER_URL}', connected: true }],
      });
      const types = [{ code: 2, name: 'WS2812', voltage: 5, suggested_ma: 55 }];
      getLEDControllerOutputs.mockResolvedValue({
        success: true,
        data: {
          source: 'live',
          types,
          outputs: {
            name: 'Bench Box',
            outputs: [{ index: 1, label: 'Data Out', type: 2, type_name: 'SK6812 RGBW', addressable: true, pixel_start: 1, pixel_len: 144 }],
          },
        },
      });
      const view = render(SetupWizard);
      await goToLEDStep(view, true);
      await waitFor(() => expect(view.getByText('Re-configure')).not.toBeNull());
      fireEvent.click(view.getByText('Re-configure'));
      await waitFor(() => expect(view.container.textContent).toContain('strip layout'));
      fireEvent.input(view.container.querySelector('#sws-config-len'), { target: { value: '100' } });
      fireEvent.click(view.getByText('Save'));
      await waitFor(() => expect(applyLEDOutput).toHaveBeenCalled());
      const payload = applyLEDOutput.mock.calls[0][0];
      expect(payload.url).toBe('${DEV_WLED_CONTROLLER_URL}');
      expect(payload.output_index).toBe(1);
      expect(payload.length).toBe(100);
      // An already-adopted controller is never re-adopted.
      expect(adoptWLEDController).not.toHaveBeenCalled();
      await waitFor(() => expect(view.container.textContent).toContain('Saved the strip layout.'));
    });

    it('a vendor-fresh (0px) output offers the inline configure wizard, saves, adopts, and identifies', async () => {
      mockConfig();
      listDiscoveredWLEDs.mockResolvedValueOnce({
        success: true,
        data: [{ name: 'Fresh Box', lan_url: 'http://192.0.2.60' }],
      });
      // The box reads back unconfigured until the apply lands (a real cfg
      // save re-inits the box), then reports the written 144-px layout.
      let applied = false;
      applyLEDOutput.mockImplementation(async () => {
        applied = true;
        return { success: true, data: null, status: 200 };
      });
      const types = [{ code: 2, name: 'WS2812', voltage: 5, suggested_ma: 55 }];
      getLEDControllerOutputsByURL.mockImplementation(async () => ({
        success: true,
        data: {
          source: 'live',
          types,
          outputs: {
            name: 'Fresh Box',
            outputs_model: 'modern',
            outputs: [
              {
                index: 0,
                label: 'Strip',
                type: 2,
                type_name: 'WS2812',
                addressable: true,
                pixel_start: 1,
                pixel_len: applied ? 144 : 0,
              },
            ],
          },
        },
      }));
      const view = render(SetupWizard);
      await goToLEDStep(view);
      // The lone addressable output is auto-selected and, having no length,
      // opens the configure section; the identify is disabled until then.
      await waitFor(() => expect(view.container.textContent).toContain('has no LED strip configured yet'));
      const identifyBtn = view.container.querySelector('.wled-identify-btn');
      expect(identifyBtn.disabled).toBe(true);
      // Enter the length and save.
      fireEvent.input(view.container.querySelector('#sws-config-len'), { target: { value: '144' } });
      fireEvent.click(view.getByText('Save & Adopt Controller'));
      await waitFor(() => expect(applyLEDOutput).toHaveBeenCalled());
      const payload = applyLEDOutput.mock.calls[0][0];
      expect(payload.url).toBe('http://192.0.2.60');
      expect(payload.output_index).toBe(0);
      expect(payload.type).toBe(2);
      expect(payload.length).toBe(144);
      expect(payload.ma_per_led).toBe(55);
      // The controller is adopted with the just-written output confirmed.
      await waitFor(() => expect(adoptWLEDController).toHaveBeenCalled());
      const adopt = adoptWLEDController.mock.calls[0][0];
      expect(adopt.lan_url).toBe('http://192.0.2.60');
      expect(adopt.confirmed_outputs[0].pixel_end).toBe(144);
      // After the re-read the tile shows the real length, the identify
      // unlocks, and it auto-fires on the new range.
      await waitFor(() => expect(view.container.textContent).toContain('(144px)'));
      await waitFor(() => expect(identifyWLEDController).toHaveBeenCalled());
      expect(view.container.textContent).toContain('added Fresh Box to your library');
    });

    it('[Identify] fires the identify animation on the selected output (whole segment, no range)', async () => {
      mockConfig();
      listDiscoveredWLEDs.mockResolvedValueOnce({
        success: true,
        data: [{ name: 'Bench', lan_url: '${DEV_WLED_CONTROLLER_URL}' }],
      });
      // mockResolvedValue (not Once): the step reads the address twice (the
      // report job + the lone-output auto-select read).
      getLEDControllerOutputsByURL.mockResolvedValue({
        success: true,
        data: {
          source: 'live',
          outputs: {
            name: 'Bench',
            outputs_model: 'modern',
            outputs: [
              { index: 0, label: 'Data', type_name: 'SK6812 RGBW', addressable: true, pixel_start: 1, pixel_len: 144 },
            ],
          },
        },
      });
      const view = render(SetupWizard);
      await goToLEDStep(view);
      await waitFor(() => expect(getLEDControllerOutputsByURL).toHaveBeenCalledWith('${DEV_WLED_CONTROLLER_URL}'));
      // The lone addressable output is auto-selected; the whole-output
      // [Identify] targets it with no pixel range.
      await waitFor(() => expect(view.queryByText(/Identify/)).not.toBeNull());
      fireEvent.click(view.getByText(/Identify/));
      await waitFor(() => expect(identifyWLEDController).toHaveBeenCalled());
      const payload = identifyWLEDController.mock.calls[0][0];
      expect(payload.lan_url).toBe('${DEV_WLED_CONTROLLER_URL}');
      expect(payload.output).toBe(0);
    });
  });

  it('step 4 [Back] returns to the LED step without finalizing', async () => {
    mockConfig();
    const view = render(SetupWizard);
    await goToLEDStep(view);
    fireEvent.click(view.getByText('Next'));
    await waitFor(() => expect(view.container.textContent).toContain('Setup Complete'));
    expect(setupFetchCalls()).toHaveLength(1); // only the details save so far
    fireEvent.click(view.getByText('Back'));
    await waitFor(() => expect(view.container.textContent).toContain('Adopt your first LED controller'));
    // Going back must not have fired the finalization call.
    expect(setupFetchCalls()).toHaveLength(1);
  });

  it('a failed database save alerts and stays on the current step', async () => {
    mockConfig();
    // The dedicated config endpoint fails; everything else succeeds.
    fetch.mockImplementation((url) =>
      Promise.resolve({
        ok: !String(url).includes('/api/database/config'),
        status: 500,
        json: () => Promise.resolve({ error: 'boom' }),
      }),
    );
    const view = render(SetupWizard);
    await goToDbStep(view);
    fireEvent.click(view.getByText('Next'));
    await waitFor(() => expect(window.alert).toHaveBeenCalled());
    // Still on the database step
    expect(view.container.querySelector('#wizard-library-name')).toBeNull();
  });

  it('Back returns to the previous step', async () => {
    mockConfig();
    const view = render(SetupWizard);
    await goToDbStep(view);
    fireEvent.click(view.getByText('Back'));
    await waitFor(() => expect(view.container.textContent).toContain('Welcome to SimpleLibrary'));
  });

  describe('Import Existing Library pane', () => {
    function mockTransport() {
      hashFile.mockImplementation(async (f, { onProgress } = {}) => {
        onProgress?.(f.size, f.size);
        return 'abc123';
      });
      uploadBackupFile.mockImplementation(async (f, { onProgress } = {}) => {
        onProgress?.(f.size, f.size);
        return 'deadbeef01';
      });
    }

    it('offers the restore option on the welcome step', async () => {
      mockConfig();
      const view = render(SetupWizard);
      await waitFor(() => expect(view.getByText('Import Existing Library')).toBeInTheDocument());
      expect(view.getByText('Get Started')).toBeInTheDocument();
    });

    it('swaps the wizard content for the backup interface', async () => {
      mockConfig();
      const view = render(SetupWizard);
      await waitFor(() => expect(view.getByText('Import Existing Library')).toBeInTheDocument());

      await act(async () => {
        fireEvent.click(view.getByText('Import Existing Library'));
      });

      // The shared Full Library Backup interface (the same one the Settings
      // page renders) — the pane is the wizard's only import surface…
      await waitFor(() => expect(view.getByText('Browse for SimpleLibrary backup file...')).toBeInTheDocument());
      // …the RESTORE half of the backup system: the format
      // select and [Download Backup] (and the backup result) stay hidden.
      expect(view.queryByText('Download Backup')).not.toBeInTheDocument();
      expect(view.queryByLabelText('Backup file format')).not.toBeInTheDocument();
      // …and the wizard widens to the Settings-page width for the table.
      expect(view.container.querySelector('.wizard-page').classList).toContain('wizard-page--import');
      expect(view.getByText(/Full Library Backup/)).toBeInTheDocument();
      // …and the welcome step's content is gone.
      expect(view.queryByText('Get Started')).not.toBeInTheDocument();
    });

    it('sizes the shared pane header for its context (larger in Settings, standard inside the wizard)', async () => {
      mockConfig();
      // Settings context: the larger section header.
      const settingsView = render(FullLibraryBackup);
      const settingsIcon = settingsView.container.querySelector('.full-library-backup .icon-heading .masked-icon');
      expect(settingsIcon).not.toBeNull();
      expect(settingsIcon.getAttribute('style')).toContain('width: 48px');

      // Wizard context (hideDownload): keeps the standard header size.
      const wizardView = render(FullLibraryBackup, { hideDownload: true });
      const wizardIcon = wizardView.container.querySelector('.full-library-backup .icon-heading .masked-icon');
      expect(wizardIcon).not.toBeNull();
      expect(wizardIcon.getAttribute('style')).toContain('width: 16px');
    });

    it('Back returns to the welcome step', async () => {
      mockConfig();
      const view = render(SetupWizard);
      await waitFor(() => expect(view.getByText('Import Existing Library')).toBeInTheDocument());
      await act(async () => {
        fireEvent.click(view.getByText('Import Existing Library'));
      });
      await waitFor(() => expect(view.getByText('Browse for SimpleLibrary backup file...')).toBeInTheDocument());
      expect(view.container.querySelector('.wizard-page').classList).toContain('wizard-page--import');

      await act(async () => {
        fireEvent.click(view.getByText('Back'));
      });
      await waitFor(() => expect(view.container.textContent).toContain('Welcome to SimpleLibrary'));
      expect(view.queryByText('Browse for SimpleLibrary backup file...')).not.toBeInTheDocument();
      expect(view.container.querySelector('.wizard-page').classList).not.toContain('wizard-page--import');
    });

    it('a successful restore shows [Finish Setup], which completes setup', async () => {
      mockConfig();
      // A fresh install with nothing to decide: the flow commits straight
      // away and lands on the Done summary.
      prepareBackupRestore.mockResolvedValue({
        session_id: 'sess-1',
        target_shelves: 0,
        plan: [],
        books: [],
        orphan_photos: [],
      });
      commitBackupRestore.mockResolvedValue({
        config_import: { shelves_imported: 1, containers_imported: 2 },
        books_import: { imported: 3 },
        cover_files_copied: 4,
        shelf_photos_copied: 1,
        books_ignored: 0,
        images_ignored: 0,
        orphan_books: [],
        orphan_photos: [],
        orphan_cover_images: [],
        errors: [],
      });

      const onComplete = vi.fn();
      const view = render(SetupWizard, { props: { onComplete } });
      await waitFor(() => expect(view.getByText('Import Existing Library')).toBeInTheDocument());

      await act(async () => {
        fireEvent.click(view.getByText('Import Existing Library'));
      });
      await waitFor(() => expect(view.getByText('Browse for SimpleLibrary backup file...')).toBeInTheDocument());

      const file = new File(['fake archive bytes'], 'backup.zip', { type: 'application/zip' });
      mockTransport();
      await act(async () => {
        await fireEvent.change(view.container.querySelector('input[aria-label="Restore backup file"]'), {
          target: { files: [file] },
        });
      });

      await waitFor(() =>
        expect(commitBackupRestore).toHaveBeenCalledWith({
          sessionId: 'sess-1',
          ignoredShelfUuids: [],
          ignoredBookUuids: [],
          ignoredImagePaths: [],
        }),
      );
      await waitFor(() => expect(view.getByText('Finish Setup')).toBeInTheDocument());

      await act(async () => {
        fireEvent.click(view.getByText('Finish Setup'));
      });
      expect(onComplete).toHaveBeenCalledTimes(1);
    });
  });

  describe('Database step — Destroy old, start new', () => {
    function renderDbStep({ libraryName = 'My Home Library', database, books = 5, shelves = 2 } = {}) {
      mockConfig({ library_name: libraryName, timezone: 'America/Vancouver', setup_complete: false });
      mockSettings(
        database || {
          type: 'sqlite', path: '/data/lib.db', host: '', port: '', user: '', pass: '', pass_set: false, charset: 'utf-8',
        },
      );
      mockStats(books, shelves);
      return render(SetupWizard);
    }

    // The two triggers carry the same label but live in different rows.
    const optionsDestroy = (view) =>
      [...view.container.querySelectorAll('.db-options button')].find((b) => b.textContent.includes('Destroy old, start new'));
    const verifyDestroy = (view) =>
      [...view.container.querySelectorAll('.db-verify-row button')].find((b) => b.textContent.includes('Destroy old, start new'));
    const confirmButton = (view) =>
      [...view.container.querySelectorAll('button')].find((b) => b.textContent.includes('Confirm, Destroy'));

    it('shows the trigger only for a populated running SQLite library', async () => {
      const populated = renderDbStep({ books: 5, shelves: 2 });
      await goToDbStep(populated);
      expect(optionsDestroy(populated)).not.toBeNull();

      const fresh = renderDbStep({ books: 0, shelves: 0 });
      await goToDbStep(fresh);
      expect(optionsDestroy(fresh)).toBeFalsy();
    });

    it('hides it when the running engine is CouchDB', async () => {
      const view = renderDbStep({
        database: {
          type: 'couchdb', path: '', host: 'db.example', port: 5984, user: 'admin', pass: '••••••', pass_set: true, charset: 'utf-8',
        },
        books: 5, shelves: 2,
      });
      await goToDbStep(view);
      expect(optionsDestroy(view)).toBeFalsy();
      expect(verifyDestroy(view)).toBeFalsy();
    });

    it('opens the modal named after the library; confirm is gated on the typed name', async () => {
      const view = renderDbStep();
      await goToDbStep(view);

      await fireEvent.click(optionsDestroy(view));
      await waitFor(() => expect(view.container.querySelector('.destroy-modal')).not.toBeNull());
      expect(view.container.querySelector('.destroy-name-input')).not.toBeNull();

      const confirm = confirmButton(view);
      expect(confirm).toBeDisabled();
      await fireEvent.input(view.container.querySelector('.destroy-name-input'), { target: { value: 'My Home Library' } });
      await waitFor(() => expect(confirm).not.toBeDisabled());
    });

    it('couchdb flavour: the trigger appears only after a successful check, named by the REMOTE library', async () => {
      const view = renderDbStep({ libraryName: 'Local Name' });
      await goToDbStep(view);

      await fireEvent.click(view.getByText('CouchDB'));
      await fireEvent.input(view.container.querySelector('#wizard-db-host'), { target: { value: 'db.example' } });
      await fireEvent.input(view.container.querySelector('#wizard-db-port'), { target: { value: '5984' } });
      await fireEvent.input(view.container.querySelector('#wizard-db-user'), { target: { value: 'admin' } });
      await fireEvent.input(view.container.querySelector('#wizard-db-pass'), { target: { value: 'secret' } });

      // Not yet verified: no trigger in the verify row.
      await waitFor(() => expect(verifyDestroy(view)).toBeFalsy());

      fetch.mockResolvedValueOnce({
        ok: true,
        status: 200,
        json: () => Promise.resolve({ success: true, data: { ok: true, error: '', library_name: 'Remote Library' } }),
      });
      await fireEvent.click(view.getByText('Check connection'));

      await waitFor(() => expect(verifyDestroy(view)).not.toBeNull());
      await new Promise((r) => setTimeout(r, 100));
      await fireEvent.click(verifyDestroy(view));
      await waitFor(() => expect(view.container.querySelector('.destroy-modal')).not.toBeNull());

      // The double opt-in offers the remote's stored name, not the local one.
      expect(view.container.querySelector('.destroy-name-input').getAttribute('placeholder')).toBe('Remote Library');
    });

    it('a completed sqlite destroy re-prefills the wizard to the fresh state (pill + trigger gone)', async () => {
      const view = renderDbStep();
      await goToDbStep(view);

      await fireEvent.click(optionsDestroy(view));
      await waitFor(() => expect(view.container.querySelector('.destroy-modal')).not.toBeNull());

      destroyAndReset.mockResolvedValue({ success: true });
      const confirm = confirmButton(view);
      await fireEvent.input(view.container.querySelector('.destroy-name-input'), { target: { value: 'My Home Library' } });
      await waitFor(() => expect(confirm).not.toBeDisabled());

      // The close handler re-reads config, then settings, then stats.
      fetch.mockResolvedValueOnce({
        ok: true,
        status: 200,
        json: () => Promise.resolve({ success: true, data: { library_name: '', timezone: 'America/Vancouver' } }),
      });
      fetch.mockResolvedValueOnce({
        ok: true,
        status: 200,
        json: () => Promise.resolve({
          success: true,
          data: { database: { type: 'sqlite', path: '/data/lib.db', host: '', port: '', user: '', pass: '', pass_set: false, charset: 'utf-8' } },
        }),
      });
      fetch.mockResolvedValueOnce({
        ok: true,
        status: 200,
        json: () => Promise.resolve({ success: true, data: { total_books: 0, total_shelves: 0 } }),
      });

      await fireEvent.click(confirm);

      await waitFor(() => expect(destroyAndReset).toHaveBeenCalledTimes(1));
      await waitFor(() => expect(view.container.querySelector('.destroy-modal')).toBeNull());
      await waitFor(() => expect(optionsDestroy(view)).toBeFalsy());
    });
  });
});
