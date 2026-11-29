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
}));

vi.mock('../lib/backup-upload.js', () => ({
  hashFile: vi.fn(),
  uploadBackupFile: vi.fn(),
  UPLOAD_CHUNK_SIZE: 1024 * 1024,
}));

import { prepareBackupRestore, commitBackupRestore } from '../lib/api.js';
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

function setupFetchCalls() {
  return fetch.mock.calls.filter((c) => String(c[0]).includes('/api/setup'));
}

function settingsFetchCalls() {
  return fetch.mock.calls.filter((c) => String(c[0]).includes('/api/settings'));
}

function databaseFetchCalls() {
  return fetch.mock.calls.filter((c) => String(c[0]).includes('/api/database/'));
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

// Selects the CouchDB option and awaits the connection form.
async function selectCouchDb(view) {
  const couch = [...view.container.querySelectorAll('.db-option')].find((b) =>
    b.textContent.includes('CouchDB'),
  );
  fireEvent.click(couch);
  await waitFor(() => expect(view.container.querySelector('#wizard-db-host')).not.toBeNull());
}

// Fills the connection form with a syntactically valid (unreachable) CouchDB.
function fillDbForm(view, { host = '<DEV_CONTROLLER_IP>', port = '5984', user = 'admin', pass = '' } = {}) {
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

  it('shows the live backend in the step badge', async () => {
    mockConfig();
    mockSettings({ type: 'couchdb', path: '', host: '', port: '', user: '', pass: '', pass_set: false, charset: 'utf-8' });
    const view = render(SetupWizard);
    await goToDbStep(view);
    await waitFor(() => expect(view.container.querySelector('.db-badge')).not.toBeNull());
    expect(view.container.querySelector('.db-badge').textContent).toContain('Currently running on:');
    await waitFor(() => expect(view.container.querySelector('.db-badge strong').textContent).toBe('CouchDB'));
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
    mockSettings({ type: 'sqlite', path: '/data/simplelibrary.db', host: '10.0.0.5', port: 5984, user: 'envuser', pass: '', pass_set: false, charset: 'utf-8' });
    const view = render(SetupWizard);
    await goToDbStep(view);
    await selectCouchDb(view);
    await waitFor(() => expect(view.container.querySelector('#wizard-db-host')?.value).toBe('10.0.0.5'));
    expect(view.container.querySelector('#wizard-db-port').value).toBe('5984');
    expect(view.container.querySelector('#wizard-db-user').value).toBe('envuser');
    expect(view.container.querySelector('#wizard-db-pass').value).toBe('');
    // the charset note renders from the server value
    expect(view.container.textContent).toContain('Host and user names: utf-8');
    // ...and the restart caveat is visible on the CouchDB branch
    expect(view.container.textContent).toContain('takes effect the next time the server restarts');
  });

  it('masks a stored password and reveals it on request', async () => {
    mockConfig();
    mockSettings({ type: 'couchdb', path: '', host: '10.0.0.5', port: 5984, user: 'admin', pass: '••••••', pass_set: true, charset: 'utf-8' });
    const view = render(SetupWizard);
    await goToDbStep(view);
    // type couchdb pre-selects the CouchDB option, so the form is already up
    await waitFor(() => expect(view.container.querySelector('#wizard-db-pass')).not.toBeNull());
    const passInput = view.container.querySelector('#wizard-db-pass');
    expect(passInput.value).toBe('••••••');
    expect(passInput.type).toBe('password');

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
      host: '<DEV_CONTROLLER_IP>',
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
    mockSettings({ type: 'couchdb', path: '', host: '10.0.0.5', port: 5984, user: 'admin', pass: '', pass_set: false, charset: 'utf-8' });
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
    mockSettings({ type: 'couchdb', path: '', host: '10.0.0.5', port: 5984, user: 'admin', pass: '', pass_set: false, charset: 'utf-8' });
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
    fireEvent.input(view.container.querySelector('#wizard-db-host'), { target: { value: '10.9.9.9' } });
    fireEvent.click(view.getByText('Next'));
    await waitFor(() => expect(window.alert).toHaveBeenCalledTimes(3));
    expect(verifyCount).toBe(2);
  });

  it('step 2 saves the library name and timezone', async () => {
    mockConfig();
    const view = render(SetupWizard);
    await goToDetailsStep(view);
    fireEvent.input(view.container.querySelector('#wizard-library-name'), { target: { value: 'My Lib' } });
    fireEvent.input(view.container.querySelector('#wizard-timezone'), { target: { value: 'UTC' } });
    fireEvent.click(view.getByText('Next'));
    // ONE /api/setup POST: the database step no longer posts there (it uses
    // the dedicated database endpoints), so the details save is the only one.
    await waitFor(() => expect(setupFetchCalls()).toHaveLength(1));
    const body = setupBody(setupFetchCalls()[0]);
    expect(body.name).toBe('My Lib');
    expect(body.timezone).toBe('UTC');
  });

  it('step 3 finalizes setup with the mDNS preference', async () => {
    mockConfig();
    const view = render(SetupWizard);
    await goToDetailsStep(view);
    fireEvent.click(view.getByText('Next'));
    await waitFor(() => expect(view.container.textContent).toContain('LED Controller Discovery'));
    // Uncheck mDNS (default checked)
    const checkbox = view.container.querySelector('input[type="checkbox"]');
    expect(checkbox.checked).toBe(true);
    fireEvent.change(checkbox, { target: { checked: false } });
    fireEvent.click(view.getByText('Next'));
    // Two POSTs total: details, then the finalization call (the database
    // step no longer uses /api/setup).
    await waitFor(() => expect(setupFetchCalls()).toHaveLength(2));
    const body = setupBody(setupFetchCalls()[1]);
    expect(body).toEqual({ complete: true, mdns_enabled: false, add_demo_data: false });
    await waitFor(() => expect(view.container.textContent).toContain('Setup Complete'));
  });

  it('step 3 carries the demo-data checkbox into the finalization call', async () => {
    mockConfig();
    const view = render(SetupWizard);
    await goToDetailsStep(view);
    fireEvent.click(view.getByText('Next'));
    await waitFor(() => expect(view.container.textContent).toContain('LED Controller Discovery'));
    // Two checkboxes: mDNS (default checked) and demo data (default unchecked).
    const checkboxes = view.container.querySelectorAll('input[type="checkbox"]');
    expect(checkboxes.length).toBe(2);
    expect(checkboxes[1].checked).toBe(false);
    fireEvent.change(checkboxes[1], { target: { checked: true } });
    fireEvent.click(view.getByText('Next'));
    await waitFor(() => expect(setupFetchCalls()).toHaveLength(2));
    const body = setupBody(setupFetchCalls()[1]);
    expect(body).toEqual({ complete: true, mdns_enabled: true, add_demo_data: true });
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
    function mockTransport(file) {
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
      mockTransport(file);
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
});
