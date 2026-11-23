import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, fireEvent, waitFor } from '@testing-library/svelte/svelte5';

// Mock the API module (keep real implementations for anything BookModal imports)
vi.mock('../lib/api.js', async (importOriginal) => {
  const actual = await importOriginal();
  return {
    ...actual,
    listBooks: vi.fn(),
    searchBooks: vi.fn(),
    locateContainer: vi.fn(),
    scanISBN: vi.fn(),
    searchOpenLibrary: vi.fn(),
  };
});

import { listBooks, searchBooks, locateContainer, scanISBN, searchOpenLibrary } from '../lib/api.js';

import Books from './Books.svelte';

// Books.svelte calls window.matchMedia at initialisation; jsdom doesn't implement it.
function mockMatchMedia(matches = false) {
  return {
    matches,
    media: '',
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
    addListener: vi.fn(),
    removeListener: vi.fn(),
    onchange: null,
    dispatchEvent: vi.fn(),
  };
}

function makeBooks(n, prefix = 'Book') {
  return Array.from({ length: n }, (_, i) => ({
    book_uuid: `book-${i + 1}`,
    isbn13: `978000000000${i}`,
    title: `${prefix} ${i + 1}`,
    authors: 'Test Author',
    spine_length: 20,
    spine_width: 13,
    spine_depth: 3,
    location: 'A-1',
    cover_url: null,
  }));
}

const FULL_SET = makeBooks(120);

function rowCounts(container) {
  return container.querySelectorAll('table tbody tr').length;
}

function topGroup(container) {
  return container.querySelector('.page-size-group');
}

function bottomGroup(container) {
  return container.querySelector('.list-pagination');
}

async function renderBooks() {
  const view = render(Books);
  // Wait for the initial onMount() → listBooks() load to render rows
  await waitFor(() => {
    expect(view.container.querySelectorAll('table tbody tr').length).toBeGreaterThan(0);
  });
  return view;
}

describe('Books — list view pagination', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    localStorage.clear();
    window.matchMedia = vi.fn(() => mockMatchMedia(false));

    listBooks.mockResolvedValue({ success: true, data: FULL_SET });
    searchBooks.mockResolvedValue({ success: true, data: [] });
    locateContainer.mockResolvedValue({ success: true });
  });

  describe('Top page-size group', () => {
    it('renders [Prev | 50 | 100 | 250 | All | Next] in the header for list view', async () => {
      const { container } = await renderBooks();

      const group = topGroup(container);
      expect(group).toBeInTheDocument();

      const labels = [...group.querySelectorAll('button')].map((b) => b.textContent.trim());
      expect(labels).toEqual(['← Prev', '50', '100', '250', 'All', 'Next →']);
    });

    it('defaults to a page size of 50 (highlighted) and shows 50 of 120 rows', async () => {
      const { container } = await renderBooks();

      expect(topGroup(container).querySelector('.toggle-btn.active')?.textContent).toBe('50');
      expect(rowCounts(container)).toBe(50);
    });

    it('restores a previously persisted page size from localStorage', async () => {
      localStorage.setItem('simplelibrary_pageSize', JSON.stringify(100));

      const { container } = await renderBooks();

      expect(topGroup(container).querySelector('.toggle-btn.active')?.textContent).toBe('100');
      expect(rowCounts(container)).toBe(100);
    });

    it('persists the chosen page size to localStorage', async () => {
      const { container, getByText } = await renderBooks();

      fireEvent.click(getByText('250'));

      await waitFor(() => {
        expect(JSON.parse(localStorage.getItem('simplelibrary_pageSize'))).toBe(250);
      });
      expect(rowCounts(container)).toBe(120); // 120 < 250 → single page
    });

    it('disables Prev on the first page', async () => {
      const { container } = await renderBooks();

      const prev = topGroup(container).querySelector('button');
      expect(prev).toBeDisabled();
    });
  });

  describe('Bottom pagination group', () => {
    it('is hidden when the result set fits on one page', async () => {
      const { container } = await renderBooks(); // 120 books @ 50 → 3 pages; switch to 250

      const size250 = [...container.querySelectorAll('button')].find((b) => b.textContent.trim() === '250');
      fireEvent.click(size250);

      await waitFor(() => expect(bottomGroup(container)).not.toBeInTheDocument());
    });

    it('shows [← Prev | Page X of Y | Next →] below the table when there are multiple pages', async () => {
      const { container } = await renderBooks(); // 120 @ 50 → 3 pages

      const group = bottomGroup(container);
      expect(group).toBeInTheDocument();
      expect(group.querySelector('.page-indicator').textContent).toBe('Page 1 of 3');
    });

    it('advances to page 2 with Next and shows the remainder of the set', async () => {
      const { container } = await renderBooks(); // 120 @ 50

      const next = [...topGroup(container).querySelectorAll('button')]
        .find((b) => b.textContent.trim() === 'Next →');
      fireEvent.click(next);

      await waitFor(() => {
        expect(rowCounts(container)).toBe(50);
        expect(bottomGroup(container).querySelector('.page-indicator').textContent).toBe('Page 2 of 3');
      });
    });

    it('shows the final partial page (20 rows) on the last page and disables Next', async () => {
      const { container } = await renderBooks(); // 120 @ 50 → 3 pages

      const clickNext = () =>
        fireEvent.click(
          [...topGroup(container).querySelectorAll('button')].find((b) => b.textContent.trim() === 'Next →')
        );

      clickNext();
      await waitFor(() => expect(rowCounts(container)).toBe(50));
      clickNext();

      await waitFor(() => expect(rowCounts(container)).toBe(20)); // 120 − 100

      const topNext = [...topGroup(container).querySelectorAll('button')]
        .find((b) => b.textContent.trim() === 'Next →');
      const bottomNext = [...bottomGroup(container).querySelectorAll('button')]
        .find((b) => b.textContent.trim() === 'Next →');
      expect(topNext).toBeDisabled();
      expect(bottomNext).toBeDisabled();
      expect(bottomGroup(container).querySelector('.page-indicator').textContent).toBe('Page 3 of 3');
    });

    it('returns to page 1 with the bottom Prev button', async () => {
      const { container } = await renderBooks(); // 120 @ 50 → 3 pages

      const clickNext = () =>
        fireEvent.click(
          [...topGroup(container).querySelectorAll('button')].find((b) => b.textContent.trim() === 'Next →')
        );
      clickNext();
      await waitFor(() => expect(rowCounts(container)).toBe(50));

      const bottomPrev = [...bottomGroup(container).querySelectorAll('button')]
        .find((b) => b.textContent.trim() === '← Prev');
      fireEvent.click(bottomPrev);

      await waitFor(() => {
        expect(bottomGroup(container).querySelector('.page-indicator').textContent).toBe('Page 1 of 3');
        expect(topGroup(container).querySelector('button')).toBeDisabled(); // top Prev disabled on page 1
      });
    });
  });

  describe('Changing page size', () => {
    it('resets to page 1 when the page size changes', async () => {
      const { container } = await renderBooks(); // 120 @ 50 → 3 pages

      const topNext = () =>
        [...topGroup(container).querySelectorAll('button')].find((b) => b.textContent.trim() === 'Next →');
      fireEvent.click(topNext());
      await waitFor(() => expect(bottomGroup(container).querySelector('.page-indicator').textContent).toBe('Page 2 of 3'));

      // Switch to 250 while on page 2 → back to page 1, single page
      fireEvent.click([...container.querySelectorAll('button')].find((b) => b.textContent.trim() === '250'));

      await waitFor(() => {
        expect(rowCounts(container)).toBe(120);
        expect(bottomGroup(container)).not.toBeInTheDocument();
      });
    });
  });

  describe('"All" mode', () => {
    it('shows every book, the count label, disables top Prev/Next, and hides the bottom group', async () => {
      const { container } = await renderBooks();

      fireEvent.click([...container.querySelectorAll('button')].find((b) => b.textContent.trim() === 'All'));

      await waitFor(() => {
        expect(rowCounts(container)).toBe(120);
      });

      expect(container.querySelector('.all-count').textContent).toBe('Showing all 120 books');
      expect(bottomGroup(container)).not.toBeInTheDocument();

      const [prev, , , , , next] = topGroup(container).querySelectorAll('button');
      expect(prev).toBeDisabled();
      expect(next).toBeDisabled();
    });

    it('persists "all" to localStorage', async () => {
      const { container } = await renderBooks();

      fireEvent.click([...container.querySelectorAll('button')].find((b) => b.textContent.trim() === 'All'));

      await waitFor(() => {
        expect(JSON.parse(localStorage.getItem('simplelibrary_pageSize'))).toBe('all');
      });
      void container;
    });
  });

  describe('Other views and search', () => {
    it('hides the page-size group in icon view (icon view stays un-paginated)', async () => {
      const { container } = await renderBooks();

      fireEvent.click([...container.querySelectorAll('button')].find((b) => b.title === 'Icon View'));

      await waitFor(() => {
        expect(container.querySelector('.icon-view')).toBeInTheDocument();
        expect(topGroup(container)).not.toBeInTheDocument();
      });
      expect(rowCounts(container)).toBe(0); // no table in icon view
    });

    it('paginates search results and resets to page 1 on a new search', async () => {
      const results = makeBooks(60, 'Found');
      searchBooks.mockResolvedValue({ success: true, data: results });

      const { container } = await renderBooks(); // 120 @ 50 → 3 pages

      const input = container.querySelector('.search-bar input');
      fireEvent.input(input, { target: { value: 'query' } });
      fireEvent.keyDown(input, { key: 'Enter' });

      // 60 results @ 50 → 2 pages, starting at page 1 (wait for the new total)
      await waitFor(() => {
        expect(searchBooks).toHaveBeenCalledWith('query', { limit: 1000 });
        expect(bottomGroup(container).querySelector('.page-indicator').textContent).toBe('Page 1 of 2');
      });
      expect(rowCounts(container)).toBe(50);
    });

    it('clamps the effective page when the result set shrinks below the current page', async () => {
      // 120 @ 50 → 3 pages; go to page 3
      const { container } = await renderBooks();
      const topNext = () =>
        [...topGroup(container).querySelectorAll('button')].find((b) => b.textContent.trim() === 'Next →');
      fireEvent.click(topNext());
      await waitFor(() => expect(rowCounts(container)).toBe(50));
      fireEvent.click(topNext());
      await waitFor(() => expect(rowCounts(container)).toBe(20)); // page 3

      // Simulate books being deleted elsewhere: refresh (empty search) returns only 10 books
      listBooks.mockResolvedValue({ success: true, data: makeBooks(10, 'Left') });
      const input = container.querySelector('.search-bar input');
      fireEvent.input(input, { target: { value: '' } });
      fireEvent.keyDown(input, { key: 'Enter' });

      // currentPage is still 3, but totalPages is now 1 → clamped to page 1, no empty slice
      await waitFor(() => {
        expect(rowCounts(container)).toBe(10);
      });
    });

    it('[Cancel] appears only while a search is active, and restores the full list', async () => {
      listBooks.mockResolvedValue({ success: true, data: makeBooks(3, 'All') });
      const { container } = await renderBooks();

      // No query → no Cancel button in the search row.
      expect(container.querySelector('.search-bar button')).toBeNull();

      const input = container.querySelector('.search-bar input');
      fireEvent.input(input, { target: { value: 'lean' } });
      await waitFor(() =>
        expect(
          [...container.querySelectorAll('.search-bar button')].some((b) => b.textContent.trim() === 'Cancel')
        ).toBe(true)
      );

      // Click Cancel → the field clears, the full list is re-fetched, and
      // the button disappears again (no active search).
      const cancel = [...container.querySelectorAll('.search-bar button')].find((b) =>
        b.textContent.trim() === 'Cancel'
      );
      listBooks.mockClear();
      fireEvent.click(cancel);
      await waitFor(() => expect(listBooks).toHaveBeenCalled());
      await waitFor(() => {
        expect(input.value).toBe('');
        expect(container.querySelector('.search-bar button')).toBeNull();
      });
    });

    it('Esc in the search field cancels the search the same way', async () => {
      const { container } = await renderBooks();
      const input = container.querySelector('.search-bar input');
      fireEvent.input(input, { target: { value: 'x' } });
      listBooks.mockClear();
      fireEvent.keyDown(input, { key: 'Escape' });
      await waitFor(() => expect(listBooks).toHaveBeenCalled());
      await waitFor(() => expect(input.value).toBe(''));
    });

    it('advises that results update as you type', async () => {
      const { container } = await renderBooks();
      expect(container.querySelector('.form-help--books')?.textContent).toBe('Results update as you type.');
    });
  });

  describe('App-wide barcode scan routing', () => {
    it('does NOT open the Add Book modal on a scan (App.svelte\'s scan prompt owns routing)', async () => {
      listBooks.mockResolvedValue({ success: true, data: makeBooks(3, 'Seed') });
      const { container } = render(Books);
      await waitFor(() => expect(rowCounts(container)).toBe(3));

      window.dispatchEvent(new CustomEvent('barcode-scanned', { detail: '9780307887917' }));

      // Give any (regressed) page-level handler a chance to fire, then assert
      // the page stayed inert — the app-level prompt is the routing surface.
      await new Promise((r) => setTimeout(r, 50));
      expect(container.querySelector('#modal-isbn-input')).toBeNull();
      expect(container.querySelector('.modal-overlay')).toBeNull();
    });
  });
});

// --- Live search-as-you-type ----------------------------------------------
// Fake timers make the debounce + request races deterministic (the Locate
// live-search scheme). Final state is asserted after explicit time
// advancement — never a waitFor (its poll timer would be faked too).
describe('Books — live search-as-you-type', () => {
  const FOUND = makeBooks(3, 'Found');

  beforeEach(() => {
    vi.clearAllMocks();
    localStorage.clear();
    window.matchMedia = vi.fn(() => mockMatchMedia(false));
    vi.useFakeTimers();
    listBooks.mockResolvedValue({ success: true, data: FULL_SET });
    searchBooks.mockResolvedValue({ success: true, data: [] });
    locateContainer.mockResolvedValue({ success: true });
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  function field(view) {
    return view.container.querySelector('.search-bar input');
  }

  it('fires the server search after the debounce, with no Enter', async () => {
    searchBooks.mockResolvedValue({ success: true, data: FOUND });
    const view = render(Books);
    await vi.advanceTimersByTimeAsync(0); // the initial listBooks load settles
    fireEvent.input(field(view), { target: { value: 'found' } });

    // Not yet: the debounce is still pending.
    await vi.advanceTimersByTimeAsync(200);
    expect(searchBooks).not.toHaveBeenCalled();
    // Past the 300 ms mark: exactly one request, the 1000-cap retained.
    await vi.advanceTimersByTimeAsync(100);
    expect(searchBooks).toHaveBeenCalledTimes(1);
    expect(searchBooks).toHaveBeenCalledWith('found', { limit: 1000 });
    await vi.advanceTimersByTimeAsync(0);
    expect(rowCounts(view.container)).toBe(3);
  });

  it('re-arms the debounce on every keystroke (one coalesced request)', async () => {
    searchBooks.mockResolvedValue({ success: true, data: FOUND });
    const view = render(Books);
    await vi.advanceTimersByTimeAsync(0);
    const input = field(view);

    fireEvent.input(input, { target: { value: 'b' } });
    await vi.advanceTimersByTimeAsync(200);
    fireEvent.input(input, { target: { value: 'book' } }); // re-arms the clock
    await vi.advanceTimersByTimeAsync(299);
    expect(searchBooks).not.toHaveBeenCalled(); // still within the new window
    await vi.advanceTimersByTimeAsync(1);
    expect(searchBooks).toHaveBeenCalledTimes(1);
    expect(searchBooks).toHaveBeenLastCalledWith('book', { limit: 1000 });
  });

  it('Enter fires immediately and never double-fires the pending debounce', async () => {
    searchBooks.mockResolvedValue({ success: true, data: FOUND });
    const view = render(Books);
    await vi.advanceTimersByTimeAsync(0);
    const input = field(view);

    fireEvent.input(input, { target: { value: 'book' } });
    expect(searchBooks).not.toHaveBeenCalled(); // debounce pending
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(searchBooks).toHaveBeenCalledTimes(1); // fired now, not at +300
    await vi.advanceTimersByTimeAsync(300);
    expect(searchBooks).toHaveBeenCalledTimes(1); // the debounce was cancelled
    await vi.advanceTimersByTimeAsync(0);
    expect(rowCounts(view.container)).toBe(3);
  });

  it('a stale response never lands over the results of a newer search', async () => {
    const pending = [];
    searchBooks.mockImplementation((q) => new Promise((resolve) => pending.push({ q, resolve })));
    const view = render(Books);
    await vi.advanceTimersByTimeAsync(0);
    const input = field(view);

    fireEvent.input(input, { target: { value: 's' } });
    await vi.advanceTimersByTimeAsync(300);
    fireEvent.input(input, { target: { value: 'n' } });
    await vi.advanceTimersByTimeAsync(300);
    expect(pending.map((p) => p.q)).toEqual(['s', 'n']);

    // The older response arrives first — the seq guard drops it.
    pending[0].resolve({ success: true, data: makeBooks(2, 'Stale') });
    await vi.advanceTimersByTimeAsync(0);
    expect(view.container.textContent).not.toContain('Stale 1');

    // Then the newer one — it must win.
    pending[1].resolve({ success: true, data: makeBooks(2, 'Newer') });
    await vi.advanceTimersByTimeAsync(0);
    expect(view.container.textContent).toContain('Newer 1');
    expect(view.container.textContent).not.toContain('Stale 1');
  });

  it('a cancel invalidates an in-flight search so its late response cannot overwrite the restored list', async () => {
    const pending = [];
    searchBooks.mockImplementation((q) => new Promise((resolve) => pending.push({ q, resolve })));
    const view = render(Books);
    await vi.advanceTimersByTimeAsync(0);
    const input = field(view);

    fireEvent.input(input, { target: { value: 'calvin' } });
    await vi.advanceTimersByTimeAsync(300); // the debounce fires the search
    expect(pending).toHaveLength(1);

    // [Cancel] while the search is in flight; the full list is restored.
    await view.container.querySelector('.search-bar button').click();
    await vi.advanceTimersByTimeAsync(0);
    expect(listBooks).toHaveBeenCalled();

    // The stale response lands late — it must be dropped, not rendered.
    pending[0].resolve({ success: true, data: makeBooks(2, 'Stale') });
    await vi.advanceTimersByTimeAsync(0);
    expect(view.container.textContent).not.toContain('Stale 1');
    expect(view.container.textContent).toContain('Book 1'); // the full list
    expect(input.value).toBe('');
  });

  it('emptying the field cancels a pending debounce without a server call', async () => {
    searchBooks.mockResolvedValue({ success: true, data: FOUND });
    const view = render(Books);
    await vi.advanceTimersByTimeAsync(0);
    const input = field(view);

    fireEvent.input(input, { target: { value: 'test' } });
    fireEvent.input(input, { target: { value: '' } }); // select-all + delete
    await vi.advanceTimersByTimeAsync(300);
    expect(searchBooks).not.toHaveBeenCalled();
    // No search was ever sent, so the full list is untouched.
    expect(rowCounts(view.container)).toBe(50);
  });
});
