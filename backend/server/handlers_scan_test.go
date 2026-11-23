// Handler-level tests for the scan endpoint under the scan-routing UX: a known
// ISBN resolves to the library book (200, no inbox staging, state untouched),
// an unknown ISBN 404s (the frontend then offers the add-book prompt).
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

func postScan(t *testing.T, ts *httptest.Server, isbn13 string) (int, apiOut) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"isbn13": isbn13})
	resp, err := http.Post(ts.URL+"/api/books/scan", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("POST /api/books/scan: %v", err)
	}
	defer resp.Body.Close()
	var out apiOut
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode scan response: %v", err)
	}
	return resp.StatusCode, out
}

func TestHandleScanISBN_KnownBook_NoInboxStaging(t *testing.T) {
	ts, store, _ := newFitTestServer(t)

	book := &models.Book{ISBN13: "9780307887917", Title: "Known Book", IsCheckedIn: true}
	if err := store.CreateBook(context.Background(), book); err != nil {
		t.Fatalf("CreateBook: %v", err)
	}

	status, out := postScan(t, ts, "9780307887917")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200 (error=%q)", status, out.Error)
	}
	if !out.Success {
		t.Fatal("expected success=true")
	}
	var got models.Book
	if err := json.Unmarshal(out.Data, &got); err != nil {
		t.Fatalf("unmarshal book: %v", err)
	}
	if got.BookUUID != book.BookUUID {
		t.Errorf("book_uuid = %q, want %q", got.BookUUID, book.BookUUID)
	}

	// The scan must not mutate the book's state.
	if refreshed, err := store.GetBookByUUID(context.Background(), book.BookUUID); err != nil {
		t.Fatalf("GetBookByUUID: %v", err)
	} else {
		if !refreshed.IsCheckedIn || refreshed.NeedsPlacement || refreshed.LastLocation != "" {
			t.Errorf("scan mutated book state: checked_in=%v needs_placement=%v last_location=%q",
				refreshed.IsCheckedIn, refreshed.NeedsPlacement, refreshed.LastLocation)
		}
	}
}

func TestHandleScanISBN_UnknownISBN_404(t *testing.T) {
	ts, _, _ := newFitTestServer(t)

	status, out := postScan(t, ts, "9789999999999")
	if status != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (error=%q)", status, out.Error)
	}
	if out.Success {
		t.Error("expected success=false for an unknown ISBN")
	}

}

// apiOut is the JSON envelope every API response uses.
type apiOut struct {
	Success bool            `json:"success"`
	Error   string          `json:"error"`
	Data    json.RawMessage `json:"data"`
}
