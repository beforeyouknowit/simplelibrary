// HID barcode scanner detection + ISBN helpers.
//
// USB barcode scanners are "keyboard wedges": they type very rapidly
// (typically 1-10ms between keys) and finish with Enter, whereas human
// typing is 80-200ms between keystrokes. The detector below buffers
// digit/X keypresses, measures inter-key timing, and reports a scan
// only when the buffer looks scanner-like AND contains a valid ISBN-10
// or ISBN-13.
//
// The detector is UI-agnostic: App.svelte starts one for the whole app
// and re-dispatches scans as a `barcode-scanned` window CustomEvent
// (detail = the cleaned barcode string). Pages and the Edit Book modal
// listen for that event and decide what to do with it.

export const SCANNER_MAX_INTER_KEY_MS = 50;  // max avg inter-key delay for scanner input
export const SCANNER_MIN_CHARS = 10;         // minimum buffer length to consider a scan
export const HUMAN_TYPING_TIMEOUT_MS = 300;  // reset the buffer after this idle gap

// --- ISBN helpers ---------------------------------------------------------

// ISBN-13 check digit: alternating weights 1 and 3, sum % 10 === 0
export function isValidISBN13(isbn) {
  if (!/^\d{13}$/.test(isbn)) return false;
  let sum = 0;
  for (let i = 0; i < 13; i++) {
    sum += parseInt(isbn[i], 10) * (i % 2 === 0 ? 1 : 3);
  }
  return sum % 10 === 0;
}

// ISBN-10 check digit: weights 1..10, sum % 11 === 0 (X = 10 in last place)
export function isValidISBN10(isbn) {
  if (!/^\d{9}[\dXx]$/.test(isbn)) return false;
  let sum = 0;
  for (let i = 0; i < 9; i++) {
    sum += parseInt(isbn[i], 10) * (i + 1);
  }
  const last = isbn[9].toUpperCase();
  sum += (last === 'X' ? 10 : parseInt(last, 10)) * 10;
  return sum % 11 === 0;
}

// Standard 978-prefix conversion of a valid ISBN-10 to ISBN-13.
// Returns null when the input is not a valid ISBN-10.
export function convertISBN10to13(isbn10) {
  if (!isValidISBN10(isbn10)) return null;
  const prefix = '978' + isbn10.slice(0, 9).toUpperCase();
  let sum = 0;
  for (let i = 0; i < 12; i++) {
    sum += parseInt(prefix[i], 10) * (i % 2 === 0 ? 1 : 3);
  }
  return prefix + String((10 - (sum % 10)) % 10);
}

// Sanitize a raw scan/typing buffer: uppercase, keep digits + X. Only a
// trailing X (the ISBN-10 check digit) may survive — every other X is
// dropped.
export function cleanBarcode(raw) {
  let s = String(raw).toUpperCase().replace(/[^0-9X]/g, '');
  if (s.length === 0) return '';
  if (s[s.length - 1] === 'X') {
    s = s.slice(0, -1).replace(/X/g, '') + 'X';
  } else {
    s = s.replace(/X/g, '');
  }
  return s;
}

// A scannable code is a valid ISBN-13 or a valid ISBN-10 (X allowed).
export function isScannableCode(code) {
  return (/^\d{13}$/.test(code) && isValidISBN13(code)) ||
         (/^\d{9}[\dX]$/.test(code) && isValidISBN10(code));
}

// --- Scanner detector ------------------------------------------------------

/**
 * Create a scanner detector.
 *
 * @param {object} opts
 * @param {(code: string) => void} opts.onScan - called with the cleaned,
 *   validated barcode (ISBN-13 or ISBN-10) when Enter completes a scan.
 * @param {() => void} [opts.onActivity] - called while scanner-like keys
 *   are arriving (for UI indicators such as "Scanner active").
 * @returns {{ start: () => void, stop: () => void }}
 */
export function createScannerDetector({ onScan, onActivity } = {}) {
  let buffer = '';
  let keyTimes = [];
  let lastKeyTime = 0;
  let resetTimer = null;
  let started = false;

  function isLikelyScanner() {
    if (keyTimes.length === 0) return false;
    const avg = keyTimes.reduce((a, b) => a + b, 0) / keyTimes.length;
    return avg <= SCANNER_MAX_INTER_KEY_MS;
  }

  function resetBuffer() {
    buffer = '';
    keyTimes = [];
    lastKeyTime = 0;
    if (resetTimer) {
      clearTimeout(resetTimer);
      resetTimer = null;
    }
  }

  function handleKeyDown(event) {
    // Submission: Enter with a scanner-like buffer
    if (event.key === 'Enter') {
      if (buffer.length >= SCANNER_MIN_CHARS && isLikelyScanner()) {
        const cleaned = cleanBarcode(buffer);
        if (isScannableCode(cleaned)) {
          // Swallow the Enter so it never submits a focused form/input
          event.preventDefault();
          onActivity?.();
          onScan?.(cleaned);
        }
      }
      resetBuffer();
      return;
    }

    // Manual correction of the in-flight buffer
    if (event.key === 'Backspace') {
      if (buffer.length > 0) {
        buffer = buffer.slice(0, -1);
        keyTimes = keyTimes.slice(0, -1);
      }
      return;
    }

    // ISBN barcodes contain digits, plus X as an ISBN-10 check digit
    if (!/^[0-9Xx]$/.test(event.key)) {
      return;
    }

    const now = performance.now();

    // A long idle gap means a human started typing after a pause
    if (lastKeyTime > 0 && now - lastKeyTime > HUMAN_TYPING_TIMEOUT_MS) {
      resetBuffer();
    }
    if (lastKeyTime > 0) {
      keyTimes.push(now - lastKeyTime);
    }

    buffer += event.key;
    lastKeyTime = now;

    // Clear the buffer if no further keys arrive soon (human typing)
    if (resetTimer) clearTimeout(resetTimer);
    resetTimer = setTimeout(resetBuffer, HUMAN_TYPING_TIMEOUT_MS);

    // Once the buffer looks scanner-like, stop the characters from
    // polluting whatever input happens to have focus.
    if (buffer.length >= SCANNER_MIN_CHARS && isLikelyScanner()) {
      event.preventDefault();
      onActivity?.();
    }
  }

  return {
    start() {
      if (started) return;
      started = true;
      window.addEventListener('keydown', handleKeyDown);
    },
    stop() {
      if (!started) return;
      started = false;
      window.removeEventListener('keydown', handleKeyDown);
      resetBuffer();
    },
  };
}
