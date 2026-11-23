import { describe, it, expect, beforeEach } from 'vitest';
import {
  TAB_ORDER_STORAGE_KEY,
  isDemoShelf,
  readSavedTabOrder,
  writeSavedTabOrder,
  clearSavedTabOrder,
  applyTabOrder,
} from './shelf-tab-order.js';

const SHELF_A = { shelf_uuid: 'a', letter: 'A', description: 'Alpha' };
const SHELF_B = { shelf_uuid: 'b', letter: 'B', description: 'Beta' };
const SHELF_C = { shelf_uuid: 'c', letter: 'C', description: 'Gamma' };
const SHELF_DEMO = { shelf_uuid: 'demo', letter: 'DEMO', description: 'Demo shelf' };

describe('shelf-tab-order', () => {
  beforeEach(() => {
    clearSavedTabOrder();
  });

  describe('isDemoShelf', () => {
    it('matches only the DEMO letter', () => {
      expect(isDemoShelf(SHELF_DEMO)).toBe(true);
      expect(isDemoShelf(SHELF_A)).toBe(false);
      expect(isDemoShelf(null)).toBe(false);
      expect(isDemoShelf(undefined)).toBe(false);
    });
  });

  describe('LocalStorage round-trip', () => {
    it('write then read returns the same UUIDs', () => {
      writeSavedTabOrder(['b', 'a', 'c']);
      expect(readSavedTabOrder()).toEqual(['b', 'a', 'c']);
    });

    it('read returns [] when nothing is stored', () => {
      expect(readSavedTabOrder()).toEqual([]);
    });

    it('read returns [] for corrupt JSON', () => {
      localStorage.setItem(TAB_ORDER_STORAGE_KEY, '{not json');
      expect(readSavedTabOrder()).toEqual([]);
    });

    it('read drops non-string entries', () => {
      localStorage.setItem(TAB_ORDER_STORAGE_KEY, '["a", 42, null]');
      expect(readSavedTabOrder()).toEqual(['a']);
    });

    it('clear removes the stored order', () => {
      writeSavedTabOrder(['b', 'a']);
      clearSavedTabOrder();
      expect(readSavedTabOrder()).toEqual([]);
    });
  });

  describe('applyTabOrder', () => {
    it('returns the input order (as a copy) when no order is saved', () => {
      const input = [SHELF_A, SHELF_B, SHELF_C];
      const result = applyTabOrder(input);
      expect(result).toEqual(input);
      expect(result).not.toBe(input);
    });

    it('applies the saved order to the movable shelves', () => {
      const result = applyTabOrder([SHELF_A, SHELF_B, SHELF_C], ['c', 'a', 'b']);
      expect(result.map((s) => s.shelf_uuid)).toEqual(['c', 'a', 'b']);
    });

    it('pins the demo shelf first, even when the saved order says otherwise', () => {
      const result = applyTabOrder(
        [SHELF_DEMO, SHELF_A, SHELF_B],
        ['b', 'a', 'demo', 'c'], // 'demo' and a stale 'c' in the saved order
      );
      expect(result.map((s) => s.shelf_uuid)).toEqual(['demo', 'b', 'a']);
    });

    it('drops UUIDs of shelves that no longer exist', () => {
      const result = applyTabOrder([SHELF_A, SHELF_B], ['zzz', 'b', 'a']);
      expect(result.map((s) => s.shelf_uuid)).toEqual(['b', 'a']);
    });

    it('appends shelves missing from the saved order in their input order', () => {
      // Saved ['b'] predates the creation of C: B first, then A and C canonical.
      const result = applyTabOrder([SHELF_A, SHELF_B, SHELF_C], ['b']);
      expect(result.map((s) => s.shelf_uuid)).toEqual(['b', 'a', 'c']);
    });

    it('does not mutate the input array', () => {
      const input = [SHELF_A, SHELF_B];
      applyTabOrder(input, ['b', 'a']);
      expect(input.map((s) => s.shelf_uuid)).toEqual(['a', 'b']);
    });
  });
});
