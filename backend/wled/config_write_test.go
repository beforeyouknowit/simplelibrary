// Tests for the guided "LED outputs" apply step: the full-cfg round trip
// (only the wizard's keys change, vendor fields survive, the buffer extends
// but never shrinks) and the type catalog's inference defaults.
package wled

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// mutableFakeWLED is a tiny WLED whose cfg is mutable: GET /json/cfg serves
// the current document, POST /json/cfg replaces it (a WLED cfg save), and
// /json + /json/pins answer with minimal identity so FetchOutputsInfo is
// satisfied.
type mutableFakeWLED struct {
	cfg   map[string]any
	posts []map[string]any
}

func (f *mutableFakeWLED) handler() http.HandlerFunc {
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
			f.posts = append(f.posts, posted)
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/json":
			w.Write([]byte(`{"wled":{"name":"fake","ver":"16.0.1"},"info":{"name":"fake","ver":"16.0.1","leds":{"count":145}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

// gledoptoLikeCfg is the bench box's shape: a PWM output and one SK6812
// data output (the user's manual assignment), plus a vendor-only top-level
// field that must survive the round trip.
func gledoptoLikeCfg() map[string]any {
	return map[string]any{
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
	}
}

func TestApplyOutputConfig_RewritesOnlyManagedKeys(t *testing.T) {
	fake := &mutableFakeWLED{cfg: gledoptoLikeCfg()}
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	info, err := ApplyOutputConfig(context.Background(), testHTTPClient(), srv.URL, 1,
		ApplyOutputFields{Type: 22, Start: 0, Length: 100, MAPerLed: 60})
	if err != nil {
		t.Fatalf("ApplyOutputConfig: %v", err)
	}
	if info.Outputs[1].Type != 22 || info.Outputs[1].PixelStart != 0 || info.Outputs[1].PixelLen != 100 {
		t.Fatalf("post-write report = %+v, want type 22 at 0 len 100", info.Outputs[1])
	}

	posted := fake.posts[len(fake.posts)-1]
	ins := posted["hw"].(map[string]any)["led"].(map[string]any)["ins"].([]any)

	// The addressed entry carries exactly the managed keys, its vendor keys intact.
	e1 := ins[1].(map[string]any)
	if e1["type"] != float64(22) || e1["start"] != float64(0) || e1["len"] != float64(100) || e1["limm"] != float64(60) {
		t.Errorf("entry 1 managed keys = %v", e1)
	}
	if e1["nm"] != "My Strip" || !reflectIntsEqual(e1["pin"], 16) {
		t.Errorf("entry 1 vendor keys changed: %v", e1)
	}
	// The untouched output is byte-identical in its managed keys.
	e0 := ins[0].(map[string]any)
	if e0["type"] != float64(41) || e0["len"] != float64(1) || e0["nm"] != "PWM White" {
		t.Errorf("entry 0 was touched: %v", e0)
	}
	if _, hadLimm := e0["limm"]; hadLimm {
		t.Error("a limm key was added to the untouched output")
	}
	// The vendor top-level field survived.
	if vc, ok := posted["vendor_custom"].(map[string]any); !ok || vc["kept"] != float64(42) {
		t.Errorf("vendor_custom field lost: %v", posted["vendor_custom"])
	}
	// The buffer does not shrink: 0+100 < 145 → unchanged.
	if count := posted["leds"].(map[string]any)["count"]; count != float64(145) {
		t.Errorf("buffer count = %v, want 145 (never shrunk)", count)
	}
}

func TestApplyOutputConfig_ExtendsTheBuffer(t *testing.T) {
	fake := &mutableFakeWLED{cfg: gledoptoLikeCfg()}
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	if _, err := ApplyOutputConfig(context.Background(), testHTTPClient(), srv.URL, 1,
		ApplyOutputFields{Type: 30, Start: 1, Length: 200, MAPerLed: 0}); err != nil {
		t.Fatalf("ApplyOutputConfig: %v", err)
	}
	posted := fake.posts[len(fake.posts)-1]
	// start 1 + len 200 = 201 > 145 → the buffer is extended to cover it.
	if count := posted["leds"].(map[string]any)["count"]; count != float64(201) {
		t.Errorf("buffer count = %v, want 201", count)
	}
	// MAPerLed 0 leaves the existing limiter untouched.
	e1 := posted["hw"].(map[string]any)["led"].(map[string]any)["ins"].([]any)[1].(map[string]any)
	if e1["limm"] != float64(55) {
		t.Errorf("limm = %v, want the existing 55", e1["limm"])
	}
}

func TestApplyOutputConfig_LegacyEraShape(t *testing.T) {
	cfg := map[string]any{
		"leds": map[string]any{"count": float64(100)},
		"hw": map[string]any{
			"led": map[string]any{
				"total": float64(100),
				"ins": []any{
					// Legacy shape: a single-number pin, era-old type code.
					map[string]any{"pin": float64(16), "type": float64(3), "start": float64(0), "len": float64(100)},
				},
			},
		},
	}
	fake := &mutableFakeWLED{cfg: cfg}
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	if _, err := ApplyOutputConfig(context.Background(), testHTTPClient(), srv.URL, 0,
		ApplyOutputFields{Type: 2, Start: 0, Length: 50}); err != nil {
		t.Fatalf("ApplyOutputConfig (legacy): %v", err)
	}
	posted := fake.posts[len(fake.posts)-1]
	e0 := posted["hw"].(map[string]any)["led"].(map[string]any)["ins"].([]any)[0].(map[string]any)
	// The legacy single-number pin survives the round trip.
	if e0["pin"] != float64(16) || e0["type"] != float64(2) || e0["len"] != float64(50) {
		t.Errorf("legacy entry mangled: %v", e0)
	}
}

func TestApplyOutputConfig_UnknownIndex(t *testing.T) {
	fake := &mutableFakeWLED{cfg: gledoptoLikeCfg()}
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	if _, err := ApplyOutputConfig(context.Background(), testHTTPClient(), srv.URL, 7,
		ApplyOutputFields{Type: 22, Start: 0, Length: 10}); err == nil {
		t.Fatal("expected an error for an undeclared output index")
	}
	if len(fake.posts) != 0 {
		t.Errorf("a cfg was posted for an undeclared output: %d post(s)", len(fake.posts))
	}
}

func reflectIntsEqual(v any, want int) bool {
	pins, ok := v.([]any)
	if !ok {
		f, isNum := v.(float64)
		return isNum && int(f) == want
	}
	for _, p := range pins {
		if f, ok := p.(float64); !ok || int(f) != want {
			return false
		}
	}
	return len(pins) > 0
}

// --- The guided wizard's type catalog ---

func TestLEDTypeCatalog_Modern(t *testing.T) {
	catalog := LEDTypeCatalog(OutputsModern)

	byCode := map[int]LEDTypeInfo{}
	for _, ti := range catalog {
		byCode[ti.Code] = ti
	}
	// The bench strip's chip: present, 5V family, 55mA default.
	sk, ok := byCode[30]
	if !ok {
		t.Fatal("SK6812/WS2814 RGBW (30) is missing from the modern catalog")
	}
	if sk.Voltage != 5 || sk.SuggestedMA != 55 {
		t.Errorf("SK6812 defaults = %v/%v, want 5V/55mA", sk.Voltage, sk.SuggestedMA)
	}
	// A 12V product: 30mA default.
	apa, ok := byCode[51]
	if !ok {
		t.Fatal("APA102 (51) is missing from the modern catalog")
	}
	if apa.Voltage != 12 || apa.SuggestedMA != 30 {
		t.Errorf("APA102 defaults = %v/%v, want 12V/30mA", apa.Voltage, apa.SuggestedMA)
	}
	// Non-addressable families are excluded.
	for _, code := range []int{0, 1, 40, 41, 42, 80, 88} {
		if _, present := byCode[code]; present {
			t.Errorf("non-addressable type %d is in the catalog", code)
		}
	}
	// Sorted by code.
	for i := 1; i < len(catalog); i++ {
		if catalog[i-1].Code >= catalog[i].Code {
			t.Fatalf("catalog is not sorted at index %d", i)
		}
	}
}

func TestLEDTypeCatalog_Legacy(t *testing.T) {
	catalog := LEDTypeCatalog(OutputsLegacy)
	byCode := map[int]LEDTypeInfo{}
	for _, ti := range catalog {
		byCode[ti.Code] = ti
	}
	if _, ok := byCode[2]; !ok {
		t.Error("legacy WS2812 (2) is missing")
	}
	if _, ok := byCode[11]; !ok {
		t.Error("legacy APA102 (11) is missing")
	}
	if _, present := byCode[6]; present {
		t.Error("legacy PWM White (6) must not be offered")
	}
	if SuggestedMAForType(3, OutputsLegacy) != 55 {
		t.Error("legacy SK6812 (3) should default to 55mA")
	}
}

// The power-estimate math the wizard runs client-side is plain arithmetic,
// but the voltage table feeds it: a spot-check of the inference.
func TestSuggestedMAForType_UnknownIsZero(t *testing.T) {
	if SuggestedMAForType(999, OutputsModern) != 0 {
		t.Error("an unknown type must carry no mA opinion")
	}
	if strings.TrimSpace(LEDTypeName(999, OutputsModern)) == "" {
		t.Error("unknown types still get a fallback name")
	}
}
