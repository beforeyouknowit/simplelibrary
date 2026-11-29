import { describe, it, expect } from 'vitest';
import {
  touchDistance,
  touchMidpoint,
  clampPinchScale,
  pinchScale,
  PINCH_MIN_SCALE,
  PINCH_MAX_SCALE,
} from './pinch-zoom.js';

describe('touchDistance', () => {
  it('is 0 for coincident points', () => {
    expect(touchDistance({ x: 5, y: 5 }, { x: 5, y: 5 })).toBe(0);
  });

  it('is the hypotenuse of the delta', () => {
    expect(touchDistance({ x: 0, y: 0 }, { x: 3, y: 4 })).toBe(5);
    expect(touchDistance({ x: 10, y: 10 }, { x: 0, y: 10 })).toBe(10);
  });
});

describe('touchMidpoint', () => {
  it('averages both axes', () => {
    expect(touchMidpoint({ x: 0, y: 0 }, { x: 10, y: 20 })).toEqual({ x: 5, y: 10 });
  });
});

describe('clampPinchScale', () => {
  it('passes values inside the shared [5%, 1000%] bounds through', () => {
    expect(clampPinchScale(1)).toBe(1);
    expect(clampPinchScale(0.05)).toBe(0.05);
    expect(clampPinchScale(10)).toBe(10);
  });

  it('clamps to the bounds', () => {
    expect(clampPinchScale(0.001)).toBe(PINCH_MIN_SCALE);
    expect(clampPinchScale(25)).toBe(PINCH_MAX_SCALE);
  });

  it('a non-finite value falls back to the floor', () => {
    expect(clampPinchScale(NaN)).toBe(PINCH_MIN_SCALE);
    expect(clampPinchScale(Infinity)).toBe(PINCH_MAX_SCALE);
  });
});

describe('pinchScale', () => {
  it('doubles the scale when the fingers double their distance', () => {
    expect(pinchScale(100, 200, 1)).toBe(2);
  });

  it('halves the scale when the fingers close to half their distance', () => {
    expect(pinchScale(200, 100, 2)).toBe(1);
  });

  it('keeps the scale when the fingers do not move', () => {
    expect(pinchScale(120, 120, 1.7)).toBe(1.7);
  });

  it('clamps to the shared bounds like the wheel', () => {
    // 200× spread from a 5% start → would be 10× → capped at the 1000% cap.
    expect(pinchScale(5, 1000, 5)).toBe(10);
    // 100× close from a 10% start → would be 0.1% → floored at the 5% floor.
    expect(pinchScale(100, 1, 0.1)).toBe(0.05);
  });

  it('a degenerate start (zero distance) keeps the start scale, clamped', () => {
    expect(pinchScale(0, 50, 1)).toBe(1);
    expect(pinchScale(0, 50, 40)).toBe(PINCH_MAX_SCALE);
  });

  it('a non-finite live distance keeps the start scale', () => {
    expect(pinchScale(50, NaN, 2)).toBe(2);
  });
});
