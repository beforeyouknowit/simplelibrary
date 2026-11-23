import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, fireEvent, waitFor, act } from '@testing-library/svelte/svelte5';
import userEvent from '@testing-library/user-event';
import ImportExportPanel from './ImportExportPanel.svelte';

// Mock the API module
vi.mock('../lib/api.js', () => ({
  exportBooks: vi.fn(),
  exportConfig: vi.fn(),
  importBooks: vi.fn(),
  importConfig: vi.fn(),
  backupDownloadUrl: (format = 'zip') => `/api/backup/export?format=${format}`,
  backupUploadUrl: () => '/api/backup/upload/',
  prepareBackupRestore: vi.fn(),
  commitBackupRestore: vi.fn(),
}));

// Mock the upload/hash transport so the panel tests exercise the phase
// machine, not the real tus client or the wasm hash.
vi.mock('../lib/backup-upload.js', () => ({
  hashFile: vi.fn(),
  uploadBackupFile: vi.fn(),
  UPLOAD_CHUNK_SIZE: 1024 * 1024,
}));

import { exportBooks, exportConfig, importBooks, importConfig, prepareBackupRestore, commitBackupRestore } from '../lib/api.js';
import { hashFile, uploadBackupFile } from '../lib/backup-upload.js';

describe('ImportExportPanel', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('renders the Import/Export section header', () => {
    const { getByText } = render(ImportExportPanel);

    expect(getByText(/Import \/ Export/)).toBeInTheDocument();
  });

  it('renders Book Library section', () => {
    const { getByText } = render(ImportExportPanel);

    expect(getByText(/Book Library/)).toBeInTheDocument();
  });

  it('renders System Configuration section', () => {
    const { getByText } = render(ImportExportPanel);

    expect(getByText(/System Configuration/)).toBeInTheDocument();
  });

  describe('Export Books', () => {
    it('calls exportBooks when button is clicked', async () => {
      const mockBlob = new Blob(['title,author\nTest,Author'], { type: 'text/csv' });
      exportBooks.mockResolvedValue(mockBlob);

      const { getByText } = render(ImportExportPanel);

      const exportButton = getByText('Export Books');
      await act(async () => {
        await userEvent.click(exportButton);
      });

      expect(exportBooks).toHaveBeenCalled();
    });

    it('shows "Exporting..." while exporting', async () => {
      let resolvePromise;
      exportBooks.mockReturnValue(new Promise(resolve => {
        resolvePromise = () => resolve(new Blob(['data']));
      }));

      const { getByText, queryByText } = render(ImportExportPanel);

      const exportButton = getByText('Export Books');
      await act(async () => {
        await userEvent.click(exportButton);
      });

      expect(getByText('Exporting...')).toBeInTheDocument();

      resolvePromise();
    });

    it('handles export failure with alert', async () => {
      window.alert = vi.fn();
      exportBooks.mockRejectedValue(new Error('Network error'));

      const { getByText } = render(ImportExportPanel);

      const exportButton = getByText('Export Books');
      await act(async () => {
        await userEvent.click(exportButton);
      });

      expect(window.alert).toHaveBeenCalledWith('Export failed: Network error');
    });
  });

  describe('Export Config', () => {
    it('calls exportConfig when button is clicked', async () => {
      const mockBlob = new Blob(['key,value\ntest,123'], { type: 'text/csv' });
      exportConfig.mockResolvedValue(mockBlob);

      const { getByText } = render(ImportExportPanel);

      const exportButton = getByText('Export Configuration');
      await act(async () => {
        await userEvent.click(exportButton);
      });

      expect(exportConfig).toHaveBeenCalled();
    });

    it('shows "Exporting..." while exporting config', async () => {
      let resolvePromise;
      exportConfig.mockReturnValue(new Promise(resolve => {
        resolvePromise = () => resolve(new Blob(['data']));
      }));

      const { getByText, queryByText } = render(ImportExportPanel);

      const exportButton = getByText('Export Configuration');
      await act(async () => {
        await userEvent.click(exportButton);
      });

      expect(getByText('Exporting...')).toBeInTheDocument();

      resolvePromise();
    });
  });

  describe('Import Books', () => {
    it('calls importBooks when file is selected', async () => {
      const mockFile = new File(['title,author\nTest,Author'], 'books.csv', { type: 'text/csv' });
      importBooks.mockResolvedValue({ success: true, data: { imported: 1 } });

      const { container } = render(ImportExportPanel);

      // Find the file input for books
      const fileInputs = container.querySelectorAll('input[type="file"]');
      const booksInput = container.querySelector('input[aria-label="Import books file"]');

      await act(async () => {
        await fireEvent.change(booksInput, { target: { files: [mockFile] } });
      });

      expect(importBooks).toHaveBeenCalledWith(mockFile);
    });

    it('shows import result on success', async () => {
      const mockFile = new File(['title,author\nTest,Author'], 'books.csv', { type: 'text/csv' });
      importBooks.mockResolvedValue({ success: true, data: { imported: 5 } });

      const { container, getByText } = render(ImportExportPanel);

      const fileInputs = container.querySelectorAll('input[type="file"]');
      const booksInput = container.querySelector('input[aria-label="Import books file"]');

      await act(async () => {
        await fireEvent.change(booksInput, { target: { files: [mockFile] } });
      });

      await waitFor(() => {
        expect(getByText(/Imported: 5 books/)).toBeInTheDocument();
      });
    });

    it('shows alert on import failure', async () => {
      window.alert = vi.fn();
      const mockFile = new File(['data'], 'books.csv', { type: 'text/csv' });
      importBooks.mockResolvedValue({ success: false, error: 'Invalid CSV' });

      const { container } = render(ImportExportPanel);

      const fileInputs = container.querySelectorAll('input[type="file"]');
      const booksInput = container.querySelector('input[aria-label="Import books file"]');

      await act(async () => {
        await fireEvent.change(booksInput, { target: { files: [mockFile] } });
      });

      expect(window.alert).toHaveBeenCalledWith('Import failed: Invalid CSV');
    });

    it('handles import error with alert', async () => {
      window.alert = vi.fn();
      const mockFile = new File(['data'], 'books.csv', { type: 'text/csv' });
      importBooks.mockRejectedValue(new Error('Network error'));

      const { container } = render(ImportExportPanel);

      const fileInputs = container.querySelectorAll('input[type="file"]');
      const booksInput = container.querySelector('input[aria-label="Import books file"]');

      await act(async () => {
        await fireEvent.change(booksInput, { target: { files: [mockFile] } });
      });

      expect(window.alert).toHaveBeenCalledWith('Import failed: Network error');
    });
  });

  describe('Import Config', () => {
    it('calls importConfig when file is selected', async () => {
      const mockFile = new File(['key,value\ntest,123'], 'config.csv', { type: 'text/csv' });
      importConfig.mockResolvedValue({ success: true, data: { shelves_imported: 1 } });

      const { container } = render(ImportExportPanel);

      // Find the file input for config by label — the panel's groups are not in
      // the same order as its inputs, so positional indexes are not stable.
      const configInput = container.querySelector('input[aria-label="Import configuration file"]');

      await act(async () => {
        await fireEvent.change(configInput, { target: { files: [mockFile] } });
      });

      expect(importConfig).toHaveBeenCalledWith(mockFile);
    });

    it('shows config import result on success', async () => {
      const mockFile = new File(['key,value\ntest,123'], 'config.csv', { type: 'text/csv' });
      importConfig.mockResolvedValue({
        success: true,
        data: {
          shelves_imported: 2,
          containers_imported: 10,
          led_mappings_imported: 5,
          controllers_imported: 1,
          settings_updated: true,
        },
      });

      const { container, getByText } = render(ImportExportPanel);

      const configInput = container.querySelector('input[aria-label="Import configuration file"]');

      await act(async () => {
        await fireEvent.change(configInput, { target: { files: [mockFile] } });
      });

      await waitFor(() => {
        expect(getByText(/Shelves: 2/)).toBeInTheDocument();
      });
    });

    it('shows alert on config import failure', async () => {
      window.alert = vi.fn();
      const mockFile = new File(['data'], 'config.csv', { type: 'text/csv' });
      importConfig.mockResolvedValue({ success: false, error: 'Invalid format' });

      const { container } = render(ImportExportPanel);

      const configInput = container.querySelector('input[aria-label="Import configuration file"]');

      await act(async () => {
        await fireEvent.change(configInput, { target: { files: [mockFile] } });
      });

      expect(window.alert).toHaveBeenCalledWith('Import failed: Invalid format');
    });
  });

  describe('Full Library Backup', () => {
    it('renders the section + format select defaulting to .zip', () => {
      const { getByText, getByLabelText } = render(ImportExportPanel);

      expect(getByText(/Full Library Backup/)).toBeInTheDocument();
      const select = getByLabelText('Backup file format');
      expect(select).toHaveValue('zip');
    });

    it('starts a download of the selected format', async () => {
      // Capture the programmatic anchor (this jsdom build's click() does not
      // dispatch reliably, so we inspect the anchor instead of the click).
      const appended = [];
      const originalAppend = document.body.appendChild.bind(document.body);
      const appendSpy = vi.spyOn(document.body, 'appendChild').mockImplementation((node) => {
        appended.push(node);
        return originalAppend(node);
      });

      const { getByText, getByLabelText } = render(ImportExportPanel);
      await act(async () => {
        await userEvent.click(getByText('Download Backup'));
      });

      const anchors = appended.filter((n) => n.tagName === 'A');
      expect(anchors).toHaveLength(1);
      expect(anchors[0].getAttribute('href')).toBe('/api/backup/export?format=zip');
      expect(anchors[0].getAttribute('download')).toBe('');

      // Switch to .tar.gz and download again.
      appended.length = 0;
      await act(async () => {
        await fireEvent.change(getByLabelText('Backup file format'), { target: { value: 'targz' } });
      });
      await act(async () => {
        await userEvent.click(getByText('Download Backup'));
      });
      const anchors2 = appended.filter((n) => n.tagName === 'A');
      expect(anchors2).toHaveLength(1);
      expect(anchors2[0].getAttribute('href')).toBe('/api/backup/export?format=targz');

      expect(getByText(/Download started/)).toBeInTheDocument();
      appendSpy.mockRestore();
    });
  });

  describe('Restore Backup', () => {
    function restoreInput(container) {
      return container.querySelector('input[aria-label="Restore backup file"]');
    }

    // A populated prepare: a target with shelves, a two-shelf plan, the
    // consolidated table (a shelved book, a homeless book, and a stray cover
    // row with a blank title), and one orphaned shelf photo.
    const prepFixture = {
      session_id: 'sess-1',
      format: 'zip',
      target_shelves: 2,
      plan: [
        { shelf_uuid: 'shA', letter: 'A', description: 'Desk shelf', containers: 2, books: 3, in_target: false, letter_conflict: false, ignored: false },
        { shelf_uuid: 'shB', letter: 'B', description: 'Floor shelf', containers: 1, books: 1, in_target: false, letter_conflict: false, ignored: false },
      ],
      books: [
        { book_uuid: 'bk1', isbn13: '9780000000001', title: 'Shelved Book', authors: 'A Author', cover_s: false, cover_m: false, cover_l: true, isbn_in_target: false, home_shelf_uuid: 'shA', home_container: 'A-1', shelf_letter: 'A', is_checked_in: true, is_missing: false },
        { book_uuid: 'bk2', isbn13: '9780000000002', title: 'Homeless Book', authors: 'B Author', cover_s: false, cover_m: false, cover_l: false, isbn_in_target: false, home_shelf_uuid: '', home_container: '', shelf_letter: '', is_checked_in: false, is_missing: true, reason: 'was missing in the backup' },
        { path: 'covers/9780000000099-L.jpg', isbn13: '9780000000099', title: '', authors: '', cover_s: false, cover_m: false, cover_l: true, isbn_in_target: false, reason: 'no book in the library matches its ISBN' },
      ],
      orphan_photos: [
        { path: 'shelf-photos/Z-Old-Shelf.png', size: 1234, reason: 'no shelf references this photo' },
      ],
      errors: [],
    };

    // The empty prepare of a fresh install with nothing to decide on.
    const emptyPrep = {
      session_id: 'sess-1',
      format: 'zip',
      target_shelves: 0,
      plan: [],
      books: [],
      orphan_photos: [],
    };

    const summaryFixture = {
      format: 'zip',
      config_import: { shelves_imported: 2, containers_imported: 3, skipped: 1 },
      books_import: { imported: 5 },
      cover_files_copied: 8,
      shelf_photos_copied: 1,
      books_ignored: 1,
      images_ignored: 1,
      orphan_books: [
        { book_uuid: 'u1', isbn13: '9780000000009', title: 'Homeless Book', authors: 'X Y', source_location: 'A-1' },
      ],
      orphan_photos: [
        { path: 'shelf-photos/Z-Old-Shelf.png', size: 1234, reason: 'no shelf references this photo' },
      ],
      orphan_cover_images: [],
      errors: [],
    };

    // Hash + upload resolve immediately so tests land in the prepare result.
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

    async function startRestore(container, file) {
      await act(async () => {
        await fireEvent.change(restoreInput(container), { target: { files: [file] } });
      });
    }

    // The row's [Ignore] button (the last toggle button in its row).
    function ignoreButton(row) {
      return row.querySelector('button.toggle-btn:last-child');
    }

    it('renders the restore file button', () => {
      const { getByText } = render(ImportExportPanel);
      expect(getByText('Browse for SimpleLibrary backup file...')).toBeInTheDocument();
    });

    it('runs the phase machine, skips the decisions on a fresh install, and shows the post-flight summary', async () => {
      const mockFile = new File(['fake archive bytes'], 'backup.zip', { type: 'application/zip' });
      mockTransport(mockFile);
      prepareBackupRestore.mockResolvedValue(emptyPrep);
      commitBackupRestore.mockResolvedValue(summaryFixture);

      const { container, getByText, queryByText } = render(ImportExportPanel);
      await startRestore(container, mockFile);

      // The restore flow runs in an unawaited async IIFE, so give the
      // hash → upload → prepare chain a beat before asserting on the calls.
      await waitFor(() => expect(hashFile).toHaveBeenCalledWith(mockFile, expect.objectContaining({ onProgress: expect.any(Function) })));
      expect(uploadBackupFile).toHaveBeenCalledWith(mockFile, expect.objectContaining({ endpoint: '/api/backup/upload/' }));
      await waitFor(() => expect(prepareBackupRestore).toHaveBeenCalledWith({ sha256: 'abc123', uploadId: 'deadbeef01' }));

      // Fresh install + nothing to decide → the commit runs straight away
      // with the default decisions (import everything, ignore nothing),
      // and the decision UI is never shown.
      await waitFor(() =>
        expect(commitBackupRestore).toHaveBeenCalledWith({
          sessionId: 'sess-1',
          ignoredShelfUuids: [],
          ignoredBookUuids: [],
          ignoredImagePaths: [],
        }),
      );
      expect(queryByText('Confirm restore')).not.toBeInTheDocument();

      await waitFor(() => expect(getByText(/Shelves: 2/)).toBeInTheDocument());
      expect(getByText(/Containers: 3/)).toBeInTheDocument();
      expect(getByText(/Books: 5/)).toBeInTheDocument();
      expect(getByText(/Cover files: 8/)).toBeInTheDocument();
      expect(getByText(/1 book\(s\) had no home/)).toBeInTheDocument();
      expect(getByText('Homeless Book')).toBeInTheDocument();
      expect(getByText(/1 book\(s\) were skipped by your \[Ignore\] choices/)).toBeInTheDocument();
      expect(getByText(/1 image file\(s\) were not imported by your \[Ignore\] choices/)).toBeInTheDocument();
      expect(getByText(/1 orphaned image file\(s\) were kept on disk/)).toBeInTheDocument();
    });

    it('pauses for the user\'s decisions and shows every reconciliation row', async () => {
      const mockFile = new File(['fake archive bytes'], 'backup.zip', { type: 'application/zip' });
      mockTransport(mockFile);
      prepareBackupRestore.mockResolvedValue(prepFixture);
      commitBackupRestore.mockResolvedValue(summaryFixture);

      const { container, getByText } = render(ImportExportPanel);
      await startRestore(container, mockFile);
      await waitFor(() => expect(getByText('Confirm restore')).toBeInTheDocument());

      // Nothing has been merged yet — the commit waits for the confirmation.
      expect(commitBackupRestore).not.toHaveBeenCalled();
      // The consolidated table shows ALL backup books (shelved and homeless
      // alike) plus the stray cover row.
      expect(getByText('Shelved Book')).toBeInTheDocument();
      expect(getByText('Homeless Book')).toBeInTheDocument();
      expect(getByText('no book in the library matches its ISBN')).toBeInTheDocument();
      expect(getByText('Orphaned images (1)')).toBeInTheDocument();
    });

    it('live-updates the destination with the shelf decisions and sends the user\'s choices on confirm', async () => {
      const mockFile = new File(['fake archive bytes'], 'backup.zip', { type: 'application/zip' });
      mockTransport(mockFile);
      prepareBackupRestore.mockResolvedValue(prepFixture);
      commitBackupRestore.mockResolvedValue(summaryFixture);

      const { container, getByText, getByRole } = render(ImportExportPanel);
      await startRestore(container, mockFile);
      const confirm = await waitFor(() => getByText('Confirm restore'));

      const shelvedRow = getByRole('row', { name: /Shelved Book/ });
      // Its shelf imports by default → the backup home is the destination.
      expect(shelvedRow.textContent).toContain('Shelf A · A-1');

      // [Ignore] the homeless book, [Ignore] shelf B, [Ignore] the stray cover.
      await act(async () => { await userEvent.click(ignoreButton(getByRole('row', { name: /Homeless Book/ }))); });
      await act(async () => { await userEvent.click(getByRole('row', { name: /Floor shelf/ }).querySelector('button.toggle-btn:last-child')); });
      await act(async () => { await userEvent.click(ignoreButton(getByRole('row', { name: /no book in the library matches its ISBN/ }))); });

      // Ignore shelf A → the shelved book's destination flips live to the Inbox.
      await act(async () => {
        await userEvent.click(getByRole('row', { name: /Desk shelf/ }).querySelector('button.toggle-btn:last-child'));
      });
      expect(shelvedRow.textContent).toContain('Inbox');

      // [Keep all] resets every book/image decision (the user changed their mind).
      await act(async () => { await userEvent.click(getByText('Keep all')); });

      // [Ignore all] the orphaned photos (the third table's bulk action).
      await act(async () => { await userEvent.click(getByText('Ignore all')); });

      await act(async () => { await userEvent.click(confirm); });

      await waitFor(() =>
        expect(commitBackupRestore).toHaveBeenCalledWith({
          sessionId: 'sess-1',
          ignoredShelfUuids: ['shB', 'shA'], // in click order
          ignoredBookUuids: [], // keep-all won over the earlier per-row ignores
          ignoredImagePaths: ['shelf-photos/Z-Old-Shelf.png'], // keep-all, then the photos bulk
        }),
      );
      await waitFor(() => expect(getByText(/Shelves: 2/)).toBeInTheDocument());
    });

    it('paginates the consolidated table and switches page sizes', async () => {
      const manyBooks = Array.from({ length: 60 }, (_, i) => ({
        book_uuid: `bk${i}`, isbn13: `97800000001${String(i).padStart(2, '0')}`, title: `Book ${String(i).padStart(2, '0')}`, authors: 'Author', cover_s: false, cover_m: false, cover_l: false, isbn_in_target: false,
      }));
      const bigPrep = { ...prepFixture, books: manyBooks, orphan_photos: [] };
      prepareBackupRestore.mockResolvedValue(bigPrep);

      const mockFile = new File(['fake archive bytes'], 'backup.zip', { type: 'application/zip' });
      mockTransport(mockFile);

      const { container, getByLabelText, getByText } = render(ImportExportPanel);
      await startRestore(container, mockFile);
      await waitFor(() => expect(getByText('Confirm restore')).toBeInTheDocument());

      const bodyRows = () => container.querySelectorAll('.recon-books tbody tr');
      expect(getByText(/Page 1 of 2 · 60 rows/)).toBeInTheDocument();
      expect(bodyRows()).toHaveLength(50);

      // Next page → the remaining 10 rows.
      const pagers = container.querySelectorAll('.recon-pager');
      await act(async () => { await userEvent.click(pagers[pagers.length - 1]); });
      await waitFor(() => expect(getByText(/Page 2 of 2 · 60 rows/)).toBeInTheDocument());
      expect(bodyRows()).toHaveLength(10);

      // "All" → every row on one page.
      await act(async () => { await fireEvent.change(getByLabelText('Rows per page'), { target: { value: 'all' } }); });
      await waitFor(() => expect(bodyRows()).toHaveLength(60));
      expect(getByText(/Page 1 of 1 · 60 rows/)).toBeInTheDocument();
    });

    it('sorts the consolidated table by column header', async () => {
      const mockFile = new File(['fake archive bytes'], 'backup.zip', { type: 'application/zip' });
      mockTransport(mockFile);
      prepareBackupRestore.mockResolvedValue(prepFixture);
      commitBackupRestore.mockResolvedValue(summaryFixture);

      const { container, getByText, getByRole } = render(ImportExportPanel);
      await startRestore(container, mockFile);
      await waitFor(() => expect(getByText('Confirm restore')).toBeInTheDocument());

      // Default: title ascending — the stray cover row (blank title) sorts last.
      const firstRow = () => container.querySelector('.recon-books tbody tr');
      expect(firstRow().textContent).toContain('Homeless Book');

      // ISBN ascending puts the lowest ISBN first (the stray cover, the
      // highest ISBN, last — its ISBN cell renders blank per the row spec,
      // so assert on its reason text).
      await act(async () => { await userEvent.click(getByRole('columnheader', { name: /ISBN/ })); });
      await waitFor(() => expect(firstRow().textContent).toContain('9780000000001'));

      // …and descending puts the stray cover first.
      await act(async () => { await userEvent.click(getByRole('columnheader', { name: /ISBN/ })); });
      await waitFor(() => expect(firstRow().textContent).toContain('no book in the library matches its ISBN'));
    });

    it('renders the covers cell with the size flags', async () => {
      const mockFile = new File(['fake archive bytes'], 'backup.zip', { type: 'application/zip' });
      mockTransport(mockFile);
      prepareBackupRestore.mockResolvedValue(prepFixture);
      commitBackupRestore.mockResolvedValue(summaryFixture);

      const { container, getByText, getByRole } = render(ImportExportPanel);
      await startRestore(container, mockFile);
      await waitFor(() => expect(getByText('Confirm restore')).toBeInTheDocument());

      const flags = (row) => row.querySelector('.covers-cell').textContent.replace(/\s+/g, '');

      const shelved = getByRole('row', { name: /Shelved Book/ });
      expect(flags(shelved)).toBe('❌❌✅');

      const homeless = getByRole('row', { name: /Homeless Book/ });
      expect(flags(homeless)).toBe('❌❌❌');
    });

    it('shows a failure message when the upload itself fails', async () => {
      const mockFile = new File(['data'], 'backup.zip', { type: 'application/zip' });
      hashFile.mockResolvedValue('abc123');
      uploadBackupFile.mockRejectedValue(new Error('connection lost during upload'));

      const { container, getByText } = render(ImportExportPanel);
      await startRestore(container, mockFile);

      await waitFor(() => expect(getByText(/Restore failed: connection lost during upload/)).toBeInTheDocument());
      expect(prepareBackupRestore).not.toHaveBeenCalled();
      expect(commitBackupRestore).not.toHaveBeenCalled();
    });

    it('shows the server error when the prepare rejects', async () => {
      const mockFile = new File(['data'], 'backup.zip', { type: 'application/zip' });
      hashFile.mockResolvedValue('abc123');
      uploadBackupFile.mockResolvedValue('deadbeef01');
      prepareBackupRestore.mockRejectedValue(new Error('whole-file checksum mismatch: got …, expected …'));

      const { container, getByText } = render(ImportExportPanel);
      await startRestore(container, mockFile);

      await waitFor(() => expect(getByText(/Restore failed: whole-file checksum mismatch/)).toBeInTheDocument());
      expect(commitBackupRestore).not.toHaveBeenCalled();
    });

    it('shows the server error when the commit rejects', async () => {
      const mockFile = new File(['data'], 'backup.zip', { type: 'application/zip' });
      mockTransport(mockFile);
      prepareBackupRestore.mockResolvedValue(prepFixture);
      commitBackupRestore.mockRejectedValue(new Error('restore session not found or expired'));

      const { container, getByText } = render(ImportExportPanel);
      await startRestore(container, mockFile);
      const confirm = await waitFor(() => getByText('Confirm restore'));
      await act(async () => { await userEvent.click(confirm); });

      await waitFor(() => expect(getByText(/Restore failed: restore session not found or expired/)).toBeInTheDocument());
    });
  });

  describe('UI State', () => {
    it('disables export buttons during export', async () => {
      let resolvePromise;
      exportBooks.mockReturnValue(new Promise(resolve => {
        resolvePromise = () => resolve(new Blob(['data']));
      }));

      const { getByText } = render(ImportExportPanel);

      const exportButton = getByText('Export Books');
      await act(async () => {
        await userEvent.click(exportButton);
      });

      expect(getByText('Exporting...')).toBeInTheDocument();
      expect(getByText('Exporting...')).toBeDisabled();

      resolvePromise();
    });

    it('shows import result with errors', async () => {
      const mockFile = new File(['data'], 'books.csv', { type: 'text/csv' });
      importBooks.mockResolvedValue({
        success: true,
        data: { imported: 3, errors: ['Row 2: invalid ISBN', 'Row 5: missing title'] },
      });

      const { container, getByText } = render(ImportExportPanel);

      const fileInputs = container.querySelectorAll('input[type="file"]');
      const booksInput = container.querySelector('input[aria-label="Import books file"]');

      await act(async () => {
        await fireEvent.change(booksInput, { target: { files: [mockFile] } });
      });

      await waitFor(() => {
        expect(getByText(/2 errors occurred/)).toBeInTheDocument();
      });
    });

    it('renders error details in collapsible section', async () => {
      const mockFile = new File(['data'], 'books.csv', { type: 'text/csv' });
      importBooks.mockResolvedValue({
        success: true,
        data: { imported: 1, errors: ['Error 1', 'Error 2'] },
      });

      const { container, getByText } = render(ImportExportPanel);

      const fileInputs = container.querySelectorAll('input[type="file"]');
      const booksInput = container.querySelector('input[aria-label="Import books file"]');

      await act(async () => {
        await fireEvent.change(booksInput, { target: { files: [mockFile] } });
      });

      await waitFor(() => {
        expect(getByText('View errors')).toBeInTheDocument();
      });
    });
  });

  describe('CSV accordion', () => {
    it('tucks the CSV import/export into an accordion, collapsed by default', () => {
      const { container, getByText } = render(ImportExportPanel);

      const accordion = container.querySelector('details.csv-accordion');
      expect(accordion).not.toBeNull();
      expect(accordion.hasAttribute('open')).toBe(false);
      expect(getByText('CSV import/export')).toBeInTheDocument();

      // Both CSV groups (and their buttons) live inside the accordion, so
      // the universal backup card stays the prominent primary path.
      expect(getByText('Book Library')).toBeInTheDocument();
      expect(getByText('System Configuration')).toBeInTheDocument();
      expect(getByText('Export Books')).toBeInTheDocument();
      expect(getByText('Export Configuration')).toBeInTheDocument();
    });

    it('expands on a summary click', async () => {
      const { container } = render(ImportExportPanel);

      const accordion = container.querySelector('details.csv-accordion');
      await act(async () => {
        await userEvent.click(accordion.querySelector('summary'));
      });

      expect(accordion.hasAttribute('open')).toBe(true);
    });
  });
});
