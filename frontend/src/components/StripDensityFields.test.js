import { describe, it, expect } from 'vitest';
import { render, fireEvent, waitFor } from '@testing-library/svelte/svelte5';
import StripDensityFields from './StripDensityFields.svelte';

describe('StripDensityFields', () => {
  // Type 30 (SK6812/WS2814 RGBW): the research table's typical density is
  // 60 LEDs/m, so 100 (a common packaging value, off-table for this type)
  // trips the soft stress warning.
  function renderFields(extra = {}) {
    return render(StripDensityFields, {
      ledsPerM: null,
      pxPerM: null,
      code: 30,
      era: 'modern',
      ratio: 3,
      dimmed: false,
      ...extra,
    });
  }

  it('offers the type-typical + common densities in the select, plus a [Custom…] entry', () => {
    const { container } = renderFields();
    const selects = container.querySelectorAll('.density-select');
    expect(selects).toHaveLength(2); // packaging LEDs/m + spec px/m
    const options = [...selects[0].querySelectorAll('option')].map((o) => o.textContent);
    expect(options[0]).toContain('infer');
    expect(options).toContain('60 LEDs/m'); // the type's typical
    expect(options).toContain('144 LEDs/m'); // the common list
    expect(options[options.length - 1]).toContain('Custom');
  });

  it('selecting [Custom…] reveals the numeric entry', async () => {
    const { container } = renderFields();
    const select = container.querySelector('.density-select');
    fireEvent.change(select, { target: { value: 'custom' } });
    // Svelte 5 flushes the resulting DOM update on a microtask.
    await waitFor(() => expect(container.querySelector('.density-custom')).not.toBeNull());
  });

  it('soft-warns an off-table packaging density with the user wording, and the warning acknowledges', async () => {
    const { container } = renderFields();
    const select = container.querySelector('.density-select');
    fireEvent.change(select, { target: { value: '100' } });

    const warning = await waitFor(() => {
      const el = container.querySelector('.density-warning');
      expect(el, 'the soft warning').not.toBeNull();
      return el;
    });
    expect(warning.textContent).toContain('Are you sure this is the correct number');
    expect(warning.textContent).toContain("manufacturer's documentation");

    fireEvent.click(container.querySelector('.density-warning-btn'));
    await waitFor(() => expect(container.querySelector('.density-warning')).toBeNull());
  });

  it('does NOT warn a density the type table lists', async () => {
    const { container } = renderFields();
    const select = container.querySelector('.density-select');
    fireEvent.change(select, { target: { value: '60' } }); // the table's typical
    await new Promise((r) => setTimeout(r, 0));
    expect(container.querySelector('.density-warning')).toBeNull();
  });

  it('renders dimmed (the 1:1 range-step presentation)', () => {
    const { container } = renderFields({ dimmed: true });
    expect(container.querySelector('.density-fields')).toHaveClass('dimmed');
  });
});
