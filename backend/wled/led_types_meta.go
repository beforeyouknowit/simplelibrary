// Package wled — led_types_meta.go: the guided "LED outputs" wizard's
// type catalog.
//
// The adoption/configuration flows offer the user a dropdown of the
// addressable LED types for the controller's firmware era, each annotated
// with two inference defaults for the output's electrical setup:
//
//   - Voltage: the family's typical supply voltage (5V for the WS281x /
//     SK6812 / TM / UCS / P9813 / LPD6803 5V parts; 12 for the APA / LPD8806
//     12V products). Drives the power-estimate line.
//   - SuggestedMA: the WLED-UI mA/LED preset pre-selected for the family
//     (55mA typ. 5V WS281x / 30mA typ. 12V). Always overridable — these are
//     defaults for inference, never constraints.
//
// Only codes the built-in tables actually name are listed: the dropdown must
// offer real, labelled chips, and anything else stays editable only through
// the user's own WLED UI. Codes no table knows are addressable-by-default in
// IsAddressableType, but deliberately absent from the catalog.
package wled

// LEDTypeInfo is one selectable LED type for the guided wizard, with the
// electrical inference defaults attached.
type LEDTypeInfo struct {
	// Code is the WLED type code for this era (the value written to cfg).
	Code int `json:"code"`
	// Name is the human label for the dropdown.
	Name string `json:"name"`
	// Voltage is the family's typical supply voltage in volts.
	Voltage float64 `json:"voltage"`
	// SuggestedMA is the recommended mA-per-LED default for the family.
	SuggestedMA int `json:"suggested_ma"`
}

// voltages/defaults are keyed by type code per era. The families:
//
//	modern 5V  (55mA): 18/19 the 1-channel white parts, 21-34 the RGB/RGBW/
//		CCT digital parts, 50 WS2801, 53 P9813, 54 LPD6803.
//	modern 12V (30mA): 51 APA102, 52 LPD8806, 27 APA106/PL9823.
//	legacy 5V  (55mA): 2 WS2812, 3 SK6812, 4 WWA, 5 WS2801.
//	legacy 12V (30mA): 11 APA102, 12 LPD8806.
//
// HUB75 matrices (65-67) and the virtual network buses are addressable in
// the classification sense but are not single-strip wiring choices, so they
// are excluded from the catalog on purpose.
var (
	modernLEDTypeVoltage = map[int]float64{
		18: 5, 19: 5,
		21: 5, 22: 5, 23: 5, 24: 5, 25: 5, 26: 5, 28: 5, 29: 5, 30: 5,
		31: 5, 32: 5, 33: 5, 34: 5,
		50: 5, 53: 5, 54: 5,
		27: 12, 51: 12, 52: 12,
	}
	modernLEDTypeMA = map[int]int{
		18: 55, 19: 55,
		21: 55, 22: 55, 23: 55, 24: 55, 25: 55, 26: 55, 28: 55, 29: 55, 30: 55,
		31: 55, 32: 55, 33: 55, 34: 55,
		50: 55, 53: 55, 54: 55,
		27: 30, 51: 30, 52: 30,
	}
	legacyLEDTypeVoltage = map[int]float64{
		2: 5, 3: 5, 4: 5, 5: 5,
		11: 12, 12: 12,
	}
	legacyLEDTypeMA = map[int]int{
		2: 55, 3: 55, 4: 55, 5: 55,
		11: 30, 12: 30,
	}
)

// LEDTypeCatalog returns the selectable addressable types for the given
// firmware era (OutputsModern / OutputsLegacy), sorted by code. The wizard's
// dropdown renders exactly this list; every entry carries the inference
// defaults above.
func LEDTypeCatalog(era string) []LEDTypeInfo {
	names, voltages, mas := modernLEDTypeNames, modernLEDTypeVoltage, modernLEDTypeMA
	if era == OutputsLegacy {
		names, voltages, mas = legacyLEDTypeNames, legacyLEDTypeVoltage, legacyLEDTypeMA
	}
	codes := make([]int, 0, len(names))
	for code := range names {
		codes = append(codes, code)
	}
	sortCodes(codes)
	catalog := make([]LEDTypeInfo, 0, len(codes))
	for _, code := range codes {
		if !IsAddressableType(code, era) {
			continue
		}
		catalog = append(catalog, LEDTypeInfo{
			Code:        code,
			Name:        LEDTypeName(code, era),
			Voltage:     voltages[code],
			SuggestedMA: mas[code],
		})
	}
	return catalog
}

// SuggestedMAForType returns the recommended mA/LED default for a type code
// in the given era (0 = no opinion — the wizard then defaults to the WLED
// UI's own 55mA first preset).
func SuggestedMAForType(code int, era string) int {
	if era == OutputsLegacy {
		return legacyLEDTypeMA[code]
	}
	return modernLEDTypeMA[code]
}

func sortCodes(codes []int) {
	for i := 1; i < len(codes); i++ {
		for j := i; j > 0 && codes[j-1] > codes[j]; j-- {
			codes[j-1], codes[j] = codes[j], codes[j-1]
		}
	}
}
