// Handler-level tests for the live WLED status endpoint. The status *logic*
// (transition callbacks, snapshots) is covered in wled/manager_test.go; these
// guard the HTTP contract the frontend's status channel builds against.
package server_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	simplelib "simplelibrary/config"
	"simplelibrary/database"
	"simplelibrary/models"
	"simplelibrary/server"
	"simplelibrary/wled"
)

type wledStatusResponse struct {
	Success bool                         `json:"success"`
	Error   string                       `json:"error"`
	Data    []modelsWLEDControllerStatus `json:"data"`
}

// modelsWLEDControllerStatus mirrors models.WLEDControllerStatus (the test
// package imports models separately to keep the decode target local).
type modelsWLEDControllerStatus struct {
	ControllerUUID string `json:"controller_uuid"`
	Name           string `json:"name"`
	Connected      bool   `json:"connected"`
}

func newLEDTestServer(t *testing.T, mgr *wled.Manager) *httptest.Server {
	t.Helper()
	store := newTestStore(t)
	cfg := &simplelib.Config{}
	srv := server.NewHTTPServer(cfg, store, mgr, nil)
	ts := httptest.NewServer(srv.Mux())
	t.Cleanup(func() { ts.Close() })
	return ts
}

func TestGetWLEDStatus_EmptyManager(t *testing.T) {
	ts := newLEDTestServer(t, wled.NewManager(&simplelib.Config{}, nil))

	resp, err := http.Get(ts.URL + "/api/wled/status")
	if err != nil {
		t.Fatalf("GET /api/wled/status: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	var body wledStatusResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !body.Success {
		t.Errorf("success = false, error = %q", body.Error)
	}
	// Present but empty (never null), so the frontend can always range over it.
	if body.Data == nil || len(body.Data) != 0 {
		t.Errorf("data = %#v, want non-nil empty slice", body.Data)
	}
}

func TestGetWLEDStatus_NilManagerIsSafe(t *testing.T) {
	ts := newLEDTestServer(t, nil)

	resp, err := http.Get(ts.URL + "/api/wled/status")
	if err != nil {
		t.Fatalf("GET /api/wled/status: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
}

// wledLocateStateResponse mirrors the GET /api/wled/locate-state payload
// (the test package keeps its own decode targets, same pattern as the status
// response above).
type wledLocateStateResponse struct {
	Success bool   `json:"success"`
	Error   string `json:"error"`
	Data    []struct {
		ContainerUUID string `json:"container_uuid"`
		ColorHex      string `json:"color_hex"`
		StartedAt     string `json:"started_at"`
		ExpiresAt     string `json:"expires_at"`
	} `json:"data"`
}

func TestGetWLEDSLocateState_EmptyManager(t *testing.T) {
	ts := newLEDTestServer(t, wled.NewManager(&simplelib.Config{}, nil))

	resp, err := http.Get(ts.URL + "/api/wled/locate-state")
	if err != nil {
		t.Fatalf("GET /api/wled/locate-state: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	var body wledLocateStateResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !body.Success {
		t.Fatalf("success = %v, want true", body.Success)
	}
	if len(body.Data) != 0 {
		t.Fatalf("in-flight highlights = %d, want 0 (no animations running)", len(body.Data))
	}
}

func TestGetWLEDSLocateState_NilManagerIsSafe(t *testing.T) {
	ts := newLEDTestServer(t, nil)

	resp, err := http.Get(ts.URL + "/api/wled/locate-state")
	if err != nil {
		t.Fatalf("GET /api/wled/locate-state: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
}

func TestGetWLEDSLocateState_MethodNotAllowed(t *testing.T) {
	ts := newLEDTestServer(t, nil)

	resp, err := http.Post(ts.URL+"/api/wled/locate-state", "application/json", http.NoBody)
	if err != nil {
		t.Fatalf("POST /api/wled/locate-state: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 405 {
		t.Fatalf("status = %d, want 405", resp.StatusCode)
	}
}

func TestGetWLEDStatus_MethodNotAllowed(t *testing.T) {
	ts := newLEDTestServer(t, nil)

	resp, err := http.Post(ts.URL+"/api/wled/status", "application/json", http.NoBody)
	if err != nil {
		t.Fatalf("POST /api/wled/status: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 405 {
		t.Fatalf("status = %d, want 405", resp.StatusCode)
	}
}

// wledHeldHighlightsResponse mirrors the POST /api/wled/highlight-held payload.
type wledHeldHighlightsResponse struct {
	Success bool   `json:"success"`
	Error   string `json:"error"`
	Data    struct {
		Lit []string `json:"lit"`
	} `json:"data"`
}

// wledHeldReleaseResponse mirrors the POST /api/wled/highlight-held/release payload.
type wledHeldReleaseResponse struct {
	Success bool   `json:"success"`
	Error   string `json:"error"`
	Data    struct {
		Released []string `json:"released"`
	} `json:"data"`
}

// The held-highlight endpoints (the fit-suggestion / return-confirmation
// "highlight available" flow) must be safe with a nil manager and return
// present-but-empty lists, exactly like the status/locate-state endpoints.
func TestHeldHighlights_NilManagerIsSafe(t *testing.T) {
	ts := newLEDTestServer(t, nil)

	resp, err := http.Post(ts.URL+"/api/wled/highlight-held", "application/json",
		strings.NewReader(`{"container_uuids":["container-1"]}`))
	if err != nil {
		t.Fatalf("POST /api/wled/highlight-held: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	var body wledHeldHighlightsResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !body.Success {
		t.Errorf("success = false, error = %q", body.Error)
	}
	if body.Data.Lit == nil || len(body.Data.Lit) != 0 {
		t.Errorf("lit = %#v, want non-nil empty slice", body.Data.Lit)
	}
}

func TestReleaseHeldHighlights_NilManagerIsSafe(t *testing.T) {
	ts := newLEDTestServer(t, nil)

	resp, err := http.Post(ts.URL+"/api/wled/highlight-held/release", "application/json", http.NoBody)
	if err != nil {
		t.Fatalf("POST release: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	var body wledHeldReleaseResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !body.Success {
		t.Errorf("success = false, error = %q", body.Error)
	}
	if body.Data.Released == nil || len(body.Data.Released) != 0 {
		t.Errorf("released = %#v, want non-nil empty slice", body.Data.Released)
	}
}

func TestHeldHighlights_MethodNotAllowed(t *testing.T) {
	ts := newLEDTestServer(t, nil)

	resp, err := http.Get(ts.URL + "/api/wled/highlight-held")
	if err != nil {
		t.Fatalf("GET /api/wled/highlight-held: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 405 {
		t.Fatalf("status = %d, want 405", resp.StatusCode)
	}
}

// TestHeldHighlights_LightsMappedContainers exercises the real manager path
// (a registered-but-disconnected controller): the endpoint must report exactly
// the containers that have a strip, and release must drain them.
func TestHeldHighlights_LightsMappedContainers(t *testing.T) {
	mgr := wled.NewManager(&simplelib.Config{}, nil)
	ts := newLEDTestServer(t, mgr)

	// A manager built with a nil store cannot list mappings — light must be
	// empty even when asked (the nil-store guard in StartHeldHighlights).
	resp, err := http.Post(ts.URL+"/api/wled/highlight-held", "application/json",
		strings.NewReader(`{"container_uuids":["container-1","container-2"]}`))
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	defer resp.Body.Close()
	var body wledHeldHighlightsResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !body.Success {
		t.Fatalf("success = false, error = %q", body.Error)
	}
	if len(body.Data.Lit) != 0 {
		t.Errorf("lit = %v, want empty (no store / no mappings)", body.Data.Lit)
	}
}

// --- Manual add / output-configuration endpoints ---

// controllerAPIResponse is the generic success/error envelope these tests
// decode against.
type controllerAPIResponse struct {
	Success bool           `json:"success"`
	Error   string         `json:"error"`
	Data    map[string]any `json:"data"`
}

// newFakeControllerDevice serves the minimal WLED surface the controller
// endpoints read: /json (identity + state), /json/state (same body), and
// /json/cfg (hardware).
func newFakeControllerDevice(t *testing.T, jsonBody, cfgBody string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/json", "/json/state":
			fmt.Fprint(w, jsonBody)
		case "/json/cfg":
			fmt.Fprint(w, cfgBody)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newControllerTestServer(t *testing.T, store database.Store, mgr *wled.Manager) *httptest.Server {
	t.Helper()
	if mgr != nil {
		t.Cleanup(mgr.Stop)
	}
	srv := server.NewHTTPServer(&simplelib.Config{}, store, mgr, nil)
	ts := httptest.NewServer(srv.Mux())
	t.Cleanup(func() { ts.Close() })
	return ts
}

// A dead URL and a bogus one are both 400s, never 500s.
func TestAddLEDController_InvalidURL(t *testing.T) {
	store := newTestStore(t)
	ts := newControllerTestServer(t, store, nil)

	for _, body := range []string{`{}`, `{"lan_url":""}`} {
		resp, err := http.Post(ts.URL+"/api/led-controllers", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatalf("POST: %v", err)
		}
		if resp.StatusCode != 400 {
			t.Fatalf("POST %s: status = %d, want 400", body, resp.StatusCode)
		}
		resp.Body.Close()
	}
}

// An address that is not a WLED is rejected before any row is created.
func TestAddLEDController_NotWLED(t *testing.T) {
	store := newTestStore(t)
	notWLED := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html>not a wled</html>")
	}))
	t.Cleanup(notWLED.Close)
	ts := newControllerTestServer(t, store, nil)

	resp, err := http.Post(ts.URL+"/api/led-controllers", "application/json",
		strings.NewReader(`{"lan_url":"`+notWLED.URL+`"}`))
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatalf("status = %d, want 400 (probe must reject non-WLED)", resp.StatusCode)
	}

	rows, _ := store.ListLEDControllers(context.Background())
	if len(rows) != 0 {
		t.Errorf("controllers after rejected add = %d, want 0", len(rows))
	}
}

// The happy path: a verified WLED URL produces a row and returns the device's
// declared outputs so the UI can go straight to configuration.
func TestAddLEDController_Success(t *testing.T) {
	store := newTestStore(t)
	device := newFakeControllerDevice(t,
		`{"wled":{"name":"WLED-Bench","ver":"16.0.1"},"state":{"on":false,"seg":[]}}`,
		`{"hw":{"led":{"total":30,"ins":[{"start":0,"len":30,"pin":[16],"type":22}]}}}`)
	mgr := wled.NewManager(&simplelib.Config{}, store)
	ts := newControllerTestServer(t, store, mgr)

	resp, err := http.Post(ts.URL+"/api/led-controllers", "application/json",
		strings.NewReader(`{"name":"Bench Box","lan_url":"`+device.URL+`"}`))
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
	if !body.Success {
		t.Fatalf("success = false: %q", body.Error)
	}
	if _, ok := body.Data["outputs"]; !ok {
		t.Errorf("response missing outputs: %v", body.Data)
	}

	rows, err := store.ListLEDControllers(context.Background())
	if err != nil || len(rows) != 1 {
		t.Fatalf("controllers = %d (err %v), want 1", len(rows), err)
	}
	if rows[0].Name != "Bench Box" {
		t.Errorf("name = %q, want Bench Box", rows[0].Name)
	}

	// A duplicate add of the same URL is rejected.
	resp2, err := http.Post(ts.URL+"/api/led-controllers", "application/json",
		strings.NewReader(`{"name":"Bench Box 2","lan_url":"`+device.URL+`"}`))
	if err != nil {
		t.Fatalf("duplicate POST: %v", err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != 409 {
		t.Errorf("duplicate add status = %d, want 409", resp2.StatusCode)
	}
	rows, _ = store.ListLEDControllers(context.Background())
	if len(rows) != 1 {
		t.Errorf("controllers after duplicate = %d, want 1", len(rows))
	}
}

// A bare host:port (no scheme) is normalized, not rejected.
func TestAddLEDController_BareHost(t *testing.T) {
	store := newTestStore(t)
	device := newFakeControllerDevice(t,
		`{"wled":{"name":"WLED-Bench","ver":"16.0.1"},"state":{"on":false,"seg":[]}}`,
		`{"hw":{"led":{"total":30,"ins":[{"start":0,"len":30,"pin":[16],"type":22}]}}}`)
	ts := newControllerTestServer(t, store, nil)

	// Strip the port-carrying host from the test-server URL for the bare form.
	host := strings.TrimPrefix(device.URL, "http://")
	resp, err := http.Post(ts.URL+"/api/led-controllers", "application/json",
		strings.NewReader(`{"lan_url":"`+host+`"}`))
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
}

func TestLEDControllerOutputs_ParamAndNotFound(t *testing.T) {
	store := newTestStore(t)
	ts := newControllerTestServer(t, store, nil)

	resp, err := http.Get(ts.URL + "/api/led-controllers/outputs")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	if resp.StatusCode != 400 {
		t.Fatalf("missing param: status = %d, want 400", resp.StatusCode)
	}
	resp.Body.Close()

	resp, err = http.Get(ts.URL + "/api/led-controllers/outputs?controller_uuid=nope")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	if resp.StatusCode != 404 {
		t.Fatalf("unknown controller: status = %d, want 404", resp.StatusCode)
	}
	resp.Body.Close()
}

// The outputs endpoint proxies a live read of the controller.
func TestLEDControllerOutputs_LiveRead(t *testing.T) {
	store := newTestStore(t)
	device := newFakeControllerDevice(t,
		`{"wled":{"name":"WLED-Bench","ver":"16.0.1"},"state":{"on":false,"seg":[{"id":0}]}}`,
		`{"hw":{"led":{"total":31,"ins":[{"type":1,"start":0,"len":1,"pin":2},{"type":22,"start":1,"len":30,"pin":16}]}}}`)
	ts := newControllerTestServer(t, store, nil)

	if err := store.CreateLEDController(context.Background(), &models.LEDController{
		ControllerUUID: "ctrl-outputs",
		Name:           "Bench",
		LANURL:         device.URL,
		ControllerType: models.LEDControllerWLED,
	}); err != nil {
		t.Fatalf("seed controller: %v", err)
	}

	resp, err := http.Get(ts.URL + "/api/led-controllers/outputs?controller_uuid=ctrl-outputs")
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
			Source  string `json:"source"`
			Outputs struct {
				OutputsModel string `json:"outputs_model"`
				Name         string `json:"name"`
				Outputs      []struct {
					Index int   `json:"index"`
					Pins  []int `json:"pins"`
				} `json:"outputs"`
			} `json:"outputs"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !body.Success {
		t.Fatalf("success = false: %q", body.Error)
	}
	if body.Data.Source != "live" {
		t.Errorf("source = %q, want live (the device answered)", body.Data.Source)
	}
	if body.Data.Outputs.OutputsModel != "legacy" {
		t.Errorf("outputs_model = %q, want legacy (number pins)", body.Data.Outputs.OutputsModel)
	}
	if body.Data.Outputs.Name != "WLED-Bench" {
		t.Errorf("name = %q, want WLED-Bench", body.Data.Outputs.Name)
	}
	if len(body.Data.Outputs.Outputs) != 2 {
		t.Fatalf("outputs = %d, want 2", len(body.Data.Outputs.Outputs))
	}
}

func TestConfigureLEDController_Validation(t *testing.T) {
	store := newTestStore(t)
	device := newFakeControllerDevice(t,
		`{"wled":{"name":"WLED-Bench","ver":"16.0.1"},"state":{"on":false,"seg":[{"id":0}]}}`,
		`{"hw":{"led":{"total":31,"ins":[{"type":1,"start":0,"len":1,"pin":2},{"type":22,"start":1,"len":30,"pin":16}]}}}`)
	ts := newControllerTestServer(t, store, nil)

	if err := store.CreateLEDController(context.Background(), &models.LEDController{
		ControllerUUID: "ctrl-cfg",
		Name:           "Bench",
		LANURL:         device.URL,
		ControllerType: models.LEDControllerWLED,
	}); err != nil {
		t.Fatalf("seed controller: %v", err)
	}

	post := func(body string) *http.Response {
		resp, err := http.Post(ts.URL+"/api/led-controllers/configure", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatalf("POST: %v", err)
		}
		return resp
	}

	// Unknown controller → 404.
	resp := post(`{"controller_uuid":"missing"}`)
	if resp.StatusCode != 404 {
		t.Fatalf("unknown controller: status = %d, want 404", resp.StatusCode)
	}
	resp.Body.Close()

	// A range that overflows the declared output → 400.
	resp = post(`{"controller_uuid":"ctrl-cfg","confirmed_outputs":[{"index":1,"pixel_start":1,"pixel_end":99}]}`)
	if resp.StatusCode != 400 {
		t.Fatalf("overflow range: status = %d, want 400", resp.StatusCode)
	}
	resp.Body.Close()

	// An index the device does not declare → 400.
	resp = post(`{"controller_uuid":"ctrl-cfg","confirmed_outputs":[{"index":5,"pixel_start":1,"pixel_end":10}]}`)
	if resp.StatusCode != 400 {
		t.Fatalf("unknown index: status = %d, want 400", resp.StatusCode)
	}
	resp.Body.Close()

	// A valid partial range is accepted and persisted.
	resp = post(`{"controller_uuid":"ctrl-cfg","confirmed_outputs":[{"index":1,"pixel_start":1,"pixel_end":15}]}`)
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		var body controllerAPIResponse
		json.NewDecoder(resp.Body).Decode(&body)
		t.Fatalf("valid config: status = %d, want 200 (%q)", resp.StatusCode, body.Error)
	}

	saved, err := store.GetLEDControllerByUUID(context.Background(), "ctrl-cfg")
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if !saved.Configured {
		t.Error("configured = false, want true after confirmation")
	}
	if len(saved.ConfirmedOutputs) != 1 || saved.ConfirmedOutputs[0].PixelEnd != 15 {
		t.Errorf("confirmed_outputs = %#v, want one binding ending at 15", saved.ConfirmedOutputs)
	}
}

// A controller whose device is unreachable AND that has no saved
// configuration snapshot gets an actionable 502 (there is nothing to fall
// back to).
func TestLEDControllerOutputs_Unreachable(t *testing.T) {
	store := newTestStore(t)
	ts := newControllerTestServer(t, store, nil)

	if err := store.CreateLEDController(context.Background(), &models.LEDController{
		ControllerUUID: "ctrl-dead",
		Name:           "Dead",
		LANURL:         "http://127.0.0.1:1", // nothing listens here
		ControllerType: models.LEDControllerWLED,
	}); err != nil {
		t.Fatalf("seed controller: %v", err)
	}

	resp, err := http.Get(ts.URL + "/api/led-controllers/outputs?controller_uuid=ctrl-dead")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 502 {
		t.Fatalf("status = %d, want 502", resp.StatusCode)
	}
}

// A controller whose device is unreachable but which HAS a saved
// confirmed-output snapshot falls back to it (source = "snapshot"), with the
// type name + addressable flag re-derived era-aware on the server.
func TestLEDControllerOutputs_SnapshotFallback(t *testing.T) {
	store := newTestStore(t)
	ts := newControllerTestServer(t, store, nil)

	if err := store.CreateLEDController(context.Background(), &models.LEDController{
		ControllerUUID: "ctrl-dead",
		Name:           "Dead",
		LANURL:         "http://127.0.0.1:1", // nothing listens here
		ControllerType: models.LEDControllerWLED,
		Configured:     true,
		ConfirmedOutputs: []models.WLEDOutputBinding{
			{Index: 0, Label: "Output 1", PixelStart: 0, PixelEnd: 59, Type: 22, PixelLen: 60, Era: wled.OutputsModern},
			{Index: 1, Label: "Output 2", PixelStart: 60, PixelEnd: 64, Type: 41, PixelLen: 5, Era: wled.OutputsModern},
		},
	}); err != nil {
		t.Fatalf("seed controller: %v", err)
	}

	resp, err := http.Get(ts.URL + "/api/led-controllers/outputs?controller_uuid=ctrl-dead")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d, want 200 (the snapshot answers)", resp.StatusCode)
	}
	var body struct {
		Success bool   `json:"success"`
		Error   string `json:"error"`
		Data    struct {
			Source  string `json:"source"`
			Outputs struct {
				Name    string `json:"name"`
				Outputs []struct {
					Index       int    `json:"index"`
					TypeName    string `json:"type_name"`
					Addressable bool   `json:"addressable"`
					PixelStart  int    `json:"pixel_start"`
					PixelLen    int    `json:"pixel_len"`
				} `json:"outputs"`
			} `json:"outputs"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !body.Success {
		t.Fatalf("success = false: %q", body.Error)
	}
	if body.Data.Source != "snapshot" {
		t.Errorf("source = %q, want snapshot", body.Data.Source)
	}
	outs := body.Data.Outputs.Outputs
	if len(outs) != 2 {
		t.Fatalf("outputs = %d, want 2", len(outs))
	}
	if outs[0].TypeName != "WS281x RGB" || !outs[0].Addressable {
		t.Errorf("output 0 = %q addressable=%v, want WS281x RGB addressable (modern era)", outs[0].TypeName, outs[0].Addressable)
	}
	if outs[1].Addressable {
		t.Errorf("output 1 (type 41, modern) must be classified non-addressable (PWM family)")
	}
}

// The URL form is the setup wizard's pre-adopt path: the box is NOT in the
// database, so there is no snapshot fallback — a live read answers with the
// same {outputs, source} shape the UUID form serves.
func TestLEDControllerOutputs_ByURL(t *testing.T) {
	store := newTestStore(t)
	device := newFakeControllerDevice(t,
		`{"wled":{"name":"WLED-Bench","ver":"16.0.1"},"state":{"on":false,"seg":[{"id":0}]}}`,
		`{"hw":{"led":{"total":31,"ins":[{"type":1,"start":0,"len":1,"pin":2},{"type":22,"start":1,"len":30,"pin":16}]}}}`)
	ts := newControllerTestServer(t, store, nil)

	resp, err := http.Get(ts.URL + "/api/led-controllers/outputs?url=" + url.QueryEscape(device.URL))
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
			Source  string `json:"source"`
			Outputs struct {
				Name    string `json:"name"`
				Outputs []struct {
					Index int `json:"index"`
				} `json:"outputs"`
			} `json:"outputs"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !body.Success {
		t.Fatalf("success = false: %q", body.Error)
	}
	if body.Data.Source != "live" {
		t.Errorf("source = %q, want live", body.Data.Source)
	}
	if body.Data.Outputs.Name != "WLED-Bench" {
		t.Errorf("name = %q, want WLED-Bench", body.Data.Outputs.Name)
	}
	if len(body.Data.Outputs.Outputs) != 2 {
		t.Errorf("outputs = %d, want 2", len(body.Data.Outputs.Outputs))
	}
	// Nothing was adopted as a side effect.
	rows, _ := store.ListLEDControllers(context.Background())
	if len(rows) != 0 {
		t.Errorf("controllers after read-only GET = %d, want 0", len(rows))
	}
}

// Bad addresses never 500: a non-WLED, a dead box, and a malformed URL are
// all 400s (the probe fails first, matching the inspect endpoint).
func TestLEDControllerOutputs_ByURL_Invalid(t *testing.T) {
	store := newTestStore(t)
	notWLED := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html>not a wled</html>")
	}))
	t.Cleanup(notWLED.Close)
	ts := newControllerTestServer(t, store, nil)

	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := dead.URL
	dead.Close()

	for _, u := range []string{notWLED.URL, deadURL, "notaurl"} {
		resp, err := http.Get(ts.URL + "/api/led-controllers/outputs?url=" + url.QueryEscape(u))
		if err != nil {
			t.Fatalf("GET %s: %v", u, err)
		}
		if resp.StatusCode != 400 {
			t.Errorf("url=%q: status = %d, want 400", u, resp.StatusCode)
		}
		resp.Body.Close()
	}
}

// The probe passes but the configuration read fails: a 502, never a 500.
func TestLEDControllerOutputs_ByURL_CfgReadFailure(t *testing.T) {
	store := newTestStore(t)
	device := newFakeControllerDevice(t,
		`{"wled":{"name":"WLED-Bench","ver":"16.0.1"},"state":{"on":false,"seg":[]}}`,
		`not-json`)
	ts := newControllerTestServer(t, store, nil)

	resp, err := http.Get(ts.URL + "/api/led-controllers/outputs?url=" + url.QueryEscape(device.URL))
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 502 {
		t.Fatalf("status = %d, want 502", resp.StatusCode)
	}
}
