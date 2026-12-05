// LibraryDestroyModal — the "Destroy old, start new" double opt-in: the
// confirm stays disabled until the typed name matches (trimmed,
// case-insensitive); sqlite is a one-shot, couchdb runs the staged job with
// the progress bar; cancel never destroys.
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, fireEvent, waitFor } from '@testing-library/svelte/svelte5';

import LibraryDestroyModal from './LibraryDestroyModal.svelte';
import { destroyAndReset, destroyAndResetStaged, destroyStatus, listBooks } from '../lib/api.js';

vi.mock('../lib/api.js', () => ({
  destroyAndReset: vi.fn(),
  destroyAndResetStaged: vi.fn(),
  destroyStatus: vi.fn(),
  listBooks: vi.fn(),
}));
vi.mock('../lib/focus-trap.js', () => ({ trapFocus: vi.fn() }));

const NAME = 'My Home Library';

function renderModal(overrides = {}) {
  const onClose = vi.fn();
  const result = render(LibraryDestroyModal, { engine: 'sqlite', libraryName: NAME, onClose, ...overrides });
  return { ...result, onClose };
}

const button = (root, text) =>
  [...root.querySelectorAll('button')].find((b) => b.textContent.includes(text));

describe('LibraryDestroyModal', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('explains the stakes and shows the backup download', () => {
    const { container } = renderModal();
    expect(container.textContent).toContain('permanently deletes');
    expect(container.querySelector('.backup-download')).not.toBeNull();
  });

  it('keeps confirm disabled until the name matches (trimmed, case-insensitive)', async () => {
    const { container } = renderModal();
    const confirm = button(container, 'Confirm, Destroy');
    expect(confirm).toBeDisabled();

    const input = container.querySelector('.destroy-name-input');
    await fireEvent.input(input, { target: { value: '  my home library  ' } });
    await waitFor(() => expect(confirm).not.toBeDisabled());
  });

  it('cancel closes without destroying', async () => {
    const { container, onClose } = renderModal();
    await fireEvent.click(button(container, 'Cancel'));
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(destroyAndReset).not.toHaveBeenCalled();
  });

  it('sqlite flavour: one-shot destroy, then close', async () => {
    destroyAndReset.mockResolvedValue({ success: true });
    const { container, onClose } = renderModal();

    const input = container.querySelector('.destroy-name-input');
    await fireEvent.input(input, { target: { value: NAME } });
    await waitFor(() => expect(button(container, 'Confirm, Destroy')).not.toBeDisabled());
    await fireEvent.click(button(container, 'Confirm, Destroy'));

    await waitFor(() => expect(destroyAndReset).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1));
    expect(destroyAndResetStaged).not.toHaveBeenCalled();
  });

  it('sqlite flavour: a failed destroy keeps the modal open with the error', async () => {
    destroyAndReset.mockResolvedValue({ success: false, error: 'the database is locked' });
    const { container, onClose } = renderModal();

    const input = container.querySelector('.destroy-name-input');
    await fireEvent.input(input, { target: { value: NAME } });
    await waitFor(() => expect(button(container, 'Confirm, Destroy')).not.toBeDisabled());
    await fireEvent.click(button(container, 'Confirm, Destroy'));

    await waitFor(() => expect(container.querySelector('.destroy-error').textContent).toContain('the database is locked'));
    expect(onClose).not.toHaveBeenCalled();
    await waitFor(() => expect(button(container, 'Confirm, Destroy')).not.toBeDisabled());
  });

  it('couchdb flavour: staged start + polled progress, then close', async () => {
    destroyAndResetStaged.mockResolvedValue({ success: true, data: { started: true } });
    destroyStatus
      .mockResolvedValueOnce({ data: { active: true, done: false, step: 2, step_count: 12, label: 'Dropping the Books database' } })
      .mockResolvedValue({ data: { active: false, done: true, step: 12, step_count: 12, label: 'Reinitializing the library' } });

    const { container, onClose } = renderModal({ engine: 'couchdb' });

    const input = container.querySelector('.destroy-name-input');
    await fireEvent.input(input, { target: { value: NAME } });
    await waitFor(() => expect(button(container, 'Confirm, Destroy')).not.toBeDisabled());
    await fireEvent.click(button(container, 'Confirm, Destroy'));

    await waitFor(() => expect(destroyAndResetStaged).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(container.querySelector('.destroy-progress')).not.toBeNull(), { timeout: 5000 });
    await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1), { timeout: 5000 });
    expect(destroyStatus).toHaveBeenCalled();
  });

  it('a named library never reads the collection for an author', async () => {
    const { container } = renderModal();
    expect(container.querySelector('.destroy-name-label').textContent).toContain('My Home Library');
    // let the (skipped) effect settle, then assert the read never ran
    await new Promise((r) => setTimeout(r, 0));
    expect(listBooks).not.toHaveBeenCalled();
  });

  it('an unnamed library confirms on a random author from the collection', async () => {
    listBooks.mockResolvedValue({
      success: true,
      data: [{ title: 'Dune', authors: 'Frank Herbert' }, { title: 'Neuromancer', authors: 'William Gibson' }],
    });
    const { container } = renderModal({ libraryName: '' });

    // The pending state, then the author pick in the label + placeholder.
    // (Query inside the waitFor: the <strong> only exists once the pick
    // lands, so a reference captured earlier would be stale-null.)
    await waitFor(() => expect(listBooks).toHaveBeenCalledTimes(1));
    let tokenText = null;
    await waitFor(() => {
      tokenText = container.querySelector('.destroy-name-token')?.textContent ?? null;
      expect(tokenText).not.toBeNull();
    });
    expect(['Frank Herbert', 'William Gibson']).toContain(tokenText);

    const confirm = button(container, 'Confirm, Destroy');
    expect(confirm).toBeDisabled();
    const input = container.querySelector('.destroy-name-input');
    await waitFor(() => expect(input.getAttribute('placeholder')).toBe(tokenText));

    await fireEvent.input(input, { target: { value: tokenText.toLowerCase() } });
    await waitFor(() => expect(confirm).not.toBeDisabled());
  });

  it('an unnamed bookless library falls back to the "(unnamed)" literal', async () => {
    listBooks.mockResolvedValue({ success: true, data: [] });
    const { container } = renderModal({ libraryName: '' });

    await waitFor(() => expect(listBooks).toHaveBeenCalledTimes(1));
    await waitFor(() =>
      expect(container.querySelector('.destroy-name-token')?.textContent).toBe('(unnamed)'),
    );

    const confirm = button(container, 'Confirm, Destroy');
    expect(confirm).toBeDisabled();
    await fireEvent.input(container.querySelector('.destroy-name-input'), { target: { value: '(unnamed)' } });
    await waitFor(() => expect(confirm).not.toBeDisabled());
  });

  it('a failed author read still leaves the "(unnamed)" fallback usable', async () => {
    listBooks.mockRejectedValue(new Error('network'));
    const { container } = renderModal({ libraryName: '' });
    await waitFor(() =>
      expect(container.querySelector('.destroy-name-token')?.textContent).toBe('(unnamed)'),
    );
  });

  it('couchdb flavour: a job error keeps the modal open', async () => {
    destroyAndResetStaged.mockResolvedValue({ success: true, data: { started: true } });
    destroyStatus.mockResolvedValue({
      data: { active: false, done: true, step: 3, step_count: 12, label: '', error: 'couchdb unreachable' },
    });

    const { container, onClose } = renderModal({ engine: 'couchdb' });

    const input = container.querySelector('.destroy-name-input');
    await fireEvent.input(input, { target: { value: NAME } });
    await waitFor(() => expect(button(container, 'Confirm, Destroy')).not.toBeDisabled());
    await fireEvent.click(button(container, 'Confirm, Destroy'));

    await waitFor(() => expect(container.querySelector('.destroy-error').textContent).toContain('couchdb unreachable'), {
      timeout: 5000,
    });
    expect(onClose).not.toHaveBeenCalled();
  });
});
