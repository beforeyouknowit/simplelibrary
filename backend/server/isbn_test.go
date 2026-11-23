package server

import "testing"

// normalizeISBN / the check-digit helpers are unexported, so these unit tests
// live in an internal (package server) test file alongside the handler-level
// tests (package server_test) in handlers_books_test.go.

func TestNormalizeISBN(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"9780306406157", "9780306406157"},     // valid ISBN-13 → unchanged
		{"  9780306406157  ", "9780306406157"}, // surrounding whitespace trimmed
		{"0306406152", "9780306406157"},        // valid ISBN-10 → 978-prefix ISBN-13
		{"097522980X", "9780975229804"},        // ISBN-10 with an X check digit
		{"999999999999", "999999999999"},       // invalid check digit → returned as-is
		{"0306406153", "0306406153"},           // invalid ISBN-10 check digit → as-is
		{"not-an-isbn", "not-an-isbn"},         // neither form → returned as-is
		{"", ""},                               // empty
	}
	for _, c := range cases {
		if got := normalizeISBN(c.in); got != c.want {
			t.Errorf("normalizeISBN(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestISBNCheckDigits(t *testing.T) {
	if !isbn13CheckOK("9780306406157") {
		t.Error("9780306406157 should be a valid ISBN-13")
	}
	if isbn13CheckOK("9780306406158") {
		t.Error("9780306406158 should be an invalid ISBN-13")
	}
	if !isbn10CheckOK("0306406152") {
		t.Error("0306406152 should be a valid ISBN-10")
	}
	if isbn10CheckOK("0306406153") {
		t.Error("0306406153 should be an invalid ISBN-10")
	}
	if !isbn10CheckOK("097522980X") {
		t.Error("097522980X should be a valid ISBN-10 (X check digit)")
	}
}
