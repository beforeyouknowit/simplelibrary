import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import {
  isValidISBN13,
  isValidISBN10,
  convertISBN10to13,
  cleanBarcode,
  isScannableCode,
  createScannerDetector,
} from './barcode-scanner.js';

function key(k) {
  const ev = new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true });
  window.dispatchEvent(ev);
  return ev;
}

describe('ISBN helpers', () => {
  it('accepts a valid ISBN-13 and rejects a bad check digit', () => {
    expect(isValidISBN13('9780307887917')).toBe(true);
    expect(isValidISBN13('9780307887918')).toBe(false);
    expect(isValidISBN13('123')).toBe(false);
  });

  it('accepts valid ISBN-10s (digit and X check digits)', () => {
    expect(isValidISBN10('0131103628')).toBe(true); // K&R C
    expect(isValidISBN10('080442957X')).toBe(true);
    expect(isValidISBN10('0804429571')).toBe(false);
  });

  it('converts ISBN-10 to ISBN-13 with the 978 prefix and a valid check digit', () => {
    expect(convertISBN10to13('0131103628')).toBe('9780131103627');
    const conv = convertISBN10to13('080442957X');
    expect(conv).toMatch(/^\d{13}$/);
    expect(isValidISBN13(conv)).toBe(true);
    expect(convertISBN10to13('1234567890')).toBeNull(); // bad check digit
  });

  it('cleanBarcode keeps digits and only a trailing X', () => {
    expect(cleanBarcode('978-0-307-88791-7')).toBe('9780307887917');
    expect(cleanBarcode('0804x42957X')).toBe('080442957X'); // interior X dropped
    expect(cleanBarcode('abc')).toBe('');
  });

  it('isScannableCode accepts valid ISBN-13/10 only', () => {
    expect(isScannableCode('9780307887917')).toBe(true);
    expect(isScannableCode('080442957X')).toBe(true);
    expect(isScannableCode('9780307887918')).toBe(false);
    expect(isScannableCode('12345')).toBe(false);
  });
});

describe('createScannerDetector', () => {
  let now = 0;
  let detector;

  beforeEach(() => {
    vi.useFakeTimers();
    now = 0;
    vi.spyOn(performance, 'now').mockImplementation(() => now);
  });

  afterEach(() => {
    detector?.stop();
    vi.restoreAllMocks();
  });

  function type(code, interKeyMs = 5) {
    for (const ch of code) {
      now += interKeyMs;
      key(ch);
    }
    now += interKeyMs;
    key('Enter');
  }

  it('reports a rapid 13-digit scan ending in Enter', () => {
    const onScan = vi.fn();
    detector = createScannerDetector({ onScan });
    detector.start();
    type('9780307887917');
    expect(onScan).toHaveBeenCalledTimes(1);
    expect(onScan).toHaveBeenCalledWith('9780307887917');
  });

  it('reports a rapid ISBN-10 scan with a trailing X', () => {
    const onScan = vi.fn();
    detector = createScannerDetector({ onScan });
    detector.start();
    type('080442957X');
    expect(onScan).toHaveBeenCalledWith('080442957X');
  });

  it('ignores slow (human-speed) typing', () => {
    const onScan = vi.fn();
    detector = createScannerDetector({ onScan });
    detector.start();
    type('9780307887917', 120);
    expect(onScan).not.toHaveBeenCalled();
  });

  it('ignores a rapid scan with an invalid check digit', () => {
    const onScan = vi.fn();
    detector = createScannerDetector({ onScan });
    detector.start();
    type('9780307887918');
    expect(onScan).not.toHaveBeenCalled();
  });

  it('ignores buffers shorter than the minimum length', () => {
    const onScan = vi.fn();
    detector = createScannerDetector({ onScan });
    detector.start();
    type('12345');
    expect(onScan).not.toHaveBeenCalled();
  });

  it('calls onActivity while scanner-like keys arrive', () => {
    const onScan = vi.fn();
    const onActivity = vi.fn();
    detector = createScannerDetector({ onScan, onActivity });
    detector.start();
    type('9780307887917');
    expect(onActivity).toHaveBeenCalled();
  });

  it('stop() detaches the keydown listener', () => {
    const onScan = vi.fn();
    detector = createScannerDetector({ onScan });
    detector.start();
    detector.stop();
    type('9780307887917');
    expect(onScan).not.toHaveBeenCalled();
  });
});
