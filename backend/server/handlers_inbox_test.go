package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"simplelibrary/models"
)

// --- The awaiting-attention Inbox (GET /api/inbox/awaiting) and the
// missing-book return flow (POST /api/books/resolve-missing).

// GET /api/inbox/awaiting shows books that need attention: no location, missing,
// or checked-in-and-awaiting-shelving (NeedsPlacement). Books at home (present,
// not awaiting) and books simply checked out are excluded.
func TestInboxAwaiting_Membership(t *testing.T) {
	ts, store, container := newFitTestServer(t)
	ctx := context.Background()

	mk := func(title, loc string, checkedIn, missing, needsPlacement bool) {
		t.Helper()
		if err := store.CreateBook(ctx, &models.Book{
			Title: title, LastLocation: loc, IsCheckedIn: checkedIn, IsMissing: missing, NeedsPlacement: needsPlacement,
		}); err != nil {
			t.Fatalf("CreateBook(%s): %v", title, err)
		}
	}
	mk("At Home", container.ContainerUUID, true, false, false)      // excluded: present, has a home, not awaiting
	mk("No Home", "", true, false, false)                           // included: no location
	mk("Missing Home", container.ContainerUUID, true, true, false)  // included: missing
	mk("On Loan", container.ContainerUUID, false, false, false)     // excluded: checked out, has a home
	mk("Just Returned", container.ContainerUUID, true, false, true) // included: checked in, awaiting shelving

	resp, err := http.Get(ts.URL + "/api/inbox/awaiting")
	if err != nil {
		t.Fatalf("GET /api/inbox/awaiting: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	var out struct {
		Success bool `json:"success"`
		Data    []struct {
			BookUUID string `json:"book_uuid"`
			Title    string `json:"title"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !out.Success {
		t.Fatal("expected success = true")
	}
	got := map[string]bool{}
	for i := range out.Data {
		got[out.Data[i].Title] = true
	}
	if len(out.Data) != 3 {
		t.Fatalf("awaiting = %d, want 3 (%v)", len(out.Data), got)
	}
	if !got["No Home"] || !got["Missing Home"] || !got["Just Returned"] {
		t.Errorf("expected No Home + Missing Home + Just Returned in the list, got %v", got)
	}
	if got["At Home"] || got["On Loan"] {
		t.Errorf("present-at-home / checked-out books must not appear, got %v", got)
	}
}

// "return": the missing book is confirmed back; it keeps its location.
func TestResolveMissing_Return(t *testing.T) {
	ts, store, container := newFitTestServer(t)
	ctx := context.Background()

	book := &models.Book{Title: "Lost One", LastLocation: container.ContainerUUID, IsCheckedIn: true}
	if err := store.CreateBook(ctx, book); err != nil {
		t.Fatalf("CreateBook: %v", err)
	}
	if err := store.UpdateBookMissing(ctx, book.BookUUID, true); err != nil {
		t.Fatalf("UpdateBookMissing: %v", err)
	}

	status, raw := postJSON(t, ts.URL+"/api/books/resolve-missing", map[string]any{
		"book_uuid": book.BookUUID, "resolution": "return",
	})
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", status, raw)
	}
	got, _ := store.GetBookByUUID(ctx, book.BookUUID)
	if got.IsMissing {
		t.Error("expected IsMissing to be cleared")
	}
	if got.LastLocation != container.ContainerUUID {
		t.Errorf("location changed: %q, want unchanged", got.LastLocation)
	}

	// Resolving again must be rejected (it's no longer missing).
	if status, _ = postJSON(t, ts.URL+"/api/books/resolve-missing", map[string]any{
		"book_uuid": book.BookUUID, "resolution": "return",
	}); status != http.StatusBadRequest {
		t.Errorf("second resolve status = %d, want 400", status)
	}
}

// "decide-later": no longer missing, and the last location is cleared so the
// "Store This Book" flow can place the book afresh.
func TestResolveMissing_DecideLater(t *testing.T) {
	ts, store, container := newFitTestServer(t)
	ctx := context.Background()

	book := &models.Book{Title: "Lost Two", LastLocation: container.ContainerUUID, IsCheckedIn: true}
	if err := store.CreateBook(ctx, book); err != nil {
		t.Fatalf("CreateBook: %v", err)
	}
	if err := store.UpdateBookMissing(ctx, book.BookUUID, true); err != nil {
		t.Fatalf("UpdateBookMissing: %v", err)
	}

	status, raw := postJSON(t, ts.URL+"/api/books/resolve-missing", map[string]any{
		"book_uuid": book.BookUUID, "resolution": "decide-later",
	})
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", status, raw)
	}
	got, _ := store.GetBookByUUID(ctx, book.BookUUID)
	if got.IsMissing {
		t.Error("expected IsMissing to be cleared")
	}
	if got.LastLocation != "" {
		t.Errorf("location = %q, want cleared", got.LastLocation)
	}
	if !got.NeedsPlacement {
		t.Error("expected NeedsPlacement to be set (a returned book still needs a home)")
	}
}

func TestResolveMissing_Validation(t *testing.T) {
	ts, store, _ := newFitTestServer(t)
	ctx := context.Background()

	book := &models.Book{Title: "Fine Book", IsCheckedIn: true}
	if err := store.CreateBook(ctx, book); err != nil {
		t.Fatalf("CreateBook: %v", err)
	}

	if status, _ := postJSON(t, ts.URL+"/api/books/resolve-missing", map[string]any{
		"book_uuid": book.BookUUID, "resolution": "sideways",
	}); status != http.StatusBadRequest {
		t.Errorf("invalid resolution status = %d, want 400", status)
	}
	if status, _ := postJSON(t, ts.URL+"/api/books/resolve-missing", map[string]any{
		"book_uuid": "does-not-exist", "resolution": "return",
	}); status != http.StatusNotFound {
		t.Errorf("unknown book status = %d, want 404", status)
	}
	if status, _ := postJSON(t, ts.URL+"/api/books/resolve-missing", map[string]any{
		"book_uuid": book.BookUUID, "resolution": "return",
	}); status != http.StatusBadRequest {
		t.Errorf("non-missing book status = %d, want 400", status)
	}
}

// awaitingHas reports whether a book (by title) is in GET /api/inbox/awaiting.
func awaitingHas(t *testing.T, ts *httptest.Server, title string) bool {
	t.Helper()
	resp, err := http.Get(ts.URL + "/api/inbox/awaiting")
	if err != nil {
		t.Fatalf("GET /api/inbox/awaiting: %v", err)
	}
	defer resp.Body.Close()
	var out struct {
		Data []struct {
			Title string `json:"title"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode awaiting: %v", err)
	}
	for i := range out.Data {
		if out.Data[i].Title == title {
			return true
		}
	}
	return false
}

// Check-in surfaces the book in the Inbox (NeedsPlacement, home pointer kept);
// a store-confirm (update) clears the flag, taking the book off the awaiting list.
func TestCheckIn_NeedsPlacement_Cycle(t *testing.T) {
	ts, store, container := newFitTestServer(t)
	ctx := context.Background()

	book := &models.Book{Title: "Returning", ISBN13: "9782222222222", LastLocation: container.ContainerUUID, IsCheckedIn: false}
	if err := store.CreateBook(ctx, book); err != nil {
		t.Fatalf("CreateBook: %v", err)
	}

	// Check it in to its home container.
	status, raw := postJSON(t, ts.URL+"/api/books/checkin", map[string]any{
		"book_uuid": book.BookUUID, "location": container.ContainerUUID,
	})
	if status != http.StatusOK {
		t.Fatalf("checkin status = %d, want 200 (body=%s)", status, raw)
	}
	got, _ := store.GetBookByUUID(ctx, book.BookUUID)
	if !got.IsCheckedIn {
		t.Error("expected IsCheckedIn = true after check-in")
	}
	if !got.NeedsPlacement {
		t.Error("expected NeedsPlacement = true after check-in (should surface in the Inbox)")
	}
	if got.LastLocation != container.ContainerUUID {
		t.Errorf("home pointer changed: %q, want %q", got.LastLocation, container.ContainerUUID)
	}
	if !awaitingHas(t, ts, "Returning") {
		t.Fatal("expected the checked-in book to appear in /api/inbox/awaiting")
	}

	// Store-confirm: clear the awaiting flag (the home location is preserved).
	got.NeedsPlacement = false
	status, raw = postJSON(t, ts.URL+"/api/books/update", got)
	if status != http.StatusOK {
		t.Fatalf("update (store-confirm) status = %d, want 200 (body=%s)", status, raw)
	}
	after, _ := store.GetBookByUUID(ctx, book.BookUUID)
	if after.NeedsPlacement {
		t.Error("expected NeedsPlacement = false after store-confirm")
	}
	if after.LastLocation != container.ContainerUUID {
		t.Errorf("home pointer changed after store-confirm: %q", after.LastLocation)
	}
	if awaitingHas(t, ts, "Returning") {
		t.Error("confirmed book should no longer appear in /api/inbox/awaiting")
	}
}

// The Check In batch's fit-blocked fallback: a check-in whose destination
// differs from the stored home (e.g. a stale in-memory book whose old home no
// longer holds it) is 409-blocked; the client then re-sends with
// clear_location, which checks the book in homeless so the Inbox's placement
// flow takes over.
func TestCheckIn_FitBlocked_ClearLocation(t *testing.T) {
	ts, store, home := newFitTestServer(t)
	ctx := context.Background()

	// A second, smaller container the book does NOT fit.
	shelves, err := store.ListShelves(ctx)
	if err != nil || len(shelves) != 1 {
		t.Fatalf("ListShelves returned %d (err=%v), want 1", len(shelves), err)
	}
	small := &models.Container{BelongsToShelf: shelves[0].ShelfUUID, DisplayLabel: "B-2", Width: 100, Height: 100, Depth: 100}
	if err := store.CreateContainer(ctx, small); err != nil {
		t.Fatalf("CreateContainer: %v", err)
	}

	// 150mm tall: fits the 300mm home, too tall for the 100mm container.
	book := &models.Book{
		Title:       "Tall Returner",
		ISBN13:      "9783333333333",
		SpineLength: 150, SpineWidth: 50, SpineDepth: 20,
		LastLocation: home.ContainerUUID,
		IsCheckedIn:  false,
	}
	if err := store.CreateBook(ctx, book); err != nil {
		t.Fatalf("CreateBook: %v", err)
	}

	// Check-in to the smaller destination: the location changed, so the fit
	// check runs and blocks (the book must not persist as checked in).
	status, raw := postJSON(t, ts.URL+"/api/books/checkin", map[string]any{
		"book_uuid": book.BookUUID, "location": small.ContainerUUID,
	})
	if status != http.StatusConflict {
		t.Fatalf("checkin status = %d, want 409 (body=%s)", status, raw)
	}
	if got, _ := store.GetBookByUUID(ctx, book.BookUUID); got.IsCheckedIn {
		t.Fatal("a 409-blocked check-in must not persist the book as checked in")
	}

	// Fallback: check in but clear the location pointer entirely.
	status, raw = postJSON(t, ts.URL+"/api/books/checkin", map[string]any{
		"book_uuid": book.BookUUID, "clear_location": true,
	})
	if status != http.StatusOK {
		t.Fatalf("clear_location checkin status = %d, want 200 (body=%s)", status, raw)
	}

	got, _ := store.GetBookByUUID(ctx, book.BookUUID)
	if !got.IsCheckedIn {
		t.Error("expected IsCheckedIn = true after the fallback check-in")
	}
	if got.LastLocation != "" {
		t.Errorf("LastLocation = %q, want cleared (the Inbox's placement flow takes over)", got.LastLocation)
	}
	if !got.NeedsPlacement {
		t.Error("expected NeedsPlacement = true after the fallback check-in")
	}
	if !awaitingHas(t, ts, "Tall Returner") {
		t.Error("expected the checked-in book to appear in /api/inbox/awaiting")
	}
}
