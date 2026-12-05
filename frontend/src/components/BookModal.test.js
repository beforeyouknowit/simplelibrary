import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, fireEvent, waitFor } from '@testing-library/svelte/svelte5';

// Full-replacement mock of the API module (everything BookModal +
// FitSuggestionPanel import)
vi.mock('../lib/api.js', () => ({
  searchOpenLibrary: vi.fn(),
  createBook: vi.fn(),
  updateBook: vi.fn(),
  deleteBook: vi.fn(),
  deleteCover: vi.fn(),
  uploadCover: vi.fn(),
  scanISBN: vi.fn(),
  toggleBookMissing: vi.fn(),
  locateContainer: vi.fn(),
  checkOutBook: vi.fn(),
  checkInBook: vi.fn(),
  releaseHeldHighlights: vi.fn(),
  startHeldHighlights: vi.fn(),
}));

import {
  searchOpenLibrary,
  createBook,
  updateBook,
  deleteBook,
  deleteCover,
  uploadCover,
  scanISBN,
  toggleBookMissing,
  locateContainer,
  checkOutBook,
  checkInBook,
  releaseHeldHighlights,
  startHeldHighlights,
} from '../lib/api.js';

import BookModal from './BookModal.svelte';

describe('BookModal', () => {
  beforeEach(() => {
    vi.clearAllMocks();

    // Defaults: nothing in the library, OpenLibrary finds nothing,
    // all write operations succeed.
    scanISBN.mockResolvedValue({ success: true });
    searchOpenLibrary.mockResolvedValue({ success: false });
    createBook.mockResolvedValue({ success: true, data: {} });
    updateBook.mockResolvedValue({ success: true, data: {} });
    deleteBook.mockResolvedValue({ success: true });
    deleteCover.mockResolvedValue({ success: true });
    uploadCover.mockResolvedValue({ success: true, data: {} });
    toggleBookMissing.mockResolvedValue({ success: true });
    locateContainer.mockResolvedValue({ success: true });
    checkOutBook.mockResolvedValue({ success: true, data: {} });
    checkInBook.mockResolvedValue({ success: true, data: {} });
    // FitSuggestionPanel imports these from the same (fully mocked) module;
    // the vi.fn()s must return promises or its .catch() chains throw.
    releaseHeldHighlights.mockResolvedValue({ success: true, data: { released: [] } });
    startHeldHighlights.mockResolvedValue({ success: true, data: { lit: [] } });
  });

  function renderModal(props = {}) {
    return render(BookModal, { open: true, mode: 'add', ...props });
  }

  async function isbnField(container) {
    await waitFor(() => {
      expect(container.querySelector('#modal-isbn-input')).not.toBeNull();
    });
    return container.querySelector('#modal-isbn-input');
  }

  describe('ISBN-10 input handling', () => {
    it('preserves a trailing check-digit X and drops interior Xs', async () => {
      const { container } = renderModal();
      const input = await isbnField(container);

      fireEvent.input(input, { target: { value: '0804x42957X' } });

      await waitFor(() => {
        expect(input.value).toBe('080442957X');
      });
      // The hint informs the user that a double-Enter confirms the ISBN-10
      expect(container.querySelector('.isbn10-hint')).not.toBeNull();
    });

    it('shows the invalid ISBN-10 error and an override button on Enter', async () => {
      const { container } = renderModal();
      const input = await isbnField(container);

      // 1234567890 fails the ISBN-10 check-digit test
      fireEvent.input(input, { target: { value: '1234567890' } });
      fireEvent.keyDown(input, { key: 'Enter' });

      await waitFor(() => {
        expect(container.querySelector('.error-banner')).not.toBeNull();
        expect(container.querySelector('.error-text')?.textContent).toContain('invalid ISBN-10');
      });
      expect(container.querySelector('.override-btn')).not.toBeNull();
    });
  });

  describe('ISBN-10 override save flow', () => {
    it('clears the error when "Override, add anyway" is clicked, then saves with the ISBN-10', async () => {
      const onSaved = vi.fn();
      const { container } = renderModal({ onSaved });
      const input = await isbnField(container);

      fireEvent.input(input, { target: { value: '1234567890' } });
      fireEvent.keyDown(input, { key: 'Enter' });

      await waitFor(() => {
        expect(container.querySelector('.override-btn')).not.toBeNull();
      });
      fireEvent.click(container.querySelector('.override-btn'));

      await waitFor(() => {
        expect(container.querySelector('.error-banner')).toBeNull();
      });
      expect(container.querySelector('.override-banner')).not.toBeNull();

      // Enter a title so the save button enables, then submit the form
      const titleInput = container.querySelector('#modal-title');
      fireEvent.input(titleInput, { target: { value: 'An Older Commercial Book' } });

      const saveBtn = container.querySelector('.save-btn');
      await waitFor(() => {
        expect(saveBtn.disabled).toBe(false);
      });
      fireEvent.submit(container.querySelector('.book-form'));

      await waitFor(() => {
        expect(createBook).toHaveBeenCalledWith(
          expect.objectContaining({
            isbn13: '1234567890',
            title: 'An Older Commercial Book',
          }),
          expect.any(AbortSignal),
        );
      });

      // After the success delay the modal closes and notifies the parent
      await new Promise((r) => setTimeout(r, 1200));
      expect(onSaved).toHaveBeenCalled();
      expect(container.querySelector('.modal-overlay')).toBeNull();
    });
  });

  describe('App-wide barcode scans', () => {
    it('shows an in-modal "already in your library" alert for a known book (stays open, no navigation)', async () => {
      const navigate = vi.fn();
      scanISBN.mockResolvedValue({
        success: true,
        data: { book_uuid: 'known-1', isbn13: '9780307887917', title: 'The Da Vinci Code' },
      });

      const { container } = renderModal({ navigate });

      window.dispatchEvent(new CustomEvent('barcode-scanned', { detail: '9780307887917' }));

      // The alert identifies the book and asks for a different ISBN…
      await waitFor(() => {
        const text = container.querySelector('.error-banner .error-text')?.textContent || '';
        expect(text).toContain('The Da Vinci Code');
        expect(text).toContain('already stored in your library');
      });
      // …the modal stays open (the user can try another ISBN) and nothing navigates.
      expect(container.querySelector('.modal-overlay')).not.toBeNull();
      expect(navigate).not.toHaveBeenCalled();
    });

    it('populates the ISBN field and searches OpenLibrary for a book new to the database', async () => {
      scanISBN.mockResolvedValue({ success: true }); // not in the library
      const { container } = renderModal();

      window.dispatchEvent(new CustomEvent('barcode-scanned', { detail: '9781861972712' }));

      await waitFor(() => {
        const input = container.querySelector('#modal-isbn-input');
        expect(input.value).toBe('9781861972712');
      });
      await waitFor(() => {
        expect(searchOpenLibrary).toHaveBeenCalledWith('9781861972712');
      });
    });
  });

  describe('Locate Book button + button icons (edit-book mode)', () => {
    function renderEditBook(extra = {}) {
      return renderModal({
        mode: 'edit-book',
        data: {
          book_uuid: 'book-1',
          isbn13: '9780307887917',
          title: 'The Da Vinci Code',
          last_location: '',
          ...extra,
        },
      });
    }

    it('renders the Locate Book button disabled when the book has no last_location', async () => {
      const { container } = renderEditBook();

      await waitFor(() => {
        expect(container.querySelector('.btn-locate')).not.toBeNull();
      });
      const locateBtn = container.querySelector('.btn-locate');
      expect(locateBtn.disabled).toBe(true);
      expect(locateBtn.textContent).toContain('Locate Book');
      expect(locateContainer).not.toHaveBeenCalled();
    });

    it('enables with a last_location and triggers the WLED locate animation on click', async () => {
      const { container } = renderEditBook({ last_location: 'container-uuid-1' });

      await waitFor(() => {
        expect(container.querySelector('.btn-locate')).not.toBeNull();
      });
      const locateBtn = container.querySelector('.btn-locate');
      expect(locateBtn.disabled).toBe(false);

      fireEvent.click(locateBtn);

      await waitFor(() => {
        expect(locateContainer).toHaveBeenCalledWith('container-uuid-1');
      });
    });

    it('carries an icon on each action / footer button', async () => {
      const { container } = renderEditBook();

      await waitFor(() => {
        expect(container.querySelector('.btn-upload .btn-action-icon')).not.toBeNull();
      });
      expect(container.querySelector('.btn-missing-toggle .btn-action-icon')).not.toBeNull();
      expect(container.querySelector('.btn-delete-book .btn-action-icon')).not.toBeNull();
      expect(container.querySelector('.save-btn .btn-action-icon')).not.toBeNull();
      expect(container.querySelector('.cancel-btn .btn-action-icon')).not.toBeNull();
    });

    it('shows the check icon on the missing toggle when the book is NOT missing', async () => {
      const { container } = renderEditBook();

      await waitFor(() => {
        const icon = container.querySelector('.btn-missing-toggle .btn-action-icon');
        expect(icon).not.toBeNull();
        expect(icon.className).toContain('icon-check');
        expect(icon.className).not.toContain('icon-missing');
      });
    });

    it('swaps the missing-toggle icon to the question mark when the book IS missing', async () => {
      const { container } = renderEditBook({ is_missing: true });

      await waitFor(() => {
        const icon = container.querySelector('.btn-missing-toggle .btn-action-icon');
        expect(icon).not.toBeNull();
        expect(icon.className).toContain('icon-missing');
        expect(icon.className).not.toContain('icon-check');
      });
    });
  });

  describe('Fit-failure dialog (edit-book 409 flow)', () => {
    const sugs = Array.from({ length: 4 }, (_, i) => ({
      container_uuid: `sug-c${i + 1}`,
      display_label: `C-${i + 1}`,
      fits: true,
      led_mapped: i < 2,
    }));

    function renderFitFailure() {
      updateBook.mockResolvedValue({
        success: false,
        status: 409,
        data: {
          reasons: ['needs 210 mm of width, has 96 mm'],
          suggestions: sugs,
        },
      });
      return renderModal({
        mode: 'edit-book',
        data: {
          book_uuid: 'book-1',
          isbn13: '9780307887917',
          title: 'The Da Vinci Code',
          last_location: '',
        },
      });
    }

    it('renders the server reasons, then the suggestion chips — not the empty branch', async () => {
      const { container } = renderFitFailure();

      await waitFor(() => expect(container.querySelector('.book-form')).not.toBeNull());
      fireEvent.submit(container.querySelector('.book-form'));

      // 409 → the fit-failure dialog with the server's reasons
      await waitFor(() => {
        expect(container.querySelector('.fit-failure-dialog')).not.toBeNull();
      });
      expect(container.textContent).toContain('needs 210 mm of width');
      expect(container.querySelector('.btn-suggest').disabled).toBe(false);

      // Regression: the panel must actually receive the host's
      // reasons/suggestions. It once rendered the empty branch because the
      // props were passed under the wrong names ({fitReasons}/{fitSuggestions}
      // shorthand vs the panel's declared reasons/suggestions).
      fireEvent.click(container.querySelector('.btn-suggest'));
      await waitFor(() => {
        const chips = container.querySelectorAll('.fsp-chip:not(.fsp-more)');
        expect(chips.length).toBe(3);
      });
      expect(container.textContent).toContain('C-1');
      expect(container.textContent).not.toContain('no container or shelf space found');
    });

    it('re-saves with force_fit_override when "Override" is chosen', async () => {
      const { container } = renderFitFailure();
      let calls = 0;
      updateBook.mockImplementation(async () => {
        calls += 1;
        if (calls === 1) {
          return {
            success: false,
            status: 409,
            data: {
              reasons: ['needs 210 mm of width, has 96 mm'],
              suggestions: sugs,
            },
          };
        }
        return { success: true, data: { book_uuid: 'book-1', title: 'The Da Vinci Code' } };
      });

      await waitFor(() => expect(container.querySelector('.book-form')).not.toBeNull());
      fireEvent.submit(container.querySelector('.book-form'));
      await waitFor(() => {
        expect(container.querySelector('.fit-failure-dialog')).not.toBeNull();
      });

      fireEvent.click(container.querySelector('.btn-override'));

      await waitFor(() => expect(calls).toBe(2));
      // updateBook is mocked, so the flag travels as its 2nd argument
      // (the real impl would fold it into the payload).
      expect(updateBook.mock.calls[1][1]).toBe(true);
    });
  });

  describe('Duplicate-ISBN 409 → [Open existing book]', () => {
    const existing = {
      book_uuid: 'existing-1',
      isbn13: '9780307887917',
      title: 'The Da Vinci Code',
      authors: 'Dan Brown',
    };

    // Type a valid ISBN-13 + a title, then submit the add-mode form. createBook
    // is pre-mocked to 409 with an existing book.
    async function saveAddThat409s() {
      createBook.mockResolvedValue({
        success: false,
        status: 409,
        error: 'book with ISBN 9780307887917 already exists',
        data: existing,
      });
      const { container } = renderModal();
      const input = await isbnField(container);
      fireEvent.input(input, { target: { value: '9780307887917' } });
      const titleInput = container.querySelector('#modal-title');
      fireEvent.input(titleInput, { target: { value: 'The Da Vinci Code' } });
      const saveBtn = container.querySelector('.save-btn');
      await waitFor(() => expect(saveBtn.disabled).toBe(false));
      await fireEvent.click(saveBtn);
      return container;
    }

    it('an add-mode save that 409s with a book shows the banner + [Open existing book]', async () => {
      const container = await saveAddThat409s();
      await waitFor(() => {
        expect(container.querySelector('.error-banner')).not.toBeNull();
        expect(container.querySelector('.error-text')?.textContent).toContain('already exists');
      });
      const btn = container.querySelector('.open-existing-btn');
      expect(btn).not.toBeNull();
      expect(btn.textContent).toContain('Open existing book');
    });

    it('clicking [Open existing book] switches the modal to edit mode for that book', async () => {
      const container = await saveAddThat409s();
      await waitFor(() => expect(container.querySelector('.open-existing-btn')).not.toBeNull());
      await fireEvent.click(container.querySelector('.open-existing-btn'));

      await waitFor(() => {
        expect(container.querySelector('.error-banner')).toBeNull(); // the banner is cleared
        expect(container.querySelector('.modal-header h2')?.textContent).toBe('Book Details');
        expect(container.querySelector('#modal-isbn-input')?.value).toBe('9780307887917');
      });
    });

    it('a known scanned book offers [Open existing book] and opens it on click', async () => {
      scanISBN.mockResolvedValue({
        success: true,
        data: { book_uuid: 'known-1', isbn13: '9780307887917', title: 'The Da Vinci Code' },
      });
      const { container } = renderModal();
      window.dispatchEvent(new CustomEvent('barcode-scanned', { detail: '9780307887917' }));

      await waitFor(() => expect(container.querySelector('.open-existing-btn')).not.toBeNull());
      await fireEvent.click(container.querySelector('.open-existing-btn'));
      await waitFor(() => {
        expect(container.querySelector('.modal-header h2')?.textContent).toBe('Book Details');
        expect(container.querySelector('#modal-isbn-input')?.value).toBe('9780307887917');
      });
    });
  });

  describe('Edit save preserves circulation status', () => {
    it('keeps needs_placement and is_checked_in in the update payload', async () => {
      updateBook.mockResolvedValue({ success: true, data: {} });
      const { container } = renderModal({
        mode: 'edit-book',
        data: {
          book_uuid: 'book-1',
          isbn13: '9781861972712',
          title: 'Awaiting Shelving',
          is_checked_in: true,
          needs_placement: true,
          last_location: 'some-uuid',
          location: 'C-3',
        },
      });
      await waitFor(() => expect(container.querySelector('.book-form')).not.toBeNull());
      await fireEvent.submit(container.querySelector('.book-form'));

      await waitFor(() => expect(updateBook).toHaveBeenCalledTimes(1));
      const payload = updateBook.mock.calls[0][0];
      expect(payload.needs_placement).toBe(true);
      expect(payload.is_checked_in).toBe(true);
    });
  });

  describe('Duplicate-ISBN 409 on an edit save', () => {
    function renderEditDup() {
      updateBook.mockResolvedValue({
        success: false,
        status: 409,
        error: 'Another book in your library already uses this ISBN',
        data: { book_uuid: 'other-1', isbn13: '9780307887917', title: 'The Da Vinci Code' },
      });
      return renderModal({
        mode: 'edit-book',
        data: {
          book_uuid: 'book-1',
          isbn13: '9781861972712',
          title: 'Some Other Book',
          last_location: '',
        },
      });
    }

    it('a 409 carrying a book (not a fit payload) blocks the save + offers [Open existing book]', async () => {
      const { container } = renderEditDup();
      await waitFor(() => expect(container.querySelector('.book-form')).not.toBeNull());
      await fireEvent.submit(container.querySelector('.book-form'));

      await waitFor(() => {
        expect(container.querySelector('.open-existing-btn')).not.toBeNull();
        expect(container.querySelector('.fit-failure-dialog')).toBeNull(); // not the fit flow
        expect(container.querySelector('.error-text')?.textContent).toContain('already uses this ISBN');
      });
    });
  });
});
