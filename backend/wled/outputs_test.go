package wled

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// fakeWLEDEndpoints serves a canned device: every path maps to a fixed body.
// Missing paths 404, like a real WLED for endpoints it does not implement.
type fakeWLEDEndpoints struct {
	cfg     string
	json    string // GET /json (identity + state)
	ledType string // GET /json/data/led_types
	pins    string // GET /json/pins
}

func (f fakeWLEDEndpoints) handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, ok := map[string]string{
			"/json/cfg":            f.cfg,
			"/json":                f.json,
			"/json/data/led_types": f.ledType,
			"/json/pins":           f.pins,
		}[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, body)
	}
}

// legacyDevice mimics a ≤0.14-era / vendor-fork controller: "pin" as a
// single number (+pin2), wled identity object, no "out" on segments, no
// /json/pins endpoint (pre-16.0.0).
var legacyDevice = fakeWLEDEndpoints{
	cfg: `{
		"hw": {"led": {"total": 31, "ins": [
			{"type": 1, "start": 0, "len": 1, "pin": 2, "pin2": 4, "ledma": 55},
			{"type": 22, "start": 1, "len": 30, "pin": 16, "ledma": 55, "pin2": -1, "pin3": -1}
		]}}
	}`,
	json: `{"wled":{"name":"WLED-VendorFork","ver":"16.0.1"},
		"state":{"on":true,"seg":[{"id":0,"start":0,"stop":31},{"id":1,"start":1,"stop":31}]}}`,
	ledType: `["Off","PWM RGB","PWM RGBW","On/Off","","","","","","","","","","","","","","APA102","","","","","WS2812"]`,
}

// modernDevice mimics a 16.x mainline controller: "pin" as an array, "nm"
// names, info identity object, "out" on segments, /json/pins present.
var modernDevice = fakeWLEDEndpoints{
	cfg: `{
		"hw": {"led": {"total": 30, "ins": [
			{"start": 0, "len": 30, "pin": [16, 255, 255, 255, 255], "order": 0, "rev": false,
			 "skip": 0, "type": 22, "ref": false, "rgbwm": 0, "freq": 0, "maxpwr": 0,
			 "ledma": 55, "drv": 0, "text": "", "nm": "Living room"}
		]}}
	}`,
	json: `{"info":{"name":"WLED","ver":"16.0.1","leds":{"count":30}},
		"state":{"on":true,"seg":[{"id":0,"start":0,"stop":30,"out":0}]}}`,
	ledType: `["Off","PWM RGB","PWM RGBW","On/Off","","","","","","","","","","","","","","APA102","","","","","WS2812"]`,
	pins:    `{"16": "LED data"}`,
}

func newFakeWLEDDevice(t *testing.T, f fakeWLEDEndpoints) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(f.handler())
	t.Cleanup(srv.Close)
	return srv
}

func testHTTPClient() *http.Client { return &http.Client{Timeout: 2 * time.Second} }

// The legacy shape: number pins, wled identity, no "out", no /json/pins.
func TestFetchOutputsInfo_LegacyDevice(t *testing.T) {
	srv := newFakeWLEDDevice(t, legacyDevice)

	info, err := FetchOutputsInfo(context.Background(), testHTTPClient(), srv.URL)
	if err != nil {
		t.Fatalf("FetchOutputsInfo: %v", err)
	}
	if info.OutputsModel != OutputsLegacy {
		t.Errorf("outputs_model = %q, want %q", info.OutputsModel, OutputsLegacy)
	}
	if info.Name != "WLED-VendorFork" || info.Version != "16.0.1" {
		t.Errorf("identity = %q %q, want WLED-VendorFork 16.0.1", info.Name, info.Version)
	}
	if info.PixelCount != 31 {
		t.Errorf("pixel_count = %d, want 31", info.PixelCount)
	}
	if info.SegmentOutSupported {
		t.Error("segment_out_supported = true, want false (legacy state has no out key)")
	}
	if len(info.Outputs) != 2 {
		t.Fatalf("outputs = %d, want 2", len(info.Outputs))
	}
	first, second := info.Outputs[0], info.Outputs[1]
	if first.PixelStart != 0 || first.PixelLen != 1 {
		t.Errorf("output 0 range = %d+%d, want 0+1", first.PixelStart, first.PixelLen)
	}
	if len(first.Pins) != 2 || first.Pins[0] != 2 || first.Pins[1] != 4 {
		t.Errorf("output 0 pins = %v, want [2 4]", first.Pins)
	}
	if first.TypeName != "PWM RGB" {
		t.Errorf("output 0 type_name = %q, want PWM RGB", first.TypeName)
	}
	if first.Label != "Output 1" {
		t.Errorf("output 0 label = %q, want Output 1 (no device name given)", first.Label)
	}
	if second.PixelStart != 1 || second.PixelLen != 30 {
		t.Errorf("output 1 range = %d+%d, want 1+30", second.PixelStart, second.PixelLen)
	}
	// -1 placeholder pins must be dropped, keeping the single data pin.
	if len(second.Pins) != 1 || second.Pins[0] != 16 {
		t.Errorf("output 1 pins = %v, want [16]", second.Pins)
	}
	if info.PinFunctions != nil {
		t.Errorf("pin_functions = %v, want nil (endpoint absent)", info.PinFunctions)
	}
}

// The modern shape: pin arrays with 255 sentinels, info identity, "out" on
// segments, /json/pins present, device-named output.
func TestFetchOutputsInfo_ModernDevice(t *testing.T) {
	srv := newFakeWLEDDevice(t, modernDevice)

	info, err := FetchOutputsInfo(context.Background(), testHTTPClient(), srv.URL)
	if err != nil {
		t.Fatalf("FetchOutputsInfo: %v", err)
	}
	if info.OutputsModel != OutputsModern {
		t.Errorf("outputs_model = %q, want %q", info.OutputsModel, OutputsModern)
	}
	if info.Name != "WLED" || info.Version != "16.0.1" {
		t.Errorf("identity = %q %q, want WLED 16.0.1", info.Name, info.Version)
	}
	if !info.SegmentOutSupported {
		t.Error("segment_out_supported = false, want true (16.x state carries out)")
	}
	if len(info.Outputs) != 1 {
		t.Fatalf("outputs = %d, want 1", len(info.Outputs))
	}
	out := info.Outputs[0]
	if out.Label != "Living room" {
		t.Errorf("label = %q, want Living room", out.Label)
	}
	if out.TypeName != "WS2812" {
		t.Errorf("type_name = %q, want WS2812", out.TypeName)
	}
	if len(out.Pins) != 1 || out.Pins[0] != 16 {
		t.Errorf("pins = %v, want [16] (255 sentinels dropped)", out.Pins)
	}
	if got := info.PinFunctions["16"]; got != "LED data" {
		t.Errorf("pin_functions[16] = %q, want LED data", got)
	}
}

// A few builds write the output list at top level "outputs" instead of
// hw.led.ins — the parser must fall back to it.
func TestFetchOutputsInfo_TopLevelOutputsFallback(t *testing.T) {
	device := fakeWLEDEndpoints{
		cfg:  `{"outputs": [{"start": 0, "len": 10, "pin": [5]}], "hw": {"led": {"total": 10}}}`,
		json: `{"wled":{"name":"X","ver":"0.12.0"},"state":{"on":false,"seg":[]}}`,
	}
	srv := newFakeWLEDDevice(t, device)

	info, err := FetchOutputsInfo(context.Background(), testHTTPClient(), srv.URL)
	if err != nil {
		t.Fatalf("FetchOutputsInfo: %v", err)
	}
	if len(info.Outputs) != 1 || info.Outputs[0].PixelLen != 10 {
		t.Fatalf("outputs = %#v, want one 10-pixel output", info.Outputs)
	}
}

// No outputs at all (a fresh controller with nothing configured) is a valid
// result, not an error.
func TestFetchOutputsInfo_NoOutputs(t *testing.T) {
	srv := newFakeWLEDDevice(t, fakeWLEDEndpoints{
		cfg:  `{"hw": {"led": {"total": 0}}}`,
		json: `{"wled":{"name":"X","ver":"0.14.0"},"state":{"on":false,"seg":[]}}`,
	})

	info, err := FetchOutputsInfo(context.Background(), testHTTPClient(), srv.URL)
	if err != nil {
		t.Fatalf("FetchOutputsInfo: %v", err)
	}
	if len(info.Outputs) != 0 {
		t.Errorf("outputs = %d, want 0", len(info.Outputs))
	}
}

// A controller whose /json/cfg is unreachable is an error the handler turns
// into an actionable 502.
func TestFetchOutputsInfo_Unreachable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()

	if _, err := FetchOutputsInfo(context.Background(), testHTTPClient(), srv.URL); err == nil {
		t.Fatal("expected an error for a controller with no /json/cfg")
	}
}

// Without a device led_types table the built-in era tables must supply the
// names, and the era-aware rule must classify: the modern 48-63 two-pin
// block is addressable (a naive ">=40" rule would wrongly dim it), while the
// On/Off and PWM families are not.
func TestFetchOutputsInfo_ModernEraClassification(t *testing.T) {
	device := fakeWLEDEndpoints{
		cfg: `{
			"hw": {"led": {"total": 200, "ins": [
				{"start": 0, "len": 1, "pin": [2, 4], "type": 42, "drv": 0},
				{"start": 1, "len": 440, "pin": [16], "type": 30, "drv": 0},
				{"start": 441, "len": 20, "pin": [5], "type": 22, "drv": 0},
				{"start": 461, "len": 10, "pin": [18, 17], "type": 51, "drv": 0},
				{"start": 471, "len": 1, "pin": [25], "type": 40, "drv": 0},
				{"start": 472, "len": 8, "pin": [21, 22], "type": 80, "drv": 0},
				{"start": 480, "len": 3, "pin": [26], "type": 99, "drv": 0}
			]}}
		}`,
		json: `{"info":{"name":"WLED","ver":"16.0.1"},"state":{"on":false,"seg":[]}}`,
	}
	srv := newFakeWLEDDevice(t, device)

	info, err := FetchOutputsInfo(context.Background(), testHTTPClient(), srv.URL)
	if err != nil {
		t.Fatalf("FetchOutputsInfo: %v", err)
	}
	if info.OutputsModel != OutputsModern {
		t.Fatalf("outputs_model = %q, want modern", info.OutputsModel)
	}
	if len(info.Outputs) != 7 {
		t.Fatalf("outputs = %d, want 7", len(info.Outputs))
	}

	want := map[int]struct {
		name        string
		addressable bool
	}{
		0: {"PWM CCT", false},
		1: {"SK6812/WS2814 RGBW", true},
		2: {"WS281x RGB", true},
		3: {"APA102 RGB", true},
		4: {"On/Off", false},
		5: {"DDP RGB (network)", false},
		6: {"Type 99", true},
	}
	for i, o := range info.Outputs {
		w := want[i]
		if o.TypeName != w.name {
			t.Errorf("output %d type_name = %q, want %q", i, o.TypeName, w.name)
		}
		if o.Addressable != w.addressable {
			t.Errorf("output %d (type %d) addressable = %v, want %v", i, o.Type, o.Addressable, w.addressable)
		}
	}
}

// The legacy era has its own (older) code space: the same lookup must NOT
// hand a legacy box a modern-era name, and its non-addressable family is the
// old PWM block (6-10).
func TestFetchOutputsInfo_LegacyEraClassification(t *testing.T) {
	device := fakeWLEDEndpoints{
		cfg: `{
			"hw": {"led": {"total": 30, "ins": [
				{"type": 2, "start": 0, "len": 10, "pin": 16},
				{"type": 6, "start": 10, "len": 2, "pin": 2},
				{"type": 30, "start": 12, "len": 18, "pin": 5}
			]}}
		}`,
		json: `{"wled":{"name":"WLED","ver":"0.10.0"},"state":{"on":false,"seg":[]}}`,
	}
	srv := newFakeWLEDDevice(t, device)

	info, err := FetchOutputsInfo(context.Background(), testHTTPClient(), srv.URL)
	if err != nil {
		t.Fatalf("FetchOutputsInfo: %v", err)
	}
	if info.OutputsModel != OutputsLegacy {
		t.Fatalf("outputs_model = %q, want legacy", info.OutputsModel)
	}
	if got := info.Outputs[0].TypeName; got != "WS2812 RGB" {
		t.Errorf("output 0 type_name = %q, want WS2812 RGB", got)
	}
	if info.Outputs[0].Addressable != true {
		t.Error("output 0 (legacy type 2) addressable = false, want true")
	}
	if got := info.Outputs[1].TypeName; got != "PWM White" {
		t.Errorf("output 1 type_name = %q, want PWM White", got)
	}
	if info.Outputs[1].Addressable != false {
		t.Error("output 1 (legacy type 6) addressable = true, want false")
	}
	// 30 is not a legacy-era code: unnamed, and the safe default — addressable.
	if got := info.Outputs[2].TypeName; got != "Type 30" {
		t.Errorf("output 2 type_name = %q, want Type 30", got)
	}
	if info.Outputs[2].Addressable != true {
		t.Error("output 2 (legacy type 30, unknown) addressable = false, want true")
	}
}

// A device-served name always beats the built-in table (the device knows its
// own firmware best, including fork-defined types).
func TestFetchOutputsInfo_DeviceNamePrecedence(t *testing.T) {
	device := fakeWLEDEndpoints{
		cfg:     `{"hw": {"led": {"total": 5, "ins": [{"start": 0, "len": 5, "pin": [16], "type": 22, "drv": 0}]}}}`,
		json:    `{"info":{"name":"WLED","ver":"16.0.1"},"state":{"on":false,"seg":[]}}`,
		ledType: `[{"i":22,"c":1,"t":"D","n":"Fork Custom WS2812"}]`,
	}
	srv := newFakeWLEDDevice(t, device)

	info, err := FetchOutputsInfo(context.Background(), testHTTPClient(), srv.URL)
	if err != nil {
		t.Fatalf("FetchOutputsInfo: %v", err)
	}
	if got := info.Outputs[0].TypeName; got != "Fork Custom WS2812" {
		t.Errorf("type_name = %q, want the device-served name", got)
	}
	// Classification still comes from the built-in era rule, not the device.
	if !info.Outputs[0].Addressable {
		t.Error("type 22 must stay addressable regardless of its displayed name")
	}
}

// The two led_types shapes must both decode, and garbage must degrade to nil
// (the built-in tables take over) rather than fail the whole inspect.
func TestFetchLEDTypeNamesBody_Shapes(t *testing.T) {
	// Object array (16.x mainline): {i, c, t, n} records.
	if m := fetchLEDTypeNamesBody([]byte(`[{"i":22,"c":1,"t":"D","n":"WS281x RGB"},{"i":30,"c":1,"t":"D","n":"SK6812/WS2814 RGBW"}]`)); len(m) != 2 || m[22] != "WS281x RGB" || m[30] != "SK6812/WS2814 RGBW" {
		t.Errorf("object shape: got %#v", m)
	}
	// String array (older builds): position is the code; blanks drop out.
	if m := fetchLEDTypeNamesBody([]byte(`["Off","PWM RGB","","WS2812"]`)); len(m) != 3 || m[0] != "Off" || m[1] != "PWM RGB" || m[3] != "WS2812" {
		t.Errorf("string shape: got %#v", m)
	}
	if m := fetchLEDTypeNamesBody([]byte(`not json`)); m != nil {
		t.Errorf("garbage: got %#v, want nil", m)
	}
}

// A fully dead controller (connection refused) is an error, not a panic.
func TestFetchOutputsInfo_DeadController(t *testing.T) {
	// An httptest server that is closed immediately refuses connections.
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()

	if _, err := FetchOutputsInfo(context.Background(), testHTTPClient(), url); err == nil {
		t.Fatal("expected an error for an unreachable controller")
	}
}
