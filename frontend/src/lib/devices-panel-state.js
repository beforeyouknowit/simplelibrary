// Expanded/collapsed state of the "Discovered WLED Controllers" accordion
// (Settings → Network Discovery & WLED Controllers).
//
// The panel's main job is adopting a controller, so it defaults to OPEN; the
// user's deliberate choice then wins across reloads. Follows the theme.js
// convention: the saved value is written only by the toggle (a user who
// never touches the header keeps the default), and an unavailable storage
// falls back to that same default rather than crashing.
//
// Note: the accordion's open state is owned by the Settings view — this
// module is its persistence backend. The child panel only dispatches.

export const DEVICES_PANEL_OPEN_KEY = 'devicesPanelOpen';

// The saved choice, or the default (open) when nothing is saved, the saved
// value is unrecognised, or storage is unavailable.
export function readDevicesPanelOpen() {
  try {
    const saved = localStorage.getItem(DEVICES_PANEL_OPEN_KEY);
    if (saved === 'true' || saved === 'false') return saved === 'true';
  } catch {
    // localStorage unavailable (private browsing, ...) — fall through.
  }
  return true;
}

// Persist the user's choice. The accordion toggle is the only caller — the
// default is deliberately never written.
export function persistDevicesPanelOpen(open) {
  try {
    localStorage.setItem(DEVICES_PANEL_OPEN_KEY, String(!!open));
  } catch {
    // localStorage unavailable — the choice simply won't survive a reload.
  }
}
