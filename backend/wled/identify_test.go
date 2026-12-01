package wled

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// fastIdentify shortens the pulse period (and restores it after the test) so
// run-level tests stay quick.
func fastIdentify(t *testing.T) {
	t.Helper()
	old := identifyPulsePeriod
	identifyPulsePeriod = 5 * time.Millisecond
	t.Cleanup(func() { identifyPulsePeriod = old })
}

// newIdentifyBox is a stateful vendor-semantics fake box (the 78 pattern):
// one seeded live segment, /json/state served over HTTP.
func newIdentifyBox(t *testing.T, lc int) (*vendorFake, *httptest.Server) {
	t.Helper()
	v := newVendorFake(t, lc)
	v.seedSeg(0, false, 0)
	return v, v.server(t)
}

// The whole-device lifecycle: a temp segment (next free id) spanning the
// whole buffer is created, pulsed in the run's hue, then the stop sequence
// fades it, neutralises the user's own armed segments, and deletes the temp
// segment.
func TestRunIdentify_WholeDeviceLifecycle(t *testing.T) {
	fastIdentify(t)
	v := newVendorFake(t, 3)
	v.seedSeg(0, true, 9)  // the user's rainbow
	v.seedSeg(1, true, 13) // a second armed effect
	srv := v.server(t)

	info := &WLEDOutputsInfo{PixelCount: 20, Outputs: []WLEDOutput{}}
	if err := RunIdentify(context.Background(), testHTTPClient(), srv.URL, info, -1, 20*time.Millisecond, 10*time.Millisecond,
		IdentifyOptions{Colour: 0x00FF00}); err != nil {
		t.Fatalf("RunIdentify: %v", err)
	}

	// The create frame: temp id 2, the whole 20-pixel buffer, Solid + hue.
	creates := v.postsToSeg(2)
	if len(creates) == 0 {
		t.Fatalf("no frame ever addressed the temp segment: %v", v.posted)
	}
	cr := creates[0]
	if s, _ := cr["start"].(float64); int(s) != 0 {
		t.Errorf("temp segment start = %v, want 0", s)
	}
	if s, _ := cr["stop"].(float64); int(s) != 19 {
		t.Errorf("temp segment stop = %v, want 19 (inclusive)", s)
	}
	if l, _ := cr["len"].(float64); int(l) != 20 {
		t.Errorf("temp segment len = %v, want 20", l)
	}
	if fx, _ := cr["fx"].(float64); int(fx) != identifyEffect {
		t.Errorf("temp segment fx = %v, want Solid (0)", fx)
	}
	col, _ := cr["col"].([]any)
	inner, _ := col[0].([]any) // a WLED colour array (the box zero-extends to its lc)
	if len(inner) != 3 || inner[0].(float64) != 0 || inner[1].(float64) != 255 || inner[2].(float64) != 0 {
		t.Errorf("temp segment col = %v, want [[0 255 0]]", col)
	}
	if _, has := cr["out"]; has {
		t.Errorf("a whole-device run must not carry an out key")
	}

	// The pulse: at least one dimmed band frame.
	sawDim := false
	for _, f := range v.postsToSeg(2) {
		if b, _ := f["bri"].(float64); int(b) == identifyPulseBris[1] {
			sawDim = true
		}
	}
	if !sawDim {
		t.Error("no dimmed pulse frame posted (the band look is missing)")
	}

	// Final state: the user's segments are neutral (off + Solid + black,
	// lc-width colour), and the temp segment is gone.
	if !v.allSegsOffAndSolid() {
		t.Errorf("segments not neutral after the run: seg0=%+v seg1=%+v", v.segState(0), v.segState(1))
	}
	s := v.segState(0)
	for i, ch := range s.Col {
		if ch != 0 {
			t.Errorf("neutral col channel %d = %d, want 0", i, ch)
		}
	}
	v.mu.Lock()
	_, tempStillThere := v.segs[2]
	v.mu.Unlock()
	if tempStillThere {
		t.Error("the temp segment must be deleted at the end")
	}
}

// A per-output run (on a build that routes segments per output) spans the
// output's declared range and carries the out key.
func TestRunIdentify_PerOutput(t *testing.T) {
	fastIdentify(t)
	info := &WLEDOutputsInfo{
		SegmentOutSupported: true,
		PixelCount:          20,
		Outputs: []WLEDOutput{
			{Index: 0, Label: "Output 1", PixelStart: 0, PixelLen: 10},
			{Index: 1, Label: "Output 2", PixelStart: 10, PixelLen: 10},
		},
	}

	v := newVendorFake(t, 3)
	v.seedSeg(0, true, 9) // the user's effect, overlapping output 0
	srv := v.server(t)

	if err := RunIdentify(context.Background(), testHTTPClient(), srv.URL, info, 1, 20*time.Millisecond, 10*time.Millisecond,
		IdentifyOptions{Colour: 0xFF0000}); err != nil {
		t.Fatalf("RunIdentify: %v", err)
	}
	cr := v.postsToSeg(1)[0]
	if s, _ := cr["start"].(float64); int(s) != 10 {
		t.Errorf("temp segment start = %v, want 10 (the output's range)", s)
	}
	if s, _ := cr["stop"].(float64); int(s) != 19 {
		t.Errorf("temp segment stop = %v, want 19", s)
	}
	if o, _ := cr["out"].(float64); int(o) != 1 {
		t.Errorf("temp segment out = %v, want 1", o)
	}
	if !v.allSegsOffAndSolid() {
		t.Error("the run must end neutral (the user's output-0 effect stopped)")
	}
	v.mu.Lock()
	_, temp := v.segs[1]
	v.mu.Unlock()
	if temp {
		t.Error("the temp segment must be deleted at the end")
	}
}

// On a build WITHOUT per-segment routing (the vendor box), the same per-output
// run must omit the out key — the span alone addresses the flat buffer.
func TestRunIdentify_PerOutputNoRouting(t *testing.T) {
	fastIdentify(t)
	info := &WLEDOutputsInfo{
		SegmentOutSupported: false,
		PixelCount:          20,
		Outputs: []WLEDOutput{
			{Index: 0, Label: "Output 1", PixelStart: 0, PixelLen: 10},
			{Index: 1, Label: "Output 2", PixelStart: 10, PixelLen: 10},
		},
	}
	v := newVendorFake(t, 3)
	v.seedSeg(0, false, 0) // one live segment → the temp one is id 1
	srv := v.server(t)
	if err := RunIdentify(context.Background(), testHTTPClient(), srv.URL, info, 1, 20*time.Millisecond, 10*time.Millisecond,
		IdentifyOptions{Colour: 0x0000FF}); err != nil {
		t.Fatalf("RunIdentify: %v", err)
	}
	cr := v.postsToSeg(1)[0]
	if _, has := cr["out"]; has {
		t.Errorf("a no-routing build must not carry an out key")
	}
}

// The vendor bench scenario: a 5-channel (RGBWW-class) box with the user's
// Rainbow armed on segment 0; the wizard identifies the C-2 mapping's range
// (1-based 1..40 within the 145-px output).
func TestRunIdentify_VendorBoxScenario(t *testing.T) {
	fastIdentify(t)
	v := newVendorFake(t, 5)
	v.seedSeg(0, true, 9) // the Rainbow the user had playing in the WLED UI
	srv := v.server(t)

	info := &WLEDOutputsInfo{
		SegmentOutSupported: false,
		PixelCount:          145,
		Outputs:             []WLEDOutput{{Index: 0, Label: "Output 1", PixelStart: 0, PixelLen: 145}},
	}
	if err := RunIdentify(context.Background(), testHTTPClient(), srv.URL, info, 0, 20*time.Millisecond, 10*time.Millisecond,
		IdentifyOptions{Colour: 0x00FFFF, PixelStart: 1, PixelEnd: 40}); err != nil {
		t.Fatalf("RunIdentify: %v", err)
	}
	cr := v.postsToSeg(1)[0]
	if s, _ := cr["start"].(float64); int(s) != 0 {
		t.Errorf("temp segment start = %v, want 0", s)
	}
	if s, _ := cr["stop"].(float64); int(s) != 39 {
		t.Errorf("temp segment stop = %v, want 39", s)
	}
	if !v.allSegsOffAndSolid() {
		t.Error("the user's Rainbow must end neutral (stopped, not resumed)")
	}
	s := v.segState(0)
	if len(s.Col) != 5 {
		t.Errorf("neutral col width = %d, want 5 (the box's lc)", len(s.Col))
	}
	v.mu.Lock()
	_, temp := v.segs[1]
	v.mu.Unlock()
	if temp {
		t.Error("the temp segment must be deleted at the end")
	}
}

// An output the device does not declare is a hard error, with no writes.
func TestRunIdentify_UnknownOutput(t *testing.T) {
	v := newVendorFake(t, 3)
	srv := v.server(t)
	info := &WLEDOutputsInfo{PixelCount: 10, Outputs: []WLEDOutput{{Index: 0, PixelStart: 0, PixelLen: 10}}}

	err := RunIdentify(context.Background(), testHTTPClient(), srv.URL, info, 5, 20*time.Millisecond, 10*time.Millisecond,
		IdentifyOptions{Colour: 0xFF0000})
	if err == nil {
		t.Fatal("expected an error for an undeclared output index")
	}
	v.mu.Lock()
	n := len(v.posted)
	v.mu.Unlock()
	if n != 0 {
		t.Errorf("an invalid target must not write anything, got %d writes", n)
	}
}

// An unreachable controller reports a hard error (no segment to light).
func TestRunIdentify_Unreachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	if err := RunIdentify(context.Background(), testHTTPClient(), srv.URL, &WLEDOutputsInfo{PixelCount: 10}, -1, 10*time.Millisecond, 10*time.Millisecond,
		IdentifyOptions{Colour: 0xFF0000}); err == nil {
		t.Fatal("expected an error for an unreachable controller")
	}
}

// HOLD mode: the run persists (ctx alive) until StopIdentify cancels it; the
// cancellation triggers the stop sequence on a fresh context, and the run
// reports nil (its cleanup completed).
func TestRunIdentify_HoldUntilStop(t *testing.T) {
	fastIdentify(t)
	v, srv := newIdentifyBox(t, 3)
	info := &WLEDOutputsInfo{PixelCount: 10, Outputs: []WLEDOutput{}}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	cleanup, _ := SupersedeIdentify(srv.URL, cancel, done)
	defer cleanup()

	errCh := make(chan error, 1)
	go func() {
		defer close(done)
		errCh <- RunIdentify(ctx, testHTTPClient(), srv.URL, info, -1, 0, 10*time.Millisecond, IdentifyOptions{Colour: 0xFFFF00})
	}()

	// The temp segment must appear and stay lit (the run holds).
	if !awaitCond(t, 2*time.Second, func() bool {
		v.mu.Lock()
		defer v.mu.Unlock()
		s, ok := v.segs[1]
		return ok && s.On
	}) {
		t.Fatal("the held run never lit its temp segment")
	}

	if !StopIdentify(srv.URL) {
		t.Fatal("StopIdentify reported no in-flight run")
	}
	if !awaitCond(t, 5*time.Second, func() bool {
		v.mu.Lock()
		defer v.mu.Unlock()
		_, ok := v.segs[1]
		return !ok
	}) {
		t.Fatal("the temp segment was not removed after the stop")
	}
	err := <-errCh
	if err == nil {
		t.Fatal("an interrupted run should report the context error, not nil")
	}
	if err != context.Canceled {
		t.Errorf("the interruption should surface as context.Canceled, got %v", err)
	}
	if !v.allSegsOffAndSolid() {
		t.Error("the box must rest neutral after the stop")
	}
}

// StopIdentify with nothing in flight reports false (idempotent stop).
func TestStopIdentify_NothingInFlight(t *testing.T) {
	if StopIdentify("http://no-such-run.example") {
		t.Error("StopIdentify must report false when no run is in flight")
	}
}

// A superseded run's context is cancelled by the new run's registration —
// the mechanism that keeps repeated presses from racing.
func TestRunIdentify_SupersedeCancelsOldRun(t *testing.T) {
	fastIdentify(t)
	v, srv := newIdentifyBox(t, 3)
	info := &WLEDOutputsInfo{PixelCount: 10, Outputs: []WLEDOutput{}}

	ctxOld, cancelOld := context.WithCancel(context.Background())
	doneOld := make(chan struct{})
	cleanupOld, _ := SupersedeIdentify(srv.URL, cancelOld, doneOld)
	defer cleanupOld()
	errCh := make(chan error, 1)
	go func() {
		defer close(doneOld)
		errCh <- RunIdentify(ctxOld, testHTTPClient(), srv.URL, info, -1, 0, 10*time.Millisecond, IdentifyOptions{})
	}()

	if !awaitCond(t, 2*time.Second, func() bool {
		v.mu.Lock()
		defer v.mu.Unlock()
		s, ok := v.segs[1]
		return ok && s.On
	}) {
		t.Fatal("the first run never lit its temp segment")
	}

	// A second press: the new registration supersedes (cancels) the first.
	_, cancelNew := context.WithCancel(context.Background())
	doneNew := make(chan struct{})
	cleanupNew, _ := SupersedeIdentify(srv.URL, cancelNew, doneNew)
	defer cleanupNew()
	if !awaitCond(t, 2*time.Second, func() bool { return ctxOld.Err() != nil }) {
		t.Fatal("the superseded run's context was not cancelled")
	}
	cancelNew()
	<-errCh // let the first run finish its cleanup
}

// A replacement run must not create its temp segment while the superseded
// run's stop sequence is still in flight: the superseded run's neutral
// takeover disables every LIVE segment it reads — a segment created in the
// meantime would be killed by it (the range-resize glitch: the new band
// flashes, the whole strip goes dark, the run keeps "playing" on a dead
// segment). The invariant pinned here: the superseded run's neutral never
// addresses a segment that did not exist when that run started.
func TestRunIdentify_SupersedeWaitsForOldCleanup(t *testing.T) {
	fastIdentify(t)
	v, srv := newIdentifyBox(t, 3) // one seeded (off) segment → the temps take id 1
	info := &WLEDOutputsInfo{PixelCount: 10, Outputs: []WLEDOutput{}}

	ctxOld, cancelOld := context.WithCancel(context.Background())
	defer cancelOld()
	doneOld := make(chan struct{})
	cleanupOld, _ := SupersedeIdentify(srv.URL, cancelOld, doneOld)
	defer cleanupOld()
	go func() {
		defer close(doneOld)
		_ = RunIdentify(ctxOld, testHTTPClient(), srv.URL, info, -1, 0, 100*time.Millisecond, IdentifyOptions{Colour: 0xFF0000})
	}()
	if !awaitCond(t, 2*time.Second, func() bool {
		v.mu.Lock()
		defer v.mu.Unlock()
		s, ok := v.segs[1]
		return ok && s.On
	}) {
		t.Fatal("the first run never lit its temp segment")
	}

	// A range change mid-run: the replacement re-fires while the first is
	// still playing. (The 100 ms fade keeps the superseded cleanup in flight
	// long enough to have raced the replacement under the old code.)
	ctxNew, cancelNew := context.WithCancel(context.Background())
	defer cancelNew()
	doneNew := make(chan struct{})
	cleanupNew, superseded := SupersedeIdentify(srv.URL, cancelNew, doneNew)
	defer cleanupNew()
	go func() {
		defer close(doneNew)
		if err := WaitSuperseded(ctxNew, superseded); err != nil {
			return
		}
		_ = RunIdentify(ctxNew, testHTTPClient(), srv.URL, info, -1, 0, 10*time.Millisecond, IdentifyOptions{Colour: 0x00FF00})
	}()

	// The replacement lights its temp segment in its own hue (a green band —
	// the first run was red).
	if !awaitCond(t, 5*time.Second, func() bool {
		v.mu.Lock()
		defer v.mu.Unlock()
		for _, s := range v.segs {
			if s.On && len(s.Col) > 1 && s.Col[1] == 255 {
				return true
			}
		}
		return false
	}) {
		t.Fatal("the replacement never lit its temp segment")
	}

	// The full lifecycle still holds: stopping the replacement rests the box.
	cancelNew()
	if !awaitCond(t, 5*time.Second, func() bool {
		v.mu.Lock()
		defer v.mu.Unlock()
		for _, s := range v.segs {
			if s.On {
				return false
			}
		}
		return true
	}) {
		t.Error("the box must rest neutral after stopping the replacement")
	}

	// The neutral takeovers (the only seg-ARRAY posts) must never address a
	// segment created after the run that issued them started — under the old
	// code the superseded run's neutral killed the replacement's temp
	// segment here (the range-resize glitch). Checked last, once every
	// cleanup has settled, so the invariant is deterministic.
	v.mu.Lock()
	neutrals := 0
	for _, obj := range v.posted {
		segs, isArr := obj["seg"].([]any)
		if !isArr {
			continue
		}
		neutrals++
		for _, raw := range segs {
			so, _ := raw.(map[string]any)
			id, _ := asInt(so["id"])
			if id > 1 {
				t.Errorf("a neutral takeover addressed segment %d — created after that run started", id)
			}
		}
	}
	v.mu.Unlock()
	if neutrals == 0 {
		t.Error("no neutral takeover found among the recorded writes")
	}
}

// A mid-run context cancel (the old timed-15s behaviour, from the client's
// side) still runs the stop sequence on a fresh context: the box ends
// neutral with the temp segment removed, and the context error is reported.
func TestRunIdentify_CancelMidRun_CleanupStillRuns(t *testing.T) {
	fastIdentify(t)
	v, srv := newIdentifyBox(t, 3)
	info := &WLEDOutputsInfo{PixelCount: 10, Outputs: []WLEDOutput{}}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	err := RunIdentify(ctx, testHTTPClient(), srv.URL, info, -1, 500*time.Millisecond, 10*time.Millisecond,
		IdentifyOptions{Colour: 0xFF00FF})
	if err == nil {
		t.Fatal("expected the context error on a timed-out run")
	}
	if !v.allSegsOffAndSolid() {
		t.Error("the stop sequence must still neutralise the box after a cancel")
	}
	v.mu.Lock()
	_, temp := v.segs[1]
	v.mu.Unlock()
	if temp {
		t.Error("the stop sequence must still delete the temp segment after a cancel")
	}
}

// identifyRange: the span math (0-based, inclusive).
func TestIdentifyRange(t *testing.T) {
	// float64s: a live state comes from JSON, where every number is a float64.
	liveSegs := func() []map[string]any {
		return []map[string]any{
			{"id": float64(0), "start": float64(0), "len": float64(10)},
			{"id": float64(1), "start": float64(10), "stop": float64(25)},
		}
	}
	twoOutputs := func() *WLEDOutputsInfo {
		return &WLEDOutputsInfo{
			PixelCount: 30,
			Outputs: []WLEDOutput{
				{Index: 0, PixelStart: 0, PixelLen: 40},
				{Index: 1, PixelStart: 40, PixelLen: 10},
			},
		}
	}
	run := func(info *WLEDOutputsInfo, idx int, opts IdentifyOptions) (int, int, error) {
		return identifyRange(info, liveSegs(), idx, opts)
	}
	approx := func(got, want int) bool { return got == want }

	cases := []struct {
		name     string
		info     *WLEDOutputsInfo
		output   int
		opts     IdentifyOptions
		wantS    int
		wantStop int
		wantErr  bool
	}{
		{"whole device from pixel count", twoOutputs(), -1, IdentifyOptions{}, 0, 29, false},
		{"whole output", twoOutputs(), 1, IdentifyOptions{}, 40, 49, false},
		{"sub-range shifts into the output's space", twoOutputs(), 1, IdentifyOptions{PixelStart: 4, PixelEnd: 8}, 43, 47, false},
		{"sub-range clamps to the output's span", twoOutputs(), 0, IdentifyOptions{PixelStart: 1, PixelEnd: 999}, 0, 39, false},
		{"inverted sub-range collapses to one pixel", twoOutputs(), 1, IdentifyOptions{PixelStart: 8, PixelEnd: 4}, 47, 47, false},
		{"undeclared output is an error", twoOutputs(), 7, IdentifyOptions{}, 0, 0, true},
		{"zero-length output is an error", &WLEDOutputsInfo{PixelCount: 10, Outputs: []WLEDOutput{{Index: 0, PixelStart: 0, PixelLen: 0}}}, 0, IdentifyOptions{}, 0, 0, true},
	}
	for _, tc := range cases {
		s, st, err := run(tc.info, tc.output, tc.opts)
		if tc.wantErr {
			if err == nil {
				t.Errorf("%s: expected an error, got span [%d,%d]", tc.name, s, st)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if !approx(s, tc.wantS) || !approx(st, tc.wantStop) {
			t.Errorf("%s: span = [%d,%d], want [%d,%d]", tc.name, s, st, tc.wantS, tc.wantStop)
		}
	}
}

// The whole-buffer span falls back to the live segments' spans when the
// declared pixel count is unknown.
func TestIdentifyRange_WholeBufferFromLiveSegs(t *testing.T) {
	s, st, err := identifyRange(&WLEDOutputsInfo{}, []map[string]any{
		{"id": float64(0), "start": float64(0), "len": float64(10)},
		{"id": float64(1), "start": float64(10), "stop": float64(25)},
	}, -1, IdentifyOptions{})
	if err != nil {
		t.Fatalf("identifyRange: %v", err)
	}
	if s != 0 || st != 25 {
		t.Errorf("span = [%d,%d], want [0,25]", s, st)
	}
}

// hueRGB splits a 0xRRGGBB int into the WLED channel array.
func TestHueRGB(t *testing.T) {
	rgb := hueRGB(0x123456)
	if len(rgb) != 3 || rgb[0] != 0x12 || rgb[1] != 0x34 || rgb[2] != 0x56 {
		t.Errorf("hueRGB(0x123456) = %v, want [18 52 86]", rgb)
	}
}

// A 502-class failure of the STATE READ (the identify's only GET) surfaces a
// clean error, never a panic or a half-started run.
func TestRunIdentify_StateReadFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)
	if err := RunIdentify(context.Background(), testHTTPClient(), srv.URL, &WLEDOutputsInfo{PixelCount: 10}, -1, 10*time.Millisecond, 10*time.Millisecond,
		IdentifyOptions{Colour: 0xFF0000}); err == nil {
		t.Fatal("expected an error when the state read fails")
	}
}
