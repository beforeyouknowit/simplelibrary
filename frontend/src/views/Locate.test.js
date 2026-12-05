import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { render, fireEvent, waitFor } from '@testing-library/svelte/svelte5';

vi.mock('../lib/api.js', async (importOriginal) => {
  const actual = await importOriginal();
  return {
    ...actual,
    searchBooks: vi.fn(),
    listContainers: vi.fn(),
    locateContainer: vi.fn(),
    getSettings: vi.fn(),
  };
});

import { searchBooks, listContainers, locateContainer, getSettings } from '../lib/api.js';
import Locate from './Locate.svelte';

// 978-0-470-05902-9 passes the Luhn check — the page must treat it as an
// ordinary search term, not a special ISBN scan.
const VALID_ISBN = '9780470059029';

const BOOK = {
  book_uuid: 'b1',
  isbn13: VALID_ISBN,
  title: 'The Test Book',
  authors: 'A. Author',
  publisher: 'Test Press',
  release_year: 2020,
  last_location: 'c-3',
  shelf_letter: 'C',
  shelf_description: 'White Kallax bookshelf',
  cover_url: null,
};
const BOOK_NO_HOME = { ...BOOK, book_uuid: 'b2', isbn13: '9780470059036', title: 'No Home Book', last_location: '' };
const CONTAINER = { container_uuid: 'c-3', display_label: 'C-3' };

// Row lookups scope to the --results table variant so a helper can never
// mistake another table on the page for the search results.
function resultRowFor(container, title) {
  const rows = [...(container.querySelector('.locate-table--results')?.querySelectorAll('tbody tr') ?? [])];
  return rows.find((tr) => tr.textContent.includes(title));
}
function resultRowCount(container) {
  return container.querySelectorAll('.locate-table--results tbody tr').length;
}

async function typeAndSearch(view, value) {
  const input = view.container.querySelector('.isbn-input');
  fireEvent.input(input, { target: { value } });
  fireEvent.keyDown(input, { key: 'Enter' });
  await waitFor(() => expect(searchBooks).toHaveBeenCalledWith(value.trim()));
}

describe('Locate — universal search', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    localStorage.clear();
    listContainers.mockResolvedValue({ success: true, data: [CONTAINER] });
    getSettings.mockResolvedValue({
      success: true,
      data: { wled: { color_locate: '#FFD500', highlight_duration: 10 } },
    });
    locateContainer.mockResolvedValue({ success: true });
    searchBooks.mockResolvedValue({ success: true, data: [] });
  });

  it('runs the search on Enter and renders the result rows', async () => {
    searchBooks.mockResolvedValue({ success: true, data: [BOOK] });
    const view = render(Locate);

    await typeAndSearch(view, 'test book');

    await waitFor(() => expect(resultRowFor(view.container, 'The Test Book')).toBeDefined());
    expect(resultRowCount(view.container)).toBe(1);
    // The (X) appears while the field has text.
    expect(view.container.querySelector('.search-clear-btn')).not.toBeNull();
  });

  it('a typed ISBN-13 runs the search too — no Luhn gate, no Invalid-ISBN error', async () => {
    searchBooks.mockResolvedValue({ success: true, data: [BOOK] });
    const view = render(Locate);

    await typeAndSearch(view, VALID_ISBN);

    await waitFor(() => expect(resultRowFor(view.container, 'The Test Book')).toBeDefined());
    await new Promise((r) => setTimeout(r, 0));
    expect(view.container.querySelector('.input-feedback.error')).toBeNull();
  });

  it('shows the no-match empty state when nothing matches', async () => {
    searchBooks.mockResolvedValue({ success: true, data: [] });
    const view = render(Locate);

    await typeAndSearch(view, 'zzz');
    await new Promise((r) => setTimeout(r, 0));

    const messages = [...view.container.querySelectorAll('.empty-state--locate')].map((e) => e.textContent);
    expect(messages.some((m) => m.includes('No books match'))).toBe(true);
    expect(resultRowCount(view.container)).toBe(0);
  });

  it('surfaces the server error when the search fails', async () => {
    searchBooks.mockResolvedValue({ success: false, error: 'the search blew up' });
    const view = render(Locate);

    await typeAndSearch(view, 'boom');
    await new Promise((r) => setTimeout(r, 0));

    expect(view.container.querySelector('.input-feedback.error')?.textContent).toContain('the search blew up');
    // A failed search renders no results table.
    expect(view.container.querySelector('.locate-table--results')).toBeNull();
  });

  it('resets the search on the (X) click and on an emptied field, without another API call', async () => {
    searchBooks.mockResolvedValue({ success: true, data: [BOOK] });
    const view = render(Locate);
    const input = view.container.querySelector('.isbn-input');

    await typeAndSearch(view, 'test book');
    await waitFor(() => expect(resultRowFor(view.container, 'The Test Book')).toBeDefined());

    // (X) click → the table + (X) disappear; no further search.
    searchBooks.mockClear();
    fireEvent.click(view.container.querySelector('.search-clear-btn'));
    await waitFor(() => expect(view.container.querySelector('.locate-table--results')).toBeNull());
    expect(view.container.querySelector('.search-clear-btn')).toBeNull();
    expect(searchBooks).not.toHaveBeenCalled();

    // Re-run, then empty the field → same reset, and Enter on the empty
    // field must not hit the API either.
    await typeAndSearch(view, 'test book');
    await waitFor(() => expect(resultRowFor(view.container, 'The Test Book')).toBeDefined());
    searchBooks.mockClear();
    fireEvent.input(input, { target: { value: '' } });
    await waitFor(() => expect(view.container.querySelector('.locate-table--results')).toBeNull());
    fireEvent.keyDown(input, { key: 'Enter' });
    await new Promise((r) => setTimeout(r, 0));
    expect(searchBooks).not.toHaveBeenCalled();
  });

  it('NEVER auto-triggers the locate animation — [Locate] is an explicit click', async () => {
    searchBooks.mockResolvedValue({ success: true, data: [BOOK] }); // a located book
    const view = render(Locate);

    await typeAndSearch(view, 'test book');
    await waitFor(() => expect(resultRowFor(view.container, 'The Test Book')).toBeDefined());
    await new Promise((r) => setTimeout(r, 0));

    expect(locateContainer).not.toHaveBeenCalled();
  });

  it('the row [Locate] triggers the LED with the WLED settings values and joins the queue', async () => {
    searchBooks.mockResolvedValue({ success: true, data: [BOOK] });
    // Seed the queue with a different book so the upsert is observable.
    localStorage.setItem('locateQueue', JSON.stringify([{ ...BOOK_NO_HOME, lastSeen: '2026-11-13T09:00:00Z' }]));
    const view = render(Locate);

    await typeAndSearch(view, 'test book');
    const row = await waitFor(() => {
      const r = resultRowFor(view.container, 'The Test Book');
      if (!r) throw new Error('row not found yet');
      return r;
    });
    const locateBtn = row.querySelector('.locate-btn');
    expect(locateBtn).not.toBeNull();
    fireEvent.click(locateBtn);

    // The LED trigger and the queue upsert land in the same async handler;
    // poll BOTH so the persisted queue is settled (a synchronous read right
    // after the trigger can race the handler's continuation). The queue is
    // read synchronously on mount, so the upsert is deterministic.
    await waitFor(() => {
      expect(locateContainer).toHaveBeenCalledWith('c-3', '#FFD500', 10);
      const saved = JSON.parse(localStorage.getItem('locateQueue'));
      expect(saved.map((b) => b.book_uuid)).toEqual(['b1', 'b2']); // new entry on top
    });
    // The history renders, but only in the idle slot — the search is still
    // active, so the results table keeps the stage and the block is hidden.
    expect(view.container.querySelector('.locate-history')).toBeNull();
  });

  it('re-locating an already-queued book moves it to the top of the queue', async () => {
    searchBooks.mockResolvedValue({ success: true, data: [BOOK] });
    localStorage.setItem(
      'locateQueue',
      JSON.stringify([{ ...BOOK_NO_HOME, lastSeen: 'x' }, { ...BOOK, lastSeen: 'y' }])
    );
    const view = render(Locate);

    await typeAndSearch(view, 'test book');
    const row = await waitFor(() => {
      const r = resultRowFor(view.container, 'The Test Book');
      if (!r) throw new Error('row not found yet');
      return r;
    });
    fireEvent.click(row.querySelector('.locate-btn'));

    await waitFor(() => {
      const saved = JSON.parse(localStorage.getItem('locateQueue'));
      expect(saved.map((b) => b.book_uuid)).toEqual(['b1', 'b2']);
    });
  });

  it('a book without a home shows Unknown and no [Locate] button', async () => {
    searchBooks.mockResolvedValue({ success: true, data: [BOOK_NO_HOME] });
    const view = render(Locate);

    await typeAndSearch(view, '9780470059036');
    const row = await waitFor(() => {
      const r = resultRowFor(view.container, 'No Home Book');
      if (!r) throw new Error('row not found yet');
      return r;
    });
    expect(row.querySelector('.location-unknown')).not.toBeNull();
    expect(row.querySelector('.locate-btn')).toBeNull();
  });

  it('annotates the row with which field(s) matched', async () => {
    searchBooks.mockResolvedValue({ success: true, data: [BOOK] });
    const view = render(Locate);

    await typeAndSearch(view, 'kallax');
    const row = await waitFor(() => {
      const r = resultRowFor(view.container, 'The Test Book');
      if (!r) throw new Error('row not found yet');
      return r;
    });
    const badges = [...row.querySelectorAll('.matched-badge')].map((b) => b.textContent);
    // Only the shelf description matched "kallax"; the letter ("C") is
    // exact-match-only so it must NOT badge. The description is quote-wrapped;
    // at 22 chars it stays whole (the chip's CSS wraps it instead of
    // ellipsizing — the JS only ellipsizes past 24).
    expect(badges).toEqual(['Shelf “White Kallax bookshelf”']);
  });

  it('shows the truncation note + page 1 of 4 for a 200-result (capped) response', async () => {
    const big = Array.from({ length: 200 }, (_, i) => ({
      ...BOOK,
      book_uuid: `bk-${i}`,
      title: `Big Book ${i}`,
      last_location: '',
    }));
    searchBooks.mockResolvedValue({ success: true, data: big });
    const view = render(Locate);

    await typeAndSearch(view, 'big');

    await waitFor(() => expect(view.container.querySelector('.results-note')).not.toBeNull());
    expect(view.container.querySelector('.results-note').textContent).toContain('Showing the first 200 matches');
    expect(resultRowCount(view.container)).toBe(50); // default page size
    expect(view.container.querySelector('.page-indicator').textContent).toBe('Page 1 of 4 · 200 results');
  });

  it('pages through results and switches the page size', async () => {
    const set = Array.from({ length: 120 }, (_, i) => ({
      ...BOOK,
      book_uuid: `bk-${i}`,
      title: `Page Book ${i}`,
      last_location: '',
    }));
    searchBooks.mockResolvedValue({ success: true, data: set });
    const view = render(Locate);

    await typeAndSearch(view, 'page');
    await waitFor(() => expect(resultRowCount(view.container)).toBe(50));

    const click = (label) =>
      fireEvent.click(
        [...view.container.querySelectorAll('.results-pagination button')].find((b) => b.textContent.trim() === label)
      );

    click('100');
    await waitFor(() => {
      expect(resultRowCount(view.container)).toBe(100);
      expect(view.container.querySelector('.page-indicator').textContent).toBe('Page 1 of 2 · 120 results');
    });

    click('All');
    await waitFor(() => {
      expect(resultRowCount(view.container)).toBe(120);
      expect(view.container.querySelector('.page-indicator').textContent).toBe('120 results');
    });
    expect(
      [...view.container.querySelectorAll('.results-pagination button')].find((b) => b.textContent.trim() === 'All')
        .classList
    ).toContain('active');
  });

  it('steps to the next page with [Next] and back with [Prev]', async () => {
    const set = Array.from({ length: 120 }, (_, i) => ({
      ...BOOK,
      book_uuid: `bk-${i}`,
      title: `Page Book ${i}`,
      last_location: '',
    }));
    searchBooks.mockResolvedValue({ success: true, data: set });
    const view = render(Locate);

    await typeAndSearch(view, 'page');
    await waitFor(() => expect(resultRowCount(view.container)).toBe(50));

    const findBtn = (label) =>
      [...view.container.querySelectorAll('.results-pagination button')].find(
        (b) => b.textContent.trim() === label
      );

    fireEvent.click(findBtn('Next ›'));
    await waitFor(() => expect(view.container.querySelector('.page-indicator').textContent).toBe('Page 2 of 3 · 120 results'));
    expect(resultRowCount(view.container)).toBe(50);

    fireEvent.click(findBtn('‹ Prev'));
    await waitFor(() => expect(view.container.querySelector('.page-indicator').textContent).toBe('Page 1 of 3 · 120 results'));
  });

  it('renders the Recently located list in the idle slot — newest first, with its last-located time', async () => {
    const threeDaysAgo = new Date(Date.now() - 3 * 24 * 3600 * 1000).toISOString();
    localStorage.setItem(
      'locateQueue',
      JSON.stringify([
        { ...BOOK, lastSeen: new Date(Date.now() - 5 * 60 * 1000).toISOString() }, // newest, on top
        { ...BOOK_NO_HOME, lastSeen: threeDaysAgo },
      ])
    );
    const view = render(Locate);
    await new Promise((r) => setTimeout(r, 50)); // let onMount settle

    // The history still lives in localStorage…
    const saved = JSON.parse(localStorage.getItem('locateQueue'));
    expect(saved.map((b) => b.book_uuid)).toEqual(['b1', 'b2']);
    // …and the page renders it in the idle slot.
    expect(view.container.querySelector('.locate-history')).not.toBeNull();
    expect(view.container.querySelector('.locate-history-title').textContent).toBe('Recently located');
    expect(view.container.querySelector('.locate-history-count').textContent).toBe('2');
    const rows = [...view.container.querySelectorAll('.locate-history-row')];
    expect(rows).toHaveLength(2);
    // Cover placeholder · title · authors · location · relative time.
    expect(rows[0].querySelector('.cover-placeholder--locate')).not.toBeNull();
    expect(rows[0].textContent).toContain('The Test Book');
    expect(rows[0].textContent).toContain('C-3'); // from the loaded containers map
    expect(rows[0].textContent).toContain('5m ago');
    // The home-less snapshot shows as-is (no re-validation) with Unknown.
    expect(rows[1].textContent).toContain('No Home Book');
    expect(rows[1].textContent).toContain('Unknown');
    expect(rows[1].textContent).toContain('3d ago');
  });

  it('[Clear] empties the history — the block disappears until the next locate', async () => {
    localStorage.setItem('locateQueue', JSON.stringify([{ ...BOOK, lastSeen: '2026-11-13T10:00:00Z' }]));
    const view = render(Locate);
    await new Promise((r) => setTimeout(r, 50)); // let onMount settle
    expect(view.container.querySelector('.locate-history')).not.toBeNull();

    fireEvent.click(view.container.querySelector('.locate-history-clear'));

    await waitFor(() => expect(view.container.querySelector('.locate-history')).toBeNull());
    expect(JSON.parse(localStorage.getItem('locateQueue'))).toEqual([]);
    // The hint still stands in the now-empty idle slot.
    expect(
      [...view.container.querySelectorAll('.empty-state--locate')].some((e) =>
        e.textContent.includes('search box')
      )
    ).toBe(true);
  });

  it('a history row click opens the Book Details modal', async () => {
    localStorage.setItem('locateQueue', JSON.stringify([{ ...BOOK, lastSeen: '2026-11-13T10:00:00Z' }]));
    const view = render(Locate);
    await new Promise((r) => setTimeout(r, 50)); // let onMount settle

    const row = view.container.querySelector('.locate-history-row');
    expect(row).not.toBeNull();
    expect(view.container.querySelector('.modal-overlay--book-modal')).toBeNull();
    fireEvent.click(row.querySelector('.locate-history-main'));
    await waitFor(() => expect(view.container.querySelector('.modal-overlay--book-modal')).not.toBeNull());
  });

  it('the history row [Locate] re-fires the LED cue, moves the row to the top, and never opens the modal', async () => {
    const older = new Date(Date.now() - 6 * 3600 * 1000).toISOString();
    const newer = new Date(Date.now() - 5 * 3600 * 1000).toISOString();
    localStorage.setItem(
      'locateQueue',
      JSON.stringify([
        { ...BOOK_NO_HOME, lastSeen: older }, // no home — no [Locate] offered
        { ...BOOK, lastSeen: newer },
      ])
    );
    const view = render(Locate);
    await new Promise((r) => setTimeout(r, 50)); // let onMount settle

    const rows = () => [...view.container.querySelectorAll('.locate-history-row')];
    expect(rows()[0].querySelector('.locate-history-locate')).toBeNull();
    const locateBtn = rows()[1].querySelector('.locate-history-locate');
    expect(locateBtn).not.toBeNull();
    fireEvent.click(locateBtn);

    // The LED trigger + the upsert land in the same async handler; poll
    // both so the persisted queue is settled.
    await waitFor(() => {
      expect(locateContainer).toHaveBeenCalledWith('c-3', '#FFD500', 10);
      const saved = JSON.parse(localStorage.getItem('locateQueue'));
      expect(saved.map((b) => b.book_uuid)).toEqual(['b1', 'b2']); // b1 moved to the top
    });
    // stopPropagation kept the modal closed, and the visible row order
    // follows the queue.
    await new Promise((r) => setTimeout(r, 0));
    expect(view.container.querySelector('.modal-overlay--book-modal')).toBeNull();
    expect(rows()[0].textContent).toContain('The Test Book');
  });

  it('hides the history while a search is active, and brings it back when the search is cleared', async () => {
    searchBooks.mockResolvedValue({ success: true, data: [BOOK] });
    localStorage.setItem('locateQueue', JSON.stringify([{ ...BOOK, lastSeen: '2026-11-13T10:00:00Z' }]));
    const view = render(Locate);
    await new Promise((r) => setTimeout(r, 50)); // let onMount settle
    expect(view.container.querySelector('.locate-history')).not.toBeNull();

    await typeAndSearch(view, 'test book');
    await waitFor(() => expect(resultRowFor(view.container, 'The Test Book')).toBeDefined());
    // The results table takes the stage; the history hides.
    expect(view.container.querySelector('.locate-history')).toBeNull();

    // (X) → the history returns in the idle slot.
    fireEvent.click(view.container.querySelector('.search-clear-btn'));
    await waitFor(() => expect(view.container.querySelector('.locate-history')).not.toBeNull());
  });

  it('[Book Details] opens the shared edit modal for the row', async () => {
    searchBooks.mockResolvedValue({ success: true, data: [BOOK] });
    const view = render(Locate);

    await typeAndSearch(view, 'test book');
    const row = await waitFor(() => {
      const r = resultRowFor(view.container, 'The Test Book');
      if (!r) throw new Error('row not found yet');
      return r;
    });

    // The modal starts closed.
    expect(view.container.querySelector('.modal-overlay--book-modal')).toBeNull();
    // The button carries desktop + mobile text spans, so select by class.
    const openBtn = row.querySelector('.book-details-btn--locate');
    expect(openBtn).not.toBeNull();
    fireEvent.click(openBtn);

    await waitFor(() => expect(view.container.querySelector('.modal-overlay--book-modal')).not.toBeNull());
  });

  it('a row click opens the Edit Book modal, but a [Locate] click does not', async () => {
    searchBooks.mockResolvedValue({ success: true, data: [BOOK] });
    const view = render(Locate);

    await typeAndSearch(view, 'test book');
    const row = await waitFor(() => {
      const r = resultRowFor(view.container, 'The Test Book');
      if (!r) throw new Error('row not found yet');
      return r;
    });

    // Clicking the [Locate] button runs the locate flow only — the actions
    // cell carries no click handler, so it never opens the modal.
    fireEvent.click(row.querySelector('.locate-btn'));
    await new Promise((r) => setTimeout(r, 0));
    expect(view.container.querySelector('.modal-overlay--book-modal')).toBeNull();

    // The matched cell is inside the click region (every cell except the
    // actions cell) — clicking it opens the modal too.
    fireEvent.click(row.querySelector('.col-matched'));
    await new Promise((r) => setTimeout(r, 0));
    expect(view.container.querySelector('.modal-overlay--book-modal')).not.toBeNull();

    // Clicking the cover → location region opens the modal.
    fireEvent.click(row.querySelector('.col-title--locate'));
    await waitFor(() => expect(view.container.querySelector('.modal-overlay--book-modal')).not.toBeNull());
  });

  it('shows the idle hint with no search, and hides it once a search returns results', async () => {
    searchBooks.mockResolvedValue({ success: true, data: [BOOK] });
    // A non-empty history renders BELOW the hint — it must not suppress it.
    localStorage.setItem('locateQueue', JSON.stringify([{ ...BOOK_NO_HOME, lastSeen: 'x' }]));
    const view = render(Locate);
    await new Promise((r) => setTimeout(r, 50)); // let onMount settle

    const idle = [...view.container.querySelectorAll('.empty-state--locate')].map((e) => e.textContent);
    expect(idle).toContain('Enter a term in the search box above to get started.');

    await typeAndSearch(view, 'test book');
    await waitFor(() => expect(resultRowFor(view.container, 'The Test Book')).toBeDefined());

    const after = [...view.container.querySelectorAll('.empty-state--locate')].map((e) => e.textContent);
    expect(after.some((m) => m.includes('search box'))).toBe(false);
  });

  it('sorts the results by a clicked column header (asc, then desc)', async () => {
    // Title order and author order deliberately disagree.
    const results = [
      { ...BOOK, book_uuid: 't1', title: 'Zebra Story', authors: 'Amy' },
      { ...BOOK, book_uuid: 't2', title: 'Apple Story', authors: 'Zed' },
      { ...BOOK, book_uuid: 't3', title: 'Mango Story', authors: 'Max' },
    ];
    searchBooks.mockResolvedValue({ success: true, data: results });
    const view = render(Locate);

    await typeAndSearch(view, 'story');
    await waitFor(() => expect(resultRowCount(view.container)).toBe(3));

    const firstTitle = () =>
      view.container.querySelector('.locate-table--results tbody tr td.col-title--locate')?.textContent;
    const clickHeader = (label) => {
      const th = [...view.container.querySelectorAll('.locate-table--results th')].find((h) =>
        h.textContent.includes(label)
      );
      expect(th).toBeDefined();
      fireEvent.click(th);
    };

    // Server/mock order arrives unsorted; the default title-asc applies.
    await waitFor(() => expect(firstTitle()).toBe('Apple Story'));

    // Author(s) ascending: Amy (Zebra Story) first.
    clickHeader('Author(s)');
    await waitFor(() => expect(firstTitle()).toBe('Zebra Story'));

    // Author(s) descending: Zed (Apple Story) first.
    clickHeader('Author(s)');
    await waitFor(() => expect(firstTitle()).toBe('Apple Story'));
  });
});

// --- Live search-as-you-type ---------------------------------------------
// Fake timers make the debounce + request races deterministic; the final
// observable state is asserted after explicit time advancement (never a raw
// synchronous read right after a mock call — the vitest 1.6
// mockResolvedValue continuation lands a few microtask hops later).

describe('Locate — live search-as-you-type', () => {
  const BOOK_B = {
    ...BOOK,
    book_uuid: 'bb',
    isbn13: '9780470059043',
    title: 'The Kallax Book',
    last_location: '',
  };

  beforeEach(() => {
    vi.clearAllMocks();
    localStorage.clear();
    vi.useFakeTimers();
    listContainers.mockResolvedValue({ success: true, data: [CONTAINER] });
    getSettings.mockResolvedValue({
      success: true,
      data: { wled: { color_locate: '#FFD500', highlight_duration: 10 } },
    });
    locateContainer.mockResolvedValue({ success: true });
    searchBooks.mockResolvedValue({ success: true, data: [] });
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  // Let the onMount round-trips (containers/settings) settle, then type into
  // the field. Returns the rendered view.
  async function setupAndType(value) {
    const view = render(Locate);
    await vi.advanceTimersByTimeAsync(0);
    const input = view.container.querySelector('.isbn-input');
    fireEvent.input(input, { target: { value } });
    return view;
  }

  it('fires the server search after the debounce, with no Enter', async () => {
    searchBooks.mockResolvedValue({ success: true, data: [BOOK] });
    const view = await setupAndType('test book');

    // Not yet: the debounce is still pending.
    await vi.advanceTimersByTimeAsync(200);
    expect(searchBooks).not.toHaveBeenCalled();
    // Past the 300 ms mark: exactly one request, with the trimmed term.
    await vi.advanceTimersByTimeAsync(100);
    expect(searchBooks).toHaveBeenCalledTimes(1);
    expect(searchBooks).toHaveBeenCalledWith('test book');
    await vi.advanceTimersByTimeAsync(0);
    expect(resultRowFor(view.container, 'The Test Book')).not.toBeNull();
  });

  it('re-arms the debounce on every keystroke (one coalesced request)', async () => {
    searchBooks.mockResolvedValue({ success: true, data: [BOOK] });
    const view = render(Locate);
    await vi.advanceTimersByTimeAsync(0);
    const input = view.container.querySelector('.isbn-input');

    fireEvent.input(input, { target: { value: 'c' } });
    await vi.advanceTimersByTimeAsync(200);
    fireEvent.input(input, { target: { value: 'calvin' } }); // re-arms the clock
    await vi.advanceTimersByTimeAsync(299);
    expect(searchBooks).not.toHaveBeenCalled(); // still within the new window
    await vi.advanceTimersByTimeAsync(1);
    expect(searchBooks).toHaveBeenCalledTimes(1);
    expect(searchBooks).toHaveBeenLastCalledWith('calvin');
  });

  it('Enter fires immediately and never double-fires the pending debounce', async () => {
    searchBooks.mockResolvedValue({ success: true, data: [BOOK] });
    const view = render(Locate);
    await vi.advanceTimersByTimeAsync(0);
    const input = view.container.querySelector('.isbn-input');

    fireEvent.input(input, { target: { value: 'calvin' } });
    expect(searchBooks).not.toHaveBeenCalled(); // debounce pending
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(searchBooks).toHaveBeenCalledTimes(1); // fired now, not at +300
    await vi.advanceTimersByTimeAsync(300);
    expect(searchBooks).toHaveBeenCalledTimes(1); // the debounce was cancelled
    await vi.advanceTimersByTimeAsync(0);
    expect(resultRowFor(view.container, 'The Test Book')).not.toBeNull();
  });

  it('a stale response never lands over the results of a newer search', async () => {
    // Two manually-controlled responses: the OLDER request resolves first.
    const pending = [];
    searchBooks.mockImplementation((q) => new Promise((resolve) => pending.push({ q, resolve })));
    const view = render(Locate);
    await vi.advanceTimersByTimeAsync(0);
    const input = view.container.querySelector('.isbn-input');

    fireEvent.input(input, { target: { value: 'kallax' } });
    await vi.advanceTimersByTimeAsync(300);
    fireEvent.input(input, { target: { value: 'calvin' } });
    await vi.advanceTimersByTimeAsync(300);
    expect(pending.map((p) => p.q)).toEqual(['kallax', 'calvin']);

    // The older response arrives first — the seq guard drops it: the search
    // is still inactive, so no row may appear. (resultRowFor returns
    // undefined, not null, when the table is absent — hence toBeFalsy.)
    pending[0].resolve({ success: true, data: [BOOK_B] });
    await vi.advanceTimersByTimeAsync(0);
    expect(resultRowFor(view.container, 'The Kallax Book')).toBeFalsy();
    expect(resultRowFor(view.container, 'The Test Book')).toBeFalsy();

    // Then the newer one — it must win.
    pending[1].resolve({ success: true, data: [BOOK] });
    await vi.advanceTimersByTimeAsync(0);
    expect(resultRowFor(view.container, 'The Test Book')).not.toBeFalsy();
    expect(resultRowFor(view.container, 'The Kallax Book')).toBeFalsy();
  });

  it('emptying the field or pressing (X) cancels a pending search', async () => {
    const view = render(Locate);
    await vi.advanceTimersByTimeAsync(0);
    const input = view.container.querySelector('.isbn-input');

    // (X): a pending debounce must not fire after the clear. The (X) only
    // renders once the input's re-render has flushed — yield first.
    fireEvent.input(input, { target: { value: 'cal' } });
    await vi.advanceTimersByTimeAsync(0);
    await view.container.querySelector('.search-clear-btn').click();
    await vi.advanceTimersByTimeAsync(300);
    expect(searchBooks).not.toHaveBeenCalled();
    expect(resultRowCount(view.container)).toBe(0);
    // The description now advertises the live behaviour, not the Enter key.
    expect(view.container.querySelector('.description').textContent).toContain('Results update as you type');

    // Select-all + delete: same cancellation.
    searchBooks.mockResolvedValue({ success: true, data: [BOOK] });
    fireEvent.input(input, { target: { value: 'test' } });
    fireEvent.input(input, { target: { value: '' } });
    await vi.advanceTimersByTimeAsync(300);
    expect(searchBooks).not.toHaveBeenCalled();
    expect(resultRowCount(view.container)).toBe(0);
  });

  it('a stale in-flight response never re-activates the results after a clear', async () => {
    const pending = [];
    searchBooks.mockImplementation((q) => new Promise((resolve) => pending.push({ q, resolve })));
    const view = render(Locate);
    await vi.advanceTimersByTimeAsync(0);
    const input = view.container.querySelector('.isbn-input');

    fireEvent.input(input, { target: { value: 'calvin' } });
    await vi.advanceTimersByTimeAsync(300); // the debounce fires the search
    expect(pending).toHaveLength(1);

    // Clear via (X) while the search is still in flight.
    await view.container.querySelector('.search-clear-btn').click();

    // The late response lands — it must be dropped, not re-rendered.
    pending[0].resolve({ success: true, data: [BOOK] });
    await vi.advanceTimersByTimeAsync(0);
    expect(resultRowCount(view.container)).toBe(0);
    expect(resultRowFor(view.container, 'The Test Book')).toBeFalsy();
  });
});
