import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, fireEvent, waitFor } from '@testing-library/svelte/svelte5';

vi.mock('../lib/api.js', () => ({
  startHeldHighlights: vi.fn(),
  releaseHeldHighlights: vi.fn(),
}));

import { startHeldHighlights, releaseHeldHighlights } from '../lib/api.js';
import FitSuggestionPanel from './FitSuggestionPanel.svelte';

// The shared fit-suggestion face: ranked chips (first 3 + "+N more" expand),
// the LED lit-dots, and the held "highlight available" light lifecycle
// (fire on reveal, replace on expand, release only on a terminal resolution;
// cancel / close / navigation persist the light — the server backstop bounds
// an abandoned one, and the canvases re-seed the glow from the registry).
describe('FitSuggestionPanel', () => {
  const sugs = Array.from({ length: 5 }, (_, i) => ({
    container_uuid: `c${i + 1}`,
    display_label: `A-${i + 1}`,
    fits: true,
    tight: i === 0,
    led_mapped: i < 2,
  }));

  beforeEach(() => {
    vi.clearAllMocks();
    startHeldHighlights.mockResolvedValue({ success: true, data: { lit: [] } });
    releaseHeldHighlights.mockResolvedValue({ success: true, data: { released: [] } });
  });

  function renderPanel(overrides = {}) {
    return render(FitSuggestionPanel, {
      reasons: [],
      suggestions: [],
      activeLabel: '',
      busy: false,
      chipsVisible: true,
      resolved: false,
      title: '',
      emptyText: '',
      onApplySuggestion: null,
      ...overrides,
    });
  }

  it('shows the first three chips plus a "+N more" button', () => {
    const { container } = renderPanel({ suggestions: sugs });
    expect(container.querySelectorAll('.fsp-chip:not(.fsp-more)')).toHaveLength(3);
    const more = container.querySelector('.fsp-more');
    expect(more).not.toBeNull();
    expect(more.textContent).toContain('+2 more');
  });

  it('expands to all candidates on "+N more" and collapses on "show less"', async () => {
    const { container } = renderPanel({ suggestions: sugs });
    await fireEvent.click(container.querySelector('.fsp-more'));
    await waitFor(() =>
      expect(container.querySelectorAll('.fsp-chip:not(.fsp-more)')).toHaveLength(5),
    );
    const less = [...container.querySelectorAll('.fsp-more')].find((b) =>
      b.textContent.includes('Show less'),
    );
    expect(less).not.toBeNull();
    await fireEvent.click(less);
    await waitFor(() =>
      expect(container.querySelectorAll('.fsp-chip:not(.fsp-more)')).toHaveLength(3),
    );
  });

  it('fires the held highlights for the revealed chips when visible', async () => {
    renderPanel({ suggestions: sugs });
    await waitFor(() =>
      // The "suggestion" kind (ticket 74) selects the suggestion pulse colour.
      expect(startHeldHighlights).toHaveBeenCalledWith(['c1', 'c2', 'c3'], 'suggestion'),
    );
  });

  it('re-fires with ALL candidates when the list is expanded', async () => {
    const { container } = renderPanel({ suggestions: sugs });
    await waitFor(() => expect(startHeldHighlights).toHaveBeenCalledWith(['c1', 'c2', 'c3'], 'suggestion'));
    await fireEvent.click(container.querySelector('.fsp-more'));
    await waitFor(() =>
      expect(startHeldHighlights).toHaveBeenLastCalledWith(['c1', 'c2', 'c3', 'c4', 'c5'], 'suggestion'),
    );
  });

  it('shows a pulsing LED dot for lit chips and a dim one for mapped-only chips', async () => {
    startHeldHighlights.mockResolvedValue({ success: true, data: { lit: ['c1'] } });
    const { container } = renderPanel({ suggestions: sugs });
    await waitFor(() => {
      expect(container.querySelector('.fsp-led-dot:not(.dim)')).not.toBeNull();
    });
    expect(container.querySelectorAll('.fsp-led-dot.dim')).toHaveLength(1); // c2 mapped, unlit
  });

  it('persists the held highlights across a navigation unmount (flow still open)', async () => {
    const { container, unmount } = renderPanel({ suggestions: sugs });
    await waitFor(() => expect(startHeldHighlights).toHaveBeenCalled());
    expect(releaseHeldHighlights).not.toHaveBeenCalled();
    unmount(); // the host view swapped (Inbox → Shelves) with the flow open
    await new Promise((r) => setTimeout(r, 50));
    expect(releaseHeldHighlights).not.toHaveBeenCalled(); // the light persists
    // The wrapper div outlives the component — the panel's own root must go.
    expect(container.querySelector('.fsp')).toBeNull();
  });

  it('releases the held highlights when unmounted after the flow resolved', async () => {
    const { unmount } = renderPanel({ suggestions: sugs, resolved: true });
    unmount();
    await waitFor(() => expect(releaseHeldHighlights).toHaveBeenCalled());
  });

  it('stays quiet while the chips are hidden (the Edit Book flow)', () => {
    const { container } = renderPanel({ suggestions: sugs, chipsVisible: false });
    expect(container.querySelector('.fsp-chip')).toBeNull();
    expect(startHeldHighlights).not.toHaveBeenCalled();
  });

  it('renders the reasons list and the tight flags', () => {
    const { container } = renderPanel({
      suggestions: sugs,
      reasons: ['needs 210 mm width, has 96 mm', 'too tall for the shelf'],
    });
    expect(container.querySelectorAll('.fsp-reasons li')).toHaveLength(2);
    expect(container.textContent).toContain('needs 210 mm width, has 96 mm');
    expect(container.querySelectorAll('.fsp-tight')).toHaveLength(1); // only A-1 is tight
  });

  it('marks the chip matching the active label (case-insensitive)', () => {
    const { container } = renderPanel({ suggestions: sugs, activeLabel: 'a-2' });
    const active = container.querySelector('.fsp-chip.active');
    expect(active).not.toBeNull();
    expect(active.textContent).toContain('A-2');
  });

  it('shows the empty text when there are no candidates, and stays quiet', () => {
    const { container } = renderPanel({ suggestions: [], emptyText: 'No free space.' });
    expect(container.querySelector('.fsp-empty')?.textContent).toBe('No free space.');
    expect(startHeldHighlights).not.toHaveBeenCalled();
  });
});
