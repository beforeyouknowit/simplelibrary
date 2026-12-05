import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, fireEvent, waitFor } from '@testing-library/svelte/svelte5';

vi.mock('../../lib/api.js', () => ({
  updateContainerDimensions: vi.fn(),
  updateCanvasPosition: vi.fn(),
  updateContainerResetAdjusted: vi.fn(),
  configureContainer: vi.fn(),
  listContainers: vi.fn(),
}));

import {
  updateContainerDimensions,
  listContainers,
} from '../../lib/api.js';

import ContainerSettings from './ContainerSettings.svelte';

const CONTAINER = {
  container_uuid: 'c-1',
  display_label: 'C-3',
  width: 300,
  height: 300,
  depth: 300,
  adjusted_width_mm: null,
  adjusted_height_mm: null,
  adjusted_x_mm: null,
  adjusted_y_mm: null,
};

const OVERFLOW_409 = {
  success: false,
  status: 409,
  error: 'This resize no longer fits 1 book(s) in the container',
  data: {
    overflow_books: [
      { book_uuid: 'book-1', title: 'Book One', spine_length: 30, spine_width: 50, spine_depth: 30 },
    ],
  },
};

const USAGE = { book_count: 1, used_width_mm: 120, available_width_mm: -20, effective_width_mm: 100 };

function renderSettings() {
  return render(ContainerSettings, { container: { ...CONTAINER } });
}

async function typePhysicalWidth(container, value) {
  const input = container.querySelector('input[aria-label="Physical width in millimetres"]');
  await fireEvent.input(input, { target: { value } });
}

beforeEach(() => {
  vi.clearAllMocks();
  listContainers.mockResolvedValue({ success: true, data: [{ container_uuid: 'c-1', usage: USAGE }] });
});

describe('ContainerSettings — physical save shrink-overflow (ticket 89)', () => {
  it('surfaces the 409 dialog instead of alerting, and keeps the entered dimensions', async () => {
    updateContainerDimensions.mockResolvedValue(OVERFLOW_409);
    const { container } = renderSettings();
    await typePhysicalWidth(container, '100');
    await fireEvent.click(savePhysicalBtn(container));

    await waitFor(() => expect(container.textContent).toContain('Not enough space for the books'));
    expect(container.textContent).toContain('Book One');
    expect(container.textContent).toContain('Move to Inbox');
    // The entered (would-be) physical size is still in the inputs.
    expect(container.querySelector('input[aria-label="Physical width in millimetres"]').value).toBe('100');
  });

  it('Undo closes the dialog without re-POSTing anything', async () => {
    updateContainerDimensions.mockResolvedValue(OVERFLOW_409);
    const { container } = renderSettings();
    await typePhysicalWidth(container, '100');
    await fireEvent.click(savePhysicalBtn(container));

    await waitFor(() => expect(container.textContent).toContain('Not enough space for the books'));
    await fireEvent.click([...container.querySelectorAll('.overflow-btn')].find(b => b.textContent.includes('Undo')));

    await waitFor(() => expect(container.textContent).not.toContain('Not enough space for the books'));
    expect(updateContainerDimensions).toHaveBeenCalledTimes(1);
    // The rejected value is rolled back to the saved dimension.
    await waitFor(() =>
      expect(container.querySelector('input[aria-label="Physical width in millimetres"]').value).toBe('300'));
  });

  it('Move to Inbox re-POSTs the same dimensions with force + resolution "inbox"', async () => {
    let calls = 0;
    updateContainerDimensions.mockImplementation(async () => {
      calls += 1;
      if (calls === 1) return OVERFLOW_409;
      return { success: true, status: 200, data: { usage: USAGE } };
    });
    const { container } = renderSettings();
    await typePhysicalWidth(container, '100');
    await fireEvent.click(savePhysicalBtn(container));

    await waitFor(() => expect(container.textContent).toContain('Not enough space for the books'));
    await fireEvent.click([...container.querySelectorAll('.overflow-btn')].find(b => b.textContent.includes('Move to Inbox')));

    await waitFor(() => expect(updateContainerDimensions).toHaveBeenCalledTimes(2));
    expect(updateContainerDimensions).toHaveBeenLastCalledWith(expect.objectContaining({
      container_uuid: 'c-1', width: 100, height: 300, depth: 300, force: true, resolution: 'inbox',
    }));
    await waitFor(() => expect(container.textContent).not.toContain('Not enough space for the books'));
  });

  it('Override re-POSTs with force + resolution "override"', async () => {
    let calls = 0;
    updateContainerDimensions.mockImplementation(async () => {
      calls += 1;
      if (calls === 1) return OVERFLOW_409;
      return { success: true, status: 200, data: { usage: USAGE } };
    });
    const { container } = renderSettings();
    await typePhysicalWidth(container, '100');
    await fireEvent.click(savePhysicalBtn(container));

    await waitFor(() => expect(container.textContent).toContain('Not enough space for the books'));
    await fireEvent.click([...container.querySelectorAll('.overflow-btn')].find(b => b.textContent.includes('Override')));

    await waitFor(() => expect(updateContainerDimensions).toHaveBeenCalledTimes(2));
    expect(updateContainerDimensions).toHaveBeenLastCalledWith(expect.objectContaining({
      force: true, resolution: 'override',
    }));
  });

  it('still alerts (not the dialog) on non-409 failures', async () => {
    const alert = vi.spyOn(window, 'alert').mockImplementation(() => {});
    updateContainerDimensions.mockResolvedValue({ success: false, status: 500, error: 'boom' });
    const { container } = renderSettings();
    await typePhysicalWidth(container, '100');
    await fireEvent.click(savePhysicalBtn(container));

    await waitFor(() => expect(alert).toHaveBeenCalled());
    expect(container.textContent).not.toContain('Not enough space for the books');
  });
});

function savePhysicalBtn(container) {
  return [...container.querySelectorAll('button')].find(b => b.textContent.includes('Save physical dimensions'));
}

function btnByText(container, text) {
  return [...container.querySelectorAll('button')].find(b => b.textContent.includes(text));
}

describe('ContainerSettings — ticket 90 UX bundle', () => {
  it('a 300-on-300 adjustment (equal sizes, no offset) reads NO ADJUSTMENT', () => {
    const { container } = render(ContainerSettings, {
      container: { ...CONTAINER, adjusted_width_mm: 300, adjusted_height_mm: 300 },
    });
    expect(container.textContent).toContain('NO ADJUSTMENT');
    expect(container.textContent).not.toContain('ADJUSTMENT ACTIVE');
  });

  it('an adjusted size that differs from the physical reads ADJUSTMENT ACTIVE', () => {
    const { container } = render(ContainerSettings, {
      container: { ...CONTAINER, adjusted_width_mm: 250, adjusted_height_mm: 300 },
    });
    expect(container.textContent).toContain('ADJUSTMENT ACTIVE');
  });

  it('a same-size adjustment with a saved offset reads ADJUSTMENT ACTIVE', () => {
    const { container } = render(ContainerSettings, {
      container: { ...CONTAINER, adjusted_width_mm: 300, adjusted_height_mm: 300, adjusted_x_mm: 10 },
    });
    expect(container.textContent).toContain('ADJUSTMENT ACTIVE');
  });

  it('shows [Reset adjusted to physical] even with no adjustment, but disabled', async () => {
    const { container } = renderSettings();
    const reset = await waitFor(() => {
      const b = btnByText(container, 'Reset adjusted to physical');
      expect(b).toBeDefined();
      return b;
    });
    expect(reset.disabled).toBe(true);
  });

  it('enables [Reset adjusted to physical] when an adjustment is present', async () => {
    const { container } = render(ContainerSettings, {
      container: { ...CONTAINER, adjusted_width_mm: 250, adjusted_height_mm: 250 },
    });
    const reset = await waitFor(() => {
      const b = btnByText(container, 'Reset adjusted to physical');
      expect(b).toBeDefined();
      return b;
    });
    expect(reset.disabled).toBe(false);
  });

  it('[Revert physical dimensions] is disabled while the inputs match the open-time values, and restores them after edits', async () => {
    const alert = vi.spyOn(window, 'alert').mockImplementation(() => {});
    updateContainerDimensions.mockResolvedValue({ success: true, status: 200, data: {} });
    const { container } = renderSettings();
    const revert = await waitFor(() => {
      const b = btnByText(container, 'Revert physical dimensions');
      expect(b).toBeDefined();
      return b;
    });
    expect(revert.disabled).toBe(true);

    // Edit the physical width, then save it (the input resyncs to the save).
    await typePhysicalWidth(container, '250');
    expect(revert.disabled).toBe(false);
    await fireEvent.click(savePhysicalBtn(container));
    await waitFor(() => expect(updateContainerDimensions).toHaveBeenCalledTimes(1));
    expect(container.querySelector('input[aria-label="Physical width in millimetres"]').value).toBe('250');
    expect(revert.disabled).toBe(false);

    // Revert: local-only — the input goes back to the open-time 300, no API call.
    await fireEvent.click(revert);
    expect(container.querySelector('input[aria-label="Physical width in millimetres"]').value).toBe('300');
    expect(revert.disabled).toBe(true);
    expect(updateContainerDimensions).toHaveBeenCalledTimes(1);
    expect(alert).not.toHaveBeenCalled();
  });

  it('the physical buttons (Revert + Save) live on their own row inside the Physical section', () => {
    const { container } = renderSettings();
    const physInput = container.querySelector('input[aria-label="Physical width in millimetres"]');
    const section = physInput.closest('.space-section');
    const buttons = [...section.querySelectorAll('button')].map(b => b.textContent);
    expect(buttons.some(t => t.includes('Revert physical dimensions'))).toBe(true);
    expect(buttons.some(t => t.includes('Save physical dimensions'))).toBe(true);
    // The Adjusted section hosts its own (Reset + Save adjusted) row only.
    const adjInput = container.querySelector('input[aria-label="Adjusted width in millimetres"]');
    const adjButtons = [...adjInput.closest('.space-section').querySelectorAll('button')].map(b => b.textContent);
    expect(adjButtons.some(t => t.includes('Save physical dimensions'))).toBe(false);
    expect(adjButtons.some(t => t.includes('Reset adjusted to physical'))).toBe(true);
  });
});
