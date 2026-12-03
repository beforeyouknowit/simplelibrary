// Handler tests for the physical-dimension save's shrink-overflow guard
// (ticket 89): the 409 block on a physical shrink that would strand residents
// (with and without a canvas adjustment), the force + override/inbox
// resolutions, the clamp of an oversized adjustment + its normalisation to
// null, and the growth no-op. Reuses the shared overflow helpers.
package server_test

import (
	"context"
	"net/http"
	"testing"
)

// With a canvas adjustment present, a no-adjustment-free physical shrink of a
// container whose residents no longer fit is blocked with a 409 and nothing is
// persisted (the physical change included).
func TestContainerDimensions_ShrinkPhysical_409NothingPersisted(t *testing.T) {
	ts, store, container := newFitTestServer(t)
	ctx := context.Background()
	// 4 × 30mm = 120mm of spine in the 300mm container (no adjustment).
	uuids := seedOverflowBooks(t, store, container.ContainerUUID, 4, 30)

	status, raw := postJSON(t, ts.URL+"/api/containers/dimensions", map[string]any{
		"container_uuid": container.ContainerUUID, "width": 100, "height": 300,
	})
	if status != http.StatusConflict {
		t.Fatalf("status = %d, want 409 (body=%s)", status, raw)
	}
	d := decodeShrink(t, raw)
	if len(d.OverflowBooks) != 1 {
		t.Fatalf("overflow_books = %d, want 1", len(d.OverflowBooks))
	}
	// Nothing was persisted: the physical width is unchanged.
	if got, _ := store.GetContainerByUUID(ctx, container.ContainerUUID); got.Width != 300 {
		t.Errorf("physical width was persisted despite the 409: %v, want 300", got.Width)
	}
	if got, _ := store.GetBookByUUID(ctx, uuids[3]); got.LastLocation != container.ContainerUUID {
		t.Errorf("book was mutated despite the 409: loc=%q", got.LastLocation)
	}
}

func TestContainerDimensions_ShrinkPhysical_ForceOverride(t *testing.T) {
	ts, store, container := newFitTestServer(t)
	ctx := context.Background()
	uuids := seedOverflowBooks(t, store, container.ContainerUUID, 4, 30)

	if status, raw := postJSON(t, ts.URL+"/api/containers/dimensions", map[string]any{
		"container_uuid": container.ContainerUUID, "width": 100, "height": 300,
	}); status != http.StatusConflict {
		t.Fatalf("first status = %d, want 409 (body=%s)", status, raw)
	}
	status, raw := postJSON(t, ts.URL+"/api/containers/dimensions", map[string]any{
		"container_uuid": container.ContainerUUID, "width": 100, "height": 300,
		"force": true, "resolution": "override",
	})
	if status != http.StatusOK {
		t.Fatalf("force status = %d, want 200 (body=%s)", status, raw)
	}
	if got, _ := store.GetContainerByUUID(ctx, container.ContainerUUID); got.Width != 100 {
		t.Errorf("physical shrink was not applied: width=%v, want 100", got.Width)
	}
	if got, _ := store.GetBookByUUID(ctx, uuids[3]); !got.FitOverride {
		t.Error("overflow book was not flagged FitOverride=true")
	}
	if got, _ := store.GetBookByUUID(ctx, uuids[0]); got.FitOverride {
		t.Error("a non-overflow book was flagged FitOverride")
	}
}

func TestContainerDimensions_ShrinkPhysical_ForceInbox(t *testing.T) {
	ts, store, container := newFitTestServer(t)
	ctx := context.Background()
	uuids := seedOverflowBooks(t, store, container.ContainerUUID, 4, 30)

	if status, _ := postJSON(t, ts.URL+"/api/containers/dimensions", map[string]any{
		"container_uuid": container.ContainerUUID, "width": 100, "height": 300,
	}); status != http.StatusConflict {
		t.Fatalf("first status = %d, want 409", status)
	}
	status, raw := postJSON(t, ts.URL+"/api/containers/dimensions", map[string]any{
		"container_uuid": container.ContainerUUID, "width": 100, "height": 300,
		"force": true, "resolution": "inbox",
	})
	if status != http.StatusOK {
		t.Fatalf("force status = %d, want 200 (body=%s)", status, raw)
	}
	if got, _ := store.GetContainerByUUID(ctx, container.ContainerUUID); got.Width != 100 {
		t.Errorf("physical shrink was not applied: width=%v, want 100", got.Width)
	}
	// The popped (rightmost) book loses its location.
	if got, _ := store.GetBookByUUID(ctx, uuids[3]); got.LastLocation != "" {
		t.Errorf("popped book still has a location: %q", got.LastLocation)
	}
}

// The inversion fix: a canvas adjustment larger than the (shrunken) physical is
// clamped back inside it; when the clamp makes it equal the physical with no
// offset it normalises to null. No residents → no overflow → 200.
func TestContainerDimensions_ClampOversizedAdjustment_Normalises(t *testing.T) {
	ts, store, container := newFitTestServer(t)
	ctx := context.Background()
	adjW, adjH := 250.0, 250.0
	c, err := store.GetContainerByUUID(ctx, container.ContainerUUID)
	if err != nil {
		t.Fatalf("GetContainerByUUID: %v", err)
	}
	c.AdjustedWidthMM, c.AdjustedHeightMM = &adjW, &adjH
	if err := store.UpdateContainer(ctx, c); err != nil {
		t.Fatalf("seed adjustment: %v", err)
	}

	// Shrink the physical to 200: the 250 adjustment is now oversized.
	status, raw := postJSON(t, ts.URL+"/api/containers/dimensions", map[string]any{
		"container_uuid": container.ContainerUUID, "width": 200, "height": 200,
	})
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", status, raw)
	}
	got, _ := store.GetContainerByUUID(ctx, container.ContainerUUID)
	if got.Width != 200 || got.Height != 200 {
		t.Errorf("physical = %vx%v, want 200x200", got.Width, got.Height)
	}
	// 250 clamped to 200 == physical with no offset → normalised to null.
	if got.AdjustedWidthMM != nil || got.AdjustedHeightMM != nil || got.AdjustedXMM != nil || got.AdjustedYMM != nil {
		t.Errorf("adjustment not normalised to null: w=%v h=%v x=%v y=%v",
			got.AdjustedWidthMM, got.AdjustedHeightMM, got.AdjustedXMM, got.AdjustedYMM)
	}
}

// A grow must never block, and must leave a (still-valid, smaller) adjustment
// untouched.
func TestContainerDimensions_GrowthNoBlock(t *testing.T) {
	ts, store, container := newFitTestServer(t)
	ctx := context.Background()
	adjW, adjH := 250.0, 250.0
	c, err := store.GetContainerByUUID(ctx, container.ContainerUUID)
	if err != nil {
		t.Fatalf("GetContainerByUUID: %v", err)
	}
	c.AdjustedWidthMM, c.AdjustedHeightMM = &adjW, &adjH
	if err := store.UpdateContainer(ctx, c); err != nil {
		t.Fatalf("seed adjustment: %v", err)
	}

	status, raw := postJSON(t, ts.URL+"/api/containers/dimensions", map[string]any{
		"container_uuid": container.ContainerUUID, "width": 400, "height": 400,
	})
	if status != http.StatusOK {
		t.Fatalf("grow status = %d, want 200 (body=%s)", status, raw)
	}
	got, _ := store.GetContainerByUUID(ctx, container.ContainerUUID)
	if got.Width != 400 {
		t.Errorf("physical width = %v, want 400", got.Width)
	}
	// The adjustment (250) is still smaller than the physical (400) → kept.
	if got.AdjustedWidthMM == nil || *got.AdjustedWidthMM != 250 {
		t.Errorf("a grow clobbered the adjustment: %v, want 250", got.AdjustedWidthMM)
	}
}
