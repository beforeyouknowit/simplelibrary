import { describe, it, expect } from 'vitest';
import { formatLocationInput, isValidLocationLabel } from './location-format.js';

describe('formatLocationInput', () => {
  it('uppercases letters', () => {
    expect(formatLocationInput('a-3')).toBe('A-3');
    expect(formatLocationInput('ab-42')).toBe('AB-42');
    expect(formatLocationInput('demo-1')).toBe('DEMO-1');
  });

  it('inserts a hyphen when a digit follows the letters', () => {
    expect(formatLocationInput('A1')).toBe('A-1');
    expect(formatLocationInput('ab1')).toBe('AB-1');
  });

  it('caps letters at four before the hyphen', () => {
    expect(formatLocationInput('ABCD-1')).toBe('ABCD-1');
    expect(formatLocationInput('ABCDE-1')).toBe('ABCD-1');
  });

  it('caps digits at two after the hyphen', () => {
    expect(formatLocationInput('A-123')).toBe('A-12');
  });

  it('drops everything past the second hyphen segment', () => {
    expect(formatLocationInput('A-1-2')).toBe('A-1');
  });

  it('strips digits typed before the hyphen exists', () => {
    expect(formatLocationInput('123')).toBe('');
    expect(formatLocationInput('a1b2')).toBe('AB');
  });

  it('keeps a well-formed label unchanged', () => {
    expect(formatLocationInput('C-3')).toBe('C-3');
    expect(formatLocationInput('AB-42')).toBe('AB-42');
    // The demo shelf label round-trips untouched.
    expect(formatLocationInput('DEMO-1')).toBe('DEMO-1');
  });

  it('handles empty and null input', () => {
    expect(formatLocationInput('')).toBe('');
    expect(formatLocationInput(null)).toBe('');
    expect(formatLocationInput(undefined)).toBe('');
  });
});

describe('isValidLocationLabel', () => {
  it('accepts well-formed labels (case-insensitive)', () => {
    expect(isValidLocationLabel('A-3')).toBe(true);
    expect(isValidLocationLabel('AB-42')).toBe(true);
    expect(isValidLocationLabel('a-3')).toBe(true);
    expect(isValidLocationLabel('DEMO-1')).toBe(true);
  });

  it('allows empty (the caller decides if a location is required)', () => {
    expect(isValidLocationLabel('')).toBe(true);
  });

  it('rejects malformed labels', () => {
    expect(isValidLocationLabel('ABCDE-1')).toBe(false);
    expect(isValidLocationLabel('A-123')).toBe(false);
    expect(isValidLocationLabel('A')).toBe(false);
    expect(isValidLocationLabel('123')).toBe(false);
    expect(isValidLocationLabel('A-')).toBe(false);
  });
});
