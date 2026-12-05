// Handler-level tests for the adoption-consent endpoints: the discovered
// ("available") list, the inspect poll, adopt, abandon, and identify.
// The adoption *policy* (scan never writes the DB) is covered in the mdns
// package; these guard the HTTP contract the Settings panel + modal build
// against.
package server_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	simplelib "simplelibrary/config"
	"simplelibrary/database"
	simplelibmdns "simplelibrary/mdns"
	"simplelibrary/models"
	"simplelibrary/server"
	"simplelibrary/wled"
)

// newWLEDManagerForStore builds a real manager against the test store with
// shutdown cleanup (the same contract newControllerTestServer applies).
func newWLEDManagerForStore(t *testing.T, store database.Store) *wled.Manager {
	t.Helper()
	mgr := wled.NewManager(&simplelib.Config{}, store)
	t.Cleanup(mgr.Stop)
	return mgr
}

// discoveredWLEDResponse mirrors GET /api/led-controllers/discovered (local
// decode target, same pattern as the status tests).
type discoveredWLEDResponse struct {
	Success bool   `json:"success"`
	Error   string `json:"error"`
	Data    []struct {
		Hostname  string `json:"hostname"`
		Name      string `json:"name"`
		AvahiName string `json:"avahi_name"`
		LANURL    string `json:"lan_url"`
		Version   string `json:"version"`
	} `json:"data"`
}

func getControllerJSON(t *testing.T, url string) (int, *controllerAPIResponse) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	body := &controllerAPIResponse{}
	if err := json.NewDecoder(resp.Body).Decode(body); err != nil {
		t.Fatalf("decode %s: %v", url, err)
	}
	return resp.StatusCode, body
}

func postControllerJSON(t *testing.T, url, body string) (int, *controllerAPIResponse) {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer resp.Body.Close()
	out := &controllerAPIResponse{}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		t.Fatalf("decode %s: %v", url, err)
	}
	return resp.StatusCode, out
}

// A nil discoverer must be safe: an empty (non-null) available list.
func TestDiscoveredWLEDs_NilDiscovererSafe(t *testing.T) {
	store := newTestStore(t)
	ts := newControllerTestServer(t, store, nil)

	resp, err := http.Get(ts.URL + "/api/led-controllers/discovered")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	var body discoveredWLEDResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !body.Success {
		t.Fatalf("success = false: %q", body.Error)
	}
	if body.Data == nil {
		t.Error("data must be a non-nil empty list")
	}
}

// A registered available entry is listed; an entry matching an adopted row
// (by avahi name) is filtered out — the database wins over the registry.
func TestDiscoveredWLEDs_ListsAndFilters(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	if err := store.CreateLEDController(ctx, &models.LEDController{
		ControllerUUID: "ctrl-adopted",
		Name:           "wled-x.local",
		AvahiName:      "wled-x.local",
		LANURL:         "http://192.0.2.2",
		ControllerType: models.LEDControllerWLED,
		ConnectionType: "websocket",
	}); err != nil {
		t.Fatalf("seed adopted row: %v", err)
	}

	d := simplelibmdns.NewDiscoverer(&simplelib.Config{}, store, nil)
	d.RegisterDiscovered("wled-x.local", simplelibmdns.WLEDProbe{Name: "WLED X"}, "http://192.0.2.2")
	d.RegisterDiscovered("wled-y.local", simplelibmdns.WLEDProbe{Name: "WLED Y", Version: "16.0.1"}, "http://192.0.2.3:8080")

	srv := server.NewHTTPServer(&simplelib.Config{}, store, nil, nil)
	srv.SetDiscoverer(d)
	ts := httptest.NewServer(srv.Mux())
	t.Cleanup(func() { ts.Close() })

	resp, err := http.Get(ts.URL + "/api/led-controllers/discovered")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	var body discoveredWLEDResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !body.Success {
		t.Fatalf("success = false: %q", body.Error)
	}
	if len(body.Data) != 1 {
		t.Fatalf("available = %d, want 1 (the adopted-named entry is filtered): %+v", len(body.Data), body.Data)
	}
	if body.Data[0].AvahiName != "wled-y.local" || body.Data[0].Version != "16.0.1" {
		t.Errorf("unexpected surviving entry: %+v", body.Data[0])
	}
}

// inspect: the modal's poll call — 400 for a missing param and for a
// non-WLED address, 502 when the identity verifies but the config is
// unreadable, 200 with the declared outputs for a real WLED.
func TestInspectLEDController(t *testing.T) {
	store := newTestStore(t)
	ts := newControllerTestServer(t, store, nil)

	if status, _ := getControllerJSON(t, ts.URL+"/api/led-controllers/inspect"); status != 400 {
		t.Errorf("missing lan_url: status = %d, want 400", status)
	}

	notWLED := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html>not a wled</html>")
	}))
	t.Cleanup(notWLED.Close)
	if status, _ := getControllerJSON(t, ts.URL+"/api/led-controllers/inspect?lan_url="+notWLED.URL); status != 400 {
		t.Errorf("non-WLED: status = %d, want 400", status)
	}

	// Identity verifies but /json/cfg 404s — a hard config-read failure.
	cfgDead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/json" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"info":{"name":"WLED-X","ver":"16.0.1"},"state":{"on":true}}`)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(cfgDead.Close)
	if status, _ := getControllerJSON(t, ts.URL+"/api/led-controllers/inspect?lan_url="+cfgDead.URL); status != 502 {
		t.Errorf("unreadable config: status = %d, want 502", status)
	}

	device := newFakeControllerDevice(t,
		`{"info":{"name":"WLED-Bench","ver":"16.0.1"},"state":{"on":false,"seg":[]}}`,
		`{"hw":{"led":{"total":30,"ins":[{"start":0,"len":30,"pin":[16],"type":22}]}}}`)
	status, body := getControllerJSON(t, ts.URL+"/api/led-controllers/inspect?lan_url="+device.URL)
	if status != 200 {
		t.Fatalf("status = %d, want 200 (error %q)", status, body.Error)
	}
	if _, ok := body.Data["outputs"]; !ok {
		t.Errorf("response missing outputs: %v", body.Data)
	}
	if _, ok := body.Data["probe"]; !ok {
		t.Errorf("response missing probe identity: %v", body.Data)
	}
}

// adopt: the explicit consent path — a verified WLED URL becomes a row (and
// the registry entry for that box is cleared); duplicates 409; non-WLED 400
// before any row; an out-of-range confirmed output adopts but reports a
// configure error instead of a silent misbind.
func TestAdoptLEDController(t *testing.T) {
	store := newTestStore(t)
	device := newFakeControllerDevice(t,
		`{"info":{"name":"WLED-Bench","ver":"16.0.1"},"state":{"on":false,"seg":[]}}`,
		`{"hw":{"led":{"total":30,"ins":[{"start":0,"len":30,"pin":[16],"type":22}]}}}`)
	d := simplelibmdns.NewDiscoverer(&simplelib.Config{}, store, nil)
	d.RegisterDiscovered("bench.local", simplelibmdns.WLEDProbe{Name: "WLED-Bench"}, device.URL)
	mgr := newWLEDManagerForStore(t, store)
	srv := server.NewHTTPServer(&simplelib.Config{}, store, mgr, nil)
	srv.SetDiscoverer(d)
	ts := httptest.NewServer(srv.Mux())
	t.Cleanup(func() { ts.Close() })

	status, body := postControllerJSON(t, ts.URL+"/api/led-controllers/adopt",
		fmt.Sprintf(`{"name":"Bench Box","lan_url":"%s","avahi_name":"bench.local","confirmed_outputs":[{"index":0,"pixel_start":0,"pixel_end":29}]}`, device.URL))
	if status != 200 {
		t.Fatalf("status = %d, want 200 (error %q)", status, body.Error)
	}
	if !body.Success {
		t.Fatalf("success = false: %q", body.Error)
	}
	if got, _ := body.Data["configured"].(bool); !got {
		t.Errorf("configured = false after valid confirmation: %v", body.Data)
	}
	rows, _ := store.ListLEDControllers(context.Background())
	if len(rows) != 1 {
		t.Fatalf("controllers = %d, want 1", len(rows))
	}
	if !rows[0].Configured || len(rows[0].ConfirmedOutputs) != 1 {
		t.Errorf("stored controller not configured: %+v", rows[0])
	}
	if got := d.GetDiscovered(); len(got) != 0 {
		t.Errorf("the registry must clear the adopted box: %v", got)
	}

	// Duplicate URL → 409 (one row per device).
	if status, _ := postControllerJSON(t, ts.URL+"/api/led-controllers/adopt",
		fmt.Sprintf(`{"lan_url":"%s"}`, device.URL)); status != 409 {
		t.Errorf("duplicate adopt: status = %d, want 409", status)
	}

	// Out-of-range confirmation: the row is created (adopt is consent) but
	// unconfigured, with the error surfaced.
	device2 := newFakeControllerDevice(t,
		`{"info":{"name":"WLED-Two","ver":"16.0.1"},"state":{"on":false,"seg":[]}}`,
		`{"hw":{"led":{"total":30,"ins":[{"start":0,"len":30,"pin":[16],"type":22}]}}}`)
	status, body = postControllerJSON(t, ts.URL+"/api/led-controllers/adopt",
		fmt.Sprintf(`{"lan_url":"%s","confirmed_outputs":[{"index":0,"pixel_start":0,"pixel_end":999}]}`, device2.URL))
	if status != 200 {
		t.Fatalf("status = %d, want 200 (error %q)", status, body.Error)
	}
	if _, hasErr := body.Data["configure_error"]; !hasErr {
		t.Errorf("out-of-range confirmation must surface configure_error: %v", body.Data)
	}
	if got, _ := body.Data["configured"].(bool); got {
		t.Error("configured must stay false for a rejected range")
	}
}

// abandon: destructive removal — mappings + row gone, the client dropped, the
// box remembered as declined for the discovery session (the running scan
// will not re-offer it; re-enabling mDNS resets the registry).
func TestAbandonLEDController(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	ctrl := &models.LEDController{
		ControllerUUID: "ctrl-abandon",
		Name:           "wled-gone.local",
		AvahiName:      "wled-gone.local",
		LANURL:         "http://192.0.2.9",
		ControllerType: models.LEDControllerWLED,
		ConnectionType: "websocket",
	}
	if err := store.CreateLEDController(ctx, ctrl); err != nil {
		t.Fatalf("seed controller: %v", err)
	}
	for _, c := range []string{"container-1", "container-2"} {
		if err := store.CreateLEDMapping(ctx, &models.LEDMapping{
			BelongsToContainer: c, ControllerUUID: ctrl.ControllerUUID,
			PixelStart: 0, PixelEnd: 9, Layout: "horizontal",
		}); err != nil {
			t.Fatalf("seed mapping: %v", err)
		}
	}

	d := simplelibmdns.NewDiscoverer(&simplelib.Config{}, store, nil)
	mgr := newWLEDManagerForStore(t, store)
	mgr.AddController(&models.LEDController{ // gives the manager a client to remove
		ControllerUUID: ctrl.ControllerUUID, Name: "wled-gone.local", LANURL: "http://127.0.0.1:1",
		ControllerType: models.LEDControllerWLED, ConnectionType: "websocket",
	})
	srv := server.NewHTTPServer(&simplelib.Config{}, store, mgr, nil)
	srv.SetDiscoverer(d)
	ts := httptest.NewServer(srv.Mux())
	t.Cleanup(func() { ts.Close() })

	if status, _ := postControllerJSON(t, ts.URL+"/api/led-controllers/abandon", `{}`); status != 400 {
		t.Errorf("empty body: status = %d, want 400", status)
	}
	if status, _ := postControllerJSON(t, ts.URL+"/api/led-controllers/abandon", `{"controller_uuid":"nope"}`); status != 404 {
		t.Errorf("unknown controller: status = %d, want 404", status)
	}

	status, body := postControllerJSON(t, ts.URL+"/api/led-controllers/abandon", `{"controller_uuid":"ctrl-abandon"}`)
	if status != 200 {
		t.Fatalf("status = %d, want 200 (error %q)", status, body.Error)
	}
	if got, _ := body.Data["removed_mappings"].(float64); got != 2 {
		t.Errorf("removed_mappings = %v, want 2", body.Data["removed_mappings"])
	}
	if rows, _ := store.ListLEDControllers(ctx); len(rows) != 0 {
		t.Errorf("controllers after abandon = %d, want 0", len(rows))
	}
	if mappings, _ := store.ListLEDMappings(ctx); len(mappings) != 0 {
		t.Errorf("mappings after abandon = %d, want 0", len(mappings))
	}
	if mgr.GetClient("ctrl-abandon") != nil {
		t.Error("the live client must be removed")
	}
	// Declined: re-registering the same box stays suppressed.
	d.RegisterDiscovered("wled-gone.local", simplelibmdns.WLEDProbe{Name: "wled-gone.local"}, "http://192.0.2.9")
	if got := d.GetDiscovered(); len(got) != 0 {
		t.Errorf("an abandoned box must not be re-offered: %v", got)
	}
}

// identify: argument validation (no target 400, unknown 404, undeclared
// output 400, missing colour 400) and the happy path (200 + the timed run
// the UI displays).
func TestIdentifyLEDController(t *testing.T) {
	store := newTestStore(t)
	device := newFakeControllerDevice(t,
		`{"on":true,"bri":255,"seg":[{"id":0}]}`,
		`{"hw":{"led":{"total":30,"ins":[{"start":0,"len":30,"pin":[16],"type":22}]}}}`)
	ts := newControllerTestServer(t, store, nil)

	if status, _ := postControllerJSON(t, ts.URL+"/api/led-controllers/identify", `{}`); status != 400 {
		t.Errorf("no target: status = %d, want 400", status)
	}
	if status, _ := postControllerJSON(t, ts.URL+"/api/led-controllers/identify", `{"controller_uuid":"nope"}`); status != 404 {
		t.Errorf("unknown controller: status = %d, want 404", status)
	}
	status, body := postControllerJSON(t, ts.URL+"/api/led-controllers/identify",
		fmt.Sprintf(`{"lan_url":"%s","output":5,"c1":16711680}`, device.URL))
	if status != 400 {
		t.Fatalf("undeclared output: status = %d, want 400 (error %q)", status, body.Error)
	}
	status, body = postControllerJSON(t, ts.URL+"/api/led-controllers/identify",
		fmt.Sprintf(`{"lan_url":"%s","output":-1}`, device.URL))
	if status != 400 {
		t.Fatalf("missing colour: status = %d, want 400 (error %q)", status, body.Error)
	}

	status, body = postControllerJSON(t, ts.URL+"/api/led-controllers/identify",
		fmt.Sprintf(`{"lan_url":"%s","output":-1,"c1":16711680}`, device.URL))
	if status != 200 {
		t.Fatalf("status = %d, want 200 (error %q)", status, body.Error)
	}
	if got, _ := body.Data["duration"].(float64); got != 15 {
		t.Errorf("duration = %v, want 15", body.Data["duration"])
	}
	if got, _ := body.Data["hold"].(bool); got {
		t.Errorf("hold = true, want false for a timed run")
	}
}

// identify: the optional run fields are validated (a runaway duration, an
// out-of-range or missing colour, or a 0-based pixel range is a 400) and
// honoured (the echoed run mode is the request's, so the UI displays it).
func TestIdentifyLEDController_Options(t *testing.T) {
	store := newTestStore(t)
	device := newFakeControllerDevice(t,
		`{"on":true,"bri":255,"seg":[{"id":0}]}`,
		`{"hw":{"led":{"total":30,"ins":[{"start":0,"len":30,"pin":[16],"type":22}]}}}`)
	ts := newControllerTestServer(t, store, nil)

	status, _ := postControllerJSON(t, ts.URL+"/api/led-controllers/identify",
		fmt.Sprintf(`{"lan_url":"%s","output":-1,"c1":16711680,"duration_secs":200}`, device.URL))
	if status != 400 {
		t.Errorf("duration 200s: status = %d, want 400", status)
	}
	status, body := postControllerJSON(t, ts.URL+"/api/led-controllers/identify",
		fmt.Sprintf(`{"lan_url":"%s","output":-1,"c1":99999999}`, device.URL))
	if status != 400 {
		t.Errorf("c1 out of range: status = %d, want 400 (error %q)", status, body.Error)
	}
	status, body = postControllerJSON(t, ts.URL+"/api/led-controllers/identify",
		fmt.Sprintf(`{"lan_url":"%s","output":-1,"c1":0,"duration_secs":0}`, device.URL))
	if status != 400 {
		t.Errorf("missing colour: status = %d, want 400 (error %q)", status, body.Error)
	}
	status, body = postControllerJSON(t, ts.URL+"/api/led-controllers/identify",
		fmt.Sprintf(`{"lan_url":"%s","output":0,"c1":16711680,"pixel_start":0}`, device.URL))
	if status != 400 {
		t.Errorf("0-based pixel_start: status = %d, want 400 (error %q)", status, body.Error)
	}
	status, body = postControllerJSON(t, ts.URL+"/api/led-controllers/identify",
		fmt.Sprintf(`{"lan_url":"%s","output":-1,"effect":"Rainbow","c1":16711680,"c2":8355840,"palette":2,"duration_secs":5}`, device.URL))
	if status != 200 {
		t.Fatalf("valid options: status = %d, want 200 (error %q)", status, body.Error)
	}
	if got, _ := body.Data["duration"].(float64); got != 5 {
		t.Errorf("duration = %v, want 5 (the request's)", body.Data["duration"])
	}
	if got, _ := body.Data["hold"].(bool); got {
		t.Errorf("hold = true, want false for a 5 s timed run")
	}

	// Hold mode with a range: the run persists until the stop endpoint.
	status, body = postControllerJSON(t, ts.URL+"/api/led-controllers/identify",
		fmt.Sprintf(`{"lan_url":"%s","output":0,"c1":16711680,"duration_secs":0,"pixel_start":1,"pixel_end":40}`, device.URL))
	if status != 200 {
		t.Fatalf("hold run: status = %d, want 200 (error %q)", status, body.Error)
	}
	if got, _ := body.Data["duration"].(float64); got != 0 {
		t.Errorf("duration = %v, want 0 for a hold run", body.Data["duration"])
	}
	if got, _ := body.Data["hold"].(bool); !got {
		t.Errorf("hold = false, want true")
	}
}

// identify/stop: 405 for the wrong method, 400 for no target, and 200 with
// the in-flight flag — a fresh address stops nothing (idempotent), a started
// run stops true, and once its cleanup has finished the next stop is false.
func TestStopIdentifyLEDController(t *testing.T) {
	store := newTestStore(t)
	device := newFakeControllerDevice(t,
		`{"on":true,"bri":255,"seg":[{"id":0}]}`,
		`{"hw":{"led":{"total":30,"ins":[{"start":0,"len":30,"pin":[16],"type":22}]}}}`)
	ts := newControllerTestServer(t, store, nil)

	if status, _ := getControllerJSON(t, ts.URL+"/api/led-controllers/identify/stop"); status != 405 {
		t.Errorf("GET: status = %d, want 405", status)
	}
	if status, _ := postControllerJSON(t, ts.URL+"/api/led-controllers/identify/stop", `{}`); status != 400 {
		t.Errorf("no target: status = %d, want 400", status)
	}

	status, body := postControllerJSON(t, ts.URL+"/api/led-controllers/identify/stop",
		fmt.Sprintf(`{"lan_url":"%s"}`, device.URL))
	if status != 200 {
		t.Fatalf("status = %d, want 200 (error %q)", status, body.Error)
	}
	if got, _ := body.Data["stopped"].(bool); got {
		t.Errorf("stopped = true with nothing in flight, want false")
	}

	// Start a run, then stop it.
	if status, _ := postControllerJSON(t, ts.URL+"/api/led-controllers/identify",
		fmt.Sprintf(`{"lan_url":"%s","output":-1,"c1":16711680}`, device.URL)); status != 200 {
		t.Fatalf("identify: status = %d, want 200", status)
	}
	status, body = postControllerJSON(t, ts.URL+"/api/led-controllers/identify/stop",
		fmt.Sprintf(`{"lan_url":"%s"}`, device.URL))
	if status != 200 {
		t.Fatalf("stop: status = %d, want 200 (error %q)", status, body.Error)
	}
	if got, _ := body.Data["stopped"].(bool); !got {
		t.Fatalf("stopped = false, want true (the run was in flight)")
	}

	// The run's cleanup is asynchronous: poll until the next stop finds
	// nothing in flight.
	deadline := time.Now().Add(5 * time.Second)
	for {
		status, body = postControllerJSON(t, ts.URL+"/api/led-controllers/identify/stop",
			fmt.Sprintf(`{"lan_url":"%s"}`, device.URL))
		if status == 200 {
			if got, _ := body.Data["stopped"].(bool); !got {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("the in-flight run never cleaned up")
		}
		time.Sleep(100 * time.Millisecond)
	}
}
