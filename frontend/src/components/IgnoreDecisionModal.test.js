// IgnoreDecisionModal — the decision the ShelfSidebar opens when a cell with
// present residents is turned off: move them somewhere else, or defer them to
// the Inbox. Both paths apply the ignore once the books are dealt with.
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, fireEvent, waitFor } from '@testing-library/svelte/svelte5';

import IgnoreDecisionModal from './IgnoreDecisionModal.svelte';
import { moveBooks, unshelveBooks, configureContainer } from '../lib/api.js';

vi.mock('../lib/api.js', () => ({
  moveBooks: vi.fn(),
  unshelveBooks: vi.fn(),
  configureContainer: vi.fn(),
}));

const CONTAINER = { container_uuid: 'c-1', display_label: 'C-1' };
const RESIDENTS = [
  { book_uuid: 'b-1', title: 'First Book' },
  { book_uuid: 'b-2', title: 'Second Book' },
];
const DESTINATIONS = [
  { uuid: 'c-2', label: 'D · D-1' },
  { uuid: 'c-3', label: 'D · D-2' },
];

function renderModal(overrides = {}) {
  const onResolved = vi.fn();
  const onCancelled = vi.fn();
  const result = render(IgnoreDecisionModal, {
    container: { ...CONTAINER },
    residents: RESIDENTS.map((b) => ({ ...b })),
    destinations: DESTINATIONS.map((d) => ({ ...d })),
    onResolved,
    onCancelled,
    ...overrides,
  });
  return { ...result, onResolved, onCancelled };
}

const button = (root, text) =>
  [...root.querySelectorAll('button')].find((b) => b.textContent.includes(text));

describe('IgnoreDecisionModal', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('lists the residents and offers the two paths + cancel', () => {
    const { container } = renderModal();
    expect(container.querySelectorAll('.decision-residents li')).toHaveLength(2);
    expect(container.textContent).toContain('First Book');
    expect(container.textContent).toContain('Second Book');
    expect(button(container, 'Move them to')).not.toBeNull();
    expect(button(container, 'Defer to Inbox')).not.toBeNull();
    expect(button(container, 'Cancel')).not.toBeNull();
  });

  it('cancel calls onCancelled and nothing else', async () => {
    const { container, onCancelled } = renderModal();
    await fireEvent.click(button(container, 'Cancel'));
    expect(onCancelled).toHaveBeenCalledTimes(1);
    expect(moveBooks).not.toHaveBeenCalled();
    expect(unshelveBooks).not.toHaveBeenCalled();
    expect(configureContainer).not.toHaveBeenCalled();
  });

  it('defers every resident to the Inbox, then applies the ignore', async () => {
    vi.mocked(unshelveBooks).mockResolvedValue({
      success: true,
      data: { unshelved: ['b-1', 'b-2'] },
      status: 200,
    });
    vi.mocked(configureContainer).mockResolvedValue({ success: true, status: 200 });
    const { container, onResolved } = renderModal();
    await fireEvent.click(button(container, 'Defer to Inbox'));
    await waitFor(() => expect(unshelveBooks).toHaveBeenCalledWith(['b-1', 'b-2']));
    await waitFor(() =>
      expect(configureContainer).toHaveBeenCalledWith({ container_uuid: 'c-1', ignored: true })
    );
    await waitFor(() => expect(onResolved).toHaveBeenCalledTimes(1));
  });

  it('a failed defer surfaces the error and resolves nothing', async () => {
    vi.mocked(unshelveBooks).mockResolvedValue({ success: false, error: 'nope', status: 500 });
    const { container, onResolved, onCancelled } = renderModal();
    await fireEvent.click(button(container, 'Defer to Inbox'));
    await waitFor(() => expect(container.querySelector('.form-error').textContent).toContain('nope'));
    expect(onResolved).not.toHaveBeenCalled();
    expect(onCancelled).not.toHaveBeenCalled();
    // The modal stays open (retry or bail).
    expect(container.querySelector('.decision-modal')).not.toBeNull();
  });

  it('the move phase collects a destination and moves every resident', async () => {
    vi.mocked(moveBooks).mockResolvedValue({
      success: true,
      data: { moved: ['b-1', 'b-2'], fit_failures: [], skipped_missing: [] },
      status: 200,
    });
    vi.mocked(configureContainer).mockResolvedValue({ success: true, status: 200 });
    const { container, onResolved } = renderModal();
    await fireEvent.click(button(container, 'Move them to'));
    const select = await waitFor(() => {
      const s = container.querySelector('select');
      expect(s).not.toBeNull();
      return s;
    });
    const confirm = button(container, 'Move & turn off');
    expect(confirm).toBeDisabled(); // no destination yet
    await fireEvent.change(select, { target: { value: 'c-2' } });
    await waitFor(() => expect(confirm).not.toBeDisabled());
    await fireEvent.click(confirm);
    await waitFor(() => expect(moveBooks).toHaveBeenCalledWith('c-2', ['b-1', 'b-2']));
    await waitFor(() =>
      expect(configureContainer).toHaveBeenCalledWith({ container_uuid: 'c-1', ignored: true })
    );
    await waitFor(() => expect(onResolved).toHaveBeenCalledTimes(1));
  });

  it('a move with fit failures stays open with a summary + the reduced defer set', async () => {
    vi.mocked(moveBooks).mockResolvedValue({
      success: true,
      data: {
        moved: ['b-1'],
        fit_failures: [{ book_uuid: 'b-2', title: 'Second Book', suggestion: { reasons: ['too tall'] } }],
        skipped_missing: [],
      },
      status: 200,
    });
    vi.mocked(unshelveBooks).mockResolvedValue({
      success: true,
      data: { unshelved: ['b-2'] },
      status: 200,
    });
    vi.mocked(configureContainer).mockResolvedValue({ success: true, status: 200 });
    const { container, onResolved } = renderModal();
    await fireEvent.click(button(container, 'Move them to'));
    await fireEvent.change(container.querySelector('select'), { target: { value: 'c-2' } });
    await fireEvent.click(button(container, 'Move & turn off'));
    await waitFor(() => {
      expect(container.textContent).toContain('too tall');
      expect(container.textContent).toMatch(/Defer the remaining 1 to Inbox/);
    });
    expect(onResolved).not.toHaveBeenCalled(); // the defer of the remainder is still owed
    const deferBtn = button(container, 'Defer the remaining');
    await fireEvent.click(deferBtn);
    await waitFor(() => expect(unshelveBooks).toHaveBeenCalledWith(['b-2']));
    await waitFor(() => expect(onResolved).toHaveBeenCalledTimes(1));
  });

  it('a failed ignore (after a clean move) keeps the modal open with the error', async () => {
    vi.mocked(moveBooks).mockResolvedValue({
      success: true,
      data: { moved: ['b-1', 'b-2'], fit_failures: [], skipped_missing: [] },
      status: 200,
    });
    vi.mocked(configureContainer).mockResolvedValue({ success: false, error: 'ignored-busy', status: 500 });
    const { container, onResolved } = renderModal();
    await fireEvent.click(button(container, 'Move them to'));
    await fireEvent.change(container.querySelector('select'), { target: { value: 'c-2' } });
    await fireEvent.click(button(container, 'Move & turn off'));
    await waitFor(() => expect(container.querySelector('.form-error').textContent).toContain('ignored-busy'));
    expect(onResolved).not.toHaveBeenCalled();
    expect(container.querySelector('.decision-modal')).not.toBeNull();
  });

  it('with no destinations, the move path is disabled with an explainer', () => {
    const { container } = renderModal({ destinations: [] });
    expect(button(container, 'Move them to')).toBeDisabled();
    expect(container.textContent).toContain('No other (non-ignored) container');
  });
});
