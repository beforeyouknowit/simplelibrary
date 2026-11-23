import { describe, it, expect } from 'vitest';
import {
  bookDimsMM,
  isBookPresent,
  packSpines,
  PLACEHOLDER_DEPTH_MM,
  PLACEHOLDER_LENGTH_MM,
  SPINE_GAP_MM,
} from './shelf-spines.js';

const book = (uuid, { depth = 20, length = 200, checkedIn = true, missing = false, updated = '2026-01-01' } = {}) => ({
  book_uuid: uuid,
  spine_depth: depth,
  spine_length: length,
  is_checked_in: checkedIn,
  is_missing: missing,
  updated_at: updated,
});

describe('bookDimsMM', () => {
  it('uses the book dimensions when present', () => {
    expect(bookDimsMM({ spine_depth: 25, spine_length: 210 })).toEqual({ w: 25, h: 210 });
  });

  it('falls back to the placeholder dimensions for incomplete books', () => {
    const d = bookDimsMM({ spine_depth: 0, spine_length: 0 });
    expect(d).toEqual({ w: PLACEHOLDER_DEPTH_MM, h: PLACEHOLDER_LENGTH_MM });
  });
});

describe('isBookPresent', () => {
  it('present = checked in and not missing', () => {
    expect(isBookPresent({ is_checked_in: true, is_missing: false })).toBe(true);
    expect(isBookPresent({ is_checked_in: false, is_missing: false })).toBe(false); // checked out
    expect(isBookPresent({ is_checked_in: true, is_missing: true })).toBe(false); // missing
  });
});

describe('packSpines', () => {
  const books = [book('b1'), book('b2', { depth: 30 }), book('b3', { depth: 40 })];

  it('bottom-aligns every spine to the box floor', () => {
    const packed = packSpines(books, 1000, 300);
    for (const s of packed) {
      expect(s.y + s.h).toBeCloseTo(300, 5);
    }
  });

  it('centres the group and separates spines by the gap', () => {
    const packed = packSpines(books, 1000, 300);
    const totalW = 20 + 30 + 40 + SPINE_GAP_MM * 2; // 94
    expect(packed[0].x).toBeCloseTo((1000 - totalW) / 2, 5);
    expect(packed[1].x - (packed[0].x + packed[0].w)).toBeCloseTo(SPINE_GAP_MM, 5);
    expect(packed[2].x - (packed[1].x + packed[1].w)).toBeCloseTo(SPINE_GAP_MM, 5);
  });

  it('pins an overflowing group to the left edge', () => {
    const packed = packSpines(books, 30, 300); // box smaller than the group
    expect(packed[0].x).toBe(0);
  });

  it('clamps oversized spines to the box', () => {
    const packed = packSpines([book('big', { depth: 2000, length: 900 })], 500, 300);
    expect(packed[0].w).toBe(500);
    expect(packed[0].h).toBe(300);
  });

  it('marks not-present books faded but still packs them', () => {
    const packed = packSpines(
      [book('in', { checkedIn: true }), book('out', { checkedIn: false }), book('miss', { missing: true })],
      1000,
      300
    );
    expect(packed.map((s) => s.faded)).toEqual([false, true, true]);
    expect(packed.length).toBe(3);
  });

  it('presentOnly drops not-present books entirely (the aggregate view)', () => {
    const packed = packSpines(
      [book('in'), book('out', { checkedIn: false }), book('miss', { missing: true })],
      1000,
      300,
      { presentOnly: true }
    );
    expect(packed.length).toBe(1);
    expect(packed[0].book.book_uuid).toBe('in');
    expect(packed[0].faded).toBe(false);
  });

  it('keeps stack order by updated_at ascending', () => {
    const packed = packSpines(
      [
        book('c', { updated: '2026-03-01' }),
        book('a', { updated: '2026-01-01' }),
        book('b', { updated: '2026-02-01' }),
      ],
      1000,
      300
    );
    expect(packed.map((s) => s.book.book_uuid)).toEqual(['a', 'b', 'c']);
  });

  it('returns an empty pack for an empty list', () => {
    expect(packSpines([], 100, 100)).toEqual([]);
  });
});
