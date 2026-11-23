import { describe, it, expect, vi, beforeEach } from 'vitest';
import { get } from 'svelte/store';
import { render, fireEvent, waitFor } from '@testing-library/svelte/svelte5';

vi.mock('../lib/api.js', () => ({
  resolveMissing: vi.fn(),
  startHeldHighlights: vi.fn(),
  releaseHeldHighlights: vi.fn(),
}));

import { resolveMissing, startHeldHighlights, releaseHeldHighlights } from '../lib/api.js';
import { returnConfirmOpen } from '../lib/stores.js';
import ReturnConfirmationModal from './ReturnConfirmationModal.svelte';

// The "It's back" flow for a missing book (Inbox's Missing column): scan the
// book's barcode to confirm it's the right copy, then either return it to its
// previous location or clear the location and decide later.
describe('ReturnConfirmationModal ("It\'s back" flow)', () => {
  const ISBN = '9780307887917';

  const mockBook = {
    book_uuid: 'book-1',
    title: 'The Lost Book',
    isbn13: ISBN,
    location: 'A-1',
    last_location: 'a-1-uuid',
    is_missing: true,
  };

  const onResolved = vi.fn();

  beforeEach(() => {
    vi.clearAllMocks();
    returnConfirmOpen.set(false); // singleton store — isolate per test
    resolveMissing.mockResolvedValue({ success: true, status: 200, data: { ...mockBook } });
    startHeldHighlights.mockResolvedValue({ success: true, status: 200, data: { lit: [] } });
    releaseHeldHighlights.mockResolvedValue({ success: true, status: 200, data: { released: [] } });
  });

  function renderModal(overrides = {}) {
    return render(ReturnConfirmationModal, {
      book: overrides.book || { ...mockBook },
      open: true,
      onResolved,
    });
  }

  function scan(code) {
    window.dispatchEvent(new CustomEvent('barcode-scanned', { detail: code }));
  }

  // The scan listener is attached by a deferred $effect, so dispatch inside
  // vi.waitFor; once the phase leaves 'scan' the handler no-ops, which makes
  // the repeated dispatches across polls harmless.
  function awaitConfirmed(container, code = ISBN) {
    return vi.waitFor(() => {
      scan(code);
      expect(container.querySelector('.rcm-confirmed')).not.toBeNull();
    });
  }

  it('opens in the scan phase', () => {
    const { container } = renderModal();
    expect(container.querySelector('.rcm-scan')).not.toBeNull();
    expect(container.querySelector('.rcm-scan-label').textContent).toContain("Scan this book's barcode");
    expect(container.querySelector('.rcm-confirmed')).toBeNull();
    expect(container.querySelector('.rcm-mismatch')).toBeNull();
  });

  it('confirms a matching barcode scan and offers the choices', async () => {
    const { container } = renderModal();
    await awaitConfirmed(container);
    expect(container.querySelector('.rcm-scan')).toBeNull();
    expect(container.querySelector('.rcm-mismatch')).toBeNull();
    const labels = [...container.querySelectorAll('.rcm-btn')].map((b) => b.textContent.trim());
    expect(labels).toContain('Cancel');
    expect(labels).toContain('Decide Later');
    expect(labels.some((t) => t.includes('Return to A-1'))).toBe(true);
  });

  it('flags a mismatched barcode and stays in the scan phase', async () => {
    const { container } = renderModal();
    await vi.waitFor(() => {
      scan('1234567890123');
      expect(container.querySelector('.rcm-mismatch')).not.toBeNull();
    });
    expect(container.querySelector('.rcm-confirmed')).toBeNull();
    expect(container.querySelector('.rcm-scan')).not.toBeNull();
    expect(container.querySelector('.rcm-mismatch').textContent).toContain(ISBN);
  });

  it('returns the book to its previous location on confirm', async () => {
    const { container } = renderModal();
    await awaitConfirmed(container);
    const primary = [...container.querySelectorAll('.rcm-btn.primary')].find((b) =>
      b.textContent.includes('Return to'),
    );
    await fireEvent.click(primary);
    await waitFor(() => expect(resolveMissing).toHaveBeenCalledWith('book-1', 'return'));
    await waitFor(() => expect(onResolved).toHaveBeenCalled());
    await waitFor(() => expect(container.querySelector('.rcm-overlay')).toBeNull());
  });

  it('clears the location when the user chooses to decide later', async () => {
    const { container } = renderModal();
    await awaitConfirmed(container);
    const secondary = container.querySelector('.rcm-btn.secondary');
    expect(secondary.textContent.trim()).toBe('Decide Later');
    await fireEvent.click(secondary);
    await waitFor(() => expect(resolveMissing).toHaveBeenCalledWith('book-1', 'decide-later'));
    await waitFor(() => expect(onResolved).toHaveBeenCalled());
    await waitFor(() => expect(container.querySelector('.rcm-overlay')).toBeNull());
  });

  it('offers "Store This Book" (decide-later) when the book has no location', async () => {
    const { container } = renderModal({ book: { ...mockBook, location: '', last_location: '' } });
    await awaitConfirmed(container);
    const primary = container.querySelector('.rcm-btn.primary');
    expect(primary.textContent.trim()).toBe('Store This Book');
    await fireEvent.click(primary);
    await waitFor(() => expect(resolveMissing).toHaveBeenCalledWith('book-1', 'decide-later'));
    await waitFor(() => expect(onResolved).toHaveBeenCalled());
  });

  it('closes on cancel during the scan phase without resolving', async () => {
    const { container } = renderModal();
    await waitFor(() => expect(container.querySelector('.rcm-btn.cancel')).not.toBeNull());
    await fireEvent.click(container.querySelector('.rcm-btn.cancel'));
    await waitFor(() => expect(container.querySelector('.rcm-overlay')).toBeNull());
    expect(resolveMissing).not.toHaveBeenCalled();
    expect(onResolved).not.toHaveBeenCalled();
  });

  it('signals the app-level scan router while awaiting its scan — and only then', async () => {
    const { container } = renderModal();
    // Armed while in the scan phase (App.svelte bails on this flag).
    await vi.waitFor(() => expect(get(returnConfirmOpen)).toBe(true));
    // Once the scan is confirmed the modal no longer owns the scan, so the
    // router may surface its prompt for other scans.
    await awaitConfirmed(container);
    await vi.waitFor(() => expect(get(returnConfirmOpen)).toBe(false));
    await fireEvent.click([...container.querySelectorAll('.rcm-btn')].find((b) => b.textContent.trim() === 'Cancel'));
    await waitFor(() => expect(container.querySelector('.rcm-overlay')).toBeNull());
    expect(get(returnConfirmOpen)).toBe(false);
  });
});
