// BatchContainerModal — the batch actions a container multi-selection
// unlocks: [Batch ignore] (turn the cells off, dealing with their residents
// first) or [Send to Inbox] (the residents lose their location; the cells
// stay on). The single-cell paths live in IgnoreDecisionModal.test.js.
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, fireEvent, waitFor } from '@testing-library/svelte/svelte5';

import BatchContainerModal from './BatchContainerModal.svelte';
import { moveBooks, unshelveBooks, configureContainer } from '../lib/api.js';

vi.mock('../lib/api.js', () => ({
  moveBooks: vi.fn(),
  unshelveBooks: vi.fn(),
  configureContainer: vi.fn(),
}));

// Two still-on cells + one already-ignored (ghost) member of the selection.
const C1 = { container_uuid: 'c-1', display_label: 'C-1', ignored: false };
const C2 = { container_uuid: 'c-2', display_label: 'C-2', ignored: false };
const C3 = { container_uuid: 'c-3', display_label: 'C-3', ignored: true };
const RESIDENTS = [
  { book_uuid: 'b-1', title: 'First Book', last_location: 'c-1' },
  { book_uuid: 'b-2', title: 'Second Book', last_location: 'c-2' },
  { book_uuid: 'b-3', title: 'Third Book', last_location: 'c-1' },
];
const DESTINATIONS = [{ uuid: 'c-4', label: 'D · D-1' }];

function renderModal(overrides = {}) {
  const onResolved = vi.fn();
  const onCancelled = vi.fn();
  const result = render(BatchContainerModal, {
    mode: 'ignore',
    containers: [C1, C2, C3],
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

describe('BatchContainerModal — inbox mode', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('lists the residents and offers [Send N to Inbox] + [Cancel]', () => {
    const { container } = renderModal({ mode: 'inbox' });
    expect(container.textContent).toContain('Send 3 books to the Inbox?');
    expect(container.querySelectorAll('.batch-residents li')).toHaveLength(3);
    expect(container.textContent).toContain('First Book');
    expect(button(container, 'Send 3 to Inbox')).not.toBeNull();
    expect(button(container, 'Cancel')).not.toBeNull();
  });

  it('unshelves every resident and resolves — NO ignore writes', async () => {
    vi.mocked(unshelveBooks).mockResolvedValue({
      success: true,
      data: { unshelved: ['b-1', 'b-2', 'b-3'] },
      status: 200,
    });
    const { container, onResolved } = renderModal({ mode: 'inbox' });
    await fireEvent.click(button(container, 'Send 3 to Inbox'));
    await waitFor(() => expect(unshelveBooks).toHaveBeenCalledWith(['b-1', 'b-2', 'b-3']));
    await waitFor(() => expect(onResolved).toHaveBeenCalledTimes(1));
    expect(configureContainer).not.toHaveBeenCalled(); // the cells stay on
    expect(moveBooks).not.toHaveBeenCalled();
  });

  it('a failed send surfaces the error and resolves nothing', async () => {
    vi.mocked(unshelveBooks).mockResolvedValue({ success: false, error: 'nope', status: 500 });
    const { container, onResolved } = renderModal({ mode: 'inbox' });
    await fireEvent.click(button(container, 'Send 3 to Inbox'));
    await waitFor(() => expect(container.querySelector('.form-error').textContent).toContain('nope'));
    expect(onResolved).not.toHaveBeenCalled();
    expect(container.querySelector('.batch-modal')).not.toBeNull(); // stays open
  });
});

describe('BatchContainerModal — ignore mode, empty cells', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('offers [Turn off N cells] (the still-on ones only) and writes each', async () => {
    vi.mocked(configureContainer).mockResolvedValue({ success: true, status: 200 });
    const { container, onResolved } = renderModal({
      residents: [], // nothing rests in them
    });
    expect(container.textContent).toContain('Turn off 2 cells?'); // c-3 is already off
    expect(container.textContent).toContain('No books rest in them');
    await fireEvent.click(button(container, 'Turn off 2 cells'));
    await waitFor(() =>
      expect(configureContainer).toHaveBeenCalledWith({ container_uuid: 'c-1', ignored: true })
    );
    await waitFor(() =>
      expect(configureContainer).toHaveBeenCalledWith({ container_uuid: 'c-2', ignored: true })
    );
    expect(configureContainer).not.toHaveBeenCalledWith({ container_uuid: 'c-3', ignored: true });
    await waitFor(() => expect(onResolved).toHaveBeenCalledTimes(1));
    expect(unshelveBooks).not.toHaveBeenCalled();
    expect(moveBooks).not.toHaveBeenCalled();
  });

  it('a failed ignore write keeps the modal open with the error', async () => {
    // First cell writes, the second fails.
    vi.mocked(configureContainer)
      .mockResolvedValueOnce({ success: true, status: 200 })
      .mockResolvedValue({ success: false, error: 'nope', status: 500 });
    const { container, onResolved } = renderModal({ residents: [] });
    await fireEvent.click(button(container, 'Turn off 2 cells'));
    await waitFor(() => expect(container.querySelector('.form-error').textContent).toContain('nope'));
    expect(onResolved).not.toHaveBeenCalled();
    expect(container.querySelector('.batch-modal')).not.toBeNull();
  });

  it('with every selected cell already off, [Turn off] is a no-op', async () => {
    const { container, onResolved } = renderModal({
      residents: [],
      containers: [C3, { ...C1, ignored: true }],
    });
    const turnOff = button(container, 'Turn off');
    expect(turnOff).toBeDisabled();
    await fireEvent.click(turnOff);
    expect(configureContainer).not.toHaveBeenCalled();
    expect(onResolved).not.toHaveBeenCalled();
  });
});

describe('BatchContainerModal — ignore mode, occupied cells', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('lists the residents and offers [Move all to…] + [Defer all to Inbox] + [Cancel]', () => {
    const { container } = renderModal();
    expect(container.textContent).toContain('Turn off 2 cells?');
    expect(container.querySelectorAll('.batch-residents li')).toHaveLength(3);
    expect(button(container, 'Move all to')).not.toBeNull();
    expect(button(container, 'Defer all to Inbox')).not.toBeNull();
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

  it('a clean move turns off every cell whose residents all left', async () => {
    vi.mocked(moveBooks).mockResolvedValue({
      success: true,
      data: { moved: ['b-1', 'b-2', 'b-3'], fit_failures: [], skipped_missing: [] },
      status: 200,
    });
    vi.mocked(configureContainer).mockResolvedValue({ success: true, status: 200 });
    const { container, onResolved } = renderModal();
    await fireEvent.click(button(container, 'Move all to'));
    const select = await waitFor(() => {
      const s = container.querySelector('#batch-destination');
      expect(s).not.toBeNull();
      return s;
    });
    await fireEvent.change(select, { target: { value: 'c-4' } });
    await fireEvent.click(button(container, 'Move all & turn off'));
    await waitFor(() => expect(moveBooks).toHaveBeenCalledWith('c-4', ['b-1', 'b-2', 'b-3']));
    // Both cells lost ALL their residents (c-1: b-1+b-3, c-2: b-2) → both off.
    await waitFor(() =>
      expect(configureContainer).toHaveBeenCalledWith({ container_uuid: 'c-1', ignored: true })
    );
    await waitFor(() =>
      expect(configureContainer).toHaveBeenCalledWith({ container_uuid: 'c-2', ignored: true })
    );
    await waitFor(() => expect(onResolved).toHaveBeenCalledTimes(1));
  });

  it('a move with fit failures stays open with the summary; deferring the remainder finishes the job', async () => {
    vi.mocked(moveBooks).mockResolvedValue({
      success: true,
      data: {
        moved: ['b-1', 'b-3'], // everything in c-1
        fit_failures: [
          { book_uuid: 'b-2', title: 'Second Book', suggestion: { reasons: ['too tall'] } },
        ],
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
    await fireEvent.click(button(container, 'Move all to'));
    await fireEvent.change(container.querySelector('#batch-destination'), {
      target: { value: 'c-4' },
    });
    await fireEvent.click(button(container, 'Move all & turn off'));
    await waitFor(() => {
      expect(container.textContent).toContain('too tall');
      expect(container.textContent).toMatch(/Defer the remaining 1 to Inbox/);
    });
    expect(onResolved).not.toHaveBeenCalled(); // the defer is still owed
    await fireEvent.click(button(container, 'Defer the remaining 1 to Inbox'));
    await waitFor(() => expect(unshelveBooks).toHaveBeenCalledWith(['b-2']));
    // After the defer, NEITHER cell holds a resident → both turn off.
    await waitFor(() =>
      expect(configureContainer).toHaveBeenCalledWith({ container_uuid: 'c-1', ignored: true })
    );
    await waitFor(() =>
      expect(configureContainer).toHaveBeenCalledWith({ container_uuid: 'c-2', ignored: true })
    );
    await waitFor(() => expect(onResolved).toHaveBeenCalledTimes(1));
  });

  it('[Defer all to Inbox] unshelves every resident, then turns off every emptied cell', async () => {
    vi.mocked(unshelveBooks).mockResolvedValue({
      success: true,
      data: { unshelved: ['b-1', 'b-2', 'b-3'] },
      status: 200,
    });
    vi.mocked(configureContainer).mockResolvedValue({ success: true, status: 200 });
    const { container, onResolved } = renderModal();
    await fireEvent.click(button(container, 'Defer all to Inbox'));
    await waitFor(() => expect(unshelveBooks).toHaveBeenCalledWith(['b-1', 'b-2', 'b-3']));
    await waitFor(() =>
      expect(configureContainer).toHaveBeenCalledWith({ container_uuid: 'c-1', ignored: true })
    );
    await waitFor(() =>
      expect(configureContainer).toHaveBeenCalledWith({ container_uuid: 'c-2', ignored: true })
    );
    await waitFor(() => expect(onResolved).toHaveBeenCalledTimes(1));
    expect(moveBooks).not.toHaveBeenCalled();
  });

  it('a failed move surfaces the error and keeps the modal open', async () => {
    vi.mocked(moveBooks).mockResolvedValue({ success: false, error: 'nope', status: 500 });
    const { container, onResolved } = renderModal();
    await fireEvent.click(button(container, 'Move all to'));
    await fireEvent.change(container.querySelector('#batch-destination'), {
      target: { value: 'c-4' },
    });
    await fireEvent.click(button(container, 'Move all & turn off'));
    await waitFor(() => expect(container.querySelector('.form-error').textContent).toContain('nope'));
    expect(onResolved).not.toHaveBeenCalled();
    expect(configureContainer).not.toHaveBeenCalled(); // no ignores until the books move
  });

  it('with no destinations, the move path is disabled with an explainer', () => {
    const { container } = renderModal({ destinations: [] });
    expect(button(container, 'Move all to')).toBeDisabled();
    expect(container.textContent).toContain('No other (non-ignored) container');
  });
});

describe('BatchContainerModal — move mode (the [Batch Move Books] action; cells stay on)', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('lists the residents, asks for a destination, and offers [Move all] + [Cancel]', () => {
    const { container } = renderModal({ mode: 'move' });
    expect(container.textContent).toContain('Move 3 books?');
    expect(container.querySelectorAll('.batch-residents li')).toHaveLength(3);
    expect(container.querySelector('#batch-destination')).not.toBeNull();
    expect(button(container, 'Move 3 books')).toBeDisabled(); // no destination yet
    expect(button(container, 'Cancel')).not.toBeNull();
  });

  it('moves every resident and resolves — NO ignore writes (the cells stay on)', async () => {
    vi.mocked(moveBooks).mockResolvedValue({
      success: true,
      data: { moved: ['b-1', 'b-2', 'b-3'], fit_failures: [], skipped_missing: [] },
      status: 200,
    });
    const { container, onResolved } = renderModal({ mode: 'move' });
    await fireEvent.change(container.querySelector('#batch-destination'), {
      target: { value: 'c-4' },
    });
    await fireEvent.click(button(container, 'Move 3 books'));
    await waitFor(() => expect(moveBooks).toHaveBeenCalledWith('c-4', ['b-1', 'b-2', 'b-3']));
    await waitFor(() => expect(onResolved).toHaveBeenCalledTimes(1));
    expect(configureContainer).not.toHaveBeenCalled();
    expect(unshelveBooks).not.toHaveBeenCalled();
  });

  it('a move with fit failures shows the summary; [OK] resolves without touching the cells', async () => {
    vi.mocked(moveBooks).mockResolvedValue({
      success: true,
      data: {
        moved: ['b-1', 'b-3'],
        fit_failures: [
          { book_uuid: 'b-2', title: 'Second Book', suggestion: { reasons: ['too tall'] } },
        ],
        skipped_missing: [],
      },
      status: 200,
    });
    const { container, onResolved } = renderModal({ mode: 'move' });
    await fireEvent.change(container.querySelector('#batch-destination'), {
      target: { value: 'c-4' },
    });
    await fireEvent.click(button(container, 'Move 3 books'));
    await waitFor(() => {
      expect(container.textContent).toContain('too tall');
      expect(container.textContent).toContain('did not fit');
    });
    expect(onResolved).not.toHaveBeenCalled();
    await fireEvent.click(button(container, 'OK'));
    await waitFor(() => expect(onResolved).toHaveBeenCalledTimes(1));
    expect(configureContainer).not.toHaveBeenCalled(); // the cells stay on
  });

  it('a failed move surfaces the error and keeps the modal open', async () => {
    vi.mocked(moveBooks).mockResolvedValue({ success: false, error: 'nope', status: 500 });
    const { container, onResolved } = renderModal({ mode: 'move' });
    await fireEvent.change(container.querySelector('#batch-destination'), {
      target: { value: 'c-4' },
    });
    await fireEvent.click(button(container, 'Move 3 books'));
    await waitFor(() =>
      expect(container.querySelector('.form-error').textContent).toContain('nope')
    );
    expect(onResolved).not.toHaveBeenCalled();
    expect(container.querySelector('.batch-modal')).not.toBeNull();
  });

  it('cancel calls onCancelled and nothing else', async () => {
    const { container, onCancelled } = renderModal({ mode: 'move' });
    await fireEvent.click(button(container, 'Cancel'));
    expect(onCancelled).toHaveBeenCalledTimes(1);
    expect(moveBooks).not.toHaveBeenCalled();
    expect(unshelveBooks).not.toHaveBeenCalled();
    expect(configureContainer).not.toHaveBeenCalled();
  });
});
