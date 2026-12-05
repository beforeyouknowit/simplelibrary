// Tests for the provisioning engine: one-segment-per-mapping supersede on
// the data outputs, stable segment ids, vendor fields preserved byte-for-byte,
// the extend-never-shrink buffer, the neutral resting state, and idempotence.
package wled

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"simplelibrary/models"
)

// provisionFakeWLED is a mutable WLED with a live state document: the cfg
// round trip (as in config_write_test) plus /json/state, which the
// neutral resting-state write needs.
type provisionFakeWLED struct {
	cfg        map[string]any
	state      map[string]any
	cfgPosts   []map[string]any
	statePosts []map[string]any
	failState  bool
}

func (f *provisionFakeWLED) handler() http.HandlerFunc {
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
			f.cfgPosts = append(f.cfgPosts, posted)
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/json/state" && r.Method == http.MethodGet:
			json.NewEncoder(w).Encode(f.state)
		case r.URL.Path == "/json/state" && r.Method == http.MethodPost:
			if f.failState {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			var posted map[string]any
			if err := json.NewDecoder(r.Body).Decode(&posted); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			f.state = posted
			f.statePosts = append(f.statePosts, posted)
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/json":
			w.Write([]byte(`{"wled":{"name":"fake","ver":"16.0.1"},"info":{"name":"fake","ver":"16.0.1","leds":{"count":145}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

// benchLikeFixture builds the bench box (a PWM output + one SK6812 data
// output, plus a vendor field that must survive) and a live state carrying a
// vendor segment that the provision must replace.
func benchLikeFixture() *provisionFakeWLED {
	return &provisionFakeWLED{
		cfg: map[string]any{
			"vendor_custom": map[string]any{"firmware": "gledopto", "kept": float64(42)},
			"leds":          map[string]any{"count": float64(145), "bri": float64(80)},
			"hw": map[string]any{
				"led": map[string]any{
					"total": float64(145),
					"ins": []any{
						map[string]any{"pin": []any{float64(2)}, "type": float64(41), "start": float64(0), "len": float64(1), "nm": "PWM White"},
						map[string]any{"pin": []any{float64(16)}, "type": float64(30), "start": float64(1), "len": float64(144), "nm": "My Strip", "limm": float64(55)},
					},
				},
			},
			"seg": []any{
				map[string]any{"id": float64(0), "start": float64(0), "stop": float64(144), "nm": "Vendor Strip"},
			},
		},
		state: map[string]any{
			"on": float64(1), "bri": float64(100), "fx": float64(7), "lc": float64(4),
			"col": []any{[]any{float64(255), float64(0), float64(0), float64(0)}},
			"seg": []any{
				map[string]any{"id": float64(0), "start": float64(0), "stop": float64(144), "on": float64(1), "fx": float64(7), "lc": float64(4)},
			},
		},
	}
}

func segsOf(t *testing.T, cfg map[string]any) []map[string]any {
	t.Helper()
	raw, _ := cfg["seg"].([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		m, ok := r.(map[string]any)
		if !ok {
			t.Fatalf("cfg seg entry is not an object: %#v", r)
		}
		out = append(out, m)
	}
	return out
}

func TestProvision_ReplacesSegmentsWithOnePerMapping(t *testing.T) {
	fake := benchLikeFixture()
	srv := httptest.NewServer(fake.handler())
	t.Cleanup(srv.Close)

	mappings := []models.LEDMapping{
		// 1-based local ranges (the wizard's space), both on the data output.
		{MappingUUID: "map-c2", BelongsToContainer: "c2", ControllerUUID: "ctrl", Output: 1, PixelStart: 1, PixelEnd: 40, WLEDSegment: -1, OrderIndex: 1},
		{MappingUUID: "map-c3", BelongsToContainer: "c3", ControllerUUID: "ctrl", Output: 1, PixelStart: 41, PixelEnd: 80, WLEDSegment: -1, OrderIndex: 2},
	}
	plan, err := Provision(context.Background(), srv.Client(), srv.URL, mappings, map[string]string{"c2": "C-2", "c3": "C-3"})
	if err != nil {
		t.Fatalf("Provision: %v", err)
	}
	if len(plan.Segments) != 2 || plan.Skipped != 0 {
		t.Fatalf("plan = %+v, want 2 segments 0 skipped", plan)
	}
	// Deterministic (order index) order: C-2 first.
	if plan.Segments[0].Mapping != "map-c2" || plan.Segments[1].Mapping != "map-c3" {
		t.Fatalf("segment order = %v / %v, want c2 then c3", plan.Segments[0].Mapping, plan.Segments[1].Mapping)
	}
	if s := plan.Segments[0]; s.ID != 0 || s.Start != 1 || s.Stop != 40 || s.Output != 1 {
		t.Errorf("C-2 segment = %+v, want id 0 start 1 stop 40 out 1", s)
	}
	if s := plan.Segments[1]; s.ID != 1 || s.Start != 41 || s.Stop != 80 || s.Output != 1 {
		t.Errorf("C-3 segment = %+v, want id 1 start 41 stop 80 out 1", s)
	}

	// The cfg round trip: the vendor segment is gone, replaced by the plan.
	posted := fake.cfgPosts[len(fake.cfgPosts)-1]
	segs := segsOf(t, posted)
	if len(segs) != 2 {
		t.Fatalf("posted seg count = %d, want 2", len(segs))
	}
	if _, ok := posted["vendor_custom"]; !ok {
		t.Error("vendor_custom field did not survive the round trip")
	}
	if leds, _ := posted["leds"].(map[string]any); leds["count"] != float64(145) {
		t.Errorf("buffer = %v, want 145 (already big enough — never shrink)", leds["count"])
	}
	if nm, _ := segs[0]["nm"].(string); nm != "C-2" {
		t.Errorf("first seg nm = %q, want C-2", nm)
	}

	// The neutral resting state: master on at full brightness, every segment
	// disabled, black.
	st := fake.statePosts[len(fake.statePosts)-1]
	if st["on"] != true {
		t.Errorf("neutral on = %v, want true", st["on"])
	}
	segsRaw, _ := st["seg"].([]any)
	if len(segsRaw) != 1 {
		t.Fatalf("neutral seg count = %d, want 1 (the live state's)", len(segsRaw))
	}
	if seg, _ := segsRaw[0].(map[string]any); seg["on"] != false {
		t.Errorf("neutral seg on = %v, want false", seg["on"])
	}
}

// A stored segment id is stable across re-provisions; a new mapping takes the
// next free id without disturbing the kept one.
func TestProvision_KeepsStableIDs(t *testing.T) {
	fake := benchLikeFixture()
	srv := httptest.NewServer(fake.handler())
	t.Cleanup(srv.Close)

	mappings := []models.LEDMapping{
		{MappingUUID: "map-c2", BelongsToContainer: "c2", ControllerUUID: "ctrl", Output: 1, PixelStart: 1, PixelEnd: 40, WLEDSegment: 3},
		{MappingUUID: "map-c3", BelongsToContainer: "c3", ControllerUUID: "ctrl", Output: 1, PixelStart: 41, PixelEnd: 80, WLEDSegment: -1},
	}
	plan, err := Provision(context.Background(), srv.Client(), srv.URL, mappings, nil)
	if err != nil {
		t.Fatalf("Provision: %v", err)
	}
	if !plan.Segments[0].ReusedID || plan.Segments[0].ID != 3 {
		t.Errorf("C-2 segment = %+v, want the stored id 3 reused", plan.Segments[0])
	}
	if plan.Segments[1].ID != 0 {
		t.Errorf("C-3 segment id = %d, want 0 (the next free)", plan.Segments[1].ID)
	}
}

// Mappings bound to a non-addressable output are skipped and counted — never
// written, so the PWM output cannot light.
func TestProvision_SkipsNonAddressableOutputs(t *testing.T) {
	fake := benchLikeFixture()
	srv := httptest.NewServer(fake.handler())
	t.Cleanup(srv.Close)

	mappings := []models.LEDMapping{
		{MappingUUID: "map-pwm", BelongsToContainer: "cx", ControllerUUID: "ctrl", Output: 0, PixelStart: 1, PixelEnd: 1, WLEDSegment: -1},
	}
	plan, err := Provision(context.Background(), srv.Client(), srv.URL, mappings, nil)
	if err != nil {
		t.Fatalf("Provision: %v", err)
	}
	if plan.Skipped != 1 || len(plan.Segments) != 0 {
		t.Fatalf("plan = %+v, want 1 skipped 0 segments", plan)
	}
	// The cfg's segment array was still superseded (emptied).
	if segs := segsOf(t, fake.cfg); len(segs) != 0 {
		t.Errorf("cfg seg = %v, want empty", segs)
	}
}

// The buffer extends when the plan reaches past it — and never shrinks.
func TestProvision_ExtendsBufferOnly(t *testing.T) {
	fake := benchLikeFixture()
	fake.cfg["leds"] = map[string]any{"count": float64(50), "bri": float64(80)}
	srv := httptest.NewServer(fake.handler())
	t.Cleanup(srv.Close)

	mappings := []models.LEDMapping{
		{MappingUUID: "map-full", BelongsToContainer: "c9", ControllerUUID: "ctrl", Output: 1, PixelStart: 1, PixelEnd: 144, WLEDSegment: -1},
	}
	plan, err := Provision(context.Background(), srv.Client(), srv.URL, mappings, nil)
	if err != nil {
		t.Fatalf("Provision: %v", err)
	}
	if plan.BufferCount != 145 {
		t.Errorf("buffer = %d, want 145 (extended to cover the span)", plan.BufferCount)
	}
	if leds, _ := fake.cfg["leds"].(map[string]any); leds["count"] != float64(145) {
		t.Errorf("cfg buffer = %v, want 145", leds["count"])
	}
}

// A range that walks past the output's declared span is clamped into it.
func TestProvision_ClampsOutOfRangeRanges(t *testing.T) {
	fake := benchLikeFixture()
	srv := httptest.NewServer(fake.handler())
	t.Cleanup(srv.Close)

	mappings := []models.LEDMapping{
		{MappingUUID: "map-big", BelongsToContainer: "cx", ControllerUUID: "ctrl", Output: 1, PixelStart: 1, PixelEnd: 999, WLEDSegment: -1},
	}
	plan, err := Provision(context.Background(), srv.Client(), srv.URL, mappings, nil)
	if err != nil {
		t.Fatalf("Provision: %v", err)
	}
	if s := plan.Segments[0]; s.Start != 1 || s.Stop != 144 {
		t.Errorf("segment = start %d stop %d, want 1..144 (clamped to the output)", s.Start, s.Stop)
	}
}

// A failed neutral write does not undo the layout: the cfg is written, the
// error surfaces (the caller reports "provisioned, resting state failed").
func TestProvision_NeutralFailureReportsButKeepsLayout(t *testing.T) {
	fake := benchLikeFixture()
	fake.failState = true
	srv := httptest.NewServer(fake.handler())
	t.Cleanup(srv.Close)

	mappings := []models.LEDMapping{
		{MappingUUID: "map-c2", BelongsToContainer: "c2", ControllerUUID: "ctrl", Output: 1, PixelStart: 1, PixelEnd: 40, WLEDSegment: -1},
	}
	plan, err := Provision(context.Background(), srv.Client(), srv.URL, mappings, nil)
	if err == nil {
		t.Fatal("expected a neutral-resting-state error, got nil")
	}
	if len(plan.Segments) != 1 {
		t.Fatalf("plan = %+v, want the 1 segment despite the state failure", plan)
	}
	if len(fake.cfgPosts) != 1 {
		t.Fatalf("cfg posts = %d, want 1 (the layout IS saved)", len(fake.cfgPosts))
	}
}

// Provisioning the same model twice is a no-op: identical cfg document, no
// id churn.
func TestProvision_Idempotent(t *testing.T) {
	fake := benchLikeFixture()
	srv := httptest.NewServer(fake.handler())
	t.Cleanup(srv.Close)

	mappings := func() []models.LEDMapping {
		return []models.LEDMapping{
			{MappingUUID: "map-c2", BelongsToContainer: "c2", ControllerUUID: "ctrl", Output: 1, PixelStart: 1, PixelEnd: 40, WLEDSegment: 0},
			{MappingUUID: "map-c3", BelongsToContainer: "c3", ControllerUUID: "ctrl", Output: 1, PixelStart: 41, PixelEnd: 80, WLEDSegment: 1},
		}
	}
	first, err := Provision(context.Background(), srv.Client(), srv.URL, mappings(), nil)
	if err != nil {
		t.Fatalf("first Provision: %v", err)
	}
	for i := range mappings() {
		mappings()[i].WLEDSegment = first.Segments[i].ID // the caller persists the plan
	}
	second, err := Provision(context.Background(), srv.Client(), srv.URL, mappings(), nil)
	if err != nil {
		t.Fatalf("second Provision: %v", err)
	}
	if len(second.Segments) != 2 || second.Segments[0].ID != 0 || second.Segments[1].ID != 1 {
		t.Fatalf("second plan = %+v, want the same two ids (no churn)", second)
	}
	a, _ := json.Marshal(fake.cfgPosts[0])
	b, _ := json.Marshal(fake.cfgPosts[len(fake.cfgPosts)-1])
	if string(a) != string(b) {
		t.Errorf("cfg documents differ across re-provisions:\n%v\nvs\n%v", a, b)
	}
}
