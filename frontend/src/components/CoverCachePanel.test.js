import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, fireEvent, waitFor, act } from '@testing-library/svelte/svelte5';
import userEvent from '@testing-library/user-event';
import CoverCachePanel from './CoverCachePanel.svelte';

// Mock the API module — these are imported by CoverCachePanel
vi.mock('../lib/api.js', () => ({
  listBooks: vi.fn(),
  cacheCover: vi.fn(),
  getCoverStats: vi.fn(),
  clearOLCache: vi.fn(),
  clearUserUploads: vi.fn(),
}));

import { listBooks, cacheCover, getCoverStats, clearOLCache, clearUserUploads } from '../lib/api.js';

describe('CoverCachePanel', () => {
  const mockCoverCache = {
    enabled: true,
    path: './covers',
    cached_count: 10,
    ol_cached_count: 4,
    user_uploaded_count: 6,
    total_size_bytes: 5242880, // 5MB
  };

  beforeEach(() => {
    vi.clearAllMocks();
    clearOLCache.mockResolvedValue({ success: true });
    clearUserUploads.mockResolvedValue({ success: true });
  });

  // Read the value shown in a labelled info row (e.g. 'OpenLibrary Cached' -> '4')
  function rowValue(container, label) {
    for (const row of container.querySelectorAll('.info-row')) {
      const labelEl = row.querySelector('.info-label');
      if (labelEl && labelEl.textContent.trim() === label) {
        return row.querySelector('.info-value')?.textContent?.trim();
      }
    }
    return null;
  }

  it('renders the Cover Image Cache section header', () => {
    const { getByText } = render(CoverCachePanel, { coverCache: mockCoverCache });

    expect(getByText(/Cover Image Cache/)).toBeInTheDocument();
  });

  it('displays cache status as "Enabled" when enabled', () => {
    const { getByText } = render(CoverCachePanel, { coverCache: mockCoverCache });

    expect(getByText('Enabled')).toBeInTheDocument();
  });

  it('displays cache status as "Disabled" when disabled', () => {
    const { getByText } = render(CoverCachePanel, {
      coverCache: { ...mockCoverCache, enabled: false },
    });

    expect(getByText('Disabled')).toBeInTheDocument();
  });

  it('displays cache directory path', () => {
    const { getByText } = render(CoverCachePanel, { coverCache: mockCoverCache });

    expect(getByText('./covers')).toBeInTheDocument();
  });

  it('displays cached covers count', () => {
    const { getByText } = render(CoverCachePanel, { coverCache: mockCoverCache });

    expect(getByText('10')).toBeInTheDocument();
  });

  it('formats disk usage in MB', () => {
    const { getByText } = render(CoverCachePanel, { coverCache: mockCoverCache });

    expect(getByText('5 MB')).toBeInTheDocument();
  });

  it('formats 0 bytes as "0 B"', () => {
    const { getByText } = render(CoverCachePanel, {
      coverCache: { ...mockCoverCache, total_size_bytes: 0 },
    });

    expect(getByText('0 B')).toBeInTheDocument();
  });

  it('shows cache and clear buttons when enabled', () => {
    const { getByText } = render(CoverCachePanel, { coverCache: { ...mockCoverCache } });

    expect(getByText('Cache Book Covers from OpenLibrary')).toBeInTheDocument();
    expect(getByText('Clear OpenLibrary-Downloaded Covers')).toBeInTheDocument();
    expect(getByText('Clear User-Uploaded Covers')).toBeInTheDocument();
  });

  it('displays per-source cached cover counts', () => {
    const { container } = render(CoverCachePanel, { coverCache: { ...mockCoverCache } });

    expect(rowValue(container, 'OpenLibrary Cached')).toBe('4');
    expect(rowValue(container, 'User Uploaded')).toBe('6');
  });

  it('hides buttons when cache is disabled', () => {
    const { queryByText } = render(CoverCachePanel, {
      coverCache: { ...mockCoverCache, enabled: false },
    });

    expect(queryByText('Cache Book Covers from OpenLibrary')).toBeNull();
    expect(queryByText('Clear OpenLibrary-Downloaded Covers')).toBeNull();
    expect(queryByText('Clear User-Uploaded Covers')).toBeNull();
  });

  describe('Cache All Covers', () => {
    it('calls listBooks and caches each book cover', async () => {
      const mockBooks = [
        { isbn13: '9780307887917', cover_url: 'http://example.com/cover.jpg' },
        { isbn13: '9780141439518', cover_url: 'http://example.com/cover2.jpg' },
      ];

      listBooks.mockResolvedValue({ success: true, data: mockBooks });
      cacheCover.mockResolvedValue({ success: true });
      getCoverStats.mockResolvedValue({ success: true, data: { cached_count: 2, total_size_bytes: 1024 } });

      const { getByText } = render(CoverCachePanel, { coverCache: mockCoverCache });

      const cacheButton = getByText('Cache Book Covers from OpenLibrary');
      await act(async () => {
        await userEvent.click(cacheButton);
      });

      // Wait for the async caching loop to complete
      await waitFor(() => {
        expect(listBooks).toHaveBeenCalled();
        expect(cacheCover).toHaveBeenCalledTimes(2);
      });
    });

    it('caches books with an ISBN even when cover_url is missing, and skips books without ISBN', async () => {
      const mockBooks = [
        { isbn13: '9780307887917', cover_url: null }, // No cover URL — still cached (backend queries OpenLibrary)
        { isbn13: null, cover_url: 'http://example.com/cover.jpg' }, // No ISBN — skipped
        { isbn13: '9780141439518', cover_url: 'http://example.com/cover.jpg' }, // Valid
      ];

      listBooks.mockResolvedValue({ success: true, data: mockBooks });
      cacheCover.mockResolvedValue({ success: true });
      getCoverStats.mockResolvedValue({ success: true, data: { cached_count: 1 } });

      const { getByText } = render(CoverCachePanel, { coverCache: { ...mockCoverCache } });

      const cacheButton = getByText('Cache Book Covers from OpenLibrary');
      await act(async () => {
        await userEvent.click(cacheButton);
      });

      // Wait for the async caching loop to complete
      await waitFor(() => {
        expect(cacheCover).toHaveBeenCalledTimes(2);
      });

      // Both ISBN-bearing books are cached; the ISBN-less book is skipped
      expect(cacheCover).toHaveBeenCalledWith('9780307887917');
      expect(cacheCover).toHaveBeenCalledWith('9780141439518');
      expect(cacheCover).not.toHaveBeenCalledWith(null);
    });

    it('shows caching progress', async () => {
      const mockBooks = [
        { isbn13: '9780307887917', cover_url: 'http://example.com/cover.jpg' },
      ];

      let resolveCache;
      cacheCover.mockReturnValue(new Promise(resolve => {
        resolveCache = () => resolve({ success: true });
      }));

      listBooks.mockResolvedValue({ success: true, data: mockBooks });
      getCoverStats.mockResolvedValue({ success: true, data: { cached_count: 1 } });

      const { getByText } = render(CoverCachePanel, { coverCache: mockCoverCache });

      const cacheButton = getByText('Cache Book Covers from OpenLibrary');
      await act(async () => {
        await userEvent.click(cacheButton);
      });

      // Progress should show during caching
      expect(getByText(/Caching\.\.\./)).toBeInTheDocument();

      resolveCache();
    });

    it('disables buttons during caching', async () => {
      let resolveCache;
      cacheCover.mockReturnValue(new Promise(resolve => {
        resolveCache = () => resolve({ success: true });
      }));

      listBooks.mockResolvedValue({ success: true, data: [
        { isbn13: '9780307887917', cover_url: 'http://example.com/cover.jpg' },
      ]});
      getCoverStats.mockResolvedValue({ success: true, data: { cached_count: 1 } });

      const { getByText } = render(CoverCachePanel, { coverCache: mockCoverCache });

      const cacheButton = getByText('Cache Book Covers from OpenLibrary');
      await act(async () => {
        await userEvent.click(cacheButton);
      });

      expect(cacheButton).toBeDisabled();

      resolveCache();
    });
  });

  describe('Clear OpenLibrary-Downloaded Covers', () => {
    it('prompts for confirmation before clearing', async () => {
      window.confirm = vi.fn(() => true);

      const { getByText } = render(CoverCachePanel, { coverCache: { ...mockCoverCache } });

      const clearButton = getByText('Clear OpenLibrary-Downloaded Covers');
      await act(async () => {
        await userEvent.click(clearButton);
      });

      expect(window.confirm).toHaveBeenCalledWith(
        expect.stringContaining('Clear all OpenLibrary cached covers')
      );
    });

    it('aborts without calling the API if the user cancels confirmation', async () => {
      window.confirm = vi.fn(() => false);

      const { getByText } = render(CoverCachePanel, { coverCache: { ...mockCoverCache } });

      const clearButton = getByText('Clear OpenLibrary-Downloaded Covers');
      await act(async () => {
        await userEvent.click(clearButton);
      });

      expect(clearOLCache).not.toHaveBeenCalled();
    });

    it('calls clearOLCache on confirmation', async () => {
      window.confirm = vi.fn(() => true);

      const { getByText } = render(CoverCachePanel, { coverCache: { ...mockCoverCache } });

      const clearButton = getByText('Clear OpenLibrary-Downloaded Covers');
      await act(async () => {
        await userEvent.click(clearButton);
      });

      expect(clearOLCache).toHaveBeenCalledTimes(1);
    });

    it('resets the OpenLibrary cached count to 0 after a successful clear', async () => {
      window.confirm = vi.fn(() => true);

      // The component mutates the passed coverCache object (owned by the parent
      // in the app), so assert on the object rather than a re-rendered DOM value.
      // After clearing, the component refreshes stats — mock the refreshed
      // counts (0 OL, 6 user) to verify an OL clear does not clear uploads.
      getCoverStats.mockResolvedValue({
        success: true,
        data: { cached_count: 6, ol_cached_count: 0, user_uploaded_count: 6 },
      });

      const coverCache = { ...mockCoverCache };
      const { getByText } = render(CoverCachePanel, { coverCache });

      const clearButton = getByText('Clear OpenLibrary-Downloaded Covers');
      await act(async () => {
        await userEvent.click(clearButton);
      });

      expect(coverCache.ol_cached_count).toBe(0);
      // User-uploaded count is untouched by an OL clear
      expect(coverCache.user_uploaded_count).toBe(6);
    });

    it('shows an error alert when the clear fails', async () => {
      window.confirm = vi.fn(() => true);
      window.alert = vi.fn();
      clearOLCache.mockResolvedValue({ success: false, error: 'boom' });

      const { getByText } = render(CoverCachePanel, { coverCache: { ...mockCoverCache } });

      const clearButton = getByText('Clear OpenLibrary-Downloaded Covers');
      await act(async () => {
        await userEvent.click(clearButton);
      });

      await waitFor(() => {
        expect(window.alert).toHaveBeenCalledWith(expect.stringContaining('Clear failed'));
      });
    });
  });

  describe('Clear User-Uploaded Covers', () => {
    it('prompts for confirmation before clearing', async () => {
      window.confirm = vi.fn(() => true);

      const { getByText } = render(CoverCachePanel, { coverCache: { ...mockCoverCache } });

      const clearButton = getByText('Clear User-Uploaded Covers');
      await act(async () => {
        await userEvent.click(clearButton);
      });

      expect(window.confirm).toHaveBeenCalledWith(
        expect.stringContaining('Clear all user-uploaded covers')
      );
    });

    it('calls clearUserUploads and resets only the user-uploaded count', async () => {
      window.confirm = vi.fn(() => true);

      // The component mutates the passed coverCache object (owned by the parent
      // in the app), so assert on the object rather than a re-rendered DOM value.
      // After clearing, the component refreshes stats — mock the refreshed
      // counts (4 OL, 0 user) to verify a user-upload clear does not clear OL.
      getCoverStats.mockResolvedValue({
        success: true,
        data: { cached_count: 4, ol_cached_count: 4, user_uploaded_count: 0 },
      });

      const coverCache = { ...mockCoverCache };
      const { getByText } = render(CoverCachePanel, { coverCache });

      const clearButton = getByText('Clear User-Uploaded Covers');
      await act(async () => {
        await userEvent.click(clearButton);
      });

      expect(clearUserUploads).toHaveBeenCalledTimes(1);
      expect(coverCache.user_uploaded_count).toBe(0);
      // OpenLibrary count is untouched by a user-upload clear
      expect(coverCache.ol_cached_count).toBe(4);
    });
  });
});
