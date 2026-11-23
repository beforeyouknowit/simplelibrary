// Package database — shared book-search semantics.
//
// SearchQuery and the exact match predicate live in this file, in the same
// package as both stores, so SQLite and CouchDB consume the very same
// matching code and can never drift into different notions of "what
// matches". Each store supplies the full book list + the container/shelf
// join and funnels through finalizeSearch.
package database

import (
	"sort"
	"strconv"
	"strings"
	"unicode"

	"simplelibrary/models"
)

// Search-response size contract.
const (
	// DefaultSearchLimit applies when the caller passes no limit.
	DefaultSearchLimit = 200
	// MaxSearchLimit is the hard cap a single search response may reach.
	MaxSearchLimit = 1000
)

// SearchQuery is a normalized, tokenized book search query.
type SearchQuery struct {
	// Raw is the query trimmed as the user typed it (display / logging).
	Raw string
	// Tokens are the normalized whitespace tokens. Every token must match
	// the book (multi-word queries are AND); a single token may match any
	// searchable field.
	Tokens []string
	// Limit is the response cap (always Default..Max after NewSearchQuery).
	Limit int
}

// NewSearchQuery builds a SearchQuery from raw user input.
// limit <= 0 becomes DefaultSearchLimit; limit > MaxSearchLimit clamps to
// MaxSearchLimit. Whitespace tokens that normalize to nothing (bare
// punctuation) are dropped, and a query left with no tokens matches
// nothing (see matchesTokens), so "!!!" does not return the library.
func NewSearchQuery(raw string, limit int) SearchQuery {
	if limit <= 0 {
		limit = DefaultSearchLimit
	}
	if limit > MaxSearchLimit {
		limit = MaxSearchLimit
	}
	raw = strings.TrimSpace(raw)
	q := SearchQuery{Raw: raw, Limit: limit}
	for _, part := range strings.Fields(raw) {
		if tok := NormalizeSearchText(part); tok != "" {
			q.Tokens = append(q.Tokens, tok)
		}
	}
	return q
}

// NormalizeSearchText is the single normalization rule applied to BOTH the
// query tokens and the book fields before matching: case-fold, then keep
// only letters and digits. "O'Brien" ≡ "obrien", "D-2" ≡ "d2", "KALLAX" ≡
// "kallax". Matching is therefore insensitive to case and punctuation.
func NormalizeSearchText(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// bookFields carries the normalized searchable fields of one book.
// The location fields are joined from the book's container and its parent
// shelf (containerRef); they are empty for a book without a home.
type bookFields struct {
	title            string
	authors          string
	publisher        string
	isbn             string
	year             string // ReleaseYear as digits ("" when unset)
	locationLabel    string // container display label, e.g. "d2"
	shelfLetter      string // parent shelf letter, e.g. "d"
	shelfDescription string // parent shelf description, e.g. "kallax"
}

// matchesToken reports whether one token matches any field. The token is
// normalized here (idempotently) so the comparison is always
// normalized-vs-normalized regardless of the caller. Every field is a
// substring test — except the shelf letter, which is a one-character field:
// a substring test against it would be pure noise (the token "a" matching
// every book on every A shelf), so it requires an exact normalized match.
func (f bookFields) matchesToken(token string) bool {
	token = NormalizeSearchText(token)
	if token == "" {
		return false
	}
	if f.shelfLetter != "" && token == f.shelfLetter {
		return true
	}
	for _, field := range []string{f.title, f.authors, f.publisher, f.isbn, f.year, f.locationLabel, f.shelfDescription} {
		if field != "" && strings.Contains(field, token) {
			return true
		}
	}
	return false
}

// matchesTokens applies the full rule: EVERY token must match at least one
// field. A token may match a different field per token, so "kallax mystery"
// finds the mystery book resting in the Kallax shelf. A tokenless query
// (punctuation-only input) matches nothing.
func (f bookFields) matchesTokens(tokens []string) bool {
	if len(tokens) == 0 {
		return false
	}
	for _, tok := range tokens {
		if !f.matchesToken(tok) {
			return false
		}
	}
	return true
}

// containerRef is the (normalized) location context of one container,
// joined with its parent shelf.
type containerRef struct {
	label       string // container display label, e.g. "d2"
	letter      string // parent shelf letter, e.g. "d"
	description string // parent shelf description, e.g. "kallax"
}

// buildContainerRefs maps container UUID → location context. Ignored
// (switched-off) containers are excluded, mirroring the response-time
// enrichment in the server layer: a book resting in a switched-off container
// carries no display location, and search agrees with what the UI shows.
func buildContainerRefs(containers []models.Container, shelves []models.Shelf) map[string]containerRef {
	letterByShelf := make(map[string]string, len(shelves))
	descByShelf := make(map[string]string, len(shelves))
	for _, sh := range shelves {
		letterByShelf[sh.ShelfUUID] = NormalizeSearchText(sh.Letter)
		descByShelf[sh.ShelfUUID] = NormalizeSearchText(sh.Description)
	}
	refs := make(map[string]containerRef, len(containers))
	for _, c := range containers {
		if c.Ignored {
			continue
		}
		refs[c.ContainerUUID] = containerRef{
			label:       NormalizeSearchText(c.DisplayLabel),
			letter:      letterByShelf[c.BelongsToShelf],
			description: descByShelf[c.BelongsToShelf],
		}
	}
	return refs
}

// fieldsFor builds the normalized searchable fields of one book, joining
// its location context from the containerRef map (a missing LastLocation
// simply leaves the location fields empty — an Inbox book).
func fieldsFor(b *models.Book, refs map[string]containerRef) bookFields {
	ref := refs[b.LastLocation]
	f := bookFields{
		title:            NormalizeSearchText(b.Title),
		authors:          NormalizeSearchText(b.Authors),
		publisher:        NormalizeSearchText(b.Publisher),
		isbn:             NormalizeSearchText(b.ISBN13),
		locationLabel:    ref.label,
		shelfLetter:      ref.letter,
		shelfDescription: ref.description,
	}
	if b.ReleaseYear > 0 {
		f.year = strconv.Itoa(b.ReleaseYear)
	}
	return f
}

// finalizeSearch is the single funnel both stores run their book lists
// through: the exact token predicate, title-ascending order (with a
// deterministic tie-break), and the response limit. Routing both backends
// through here keeps their results identical by construction.
func finalizeSearch(books []models.Book, refs map[string]containerRef, q SearchQuery) []models.Book {
	out := make([]models.Book, 0, len(books))
	for i := range books {
		b := books[i]
		if fieldsFor(&b, refs).matchesTokens(q.Tokens) {
			out = append(out, b)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		ti, tj := strings.ToLower(out[i].Title), strings.ToLower(out[j].Title)
		if ti != tj {
			return ti < tj
		}
		return out[i].BookUUID < out[j].BookUUID
	})
	if len(out) > q.Limit {
		out = out[:q.Limit]
	}
	return out
}
