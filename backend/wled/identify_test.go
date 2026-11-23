package wled

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// recordingWLED is a fake controller: /json serves a fixed state document and
// every POST /json/state payload is recorded for assertions.
type recordingWLED struct {
	srv    *httptest.Server
	mu     sync.Mutex
	posted []map[string]any
}

func newRecordingWLED(t *testing.T, stateBody string) *recordingWLED {
	t.Helper()
	r := &recordingWLED{}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/json":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, stateBody)
		case "/json/state":
			var body map[string]any
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			r.mu.Lock()
			r.posted = append(r.posted, body)
			r.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{}`)
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(r.srv.Close)
	return r
}

// segPosts groups the recorded payloads by segment id (master-level payloads
// without a "seg" object are ignored).
func (r *recordingWLED) segPosts() map[int][]map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[int][]map[string]any)
	for _, body := range r.posted {
		seg, ok := body["seg"].(map[string]any)
		if !ok {
			continue
		}
		id, _ := seg["id"].(float64)
		out[int(id)] = append(out[int(id)], seg)
	}
	return out
}

// The whole-device identify (outputIdx -1) lights EVERY segment with the
// rainbow wave, fades, and switches each off.
func TestRunIdentify_WholeDevice(t *testing.T) {
	r := newRecordingWLED(t, `{"state":{"on":true,"seg":[{"id":0},{"id":1}]}}`)

	info := &WLEDOutputsInfo{SegmentOutSupported: false, Outputs: []WLEDOutput{}}
	if err := RunIdentify(context.Background(), testHTTPClient(), r.srv.URL, info, -1, 40*time.Millisecond, 20*time.Millisecond, IdentifyOptions{}); err != nil {
		t.Fatalf("RunIdentify: %v", err)
	}

	posts := r.segPosts()
	for _, id := range []int{0, 1} {
		found := posts[id]
		if len(found) == 0 {
			t.Fatalf("segment %d never addressed", id)
		}
		var sawWave, sawOff bool
		for _, seg := range found {
			if fx, _ := seg["fx"].(float64); fx == identifyEffect {
				sawWave = true
			}
			if on, _ := seg["on"].(bool); !on {
				sawOff = true
			}
		}
		if !sawWave {
			t.Errorf("segment %d: no rainbow-wave frame posted", id)
		}
		if !sawOff {
			t.Errorf("segment %d: never switched off (fade incomplete)", id)
		}
	}
}

// On builds with per-segment output routing, a per-output identify touches
// ONLY the segments whose "out" matches.
func TestRunIdentify_PerOutputViaOutKey(t *testing.T) {
	r := newRecordingWLED(t, `{"state":{"on":true,"seg":[{"id":0,"out":0},{"id":1,"out":1}]}}`)

	info := &WLEDOutputsInfo{
		SegmentOutSupported: true,
		Outputs: []WLEDOutput{
			{Index: 0, Label: "Output 1", PixelStart: 0, PixelLen: 10},
			{Index: 1, Label: "Output 2", PixelStart: 10, PixelLen: 10},
		},
	}
	if err := RunIdentify(context.Background(), testHTTPClient(), r.srv.URL, info, 1, 40*time.Millisecond, 20*time.Millisecond, IdentifyOptions{}); err != nil {
		t.Fatalf("RunIdentify: %v", err)
	}

	posts := r.segPosts()
	if len(posts[0]) != 0 {
		t.Errorf("segment 0 (output 0) must not be touched, got %d posts", len(posts[0]))
	}
	if len(posts[1]) == 0 {
		t.Error("segment 1 (output 1) must be lit")
	}
}

// On builds without per-segment routing, the output's DECLARED pixel range is
// the fallback: only segments whose span overlaps it are lit (boundary
// overlap included, disjoint segments excluded).
func TestRunIdentify_PerOutputViaRangeOverlap(t *testing.T) {
	// seg 0: pixels 0-9 (disjoint), seg 1: 10-19 (inside), seg 2: 15-24
	// (overlaps the output's 10-19 range partway through).
	r := newRecordingWLED(t,
		`{"state":{"on":true,"seg":`+
			`[{"id":0,"start":0,"len":10},{"id":1,"start":10,"len":10},{"id":2,"start":15,"len":10}]}}`)

	info := &WLEDOutputsInfo{
		SegmentOutSupported: false,
		Outputs: []WLEDOutput{
			{Index: 0, Label: "Output 1", PixelStart: 0, PixelLen: 10},
			{Index: 1, Label: "Output 2", PixelStart: 10, PixelLen: 10},
		},
	}
	if err := RunIdentify(context.Background(), testHTTPClient(), r.srv.URL, info, 1, 40*time.Millisecond, 20*time.Millisecond, IdentifyOptions{}); err != nil {
		t.Fatalf("RunIdentify: %v", err)
	}

	posts := r.segPosts()
	if len(posts[0]) != 0 {
		t.Errorf("disjoint segment 0 must not be touched, got %d posts", len(posts[0]))
	}
	if len(posts[1]) == 0 {
		t.Error("segment 1 (inside the range) must be lit")
	}
	if len(posts[2]) == 0 {
		t.Error("segment 2 (partly overlapping the range) must be lit")
	}
}

// An output index the device does not declare is an error, not a silent
// whole-device light-up (the handler also rejects these before starting).
func TestRunIdentify_UnknownOutput(t *testing.T) {
	r := newRecordingWLED(t, `{"state":{"on":true,"seg":[{"id":0}]}}`)
	info := &WLEDOutputsInfo{SegmentOutSupported: false, Outputs: []WLEDOutput{{Index: 0, PixelStart: 0, PixelLen: 1}}}

	err := RunIdentify(context.Background(), testHTTPClient(), r.srv.URL, info, 5, 40*time.Millisecond, 20*time.Millisecond, IdentifyOptions{})
	if err == nil {
		t.Fatal("expected an error for an undeclared output index")
	}
}

// An unreachable controller reports a hard error (the handler maps it to 502
// before the goroutine would even start, but the function itself must fail
// rather than no-op).
func TestRunIdentify_Unreachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()
	// /json returning 404 makes getJSON fail — the closest stand-in for a
	// dead device short of dial errors.
	if err := RunIdentify(context.Background(), testHTTPClient(), srv.URL, &WLEDOutputsInfo{}, -1, 10*time.Millisecond, 10*time.Millisecond, IdentifyOptions{}); err == nil {
		t.Fatal("expected an error for an unreachable controller")
	}
}

// A cancelled context aborts mid-wave with the context error, after the
// start frames but before the fade completes.
func TestRunIdentify_ContextCancel(t *testing.T) {
	r := newRecordingWLED(t, `{"state":{"on":true,"seg":[{"id":0}]}}`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()

	err := RunIdentify(ctx, testHTTPClient(), r.srv.URL, &WLEDOutputsInfo{}, -1, 500*time.Millisecond, 50*time.Millisecond, IdentifyOptions{})
	if err == nil {
		t.Fatal("expected the context error on cancellation")
	}
}

// An effect NAME from the controller's live /json table is resolved to its
// registration index (array position == effect id); matching is
// case-insensitive, and the posted frame carries the resolved index.
func TestRunIdentify_EffectNameResolution(t *testing.T) {
	// A live table in which "Rainbow" is NOT the fallback effect — the
	// posted fx must be the table's index (3), not the hardcoded 5.
	r := newRecordingWLED(t, `{"state":{"on":true,"seg":[{"id":0}]},"effects":["Static Color","Solid Color","Twinkle","rainbow"]}`)
	info := &WLEDOutputsInfo{SegmentOutSupported: false, Outputs: []WLEDOutput{}}

	if err := RunIdentify(context.Background(), testHTTPClient(), r.srv.URL, info, -1, 40*time.Millisecond, 20*time.Millisecond,
		IdentifyOptions{EffectName: "Rainbow"}); err != nil {
		t.Fatalf("RunIdentify: %v", err)
	}

	posts := r.segPosts()
	for _, seg := range posts[0] {
		if fx, _ := seg["fx"].(float64); fx == identifyEffect {
			t.Errorf("fx = %v: the requested effect name must win over the fallback", fx)
		}
	}
	sawIndex := false
	for _, seg := range posts[0] {
		if fx, _ := seg["fx"].(float64); fx == 3 {
			sawIndex = true
		}
	}
	if !sawIndex {
		t.Errorf("no start frame carried the resolved effect index 3: %v", posts[0])
	}
}

// An unresolvable effect name falls back to the classic wave effect (a typo
// or a renamed effect must not silently no-op the identify).
func TestRunIdentify_UnknownEffectFallsBack(t *testing.T) {
	r := newRecordingWLED(t, `{"state":{"on":true,"seg":[{"id":0}]},"effects":["Static Color","Rainbow"]}`)
	info := &WLEDOutputsInfo{SegmentOutSupported: false, Outputs: []WLEDOutput{}}

	if err := RunIdentify(context.Background(), testHTTPClient(), r.srv.URL, info, -1, 40*time.Millisecond, 20*time.Millisecond,
		IdentifyOptions{EffectName: "NoSuchEffect"}); err != nil {
		t.Fatalf("RunIdentify: %v", err)
	}

	// Only the start frames (on=true) carry the effect choice; the switch-off
	// frame deliberately posts fx 0, so it must not count as a mismatch.
	for _, seg := range r.segPosts()[0] {
		on, _ := seg["on"].(bool)
		if !on {
			continue
		}
		if fx, _ := seg["fx"].(float64); fx != identifyEffect {
			t.Errorf("fx = %v, want the fallback %v", fx, identifyEffect)
		}
	}
}

// The two-brightness-band look: both palette colours set → the start frame
// carries c1/c2 plus the "Fixed" palette index.
func TestRunIdentify_TwoStopPalette(t *testing.T) {
	r := newRecordingWLED(t, `{"state":{"on":true,"seg":[{"id":0}]}}`)
	info := &WLEDOutputsInfo{SegmentOutSupported: false, Outputs: []WLEDOutput{}}

	if err := RunIdentify(context.Background(), testHTTPClient(), r.srv.URL, info, -1, 40*time.Millisecond, 20*time.Millisecond,
		IdentifyOptions{C1: 0x123456, C2: 0x091A2B, Palette: 2}); err != nil {
		t.Fatalf("RunIdentify: %v", err)
	}

	sawPalette := false
	for _, seg := range r.segPosts()[0] {
		if c1, _ := seg["c1"].(float64); c1 == 0x123456 {
			if c2, _ := seg["c2"].(float64); c2 != 0x091A2B {
				t.Errorf("c2 = %v, want 0x091A2B", c2)
			}
			if pl, _ := seg["pl"].(float64); pl != 2 {
				t.Errorf("pl = %v, want 2 (Fixed)", pl)
			}
			sawPalette = true
		}
	}
	if !sawPalette {
		t.Errorf("no start frame carried the c1 palette: %v", r.segPosts()[0])
	}
}

// One colour set (the other zero) means "no custom palette": the frame must
// not carry a half-configured two-stop palette.
func TestRunIdentify_SingleColourNoPalette(t *testing.T) {
	r := newRecordingWLED(t, `{"state":{"on":true,"seg":[{"id":0}]}}`)
	info := &WLEDOutputsInfo{SegmentOutSupported: false, Outputs: []WLEDOutput{}}

	if err := RunIdentify(context.Background(), testHTTPClient(), r.srv.URL, info, -1, 40*time.Millisecond, 20*time.Millisecond,
		IdentifyOptions{C1: 0x123456}); err != nil {
		t.Fatalf("RunIdentify: %v", err)
	}

	for _, seg := range r.segPosts()[0] {
		_, hasC1 := seg["c1"]
		_, hasC2 := seg["c2"]
		_, hasPl := seg["pl"]
		if hasC1 || hasC2 || hasPl {
			t.Errorf("a single colour must not configure a palette: %v", seg)
		}
	}
}
