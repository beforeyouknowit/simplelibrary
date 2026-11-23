import { describe, it, expect } from 'vitest';
import { wheelZoomFactor, WHEEL_ZOOM_STEP, WHEEL_ZOOM_PIXELS_PER_STEP } from './wheel-zoom.js';

describe('wheelZoomFactor', () => {
  it('a full-step pixel delta (100 units, deltaMode 0) is exactly one full 3% step', () => {
    expect(wheelZoomFactor({ deltaY: 100, deltaMode: 0 })).toBeCloseTo(WHEEL_ZOOM_STEP, 6);
    expect(wheelZoomFactor({ deltaY: -100, deltaMode: 0 })).toBeCloseTo(WHEEL_ZOOM_STEP, 6); // sign ignored
  });

  it('scales between HALF a step (tiny delta) and a full step (the "halfway" compromise)', () => {
    // 10px → fraction 0.1 → 1.03^((1+0.1)/2) = 1.03^0.55 ≈ 1.01639 — well
    // above the previous pure-proportional value, well below the old fixed step.
    expect(wheelZoomFactor({ deltaY: 10, deltaMode: 0 })).toBeCloseTo(1.01639, 4);
    expect(wheelZoomFactor({ deltaY: 10, deltaMode: 0 })).toBeGreaterThan(1.01);
    expect(wheelZoomFactor({ deltaY: 10, deltaMode: 0 })).toBeLessThan(1.03);
    // A zero-ish-but-nonzero delta floors at half a step (1.03^0.5 ≈ 1.0149).
    expect(wheelZoomFactor({ deltaY: 1, deltaMode: 0 })).toBeGreaterThan(1.01);
  });

  it('honours the `delta` alias (the WheelEvent spec name)', () => {
    expect(wheelZoomFactor({ delta: 100, deltaMode: 0 })).toBeCloseTo(WHEEL_ZOOM_STEP, 6);
  });

  it('clamps a huge single event to one full step (a fast flick can\'t jump the camera)', () => {
    expect(wheelZoomFactor({ deltaY: 5000, deltaMode: 0 })).toBeCloseTo(WHEEL_ZOOM_STEP, 6);
  });

  it('a zero, missing, or null event produces no zoom', () => {
    expect(wheelZoomFactor({ deltaY: 0, deltaMode: 0 })).toBe(1);
    expect(wheelZoomFactor({ deltaY: undefined, deltaMode: 0 })).toBe(1);
    expect(wheelZoomFactor({})).toBe(1);
    expect(wheelZoomFactor(null)).toBe(1);
  });

  it('normalises line deltas (deltaMode 1, ~33px/line): 3 lines ≈ one step', () => {
    // 3 lines = 99px → fraction 0.99 → 1.03^0.995 ≈ 1.0297.
    expect(wheelZoomFactor({ deltaY: 3, deltaMode: 1 })).toBeCloseTo(WHEEL_ZOOM_STEP, 2);
    // One line is a mid-range fraction of a step.
    const oneLine = wheelZoomFactor({ deltaY: 1, deltaMode: 1 });
    expect(oneLine).toBeGreaterThan(1.01);
    expect(oneLine).toBeLessThan(1.03);
  });

  it('normalises page deltas (deltaMode 2) against the viewport height', () => {
    expect(wheelZoomFactor({ deltaY: 1, deltaMode: 2 }, 100)).toBeCloseTo(WHEEL_ZOOM_STEP, 6);
    // 1.03^0.75 ≈ 1.02242
    expect(wheelZoomFactor({ deltaY: 0.5, deltaMode: 2 }, 100)).toBeCloseTo(1.02242, 4);
  });

  it('a burst of small events accumulates with the half-step floor (10 × 10px ≈ 5.5 steps)', () => {
    // 10 events × 10px each → 1.03^0.55 per event → 1.03^5.5 ≈ 1.1765 — a
    // notch covers real ground, roughly half of the old 1.03^10 (the fixed
    // full step per event).
    let scale = 1;
    for (let i = 0; i < 10; i++) scale *= wheelZoomFactor({ deltaY: 10, deltaMode: 0 });
    expect(scale).toBeCloseTo(1.1765, 3);
  });

  it('exposes the tuning constants', () => {
    expect(WHEEL_ZOOM_STEP).toBe(1.03);
    expect(WHEEL_ZOOM_PIXELS_PER_STEP).toBe(100);
  });
});
