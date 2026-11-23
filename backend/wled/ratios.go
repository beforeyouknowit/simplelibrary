// Package wled — ratios.go: the physical-to-virtual ratio tables.
//
// A WLED LED type code names a CHIP, not a physical construction — the same
// code can drive strips built several different ways:
//
//   - most digital chips are a single surface-mount component with 3 or 4
//     channels inside it: ONE physical element per addressable pixel (1:1);
//   - the grouped 12/24 V families (WS2811, WS2814, WS2805, TM1814, FW1906,
//     TM1914, …) pack several emitters behind one chip: 3:1 / 6:1 / 7:1;
//   - independent-white ("RGBW"/"RGBIC") strips put separate white element(s)
//     beside the RGB one: 2:1 or 3:1 even when the chip is a single package.
//
// The values are the research round's per-type defaults
// (agent-notes/led-strip-type-defaults.md — LED Lab + Pololu + Adafruit +
// deskontroller group-size confirmations), translated to WLED type CODES for
// both firmware eras (the legacy era has a compact code space; most of these
// families did not exist in it).
//
// The table answers ONE question: for a given output's declared type, what
// physical:virtual ratios are plausible? The wizard's Strip Ratio step asks
// the user to confirm one of them whenever the answer is not the simple
// one-element-per-pixel case; types the table does not know degrade to a
// 1:1 assumption (mirroring IsAddressableType's "dimming a strip the
// firmware genuinely drives is worse than leaving an oddity" philosophy).
package wled

import "slices"

// modernLEDTypeRatios maps the modern-era (0.11+ → 16.x) type codes with a
// NON-default construction to their plausible physical:virtual ratios.
// Every other addressable modern code is a single-element 1:1 construction
// and needs no table entry (RatioOptions degrades unknowns to {1}).
var modernLEDTypeRatios = map[int][]int{
	16: {1, 3},    // WS2811 RGB — 3:1 on 12 V, 1:1 on 5 V (voltage fork)
	17: {1, 2},    // WS2811 WWA — independent white element(s) beside the RGB
	19: {1, 2},    // WS2811 White
	20: {1},       // WS2812B — single element, 3 channels
	21: {1, 2},    // WS281x WWA — independent white element(s)
	28: {6},       // FW1906/WS2811 RGBCCT — 6:1 on 24 V
	30: {1, 3, 6}, // SK6812/WS2814 RGBW — single element (SK6812) or grouped (WS2814)
	31: {3, 6},    // TM1814 RGBW — 3:1 on 12 V, 6:1 on 24 V
	32: {3, 6},    // WS2805 RGBCCT — 3:1 on 12 V, 6:1 on 24 V
	33: {3, 6, 7}, // TM1914 RGB
}

// legacyLEDTypeRatios maps the legacy-era (≤0.10.x) codes the same way. The
// legacy space is small and predates most of the grouped families: 2 WS2812
// and 3 SK6812 are single-element 1:1, 4 WS2812 WWA can pair a white element
// with the RGB one, and 5/11/12 (WS2801/APA102/LPD8806) are 1:1.
var legacyLEDTypeRatios = map[int][]int{
	2:  {1},
	3:  {1},
	4:  {1, 2},
	5:  {1},
	11: {1},
	12: {1},
}

// ratioOne is the degraded assumption for codes no table knows.
var ratioOne = []int{1}

// RatioOptions reports the plausible physical:virtual ratios for a type code
// in the given era (OutputsModern / OutputsLegacy), and whether the table
// actually knows the code. Unknown or future codes (forks may define their
// own) degrade to a 1:1 assumption with known = false.
func RatioOptions(code int, era string) ([]int, bool) {
	table := modernLEDTypeRatios
	if era == OutputsLegacy {
		table = legacyLEDTypeRatios
	}
	if opts, ok := table[code]; ok {
		return opts, true
	}
	return ratioOne, false
}

// RatioValue reports the KNOWN ratio for a type when it is unambiguous —
// either the table lists exactly one, or the caller confirms which of the
// table's options applies. Callers with a persisted/confirmed ratio should
// use it directly; this helper exists so server-side consumers (and tests)
// can resolve "the ratio this type means" without the wizard round-trip.
func RatioValue(code int, era string, confirmed int) int {
	if confirmed > 0 {
		return confirmed
	}
	opts, known := RatioOptions(code, era)
	if !known || len(opts) == 0 {
		return 1
	}
	if len(opts) == 1 {
		return opts[0]
	}
	// A multi-ratio family with no confirmation yet: the smallest plausible
	// ratio overestimates nothing and underestimates physical coverage by at
	// most the family's spread — callers presenting this to a human should
	// flag it as a guess.
	return opts[0]
}

// NeedsRatioConfirmation reports whether the wizard's Strip Ratio step must
// ASK the user for this type: the table knows it, and its construction is
// not the simple one-element-per-pixel case — either a multi-ratio family
// (pick one) or a single non-1 ratio (confirm it). Types the table does not
// know are assumed 1:1 and are never asked.
func NeedsRatioConfirmation(code int, era string) bool {
	opts, known := RatioOptions(code, era)
	if !known {
		return false
	}
	if len(opts) > 1 {
		return true
	}
	return opts[0] != 1
}

// PlausibleRatio reports whether a user-entered ratio is a sane value for a
// strip (1..64 elements per pixel covers every known construction with
// room to spare; anything else is a misread spec).
func PlausibleRatio(ratio int) bool {
	return ratio >= 1 && ratio <= 64
}

// RatioMatches reports whether a confirmed ratio is one of the type's
// plausible options (used to soft-warn when the two disagree).
func RatioMatches(code int, era string, ratio int) bool {
	opts, _ := RatioOptions(code, era)
	return slices.Contains(opts, ratio)
}
