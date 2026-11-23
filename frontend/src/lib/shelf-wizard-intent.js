// Tiny cross-view signal: lets one view ask the Shelves view to open the Add
// Shelf wizard after navigation (e.g. the Check-In "no container found" state).
// A module-level flag survives the unmount/remount that happens between views,
// so the intent is delivered when the Shelves view mounts.

let pending = false;

// Mark that the Add Shelf wizard should open on the next Shelves mount.
export function requestShelfWizard() {
  pending = true;
}

// Returns (and clears) the pending intent. Call once from Shelves' onMount.
export function consumeShelfWizard() {
  const was = pending;
  pending = false;
  return was;
}
