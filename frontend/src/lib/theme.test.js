import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { THEME_KEY, resolveTheme, applyTheme, persistTheme } from './theme.js';

// The resolution order (saved choice → OS preference → dark) and the
// document-attribute application. jsdom has no matchMedia, which doubles
// as the "OS preference unavailable" case.
describe('theme — light/dark resolution', () => {
  beforeEach(() => {
    localStorage.clear();
    document.documentElement.removeAttribute('data-theme');
    vi.unstubAllGlobals();
  });

  afterEach(() => {
    localStorage.clear();
    document.documentElement.removeAttribute('data-theme');
    vi.unstubAllGlobals();
  });

  const osStub = (light) => ({
    matches: light,
    media: '(prefers-color-scheme: light)',
    addEventListener() {},
    removeEventListener() {},
  });

  it('honours an explicit saved choice (dark over a light OS)', () => {
    localStorage.setItem(THEME_KEY, 'dark');
    vi.stubGlobal('matchMedia', () => osStub(true));
    expect(resolveTheme()).toBe('dark');
  });

  it('honours an explicit saved choice (light over a dark OS)', () => {
    localStorage.setItem(THEME_KEY, 'light');
    vi.stubGlobal('matchMedia', () => osStub(false));
    expect(resolveTheme()).toBe('light');
  });

  it('falls back to the OS preference when nothing is saved', () => {
    vi.stubGlobal('matchMedia', () => osStub(true));
    expect(resolveTheme()).toBe('light');
    vi.stubGlobal('matchMedia', () => osStub(false));
    expect(resolveTheme()).toBe('dark');
  });

  it('ignores an unrecognised saved value', () => {
    localStorage.setItem(THEME_KEY, 'blue');
    expect(resolveTheme()).toBe('dark');
  });

  it('defaults to dark when the OS preference is unavailable', () => {
    // No matchMedia stub (jsdom default) — the guard must return dark.
    expect(resolveTheme()).toBe('dark');
  });

  it('applyTheme maps any non-light value to dark', () => {
    applyTheme('light');
    expect(document.documentElement.dataset.theme).toBe('light');
    applyTheme('dark');
    expect(document.documentElement.dataset.theme).toBe('dark');
    applyTheme('something-else');
    expect(document.documentElement.dataset.theme).toBe('dark');
  });

  it('persistTheme stores only the two known schemes', () => {
    persistTheme('light');
    expect(localStorage.getItem(THEME_KEY)).toBe('light');
    persistTheme('dark');
    expect(localStorage.getItem(THEME_KEY)).toBe('dark');
    persistTheme('something-else');
    expect(localStorage.getItem(THEME_KEY)).toBe('dark');
  });
});
