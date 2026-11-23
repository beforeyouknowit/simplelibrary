package wled

import "testing"

func TestRatioOptions(t *testing.T) {
	cases := []struct {
		code  int
		era   string
		want  []int
		known bool
	}{
		{22, OutputsModern, []int{1}, false},      // WS281x RGB — single element, no table entry
		{50, OutputsModern, []int{1}, false},      // WS2801 — single element
		{16, OutputsModern, []int{1, 3}, true},    // WS2811 — the voltage fork
		{28, OutputsModern, []int{6}, true},       // FW1906 — one non-1 ratio
		{30, OutputsModern, []int{1, 3, 6}, true}, // SK6812/WS2814 RGBW — construction-dependent
		{31, OutputsModern, []int{3, 6}, true},    // TM1814 RGBW
		{33, OutputsModern, []int{3, 6, 7}, true}, // TM1914
		{3, OutputsLegacy, []int{1}, true},        // SK6812 RGBW (5 V single element)
		{4, OutputsLegacy, []int{1, 2}, true},     // WS2812 WWA — independent white
		{11, OutputsLegacy, []int{1}, true},       // APA102
		{999, OutputsModern, []int{1}, false},     // unknown code → 1:1 degradation
	}
	for _, tc := range cases {
		got, known := RatioOptions(tc.code, tc.era)
		if known != tc.known {
			t.Errorf("RatioOptions(%d, %q) known = %v, want %v", tc.code, tc.era, known, tc.known)
		}
		if len(got) != len(tc.want) {
			t.Errorf("RatioOptions(%d, %q) = %v, want %v", tc.code, tc.era, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("RatioOptions(%d, %q) = %v, want %v", tc.code, tc.era, got, tc.want)
				break
			}
		}
	}
}

func TestNeedsRatioConfirmation(t *testing.T) {
	cases := []struct {
		code int
		era  string
		want bool
	}{
		{22, OutputsModern, false}, // 1:1 single element — the step never appears
		{18, OutputsModern, false}, // unknown code → 1:1 assumption — the step never appears
		{28, OutputsModern, true},  // a single non-1 ratio still gets a confirm step
		{30, OutputsModern, true},  // multi-ratio family — pick one
		{16, OutputsModern, true},  // the voltage fork — pick one
		{3, OutputsLegacy, false},
		{4, OutputsLegacy, true},
	}
	for _, tc := range cases {
		if got := NeedsRatioConfirmation(tc.code, tc.era); got != tc.want {
			t.Errorf("NeedsRatioConfirmation(%d, %q) = %v, want %v", tc.code, tc.era, got, tc.want)
		}
	}
}

func TestRatioValue(t *testing.T) {
	if got := RatioValue(30, OutputsModern, 6); got != 6 {
		t.Errorf("RatioValue(30, modern, 6) = %d, want 6 (the confirmed value wins)", got)
	}
	if got := RatioValue(28, OutputsModern, 0); got != 6 {
		t.Errorf("RatioValue(28, modern, 0) = %d, want 6 (a known single ratio)", got)
	}
	if got := RatioValue(30, OutputsModern, 0); got != 1 {
		t.Errorf("RatioValue(30, modern, 0) = %d, want 1 (a multi-ratio family's smallest)", got)
	}
	if got := RatioValue(999, OutputsModern, 0); got != 1 {
		t.Errorf("RatioValue(999, modern, 0) = %d, want 1 (unknown → 1:1)", got)
	}
}

func TestPlausibleRatio(t *testing.T) {
	for _, want := range []struct {
		ratio int
		ok    bool
	}{
		{1, true}, {2, true}, {3, true}, {6, true}, {7, true}, {64, true},
		{0, false}, {-1, false}, {65, false},
	} {
		if got := PlausibleRatio(want.ratio); got != want.ok {
			t.Errorf("PlausibleRatio(%d) = %v, want %v", want.ratio, got, want.ok)
		}
	}
}

func TestRatioMatches(t *testing.T) {
	if !RatioMatches(30, OutputsModern, 3) || !RatioMatches(30, OutputsModern, 6) {
		t.Error("RatioMatches(30, modern, 3|6) = false, want true")
	}
	if RatioMatches(30, OutputsModern, 5) {
		t.Error("RatioMatches(30, modern, 5) = true, want false")
	}
	if !RatioMatches(22, OutputsModern, 1) || RatioMatches(22, OutputsModern, 3) {
		t.Error("RatioMatches(22, modern, 1|3) wrong: 1 must match, 3 must not")
	}
}
