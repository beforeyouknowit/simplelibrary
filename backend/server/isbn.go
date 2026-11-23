// Shared ISBN helpers for the books handlers.
package server

import (
	"context"
	"strings"

	"simplelibrary/models"
)

// normalizeISBN returns the canonical 13-digit form of an ISBN when the input
// is a valid ISBN-10 or ISBN-13 (978-prefix conversion for ISBN-10), or the
// trimmed input unchanged when it is neither. Books are unique-keyed on this
// field, but a record may hold an ISBN-10 (saved via the override path), so
// duplicate checks compare canonical forms to catch a 10-digit entry that
// resolves to a 13-digit record.
func normalizeISBN(isbn string) string {
	isbn = strings.TrimSpace(isbn)
	if len(isbn) == 13 && isbn13CheckOK(isbn) {
		return isbn
	}
	if len(isbn) == 10 && isbn10CheckOK(isbn) {
		return convertISBN10to13(isbn)
	}
	return isbn
}

// bookUsingISBN returns an existing book (other than excludeUUID) whose stored
// ISBN matches the canonical form of isNew — and, for a 10-digit entry, the raw
// value too, so either stored form is caught. ok is false when there is no such
// book. An empty excludeUUID matches any book (the create path).
func (s *HTTPServer) bookUsingISBN(ctx context.Context, excludeUUID, isNew string) (*models.Book, bool) {
	if isNew == "" {
		return nil, false
	}
	candidates := []string{normalizeISBN(isNew)}
	if raw := isNew; raw != candidates[0] {
		candidates = append(candidates, raw)
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if b, err := s.store.GetBookByISBN13(ctx, c); err == nil && b.BookUUID != excludeUUID {
			return b, true
		}
	}
	return nil, false
}

// convertISBN10to13 builds the 978-prefix ISBN-13 from a valid ISBN-10.
// Callers must validate the input first (isbn10CheckOK); its first nine
// characters are always digits.
func convertISBN10to13(isbn10 string) string {
	prefix := "978" + isbn10[:9]
	sum := 0
	for i := 0; i < 12; i++ {
		sum += int(prefix[i]-'0') * (1 + 2*(i%2))
	}
	return prefix + string(rune('0'+(10-sum%10)%10))
}

// isbn10CheckOK reports whether a 10-character string is a valid ISBN-10
// (weights 1..10; a trailing X counts as 10; the weighted sum is 0 mod 11).
func isbn10CheckOK(isbn string) bool {
	if len(isbn) != 10 {
		return false
	}
	sum := 0
	for i := 0; i < 9; i++ {
		if isbn[i] < '0' || isbn[i] > '9' {
			return false
		}
		sum += int(isbn[i]-'0') * (i + 1)
	}
	last := isbn[9]
	switch {
	case last == 'X' || last == 'x':
		sum += 10 * 10
	case last >= '0' && last <= '9':
		sum += int(last-'0') * 10
	default:
		return false
	}
	return sum%11 == 0
}

// isbn13CheckOK reports whether a 13-character string is a valid ISBN-13
// (alternating weights 1 and 3; the weighted sum is 0 mod 10).
func isbn13CheckOK(isbn string) bool {
	if len(isbn) != 13 {
		return false
	}
	sum := 0
	for i := 0; i < 13; i++ {
		if isbn[i] < '0' || isbn[i] > '9' {
			return false
		}
		sum += int(isbn[i]-'0') * (1 + 2*(i%2))
	}
	return sum%10 == 0
}
