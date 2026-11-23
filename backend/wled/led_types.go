// Package wled — led_types.go: LED type codes, their human names, and the
// addressable-vs-not classification, for BOTH firmware eras SimpleLibrary
// parses.
//
// The WLED type code space was renumbered once, long ago, and has been stable
// since (verified against the firmware sources of every release from 0.11.0
// through 16.0.1):
//
//   - legacy era (≤0.10.x builds, single-number "pin" in the cfg): a compact
//     space — 2 WS2812 RGB, 3 SK6812 RGBW, 5 WS2801, 6-10 the analog/PWM
//     family, 11 APA102, 12 LPD8806. (Even older builds ≤0.9 used a third,
//     older space; they cannot be told apart from ≤0.10 builds by the cfg
//     shape, so their codes degrade to the safe default — see below.)
//   - modern era (0.11+ through 16.x, "pin" as an array): 16-39 digital
//     (22 WS281x RGB, 30 SK6812/WS2814 RGBW, ...), 40 On/Off, 41-47 the
//     analog/PWM family, 48-63 two-pin digital (50 WS2801, 51 APA102, ...),
//     64-71 HUB75 matrices, 80-95 virtual network buses.
//
// The era is the OutputsModel the cfg parser already reports
// (OutputsModern / OutputsLegacy), so a single code number means different
// chips in the two eras — 42 is "PWM CCT" in both, but 30 is a SK6812 RGBW
// strip in the modern era while the same number did not exist in the legacy
// space at all. The name and classification lookups therefore take the era.
//
// Unknown or future codes (forks may define their own) default to
// ADDRESSABLE and to the plain "Type N" display name: dimming a strip the
// firmware genuinely drives is worse than leaving an oddity selectable.
package wled

import "fmt"

// ledTypeNone / ledTypeReserved exist in both eras with the same values.
const (
	ledTypeNone     = 0
	ledTypeReserved = 1
)

// modernLEDTypeNames maps the modern-era (0.11+ → 16.x) codes to their
// names, as the 16.0.1 bus_manager lists them (const.h fills the two codes
// 16.0.1 no longer lists: 18 and 23). Only the codes real builds declare are
// named; the gaps fall through to "Type N".
var modernLEDTypeNames = map[int]string{
	ledTypeNone:     "None",
	ledTypeReserved: "Reserved",
	18:              "WS2812 White (1CH)",
	19:              "WS2811 White",
	21:              "WS281x WWA",
	22:              "WS281x RGB",
	23:              "GS8608 RGB",
	24:              "400kHz RGB",
	25:              "TM1829 RGB",
	26:              "UCS8903 RGB",
	27:              "APA106/PL9823 RGB",
	28:              "FW1906/WS2811 RGBCCT",
	29:              "UCS8904 RGBW",
	30:              "SK6812/WS2814 RGBW",
	31:              "TM1814 RGBW",
	32:              "WS2805 RGBCCT",
	33:              "TM1914 RGB",
	34:              "SM16825 RGBCCT",
	40:              "On/Off",
	41:              "PWM White",
	42:              "PWM CCT",
	43:              "PWM RGB",
	44:              "PWM RGBW",
	45:              "PWM RGBCCT",
	46:              "PWM 6CH",
	50:              "WS2801 RGB",
	51:              "APA102 RGB",
	52:              "LPD8806 RGB",
	53:              "P9813 RGB",
	54:              "LPD6803 RGB",
	65:              "HUB75 (Half Scan)",
	66:              "HUB75 (Quarter Scan)",
	80:              "DDP RGB (network)",
	81:              "E1.31 RGB (network)",
	82:              "Art-Net RGB (network)",
	88:              "DDP RGBW (network)",
	89:              "Art-Net RGBW (network)",
}

// legacyLEDTypeNames maps the legacy-era (≤0.10.x) codes to their names, as
// v0.10.0's const.h declares them.
var legacyLEDTypeNames = map[int]string{
	ledTypeNone:     "None",
	ledTypeReserved: "Reserved",
	2:               "WS2812 RGB",
	3:               "SK6812 RGBW",
	4:               "WS2812 WWA",
	5:               "WS2801",
	6:               "PWM White",
	7:               "PWM CCT",
	8:               "PWM RGB",
	9:               "PWM RGBW",
	10:              "PWM RGBCCT",
	11:              "APA102",
	12:              "LPD8806",
}

// LEDTypeName returns the human name for a type code in the given era
// (OutputsModern / OutputsLegacy), or the fallback "Type N" for a code no
// table knows.
func LEDTypeName(code int, era string) string {
	table := modernLEDTypeNames
	if era == OutputsLegacy {
		table = legacyLEDTypeNames
	}
	if name, ok := table[code]; ok {
		return name
	}
	return fmt.Sprintf("Type %d", code)
}

// IsAddressableType reports whether a type code in the given era drives
// individually addressable pixels — the kind of output a SimpleLibrary LED
// mapping can be bound to.
//
// The modern-era non-addressable family: On/Off (40, relays), the analog
// PWM family (41-47), and the virtual network buses (80-95). None of them
// accepts per-pixel data. Everything else — including codes no table knows,
// which may be fork-defined — counts as addressable, on purpose.
//
// The legacy-era non-addressable family: the old analog PWM block (6-10).
// The pre-0.10 firmware spaces cannot be distinguished from this one by the
// cfg shape, so their unknown codes inherit the same safe default.
func IsAddressableType(code int, era string) bool {
	switch era {
	case OutputsLegacy:
		switch {
		case code == ledTypeNone || code == ledTypeReserved:
			return false
		case code >= 6 && code <= 10: // the legacy analog/PWM family
			return false
		}
		return true
	default: // OutputsModern and anything unrecognized: modern rules.
		switch {
		case code == ledTypeNone || code == ledTypeReserved:
			return false
		case code >= 40 && code <= 47: // On/Off + the analog/PWM family
			return false
		case code >= 80 && code <= 95: // virtual network buses
			return false
		}
		return true
	}
}
