import { writable } from 'svelte/store';

// Connection status (WebSocket to backend)
export const connected = writable(false);

// Library statistics (updated via WebSocket)
export const stats = writable({
  total_books: 0,
  checked_out: 0,
  checked_in: 0,
  missing: 0,
  inbox_count: 0,
  total_shelves: 0,
  total_containers: 0,
});

// Current book being viewed/edited
export const currentBook = writable(null);

// LED highlight state
export const ledHighlight = writable(null);

// Live WLED controller connection status (controller_uuid → boolean), kept
// up to date by App from the backend's wled_controller_status channel (initial
// fetch + WebSocket broadcasts). The database `connected` flag is only written
// on discovery/import; this store is the source of truth for the UI.
export const wledControllerStatus = writable({});

// Whether an Add Book modal is open *anywhere* (any page's instance, or the
// App-level one opened from the scan prompt). The app-level scan router
// (App.svelte) skips its prompt while this is true: an open Add modal owns
// the scan and shows its own "already in your library" alert.
export const addModalOpen = writable(false);

// Whether a ReturnConfirmationModal ("It's back" for a missing book) is open
// and awaiting its scan. The app-level scan router (App.svelte) skips its
// prompt while this is true: the modal owns the scan. (Listener registration
// order on `window` cannot guarantee the modal runs before App — it mounts
// after the app booted — so the store is the reliable signal.)
export const returnConfirmOpen = writable(false);

// Active colour scheme ('dark' | 'light'). App seeds it from the resolved
// theme (lib/theme.js) and applies it to <html data-theme> on change — the
// Konva canvases read it to re-render their JS-side colours on a flip
// (CSS-only views re-theme automatically via the palette tokens).
export const theme = writable('dark');
