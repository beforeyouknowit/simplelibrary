// Shared container-location ("A-3") formatting + validation.
//
// The same label grammar is used by every location entry field in the app —
// BookModal (Edit Book) and LocationSuggestionModal ("Store This Book") — so
// both call these helpers instead of keeping private copies.

// 1-4 uppercase letters, hyphen, 1-2 digits (max 8 chars: LLLL-DD). The
// 1-2 letter part covers the A-Z / AA-ZZ shelf-letter scaffold; the 3-4
// letter part admits the demo shelf's "DEMO-1".."DEMO-4" labels.
// The letters must still resolve to a real container (backend check), so the
// widening cannot fabricate locations.
const LOCATION_REGEX = /^[A-Z]{1,4}-\d{1,2}$/i;

/**
 * Auto-format a raw location input value:
 *  - letters are uppercased
 *  - a hyphen is inserted when a digit is typed right after the letters
 *  - letters are restricted to the part before the hyphen (max 4)
 *  - digits are restricted to the part after the hyphen (max 2)
 *  - the whole value is capped at 8 characters (LLLL-DD)
 */
export function formatLocationInput(raw) {
  let val = String(raw ?? '');

  // Auto-uppercase letters
  val = val.replace(/[a-z]/g, (c) => c.toUpperCase());

  // Auto-insert hyphen after letters when the user typed a digit following
  // the letters without a hyphen (e.g. "A1" -> "A-1")
  const match = val.match(/^([A-Z]+)(\d)$/);
  if (match && !val.includes('-')) {
    val = match[1] + '-' + match[2];
  }

  // Enforce max length (8 chars: LLLL-DD)
  if (val.length > 8) {
    val = val.slice(0, 8);
  }

  // Only letters before the hyphen, digits after
  if (val.includes('-')) {
    const parts = val.split('-');
    parts[0] = parts[0].replace(/[^A-Z]/g, '').slice(0, 4); // letters only, max 4
    if (parts.length > 1) {
      parts[1] = parts[1].replace(/[^\d]/g, '').slice(0, 2); // digits only, max 2
    }
    val = parts[0] + (parts.length > 1 ? '-' + parts[1] : '');
  } else {
    // Before the hyphen is added, only allow letters
    val = val.replace(/[^A-Z]/g, '').slice(0, 4);
  }

  return val;
}

/**
 * Validate a location label. Empty is allowed (the caller decides whether a
 * location is required); a present label must be 1-4 letters, hyphen, 1-2
 * digits (case-insensitive — inputs are auto-uppercased as they type).
 */
export function isValidLocationLabel(val) {
  if (!val) return true;
  return LOCATION_REGEX.test(val.trim());
}
