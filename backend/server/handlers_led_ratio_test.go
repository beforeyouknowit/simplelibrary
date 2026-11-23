// Ratio tests for the Strip Ratio persistence path: the wizard's step saves
// the physical:virtual ratio per confirmed output (POST output-ratio), the
// outputs endpoint joins it onto both the live and the snapshot fallback,
// and an output re-configuration (configure) inherits or resets it by
// whether the strip's declared type changed underneath it.
package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"simplelibrary/database"
	"simplelibrary/models"
)

// ratioOutput is the per-output slice of the wizard's outputs response.
type ratioOutput struct {
	Index            int    `json:"index"`
	Type             int    `json:"type"`
	TypeName         string `json:"type_name"`
	Era              string `json:"era"`
	Ratio            int    `json:"ratio"`
	RatioInvalidated bool   `json:"ratio_invalidated"`
}

type outputsRatioResponse struct {
	Success bool   `json:"success"`
	Error   string `json:"error"`
	Data    struct {
		Outputs struct {
			Outputs []ratioOutput `json:"outputs"`
		} `json:"outputs"`
		Source string `json:"source"`
	} `json:"data"`
}

func getRatioedOutput(t *testing.T, ts *httptest.Server, controllerUUID string, outputIndex int) (ratioOutput, string) {
	t.Helper()
	resp, err := http.Get(ts.URL + "/api/led-controllers/outputs?controller_uuid=" + controllerUUID)
	if err != nil {
		t.Fatalf("GET outputs: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("GET outputs: status = %d, want 200", resp.StatusCode)
	}
	var body outputsRatioResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !body.Success {
		t.Fatalf("GET outputs: success = false, error = %q", body.Error)
	}
	for _, o := range body.Data.Outputs.Outputs {
		if o.Index == outputIndex {
			return o, body.Data.Source
		}
	}
	t.Fatalf("no output with index %d in %#v", outputIndex, body.Data.Outputs.Outputs)
	return ratioOutput{}, ""
}

func savedBindingRatio(t *testing.T, store database.Store, controllerUUID string, outputIndex int) int {
	t.Helper()
	ctrl, err := store.GetLEDControllerByUUID(context.Background(), controllerUUID)
	if err != nil {
		t.Fatalf("read controller: %v", err)
	}
	for _, b := range ctrl.ConfirmedOutputs {
		if b.Index == outputIndex {
			return b.Ratio
		}
	}
	return -1
}

func postOutputRatio(t *testing.T, ts *httptest.Server, body string) int {
	t.Helper()
	resp, err := http.Post(ts.URL+"/api/led-controllers/output-ratio", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("POST output-ratio: %v", err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

// The full save surface: set, overwrite, clear, and every validation branch.
func TestSaveOutputRatio_SaveClearValidate(t *testing.T) {
	store := newTestStore(t)
	device := driftDevice(t, 30, 30) // modern box; the strip is a type-30 output at index 1
	seedDriftController(t, store, device.URL,
		models.WLEDOutputBinding{Index: 1, Label: "Output 2", PixelStart: 1, PixelEnd: 30, Type: 30, PixelLen: 30},
	)
	ts := newControllerTestServer(t, store, nil)

	if status := postOutputRatio(t, ts, `{"controller_uuid":"ctrl-drift","output_index":1,"ratio":3}`); status != 200 {
		t.Fatalf("save 3: status = %d, want 200", status)
	}
	if r := savedBindingRatio(t, store, "ctrl-drift", 1); r != 3 {
		t.Fatalf("saved ratio = %d, want 3", r)
	}

	// A custom (non-table) value overwrites.
	if status := postOutputRatio(t, ts, `{"controller_uuid":"ctrl-drift","output_index":1,"ratio":4}`); status != 200 {
		t.Fatalf("save 4: status = %d, want 200", status)
	}
	if r := savedBindingRatio(t, store, "ctrl-drift", 1); r != 4 {
		t.Errorf("saved ratio = %d, want 4 after overwrite", r)
	}

	// 0 clears back to "unknown".
	if status := postOutputRatio(t, ts, `{"controller_uuid":"ctrl-drift","output_index":1,"ratio":0}`); status != 200 {
		t.Fatalf("clear: status = %d, want 200", status)
	}
	if r := savedBindingRatio(t, store, "ctrl-drift", 1); r != 0 {
		t.Errorf("saved ratio = %d, want 0 after clear", r)
	}

	for body, want := range map[string]int{
		`{"controller_uuid":"ctrl-drift","output_index":1,"ratio":65}`:        400, // implausible
		`{"controller_uuid":"ctrl-drift","output_index":1,"ratio":-3}`:        400,
		`{"controller_uuid":"ctrl-drift","output_index":7,"ratio":3}`:         400, // not a confirmed output
		`{"output_index":1,"ratio":3}`:                                        400, // no uuid
		`{"controller_uuid":"no-such-controller","output_index":1,"ratio":3}`: 404,
	} {
		if status := postOutputRatio(t, ts, body); status != want {
			t.Errorf("POST %s: status = %d, want %d", body, status, want)
		}
	}
}

// A controller whose outputs were never confirmed has no binding to hang a
// ratio on: 409, never a silent create.
func TestSaveOutputRatio_UnconfiguredController(t *testing.T) {
	store := newTestStore(t)
	ctrl := &models.LEDController{
		ControllerUUID: "ctrl-unconfigured",
		Name:           "Unconfigured Bench",
		LANURL:         "http://127.0.0.1:1",
		ControllerType: models.LEDControllerWLED,
		Configured:     false,
	}
	if err := store.CreateLEDController(context.Background(), ctrl); err != nil {
		t.Fatalf("seed controller: %v", err)
	}
	ts := newControllerTestServer(t, store, nil)

	if status := postOutputRatio(t, ts, `{"controller_uuid":"ctrl-unconfigured","output_index":0,"ratio":3}`); status != 409 {
		t.Fatalf("status = %d, want 409 (not configured)", status)
	}
}

// The adopt-configuration modal resaves outputs WITHOUT the ratio field (it
// predates the field): an unchanged strip must keep its saved ratio.
func TestConfigureLEDController_RatioInheritedOnResave(t *testing.T) {
	store := newTestStore(t)
	device := driftDevice(t, 30, 30) // the strip is still a type-30 one
	seedDriftController(t, store, device.URL,
		models.WLEDOutputBinding{Index: 1, Label: "Output 2", PixelStart: 1, PixelEnd: 30, Type: 30, PixelLen: 30, Ratio: 3},
	)
	ts := newControllerTestServer(t, store, nil)

	resp, err := http.Post(ts.URL+"/api/led-controllers/configure", "application/json",
		strings.NewReader(`{"controller_uuid":"ctrl-drift","confirmed_outputs":[
			{"index":0,"pixel_start":0,"pixel_end":0},
			{"index":1,"pixel_start":1,"pixel_end":30}]}`))
	if err != nil {
		t.Fatalf("POST configure: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("configure: status = %d, want 200", resp.StatusCode)
	}

	if r := savedBindingRatio(t, store, "ctrl-drift", 1); r != 3 {
		t.Errorf("saved ratio = %d after resave, want 3 (inherited — the client didn't say)", r)
	}
}

// The strip was swapped (declared type 30 → 22): the old ratio no longer
// describes the output, so the save resets it and the wizard asks again.
func TestConfigureLEDController_TypeChangeResetsRatio(t *testing.T) {
	store := newTestStore(t)
	device := driftDevice(t, 22, 10) // now a 1:1 type, shorter
	seedDriftController(t, store, device.URL,
		models.WLEDOutputBinding{Index: 1, Label: "Output 2", PixelStart: 1, PixelEnd: 30, Type: 30, PixelLen: 30, Ratio: 3},
	)
	ts := newControllerTestServer(t, store, nil)

	resp, err := http.Post(ts.URL+"/api/led-controllers/configure", "application/json",
		strings.NewReader(`{"controller_uuid":"ctrl-drift","confirmed_outputs":[
			{"index":0,"pixel_start":0,"pixel_end":0},
			{"index":1,"pixel_start":1,"pixel_end":10}]}`))
	if err != nil {
		t.Fatalf("POST configure: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("configure: status = %d, want 200", resp.StatusCode)
	}

	if r := savedBindingRatio(t, store, "ctrl-drift", 1); r != 0 {
		t.Errorf("saved ratio = %d after a type 30→22 resave, want 0 (invalidated)", r)
	}
}

// Live read: the saved ratio joins the device's declared outputs, and the
// unbound dummy output gets neither a ratio nor an invalidation flag.
func TestLEDControllerOutputs_JoinsRatioLive(t *testing.T) {
	store := newTestStore(t)
	device := driftDevice(t, 30, 30)
	seedDriftController(t, store, device.URL,
		models.WLEDOutputBinding{Index: 1, Label: "Output 2", PixelStart: 1, PixelEnd: 30, Type: 30, PixelLen: 30, Ratio: 3},
	)
	ts := newControllerTestServer(t, store, nil)

	o, source := getRatioedOutput(t, ts, "ctrl-drift", 1)
	if source != "live" {
		t.Fatalf("source = %q, want live", source)
	}
	if o.Ratio != 3 {
		t.Errorf("output 1 ratio = %d, want 3 (joined from the binding)", o.Ratio)
	}
	if o.Era != "modern" {
		t.Errorf("output 1 era = %q, want modern", o.Era)
	}
	// The unbound dummy: no ratio, no invalidation flag.
	dummy, _ := getRatioedOutput(t, ts, "ctrl-drift", 0)
	if dummy.Ratio != 0 || dummy.RatioInvalidated {
		t.Errorf("unbound output 0 = ratio %d invalidated %v, want 0/false", dummy.Ratio, dummy.RatioInvalidated)
	}
}

// Live read after a strip swap: the saved ratio is zeroed and flagged so the
// UI can say why the step asks again.
func TestLEDControllerOutputs_RatioInvalidatedOnTypeDrift(t *testing.T) {
	store := newTestStore(t)
	device := driftDevice(t, 22, 30) // the box now declares a 1:1 type on that output
	seedDriftController(t, store, device.URL,
		models.WLEDOutputBinding{Index: 1, Label: "Output 2", PixelStart: 1, PixelEnd: 30, Type: 30, PixelLen: 30, Ratio: 3},
	)
	ts := newControllerTestServer(t, store, nil)

	o, source := getRatioedOutput(t, ts, "ctrl-drift", 1)
	if source != "live" {
		t.Fatalf("source = %q, want live", source)
	}
	if o.Ratio != 0 {
		t.Errorf("drifted output ratio = %d, want 0", o.Ratio)
	}
	if !o.RatioInvalidated {
		t.Error("drifted output ratio_invalidated = false, want true")
	}
}

// Unreachable box: the snapshot fallback carries the saved ratio + era.
func TestLEDControllerOutputs_SnapshotJoinsRatio(t *testing.T) {
	store := newTestStore(t)
	ctrl := &models.LEDController{
		ControllerUUID: "ctrl-snap",
		Name:           "Snapshot Bench",
		LANURL:         "http://127.0.0.1:1", // nothing listens there
		ControllerType: models.LEDControllerWLED,
		Configured:     true,
		ConfirmedOutputs: []models.WLEDOutputBinding{{
			Index: 0, Label: "Output 1", PixelStart: 0, PixelEnd: 9,
			Type: 30, PixelLen: 10, Era: "modern", Ratio: 6,
		}},
	}
	if err := store.CreateLEDController(context.Background(), ctrl); err != nil {
		t.Fatalf("seed controller: %v", err)
	}
	ts := newControllerTestServer(t, store, nil)

	o, source := getRatioedOutput(t, ts, "ctrl-snap", 0)
	if source != "snapshot" {
		t.Fatalf("source = %q, want snapshot (the box is unreachable)", source)
	}
	if o.Ratio != 6 {
		t.Errorf("snapshot ratio = %d, want 6", o.Ratio)
	}
	if o.Era != "modern" {
		t.Errorf("snapshot era = %q, want modern", o.Era)
	}
	if o.TypeName == "" {
		t.Error("snapshot type_name is empty, want the era-aware name")
	}
}
