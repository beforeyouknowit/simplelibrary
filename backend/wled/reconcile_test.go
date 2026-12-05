// Check-in reconciliation tests: the full-list segment-write
// convention (clobber-proof on every build) and the ReconcileOnCheckin
// behaviour (settle a non-resting box to neutral; delete SL-tagged leftovers
// only — untagged segments are the user's and are never touched).
package wled

import (
	"testing"
	"time"
)

func TestSendFullSegStates_CarriesEveryLiveSegment(t *testing.T) {
	v := newVendorFake(t, 3)
	v.seedSeg(0, true, 0)
	v.seedSeg(2, false, 0)
	srv := v.server(t)

	c := NewWLEDClient(srv.URL, "full-list")
	err := c.sendFullSegStates(func(existing []map[string]any) []map[string]any {
		out := append([]map[string]any(nil), existing...)
		out = append(out, map[string]any{"id": 9, "start": 0, "stop": 4, "len": 4, "on": false})
		return out
	})
	if err != nil {
		t.Fatalf("sendFullSegStates: %v", err)
	}
	// The single posted write is the COMPLETE list (user segments verbatim +
	// the new one) — nothing left out.
	v.mu.Lock()
	last := v.posted[len(v.posted)-1]
	segs, _ := last["seg"].([]any)
	v.mu.Unlock()
	if len(segs) != 3 {
		t.Fatalf("posted seg list = %d entries, want 3 (full list)", len(segs))
	}
	if v.segState(0).On != true {
		t.Errorf("user segment 0 state changed by the full-list write")
	}
	if _, ok := v.segs[9]; !ok {
		t.Errorf("new segment 9 was not created")
	}
}

// The clobber regression guard: under STRICT replace semantics (a seg array
// replaces the whole list — official WLED), the full-list convention must
// still leave every user segment in place. A partial write under these
// semantics is exactly what dropped the user's segments from the WLED UI.
func TestSendFullSegStates_StrictReplaceKeepsUserSegments(t *testing.T) {
	v := newVendorFake(t, 3)
	v.strictReplace = true
	v.seedSeg(0, true, 5)  // the user's own armed segment
	v.seedSeg(1, false, 0) // a second user segment, resting
	srv := v.server(t)

	c := NewWLEDClient(srv.URL, "strict")
	err := c.sendFullSegStates(func(existing []map[string]any) []map[string]any {
		out := make([]map[string]any, 0, len(existing)+1)
		for _, e := range existing {
			e["bri"] = 100
			out = append(out, e)
		}
		out = append(out, map[string]any{"id": 7, "start": 0, "stop": 2, "len": 2, "on": false})
		return out
	})
	if err != nil {
		t.Fatalf("sendFullSegStates: %v", err)
	}
	if s := v.segState(0); s.On != true || s.Fx != 5 {
		t.Errorf("user segment 0 was clobbered by the full-list write: %+v", s)
	}
	if s := v.segState(1); s.Bri != 100 {
		t.Errorf("user segment 1 bri = %d, want 100 (carried + patched)", s.Bri)
	}
	if _, ok := v.segs[7]; !ok {
		t.Errorf("new segment 7 was not created")
	}
}

func TestRemoveTempSegments_DeletesOnlyTheNamed(t *testing.T) {
	v := newVendorFake(t, 3)
	v.strictReplace = true // the harsh semantics: a partial delete would drop the user's
	v.seedSeg(0, true, 9)  // user's own segment (armed, must survive)
	v.seedSeg(5, true, 0)  // a leftover SL temp
	srv := v.server(t)

	c := NewWLEDClient(srv.URL, "remover")
	if err := c.RemoveTempSegments([]int{5}); err != nil {
		t.Fatalf("RemoveTempSegments: %v", err)
	}
	if _, ok := v.segs[5]; ok {
		t.Errorf("temp segment 5 survived the removal")
	}
	s := v.segState(0)
	if s.On != true || s.Fx != 9 {
		t.Errorf("user segment 0 was dropped/altered by the deletion write: %+v", s)
	}
}

// An out-of-date id (the box already forgot the segment) must be a no-op,
// not an error and not a drop of the others.
func TestRemoveTempSegments_StaleIdIsHarmless(t *testing.T) {
	v := newVendorFake(t, 3)
	v.strictReplace = true
	v.seedSeg(0, false, 0)
	srv := v.server(t)

	c := NewWLEDClient(srv.URL, "stale")
	if err := c.RemoveTempSegments([]int{42}); err != nil {
		t.Fatalf("RemoveTempSegments(stale): %v", err)
	}
	if s := v.segState(0); s.On != false {
		t.Errorf("user segment 0 altered by the stale-id removal: %+v", s)
	}
}

func TestReconcileOnCheckin_SettlesNonRestingBox(t *testing.T) {
	v := newVendorFake(t, 4)
	v.seedSeg(0, true, 9)  // the user's rainbow — stopped, not deleted
	v.seedSeg(1, true, 15) // a leftover identify "Running" effect
	srv := v.server(t)

	c := NewWLEDClient(srv.URL, "dangling")
	c.ReconcileOnCheckin()

	if !v.allSegsOffAndSolid() {
		t.Errorf("segments not settled to neutral after check-in: seg0=%+v seg1=%+v",
			v.segState(0), v.segState(1))
	}
	// Both segments still EXIST (the takeover disables; it never deletes the
	// user's own tiles).
	if len(v.segIDs) != 2 {
		t.Errorf("segment list = %v, want both segments to survive the takeover", v.segIDs)
	}
}

func TestReconcileOnCheckin_RestingBoxGetsNoWrites(t *testing.T) {
	v := newVendorFake(t, 3)
	v.seedSeg(0, false, 0)
	v.seedSeg(1, false, 0)
	srv := v.server(t)

	c := NewWLEDClient(srv.URL, "resting")
	c.ReconcileOnCheckin()

	v.mu.Lock()
	n := len(v.posted)
	v.mu.Unlock()
	if n != 0 {
		t.Errorf("an already-resting box received %d write(s); want 0", n)
	}
}

// The tag-deletion step (official-build name reporting): tagged leftovers
// are deleted; the user's untagged segment survives, verbatim.
func TestReconcileOnCheckin_DeletesTaggedKeepsUser(t *testing.T) {
	v := newVendorFake(t, 3) // names reported (the official-build model)
	v.seedSeg(0, false, 0)   // the user's segment
	v.seedSeg(5, false, 0)   // a leftover SL temp
	v.mu.Lock()
	v.segs[5].Name = slHeldSegmentName
	v.mu.Unlock()
	srv := v.server(t)

	c := NewWLEDClient(srv.URL, "tagged")
	c.ReconcileOnCheckin()

	if _, ok := v.segs[5]; ok {
		t.Errorf("tagged leftover 5 was not deleted")
	}
	s := v.segState(0)
	if s.On != false || s.Fx != 0 {
		t.Errorf("user segment 0 was altered: %+v", s)
	}
}

// Conservative floor: a name-dropping build (the bench-verified vendor fork)
// reports no names, so NOTHING matches the tag — no deletion, and an odd
// untagged leftover (like the bench's 9px seg 1) is the user's by default.
func TestReconcileOnCheckin_NameDroppingBuildDeletesNothing(t *testing.T) {
	v := newVendorFake(t, 3)
	v.nameDropping = true
	v.seedSeg(0, false, 0) // the user's
	v.seedSeg(1, false, 0) // an untagged legacy leftover (no name to read)
	srv := v.server(t)

	c := NewWLEDClient(srv.URL, "vendor")
	c.ReconcileOnCheckin()

	v.mu.Lock()
	writes := len(v.posted)
	ids := append([]int(nil), v.segIDs...)
	v.mu.Unlock()
	if writes != 0 {
		t.Errorf("a resting, name-dropping box received %d write(s); want 0", writes)
	}
	if len(ids) != 2 {
		t.Errorf("segments %v were deleted on a name-dropping build; untagged segments are never touched", ids)
	}
}

// The onCheckin callback fires on the connected transition only.
func TestOnCheckin_FiresOnConnectTransitionOnly(t *testing.T) {
	c := NewWLEDClient("http://127.0.0.1:1", "transition")
	fires := 0
	c.onCheckin = func() { fires++ }

	c.setConnected(true)
	if fires != 1 {
		t.Fatalf("fires after connect = %d, want 1", fires)
	}
	c.setConnected(true) // not a transition
	c.setConnected(false)
	if fires != 1 {
		t.Fatalf("fires after no-op/disconnect = %d, want 1", fires)
	}
	c.setConnected(true) // a real re-connect
	if fires != 2 {
		t.Fatalf("fires after reconnect = %d, want 2", fires)
	}
}

// CreateHeldSegments tags its temps and carries the user's segments in the
// one full-list write.
func TestCreateHeldSegments_TagsAndCarriesExisting(t *testing.T) {
	v := newVendorFake(t, 3)
	v.seedSeg(0, true, 5) // the user's own segment
	srv := v.server(t)

	c := NewWLEDClient(srv.URL, "held")
	ids, err := c.CreateHeldSegments([]heldSpan{{start: 0, stop: 10, out: -1}}, "#FF0000")
	if err != nil {
		t.Fatalf("CreateHeldSegments: %v", err)
	}
	if len(ids) != 1 {
		t.Fatalf("created %d segments, want 1", len(ids))
	}
	v.mu.Lock()
	last := v.posted[len(v.posted)-1]
	segs, _ := last["seg"].([]any)
	var tagged int
	for _, raw := range segs {
		so, _ := raw.(map[string]any)
		if name, _ := so["name"].(string); name == slHeldSegmentName {
			tagged++
		}
	}
	keptUser := false
	for _, raw := range segs {
		so, _ := raw.(map[string]any)
		if id, _ := asInt(so["id"]); id == 0 {
			keptUser = true
		}
	}
	v.mu.Unlock()
	if tagged != 1 {
		t.Errorf("tagged segments in the write = %d, want 1", tagged)
	}
	if !keptUser {
		t.Errorf("the user's segment 0 is missing from the create write (clobber)")
	}
	// Carried verbatim — the create never touches the user's own segments
	// (armed fx included; the fire flow relies on the caller's earlier
	// takeover, and release is what settles the box).
	if s := v.segState(0); s.On != true || s.Fx != 5 {
		t.Errorf("the user's segment 0 state changed: on=%v fx=%d, want on=true fx=5", s.On, s.Fx)
	}
}

// The pulse must re-locate its segments in the LIVE list — a box that
// reassigns the posted ids (the vendor fork's high-water-mark numbering)
// still gets pulsed via the span match, the user's segment untouched, and
// every tick is a full-list write.
func TestPulseHeld_RelocatesBySpanUnderIdReassignment(t *testing.T) {
	v := newVendorFake(t, 3)
	v.seedSeg(0, true, 0)            // the user's segment (bri 255 at seed)
	v.seedSegSpan(9, 0, 10, true, 0) // the box stored SL's temp as id 9 (the
	// posted 5 does not exist) with the posted span
	srv := v.server(t)

	period := heldPulsePeriod
	heldPulsePeriod = 5 * time.Millisecond
	defer func() { heldPulsePeriod = period }()

	c := NewWLEDClient(srv.URL, "pulse")
	stop := make(chan struct{})
	defer close(stop)

	// The posted ids (5) do not exist on the box; the live temp is 9. Without
	// the re-location (id → name → span) the pulse would stop immediately
	// ("none of its segments are live") — the test asserts it does not.
	go (&Manager{}).pulseHeld(c, []int{5}, []heldSpan{{start: 0, stop: 10, out: -1}}, 255, stop)

	sawToggle := false
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if v.segState(9).Bri == heldPulseLowBri {
			// The low floor of the 255 ↔ 20 band — the renumbered segment is pulsed.
			sawToggle = true
		}
		if v.segState(0).Bri != 255 {
			t.Fatalf("the user's segment 0 brightness was driven by the pulse: %d", v.segState(0).Bri)
		}
		if sawToggle {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !sawToggle {
		t.Fatalf("the pulse never reached the renumbered live segment (id 9)")
	}
}
