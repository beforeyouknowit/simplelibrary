// LibraryBackupDownload — the format select + [Download Backup] block shared
// by the panel, the wizard's import pane, and the destroy modal.
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, fireEvent } from '@testing-library/svelte/svelte5';

import LibraryBackupDownload from './LibraryBackupDownload.svelte';
import { backupDownloadUrl } from '../lib/api.js';

vi.mock('../lib/api.js', () => ({
  backupDownloadUrl: vi.fn((format = 'zip') => `/api/backup/export?format=${format}`),
}));

describe('LibraryBackupDownload', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('offers the two formats and the download button', () => {
    const { container } = render(LibraryBackupDownload);
    const select = container.querySelector('.backup-format-select');
    expect(select).not.toBeNull();
    expect([...select.options].map((o) => o.value)).toEqual(['zip', 'targz']);
    const btn = [...container.querySelectorAll('button')].find((b) => b.textContent.includes('Download Backup'));
    expect(btn).not.toBeNull();
  });

  it('downloads the selected format and notes the start', async () => {
    const { container } = render(LibraryBackupDownload);
    const select = container.querySelector('.backup-format-select');
    const btn = [...container.querySelectorAll('button')].find((b) => b.textContent.includes('Download Backup'));

    await fireEvent.change(select, { target: { value: 'targz' } });
    await fireEvent.click(btn);

    // The note only renders after the download path has run, so its presence
    // proves the click fired with the selected format.
    expect(backupDownloadUrl).toHaveBeenCalledWith('targz');
    expect(container.querySelector('.backup-download-note')).not.toBeNull();
    expect(container.textContent).toContain('Download started');
  });
});
