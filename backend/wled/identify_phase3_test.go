// Package wled — identify_phase3_test.go: the configured-effect run loop.
// The default identify effect is "Running" (a moving band in the identify
// hue that animates on its own): the run loop must liveness-ping the MASTER
// switch (a no-op the build ignores) and never pulse the segment; a build
// without the configured effect keeps the old Solid brightness pulse.
package wled

import (
	"context"
	"testing"
	"time"
)

// masterPosts returns the posted payloads that addressed the MASTER switch
// (an "on" key, no "seg") — the liveness pings of a self-animating run.
func masterPosts(v *vendorFake) []map[string]any {
	v.mu.Lock()
	defer v.mu.Unlock()
	var out []map[string]any
	for _, obj := range v.posted {
		if _, hasSeg := obj["seg"]; !hasSeg {
			out = append(out, obj)
		}
	}
	return out
}

// A configured self-animating effect: the temp segment is created with the
// resolved fx + the sx/ix parameters, and the wait loop pings the master
// (never the segment brightness).
func TestRunIdentify_SelfAnimatingEffect(t *testing.T) {
	fastIdentify(t)
	v := newVendorFake(t, 5)
	v.seedSeg(0, true, 9) // the user's own armed effect
	srv := v.server(t)

	info := &WLEDOutputsInfo{
		PixelCount: 145,
		Outputs:    []WLEDOutput{{Index: 0, Label: "Output 1", PixelStart: 0, PixelLen: 145}},
	}
	err := RunIdentify(context.Background(), testHTTPClient(), srv.URL, info, 0, 20*time.Millisecond, 10*time.Millisecond,
		IdentifyOptions{Colour: 0xFF00FF, EffectName: "Running", Speed: 128, Width: 128})
	if err != nil {
		t.Fatalf("RunIdentify: %v", err)
	}

	creates := v.postsToSeg(1)
	if len(creates) == 0 {
		t.Fatalf("no frame addressed the temp segment: %v", v.posted)
	}
	cr := creates[0]
	// "Running" resolves on the vendor table at 15 (stock would be 2).
	if fx, _ := cr["fx"].(float64); int(fx) != 15 {
		t.Errorf("create fx = %v, want 15 (the vendor table's Running)", fx)
	}
	if sx, _ := cr["sx"].(float64); int(sx) != 128 {
		t.Errorf("create sx = %v, want 128", sx)
	}
	if ix, _ := cr["ix"].(float64); int(ix) != 128 {
		t.Errorf("create ix = %v, want 128", ix)
	}
	// The run itself must never PULSE the segment brightness (the effect
	// animates on its own): the loop only liveness-pings the master switch.
	// Split the recorded posts at the last master-ONLY post — the loop's
	// final liveness ping (the neutral write also sets the master switch but
	// carries a seg key, so it cannot move the split): exactly ONE segment
	// frame for the temp segment may precede it (the full-brightness create).
	// The stop sequence's graceful fade frames arrive after it and
	// legitimately dim.
	v.mu.Lock()
	lastPing := -1
	for i, obj := range v.posted {
		if _, hasSeg := obj["seg"]; !hasSeg {
			lastPing = i
		}
	}
	midRun, dimmed := 0, false
	for i, obj := range v.posted {
		var segs []any
		switch sr := obj["seg"].(type) {
		case map[string]any:
			segs = []any{sr}
		case []any:
			segs = sr
		}
		for _, raw := range segs {
			so, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			id, _ := asInt(so["id"])
			if id != 1 {
				continue
			}
			if i <= lastPing {
				midRun++
			}
			if i > lastPing {
				if bri, ok := asInt(so["bri"]); ok && bri < 255 {
					dimmed = true
				}
			}
		}
	}
	v.mu.Unlock()
	if midRun != 1 {
		t.Errorf("segment frames for the temp segment during the run = %d, want exactly 1 (the full-brightness create)", midRun)
	}
	if !dimmed {
		t.Error("no dimmed temp-segment frame in the stop sequence — the graceful fade is missing")
	}
	// But the liveness pings DID flow (a dead write must end the run).
	if len(masterPosts(v)) == 0 {
		t.Error("no master liveness pings posted for a self-animating run")
	}
	// And the run still ended neutrally + the temp segment deleted.
	if !v.allSegsOffAndSolid() {
		t.Error("the user's effect must end neutral")
	}
	v.mu.Lock()
	_, temp := v.segs[1]
	v.mu.Unlock()
	if temp {
		t.Error("the temp segment must be deleted at the end")
	}
}

// A configured effect the build doesn't have falls back to Solid — and with
// it the previous brightness-pulse look returns (segment bri frames).
func TestRunIdentify_UnknownEffectFallsBackToSolidPulse(t *testing.T) {
	fastIdentify(t)
	v := newVendorFake(t, 3)
	v.seedSeg(0, true, 9)
	srv := v.server(t)

	info := &WLEDOutputsInfo{PixelCount: 20, Outputs: []WLEDOutput{}}
	err := RunIdentify(context.Background(), testHTTPClient(), srv.URL, info, -1, 20*time.Millisecond, 10*time.Millisecond,
		IdentifyOptions{Colour: 0x00FF00, EffectName: "NoSuchEffect"})
	if err != nil {
		t.Fatalf("RunIdentify: %v", err)
	}
	creates := v.postsToSeg(1) // temp id 1 (next free after the seeded 0)
	if len(creates) == 0 {
		t.Fatalf("no frames addressed the temp segment: %v", v.posted)
	}
	if fx, _ := creates[0]["fx"].(float64); int(fx) != identifyEffect {
		t.Errorf("create fx = %v, want %d (the Solid fallback)", fx, identifyEffect)
	}
	pulsed := false
	for _, fr := range creates {
		if bri, _ := fr["bri"].(float64); int(bri) < 255 {
			pulsed = true // a dimmed band frame = the fallback pulse look
		}
	}
	if !pulsed {
		t.Errorf("no dimmed brightness frame — the Solid fallback must keep the pulse look: %v", creates)
	}
}

// An explicit Solid keeps the pulse look even when the build has other
// effects available.
func TestRunIdentify_ExplicitSolidStillPulses(t *testing.T) {
	fastIdentify(t)
	v := newVendorFake(t, 3)
	v.seedSeg(0, false, 0)
	srv := v.server(t)

	info := &WLEDOutputsInfo{PixelCount: 20, Outputs: []WLEDOutput{}}
	err := RunIdentify(context.Background(), testHTTPClient(), srv.URL, info, -1, 20*time.Millisecond, 10*time.Millisecond,
		IdentifyOptions{Colour: 0x00FF00, EffectName: "Solid"})
	if err != nil {
		t.Fatalf("RunIdentify: %v", err)
	}
	if fx, _ := v.postsToSeg(1)[0]["fx"].(float64); int(fx) != identifyEffect {
		t.Errorf("create fx = %v, want %d (explicit Solid)", fx, identifyEffect)
	}
	if len(v.postsToSeg(1)) < 2 {
		t.Error("the Solid run must still drive its brightness pulse")
	}
}
