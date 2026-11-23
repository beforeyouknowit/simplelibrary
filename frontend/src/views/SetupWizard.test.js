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

function nextFetchCalls() {
  return fetch.mock.calls.filter((c) => String(c[0]).includes('/api/setup'));
}

function setupBody(call) {
  return JSON.parse(call[1].body);
}

// Svelte 5 flushes DOM updates asynchronously, so every step transition is
// awaited on the DOM state itself (not a fixed tick count).
async function goToDbStep(view) {
  fireEvent.click(view.getByText('Get Started'));
  await waitFor(() => expect(view.container.textContent).toContain('Choose Your Database'));
}

async function goToDetailsStep(view) {
  await goToDbStep(view);
  fireEvent.click(view.getByText('Next'));
  await waitFor(() => expect(view.container.querySelector('#wizard-library-name')).not.toBeNull());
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

  it('step 1 saves the selected database backend before advancing', async () => {
    mockConfig();
    const view = render(SetupWizard);
    await goToDbStep(view);
    const couch = [...view.container.querySelectorAll('.db-option')].find((b) =>
      b.textContent.includes('CouchDB'),
    );
    fireEvent.click(couch);
    await waitFor(() => expect(couch.classList.contains('selected')).toBe(true));
    fireEvent.click(view.getByText('Next'));
    await waitFor(() => expect(nextFetchCalls()).toHaveLength(1));
    expect(setupBody(nextFetchCalls()[0])).toEqual({ database: 'couchdb' });
    await waitFor(() => expect(view.container.querySelector('#wizard-library-name')).not.toBeNull());
  });

  it('step 2 saves the library name and timezone', async () => {
    mockConfig();
    const view = render(SetupWizard);
    await goToDetailsStep(view);
    fireEvent.input(view.container.querySelector('#wizard-library-name'), { target: { value: 'My Lib' } });
    fireEvent.input(view.container.querySelector('#wizard-timezone'), { target: { value: 'UTC' } });
    fireEvent.click(view.getByText('Next'));
    // Two /api/setup POSTs total: the db save from step 1, then details.
    await waitFor(() => expect(nextFetchCalls()).toHaveLength(2));
    const body = setupBody(nextFetchCalls()[1]);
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
    // Three POSTs total: db, details, then the finalization call.
    await waitFor(() => expect(nextFetchCalls()).toHaveLength(3));
    const body = setupBody(nextFetchCalls()[2]);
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
    await waitFor(() => expect(nextFetchCalls()).toHaveLength(3));
    const body = setupBody(nextFetchCalls()[2]);
    expect(body).toEqual({ complete: true, mdns_enabled: true, add_demo_data: true });
  });

  it('a failed save alerts and stays on the current step', async () => {
    mockConfig();
    // Every /api/setup POST fails.
    fetch.mockImplementation((url) =>
      Promise.resolve({
        ok: !String(url).includes('/api/setup'),
        status: 500,
        json: () => Promise.resolve({}),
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
