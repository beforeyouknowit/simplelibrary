import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, fireEvent, waitFor } from '@testing-library/svelte/svelte5';

vi.mock('../lib/api.js', () => ({
  suggestLocation: vi.fn(),
  updateBook: vi.fn(),
  startHeldHighlights: vi.fn(),
  releaseHeldHighlights: vi.fn(),
}));

import { suggestLocation, updateBook, startHeldHighlights, releaseHeldHighlights } from '../lib/api.js';
import LocationSuggestionModal from './LocationSuggestionModal.svelte';

// The shared "Store This Book" placement flow (Inbox's Location column for
// books with no location): editable location field, the shared
// FitSuggestionPanel (3 chips + "+N more" + held LED lights), the fit-check
// override toggle, and the 409 fit-block re-arm.
describe('LocationSuggestionModal ("Store This Book" flow)', () => {
  const mockBook = {
    book_uuid: 'book-1',
    title: 'The Big Book',
    location: 'C-3',
    last_location: 'c-3-uuid',
    fit_override: false,
    spine_length: 200,
    spine_width: 30,
    spine_depth: 20,
  };

  const onSaved = vi.fn();

  beforeEach(() => {
    vi.clearAllMocks();
    suggestLocation.mockResolvedValue({ success: true, data: { suggestions: [] } });
    updateBook.mockResolvedValue({ success: true, status: 200, data: { ...mockBook } });
    startHeldHighlights.mockResolvedValue({ success: true, data: { lit: [] } });
    releaseHeldHighlights.mockResolvedValue({ success: true, data: { released: [] } });
  });

  function renderModal(overrides = {}) {
    return render(LocationSuggestionModal, {
      book: overrides.book || { ...mockBook },
      open: true,
      onSaved,
    });
  }

  // The open $effect seeds the location field and fires the suggestion fetch;
  // while the fetch is in flight the input is replaced by a "checking space"
  // paragraph. Wait for the fetch to have started AND the component to have
  // settled (input back in the DOM, nothing busy), then hand back the fresh
  // input node.
  async function settledInput(container) {
    await waitFor(() => expect(suggestLocation).toHaveBeenCalled());
    await new Promise((r) => setTimeout(r, 0)); // drain the microtask flush
    const input = container.querySelector('#lsm-location');
    expect(input).not.toBeNull();
    return input;
  }

  it('renders the current location, the override toggle, and Store On Shelf', async () => {
    const { container } = renderModal();
    const input = await settledInput(container);
    expect(input.value).toBe('C-3');
    expect(container.querySelector('.lsm-override input[type="checkbox"]')).not.toBeNull();
    const storeBtn = [...container.querySelectorAll('.lsm-btn.primary')].find((b) =>
      b.textContent.includes('Store On Shelf'),
    );
    expect(storeBtn).not.toBeNull();
  });

  it('loads the ranked fit suggestions and shows the first THREE as chips', async () => {
    suggestLocation.mockResolvedValue({
      success: true,
      data: {
        suggestions: [
          { container_uuid: 'c1', display_label: 'A-1', fits: true, tight: false, led_mapped: true },
          { container_uuid: 'c2', display_label: 'B-2', fits: true, tight: true, led_mapped: false },
          { container_uuid: 'c3', display_label: 'C-3', fits: true, tight: false, led_mapped: false },
          { container_uuid: 'c4', display_label: 'D-4', fits: false },
        ],
      },
    });
    const { container } = renderModal();
    await waitFor(() =>
      expect(suggestLocation).toHaveBeenCalledWith(200, 30, 20, {
        bookUUID: 'book-1',
        lastLocation: 'c-3-uuid',
      }),
    );
    await waitFor(() => {
      const chips = [...container.querySelectorAll('.fsp-chip:not(.fsp-more)')];
      expect(chips).toHaveLength(3);
      expect(chips[0].textContent).toContain('A-1');
      expect(chips[1].textContent).toContain('B-2');
      expect(chips[1].textContent).toContain('tight');
      expect(chips[2].textContent).toContain('C-3');
    });
    // Only the three revealed candidates light (not the unshown ones).
    await waitFor(() => expect(startHeldHighlights).toHaveBeenCalled());
    const [uuids] = startHeldHighlights.mock.calls[0];
    expect(uuids).toEqual(['c1', 'c2', 'c3']);
  });

  it('expands to ALL candidates with "+N more" and re-fires the lights for all', async () => {
    suggestLocation.mockResolvedValue({
      success: true,
      data: {
        suggestions: Array.from({ length: 5 }, (_, i) => ({
          container_uuid: `c${i + 1}`,
          display_label: `A-${i + 1}`,
          fits: true,
          tight: false,
          led_mapped: i === 0,
        })),
      },
    });
    const { container } = renderModal();
    await settledInput(container);
    await waitFor(() => {
      const chips = [...container.querySelectorAll('.fsp-chip:not(.fsp-more)')];
      expect(chips).toHaveLength(3);
      const more = container.querySelector('.fsp-more');
      expect(more).not.toBeNull();
      expect(more.textContent).toContain('+2 more');
    });
    await fireEvent.click(container.querySelector('.fsp-more'));
    await waitFor(() => {
      const chips = [...container.querySelectorAll('.fsp-chip:not(.fsp-more)')];
      expect(chips).toHaveLength(5);
    });
    // Re-fired with the full revealed set (the "suggestion" kind — ticket 74).
    await waitFor(() =>
      expect(startHeldHighlights).toHaveBeenCalledWith(['c1', 'c2', 'c3', 'c4', 'c5'], 'suggestion'),
    );
  });

  it('shows a pulsing LED dot on chips that are actually lit', async () => {
    startHeldHighlights.mockResolvedValue({
      success: true,
      data: { lit: ['c1'] }, // only the first has a live strip
    });
    suggestLocation.mockResolvedValue({
      success: true,
      data: {
        suggestions: [
          { container_uuid: 'c1', display_label: 'A-1', fits: true, tight: false, led_mapped: true },
          { container_uuid: 'c2', display_label: 'B-2', fits: true, tight: false, led_mapped: true },
        ],
      },
    });
    const { container } = renderModal();
    await settledInput(container);
    await waitFor(() => {
      const live = container.querySelector('.fsp-led-dot:not(.dim)');
      expect(live).not.toBeNull(); // the server-confirmed lit one
    });
    // The mapped-but-unlit chip shows the dimmed variant.
    const dims = container.querySelectorAll('.fsp-led-dot.dim');
    expect(dims.length).toBe(1);
  });

  it('accepts the legacy bare-array response shape from the 200 path (pre-wrapper builds)', async () => {
    // Earlier backends returned `data` as the raw suggestions array (no
    // `.suggestions` wrapper) — the integration bug behind "no suggestions
    // ever showed". The modal must render chips against that shape too.
    suggestLocation.mockResolvedValue({
      success: true,
      data: [
        { container_uuid: 'c1', display_label: 'C-1', fits: true, tight: false },
        { container_uuid: 'c2', display_label: 'C-2', fits: true, tight: false },
      ],
    });
    const { container } = renderModal();
    await waitFor(() => {
      const chips = [...container.querySelectorAll('.fsp-chip:not(.fsp-more)')];
      expect(chips).toHaveLength(2);
      expect(chips[0].textContent).toContain('C-1');
      expect(chips[1].textContent).toContain('C-2');
    });
  });

  it('applies a suggestion to the location field when its chip is clicked', async () => {
    suggestLocation.mockResolvedValue({
      success: true,
      data: { suggestions: [{ container_uuid: 'c1', display_label: 'A-1', fits: true, tight: false }] },
    });
    const { container } = renderModal();
    await waitFor(() => {
      const chip = container.querySelector('.fsp-chip:not(.fsp-more)');
      expect(chip).not.toBeNull();
      expect(chip.textContent).toContain('A-1');
    });
    await fireEvent.click(container.querySelector('.fsp-chip:not(.fsp-more)'));
    await waitFor(() => expect(container.querySelector('#lsm-location').value).toBe('A-1'));
  });

  it('fetches suggestions for a dimension-less book too (the engine fits it everywhere)', async () => {
    suggestLocation.mockResolvedValue({ success: true, data: { suggestions: [] } });
    const { container } = renderModal({
      book: { ...mockBook, location: '', last_location: '', spine_length: 0, spine_width: 0, spine_depth: 0 },
    });
    await waitFor(() =>
      expect(suggestLocation).toHaveBeenCalledWith(0, 0, 0, {
        bookUUID: 'book-1',
        lastLocation: '',
      }),
    );
    await new Promise((r) => setTimeout(r, 0));
    const msg = container.querySelector('.fsp-empty');
    expect(msg).not.toBeNull();
    // The dimension-less empty state means "no containers at all" — not
    // "complete your dimensions" (a fetch now happens, and the backend lists
    // every container for such a book).
    expect(msg.textContent).toContain('No containers available to store this book');
    expect(container.querySelector('.fsp-chip')).toBeNull();
  });

  it('lists ALL containers (no 6-item cap) for a dimension-less book, behind the expand', async () => {
    suggestLocation.mockResolvedValue({
      success: true,
      data: {
        suggestions: Array.from({ length: 10 }, (_, i) => ({
          container_uuid: `c${i + 1}`,
          display_label: `A-${i + 1}`,
          fits: true,
          tight: false,
        })),
      },
    });
    const { container } = renderModal({
      book: { ...mockBook, location: '', last_location: '', spine_length: 0, spine_width: 0, spine_depth: 0 },
    });
    await settledInput(container);
    await waitFor(() => {
      const more = container.querySelector('.fsp-more');
      expect(container.querySelectorAll('.fsp-chip:not(.fsp-more)')).toHaveLength(3);
      expect(more).not.toBeNull();
      expect(more.textContent).toContain('+7 more');
    });
    await fireEvent.click(container.querySelector('.fsp-more'));
    await waitFor(() =>
      expect(container.querySelectorAll('.fsp-chip:not(.fsp-more)')).toHaveLength(10),
    );
    await waitFor(() => expect(startHeldHighlights).toHaveBeenLastCalledWith(
      ['c1', 'c2', 'c3', 'c4', 'c5', 'c6', 'c7', 'c8', 'c9', 'c10'],
      'suggestion',
    ));
  });

  it('shows the true "no free space" message when dimensions exist but nothing fits', async () => {
    suggestLocation.mockResolvedValue({ success: true, data: { suggestions: [] } });
    const { container } = renderModal();
    await waitFor(() => expect(suggestLocation).toHaveBeenCalled());
    await new Promise((r) => setTimeout(r, 0));
    const msg = container.querySelector('.fsp-empty');
    expect(msg).not.toBeNull();
    expect(msg.textContent).toContain('No free container space found');
    expect(container.querySelector('.fsp-chip')).toBeNull();
    expect(startHeldHighlights).not.toHaveBeenCalled(); // nothing to light
  });

  it('stores the book at the typed location (no override) and closes', async () => {
    const { container } = renderModal();
    const input = await settledInput(container);
    await fireEvent.input(input, { target: { value: 'D-1' } });
    await fireEvent.click(container.querySelector('.lsm-btn.primary'));
    await waitFor(() => expect(updateBook).toHaveBeenCalledTimes(1));
    const [payload, forceOverride] = updateBook.mock.calls[0];
    expect(payload.book_uuid).toBe('book-1');
    expect(payload.location).toBe('D-1');
    expect(forceOverride).toBe(false);
    await waitFor(() => expect(onSaved).toHaveBeenCalled());
    await waitFor(() => expect(container.querySelector('.lsm-overlay')).toBeNull());
  });

  it('rejects an invalid location label without calling the API', async () => {
    const { container } = renderModal();
    const input = await settledInput(container);
    await fireEvent.input(input, { target: { value: 'not a location' } });
    await fireEvent.click(container.querySelector('.lsm-btn.primary'));
    await waitFor(() => expect(container.querySelector('.lsm-error')).not.toBeNull());
    expect(container.querySelector('.lsm-error').textContent).toContain('invalid location');
    expect(updateBook).not.toHaveBeenCalled();
    expect(container.querySelector('.lsm-overlay')).not.toBeNull(); // stays open
  });

  it('re-arms with the server reasons + suggestions on a 409 fit-block', async () => {
    updateBook.mockResolvedValue({
      success: false,
      status: 409,
      error: 'Fit check failed',
      data: {
        reasons: ['Too tall for C-3 (needs 200 mm, has 180 mm)'],
        suggestions: [{ container_uuid: 'c9', display_label: 'B-4', fits: true, tight: false, led_mapped: false }],
      },
    });
    const { container } = renderModal();
    // The seeded location (C-3) is a valid label, so Store fires straight away.
    await waitFor(() => expect(container.querySelector('.lsm-btn.primary')).not.toBeNull());
    await new Promise((r) => setTimeout(r, 0)); // let the suggestion fetch settle
    await fireEvent.click(container.querySelector('.lsm-btn.primary'));
    // The shared panel renders the warning title + the server's reasons.
    await waitFor(() => {
      expect(container.querySelector('.fsp-title')?.textContent).toContain('doesn\'t look like this book will fit');
      expect(container.querySelector('.fsp')?.textContent).toContain('Too tall for C-3');
    });
    await waitFor(() => expect(container.querySelector('.fsp-chip:not(.fsp-more)')?.textContent).toContain('B-4'));
    // The 409 re-arm lights the new candidate set (suggestion kind — ticket 74).
    await waitFor(() => expect(startHeldHighlights).toHaveBeenLastCalledWith(['c9'], 'suggestion'));
    expect(container.querySelector('.lsm-overlay')).not.toBeNull(); // still open
    expect(onSaved).not.toHaveBeenCalled();
  });

  it('persists the held lights when the user cancels (close-then-navigate is the route to the Shelves canvas)', async () => {
    const { container } = renderModal();
    await waitFor(() => expect(suggestLocation).toHaveBeenCalled());
    await new Promise((r) => setTimeout(r, 0)); // settle: busy=false, input back
    expect(container.querySelector('#lsm-location')).not.toBeNull();
    await fireEvent.click(container.querySelector('.lsm-btn.cancel'));
    await waitFor(() => expect(container.querySelector('.lsm-overlay')).toBeNull());
    expect(updateBook).not.toHaveBeenCalled();
    await new Promise((r) => setTimeout(r, 50));
    // Deliberately NOT released: the overlay blocks the sidebar while the
    // modal is open, so cancelling is the user's route to the Shelves page —
    // the light persists (server backstop bounds it) and the canvas re-seeds
    // the glow from the registry on mount.
    expect(releaseHeldHighlights).not.toHaveBeenCalled();
  });

  it('puts the title first and the close button after it in the header', () => {
    const { container } = renderModal();
    const h3 = container.querySelector('.lsm-header h3');
    expect(h3).not.toBeNull();
    expect(h3.textContent).toContain('Store This Book');
    // The ✕ is the only (and last) element child of the title — it sits at
    // the right, the title text at the left.
    const [closeBtn] = h3.children;
    expect(closeBtn).not.toBeNull();
    expect(h3.children).toHaveLength(1);
    expect(closeBtn.querySelector('[data-icon="close"]')).not.toBeNull();
    expect(closeBtn.className).toContain('lsm-close');
  });

  it('formats the location field as you type (shared Edit Book behaviour)', async () => {
    const { container } = renderModal();
    const input = await settledInput(container);
    await fireEvent.input(input, { target: { value: 'c1' } });
    await waitFor(() => expect(input.value).toBe('C-1'));
  });

  it('offers the book\'s previous location as a one-click chip under the field', async () => {
    const { container } = renderModal({
      book: { ...mockBook, location: 'C-2' },
    });
    const input = await settledInput(container);

    // The chip shows the previous (formatted) label
    const chip = container.querySelector('.lsm-former .lsm-former-chip');
    expect(chip).not.toBeNull();
    expect(container.querySelector('.lsm-former').textContent).toContain('Formerly in C-2');

    // Editing away, then clicking the chip restores it
    await fireEvent.input(input, { target: { value: 'd9' } });
    await waitFor(() => expect(input.value).toBe('D-9'));
    await fireEvent.click(chip);
    await waitFor(() => expect(input.value).toBe('C-2'));
  });

  it('hides the former-location chip when the book has no previous location', async () => {
    const { container } = renderModal({
      book: { ...mockBook, location: '', last_location: '' },
    });
    await settledInput(container);
    expect(container.querySelector('.lsm-former')).toBeNull();
  });
});
