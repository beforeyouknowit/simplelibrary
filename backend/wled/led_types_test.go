package wled

import "testing"

func TestLEDTypeName_ModernEra(t *testing.T) {
	cases := map[int]string{
		0:  "None",
		1:  "Reserved",
		22: "WS281x RGB",
		30: "SK6812/WS2814 RGBW",
		40: "On/Off",
		42: "PWM CCT",
		51: "APA102 RGB",
		88: "DDP RGBW (network)",
		// Codes 16.0.1 left unnamed must fall back, not vanish.
		2:  "Type 2",
		16: "Type 16",
		99: "Type 99",
	}
	for code, want := range cases {
		if got := LEDTypeName(code, OutputsModern); got != want {
			t.Errorf("LEDTypeName(%d, modern) = %q, want %q", code, got, want)
		}
	}
}

func TestLEDTypeName_LegacyEra(t *testing.T) {
	cases := map[int]string{
		2:  "WS2812 RGB",
		3:  "SK6812 RGBW",
		6:  "PWM White",
		7:  "PWM CCT",
		11: "APA102",
		12: "LPD8806",
		// 30 does not exist in the legacy space — the era-aware table must
		// NOT hand back the modern-era name for it.
		30: "Type 30",
	}
	for code, want := range cases {
		if got := LEDTypeName(code, OutputsLegacy); got != want {
			t.Errorf("LEDTypeName(%d, legacy) = %q, want %q", code, got, want)
		}
	}
}

func TestIsAddressableType_ModernEra(t *testing.T) {
	nonAddressable := []int{0, 1, 40, 41, 42, 43, 44, 45, 46, 80, 81, 88, 95}
	for _, code := range nonAddressable {
		if IsAddressableType(code, OutputsModern) {
			t.Errorf("IsAddressableType(%d, modern) = true, want false", code)
		}
	}
	// The 48-63 two-pin block is the trap a naive ">=40" rule falls into:
	// these ARE addressable strips.
	addressable := []int{16, 22, 30, 39, 48, 50, 51, 52, 53, 54, 63, 65, 66, 71}
	for _, code := range addressable {
		if !IsAddressableType(code, OutputsModern) {
			t.Errorf("IsAddressableType(%d, modern) = false, want true", code)
		}
	}
	// Unknown / fork-defined codes default addressable (opt-in to dim only
	// for known non-addressable families).
	if !IsAddressableType(120, OutputsModern) {
		t.Error("IsAddressableType(120, modern) = false, want true (unknown codes default addressable)")
	}
}

func TestIsAddressableType_LegacyEra(t *testing.T) {
	for _, code := range []int{0, 1, 6, 7, 8, 9, 10} {
		if IsAddressableType(code, OutputsLegacy) {
			t.Errorf("IsAddressableType(%d, legacy) = true, want false", code)
		}
	}
	for _, code := range []int{2, 3, 4, 5, 11, 12, 99} {
		if !IsAddressableType(code, OutputsLegacy) {
			t.Errorf("IsAddressableType(%d, legacy) = false, want true", code)
		}
	}
}
