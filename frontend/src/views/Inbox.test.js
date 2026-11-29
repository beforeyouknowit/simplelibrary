import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, fireEvent, waitFor } from '@testing-library/svelte/svelte5';

vi.mock('../lib/api.js', () => ({
  listInboxAwaiting: vi.fn(),
  updateBook: vi.fn(),
  startHeldHighlights: vi.fn(),
  releaseHeldHighlights: vi.fn(),
}));

// The Inbox's child modals are covered by their own test files; stub them so
// the view tests only exercise the table + wiring.
vi.mock('../components/BookModal.svelte', () => ({
  default: vi.fn(() => null),
}));
vi.mock('../components/LocationSuggestionModal.svelte', () => ({
  default: vi.fn(() => null),
}));
vi.mock('../components/ReturnConfirmationModal.svelte', () => ({
  default: vi.fn(() => null),
}));

import {
  listInboxAwaiting,
  updateBook,
  startHeldHighlights,
  releaseHeldHighlights,
} from '../lib/api.js';
import Inbox from './Inbox.svelte';

// The Inbox is the "awaiting attention" staging area — a single
// Books-style table of library books with no location (need placement) or
// marked missing (need confirmation).
describe('Inbox (awaiting-attention staging area)', () => {
  const noHome = {
    book_uuid: 'b1',
    title: 'No Home',
    authors: 'Author A',
    spine_length: 200,
    spine_width: 30,
    spine_depth: 20,
    last_location: '',
    location: '',
    is_missing: false,
    is_checked_in: true,
  };

  const lost = {
    book_uuid: 'b2',
    title: 'Lost One',
    authors: 'Author B',
    spine_length: 180,
    spine_width: 25,
    spine_depth: 15,
    last_location: 'c-3',
    location: 'C-3',
    is_missing: true,
    is_checked_in: false,
    needs_placement: false,
  };

  // Checked in and awaiting shelving, at its home container (C-9).
  const awaiting = {
    book_uuid: 'b3',
    title: 'Just Returned',
    authors: 'Author C',
    spine_length: 150,
    spine_width: 30,
    spine_depth: 25,
    last_location: 'c-9',
    location: 'C-9',
    is_missing: false,
    is_checked_in: true,
    needs_placement: true,
    fit_override: false,
  };

  beforeEach(() => {
    vi.clearAllMocks();
    listInboxAwaiting.mockResolvedValue({ success: true, data: [] });
    updateBook.mockResolvedValue({ success: true, data: {} });
    startHeldHighlights.mockResolvedValue({ success: true, data: { lit: [] } });
    releaseHeldHighlights.mockResolvedValue({ success: true, data: { released: [] } });
  });

  function rowFor(container, title) {
    return [...container.querySelectorAll('tbody tr.book-row')].find((tr) =>
      tr.textContent.includes(title),
    );
  }

  it('lists the awaiting books as table rows with titles and flags', async () => {
    listInboxAwaiting.mockResolvedValue({ success: true, data: [{ ...noHome }, { ...lost }] });
    const { container } = render(Inbox, {});
    await waitFor(() => expect(container.querySelectorAll('tbody tr.book-row')).toHaveLength(2));
    expect(listInboxAwaiting).toHaveBeenCalled();

    const noHomeRow = rowFor(container, 'No Home');
    expect(noHomeRow).not.toBeUndefined();
    expect(noHomeRow.querySelector('.status-badge--new').textContent).toBe('New');

    const lostRow = rowFor(container, 'Lost One');
    expect(lostRow).not.toBeUndefined();
    expect(lostRow.querySelector('.status-badge--missing').textContent).toBe('Missing');
    expect(lostRow.classList.contains('row-missing')).toBe(true);
  });

  it('derives the Status badge from missing > needs_placement > new', async () => {
    listInboxAwaiting.mockResolvedValue({
      success: true,
      data: [{ ...noHome }, { ...awaiting }, { ...lost }],
    });
    const { container } = render(Inbox, {});
    await waitFor(() => expect(container.querySelectorAll('tbody tr.book-row')).toHaveLength(3));

    // New: no home, not missing, not awaiting shelving.
    expect(rowFor(container, 'No Home').querySelector('.status-badge--new')?.textContent).toBe('New');
    // Needs shelving: checked in and awaiting a home (returned / decided-later).
    expect(rowFor(container, 'Just Returned').querySelector('.status-badge--needs-shelving')?.textContent).toBe('Needs shelving');
    // Missing wins over the other two.
    expect(rowFor(container, 'Lost One').querySelector('.status-badge--missing')?.textContent).toBe('Missing');
  });

  it('offers "Store This Book" for a book with no location', async () => {
    listInboxAwaiting.mockResolvedValue({ success: true, data: [{ ...noHome }] });
    const { container } = render(Inbox, {});
    await waitFor(() => expect(rowFor(container, 'No Home')).not.toBeUndefined());

    const storeBtn = rowFor(container, 'No Home').querySelector('.btn-store');
    expect(storeBtn).not.toBeNull();
    expect(storeBtn.textContent).toContain('Store This Book');

    // The stubbed modal renders nothing; the click must wire through without
    // error (the real modal is covered by its own test file).
    await fireEvent.click(storeBtn);
    await new Promise((r) => setTimeout(r, 0));
  });

  it('shows the location as plain text (no store button) for a located book', async () => {
    listInboxAwaiting.mockResolvedValue({ success: true, data: [{ ...lost }] });
    const { container } = render(Inbox, {});
    await waitFor(() => expect(rowFor(container, 'Lost One')).not.toBeUndefined());

    const locationCell = rowFor(container, 'Lost One').querySelector('.col-location');
    expect(locationCell.textContent).toContain('C-3');
    expect(locationCell.querySelector('.btn-store')).toBeNull();
  });

  it('offers "It\'s back" for a missing book', async () => {
    listInboxAwaiting.mockResolvedValue({ success: true, data: [{ ...lost }] });
    const { container } = render(Inbox, {});
    await waitFor(() => expect(rowFor(container, 'Lost One')).not.toBeUndefined());

    const row = rowFor(container, 'Lost One');
    const returnBtn = row.querySelector('.btn-return');
    expect(returnBtn).not.toBeNull();
    expect(returnBtn.textContent).toContain("It's back");

    await fireEvent.click(returnBtn);
    await new Promise((r) => setTimeout(r, 0));
  });

  it('shows the empty state when nothing needs attention', async () => {
    const { container } = render(Inbox, {}); // default mock: success, no books
    await waitFor(() => expect(container.querySelector('.empty-state')).not.toBeNull());
    expect(container.querySelector('.empty-state').textContent).toContain('Nothing needs attention');
    expect(container.querySelector('.inbox-table')).toBeNull();
  });

  it('offers "Return to C-9" for a checked-in book awaiting shelving; confirming clears the flag and refreshes', async () => {
    listInboxAwaiting.mockResolvedValue({ success: true, data: [{ ...awaiting }] });
    const { container } = render(Inbox, {});
    await waitFor(() => expect(rowFor(container, 'Just Returned')).not.toBeUndefined());

    const btn = rowFor(container, 'Just Returned').querySelector('.btn-return-home');
    expect(btn).not.toBeNull();
    expect(btn.textContent).toContain('Return to C-9');

    // From here on the backend has cleared the flag — the refresh that runs
    // after the confirmation sees an empty awaiting list.
    listInboxAwaiting.mockResolvedValue({ success: true, data: [] });

    await fireEvent.click(btn);
    await waitFor(() => {
      expect(updateBook).toHaveBeenCalledWith(
        expect.objectContaining({ book_uuid: 'b3', needs_placement: false }),
        false, // no fit-override on the book
      );
    });

    // The held "highlight available" light: the home container's
    // strip pulses on click (the "return" kind — ticket 74), and the
    // confirmation releases it again.
    await waitFor(() => expect(startHeldHighlights).toHaveBeenCalledWith(['c-9'], 'return'));
    await waitFor(() => expect(releaseHeldHighlights).toHaveBeenCalledWith(['c-9']));

    // Once the confirmation round-trips, the refreshed list drops the book.
    await waitFor(() => expect(container.querySelector('.empty-state')).not.toBeNull());
    expect(container.querySelector('.btn-return-home')).toBeNull();
  });

  it('never releases ALL held highlights on unmount (suggestion lights persist for the Shelves canvas)', async () => {
    listInboxAwaiting.mockResolvedValue({ success: true, data: [{ ...awaiting }] });
    startHeldHighlights.mockResolvedValue({ success: true, data: { lit: ['c-9'] } });
    const { container, unmount } = render(Inbox, {});
    const btn = await waitFor(() => {
      const b = rowFor(container, 'Just Returned')?.querySelector('.btn-return-home');
      expect(b).not.toBeUndefined();
      return b;
    });
    await fireEvent.click(btn);
    await waitFor(() => expect(startHeldHighlights).toHaveBeenCalledWith(['c-9'], 'return'));
    unmount();
    await new Promise((r) => setTimeout(r, 50));
    // A zero-arg release (release-ALL) would snuff the SUGGESTION lights the
    // user left on to go look on the Shelves page. A SCOPED release of this
    // page's return-home container (the 15s timer / the confirm round-trip)
    // is fine and expected.
    expect(releaseHeldHighlights).not.toHaveBeenCalledWith();
  });

  it('offers "Store This Book" for a checked-in book awaiting shelving with no home', async () => {
    listInboxAwaiting.mockResolvedValue({
      success: true,
      data: [{ ...awaiting, last_location: '', location: '' }],
    });
    const { container } = render(Inbox, {});
    await waitFor(() => expect(rowFor(container, 'Just Returned')).not.toBeUndefined());

    const storeBtn = rowFor(container, 'Just Returned').querySelector('.btn-store');
    expect(storeBtn).not.toBeNull();
    expect(storeBtn.textContent).toContain('Store This Book');
    expect(rowFor(container, 'Just Returned').querySelector('.btn-return-home')).toBeNull();
  });

  describe('Multi-select (Books-page pattern)', () => {
    it('shows the Multi-select toolbar above the table and reveals row checkboxes when on', async () => {
      listInboxAwaiting.mockResolvedValue({ success: true, data: [{ ...noHome }, { ...lost }] });
      const { container } = render(Inbox, {});
      await waitFor(() => expect(container.querySelectorAll('tbody tr.book-row')).toHaveLength(2));

      const toggle = container.querySelector('.multi-select-toggle input[type="checkbox"]');
      expect(toggle).not.toBeNull();
      expect(toggle.checked).toBe(false); // off by default, like the Books page

      await fireEvent.click(toggle);

      await waitFor(() =>
        expect(container.querySelectorAll('tbody tr.book-row input[type="checkbox"]')).toHaveLength(2)
      );
    });

    it('tracks the selection count and clears it when multi-select is switched off', async () => {
      listInboxAwaiting.mockResolvedValue({ success: true, data: [{ ...noHome }, { ...lost }] });
      const { container } = render(Inbox, {});
      await waitFor(() => expect(container.querySelectorAll('tbody tr.book-row')).toHaveLength(2));

      await fireEvent.click(container.querySelector('.multi-select-toggle input[type="checkbox"]'));
      const rowBoxes = container.querySelectorAll('tbody tr.book-row input[type="checkbox"]');
      expect(rowBoxes).toHaveLength(2);
      await fireEvent.click(rowBoxes[0]);
      await waitFor(() => expect(container.querySelector('.selection-count').textContent).toBe('1 selected'));

      // Switching the column off clears the selection (no stale count)
      await fireEvent.click(container.querySelector('.multi-select-toggle input[type="checkbox"]'));
      await waitFor(() => expect(container.querySelector('.selection-count')).toBeNull());
    });
  });

  describe('Pagination (Books-page pattern)', () => {
    it('paginates the table, steps pages, and resets to page 1 on a new page size', async () => {
      // 120 awaiting books → 3 pages at the default 50/page.
      const many = Array.from({ length: 120 }, (_, i) => ({
        ...noHome,
        book_uuid: `bx${i}`,
        title: `Bulk Book ${i}`,
      }));
      listInboxAwaiting.mockResolvedValue({ success: true, data: many });
      const { container } = render(Inbox, {});
      await waitFor(() => expect(container.querySelectorAll('tbody tr.book-row')).toHaveLength(50));

      // Bottom pagination: page 1 of 3, Prev disabled on the first page.
      expect(container.querySelector('.list-pagination .page-indicator').textContent).toBe('Page 1 of 3');
      const prevBtn = container.querySelector('.list-pagination .toggle-btn');
      expect(prevBtn.disabled).toBe(true);

      const nextBtn = [...container.querySelectorAll('.list-pagination .toggle-btn')].pop();
      await fireEvent.click(nextBtn);
      await waitFor(() =>
        expect(container.querySelector('.list-pagination .page-indicator').textContent).toBe('Page 2 of 3'),
      );
      await waitFor(() => expect(container.querySelectorAll('tbody tr.book-row')).toHaveLength(50));
      expect(container.querySelector('.list-pagination .toggle-btn').disabled).toBe(false);

      // "All" in the toolbar group shows the whole list and hides the indicator.
      const allBtn = [...container.querySelectorAll('.page-size-group .toggle-btn')].find(
        (b) => b.textContent.trim() === 'All',
      );
      await fireEvent.click(allBtn);
      await waitFor(() => expect(container.querySelectorAll('tbody tr.book-row')).toHaveLength(120));
      expect(container.querySelector('.list-pagination')).toBeNull();
      expect(container.querySelector('.all-count').textContent).toBe('Showing all 120 books');
    });
  });
});
