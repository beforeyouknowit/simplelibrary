import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, fireEvent, waitFor, act } from '@testing-library/svelte/svelte5';
import userEvent from '@testing-library/user-event';
import WLEDSettingsPanel from './WLEDSettingsPanel.svelte';

// Mock the API module
vi.mock('../lib/api.js', () => ({
  updateWLEDSettings: vi.fn(),
}));

import { updateWLEDSettings } from '../lib/api.js';

describe('WLEDSettingsPanel', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('renders the LED Lighting section header', () => {
    const { getByText } = render(WLEDSettingsPanel, {
      wledBrightness: 128,
      colorLocate: '#FFAA00',
      colorReturn: '#00FF66',
      highlightDuration: 10,
    });

    expect(getByText(/LED Lighting/)).toBeInTheDocument();
  });

  it('displays brightness percentage', async () => {
    const { container } = render(WLEDSettingsPanel, {
      wledBrightness: 128,
      colorLocate: '#FFAA00',
      colorReturn: '#00FF66',
      highlightDuration: 10,
    });

    // Use the label element specifically to avoid matching range labels
    const label = container.querySelector('label[for="brightness"]');
    expect(label).toHaveTextContent(/50%/);
  });

  it('displays brightness value out of 255', () => {
    const { getByText } = render(WLEDSettingsPanel, {
      wledBrightness: 200,
      colorLocate: '#FFAA00',
      colorReturn: '#00FF66',
      highlightDuration: 10,
    });

    expect(getByText(/200\/255/)).toBeInTheDocument();
  });

  it('renders the renamed section header', () => {
    const { getByText } = render(WLEDSettingsPanel, {
      wledBrightness: 128,
      colorLocate: '#FFD500',
      colorReturn: '#00FF66',
      highlightDuration: 10,
    });

    expect(getByText(/LED Lighting & Status Indicators/)).toBeInTheDocument();
  });

  it('renders color pickers for locate, return, suggestion, and both status indicators', () => {
    const { container } = render(WLEDSettingsPanel, {
      wledBrightness: 128,
      colorLocate: '#FFAA00',
      colorReturn: '#00FF66',
      colourSuggestedReturn: '#112233',
      highlightDuration: 10,
      colorMissing: '#BF0000',
      colorOverride: '#BF5000',
    });

    // The split (ticket 74) adds a fifth picker: Suggestion Highlight Color.
    const colorInputs = container.querySelectorAll('input[type="color"]');
    expect(colorInputs).toHaveLength(5);

    // type="color" inputs normalize to lowercase hex in browsers
    expect(colorInputs[0].value).toBe('#ffaa00');
    expect(colorInputs[1].value).toBe('#00ff66');
    expect(colorInputs[2].value).toBe('#112233');
    expect(colorInputs[3].value).toBe('#bf0000');
    expect(colorInputs[4].value).toBe('#bf5000');

    expect(container.querySelector('label[for="color-return"]')).toHaveTextContent(/Return Highlight/);
    expect(container.querySelector('label[for="colour-suggested-return"]')).toHaveTextContent(/Suggestion Highlight/);
    expect(container.querySelector('label[for="color-missing"]')).toHaveTextContent(/Missing Indicator/);
    expect(container.querySelector('label[for="color-override"]')).toHaveTextContent(/Size Override Indicator/);
  });

  it('renders highlight duration slider', () => {
    const { getByText } = render(WLEDSettingsPanel, {
      wledBrightness: 128,
      colorLocate: '#FFAA00',
      colorReturn: '#00FF66',
      highlightDuration: 30,
    });

    expect(getByText(/Highlight Duration: 30s/)).toBeInTheDocument();
  });

  it('calls updateWLEDSettings when save button is clicked', async () => {
    updateWLEDSettings.mockResolvedValue({ success: true });

    const { getByText } = render(WLEDSettingsPanel, {
      wledBrightness: 200,
      colorLocate: '#FF0000',
      colorReturn: '#00FF00',
      highlightDuration: 15,
    });

    const saveButton = getByText('Save LED Settings');
    await act(async () => {
      await userEvent.click(saveButton);
    });

    // The status-indicator + suggestion pickers keep their props (defaults here)
    expect(updateWLEDSettings).toHaveBeenCalledWith(
      {
        brightness: 200,
        color_locate: '#FF0000',
        color_return: '#00FF00',
        colour_suggested_return: '#00FF66',
        highlight_duration: 15,
        color_missing: '#BF0000',
        color_override: '#BF5000',
      },
      expect.any(AbortSignal)
    );
  });

  it('saves an edited suggestion highlight colour', async () => {
    updateWLEDSettings.mockResolvedValue({ success: true });

    const { getByText, container } = render(WLEDSettingsPanel, {
      wledBrightness: 128,
      colorLocate: '#FFD500',
      colorReturn: '#00FF66',
      highlightDuration: 10,
    });

    const suggestedText = container
      .querySelector('input#colour-suggested-return')
      .closest('.color-input-group')
      .querySelector('input.color-text');
    fireEvent.input(suggestedText, { target: { value: '#336699' } });

    await act(async () => {
      await userEvent.click(getByText('Save LED Settings'));
    });

    expect(updateWLEDSettings).toHaveBeenCalledWith(
      expect.objectContaining({ colour_suggested_return: '#336699', color_return: '#00FF66' }),
      expect.any(AbortSignal)
    );
  });

  it('saves the edited status-indicator colours', async () => {
    updateWLEDSettings.mockResolvedValue({ success: true });

    const { getByText, container } = render(WLEDSettingsPanel, {
      wledBrightness: 128,
      colorLocate: '#FFD500',
      colorReturn: '#00FF66',
      highlightDuration: 10,
      colorMissing: '#BF0000',
      colorOverride: '#BF5000',
    });

    // Change the missing-indicator hex via its text input
    const missingText = container
      .querySelector('input#color-missing')
      .closest('.color-input-group')
      .querySelector('input.color-text');
    fireEvent.input(missingText, { target: { value: '#FF0044' } });

    const saveButton = getByText('Save LED Settings');
    await act(async () => {
      await userEvent.click(saveButton);
    });

    expect(updateWLEDSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        color_missing: '#FF0044',
        color_override: '#BF5000',
        color_locate: '#FFD500',
      }),
      expect.any(AbortSignal)
    );
  });

  it('shows "Saving..." while saving', async () => {
    let resolvePromise;
    updateWLEDSettings.mockReturnValue(new Promise(resolve => {
      resolvePromise = () => resolve({ success: true });
    }));

    const { getByText, queryByText } = render(WLEDSettingsPanel, {
      wledBrightness: 128,
      colorLocate: '#FFAA00',
      colorReturn: '#00FF66',
      highlightDuration: 10,
    });

    const saveButton = getByText('Save LED Settings');
    await act(async () => {
      await userEvent.click(saveButton);
    });

    expect(getByText('Saving...')).toBeInTheDocument();

    resolvePromise();
    await waitFor(() => {
      expect(queryByText('Saving...')).toBeNull();
    });
  });

  it('shows success message after save', async () => {
    updateWLEDSettings.mockResolvedValue({ success: true });

    const { getByText } = render(WLEDSettingsPanel, {
      wledBrightness: 128,
      colorLocate: '#FFAA00',
      colorReturn: '#00FF66',
      highlightDuration: 10,
    });

    const saveButton = getByText('Save LED Settings');
    await act(async () => {
      await userEvent.click(saveButton);
    });

    await waitFor(() => {
      expect(getByText('Saved!')).toBeInTheDocument();
    });
  });

  it('disables save button while saving', async () => {
    let resolvePromise;
    updateWLEDSettings.mockReturnValue(new Promise(resolve => {
      resolvePromise = () => resolve({ success: true });
    }));

    const { getByText } = render(WLEDSettingsPanel, {
      wledBrightness: 128,
      colorLocate: '#FFAA00',
      colorReturn: '#00FF66',
      highlightDuration: 10,
    });

    const saveButton = getByText('Save LED Settings');
    await act(async () => {
      await userEvent.click(saveButton);
    });

    expect(saveButton).toBeDisabled();

    resolvePromise();
  });

  it('updates brightness slider value', async () => {
    const { container } = render(WLEDSettingsPanel, {
      wledBrightness: 128,
      colorLocate: '#FFAA00',
      colorReturn: '#00FF66',
      highlightDuration: 10,
    });

    const slider = container.querySelector('#brightness');
    // Range inputs need fireEvent.input, not userEvent.type()
    await act(async () => {
      await fireEvent.input(slider, { target: { value: 200 } });
    });

    expect(slider.value).toBe('200');
  });

  it('updates highlight duration slider value', async () => {
    const { getByText, container } = render(WLEDSettingsPanel, {
      wledBrightness: 128,
      colorLocate: '#FFAA00',
      colorReturn: '#00FF66',
      highlightDuration: 10,
    });

    const slider = container.querySelector('#highlight-duration');
    await act(async () => {
      await fireEvent.input(slider, { target: { value: 30 } });
    });

    expect(getByText(/Highlight Duration: 30s/)).toBeInTheDocument();
  });

  it('handles save failure without crashing', async () => {
    updateWLEDSettings.mockRejectedValue(new Error('Network error'));

    const { getByText } = render(WLEDSettingsPanel, {
      wledBrightness: 128,
      colorLocate: '#FFAA00',
      colorReturn: '#00FF66',
      highlightDuration: 10,
    });

    window.alert = vi.fn();

    const saveButton = getByText('Save LED Settings');
    await act(async () => {
      await userEvent.click(saveButton);
    });

    expect(true).toBe(true); // Should not throw
  });

  it('renders range labels for brightness', () => {
    const { container } = render(WLEDSettingsPanel, {
      wledBrightness: 128,
      colorLocate: '#FFAA00',
      colorReturn: '#00FF66',
      highlightDuration: 10,
    });

    const labels = container.querySelectorAll('.range-labels span');
    expect(labels.length).toBeGreaterThanOrEqual(3);
  });

  it('renders color text input alongside picker', () => {
    const { container } = render(WLEDSettingsPanel, {
      wledBrightness: 128,
      colorLocate: '#FFAA00',
      colorReturn: '#00FF66',
      highlightDuration: 10,
    });

    // One text input per colour picker (locate, return, suggestion, + two status indicators)
    const textInputs = container.querySelectorAll('.color-text');
    expect(textInputs).toHaveLength(5);
  });
});
