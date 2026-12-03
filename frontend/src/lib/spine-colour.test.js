import { describe, it, expect, afterEach } from 'vitest';
import {
  activeColourScheme,
  hexToRgb,
  rgbToHex,
  rgbToHsb,
  hsbToRgb,
  adjustedSpineFill,
  neutralSpineFill,
  spinePalette,
  spineOutline,
  SPINE_OUTLINE_WIDTH,
  spineStatusFill,
  statusColoursFromSettings,
  heldStatusFill,
  statusBandGeometry,
  NEUTRAL_SPINE_FALLBACK,
} from './spine-colour.js';

afterEach(() => {
  document.documentElement.removeAttribute('data-theme');
});

describe('hexToRgb / rgbToHex', () => {
  it('parses 6-digit hex', () => {
    expect(hexToRgb('#a1b2c3')).toEqual({ r: 0xa1, g: 0xb2, b: 0xc3 });
  });

  it('parses 3-digit shorthand hex', () => {
    expect(hexToRgb('#abc')).toEqual({ r: 0xaa, g: 0xbb, b: 0xcc });
  });

  it('returns null for invalid input', () => {
    expect(hexToRgb('')).toBeNull();
    expect(hexToRgb('zzz')).toBeNull();
    expect(hexToRgb('#12345')).toBeNull();
    expect(hexToRgb(123456)).toBeNull();
  });

  it('round-trips through rgbToHex', () => {
    expect(rgbToHex(0xa1, 0xb2, 0xc3)).toBe('#a1b2c3');
    expect(rgbToHex(255, 0, 128)).toBe('#ff0080');
  });
});

describe('HSB conversion', () => {
  it('converts pure red', () => {
    expect(rgbToHsb({ r: 255, g: 0, b: 0 })).toEqual({ h: 0, s: 100, b: 100 });
  });

  it('converts neutral gray (zero saturation)', () => {
    const hsb = rgbToHsb({ r: 128, g: 128, b: 128 });
    expect(hsb.s).toBeCloseTo(0, 5);
    expect(hsb.b).toBeCloseTo((128 / 255) * 100, 1);
  });

  it('round-trips', () => {
    const hsb = rgbToHsb({ r: 200, g: 80, b: 40 });
    const back = hsbToRgb(hsb);
    expect(back.r).toBeCloseTo(200, 0);
    expect(back.g).toBeCloseTo(80, 0);
    expect(back.b).toBeCloseTo(40, 0);
  });
});

describe('adjustedSpineFill', () => {
  it('applies the light-scheme multiplier (B=50 → 80)', () => {
    // #808080: B ≈ 50.2, S = 0 → B×1.66 = 83.3 → rounded to 80
    const out = adjustedSpineFill('#808080', 'light');
    expect(out.b).toBe(80);
    expect(out.hex).toBe('#cccccc'); // 80% of 255 = 204
  });

  it('applies the dark-scheme multiplier (B=50 → 30)', () => {
    // B×0.6 = 30.1 → rounded to 30 → 30% of 255 = 76.5 → 77 = 0x4d
    const out = adjustedSpineFill('#808080', 'dark');
    expect(out.b).toBe(30);
    expect(out.hex).toBe('#4d4d4d');
  });

  it('clamps to 100 when the light multiplier exceeds it', () => {
    // #b2b2b2: B ≈ 69.8 → ×1.66 = 115.9 → rounds to 120 → clamped to 100
    const out = adjustedSpineFill('#b2b2b2', 'light');
    expect(out.b).toBe(100);
    expect(out.hex).toBe('#ffffff'); // S=0 with B=100 → all channels maxed
  });

  it('preserves hue and saturation', () => {
    // Pure red: S=100, B=100 → dark: B=60 → #990000
    const out = adjustedSpineFill('#ff0000', 'dark');
    expect(out.hex).toBe('#990000');
  });

  it('returns null for invalid colours', () => {
    expect(adjustedSpineFill('', 'dark')).toBeNull();
    expect(adjustedSpineFill('not-a-colour', 'dark')).toBeNull();
  });
});

describe('activeColourScheme', () => {
  it('defaults to dark when no data-theme is set', () => {
    expect(activeColourScheme()).toBe('dark');
  });

  it('reads the light theme from the document element', () => {
    document.documentElement.setAttribute('data-theme', 'light');
    expect(activeColourScheme()).toBe('light');
  });

  it('treats any other value as dark', () => {
    document.documentElement.setAttribute('data-theme', 'midnight');
    expect(activeColourScheme()).toBe('dark');
  });
});

describe('neutralSpineFill', () => {
  it('falls back to the constant when the token is not resolvable (jsdom)', () => {
    expect(neutralSpineFill()).toBe(NEUTRAL_SPINE_FALLBACK);
  });
});

describe('spinePalette', () => {
  it('uses the neutral gray + white text when the book has no spine colour', () => {
    const pal = spinePalette({ book_uuid: 'x', title: 'T' }, 'dark');
    expect(pal.isNeutral).toBe(true);
    expect(pal.fill).toBe(NEUTRAL_SPINE_FALLBACK);
    expect(pal.textFill).toBe('#ffffff');
  });

  it('uses the neutral gray for invalid spine colours', () => {
    const pal = spinePalette({ book_uuid: 'x', spine_colour: 'zzz' }, 'dark');
    expect(pal.isNeutral).toBe(true);
    expect(pal.textFill).toBe('#ffffff');
  });

  it('white text on dark-scheme fills', () => {
    const pal = spinePalette({ book_uuid: 'x', spine_colour: '#808080' }, 'dark');
    expect(pal.isNeutral).toBe(false);
    expect(pal.fill).toBe('#4d4d4d');
    expect(pal.textFill).toBe('#ffffff');
  });

  it('black text on light-scheme fills', () => {
    const pal = spinePalette({ book_uuid: 'x', spine_colour: '#808080' }, 'light');
    expect(pal.fill).toBe('#cccccc');
    expect(pal.textFill).toBe('#000000');
  });

  it('keeps white text on very dark fills in the light scheme (legibility guard)', () => {
    // #1a1a1a: B ≈ 10.2 → ×1.66 = 16.9 → rounds to 20 (< 40 threshold) → white text
    const pal = spinePalette({ book_uuid: 'x', spine_colour: '#1a1a1a' }, 'light');
    expect(pal.fill).toBe('#333333'); // 20% of 255 = 51 = 0x33
    expect(pal.textFill).toBe('#ffffff');
  });

  it('never uses black text on the neutral gray', () => {
    const pal = spinePalette(null, 'light');
    expect(pal.textFill).toBe('#ffffff');
  });
});

describe('statusColoursFromSettings', () => {
  it('resolves all five colours from the WLED settings (the held split, ticket 74)', () => {
    const c = statusColoursFromSettings({
      color_locate: '#123456',
      color_missing: '#654321',
      color_override: '#abcdef',
      color_return: '#001122',
      colour_suggested_return: '#220011',
    });
    expect(c).toEqual({
      locating: '#123456',
      missing: '#654321',
      override: '#abcdef',
      heldReturn: '#001122',
      heldSuggestion: '#220011',
    });
  });

  it('falls back to the hard-coded mirrors for missing values (jsdom)', () => {
    // No stylesheet in jsdom → tokens unresolved → constant mirrors.
    // An old backend's response carries no suggestion field — that token
    // mirrors the same default, so the suggestion flow is unchanged.
    const c = statusColoursFromSettings({});
    expect(c.locating).toBe('#FFD500');
    expect(c.missing).toBe('#BF0000');
    expect(c.override).toBe('#BF5000');
    expect(c.heldReturn).toBe('#00FF66');
    expect(c.heldSuggestion).toBe('#00FF66');
  });

  it('handles a null/undefined settings object', () => {
    expect(statusColoursFromSettings(null).missing).toBe('#BF0000');
    expect(statusColoursFromSettings(undefined).locating).toBe('#FFD500');
  });
});

describe('heldStatusFill (ticket 74)', () => {
  it('resolves the context\'s colour, defaulting to return', () => {
    const c = statusColoursFromSettings({ color_return: '#001122', colour_suggested_return: '#220011' });
    expect(heldStatusFill(c, 'suggestion')).toBe('#220011');
    expect(heldStatusFill(c, 'return')).toBe('#001122');
    // Absent / unknown contexts are the pre-split behaviour (return).
    expect(heldStatusFill(c, undefined)).toBe('#001122');
    expect(heldStatusFill(c, 'something-else')).toBe('#001122');
    // A null colour object falls back to the tokens (both mirror #00FF66).
    expect(heldStatusFill(null, 'suggestion')).toBe('#00FF66');
  });
});

describe('spineStatusFill', () => {
  const book = { book_uuid: 'b1', title: 'T' };

  it('returns null for a clean book', () => {
    expect(spineStatusFill({ ...book, is_checked_in: true })).toBeNull();
    expect(spineStatusFill(null)).toBeNull();
  });

  it('missing > override priority for static states', () => {
    expect(spineStatusFill({ ...book, is_missing: true, fit_override: true })).toBe('#BF0000');
    expect(spineStatusFill({ ...book, fit_override: true })).toBe('#BF5000');
  });

  it('locating wins over static states when the animation is active', () => {
    expect(spineStatusFill({ ...book, is_missing: true, fit_override: true }, true)).toBe('#FFD500');
  });

  it('prefers DB-supplied colours over the CSS-token fallbacks', () => {
    const colours = { locating: '#111111', missing: '#222222', override: '#333333' };
    expect(spineStatusFill({ ...book, is_missing: true }, false, colours)).toBe('#222222');
    expect(spineStatusFill({ ...book, fit_override: true }, false, colours)).toBe('#333333');
    expect(spineStatusFill({ ...book, fit_override: true }, true, colours)).toBe('#111111');
  });

  it('uses token fallbacks for keys absent from the supplied colours', () => {
    const colours = { missing: '#222222' };
    expect(spineStatusFill({ ...book, fit_override: true }, false, colours)).toBe('#BF5000');
  });
});

describe('statusBandGeometry', () => {
  it('centres a 14px indicator with 3px insets in a 20px band', () => {
    const g = statusBandGeometry(100, 200);
    expect(g).toEqual({ x: 3, y: 200 - 3 - 14, width: 100 - 6, height: 14, cornerRadius: 3 });
  });

  it('returns null for spines too short to host the band', () => {
    expect(statusBandGeometry(10, 25)).toBeNull();
    expect(statusBandGeometry(10, 100)).not.toBeNull();
  });

  it('scales the inset down for very thin spines (never inverts)', () => {
    const g = statusBandGeometry(4, 100); // inset capped at w/2 = 2
    expect(g.x).toBe(2);
    expect(g.width).toBe(1);
    expect(g.cornerRadius).toBe(0.5);
  });
});

describe('spineOutline', () => {
  it('uses a constant 0.5px, non-scaling stroke', () => {
    const o = spineOutline('light');
    expect(o.strokeWidth).toBe(SPINE_OUTLINE_WIDTH);
    expect(o.strokeWidth).toBe(0.5);
    expect(o.strokeScaleEnabled).toBe(false);
  });

  it('is a dark low-alpha stroke in the light scheme', () => {
    expect(spineOutline('light').stroke).toBe('rgba(15, 23, 42, 0.45)');
  });

  it('is a light low-alpha stroke in the dark scheme', () => {
    expect(spineOutline('dark').stroke).toBe('rgba(255, 255, 255, 0.25)');
  });

  it('defaults to the active colour scheme', () => {
    document.documentElement.dataset.theme = 'light';
    expect(spineOutline().stroke).toBe('rgba(15, 23, 42, 0.45)');
    document.documentElement.dataset.theme = 'dark';
    expect(spineOutline().stroke).toBe('rgba(255, 255, 255, 0.25)');
  });
});
