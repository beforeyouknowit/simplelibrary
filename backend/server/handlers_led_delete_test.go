// Tests for the single-mapping delete endpoint (the Edit LED Strip modal's
// "Delete this mapping" action).
package server_test

import (
	"context"
	"io"
	"net/http"
	"testing"

	"simplelibrary/models"
)

// deleteRequest performs a DELETE request, failing the test on transport errors.
func deleteRequest(t *testing.T, url string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodDelete, url, nil)
	if err != nil {
		t.Fatalf("new DELETE request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("DELETE %s: %v", url, err)
	}
	return resp
}

// TestDeleteLEDMapping covers the mapping delete route: a non-DELETE method is
// rejected, an empty UUID is a 400, a real UUID is a 200 and removes the row,
// and a repeat delete is a 404.
func TestDeleteLEDMapping(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	if err := store.CreateLEDMapping(ctx, &models.LEDMapping{
		MappingUUID:        "map-del-1",
		BelongsToContainer: "container-del",
		ControllerUUID:     "ctrl-del",
		PixelStart:         0,
		PixelEnd:           9,
	}); err != nil {
		t.Fatalf("seed mapping: %v", err)
	}

	ts := newControllerTestServer(t, store, nil)

	// A non-DELETE method on the item path is rejected.
	resp, err := http.Get(ts.URL + "/api/led-mappings/map-del-1")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET status = %d, want 405", resp.StatusCode)
	}

	// An empty UUID is a 400.
	resp = deleteRequest(t, ts.URL+"/api/led-mappings/")
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("empty uuid status = %d, want 400", resp.StatusCode)
	}

	// Happy path: 200 + the row is gone.
	resp = deleteRequest(t, ts.URL+"/api/led-mappings/map-del-1")
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", resp.StatusCode, body)
	}
	if _, err := store.GetLEDMappingByUUID(ctx, "map-del-1"); err == nil {
		t.Error("mapping should be gone after delete")
	}

	// A second delete is a 404.
	resp = deleteRequest(t, ts.URL+"/api/led-mappings/map-del-1")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("re-delete status = %d, want 404", resp.StatusCode)
	}
}
