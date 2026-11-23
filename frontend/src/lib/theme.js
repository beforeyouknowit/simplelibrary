// Theme (light / dark) resolution + application.
//
// The active colour scheme lives in <html data-theme="light"|"dark">: the two
// palettes in colour-schemes.css select on it (CSS side), and the canvas
// colour helpers (spine-colour.js / shelf-colour.js) read the same attribute
// (JS side). This module is the single place for the resolution rules:
//
//   1. an explicit saved choice (localStorage — written only by the toggle)
//   2. the OS preference (prefers-color-scheme)
//   3. dark (the app's design baseline)
//
// main.js applies the resolution before the app mounts (no flash of the
// wrong palette); App applies it again whenever the user flips the toggle.

export const THEME_KEY = 'theme';

// Resolve the scheme the app should run in. Safe in non-browser
// environments (unit tests) — always returns "dark" there.
export function resolveTheme() {
  try {
    const saved = localStorage.getItem(THEME_KEY);
    if (saved === 'light' || saved === 'dark') return saved;
  } catch {
    // localStorage unavailable (private browsing, ...) — fall through to the OS.
  }
  try {
    if (
      typeof window !== 'undefined' &&
      window.matchMedia &&
      window.matchMedia('(prefers-color-scheme: light)').matches
    ) {
      return 'light';
    }
  } catch {
    // Non-browser / no matchMedia — fall through.
  }
  return 'dark';
}

// Apply a scheme to the document root (the attribute every colour consumer
// reads). Anything but "light" renders as "dark" (the default theme).
export function applyTheme(theme) {
  document.documentElement.dataset.theme = theme === 'light' ? 'light' : 'dark';
}

// Persist an explicit user choice. The sidebar toggle is the only caller —
// the OS-followed default is deliberately NOT persisted, so a user who never
// touches the toggle keeps following their OS.
export function persistTheme(theme) {
  localStorage.setItem(THEME_KEY, theme === 'light' ? 'light' : 'dark');
}
