import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, fireEvent, waitFor } from '@testing-library/svelte/svelte5';

vi.mock('../lib/api.js', async (importOriginal) => {
  const actual = await importOriginal();
  return { ...actual, getStats: vi.fn() };
});

// Leaf components with their own test files (or keyboard/WS behaviour that
// doesn't belong in a view test) — stub them so only the view logic runs.
vi.mock('../components/BarcodeScanner.svelte', () => ({ default: vi.fn(() => null) }));
vi.mock('../components/BookModal.svelte', () => ({ default: vi.fn(() => null) }));

import { getStats } from '../lib/api.js';
import { stats as libraryStats } from '../lib/stores.js';
import Dashboard from './Dashboard.svelte';

const STATS = {
  success: true,
  data: {
    total_shelves: 3,
    total_books: 25,
    checked_in: 20,
    checked_out: 3,
    missing: 2,
    inbox_count: 4,
    total_containers: 12,
  },
};

function statValue(container, label) {
  return [...container.querySelectorAll('.stat-card')]
    .find((c) => c.querySelector('.stat-label')?.textContent === label)
    ?.querySelector('.stat-value')?.textContent;
}

describe('Dashboard', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    // The stats store is module-level; reset it to a known shape each test.
    libraryStats.set({
      total_books: 0, checked_out: 0, checked_in: 0,
      missing: 0, inbox_count: 0, total_shelves: 0, total_containers: 0,
    });
    getStats.mockResolvedValue(STATS);
  });

  it('fetches stats on mount and renders them in the stat cards', async () => {
    const { container } = render(Dashboard);
    await waitFor(() => expect(getStats).toHaveBeenCalled());
    await waitFor(() => expect(statValue(container, 'Total Books')).toBe('25'));
    expect(statValue(container, 'Shelves')).toBe('3');
    expect(statValue(container, 'Checked Out')).toBe('3');
    expect(statValue(container, 'Missing')).toBe('2');
    expect(statValue(container, 'In Inbox')).toBe('4');
  });

  it('navigates to the inbox when the inbox stat card is clicked', async () => {
    const navigate = vi.fn();
    const { container } = render(Dashboard, { props: { navigate } });
    const card = [...container.querySelectorAll('.stat-card')].find(
      (c) => c.querySelector('.stat-label')?.textContent === 'In Inbox',
    );
    await waitFor(() => expect(card?.querySelector('.stat-value')?.textContent).toBe('4'));
    fireEvent.click(card);
    expect(navigate).toHaveBeenCalledWith('inbox');
  });

  it('quick actions navigate to the right pages', async () => {
    const navigate = vi.fn();
    const { container } = render(Dashboard, { props: { navigate } });
    const byText = (t) =>
      [...container.querySelectorAll('.action-buttons button')].find((b) =>
        b.textContent.includes(t),
      );
    fireEvent.click(byText('Check Out'));
    fireEvent.click(byText('Check In'));
    fireEvent.click(byText('Manage Shelves'));
    expect(navigate).toHaveBeenCalledWith('checkout');
    expect(navigate).toHaveBeenCalledWith('checkin');
    expect(navigate).toHaveBeenCalledWith('shelves');
  });

  it('survives a failed stats fetch and keeps the store values', async () => {
    libraryStats.set({ ...STATS.data, inbox_count: 7 });
    getStats.mockRejectedValue(new Error('network'));
    const { container } = render(Dashboard);
    // The grid renders from the store even when the fetch fails.
    await waitFor(() => expect(statValue(container, 'In Inbox')).toBe('7'));
    expect(container.querySelectorAll('.stat-card').length).toBe(6);
  });
});
