// Handler tests for the re-provision endpoint: the endpoint is a
// thin seam over wled.Provision (covered in wled/provision_test.go) — these
// guard the HTTP contract the Settings panel's [Re-provision] button builds
// against: validation, the 502 on an unreachable box, the plan in the
// response, and the segment ids persisted onto the mapping rows.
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

// reprovFakeWLED is a mutable WLED with cfg + state documents (the
// provisioning round trip needs both: the cfg is replaced, then the live
// state is driven to the neutral resting state).
type reprovFakeWLED struct {
	cfg   map[string]any
	state map[string]any
}

func (f *reprovFakeWLED) handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/json/cfg" && r.Method == http.MethodGet:
			json.NewEncoder(w).Encode(f.cfg)
		case r.URL.Path == "/json/cfg" && r.Method == http.MethodPost:
			var posted map[string]any
			if err := json.NewDecoder(r.Body).Decode(&posted); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			f.cfg = posted
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/json/state" && r.Method == http.MethodGet:
			json.NewEncoder(w).Encode(f.state)
		case r.URL.Path == "/json/state" && r.Method == http.MethodPost:
			var posted map[string]any
			if err := json.NewDecoder(r.Body).Decode(&posted); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			f.state = posted
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/json":
			w.Write([]byte(`{"wled":{"name":"WLED-Bench","ver":"16.0.1"},"state":{"on":false,"seg":[]}}`))
		default:
			http.NotFound(w, r)
		}
	}
}

func reprovBenchDevice(t *testing.T) *httptest.Server {
	t.Helper()
	fake := &reprovFakeWLED{
		cfg: map[string]any{
			"leds": map[string]any{"count": float64(145)},
			"hw": map[string]any{
				"led": map[string]any{
					"total": float64(145),
					"ins": []any{
						map[string]any{"pin": []any{float64(2)}, "type": float64(41), "start": float64(0), "len": float64(1)},
						map[string]any{"pin": []any{float64(16)}, "type": float64(30), "start": float64(1), "len": float64(144)},
					},
				},
			},
			"seg": []any{
				map[string]any{"id": float64(0), "start": float64(0), "stop": float64(144), "nm": "Vendor"},
			},
		},
		state: map[string]any{
			"on": float64(1), "bri": float64(128), "fx": float64(7), "lc": float64(3),
			"seg": []any{map[string]any{"id": float64(0), "start": float64(0), "stop": float64(144), "on": float64(1), "fx": float64(7)}},
		},
	}
	srv := httptest.NewServer(fake.handler())
	t.Cleanup(srv.Close)
	return srv
}

func seedReprovController(t *testing.T, store database.Store, url string) {
	t.Helper()
	if err := store.CreateLEDController(context.Background(), &models.LEDController{
		ControllerUUID: "ctrl-reprov",
		Name:           "Bench",
		LANURL:         url,
		ControllerType: models.LEDControllerWLED,
	}); err != nil {
		t.Fatalf("seed controller: %v", err)
	}
}

func postReprovision(t *testing.T, ts *httptest.Server, body string) *http.Response {
	t.Helper()
	resp, err := http.Post(ts.URL+"/api/led-controllers/re-provision", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	return resp
}

func TestReprovision_Validation(t *testing.T) {
	store := newTestStore(t)
	ts := newControllerTestServer(t, store, nil)

	resp := postReprovision(t, ts, `{}`)
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatalf("missing uuid: status = %d, want 400", resp.StatusCode)
	}
	resp = postReprovision(t, ts, `{"controller_uuid":"nope"}`)
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("unknown uuid: status = %d, want 404", resp.StatusCode)
	}
}

func TestReprovision_HappyPathPersistsSegmentIDs(t *testing.T) {
	store := newTestStore(t)
	device := reprovBenchDevice(t)
	ts := newControllerTestServer(t, store, nil)
	seedReprovController(t, store, device.URL)

	if err := store.CreateLEDMapping(context.Background(), &models.LEDMapping{
		MappingUUID: "map-reprov", BelongsToContainer: "c2", ControllerUUID: "ctrl-reprov",
		Output: 1, PixelStart: 1, PixelEnd: 40, WLEDSegment: -1,
	}); err != nil {
		t.Fatalf("seed mapping: %v", err)
	}

	resp := postReprovision(t, ts, `{"controller_uuid":"ctrl-reprov"}`)
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	var body struct {
		Success bool `json:"success"`
		Error   string
		Data    struct {
			Plan struct {
				Segments []struct {
					ID      int `json:"id"`
					Start   int `json:"start"`
					Stop    int `json:"stop"`
					Mapping string
				} `json:"segments"`
				Skipped int `json:"skipped"`
			} `json:"plan"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !body.Success {
		t.Fatalf("success = false: %q", body.Error)
	}
	if len(body.Data.Plan.Segments) != 1 {
		t.Fatalf("plan segments = %d, want 1", len(body.Data.Plan.Segments))
	}
	seg := body.Data.Plan.Segments[0]
	if seg.Start != 1 || seg.Stop != 40 {
		t.Errorf("segment = %d..%d, want 1..40", seg.Start, seg.Stop)
	}

	// The stable segment id is persisted on the mapping row.
	m, err := store.GetLEDMappingByUUID(context.Background(), "map-reprov")
	if err != nil {
		t.Fatalf("read back mapping: %v", err)
	}
	if m.WLEDSegment != seg.ID {
		t.Errorf("persisted wled_segment = %d, want %d", m.WLEDSegment, seg.ID)
	}
}

// A dead box is a 502 with the friendly envelope — never a 500.
func TestReprovision_UnreachableIs502(t *testing.T) {
	store := newTestStore(t)
	ts := newControllerTestServer(t, store, nil)
	seedReprovController(t, store, "http://127.0.0.1:1") // nothing listens here

	resp := postReprovision(t, ts, `{"controller_uuid":"ctrl-reprov"}`)
	defer resp.Body.Close()
	if resp.StatusCode != 502 {
		t.Fatalf("status = %d, want 502", resp.StatusCode)
	}
	var body struct {
		Success bool   `json:"success"`
		Error   string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Success || !strings.Contains(body.Error, "127.0.0.1") {
		t.Errorf("envelope = %+v, want a failure naming the address", body)
	}
}
