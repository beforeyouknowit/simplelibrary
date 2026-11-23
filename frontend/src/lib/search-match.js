// Client-side mirror of the server's book-search matching rules.
//
// The SERVER owns the match set (GET /api/books/search applies the same
// rules in Go); this module only re-derives, per returned book, WHICH
// fields a query hit, so the results table can badge "what matched".
//
// The rules mirror backend/database/search_query.go: every whitespace
// token must match at least one field; a token matches by normalized
// substring against title / authors / publisher / release year / ISBN /
// container label / shelf description, or by EXACT normalized match
// against the shelf letter (a one-character field where substring would
// be noise). Normalization = lowercase, then keep only letters and digits.
//
// Known residual divergence: JavaScript's toLowerCase() and Go's
// strings.ToLower differ for a handful of Unicode code points (e.g. the
// Turkish dotted I). In the rare case where that diverges, a badge may
// appear where the server matched a different field — the result set
// itself is the server's and is unaffected.

/**
 * Case-fold and strip everything that is not a letter or a digit
 * ("O'Brien" → "obrien", "D-2" → "d2"). Mirrors the server's
 * NormalizeSearchText.
 * @param {string} s
 * @returns {string}
 */
export function normalizeSearchText(s) {
  return String(s ?? '')
    .toLowerCase()
    .replace(/[^\p{L}\p{N}]/gu, '');
}

/**
 * Split a raw query into normalized whitespace tokens (dropping any that
 * normalize to nothing). Mirrors NewSearchQuery.
 * @param {string} raw
 * @returns {string[]}
 */
export function tokenizeQuery(raw) {
  return String(raw ?? '')
    .split(/\s+/)
    .map(normalizeSearchText)
    .filter((t) => t !== '');
}

/**
 * Which fields of a book did the query hit? Returns short human labels in
 * a stable display order, one per distinct field that at least one token
 * matched. (The server requires EVERY token to match SOME field; a returned
 * book therefore always has at least one hit.)
 *
 * @param {object} book - a book object as returned by the search endpoint
 *   ({title, authors, publisher, release_year, isbn13, location,
 *   shelf_letter, shelf_description}).
 * @param {string} rawQuery - the query as the user typed it.
 * @returns {string[]} e.g. ["Title", "ISBN", "D-2"]
 */
export function matchedFields(book, rawQuery) {
  const tokens = tokenizeQuery(rawQuery);
  if (tokens.length === 0 || !book) return [];

  const hits = [];
  const seen = new Set();
  const check = (label, value) => {
    if (label == null || value == null || value === '') return;
    const norm = normalizeSearchText(value);
    if (norm === '') return;
    if (tokens.some((t) => norm.includes(t))) {
      if (!seen.has(label)) {
        seen.add(label);
        hits.push(label);
      }
    }
  };

  check('Title', book.title);
  check('Author(s)', book.authors);
  check('Publisher', book.publisher);
  if (book.release_year) check('Year', String(book.release_year));
  check('ISBN', book.isbn13);
  // The container label: badge it with its own value when present (e.g.
  // "D-2"), falling back to a generic label.
  check(book.location ? book.location : 'Location', book.location);
  // The shelf letter is EXACT-match only (the one-char noise rule).
  if (book.shelf_letter) {
    const norm = normalizeSearchText(book.shelf_letter);
    if (tokens.includes(norm)) hits.push(`Shelf ${book.shelf_letter}`);
  }
  // The label stays whole — the chip's CSS wraps it and clips to two lines
  // (the ellipsis then sits at the true clip point, with no dead space
  // after it).
  check(
    book.shelf_description ? `Shelf “${String(book.shelf_description).trim()}”` : null,
    book.shelf_description,
  );
  return hits;
}
