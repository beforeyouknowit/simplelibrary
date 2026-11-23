// Unit tests for the shared search semantics (search_query.go).
// Internal package on purpose: the predicate pieces (bookFields,
// containerRef, finalizeSearch) are unexported. These tests are pure — no
// store involved — and define the exact matching contract both backends
// funnel through, so they double as the SQLite/CouchDB parity matrix.

package database

import (
	"testing"

	"simplelibrary/models"
)

func TestNormalizeSearchText(t *testing.T) {
	cases := []struct{ in, want string }{
		{"O'Brien", "obrien"},
		{"D-2", "d2"},
		{"KALLAX", "kallax"},
		{"1999", "1999"},
		{"  spaced   out  ", "spacedout"},
		{"978-0-470-05902-9", "9780470059029"},
		{"Üniversity", "üniversity"},
		{"naïve", "naïve"},
		{"!!!", ""},
		{"", ""},
	}
	for _, c := range cases {
		if got := NormalizeSearchText(c.in); got != c.want {
			t.Errorf("NormalizeSearchText(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestNewSearchQuery(t *testing.T) {
	// Multi-word → tokens, normalized; default limit.
	q := NewSearchQuery("  O'Brien  D-2 ", 0)
	if q.Limit != DefaultSearchLimit {
		t.Errorf("default Limit = %d, want %d", q.Limit, DefaultSearchLimit)
	}
	want := []string{"obrien", "d2"}
	if len(q.Tokens) != len(want) {
		t.Fatalf("tokens = %v, want %v", q.Tokens, want)
	}
	for i := range want {
		if q.Tokens[i] != want[i] {
			t.Errorf("token[%d] = %q, want %q", i, q.Tokens[i], want[i])
		}
	}

	// Punctuation-only → no tokens (matches nothing downstream).
	if got := NewSearchQuery("!!!", 0); len(got.Tokens) != 0 {
		t.Errorf("punctuation-only tokens = %v, want none", got.Tokens)
	}

	// Limit clamping.
	if got := NewSearchQuery("x", 10_000); got.Limit != MaxSearchLimit {
		t.Errorf("Limit(10000) = %d, want clamped to %d", got.Limit, MaxSearchLimit)
	}
	if got := NewSearchQuery("x", -5); got.Limit != DefaultSearchLimit {
		t.Errorf("Limit(-5) = %d, want default %d", got.Limit, DefaultSearchLimit)
	}
	if got := NewSearchQuery("x", 42); got.Limit != 42 {
		t.Errorf("Limit(42) = %d, want 42", got.Limit)
	}
}

// aBook builds a book with the given identity fields (no location).
func aBook(title, authors, publisher, isbn string, year int) *models.Book {
	return &models.Book{
		Title: title, Authors: authors, Publisher: publisher,
		ISBN13: isbn, ReleaseYear: year,
	}
}

// kallaxCtx returns the containerRef of a "D-2" container on shelf "D"
// ("White Kallax bookshelf") plus a second, unrelated container.
func kallaxCtx() map[string]containerRef {
	return map[string]containerRef{
		"c-d2": {label: "d2", letter: "d", description: "whitekallaxbookshelf"},
		"c-a1": {label: "a1", letter: "a", description: "bekant"},
	}
}

func TestMatchesToken_BookFields(t *testing.T) {
	book := aBook("The Great Gatsby", "F. Scott Fitzgerald", "Scribner", "9780743273565", 1925)
	f := fieldsFor(book, map[string]containerRef{})

	cases := []struct {
		token string
		want  bool
		why   string
	}{{"gatsby", true, "title substring"},
		{"greatbatsby", false, "a scrambled title is not a substring"},
		{"fitzgerald", true, "authors substring"},
		{"scrib", true, "publisher substring"},
		{"9780743273565", true, "full ISBN"},
		{"73565", true, "ISBN tail substring"},
		{"1925", true, "year exact"},
		{"192", true, "year prefix"},
		{"19", true, "year prefix (decade)"},
		{"25", true, "year tail"},
		{"zelda", false, "no match"}}
	for _, c := range cases {
		if got := f.matchesToken(c.token); got != c.want {
			t.Errorf("token %q (%s): got %v, want %v", c.token, c.why, got, c.want)
		}
	}
}

func TestMatchesToken_LocationJoin(t *testing.T) {
	book := aBook("Some Mystery", "Anonymous", "", "9780000000001", 0)
	book.LastLocation = "c-d2"
	f := fieldsFor(book, kallaxCtx())

	cases := []struct {
		token string
		want  bool
		why   string
	}{{"d2", true, "container label (normalized hyphen)"},
		{"d-2", true, "container label (raw hyphen normalizes away)"},
		{"kallax", true, "shelf description substring"},
		{"whit", true, "shelf description multi-word substring"},
		{"d", true, "shelf letter exact"},
		{"de", false, "shelf letter is exact-only (substring would be noise)"},
		{"a1", false, "another container's label must not match"},
		{"anon", true, "authors substring"},
		{"zz", false, "no match"}}
	for _, c := range cases {
		if got := f.matchesToken(c.token); got != c.want {
			t.Errorf("token %q (%s): got %v, want %v", c.token, c.why, got, c.want)
		}
	}
}

func TestMatchesToken_NormalizationSymmetry(t *testing.T) {
	book := aBook("O'Brien's D-2 Shelf", "D'Arcy", "O Brien Press", "", 0)
	book.LastLocation = "c-d2"
	f := fieldsFor(book, kallaxCtx())

	// Punctuation/case differences on either side of the comparison must
	// not matter: the token "obrien" matches the stored "O'Brien" and the
	// container label matches through its raw "D-2" spelling.
	for _, tok := range []string{"obrien", "briens", "obrienpress", "d2", "d-2"} {
		if !f.matchesToken(tok) {
			t.Errorf("token %q should match after normalization", tok)
		}
	}
	// A punctuation-only token matches nothing.
	if f.matchesToken("!!!") {
		t.Error("a punctuation-only token must not match")
	}
}

func TestMatchesTokens_MultiWordAnd(t *testing.T) {
	book := aBook("Mystery Novel", "K. Writer", "", "", 0)
	book.LastLocation = "c-d2"
	f := fieldsFor(book, kallaxCtx())

	// Each token may match a DIFFERENT field (title + shelf description).
	if !f.matchesTokens([]string{"mystery", "kallax"}) {
		t.Error("'mystery kallax' should match (title + shelf description)")
	}
	// One token failing fails the whole query (AND).
	if f.matchesTokens([]string{"mystery", "zzzz"}) {
		t.Error("'mystery zzzz' must not match (token AND)")
	}
	// Tokenless (punctuation-only) matches nothing.
	if f.matchesTokens(nil) {
		t.Error("a tokenless query must match nothing")
	}
}

func TestMatchesTokens_BookWithoutHome(t *testing.T) {
	book := aBook("Inbox Book", "New Author", "", "9781111111111", 2024)
	// LastLocation empty → all location fields empty; only its own fields
	// (and NO shelf letter) can match.
	f := fieldsFor(book, kallaxCtx())
	if !f.matchesTokens([]string{"inbox"}) {
		t.Error("'inbox' should match the title")
	}
	if f.matchesTokens([]string{"d"}) {
		t.Error("an unlocated book must not match a shelf letter")
	}
}

func TestFinalizeSearch_SortLimitJoin(t *testing.T) {
	refs := kallaxCtx()
	zeta := aBook("Zeta", "Zed", "", "", 0)
	zeta.BookUUID, zeta.LastLocation = "b-zeta", "c-d2"
	alpha := aBook("Alpha", "Ann", "", "", 0)
	alpha.BookUUID, alpha.LastLocation = "b-alpha", "c-a1"
	beta := aBook("Beta", "Bob", "", "", 0)
	beta.BookUUID = "b-beta"
	books := []models.Book{*zeta, *alpha, *beta}

	// Every title contains the letter "a", so all three match.
	out := finalizeSearch(books, refs, NewSearchQuery("a", 10))
	if len(out) != 3 {
		t.Fatalf("len = %d, want 3 (all titles contain 'a')", len(out))
	}
	for i, want := range []string{"Alpha", "Beta", "Zeta"} {
		if out[i].Title != want {
			t.Errorf("out[%d].Title = %q, want %q (title ascending)", i, out[i].Title, want)
		}
	}

	// The limit truncates AFTER the sort.
	out = finalizeSearch(books, refs, NewSearchQuery("a", 2))
	if len(out) != 2 || out[1].Title != "Beta" {
		t.Errorf("limit-2 = %v, want [Alpha Beta]", titles(out))
	}

	// Zero matches → an empty (non-nil) slice.
	out = finalizeSearch(books, refs, NewSearchQuery("zzzzzz", 0))
	if out == nil || len(out) != 0 {
		t.Errorf("no-match result = %#v, want empty non-nil slice", out)
	}

	// A book whose home is unresolvable (its container is absent from the
	// refs map — as for a switched-off one) matches on its own fields only.
	ghost := aBook("Ghost", "G. One", "", "", 0)
	ghost.BookUUID = "b-ghost"
	ghost.LastLocation = "c-ignored"
	out = finalizeSearch([]models.Book{*ghost}, refs, NewSearchQuery("ghost", 0))
	if len(out) != 1 {
		t.Fatalf("own-field match through an unresolvable home: got %d, want 1", len(out))
	}
	out = finalizeSearch([]models.Book{*ghost}, refs, NewSearchQuery("c-ignored", 0))
	if len(out) != 0 {
		t.Errorf("a book in a switched-off container must not match the label: got %d", len(out))
	}
}

func TestBuildContainerRefs_IgnoredExcluded(t *testing.T) {
	shelves := []models.Shelf{
		{ShelfUUID: "s-d", Letter: "D", Description: "Kallax"},
		{ShelfUUID: "s-a", Letter: "A"},
	}
	containers := []models.Container{
		{ContainerUUID: "c1", BelongsToShelf: "s-d", DisplayLabel: "D-2"},
		{ContainerUUID: "c2", BelongsToShelf: "s-a", DisplayLabel: "A-1"},
		{ContainerUUID: "c3", BelongsToShelf: "s-a", DisplayLabel: "A-3", Ignored: true},
	}
	refs := buildContainerRefs(containers, shelves)
	if _, ok := refs["c3"]; ok {
		t.Error("an ignored container must not be in the refs map")
	}
	if _, ok := refs["c1"]; !ok {
		t.Fatal("c1 missing from refs")
	}
	r := refs["c1"]
	if r.label != "d2" || r.letter != "d" || r.description != "kallax" {
		t.Errorf("c1 ref = %+v, want {d2 d kallax}", r)
	}
	if r2 := refs["c2"]; r2.letter != "a" || r2.description != "" {
		t.Errorf("c2 ref = %+v, want letter 'a', empty description", r2)
	}
}

func titles(books []models.Book) []string {
	out := make([]string, len(books))
	for i, b := range books {
		out[i] = b.Title
	}
	return out
}
