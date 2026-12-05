// Range-scoped confirmation-animation tests.
package wled

import (
	"context"
	"testing"
	"time"
)

// fastConfirm shortens the confirmation frame period (and restores it after
// the test) so the run stays quick.
func fastConfirm(t *testing.T) {
	t.Helper()
	old := confirmStepPeriod
	confirmStepPeriod = 2 * time.Millisecond
	t.Cleanup(func() { confirmStepPeriod = old })
}

// TestRunConfirmation_RangeScoped: the confirmation (green fade-in → white
// sparkle → fade-out) plays on a TEMPORARY segment spanning the requested
// range only — the user's own armed effects are never written mid-run, the
// box ends at the 78 neutral rest (master on, every segment disabled and
// Solid), and the temp segment is deleted. The whole-strip artifact of the
// old master-colour implementation is pinned by the user-segment assertions.
func TestRunConfirmation_RangeScoped(t *testing.T) {
	fastConfirm(t)
	v := newVendorFake(t, 3)
	v.total = 20
	v.seedSeg(0, true, 5) // the user's own armed effects
	v.seedSeg(1, true, 7)
	srv := v.server(t)
	defer srv.Close()
	ctx := context.Background()

	info, err := FetchOutputsInfo(ctx, srv.Client(), srv.URL)
	if err != nil {
		t.Fatalf("hardware report: %v", err)
	}

	err = RunConfirmation(ctx, srv.Client(), srv.URL, info, 0, IdentifyOptions{
		PixelStart: 6, PixelEnd: 10, // 1-based local = global 5..9 (0-based)
	})
	if err != nil {
		t.Fatalf("RunConfirmation: %v", err)
	}

	// The temp segment (next free id = 2) was created spanning the range.
	if !hasPostedSpan(v, 5, 9) {
		t.Fatalf("no temp segment spanning 5..9 was created — the run must be range-scoped: %v", postedSpans(v))
	}
	// The sparkle wrote the temp segment's colour (a white frame appears).
	tempPosts := v.postsToSeg(2)
	sawWhite := false
	for _, so := range tempPosts {
		if cols, ok := so["col"].([]any); ok && len(cols) > 0 {
			if c0, ok := cols[0].([]any); ok && len(c0) == 3 {
				r, _ := asInt(c0[0])
				g, _ := asInt(c0[1])
				b, _ := asInt(c0[2])
				if r == 255 && g == 255 && b == 255 {
					sawWhite = true
				}
			}
		}
	}
	if !sawWhite {
		t.Errorf("no white sparkle frame on the temp segment: %v", tempPosts)
	}
	// Final state: the 78 neutral rest — every segment (the user's included)
	// disabled and Solid, the temp segment deleted, master on.
	v.mu.Lock()
	defer v.mu.Unlock()
	if !allSegsOffAndSolidLocked(v) {
		t.Errorf("segments not all disabled/Solid after the run: %v", v.segs)
	}
	if v.segs[2] != nil {
		t.Errorf("temp segment not deleted: %+v", v.segs[2])
	}
	if !v.on {
		t.Errorf("master off after the run — the 78 rest is master ON, everything dark")
	}
}
