// Handler tests for the shrink-overflow guard: the 409 block on a
// container shrink/resize that would strand residents, the force + "override"
// and force + "inbox" resolutions, and reset-to-physical overflow.
package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"testing"

	"simplelibrary/database"
	"simplelibrary/models"
)

// seedOverflowBooks creates n books (each `depth` mm of spine depth, 100mm tall)
// in the container. Titles are alphabetical so the title-ordered ListBooks
// fallback agrees with creation (stack) order even when second-resolution
// timestamps tie. Returns the UUIDs in creation (left→right) order.
func seedOverflowBooks(t *testing.T, store database.Store, containerUUID string, n int, depth float64) []string {
	t.Helper()
	uuids := make([]string, 0, n)
	for i := 0; i < n; i++ {
		b := &models.Book{
			Title:       fmt.Sprintf("Book %c", 'A'+i),
			SpineLength: 100, SpineWidth: 20, SpineDepth: depth,
			LastLocation: containerUUID,
			IsCheckedIn:  true,
		}
		if err := store.CreateBook(context.Background(), b); err != nil {
			t.Fatalf("CreateBook %d: %v", i, err)
		}
		uuids = append(uuids, b.BookUUID)
	}
	return uuids
}

// postJSON POSTs a JSON body and returns the status code and raw body.
func postJSON(t *testing.T, url string, body any) (int, []byte) {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	resp, err := http.Post(url, "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s response: %v", url, err)
	}
	return resp.StatusCode, raw
}

type apiResp struct {
	Success bool            `json:"success"`
	Error   string          `json:"error"`
	Data    json.RawMessage `json:"data"`
}

// shrinkData is the 409 payload the shrink-overflow guard returns.
type shrinkData struct {
	OverflowBooks   []models.Book `json:"overflow_books"`
	NewWidthMM      float64       `json:"new_width_mm"`
	NewHeightMM     float64       `json:"new_height_mm"`
	CurrentWidthMM  float64       `json:"current_width_mm"`
	CurrentHeightMM float64       `json:"current_height_mm"`
}

func decodeShrink(t *testing.T, raw []byte) shrinkData {
	t.Helper()
	var out apiResp
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	var d shrinkData
	if err := json.Unmarshal(out.Data, &d); err != nil {
		t.Fatalf("decode 409 data: %v", err)
	}
	return d
}

func TestCanvasPosition_ShrinkOverflow_409NothingPersisted(t *testing.T) {
	ts, store, container := newFitTestServer(t)
	ctx := context.Background()
	// 4 × 30mm = 120mm of spine in the 300mm container.
	uuids := seedOverflowBooks(t, store, container.ContainerUUID, 4, 30)

	status, raw := postJSON(t, ts.URL+"/api/shelves/canvas-position", map[string]any{
		"container_uuid":    container.ContainerUUID,
		"adjusted_width_mm": 100,
	})
	if status != http.StatusConflict {
		t.Fatalf("status = %d, want 409 (body=%s)", status, raw)
	}

	d := decodeShrink(t, raw)
	if len(d.OverflowBooks) != 1 {
		t.Fatalf("overflow_books = %d, want 1", len(d.OverflowBooks))
	}
	// Positional (the default) pops rightmost-first: "Book D", the last created.
	if d.OverflowBooks[0].BookUUID != uuids[3] {
		t.Errorf("overflow book = %q, want the rightmost resident", d.OverflowBooks[0].Title)
	}
	if d.NewWidthMM != 100 || d.CurrentWidthMM != 300 {
		t.Errorf("dims = %.0f→%.0f, want 100→300", d.NewWidthMM, d.CurrentWidthMM)
	}

	// Nothing was persisted: the container is un-adjusted and the books are intact.
	if got, _ := store.GetContainerByUUID(ctx, container.ContainerUUID); got.AdjustedWidthMM != nil {
		t.Errorf("container was persisted despite the 409: adjusted_w=%v", *got.AdjustedWidthMM)
	}
	if got, _ := store.GetBookByUUID(ctx, uuids[3]); got.LastLocation != container.ContainerUUID || got.FitOverride {
		t.Errorf("book was mutated despite the 409: loc=%q override=%v", got.LastLocation, got.FitOverride)
	}
}

func TestCanvasPosition_ShrinkOverflow_ForceOverride(t *testing.T) {
	ts, store, container := newFitTestServer(t)
	ctx := context.Background()
	uuids := seedOverflowBooks(t, store, container.ContainerUUID, 4, 30)
	before, err := store.GetBookByUUID(ctx, uuids[3])
	if err != nil {
		t.Fatalf("GetBookByUUID: %v", err)
	}

	// First: blocked.
	if status, raw := postJSON(t, ts.URL+"/api/shelves/canvas-position", map[string]any{
		"container_uuid": container.ContainerUUID, "adjusted_width_mm": 100,
	}); status != http.StatusConflict {
		t.Fatalf("first status = %d, want 409 (body=%s)", status, raw)
	}

	// Then: force + override.
	status, raw := postJSON(t, ts.URL+"/api/shelves/canvas-position", map[string]any{
		"container_uuid": container.ContainerUUID, "adjusted_width_mm": 100,
		"force": true, "resolution": "override",
	})
	if status != http.StatusOK {
		t.Fatalf("force status = %d, want 200 (body=%s)", status, raw)
	}

	if got, _ := store.GetContainerByUUID(ctx, container.ContainerUUID); got.AdjustedWidthMM == nil || *got.AdjustedWidthMM != 100 {
		t.Errorf("resize was not applied: adjusted_w=%v, want 100", got.AdjustedWidthMM)
	}
	if got, _ := store.GetBookByUUID(ctx, uuids[3]); !got.FitOverride {
		t.Error("overflow book was not flagged FitOverride=true")
	}
	if got, _ := store.GetBookByUUID(ctx, uuids[0]); got.FitOverride {
		t.Error("a non-overflow book was flagged FitOverride")
	}
	// Flag-only write: the stack order (updated_at) must be untouched.
	after, _ := store.GetBookByUUID(ctx, uuids[3])
	if !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Errorf("updated_at changed: %v -> %v (stack order would shift)", before.UpdatedAt, after.UpdatedAt)
	}
}

func TestCanvasPosition_ShrinkOverflow_ForceInbox(t *testing.T) {
	ts, store, container := newFitTestServer(t)
	ctx := context.Background()
	uuids := seedOverflowBooks(t, store, container.ContainerUUID, 4, 30)
	// Mark B missing so we can verify its flags survive the inbox move.
	if err := store.UpdateBookMissing(ctx, uuids[1], true); err != nil {
		t.Fatalf("UpdateBookMissing: %v", err)
	}

	if status, _ := postJSON(t, ts.URL+"/api/shelves/canvas-position", map[string]any{
		"container_uuid": container.ContainerUUID, "adjusted_width_mm": 100,
	}); status != http.StatusConflict {
		t.Fatalf("first status = %d, want 409", status)
	}

	status, raw := postJSON(t, ts.URL+"/api/shelves/canvas-position", map[string]any{
		"container_uuid": container.ContainerUUID, "adjusted_width_mm": 100,
		"force": true, "resolution": "inbox",
	})
	if status != http.StatusOK {
		t.Fatalf("force status = %d, want 200 (body=%s)", status, raw)
	}

	if got, _ := store.GetContainerByUUID(ctx, container.ContainerUUID); got.AdjustedWidthMM == nil || *got.AdjustedWidthMM != 100 {
		t.Errorf("resize was not applied: adjusted_w=%v, want 100", got.AdjustedWidthMM)
	}

	// D was popped: location cleared, override cleared, checked-in preserved.
	d, _ := store.GetBookByUUID(ctx, uuids[3])
	if d.LastLocation != "" {
		t.Errorf("popped book still has a location: %q", d.LastLocation)
	}
	if d.FitOverride {
		t.Error("popped book should have its fit override cleared")
	}
	if !d.IsCheckedIn {
		t.Error("popped book's checked-in state was not preserved")
	}

	// B (missing) was NOT in the overflow set: it keeps its home.
	b, _ := store.GetBookByUUID(ctx, uuids[1])
	if b.LastLocation != container.ContainerUUID || !b.IsMissing {
		t.Errorf("non-overflow book was disturbed: loc=%q missing=%v", b.LastLocation, b.IsMissing)
	}
}

// A grow (or a change with no shrink) must never block.
func TestCanvasPosition_GrowNoBlock(t *testing.T) {
	ts, store, container := newFitTestServer(t)
	seedOverflowBooks(t, store, container.ContainerUUID, 4, 30)

	status, raw := postJSON(t, ts.URL+"/api/shelves/canvas-position", map[string]any{
		"container_uuid": container.ContainerUUID, "adjusted_width_mm": 350,
	})
	if status != http.StatusOK {
		t.Fatalf("grow status = %d, want 200 (body=%s)", status, raw)
	}
	if got, _ := store.GetContainerByUUID(context.Background(), container.ContainerUUID); got.AdjustedWidthMM == nil || *got.AdjustedWidthMM != 350 {
		t.Errorf("adjustment not persisted: %v", got.AdjustedWidthMM)
	}
}

// Reset-to-physical shrinks when the virtual container was enlarged; the same
// 409 → force flow applies.
func TestResetContainerAdjusted_ShrinkOverflow(t *testing.T) {
	ts, store, container := newFitTestServer(t)
	ctx := context.Background()
	// 6 × 60mm = 360mm: fits a 400mm virtual container, not the 300mm physical one.
	uuids := seedOverflowBooks(t, store, container.ContainerUUID, 6, 60)

	// Enlarge (a grow — no block).
	if status, raw := postJSON(t, ts.URL+"/api/shelves/canvas-position", map[string]any{
		"container_uuid": container.ContainerUUID, "adjusted_width_mm": 400,
	}); status != http.StatusOK {
		t.Fatalf("grow status = %d, want 200 (body=%s)", status, raw)
	}

	// Reset = shrink 400 → 300: blocked.
	status, raw := postJSON(t, ts.URL+"/api/containers/reset-adjusted", map[string]any{
		"container_uuid": container.ContainerUUID,
	})
	if status != http.StatusConflict {
		t.Fatalf("reset status = %d, want 409 (body=%s)", status, raw)
	}
	if got, _ := store.GetContainerByUUID(ctx, container.ContainerUUID); got.AdjustedWidthMM == nil || *got.AdjustedWidthMM != 400 {
		t.Errorf("reset was persisted despite the 409: adjusted_w=%v, want 400", got.AdjustedWidthMM)
	}
	if d := decodeShrink(t, raw); len(d.OverflowBooks) != 1 {
		t.Fatalf("overflow_books = %d, want 1", len(d.OverflowBooks))
	}

	// force + override → 200: reset applied, rightmost book flagged.
	status, raw = postJSON(t, ts.URL+"/api/containers/reset-adjusted", map[string]any{
		"container_uuid": container.ContainerUUID,
		"force":          true, "resolution": "override",
	})
	if status != http.StatusOK {
		t.Fatalf("force reset status = %d, want 200 (body=%s)", status, raw)
	}
	if got, _ := store.GetContainerByUUID(ctx, container.ContainerUUID); got.AdjustedWidthMM != nil {
		t.Errorf("reset was not applied: adjusted_w=%v", *got.AdjustedWidthMM)
	}
	if got, _ := store.GetBookByUUID(ctx, uuids[5]); !got.FitOverride {
		t.Error("overflow book was not flagged")
	}
	if got, _ := store.GetBookByUUID(ctx, uuids[0]); got.FitOverride {
		t.Error("a non-overflow book was flagged")
	}
}
