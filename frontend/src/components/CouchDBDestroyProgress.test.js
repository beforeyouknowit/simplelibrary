// CouchDBDestroyProgress — the staged-destroy progress block: hidden before
// the first step, then a label (with step count) + a bar; an error replaces
// the label.
import { describe, it, expect } from 'vitest';
import { render } from '@testing-library/svelte/svelte5';

import CouchDBDestroyProgress from './CouchDBDestroyProgress.svelte';

describe('CouchDBDestroyProgress', () => {
  it('renders nothing before any step has started', () => {
    const { container } = render(CouchDBDestroyProgress);
    expect(container.querySelector('.destroy-progress')).toBeNull();
  });

  it('shows the step label, count, and a matching bar width', () => {
    const { container } = render(CouchDBDestroyProgress, {
      active: true,
      step: 3,
      stepCount: 12,
      label: 'Dropping the Books database',
    });
    const label = container.querySelector('.destroy-progress-label');
    expect(label.textContent).toContain('Dropping the Books database');
    expect(label.textContent).toContain('(3/12)');
    const fill = container.querySelector('.destroy-progress-fill');
    expect(fill).not.toBeNull();
    expect(fill.style.width).toBe('25%');
  });

  it('replaces the label with the error when the job failed', () => {
    const { container } = render(CouchDBDestroyProgress, {
      step: 4,
      stepCount: 12,
      label: 'Dropping the Users database',
      error: 'couchdb unreachable',
    });
    expect(container.querySelector('.destroy-progress-error').textContent).toContain('couchdb unreachable');
  });
});
