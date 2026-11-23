import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, fireEvent, waitFor } from '@testing-library/svelte/svelte5';

// Full-replacement API mock — every function CheckIn.svelte and its
// BookModal import must be listed or it will be undefined.
vi.mock('../lib/api.js', () => ({
  scanISBN: vi.fn(),
  checkInBook: vi.fn(),
  listContainers: vi.fn(),
  getSettings: vi.fn(),
  searchOpenLibrary: vi.fn(),
  createBook: vi.fn(),
  updateBook: vi.fn(),
  deleteBook: vi.fn(),
  deleteCover: vi.fn(),
  uploadCover: vi.fn(),
  toggleBookMissing: vi.fn(),
}));

import {
  scanISBN,
  checkInBook,
  listContainers,
  getSettings,
  searchOpenLibrary,
  createBook,
  updateBook,
  deleteBook,
  deleteCover,
  uploadCover,
  toggleBookMissing,
} from '../lib/api.js';

import CheckIn from './CheckIn.svelte';

describe('CheckIn', () => {
  const homeContainer = { container_uuid: 'container-uuid-1', display_label: 'A-1' };

  const mockBook = {
    book_uuid: 'book-uuid-123',
    isbn13: '9780307887917',
    title: 'The Da Vinci Code',
    authors: 'Dan Brown',
    spine_length: 200,
    spine_width: 150,
    spine_depth: 30,
    cover_url: 'http://example.com/cover.jpg',
    last_location: homeContainer.container_uuid,
    is_checked_in: false,
    fit_override: false,
  };

  beforeEach(() => {
    vi.clearAllMocks();

    scanISBN.mockResolvedValue({ success: true, data: { ...mockBook } });
    checkInBook.mockResolvedValue({ success: true, status: 200, data: { ...mockBook } });
    listContainers.mockResolvedValue({ success: true, data: [homeContainer] });
    getSettings.mockResolvedValue({ success: true, data: { library: { checkin_auto_navigate: false } } });
    searchOpenLibrary.mockResolvedValue({ success: false });
    createBook.mockResolvedValue({ success: true, data: {} });
    updateBook.mockResolvedValue({ success: true });
    deleteBook.mockResolvedValue({ success: true });
    deleteCover.mockResolvedValue({ success: true });
    uploadCover.mockResolvedValue({ success: true, data: {} });
    toggleBookMissing.mockResolvedValue({ success: true });
  });

  function renderPage(props = {}) {
    return render(CheckIn, props);
  }

  // Scan a known book via the app-wide barcode event; resolve once the row lands.
  async function scanKnownBook(container, book = mockBook) {
    scanISBN.mockResolvedValue({ success: true, data: { ...book } });
    window.dispatchEvent(new CustomEvent('barcode-scanned', { detail: book.isbn13 }));
    await waitFor(() => {
      expect(container.querySelector('.checkin-table .book-row')).not.toBeNull();
    });
  }

  describe('Initial rendering', () => {
    it('renders page heading', async () => {
      const { getByText } = renderPage();
      await waitFor(() => expect(getByText('Check In')).toBeInTheDocument());
    });

    it('renders ISBN input field', async () => {
      const { container } = renderPage();
      await waitFor(() => expect(container.querySelector('.isbn-input')).toBeInTheDocument());
    });

    it('shows empty state initially', async () => {
      const { getByText } = renderPage();
      await waitFor(() => expect(getByText(/No books in the check-in queue/i)).toBeInTheDocument());
    });
  });

  describe('Queue (table)', () => {
    it('queues a known book as a table row, selected by default, with its home label', async () => {
      const { container } = renderPage();

      window.dispatchEvent(new CustomEvent('barcode-scanned', { detail: mockBook.isbn13 }));

      const row = await waitFor(() => {
        const row = container.querySelector('.checkin-table .book-row');
        expect(row).not.toBeNull();
        return row;
      });

      expect(row.textContent).toContain('The Da Vinci Code');
      // Home column resolves the container label
      expect(row.querySelector('.col-home').textContent).toBe('A-1');
      // Newly scanned rows are selected by default
      const checkbox = row.querySelector('input[type="checkbox"]');
      expect(checkbox.checked).toBe(true);
      // The batch button is enabled and counts the selection
      const returnBtn = container.querySelector('.return-btn');
      expect(returnBtn.disabled).toBe(false);
      expect(returnBtn.textContent).toContain('Return 1 Book to Inbox');
      expect(container.querySelector('.queue-count').textContent).toContain('1 book in queue');
    });

    it('shows "No location" for a book without a home', async () => {
      const { container } = renderPage();
      await scanKnownBook(container, { ...mockBook, last_location: '' });

      const row = container.querySelector('.checkin-table .book-row');
      expect(row.querySelector('.home-none').textContent).toBe('No location');
    });

    it('warns instead of double-queuing the same book', async () => {
      const { container } = renderPage();
      window.dispatchEvent(new CustomEvent('barcode-scanned', { detail: mockBook.isbn13 }));
      await waitFor(() => expect(container.querySelector('.book-row')).not.toBeNull());

      window.dispatchEvent(new CustomEvent('barcode-scanned', { detail: mockBook.isbn13 }));

      await waitFor(() => {
        expect(container.querySelector('.input-feedback.error').textContent).toContain('already in the check-in queue');
      });
      expect(container.querySelectorAll('.book-row')).toHaveLength(1);
    });

    it('removes a row from the queue with its ✕ button', async () => {
      const { container } = renderPage();
      await scanKnownBook(container);

      await fireEvent.click(container.querySelector('.remove-btn'));

      await waitFor(() => expect(container.querySelector('.book-row')).toBeNull());
      expect(container.textContent).toContain('No books in the check-in queue');
    });

    it('Select All selects every queued row', async () => {
      const { container } = renderPage();
      await scanKnownBook(container);
      await scanKnownBook(container, {
        ...mockBook,
        book_uuid: 'book-uuid-456',
        isbn13: '9780306400462',
        title: 'Another Book',
      });

      // Deselect one row, then re-select everything
      await fireEvent.click(container.querySelector('.book-row input[type="checkbox"]'));
      await fireEvent.click([...container.querySelectorAll('.select-all')].find((b) => b.textContent === 'Deselect'));
      expect(container.querySelectorAll('.book-row input[type="checkbox"]:checked')).toHaveLength(0);

      await fireEvent.click([...container.querySelectorAll('.select-all')].find((b) => b.textContent === 'Select All'));
      await waitFor(() =>
        expect(container.querySelectorAll('.book-row input[type="checkbox"]:checked')).toHaveLength(2)
      );
    });
  });

  describe('"Return to Inbox" batch', () => {
    it('checks each selected book in at its home, then clears the queue row', async () => {
      const navigate = vi.fn();
      const { container } = renderPage({ navigate });
      await scanKnownBook(container);

      await fireEvent.click(container.querySelector('.return-btn'));

      await waitFor(() =>
        expect(checkInBook).toHaveBeenCalledWith(mockBook.book_uuid, homeContainer.container_uuid, false, false)
      );
      await waitFor(() => expect(container.querySelector('.book-row')).toBeNull());
      await waitFor(() =>
        expect(container.querySelector('.input-feedback.success').textContent).toContain('returned home')
      );
      // Auto-navigate is a Display setting — off by default
      expect(navigate).not.toHaveBeenCalled();
    });

    it('checks a homeless book in with an empty location', async () => {
      const { container } = renderPage();
      await scanKnownBook(container, { ...mockBook, last_location: '' });

      await fireEvent.click(container.querySelector('.return-btn'));

      await waitFor(() => expect(checkInBook).toHaveBeenCalledWith(mockBook.book_uuid, '', false, false));
      await waitFor(() =>
        expect(container.querySelector('.input-feedback.success').textContent).toContain('awaiting a spot')
      );
    });

    it('falls back to clear_location when the home is fit-blocked (409)', async () => {
      let calls = 0;
      checkInBook.mockImplementation(async () => {
        calls++;
        if (calls === 1) {
          return { success: false, status: 409, error: 'no fit', data: { reasons: ['Too tall'] } };
        }
        return { success: true, status: 200, data: { ...mockBook, last_location: '' } };
      });

      const { container } = renderPage();
      await scanKnownBook(container);

      await fireEvent.click(container.querySelector('.return-btn'));

      await waitFor(() => expect(checkInBook).toHaveBeenCalledTimes(2));
      // The fallback check-in is homeless
      expect(checkInBook).toHaveBeenLastCalledWith(mockBook.book_uuid, '', false, true);
      await waitFor(() => expect(container.querySelector('.book-row')).toBeNull());
      await waitFor(() =>
        expect(container.querySelector('.input-feedback.success').textContent).toContain('awaiting a spot')
      );
    });

    it('applies the stored fit-override on the first attempt when the book has one', async () => {
      const { container } = renderPage();
      await scanKnownBook(container, { ...mockBook, fit_override: true });

      await fireEvent.click(container.querySelector('.return-btn'));

      await waitFor(() => expect(checkInBook).toHaveBeenCalledWith(mockBook.book_uuid, homeContainer.container_uuid, true, false));
      // No fallback call needed — the override went in on the first attempt
      await waitFor(() => expect(checkInBook).toHaveBeenCalledTimes(1));
    });

    it('auto-navigates to the Inbox when the queue empties and the Display setting is on', async () => {
      getSettings.mockResolvedValue({ success: true, data: { library: { checkin_auto_navigate: true } } });
      const navigate = vi.fn();
      const { container } = renderPage({ navigate });
      await scanKnownBook(container);

      await fireEvent.click(container.querySelector('.return-btn'));

      await waitFor(() => expect(navigate).toHaveBeenCalledWith('inbox'));
    });

    it('does not navigate while books remain queued, even with the Display setting on', async () => {
      getSettings.mockResolvedValue({ success: true, data: { library: { checkin_auto_navigate: true } } });
      const navigate = vi.fn();
      const { container } = renderPage({ navigate });
      await scanKnownBook(container);
      await scanKnownBook(container, {
        ...mockBook,
        book_uuid: 'book-uuid-456',
        isbn13: '9780306400462',
        title: 'Another Book',
      });

      // Return only the first (selected) book…
      await fireEvent.click(container.querySelector('.book-row input[type="checkbox"]')); // deselect the first
      await fireEvent.click(container.querySelector('.return-btn'));

      await waitFor(() => expect(checkInBook).toHaveBeenCalledTimes(1));
      expect(navigate).not.toHaveBeenCalled(); // one book still queued
    });
  });

  describe('App-wide barcode scan', () => {
    it('opens the Add Book modal with the scanned code for a book new to the library', async () => {
      const navigate = vi.fn();
      scanISBN.mockResolvedValue({ success: true }); // no known book
      const { container } = renderPage({ navigate });

      window.dispatchEvent(new CustomEvent('barcode-scanned', { detail: '9780306400462' }));

      await waitFor(() => {
        const isbnInput = container.querySelector('#modal-isbn-input');
        expect(isbnInput).not.toBeNull();
        expect(isbnInput.value).toBe('9780306400462');
      });
      expect(navigate).not.toHaveBeenCalled(); // no auto check-in / navigation
    });

    it('queues a known library book without checking it in', async () => {
      const navigate = vi.fn();
      const { container } = renderPage({ navigate });

      window.dispatchEvent(new CustomEvent('barcode-scanned', { detail: mockBook.isbn13 }));

      await waitFor(() => expect(container.querySelector('.checkin-table .book-row')).not.toBeNull());
      expect(navigate).not.toHaveBeenCalled();
      expect(checkInBook).not.toHaveBeenCalled();
    });
  });

  describe('ISBN validation (typed search)', () => {
    it('accepts valid ISBN-13 and triggers search', async () => {
      const { container } = renderPage();
      const input = container.querySelector('.isbn-input');
      fireEvent.input(input, { target: { value: '9780307887917' } });
      fireEvent.keyDown(input, { key: 'Enter' });
      await waitFor(() => expect(scanISBN).toHaveBeenCalled());
    });

    it('rejects invalid ISBN-13 check digit', async () => {
      const { container } = renderPage();
      const input = container.querySelector('.isbn-input');
      fireEvent.input(input, { target: { value: '9780307887918' } });
      fireEvent.keyDown(input, { key: 'Enter' });
      await waitFor(() => expect(scanISBN).not.toHaveBeenCalled());
    });

    it('rejects non-numeric input', async () => {
      const { container } = renderPage();
      const input = container.querySelector('.isbn-input');
      fireEvent.input(input, { target: { value: 'not-valid' } });
      fireEvent.keyDown(input, { key: 'Enter' });
      await waitFor(() => expect(scanISBN).not.toHaveBeenCalled());
    });

    it('rejects too-short input', async () => {
      const { container } = renderPage();
      const input = container.querySelector('.isbn-input');
      fireEvent.input(input, { target: { value: '123' } });
      fireEvent.keyDown(input, { key: 'Enter' });
      await waitFor(() => expect(scanISBN).not.toHaveBeenCalled());
    });
  });
});
