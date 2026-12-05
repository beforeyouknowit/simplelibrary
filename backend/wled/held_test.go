// Segment-scoped held-highlight engine tests: the held light is
// a temp segment over the mapping ranges (never a master colour/brightness
// pulse), release settles the box to the 78 neutral state, and a partial
// release shrinks the union to the remaining containers' ranges.
package wled

import (
	"testing"
	"time"

	simplelib "simplelibrary/config"
	"simplelibrary/models"
)

// heldFakeManager wires one vendor-semantics fake box into a manager with a
// single-controller mapping set. The client is unconnected, so every write
// goes over the fake's HTTP /json/state. The box boots with the user's own
// effect armed on segment 0 (it must stay untouched until the release).
func heldFakeManager(t *testing.T, mappings map[string][]models.LEDMapping, pixels int) (*Manager, *vendorFake) {
	t.Helper()
	v := newVendorFake(t, 3)
	v.total = pixels
	v.seedSeg(0, true, 5)
	srv := v.server(t)
	t.Cleanup(func() { srv.Close() })

	m := NewManager(&simplelib.Config{WLED: simplelib.WLEDConfig{GlobalBrightness: 255}},
		&perContainerMappingStore{byContainer: mappings})
	c := NewWLEDClient(srv.URL, "Fake Box")
	m.mu.Lock()
	m.clients["controller-1"] = c
	c.onStatusChange = m.notifyStatus
	m.mu.Unlock()
	return m, v
}

// waitFor polls cond until it holds or the test's patience runs out.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// postedSpans returns every posted segment object that carries a span
// (start/stop keys) — the live fake state does not retain geometry, so the
// posted history is the record of what each temp segment spanned.
func postedSpans(v *vendorFake) []map[string]any {
	v.mu.Lock()
	defer v.mu.Unlock()
	var out []map[string]any
	for _, obj := range v.posted {
		var segsRaw []any
		switch sr := obj["seg"].(type) {
		case map[string]any:
			segsRaw = []any{sr}
		case []any:
			segsRaw = sr
		}
		for _, raw := range segsRaw {
			so, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if _, hasStart := so["start"]; hasStart {
				out = append(out, so)
			}
		}
	}
	return out
}

// hasPostedSpan reports whether any posted segment object spans exactly
// [start, stop].
func hasPostedSpan(v *vendorFake, start, stop int) bool {
	for _, so := range postedSpans(v) {
		if s, _ := asInt(so["start"]); s == start {
			if e, _ := asInt(so["stop"]); e == stop {
				return true
			}
		}
	}
	return false
}

// TestCoalesceSpans pins the union semantics: overlapping and adjacent spans
// on the same output route merge into one (WLED's single start/stop
// expresses each), a disjoint span stays separate, spans on different routes
// never merge (a merged span must stay inside one declared output), and
// degenerate spans are dropped.
func TestCoalesceSpans(t *testing.T) {
	got := coalesceSpans([]heldSpan{
		{start: 10, stop: 19, out: -1},
		{start: 5, stop: 14, out: -1}, // overlaps the first
		{start: 20, stop: 29, out: -1},
		{start: 30, stop: 39, out: 0}, // adjacent, but a different route
		{start: 3, stop: 2, out: -1},  // degenerate
	})
	want := []heldSpan{{start: 5, stop: 29, out: -1}, {start: 30, stop: 39, out: 0}}
	if len(got) != len(want) {
		t.Fatalf("coalesced = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("coalesced[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
	if got := coalesceSpans(nil); got != nil {
		t.Errorf("coalesceSpans(nil) = %+v, want nil", got)
	}
}

// TestHeldEngine_RangeScopedFireAndRelease: the held light creates a temp
// segment spanning exactly the mapping's range (never the master
// colour/brightness — the whole-strip artifact of the old code), pulses it,
// and the release settles the box to the 78 neutral rest (master on, every
// segment disabled) with the temp segment removed.
func TestHeldEngine_RangeScopedFireAndRelease(t *testing.T) {
	m, v := heldFakeManager(t, map[string][]models.LEDMapping{
		"container-1": {{MappingUUID: "map-1", BelongsToContainer: "container-1", ControllerUUID: "controller-1", PixelStart: 5, PixelEnd: 9}},
	}, 20)

	old := HeldBackstop
	HeldBackstop = time.Minute // keep the backstop goroutines out of this test
	defer func() { HeldBackstop = old }()

	lit := m.StartHeldHighlights([]string{"container-1"}, "#00FF66", HeldContextReturn)
	if len(lit) != 1 || lit[0] != "container-1" {
		t.Fatalf("lit = %v, want [container-1]", lit)
	}

	// The temp segment (next free id = 1) is created spanning the range
	// (1-based pixels 5..9 → 0-based start 4, exclusive stop 9).
	waitFor(t, "the held temp segment", func() bool {
		return hasPostedSpan(v, 4, 9)
	})
	if got := len(v.postsToSeg(1)); got < 2 {
		t.Errorf("frames on the temp segment = %d, want ≥2 (create + pulse)", got)
	}
	// The user's own armed segment is untouched while the held light is on.
	if s := v.segState(0); !s.On || s.Fx != 5 {
		t.Errorf("user segment touched by the held light: %+v, want still armed (on, fx 5)", s)
	}
	// The pulse never writes the master brightness (the whole-strip artifact).
	v.mu.Lock()
	bri := v.bri
	v.mu.Unlock()
	if bri != 255 {
		t.Errorf("master brightness written by the held pulse: %d, want 255 (untouched)", bri)
	}

	released := m.ReleaseHeldHighlights(nil)
	if len(released) != 1 || released[0] != "container-1" {
		t.Fatalf("released = %v, want [container-1]", released)
	}
	waitFor(t, "the neutral settle", func() bool {
		v.mu.Lock()
		defer v.mu.Unlock()
		return v.segs[1] == nil && allSegsOffAndSolidLocked(v)
	})
	if s := v.segState(0); s.On || s.Fx != 0 {
		t.Errorf("user segment not neutral after release: %+v", s)
	}
	v.mu.Lock()
	on := v.on
	v.mu.Unlock()
	if !on {
		t.Errorf("master off after release — the 78 rest is master ON, everything dark")
	}
}

// allSegsOffAndSolidLocked is vendorFake.allSegsOffAndSolid without the lock
// (the callers hold v.mu).
func allSegsOffAndSolidLocked(v *vendorFake) bool {
	for _, s := range v.segs {
		if s.On || s.Fx != 0 {
			return false
		}
	}
	return true
}

// TestHeldEngine_SharedClient_UnionAndShrink: two held containers on one
// controller with adjacent ranges produce ONE coalesced temp segment over
// the union; a partial release rewrites the temps to the REMAINING
// container's range (the box keeps pulsing it — it does not go dark for a
// chip the UI still holds); the last release settles to neutral.
func TestHeldEngine_SharedClient_UnionAndShrink(t *testing.T) {
	m, v := heldFakeManager(t, map[string][]models.LEDMapping{
		"container-1": {{MappingUUID: "map-1", BelongsToContainer: "container-1", ControllerUUID: "controller-1", PixelStart: 5, PixelEnd: 9}},
		"container-2": {{MappingUUID: "map-2", BelongsToContainer: "container-2", ControllerUUID: "controller-1", PixelStart: 10, PixelEnd: 14}},
	}, 20)

	old := HeldBackstop
	HeldBackstop = time.Minute
	defer func() { HeldBackstop = old }()

	lit := m.StartHeldHighlights([]string{"container-1", "container-2"}, "#00FF66", HeldContextSuggestion)
	if len(lit) != 2 {
		t.Fatalf("lit = %v, want both containers", lit)
	}

	// The adjacent ranges coalesce into one span [4,14) — one temp segment.
	waitFor(t, "the coalesced temp segment", func() bool {
		return hasPostedSpan(v, 4, 14)
	})
	if hasPostedSpan(v, 4, 9) {
		t.Errorf("an un-coalesced span was created (4,9) — the union must be one segment")
	}

	// A partial release shrinks the union to container-2's range.
	released := m.ReleaseHeldHighlights([]string{"container-1"})
	if len(released) != 1 || released[0] != "container-1" {
		t.Fatalf("released = %v, want [container-1]", released)
	}
	waitFor(t, "the shrunk temp segment", func() bool {
		return hasPostedSpan(v, 9, 14)
	})
	// The remaining chip's registry entry survives the partial release.
	if hs := m.ActiveHighlights(); len(hs) != 1 || hs[0].ContainerUUID != "container-2" {
		t.Errorf("registry after partial release = %+v, want only container-2", hs)
	}

	// The last release settles the box to the 78 rest.
	m.ReleaseHeldHighlights(nil)
	waitFor(t, "the neutral settle", func() bool {
		v.mu.Lock()
		defer v.mu.Unlock()
		return allSegsOffAndSolidLocked(v) && len(v.segIDs) == 1
	})
}

// TestHeldEngine_BackstopSettlesTheBox: if the client never releases (tab
// closed mid-flow), the registry TTL expires and the box settles to the 78
// neutral rest — the strip is physically switched off.
func TestHeldEngine_BackstopSettlesTheBox(t *testing.T) {
	m, v := heldFakeManager(t, map[string][]models.LEDMapping{
		"container-1": {{MappingUUID: "map-1", BelongsToContainer: "container-1", ControllerUUID: "controller-1", PixelStart: 5, PixelEnd: 9}},
	}, 20)

	old := HeldBackstop
	HeldBackstop = 80 * time.Millisecond
	defer func() { HeldBackstop = old }()

	m.StartHeldHighlights([]string{"container-1"}, "#00FF66", HeldContextReturn)

	waitFor(t, "the backstop settle", func() bool {
		v.mu.Lock()
		defer v.mu.Unlock()
		return allSegsOffAndSolidLocked(v) && len(v.segIDs) == 1
	})
	if hs := m.ActiveHighlights(); len(hs) != 0 {
		t.Errorf("registry after the backstop = %+v, want empty", hs)
	}
}
