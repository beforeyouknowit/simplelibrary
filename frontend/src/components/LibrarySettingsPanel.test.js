import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, waitFor, act } from '@testing-library/svelte/svelte5';
import userEvent from '@testing-library/user-event';
import LibrarySettingsPanel from './LibrarySettingsPanel.svelte';

// Mock the API module
vi.mock('../lib/api.js', () => ({
  updateLibrarySettings: vi.fn(),
}));

import { updateLibrarySettings } from '../lib/api.js';

describe('LibrarySettingsPanel', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('renders form fields with initial values', () => {
    const { getByLabelText, getByText } = render(LibrarySettingsPanel, {
      libraryName: 'My Library',
      timezone: 'America/New_York',
      sortBy: 'author',
    });

    expect(getByLabelText('Library Name').value).toBe('My Library');
    expect(getByText(/Library/, { selector: 'h3' })).toBeInTheDocument();
  });

  it('renders timezone dropdown with options', () => {
    const { container } = render(LibrarySettingsPanel, {
      libraryName: '',
      timezone: 'UTC',
      sortBy: 'none',
    });

    const select = container.querySelector('#timezone');
    expect(select).toBeInTheDocument();

    const options = select.querySelectorAll('option');
    expect(options.length).toBeGreaterThan(5); // Should have multiple timezones
  });

  it('annotates the Vancouver option with PCT but keeps the IANA name as its value', () => {
    const { container } = render(LibrarySettingsPanel, {
      libraryName: '',
      timezone: 'America/Vancouver',
      sortBy: 'none',
    });

    const select = container.querySelector('#timezone');
    const vancouver = Array.from(select.querySelectorAll('option')).find(
      (o) => o.value === 'America/Vancouver'
    );
    expect(vancouver).toBeTruthy();
    expect(vancouver.textContent).toBe('America/Vancouver (PCT)');
    // The bound value must stay the raw IANA name (the stored data contract).
    expect(select.value).toBe('America/Vancouver');
  });

  it('renders sort order dropdown with options', () => {
    const { container } = render(LibrarySettingsPanel, {
      libraryName: '',
      timezone: 'UTC',
      sortBy: 'none',
    });

    const select = container.querySelector('#sort-by');
    expect(select).toBeInTheDocument();

    const options = Array.from(select.querySelectorAll('option'));
    expect(options.length).toBe(3); // none, author, title
  });

  it('calls updateLibrarySettings when save button is clicked', async () => {
    updateLibrarySettings.mockResolvedValue({ success: true });

    const { getByText } = render(LibrarySettingsPanel, {
      libraryName: 'Test Library',
      timezone: 'UTC',
      sortBy: 'title',
    });

    const saveButton = getByText('Save Library Settings');
    await act(async () => {
      await userEvent.click(saveButton);
    });

    expect(updateLibrarySettings).toHaveBeenCalledWith(
      { name: 'Test Library', timezone: 'UTC', sort_by: 'title', fit_clearance_threshold_pct: 10, overflow_removal_mode: 'positional', checkin_auto_navigate: false, spine_display: 'selected' },
      expect.any(AbortSignal)
    );
  });

  it('shows "Saving..." while saving', async () => {
    // Mock a pending promise
    let resolvePromise;
    updateLibrarySettings.mockReturnValue(new Promise(resolve => {
      resolvePromise = () => resolve({ success: true });
    }));

    const { getByText, queryByText } = render(LibrarySettingsPanel, {
      libraryName: 'Test',
      timezone: 'UTC',
      sortBy: 'none',
    });

    const saveButton = getByText('Save Library Settings');
    await act(async () => {
      await userEvent.click(saveButton);
    });

    expect(getByText('Saving...')).toBeInTheDocument();

    // Resolve the promise
    resolvePromise();
    await waitFor(() => {
      expect(queryByText('Saving...')).toBeNull();
    });
  });

  it('shows success message after save', async () => {
    updateLibrarySettings.mockResolvedValue({ success: true });

    const { getByText } = render(LibrarySettingsPanel, {
      libraryName: 'Test',
      timezone: 'UTC',
      sortBy: 'none',
    });

    const saveButton = getByText('Save Library Settings');
    await act(async () => {
      await userEvent.click(saveButton);
    });

    await waitFor(() => {
      expect(getByText('Saved!')).toBeInTheDocument();
    });
  });

  it('disables save button while saving', async () => {
    let resolvePromise;
    updateLibrarySettings.mockReturnValue(new Promise(resolve => {
      resolvePromise = () => resolve({ success: true });
    }));

    const { getByText } = render(LibrarySettingsPanel, {
      libraryName: 'Test',
      timezone: 'UTC',
      sortBy: 'none',
    });

    const saveButton = getByText('Save Library Settings');
    await act(async () => {
      await userEvent.click(saveButton);
    });

    expect(saveButton).toBeDisabled();

    resolvePromise();
  });

  it('handles save failure without crashing', async () => {
    updateLibrarySettings.mockRejectedValue(new Error('Network error'));

    const { getByText } = render(LibrarySettingsPanel, {
      libraryName: 'Test',
      timezone: 'UTC',
      sortBy: 'none',
    });

    // Mock alert to prevent popup
    window.alert = vi.fn();

    const saveButton = getByText('Save Library Settings');
    await act(async () => {
      await userEvent.click(saveButton);
    });

    // Should not throw
    expect(true).toBe(true);
  });

  it('updates library name input on user typing', async () => {
    const { getByLabelText } = render(LibrarySettingsPanel, {
      libraryName: '',
      timezone: 'UTC',
      sortBy: 'none',
    });

    const input = getByLabelText('Library Name');
    await act(async () => {
      await userEvent.type(input, 'New Name');
    });

    expect(input.value).toBe('New Name');
  });

  it('changes timezone selection', async () => {
    const { container } = render(LibrarySettingsPanel, {
      libraryName: '',
      timezone: 'UTC',
      sortBy: 'none',
    });

    const select = container.querySelector('#timezone');
    await act(async () => {
      await userEvent.selectOptions(select, 'Europe/London');
    });

    expect(select.value).toBe('Europe/London');
  });

  it('changes sort order selection', async () => {
    const { container } = render(LibrarySettingsPanel, {
      libraryName: '',
      timezone: 'UTC',
      sortBy: 'none',
    });

    const select = container.querySelector('#sort-by');
    await act(async () => {
      await userEvent.selectOptions(select, 'title');
    });

    expect(select.value).toBe('title');
  });
});
