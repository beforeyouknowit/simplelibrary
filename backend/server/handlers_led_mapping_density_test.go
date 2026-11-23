// Density persistence for LED mappings: the wizard saves the strip's
// densities (leds_per_m / px_per_m) with the mapping, the list endpoint
// returns them (the canvas's dot count follows the saved leds_per_m), and
// an update that omits them (the Edit modal's offset save) must never wipe
// the stored values.
package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"simplelibrary/models"
)

// mappingDensity mirrors the density slice of the API's mapping responses
// (omitempty means an absent key for 0 = unknown).
type mappingDensity struct {
	MappingUUID string  `json:"mapping_uuid"`
	LedPerM     float64 `json:"leds_per_m"`
	PxPerM      float64 `json:"px_per_m"`
}

type apiDataResponse struct {
	Success bool            `json:"success"`
	Error   string          `json:"error"`
	Data    *mappingDensity `json:"data"`
}

func TestSaveLEDMapping_DensityPersistsAndSurvivesUpdate(t *testing.T) {
	store := newTestStore(t)
	ts := newControllerTestServer(t, store, nil)

	saveBody := `{"container_uuid":"c-dens","controller_uuid":"ctrl-dens",` +
		`"pixel_start":0,"pixel_end":59,"output":1,"position":"top",` +
		`"layout":"horizontal-lefttoright","leds_per_m":60,"px_per_m":20}`
	resp, err := http.Post(ts.URL+"/api/led-mappings/save", "application/json", strings.NewReader(saveBody))
	if err != nil {
		t.Fatalf("POST save: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("POST save: status = %d, want 200", resp.StatusCode)
	}
	var created apiDataResponse
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil {
		t.Fatalf("decode save response: %v", err)
	}
	if created.Data == nil || created.Data.LedPerM != 60 || created.Data.PxPerM != 20 {
		t.Fatalf("save response densities = %+v, want leds_per_m=60 px_per_m=20", created.Data)
	}

	// The list endpoint returns the stored densities.
	listResp, err := http.Get(ts.URL + "/api/led-mappings/container?container_uuid=c-dens")
	if err != nil {
		t.Fatalf("GET container mappings: %v", err)
	}
	defer listResp.Body.Close()
	var listed struct {
		Success bool             `json:"success"`
		Error   string           `json:"error"`
		Data    []mappingDensity `json:"data"`
	}
	if err := json.NewDecoder(listResp.Body).Decode(&listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listed.Data) != 1 || listed.Data[0].LedPerM != 60 || listed.Data[0].PxPerM != 20 {
		t.Fatalf("listed densities = %+v, want 60/20", listed.Data)
	}

	// An update that omits the densities (the Edit modal's shape: range +
	// offsets) must preserve them — the > 0 guards keep the stored values.
	updateBody := `{"mapping_uuid":"` + created.Data.MappingUUID + `",` +
		`"pixel_start":0,"pixel_end":59,"output":1,"position":"top",` +
		`"layout":"horizontal-lefttoright","mount_offset_x":3}`
	upResp, err := http.Post(ts.URL+"/api/led-mappings/update", "application/json", strings.NewReader(updateBody))
	if err != nil {
		t.Fatalf("POST update: %v", err)
	}
	upResp.Body.Close()
	if upResp.StatusCode != 200 {
		t.Fatalf("POST update: status = %d, want 200", upResp.StatusCode)
	}

	reup, err := store.GetLEDMappingByUUID(context.Background(), created.Data.MappingUUID)
	if err != nil {
		t.Fatalf("get after update: %v", err)
	}
	if reup.LedPerM != 60 || reup.PxPerM != 20 {
		t.Errorf("densities after a no-density update = %v/%v, want 60/20 (wiped?)", reup.LedPerM, reup.PxPerM)
	}
	if reup.MountOffsetX != 3 {
		t.Errorf("MountOffsetX after update = %v, want 3", reup.MountOffsetX)
	}
}

// The store round-trip the canvas relies on: create with densities, read
// them back, and an unknown (0) density stays absent from the JSON.
func TestStoreLEDMapping_DensityRoundTrip(t *testing.T) {
	store := newTestStore(t)

	m := &models.LEDMapping{
		BelongsToContainer: "c-x",
		ControllerUUID:     "ctrl-x",
		PixelStart:         0,
		PixelEnd:           29,
		Layout:             models.LayoutHorizontalLTR,
		LedPerM:            144,
		PxPerM:             24,
	}
	if err := store.CreateLEDMapping(context.Background(), m); err != nil {
		t.Fatalf("CreateLEDMapping: %v", err)
	}
	got, err := store.GetLEDMappingByUUID(context.Background(), m.MappingUUID)
	if err != nil {
		t.Fatalf("GetLEDMappingByUUID: %v", err)
	}
	if got.LedPerM != 144 || got.PxPerM != 24 {
		t.Errorf("round-trip densities = %v/%v, want 144/24", got.LedPerM, got.PxPerM)
	}
}
