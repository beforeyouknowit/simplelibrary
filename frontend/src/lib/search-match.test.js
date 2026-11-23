import { describe, it, expect } from 'vitest';
import { normalizeSearchText, tokenizeQuery, matchedFields } from './search-match.js';

const BOOK = {
  book_uuid: 'b1',
  isbn13: '9780470059029',
  title: 'The O\'Brien Case',
  authors: 'Anna K. Smith',
  publisher: 'Faber & Faber',
  release_year: 1999,
  location: 'D-2',
  shelf_letter: 'D',
  shelf_description: 'White Kallax bookshelf',
};

describe('normalizeSearchText', () => {
  it('lowercases and strips punctuation', () => {
    expect(normalizeSearchText("O'Brien")).toBe('obrien');
    expect(normalizeSearchText('D-2')).toBe('d2');
    expect(normalizeSearchText('KALLAX')).toBe('kallax');
    expect(normalizeSearchText('978-0-470-05902-9')).toBe('9780470059029');
  });

  it('keeps letters and digits, drops the rest', () => {
    expect(normalizeSearchText('!!!')).toBe('');
    expect(normalizeSearchText('a1 b2')).toBe('a1b2');
    expect(normalizeSearchText(null)).toBe('');
  });

  it('keeps non-ASCII letters', () => {
    expect(normalizeSearchText('Üniversity')).toBe('üniversity');
  });
});

describe('tokenizeQuery', () => {
  it('splits on whitespace and normalizes each token', () => {
    expect(tokenizeQuery("  O'Brien  D-2 ")).toEqual(['obrien', 'd2']);
  });

  it('drops punctuation-only tokens', () => {
    expect(tokenizeQuery('a !!! b')).toEqual(['a', 'b']);
    expect(tokenizeQuery('!!!')).toEqual([]);
  });
});

describe('matchedFields', () => {
  it('annotates the fields a token hit (title + location)', () => {
    expect(matchedFields(BOOK, 'obrien d2')).toEqual(['Title', 'D-2']);
  });

  it('annotates authors, publisher, year, ISBN', () => {
    expect(matchedFields(BOOK, 'smith')).toContain('Author(s)');
    expect(matchedFields(BOOK, 'faber')).toContain('Publisher');
    expect(matchedFields(BOOK, '1999')).toContain('Year');
    expect(matchedFields(BOOK, '9780470059029')).toEqual(['ISBN']);
  });

  it('matches the shelf description by substring', () => {
    const hits = matchedFields(BOOK, 'kallax');
    expect(hits).toHaveLength(1);
    expect(hits[0]).toContain('Kallax');
  });

  it('treats the shelf letter as exact-match only', () => {
    // The token also substring-matches the container label ("d" inside
    // "d2"), so both badges appear — the letter badge is additive.
    expect(matchedFields(BOOK, 'd')).toEqual(['D-2', 'Shelf D']);
    // 'de' is not an exact letter match, and no field carries the sequence.
    expect(matchedFields(BOOK, 'de')).toEqual([]);
  });

  it('a token may hit a different field per token (multi-word AND)', () => {
    // 'case' → title, 'kallax' → shelf description, kept whole (the chip's
    // CSS wraps/clamps long labels; there is no JS-side ellipsis).
    expect(matchedFields(BOOK, 'case kallax')).toEqual(['Title', 'Shelf “White Kallax bookshelf”']);
  });

  it('keeps very long shelf-description labels whole (the chip CSS clips)', () => {
    const b = { ...BOOK, shelf_description: 'An extraordinarily long shelf description' };
    const hits = matchedFields(b, 'extraordinarily');
    // No JS ellipsis — the full label ships in the badge (and the hover
    // tooltip); the chip's two-line clamp does the visual clipping.
    expect(hits[0]).toBe('Shelf “An extraordinarily long shelf description”');
  });

  it('returns nothing for a punctuation-only query or an empty book', () => {
    expect(matchedFields(BOOK, '!!!')).toEqual([]);
    expect(matchedFields(BOOK, '')).toEqual([]);
    expect(matchedFields(null, 'x')).toEqual([]);
  });

  it('a book without a home has no location/letter/description hits', () => {
    const inboxBook = {
      book_uuid: 'b2',
      isbn13: '9781234567897',
      title: 'Inbox Book',
      authors: 'No One',
      publisher: '',
      release_year: 2024,
      location: '',
      shelf_letter: '',
      shelf_description: '',
    };
    expect(matchedFields(inboxBook, 'inbox')).toEqual(['Title']);
    expect(matchedFields(inboxBook, 'd')).toEqual([]);
  });
});
