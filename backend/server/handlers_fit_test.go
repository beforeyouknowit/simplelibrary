// Handler-level tests for the Phase 5 endpoints. The fit-check *logic* is covered
// in services/fit_service_test.go; these guard the thin HTTP contract the frontend
// will build against: the 409 fit-block + force override, the canvas-adjusted
// dimension round-trip, reset-to-physical, and the lightweight missing toggle.
package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	simplelib "simplelibrary/config"
	"simplelibrary/database"
	"simplelibrary/models"
	"simplelibrary/server"
)

// newFitTestServer builds a full HTTP server over a temp store containing a known
// shelf (A) and a 300×300×300 container (A-1), ready for the fit endpoints.
func newFitTestServer(t *testing.T) (*httptest.Server, database.Store, models.Container) {
	t.Helper()
	store := newTestStore(t)
	cfg := &simplelib.Config{}
	srv := server.NewHTTPServer(cfg, store, nil, nil)
	ts := httptest.NewServer(srv.Mux())
	t.Cleanup(func() { ts.Close() })

	sh := &models.Shelf{Letter: "A"}
	if err := store.CreateShelf(context.Background(), sh); err != nil {
		t.Fatalf("CreateShelf: %v", err)
	}
	c := &models.Container{
		BelongsToShelf: sh.ShelfUUID,
		DisplayLabel:   "A-1",
		Width:          300, Height: 300, Depth: 300,
	}
	if err := store.CreateContainer(context.Background(), c); err != nil {
		t.Fatalf("CreateContainer: %v", err)
	}
	return ts, store, *c
}

func TestUpdateBook_FitFailure409ThenOverride(t *testing.T) {
	ts, store, container := newFitTestServer(t)

	book := &models.Book{
		Title:       "Big Book",
		SpineLength: 200, SpineWidth: 100, SpineDepth: 20,
		LastLocation: container.ContainerUUID,
		IsCheckedIn:  true,
	}
	if err := store.CreateBook(context.Background(), book); err != nil {
		t.Fatalf("CreateBook: %v", err)
	}

	post := func(body map[string]any, want int) map[string]any {
		b, _ := json.Marshal(body)
		resp, err := http.Post(ts.URL+"/api/books/update", "application/json", bytes.NewReader(b))
		if err != nil {
			t.Fatalf("POST /api/books/update: %v", err)
		}
		defer resp.Body.Close()
		var out struct {
			Success bool            `json:"success"`
			Error   string          `json:"error"`
			Data    json.RawMessage `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if resp.StatusCode != want {
			t.Fatalf("status = %d, want %d (error=%q)", resp.StatusCode, want, out.Error)
		}
		return map[string]any{"error": out.Error}
	}

	upd := map[string]any{
		"book_uuid": book.BookUUID, "spine_length": 400.0, "spine_width": 100.0, "spine_depth": 20.0,
		"last_location": container.ContainerUUID,
	}

	// 400 > 300mm tall → does not fit, no override → 409 (not saved).
	post(upd, http.StatusConflict)
	if got, _ := store.GetBookByUUID(context.Background(), book.BookUUID); got.SpineLength != 200 {
		t.Errorf("book was saved despite the 409: spine_length=%v, want 200", got.SpineLength)
	}

	// Same change with force_fit_override → 200 and the override is persisted.
	override := map[string]any{"force_fit_override": true}
	for k, v := range upd {
		override[k] = v
	}
	post(override, http.StatusOK)
	got, _ := store.GetBookByUUID(context.Background(), book.BookUUID)
	if !got.FitOverride {
		t.Error("expected FitOverride=true after the forced-override save")
	}
	if got.SpineLength != 400 {
		t.Errorf("spine_length = %v, want 400", got.SpineLength)
	}
}

func TestCanvasPosition_AdjustedRoundTrip(t *testing.T) {
	ts, store, container := newFitTestServer(t)

	// Set the canvas-adjusted dimensions (mm) alongside the pixel position.
	body, _ := json.Marshal(map[string]any{
		"container_uuid": container.ContainerUUID,
		"canvas_x":       10.0, "canvas_y": 20.0, "canvas_w": 100.0, "canvas_h": 100.0,
		"adjusted_width_mm": 250.0, "adjusted_height_mm": 280.0,
	})
	resp, err := http.Post(ts.URL+"/api/shelves/canvas-position", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("POST canvas-position: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	got, err := store.GetContainerByUUID(context.Background(), container.ContainerUUID)
	if err != nil {
		t.Fatalf("GetContainerByUUID: %v", err)
	}
	if got.AdjustedWidthMM == nil || *got.AdjustedWidthMM != 250 {
		t.Errorf("adjusted_width_mm = %v, want 250", got.AdjustedWidthMM)
	}
	if got.AdjustedHeightMM == nil || *got.AdjustedHeightMM != 280 {
		t.Errorf("adjusted_height_mm = %v, want 280", got.AdjustedHeightMM)
	}
	// The effective width should reflect the adjustment.
	if got.EffectiveWidthMM() != 250 {
		t.Errorf("EffectiveWidthMM = %v, want 250 (adjusted)", got.EffectiveWidthMM())
	}
}

func TestResetContainerAdjusted(t *testing.T) {
	ts, store, container := newFitTestServer(t)

	adjW, adjH := 250.0, 280.0
	body, _ := json.Marshal(map[string]any{
		"container_uuid":    container.ContainerUUID,
		"adjusted_width_mm": 250.0, "adjusted_height_mm": 280.0,
	})
	// Seed the adjustment through the canvas-position endpoint first.
	resp, err := http.Post(ts.URL+"/api/shelves/canvas-position", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("POST canvas-position: %v", err)
	}
	resp.Body.Close()

	// Sanity: it's adjusted now.
	if got, _ := store.GetContainerByUUID(context.Background(), container.ContainerUUID); !got.IsAdjusted() {
		t.Fatalf("expected the container to be adjusted before reset (w=%v h=%v)", adjW, adjH)
	}

	// Reset to physical.
	resetBody, _ := json.Marshal(map[string]any{"container_uuid": container.ContainerUUID})
	resp, err = http.Post(ts.URL+"/api/containers/reset-adjusted", "application/json", bytes.NewReader(resetBody))
	if err != nil {
		t.Fatalf("POST reset-adjusted: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("reset status = %d, want 200", resp.StatusCode)
	}

	got, _ := store.GetContainerByUUID(context.Background(), container.ContainerUUID)
	if got.AdjustedWidthMM != nil || got.AdjustedHeightMM != nil {
		t.Errorf("expected adjusted dims cleared, got w=%v h=%v", got.AdjustedWidthMM, got.AdjustedHeightMM)
	}
	if got.IsAdjusted() {
		t.Error("expected the container to be un-adjusted after reset")
	}
	// Effective dims fall back to the physical values.
	if got.EffectiveWidthMM() != 300 {
		t.Errorf("EffectiveWidthMM = %v, want 300 (physical after reset)", got.EffectiveWidthMM())
	}
}

func TestToggleBookMissing(t *testing.T) {
	ts, store, container := newFitTestServer(t)

	book := &models.Book{
		Title:       "Missing-able",
		SpineLength: 200, SpineWidth: 100, SpineDepth: 20,
		LastLocation: container.ContainerUUID,
		IsCheckedIn:  true,
	}
	if err := store.CreateBook(context.Background(), book); err != nil {
		t.Fatalf("CreateBook: %v", err)
	}

	post := func(isMissing *bool) {
		body, _ := json.Marshal(map[string]any{"book_uuid": book.BookUUID, "is_missing": isMissing})
		resp, err := http.Post(ts.URL+"/api/books/missing", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatalf("POST /api/books/missing: %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}
	}

	yes, no := true, false
	post(&yes)
	if got, _ := store.GetBookByUUID(context.Background(), book.BookUUID); !got.IsMissing {
		t.Error("expected the book to be marked missing")
	}
	post(&no)
	if got, _ := store.GetBookByUUID(context.Background(), book.BookUUID); got.IsMissing {
		t.Error("expected the book to be un-missing")
	}
}

// The test container is 300×300mm; the virtual-rect position (mm, relative to
// the physical rect's top-left) round-trips through the canvas-position endpoint.
func TestCanvasPosition_AdjustedPositionRoundTrip(t *testing.T) {
	ts, store, container := newFitTestServer(t)

	body, _ := json.Marshal(map[string]any{
		"container_uuid": container.ContainerUUID,
		"canvas_x":       5.0, "canvas_y": 5.0, "canvas_w": 300.0, "canvas_h": 300.0,
		"adjusted_x_mm": 20.0, "adjusted_y_mm": 30.0,
	})
	resp, err := http.Post(ts.URL+"/api/shelves/canvas-position", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("POST canvas-position: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	got, err := store.GetContainerByUUID(context.Background(), container.ContainerUUID)
	if err != nil {
		t.Fatalf("GetContainerByUUID: %v", err)
	}
	if got.AdjustedXMM == nil || *got.AdjustedXMM != 20 {
		t.Errorf("adjusted_x_mm = %v, want 20", got.AdjustedXMM)
	}
	if got.AdjustedYMM == nil || *got.AdjustedYMM != 30 {
		t.Errorf("adjusted_y_mm = %v, want 30", got.AdjustedYMM)
	}
}

// A virtual-rect anchor outside the physical rect is rejected (400).
func TestCanvasPosition_AdjustedPositionOutOfBounds(t *testing.T) {
	ts, _, container := newFitTestServer(t)

	// The container is 300×300mm — an offset of 500mm is outside it.
	body, _ := json.Marshal(map[string]any{
		"container_uuid": container.ContainerUUID,
		"adjusted_x_mm":  500.0, "adjusted_y_mm": 0.0,
	})
	resp, err := http.Post(ts.URL+"/api/shelves/canvas-position", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("POST canvas-position: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
}

// Reset-to-physical also clears the stored virtual-rect position.
func TestResetContainerAdjusted_ClearsPosition(t *testing.T) {
	ts, store, container := newFitTestServer(t)

	body, _ := json.Marshal(map[string]any{
		"container_uuid":    container.ContainerUUID,
		"adjusted_width_mm": 250.0,
		"adjusted_x_mm":     20.0,
		"adjusted_y_mm":     30.0,
	})
	resp, err := http.Post(ts.URL+"/api/shelves/canvas-position", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("POST canvas-position: %v", err)
	}
	resp.Body.Close()

	resetBody, _ := json.Marshal(map[string]any{"container_uuid": container.ContainerUUID})
	resp, err = http.Post(ts.URL+"/api/containers/reset-adjusted", "application/json", bytes.NewReader(resetBody))
	if err != nil {
		t.Fatalf("POST reset-adjusted: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("reset status = %d, want 200", resp.StatusCode)
	}

	got, _ := store.GetContainerByUUID(context.Background(), container.ContainerUUID)
	if got.AdjustedWidthMM != nil || got.AdjustedXMM != nil || got.AdjustedYMM != nil {
		t.Errorf("expected all adjusted fields cleared, got w=%v x=%v y=%v",
			got.AdjustedWidthMM, got.AdjustedXMM, got.AdjustedYMM)
	}
}

// TestSuggestLocation_ReturnsWrapper pins the 200 response contract: data is the
// FitSuggestionResponse object (data.suggestions ranked array + any_fit_found), the
// same shape the 409 fit-block bodies carry. Earlier builds returned the bare
// suggestions array here, and the "Store This Book" modal's res.data.suggestions
// read was silently empty — the chips never rendered. The frontend accepts both
// shapes; this test guards the canonical one.
func TestSuggestLocation_ReturnsWrapper(t *testing.T) {
	s, _, container := newFitTestServer(t)

	// A book that fits the 300×300×300 A-1 with comfortable clearance.
	status, raw := postJSON(t, s.URL+"/api/books/suggest-location", map[string]any{
		"spine_length": 200.0,
		"spine_width":  100.0,
		"spine_depth":  20.0,
	})
	if status != http.StatusOK {
		t.Fatalf("suggest-location status = %d, want 200 (body: %s)", status, raw)
	}

	var out struct {
		Success bool `json:"success"`
		Data    struct {
			AnyFitFound bool `json:"any_fit_found"`
			Suggestions []struct {
				ContainerUUID string `json:"container_uuid"`
				DisplayLabel  string `json:"display_label"`
				Fits          bool   `json:"fits"`
			} `json:"suggestions"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal: %v (body: %s)", err, raw)
	}
	if !out.Success {
		t.Fatalf("success = false, want true (body: %s)", raw)
	}
	if !out.Data.AnyFitFound {
		t.Fatalf("any_fit_found = false, want true (body: %s)", raw)
	}
	if len(out.Data.Suggestions) != 1 {
		t.Fatalf("len(suggestions) = %d, want 1 (body: %s)", len(out.Data.Suggestions), raw)
	}
	if got := out.Data.Suggestions[0].ContainerUUID; got != container.ContainerUUID {
		t.Fatalf("suggestions[0].container_uuid = %q, want %q", got, container.ContainerUUID)
	}
	if got := out.Data.Suggestions[0].DisplayLabel; got != "A-1" {
		t.Fatalf("suggestions[0].display_label = %q, want \"A-1\"", got)
	}
	if !out.Data.Suggestions[0].Fits {
		t.Fatalf("suggestions[0].fits = false, want true")
	}
}

// A book with incomplete dimensions passes the fit check against EVERY
// container (unknown axes are skipped by the engine), so the endpoint lifts
// the normal 8-item cap and lists them ALL (a dimension-less check-in
// lists all containers rather than "no space").
func TestSuggestLocation_NoDimsListsAll(t *testing.T) {
	ts, store, container := newFitTestServer(t)
	for i := 2; i <= 10; i++ {
		c := &models.Container{
			BelongsToShelf: container.BelongsToShelf,
			DisplayLabel:   fmt.Sprintf("A-%d", i),
			Width:          300, Height: 300, Depth: 300,
		}
		if err := store.CreateContainer(context.Background(), c); err != nil {
			t.Fatalf("CreateContainer A-%d: %v", i, err)
		}
	}

	status, raw := postJSON(t, ts.URL+"/api/books/suggest-location", map[string]any{})
	if status != http.StatusOK {
		t.Fatalf("suggest-location status = %d, want 200 (body: %s)", status, raw)
	}

	var out struct {
		Success bool `json:"success"`
		Data    struct {
			AnyFitFound bool `json:"any_fit_found"`
			Suggestions []struct {
				ContainerUUID string `json:"container_uuid"`
			} `json:"suggestions"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal: %v (body: %s)", err, raw)
	}
	if !out.Data.AnyFitFound {
		t.Fatalf("any_fit_found = false, want true (body: %s)", raw)
	}
	if len(out.Data.Suggestions) != 10 {
		t.Fatalf("len(suggestions) = %d, want 10 — the 8-item cap must not apply to a dimension-less book (body: %s)", len(out.Data.Suggestions), raw)
	}
}
