import { describe, it, expect } from 'vitest';
import {
  ratioOptions,
  needsRatioConfirmation,
  densityInfo,
  ratioHelperTexts,
  impliedRatio,
  normalizeEra,
  COMMON_PACKAGING_DENSITIES,
  COMMON_VIRTUAL_DENSITIES,
} from './ledStripTypes.js';

describe('ledStripTypes (the client mirror of backend/wled/ratios.go + the research table)', () => {
  it('ratioOptions mirrors the server table: known single/multi/legacy, unknown → 1:1', () => {
    expect(ratioOptions(22, 'modern')).toEqual({ options: [1], known: false }); // WS281x — 1:1, no entry
    expect(ratioOptions(30, 'modern').options).toEqual([1, 3, 6]); // SK6812/WS2814 RGBW
    expect(ratioOptions(28, 'modern').options).toEqual([6]); // FW1906 — single non-1
    expect(ratioOptions(16, 'modern').options).toEqual([1, 3]); // WS2811 — voltage fork
    expect(ratioOptions(33, 'modern').options).toEqual([3, 6, 7]); // TM1914
    expect(ratioOptions(3, 'legacy').options).toEqual([1]);
    expect(ratioOptions(4, 'legacy').options).toEqual([1, 2]);
    expect(ratioOptions(999, 'modern')).toEqual({ options: [1], known: false }); // fork-proprietary
  });

  it('normalizeEra defaults anything-but-legacy to modern (matching the Go side)', () => {
    expect(normalizeEra('legacy')).toBe('legacy');
    expect(normalizeEra('modern')).toBe('modern');
    expect(normalizeEra(undefined)).toBe('modern');
    expect(normalizeEra('')).toBe('modern');
  });

  it('needsRatioConfirmation mirrors the server: unknown never asked, single-1 never asked, single-N asked', () => {
    expect(needsRatioConfirmation(22, 'modern')).toBe(false); // 1:1
    expect(needsRatioConfirmation(18, 'modern')).toBe(false); // unknown → assumed 1:1
    expect(needsRatioConfirmation(30, 'modern')).toBe(true); // multi
    expect(needsRatioConfirmation(28, 'modern')).toBe(true); // a single 6:1
    expect(needsRatioConfirmation(4, 'legacy')).toBe(true); // WWA multi
    expect(needsRatioConfirmation(3, 'legacy')).toBe(false); // single 1
  });

  it('densityInfo serves the research table (typical densities + per-pixel current)', () => {
    expect(densityInfo(30, 'modern')).toEqual({ densities: [60], maxCurrentMA: 67 });
    expect(densityInfo(22, 'modern').densities).toEqual([30, 60, 144]);
    expect(densityInfo(999, 'modern')).toEqual({ densities: [], maxCurrentMA: null });
  });

  it('the common quick-pick lists cover the user-specified packaging values', () => {
    for (const d of [144, 120, 100, 80, 60, 48, 30]) {
      expect(COMMON_PACKAGING_DENSITIES).toContain(d);
      expect(COMMON_VIRTUAL_DENSITIES).toContain(d);
    }
    // the grouped families' usual virtual densities
    expect(COMMON_VIRTUAL_DENSITIES).toContain(20);
    expect(COMMON_VIRTUAL_DENSITIES).toContain(10);
  });

  it('ratioHelperTexts: the user-facing paragraphs (bold-marked)', () => {
    const t = ratioHelperTexts('SK6812/WS2814 RGBW', 30, 'modern');
    expect(t.line1).toBe('Your WLED output is configured for **SK6812/WS2814 RGBW LEDs.**');
    expect(t.line2).toContain('**3** or **6**');
    expect(t.line2).toContain('physical LEDs per virtual pixel');
    expect(t.line3).toContain('confirm your number of physical LEDs to virtual');

    // The voltage fork earns the supply note.
    expect(ratioHelperTexts('WS2811', 16, 'modern').line2).toContain('5 V');
    // The independent-white family.
    expect(ratioHelperTexts('WS2812 WWA', 4, 'legacy').line2).toContain('independent white');
    // A single non-1 ratio.
    expect(ratioHelperTexts('FW1906/WS2811 RGBCCT', 28, 'modern').line2).toContain('**6** physical LEDs per virtual pixel');
  });

  it('impliedRatio: the spec cross-check (packaging ÷ spec, rounded, bounded)', () => {
    expect(impliedRatio(60, 20)).toBe(3);
    expect(impliedRatio(60, 0)).toBeNull();
    expect(impliedRatio(null, 20)).toBeNull();
    expect(impliedRatio(64, 1)).toBe(64); // the plausibility ceiling
    expect(impliedRatio(70, 1)).toBeNull(); // above it → "unusual", no cross-check
  });
});
