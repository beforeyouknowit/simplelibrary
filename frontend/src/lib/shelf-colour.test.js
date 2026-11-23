import { describe, it, expect } from 'vitest';
import {
  DEFAULT_SHELF_COLOUR,
  LUMINANCE_THRESHOLD,
  DARK_SHELF_LIGHTEN_POINTS,
  LIGHT_SHELF_BRIGHTNESS_FRACTION,
  hexLuminance,
  shelfSlotColour,
  slotLabelFill,
  shelfOutlineStroke,
} from './shelf-colour.js';
import { hexToRgb, rgbToHsb, hsbToRgb, rgbToHex } from './spine-colour.js';

const toB = (hex) => rgbToHsb(hexToRgb(hex)).b;

describe('hexLuminance', () => {
  it('is 0 for black and 1 for white', () => {
    expect(hexLuminance('#000000')).toBe(0);
    expect(hexLuminance('#ffffff')).toBeCloseTo(1, 5);
  });

  it('falls back to 1 (light) for unparseable input', () => {
    expect(hexLuminance('not-a-colour')).toBe(1);
    expect(hexLuminance(null)).toBe(1);
  });
});

describe('shelfSlotColour', () => {
  it('lightens slots on a dark shelf by the absolute point shift', () => {
    const slot = shelfSlotColour('#101010'); // near-black ("Black Kallax")
    const b = toB(slot);
    const source = toB('#101010');
    // One 8-bit round-trip can shift a channel by up to 0.39 brightness
    // points, so allow ±0.5.
    expect(b).toBeCloseTo(Math.min(100, source + DARK_SHELF_LIGHTEN_POINTS), 0);
    expect(b).toBeGreaterThan(source);
  });

  it('clamps the lightened brightness at 100', () => {
    // Saturated green: luminance just under the threshold (dark) but
    // brightness ~75, so the +30 shift must clamp at 100.
    const slot = shelfSlotColour('#00c000');
    expect(toB(slot)).toBe(100);
  });

  it('dims slots on a light shelf proportionally (80% of brightness)', () => {
    const slot = shelfSlotColour('#ffffff');
    expect(toB(slot)).toBeCloseTo(100 * LIGHT_SHELF_BRIGHTNESS_FRACTION, 1);
  });

  it('preserves hue and saturation', () => {
    const source = rgbToHsb(hexToRgb('#0050a0')); // saturated dark blue
    const slot = rgbToHsb(hexToRgb(shelfSlotColour('#0050a0')));
    // One 8-bit round-trip shifts hue ~0.1-0.2°; allow ±0.5.
    expect(slot.h).toBeCloseTo(source.h, 0);
    expect(slot.s).toBeCloseTo(source.s, 0);
  });

  it('falls back to the default shelf colour for invalid input', () => {
    const slot = shelfSlotColour(undefined);
    const expected = rgbToHsb(hexToRgb(DEFAULT_SHELF_COLOUR));
    const got = rgbToHsb(hexToRgb(slot));
    expect(got.b).toBeCloseTo(expected.b * LIGHT_SHELF_BRIGHTNESS_FRACTION, 1);
  });
});

describe('slotLabelFill', () => {
  it('uses light text on dark slots and dark text on light slots', () => {
    expect(hexLuminance(shelfSlotColour('#000000'))).toBeLessThan(LUMINANCE_THRESHOLD);
    expect(slotLabelFill(shelfSlotColour('#000000'))).toBe('#f1f1f1');
    expect(slotLabelFill(shelfSlotColour('#ffffff'))).toBe('#424e5a');
  });
});

describe('shelfOutlineStroke', () => {
  it('is a semi-transparent dark edge on the light scheme', () => {
    expect(shelfOutlineStroke('light')).toBe('rgba(0, 0, 0, 0.55)');
  });
  it('is a semi-transparent light edge on the dark scheme', () => {
    expect(shelfOutlineStroke('dark')).toBe('rgba(255, 255, 255, 0.35)');
  });
});

// Sanity: the round-trip helpers in spine-colour.js are the substrate here.
it('HSB round-trips a known colour', () => {
  const out = hsbToRgb({ h: 0, s: 0, b: 30 });
  expect(rgbToHex(out.r, out.g, out.b)).toMatch(/^#[0-9a-f]{6}$/);
});
