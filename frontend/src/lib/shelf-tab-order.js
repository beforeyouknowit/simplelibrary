// Shelf tab order overlay.
//
// The Go server owns the CANONICAL shelf-tab sequence: the demo shelf first
// (only if present), then A->Z by letter, re-sequenced at boot and after
// every shelf create/update/delete/import. The API returns shelves in that
// order — the database is the source of truth, cross-device.
//
// A user's drag-rearrangement of the tabs in the Shelves canvas toolbar is a
// PRESENTATION-ONLY override stored in this browser's LocalStorage, layered
// on top of the canonical order. It is never sent to the server, and it
// resets (to the canonical order) whenever the user reboots the Go server.

export const TAB_ORDER_STORAGE_KEY = 'shelves.tab.order.v1';

// The demo shelf's frontend convention (the backend identifies it by its
// fixed UUID): it is pinned to the far left of the tab row and can never be
// dragged.
export function isDemoShelf(shelf) {
  return shelf?.letter === 'DEMO';
}

// The saved movable-shelf sequence (an array of shelf UUIDs), or [] when
// nothing is stored. Corrupt / malformed values degrade to [].
export function readSavedTabOrder() {
  try {
    const raw = localStorage.getItem(TAB_ORDER_STORAGE_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    return Array.isArray(parsed) ? parsed.filter((u) => typeof u === 'string') : [];
  } catch {
    return [];
  }
}

export function writeSavedTabOrder(uuids) {
  try {
    localStorage.setItem(TAB_ORDER_STORAGE_KEY, JSON.stringify(uuids));
  } catch {
    // Storage unavailable (private mode) — the arrangement just won't persist.
  }
}

export function clearSavedTabOrder() {
  try {
    localStorage.removeItem(TAB_ORDER_STORAGE_KEY);
  } catch {
    // Ignore — nothing to clear in a storage-less environment.
  }
}

// Apply the saved overlay to the API-provided shelves (canonical order):
//  - the demo shelf (if present) is always first and can never move;
//  - the other shelves follow the saved order, but only those that still
//    exist (deleted shelves' UUIDs are dropped — the overlay self-heals);
//  - shelves absent from the saved order (newly created) append in the
//    canonical order they arrived in.
// An empty saved order returns the input order unchanged.
export function applyTabOrder(shelves, savedOrder = []) {
  if (!savedOrder.length) return [...shelves];

  const byUUID = new Map(shelves.map((s) => [s.shelf_uuid, s]));
  const result = [];
  const seen = new Set();

  for (const shelf of shelves) {
    if (isDemoShelf(shelf)) {
      result.push(shelf);
      seen.add(shelf.shelf_uuid);
    }
  }
  for (const uuid of savedOrder) {
    if (seen.has(uuid)) continue;
    const shelf = byUUID.get(uuid);
    if (!shelf || isDemoShelf(shelf)) continue; // deleted or pinned
    result.push(shelf);
    seen.add(uuid);
  }
  for (const shelf of shelves) {
    if (!seen.has(shelf.shelf_uuid)) result.push(shelf);
  }
  return result;
}
