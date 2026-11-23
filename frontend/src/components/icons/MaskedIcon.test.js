import { describe, it, expect } from 'vitest';
import { render } from '@testing-library/svelte/svelte5';

import MaskedIcon from './MaskedIcon.svelte';

describe('MaskedIcon', () => {
  it('renders nothing without a name', () => {
    const { container } = render(MaskedIcon, {});
    expect(container.querySelector('.masked-icon')).toBeNull();
  });

  it('sizes the span via the real style attribute (regression: a shorthand that compiled to an inert "inlinestyle" attribute once made every glyph render 0×0)', () => {
    const { container } = render(MaskedIcon, { name: 'sun' });
    const span = container.querySelector('.masked-icon[data-icon="sun"]');
    expect(span).not.toBeNull();
    // The dimensions must land on the `style` property — a browser only maps
    // the attribute spelled `style`, so any other spelling is inert.
    expect(span.getAttribute('style')).toContain('width: 14px');
    expect(span.getAttribute('style')).toContain('height: 14px');
    expect(span.hasAttribute('inlinestyle')).toBe(false);
  });

  it('a number size becomes px; a suffixed length passes through', () => {
    const { container } = render(MaskedIcon, { name: 'check', size: 18 });
    expect(container.querySelector('.masked-icon').getAttribute('style')).toContain('width: 18px');

    const { container: em } = render(MaskedIcon, { name: 'close', size: '1em' });
    expect(em.querySelector('.masked-icon').getAttribute('style')).toContain('width: 1em');
  });

  it('an optional colorVar sets the token; without it the glyph inherits the parent colour', () => {
    const { container } = render(MaskedIcon, { name: 'sun', colorVar: '--color-text-heading' });
    expect(container.querySelector('.masked-icon').getAttribute('style')).toContain(
      'color: var(--color-text-heading);'
    );

    const { container: inherit } = render(MaskedIcon, { name: 'sun' });
    expect(inherit.querySelector('.masked-icon').getAttribute('style')).not.toContain('color:');
  });
});
