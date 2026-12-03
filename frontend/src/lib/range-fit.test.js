import { describe, it, expect } from 'vitest';
import { fittedAnchors } from '../lib/range-fit.js';

describe('fittedAnchors', () => {
  it('returns a consistent pair untouched', () => {
    expect(fittedAnchors(41, 80, 400)).toEqual({ s: 41, e: 80 });
  });

  it('collapses a cleared (NaN) anchor onto the other', () => {
    expect(fittedAnchors(Number.NaN, 80, 400)).toEqual({ s: 1, e: 80 });
    expect(fittedAnchors(41, Number.NaN, 400)).toEqual({ s: 41, e: 41 });
  });

  it('clamps both anchors into 1..max', () => {
    expect(fittedAnchors(0, 999, 400)).toEqual({ s: 1, e: 400 });
    expect(fittedAnchors(-5, 0, 10)).toEqual({ s: 1, e: 1 });
  });

  it('collapses a crossed pair to a single pixel (Start follows End)', () => {
    expect(fittedAnchors(50, 30, 400)).toEqual({ s: 30, e: 30 });
  });

  it('is a no-op on already-fitted values (idempotent)', () => {
    const once = fittedAnchors(50, 30, 400);
    expect(fittedAnchors(once.s, once.e, 400)).toEqual(once);
  });

  it('treats a degenerate max as a 1-pixel space', () => {
    expect(fittedAnchors(7, 9, 0)).toEqual({ s: 1, e: 1 });
  });
});
