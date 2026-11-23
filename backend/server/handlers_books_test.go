package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"simplelibrary/models"
)

// TestSearchBooks_ParameterContract pins the endpoint's parameter rules:
// q is required, limit is optional (defaulted + clamped by the database
// layer), and the response carries the enriched location context the UI's
// "what matched" annotation reads.
func TestSearchBooks_ParameterContract(t *testing.T) {
	ts, store, container := newFitTestServer(t)
	ctx := context.Background()
	book := &models.Book{ISBN13: "9780306406157", Title: "Seeded Book",
		Authors: "Some Author", Publisher: "Some Press", ReleaseYear: 2001,
		LastLocation: container.ContainerUUID}
	if err := store.CreateBook(ctx, book); err != nil {
		t.Fatalf("seed: %v", err)
	}

	get := func(t *testing.T, url string) (int, []models.Book, string) {
		t.Helper()
		resp, err := http.Get(ts.URL + url)
		if err != nil {
			t.Fatalf("GET %s: %v", url, err)
		}
		defer resp.Body.Close()
		var out struct {
			Success bool          `json:"success"`
			Error   string        `json:"error"`
			Data    []models.Book `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return resp.StatusCode, out.Data, out.Error
	}

	// Missing q → 400.
	if status, _, _ := get(t, "/api/books/search"); status != http.StatusBadRequest {
		t.Errorf("no q: status = %d, want 400", status)
	}
	// Blank q → 400.
	if status, _, _ := get(t, "/api/books/search?q=%20"); status != http.StatusBadRequest {
		t.Errorf("blank q: status = %d, want 400", status)
	}
	// Invalid limit → 400.
	if status, _, _ := get(t, "/api/books/search?q=book&limit=abc"); status != http.StatusBadRequest {
		t.Errorf("bad limit: status = %d, want 400", status)
	}

	// A keyword match, enriched with the location context.
	status, data, _ := get(t, "/api/books/search?q=seeded")
	if status != http.StatusOK || len(data) != 1 {
		t.Fatalf("q=seeded: status=%d len=%d, want 200/1", status, len(data))
	}
	if data[0].Location == "" || data[0].ShelfLetter == "" {
		t.Errorf("enrichment: location=%q shelf_letter=%q, want populated from the seed shelf", data[0].Location, data[0].ShelfLetter)
	}

	// An explicit limit passes through (and a no-match query returns an
	// empty, not null, data array).
	status, data, _ = get(t, "/api/books/search?q=seeded&limit=1")
	if status != http.StatusOK || len(data) != 1 {
		t.Errorf("limit=1: status=%d len=%d, want 200/1", status, len(data))
	}
	status, data, _ = get(t, "/api/books/search?q=zzzz&limit=5")
	if status != http.StatusOK || data == nil || len(data) != 0 {
		t.Errorf("no-match: status=%d data=%#v, want 200/empty", status, data)
	}
}

// booksPost posts a JSON body to a books endpoint and decodes the standard
// response envelope (Data as a *models.Book).
func booksPost(t *testing.T, ts *httptest.Server, path string, body map[string]any) (int, *models.Book, string) {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	resp, err := http.Post(ts.URL+path, "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	defer resp.Body.Close()
	var out struct {
		Success bool         `json:"success"`
		Error   string       `json:"error"`
		Data    *models.Book `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode %s response: %v", path, err)
	}
	return resp.StatusCode, out.Data, out.Error
}

// A newly-created book that duplicates an existing ISBN is rejected (409) with
// the existing book returned, so the UI can offer to open it.
func TestCreateBook_DuplicateISBN(t *testing.T) {
	ts, store, _ := newFitTestServer(t)
	seed := &models.Book{ISBN13: "9780306406157", Title: "Seeded"}
	if err := store.CreateBook(context.Background(), seed); err != nil {
		t.Fatalf("seed: %v", err)
	}

	status, data, _ := booksPost(t, ts, "/api/books", map[string]any{"isbn13": "9780306406157", "title": "Clone"})
	if status != http.StatusConflict {
		t.Fatalf("status = %d, want 409", status)
	}
	if data == nil || data.BookUUID != seed.BookUUID {
		t.Fatalf("409 data = %+v, want the seeded book (%s)", data, seed.BookUUID)
	}
}

// The duplicate check compares canonical forms: creating with an ISBN-10 that
// converts to a stored ISBN-13 is still a collision.
func TestCreateBook_DuplicateISBN10ConvertsTo13(t *testing.T) {
	ts, store, _ := newFitTestServer(t)
	seed := &models.Book{ISBN13: "9780306406157", Title: "Seeded13"}
	if err := store.CreateBook(context.Background(), seed); err != nil {
		t.Fatalf("seed: %v", err)
	}

	status, data, _ := booksPost(t, ts, "/api/books", map[string]any{"isbn13": "0306406152", "title": "Clone10"})
	if status != http.StatusConflict {
		t.Fatalf("status = %d, want 409 (ISBN-10 → 13 normalization)", status)
	}
	if data == nil || data.BookUUID != seed.BookUUID {
		t.Fatalf("409 data = %+v, want the seeded book", data)
	}
}

// Editing a book to reuse another book's ISBN is rejected (409 + that book);
// the save is blocked, so the edited book keeps its own ISBN.
func TestUpdateBook_DuplicateISBN(t *testing.T) {
	ts, store, _ := newFitTestServer(t)
	ctx := context.Background()
	a := &models.Book{ISBN13: "9780306406157", Title: "Book A"}
	b := &models.Book{ISBN13: "9781538152546", Title: "Book B"}
	if err := store.CreateBook(ctx, a); err != nil {
		t.Fatalf("seed A: %v", err)
	}
	if err := store.CreateBook(ctx, b); err != nil {
		t.Fatalf("seed B: %v", err)
	}

	status, data, _ := booksPost(t, ts, "/api/books/update", map[string]any{
		"book_uuid": b.BookUUID, "isbn13": "9780306406157", "title": "Book B",
	})
	if status != http.StatusConflict {
		t.Fatalf("status = %d, want 409", status)
	}
	if data == nil || data.BookUUID != a.BookUUID {
		t.Fatalf("409 data = %+v, want book A", data)
	}
	if got, _ := store.GetBookByUUID(ctx, b.BookUUID); got.ISBN13 != "9781538152546" {
		t.Errorf("B's ISBN changed to %q, want unchanged", got.ISBN13)
	}
}

// The same in 10-digit form: reassigning to an ISBN-10 that resolves to a
// stored ISBN-13 collides (the normalization catches it, no bypass).
func TestUpdateBook_ISBN10To13Collision(t *testing.T) {
	ts, store, _ := newFitTestServer(t)
	ctx := context.Background()
	a := &models.Book{ISBN13: "9780306406157", Title: "Book A"}
	b := &models.Book{ISBN13: "9781538152546", Title: "Book B"}
	if err := store.CreateBook(ctx, a); err != nil {
		t.Fatalf("seed A: %v", err)
	}
	if err := store.CreateBook(ctx, b); err != nil {
		t.Fatalf("seed B: %v", err)
	}

	status, data, _ := booksPost(t, ts, "/api/books/update", map[string]any{
		"book_uuid": b.BookUUID, "isbn13": "0306406152", "title": "Book B",
	})
	if status != http.StatusConflict {
		t.Fatalf("status = %d, want 409", status)
	}
	if data == nil || data.BookUUID != a.BookUUID {
		t.Fatalf("409 data = %+v, want book A", data)
	}
}

// Re-saving a book with its own (unchanged) ISBN is not a duplicate — no 409.
func TestUpdateBook_UnchangedISBN_Saves(t *testing.T) {
	ts, store, _ := newFitTestServer(t)
	ctx := context.Background()
	a := &models.Book{ISBN13: "9780306406157", Title: "Book A"}
	if err := store.CreateBook(ctx, a); err != nil {
		t.Fatalf("seed: %v", err)
	}

	status, _, errStr := booksPost(t, ts, "/api/books/update", map[string]any{
		"book_uuid": a.BookUUID, "isbn13": "9780306406157", "title": "Renamed",
	})
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200 (err=%q)", status, errStr)
	}
	if got, _ := store.GetBookByUUID(ctx, a.BookUUID); got.Title != "Renamed" {
		t.Errorf("title = %q, want Renamed", got.Title)
	}
}
