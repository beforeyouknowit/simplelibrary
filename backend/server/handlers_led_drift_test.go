// Drift tests for the adopt-configuration endpoints: the user swaps the
// physical strip on a WLED controller (different type, shorter/longer), the
// inspect poll must surface the drift, and the save must reconcile the
// mappings exactly as warned (shrank → removed, still fits → kept).
package server_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"simplelibrary/database"
	"simplelibrary/models"
)

// driftDevice serves a one-stripped box whose declaration is controlled by
// the test (two outputs: a 1-pixel dummy at index 0, the strip at index 1).
func driftDevice(t *testing.T, stripType, stripLen int) *httptest.Server {
	t.Helper()
	cfg := fmt.Sprintf(`{"hw":{"led":{"total":%d,"ins":[`+
		`{"start":0,"len":1,"pin":[5],"type":22,"drv":0},`+
		`{"start":1,"len":%d,"pin":[16],"type":%d,"drv":0}]}}}`, stripLen+1, stripLen, stripType)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/json":
			fmt.Fprint(w, `{"wled":{"name":"WLED-Bench","ver":"16.0.1"},"state":{"on":false,"seg":[{"id":0}]}}`)
		case "/json/cfg":
			fmt.Fprint(w, cfg)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func seedDriftController(t *testing.T, store database.Store, lanURL string, baseline models.WLEDOutputBinding, mappings ...models.LEDMapping) {
	t.Helper()
	ctrl := &models.LEDController{
		ControllerUUID:   "ctrl-drift",
		Name:             "Drift Bench",
		LANURL:           lanURL,
		ControllerType:   models.LEDControllerWLED,
		Configured:       true,
		ConfirmedOutputs: []models.WLEDOutputBinding{baseline},
	}
	if err := store.CreateLEDController(context.Background(), ctrl); err != nil {
		t.Fatalf("seed controller: %v", err)
	}
	for i := range mappings {
		mappings[i].MappingUUID = fmt.Sprintf("map-%d", i)
		mappings[i].ControllerUUID = "ctrl-drift"
		mappings[i].BelongsToContainer = "container-drift"
		mappings[i].Output = baseline.Index
		if err := store.CreateLEDMapping(context.Background(), &mappings[i]); err != nil {
			t.Fatalf("seed mapping %d: %v", i, err)
		}
	}
}

// The user swapped in a DIFFERENT, SHORTER strip: the inspect must report
// the drift (names + lengths + how many mappings a save would remove).
func TestInspectLEDController_StripSwappedDrift(t *testing.T) {
	store := newTestStore(t)
	device := driftDevice(t, 30, 10) // now: SK6812 RGBW, 10 px
	seedDriftController(t, store, device.URL,
		models.WLEDOutputBinding{Index: 1, Label: "Output 2", PixelStart: 1, PixelEnd: 30, Type: 22, PixelLen: 30},
		models.LEDMapping{PixelStart: 1, PixelEnd: 15}, // overflows the new 1..10
		models.LEDMapping{PixelStart: 2, PixelEnd: 8},  // still fits
	)
	ts := newControllerTestServer(t, store, nil)

	resp, err := http.Get(ts.URL + "/api/led-controllers/inspect?lan_url=" + device.URL + "&controller_uuid=ctrl-drift")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	var body struct {
		Success bool   `json:"success"`
		Error   string `json:"error"`
		Data    struct {
			Changes []struct {
				Index       int    `json:"index"`
				TypeChanged bool   `json:"type_changed"`
				OldName     string `json:"old_type_name"`
				NewName     string `json:"new_type_name"`
				OldLen      int    `json:"old_len"`
				NewLen      int    `json:"new_len"`
				Mappings    int    `json:"mappings"`
				Reset       int    `json:"reset"`
			} `json:"changes"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !body.Success {
		t.Fatalf("success = false: %q", body.Error)
	}
	if len(body.Data.Changes) != 1 {
		t.Fatalf("changes = %d, want 1 (%#v)", len(body.Data.Changes), body.Data.Changes)
	}
	c := body.Data.Changes[0]
	if c.Index != 1 || !c.TypeChanged {
		t.Errorf("change = %+v, want output 1 with a type change", c)
	}
	if c.OldName != "WS281x RGB" || c.NewName != "SK6812/WS2814 RGBW" {
		t.Errorf("names = %q → %q, want WS281x RGB → SK6812/WS2814 RGBW", c.OldName, c.NewName)
	}
	if c.OldLen != 30 || c.NewLen != 10 {
		t.Errorf("lens = %d → %d, want 30 → 10", c.OldLen, c.NewLen)
	}
	if c.Mappings != 2 || c.Reset != 1 {
		t.Errorf("mappings/reset = %d/%d, want 2 bound, 1 overflowing the new range", c.Mappings, c.Reset)
	}
}

// No drift (same type, same length) → no changes key at all.
func TestInspectLEDController_NoDrift(t *testing.T) {
	store := newTestStore(t)
	device := driftDevice(t, 22, 30)
	seedDriftController(t, store, device.URL,
		models.WLEDOutputBinding{Index: 1, Label: "Output 2", PixelStart: 1, PixelEnd: 30, Type: 22, PixelLen: 30},
		models.LEDMapping{PixelStart: 1, PixelEnd: 30},
	)
	ts := newControllerTestServer(t, store, nil)

	resp, err := http.Get(ts.URL + "/api/led-controllers/inspect?lan_url=" + device.URL + "&controller_uuid=ctrl-drift")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if strings.Contains(string(raw), `"changes"`) {
		t.Errorf("unexpected changes in the response: %s", string(raw))
	}
}

// The save performs what the warning promised: the overflowing mapping is
// removed, the fitting one is kept, and the new baseline is persisted.
func TestConfigureLEDController_ShrunkStripResetsMappings(t *testing.T) {
	store := newTestStore(t)
	device := driftDevice(t, 30, 10)
	seedDriftController(t, store, device.URL,
		models.WLEDOutputBinding{Index: 1, Label: "Output 2", PixelStart: 1, PixelEnd: 30, Type: 22, PixelLen: 30},
		models.LEDMapping{PixelStart: 1, PixelEnd: 15}, // overflows 1..10 → removed
		models.LEDMapping{PixelStart: 2, PixelEnd: 8},  // fits → kept
	)
	ts := newControllerTestServer(t, store, nil)

	// The client confirms ranges that fit the NEW declaration.
	resp, err := http.Post(ts.URL+"/api/led-controllers/configure", "application/json",
		strings.NewReader(`{"controller_uuid":"ctrl-drift","confirmed_outputs":[
			{"index":0,"pixel_start":0,"pixel_end":0},
			{"index":1,"pixel_start":1,"pixel_end":10}]}`))
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	var body controllerAPIResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if removed, _ := body.Data["removed_mappings"].(float64); removed != 1 {
		t.Errorf("removed_mappings = %v, want 1", body.Data["removed_mappings"])
	}

	left, err := store.ListLEDMappingsByController(context.Background(), "ctrl-drift")
	if err != nil {
		t.Fatalf("list mappings: %v", err)
	}
	if len(left) != 1 || left[0].PixelEnd != 8 {
		t.Errorf("remaining mappings = %#v, want only the 2-8 one", left)
	}

	saved, err := store.GetLEDControllerByUUID(context.Background(), "ctrl-drift")
	if err != nil {
		t.Fatalf("read controller: %v", err)
	}
	for _, b := range saved.ConfirmedOutputs {
		if b.Index == 1 {
			if b.Type != 30 || b.PixelLen != 10 {
				t.Errorf("saved baseline = type %d len %d, want the device's new declaration (30/10)", b.Type, b.PixelLen)
			}
		}
	}
}

// A LONGER strip (same or different type) keeps every mapping that still fits.
func TestConfigureLEDController_LongerStripKeepsMappings(t *testing.T) {
	store := newTestStore(t)
	device := driftDevice(t, 30, 30) // type changed, grew 10 → 30
	seedDriftController(t, store, device.URL,
		models.WLEDOutputBinding{Index: 1, Label: "Output 2", PixelStart: 1, PixelEnd: 10, Type: 22, PixelLen: 10},
		models.LEDMapping{PixelStart: 1, PixelEnd: 5}, // fits 1..30 → kept
	)
	ts := newControllerTestServer(t, store, nil)

	resp, err := http.Post(ts.URL+"/api/led-controllers/configure", "application/json",
		strings.NewReader(`{"controller_uuid":"ctrl-drift","confirmed_outputs":[
			{"index":0,"pixel_start":0,"pixel_end":0},
			{"index":1,"pixel_start":1,"pixel_end":30}]}`))
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	var body controllerAPIResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if removed, _ := body.Data["removed_mappings"].(float64); removed != 0 {
		t.Errorf("removed_mappings = %v, want 0 (the mapping still fits)", body.Data["removed_mappings"])
	}
	left, _ := store.ListLEDMappingsByController(context.Background(), "ctrl-drift")
	if len(left) != 1 {
		t.Errorf("remaining mappings = %d, want 1", len(left))
	}
}
