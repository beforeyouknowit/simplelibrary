import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, fireEvent, waitFor } from '@testing-library/svelte/svelte5';

import ScanPromptModal from './ScanPromptModal.svelte';

describe('ScanPromptModal', () => {
  const knownBook = {
    book_uuid: 'b1',
    isbn13: '9780307887917',
    title: 'The Da Vinci Code',
    authors: 'Dan Brown',
    cover_url: 'http://example.com/cover.jpg',
  };

  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('renders nothing when closed', () => {
    const { container } = render(ScanPromptModal, { open: false, isbn: '', book: null });
    expect(container.querySelector('.spm-overlay')).toBeNull();
  });

  it('offers [Show Details] [Go to Check-In] [Cancel] for a known book', async () => {
    const onShowDetails = vi.fn();
    const onGoCheckIn = vi.fn();
    const onCancel = vi.fn();
    const { container } = render(ScanPromptModal, {
      open: true,
      isbn: '9780307887917',
      book: knownBook,
      onShowDetails,
      onGoCheckIn,
      onCancel,
    });

    await waitFor(() => expect(container.querySelector('.spm-dialog')).not.toBeNull());

    // The book is identified (title + authors + cover)…
    expect(container.querySelector('.spm-title')?.textContent).toBe('The Da Vinci Code');
    expect(container.querySelector('.spm-authors')?.textContent).toBe('Dan Brown');
    expect(container.querySelector('.spm-cover')).not.toBeNull();
    // …and the message says it's already in the library.
    expect(container.querySelector('.spm-body')?.textContent).toContain('already in your library');

    const buttons = [...container.querySelectorAll('.spm-btn')].map((b) => b.textContent.trim());
    expect(buttons).toContain('Show Book Details');
    expect(buttons).toContain('Go to Check-In');
    expect(buttons).toContain('Cancel');

    fireEvent.click(container.querySelector('.spm-btn.primary'));
    expect(onShowDetails).toHaveBeenCalled();
  });

  it('offers [+ Add this Book] [Cancel] for an unknown ISBN (no book data)', async () => {
    const onAddBook = vi.fn();
    const onShowDetails = vi.fn();
    const onCancel = vi.fn();
    const { container } = render(ScanPromptModal, {
      open: true,
      isbn: '9781234567890',
      book: null,
      onAddBook,
      onShowDetails,
      onCancel,
    });

    await waitFor(() => expect(container.querySelector('.spm-dialog')).not.toBeNull());

    // With no book data, the raw ISBN is shown and the "not in library" message.
    expect(container.querySelector('.spm-title')?.textContent).toBe('9781234567890');
    expect(container.querySelector('.spm-body')?.textContent).toContain("isn't in your library");

    const buttons = [...container.querySelectorAll('.spm-btn')].map((b) => b.textContent.trim());
    expect(buttons).toContain('+ Add this Book');
    expect(buttons).toContain('Cancel');
    expect(buttons).not.toContain('Show Book Details');
    expect(buttons).not.toContain('Go to Check-In');

    fireEvent.click(container.querySelector('.spm-btn.primary'));
    expect(onAddBook).toHaveBeenCalled();
    expect(onShowDetails).not.toHaveBeenCalled();
  });

  it('closes on Cancel, on the ✕ button, and on the overlay backdrop', async () => {
    const onCancel = vi.fn();
    const { container } = render(ScanPromptModal, {
      open: true,
      isbn: '9781234567890',
      book: null,
      onCancel,
    });

    await waitFor(() => expect(container.querySelector('.spm-dialog')).not.toBeNull());

    fireEvent.click(container.querySelector('.spm-btn.cancel'));
    expect(onCancel).toHaveBeenCalledTimes(1);

    fireEvent.click(container.querySelector('.spm-close'));
    expect(onCancel).toHaveBeenCalledTimes(2);

    fireEvent.click(container.querySelector('.spm-overlay'));
    expect(onCancel).toHaveBeenCalledTimes(3);
  });
});
