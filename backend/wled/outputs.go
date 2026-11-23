// Package wled — outputs.go: device-declared LED output discovery.
//
// WLED reports its LED hardware in GET /json/cfg under hw.led.ins in BOTH
// firmware eras (verified against the mainline v16.0.1 source, wled00/cfg.cpp):
//
//   - legacy entries (≤0.14 builds and forks tracking them): "pin" is a single
//     number (plus optional pin2/pin3/pin4), no "drv" key.
//   - modern entries (0.15+/16.x mainline): "pin" is an ARRAY of up to five
//     pins, plus "drv" (driver), "text" (custom host) and friends.
//
// Both shapes share "start", "len" and "type", which is all SimpleLibrary
// needs to address strips: the flat pixel buffer is laid out in
// start/len order, so a pixel range is era-agnostic output addressing.
//
// The parser therefore accepts both shapes leniently (unknown keys ignored,
// absent keys default), and reports which era it saw in OutputsModel so the
// UI can surface the one real capability difference: per-segment output
// routing ("out" on segment objects) is understood by modern builds only —
// legacy builds ignore the key, in which case range addressing falls back to
// the device's own segment/output configuration.
package wled

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Outputs models, as reported in WLEDOutputsInfo.OutputsModel.
const (
	// OutputsModern is a 0.15+/16.x mainline-style configuration: "pin" as
	// an array (and/or a "drv" key) on hw.led.ins entries.
	OutputsModern = "modern"
	// OutputsLegacy is a ≤0.14-style configuration: "pin" as a single number.
	OutputsLegacy = "legacy"
)

// WLEDOutput describes one LED output (strip driver) a controller declares.
type WLEDOutput struct {
	// Index is the 0-based output index as declared by the device (the order
	// of its hw.led.ins entries). This is what an LEDMapping.Output binds to.
	Index int `json:"index"`
	// Label is the device-reported name ("nm"/"name" when set) or a
	// generated "Output N" fallback — display text only.
	Label string `json:"label"`
	// Type is the WLED LED type code (e.g. 22 = WS2812).
	Type int `json:"type"`
	// TypeName is the human name for Type (display only), resolved by the
	// era-aware lookup: the device's own /json/data/led_types table first,
	// then the built-in era tables, then a "Type N" fallback. Always set.
	TypeName string `json:"type_name"`
	// Addressable reports whether this output drives individually addressable
	// pixels (computed from Type via the era-aware rule). Non-addressable
	// outputs (relays, PWM, virtual network buses) cannot take an LED mapping
	// and are surfaced as dimmed, non-interactive rows in the UI.
	Addressable bool `json:"addressable"`
	// Pins are the GPIO pins driving this output (unassigned sentinels
	// dropped; empty when the device reports none, e.g. virtual outputs).
	Pins []int `json:"pins,omitempty"`
	// PixelStart is the first global pixel of this output.
	PixelStart int `json:"pixel_start"`
	// PixelLen is how many pixels this output owns.
	PixelLen int `json:"pixel_len"`
	// Era is the firmware era the type was resolved for (OutputsModern /
	// OutputsLegacy). The client's own ratio table is era-keyed, so it
	// needs the same era the server used for its name + addressable lookup.
	Era string `json:"era,omitempty"`
	// Ratio is the user-confirmed physical-emitter:virtual-pixel ratio for
	// this output (0 = not yet known). This is SL-side data the server
	// joins from the controller's confirmed-output snapshot — the device
	// does not report it. On a live read it is zeroed when the device's
	// DECLARED type no longer matches the snapshot's type (the strip was
	// swapped; the old ratio no longer describes the output) — with
	// RatioInvalidated set so the UI can say why the step asks again.
	Ratio int `json:"ratio,omitempty"`
	// RatioInvalidated is set (live reads only) when a confirmed snapshot
	// existed for this output but its declared type changed underneath the
	// saved ratio.
	RatioInvalidated bool `json:"ratio_invalidated,omitempty"`
}

// WLEDOutputsInfo is the unified, era-agnostic report of a controller's LED
// hardware: identity, total pixel count, and per-output ranges.
type WLEDOutputsInfo struct {
	// OutputsModel is OutputsModern or OutputsLegacy.
	OutputsModel string `json:"outputs_model"`
	// Name/Version are the firmware-reported identity (display only).
	Name    string `json:"name,omitempty"`
	Version string `json:"version,omitempty"`
	// PixelCount is the device's total LED count (hw.led.total or
	// info.leds.count).
	PixelCount int `json:"pixel_count"`
	// SegCount is the number of segments/groups in the live state (display
	// only; user-editable at any time, so never used for addressing).
	SegCount int `json:"seg_count,omitempty"`
	// SegmentOutSupported reports whether the live state's segment objects
	// carry an "out" key — the one feature that differs between eras:
	// modern builds route a segment to a specific output, legacy builds
	// ignore the key entirely.
	SegmentOutSupported bool `json:"segment_out_supported"`
	// PinFunctions maps GPIO pin → the device-reported function label
	// (from /json/pins, available since 16.0.0; absent on older builds).
	// Display help only — nothing addresses by pin in SimpleLibrary.
	PinFunctions map[string]string `json:"pin_functions,omitempty"`
	Outputs      []WLEDOutput      `json:"outputs"`
}

// cfgLEDIns is the subset of /json/cfg that describes LED hardware. Entries
// of "ins" are kept raw: their key set differs by era, so each is parsed
// leniently by parseInsEntry.
type cfgLED struct {
	HW struct {
		LED struct {
			Total int               `json:"total"`
			Ins   []json.RawMessage `json:"ins"`
		} `json:"led"`
	} `json:"hw"`
	// Top-level "outputs" is the fallback shape: a few builds/forks write
	// the output list here instead of (or alongside) hw.led.ins.
	Outputs []json.RawMessage `json:"outputs"`
}

// isAssignedPin reports whether a cfg pin value addresses a real GPIO. WLED's
// config writer pads unused pin slots with 255 (i.e. -1 as uint8); no real
// GPIO is that high, so anything outside [0, 254] is unassigned.
func isAssignedPin(v int) bool { return v >= 0 && v < 255 }

// parseInsEntry extracts the fields SimpleLibrary needs from one raw
// hw.led.ins (or top-level outputs) entry, tolerating both eras.
func parseInsEntry(index int, raw json.RawMessage) (WLEDOutput, bool) {
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		return WLEDOutput{}, false
	}

	num := func(key string) (int, bool) {
		v, ok := fields[key].(float64)
		if !ok {
			return 0, false
		}
		return int(v), true
	}

	start, _ := num("start")
	length, _ := num("len")

	// Pins: modern = "pin" array; legacy = "pin" number (+ pin2..pin4).
	// The -1/255 padding entries are unassigned and dropped.
	var pins []int
	switch v := fields["pin"].(type) {
	case float64:
		if isAssignedPin(int(v)) {
			pins = append(pins, int(v))
		}
	case []any:
		for _, p := range v {
			if f, ok := p.(float64); ok && isAssignedPin(int(f)) {
				pins = append(pins, int(f))
			}
		}
	}
	for _, extra := range []string{"pin2", "pin3", "pin4"} {
		if f, ok := fields[extra].(float64); ok && isAssignedPin(int(f)) {
			pins = append(pins, int(f))
		}
	}

	label := ""
	for _, key := range []string{"nm", "name"} {
		if s, ok := fields[key].(string); ok && strings.TrimSpace(s) != "" {
			label = strings.TrimSpace(s)
			break
		}
	}
	if label == "" {
		label = fmt.Sprintf("Output %d", index+1)
	}

	typeCode, _ := num("type")

	return WLEDOutput{
		Index:      index,
		Label:      label,
		Type:       typeCode,
		Pins:       pins,
		PixelStart: start,
		PixelLen:   length,
	}, true
}

// outputsModelFromEntries classifies a parsed entry set: any array "pin" or
// "drv" key is the modern signature; otherwise it is the legacy shape.
func outputsModelFromEntries(raws []json.RawMessage) string {
	for _, raw := range raws {
		var fields map[string]any
		if err := json.Unmarshal(raw, &fields); err != nil {
			continue
		}
		if _, isArr := fields["pin"].([]any); isArr {
			return OutputsModern
		}
		if _, hasDrv := fields["drv"]; hasDrv {
			return OutputsModern
		}
	}
	return OutputsLegacy
}

// FetchOutputsInfo queries the controller (plain HTTP GETs to its LAN URL)
// and returns the unified output report. Only a failed /json/cfg is an error
// (without it we cannot enumerate outputs); identity, pixel count and the
// two optional label endpoints degrade gracefully.
func FetchOutputsInfo(ctx context.Context, httpClient *http.Client, baseURL string) (*WLEDOutputsInfo, error) {
	baseURL = strings.TrimSuffix(baseURL, "/")
	info := &WLEDOutputsInfo{
		OutputsModel: OutputsLegacy,
		Outputs:      []WLEDOutput{},
	}

	// --- /json/cfg: the hardware declaration (required) ---
	cfgResp, err := getJSON(ctx, httpClient, baseURL+"/json/cfg")
	if err != nil {
		return nil, fmt.Errorf("read /json/cfg from %s: %w", baseURL, err)
	}
	var cfg cfgLED
	if err := json.Unmarshal(cfgResp, &cfg); err != nil {
		return nil, fmt.Errorf("decode /json/cfg from %s: %w", baseURL, err)
	}

	raws := cfg.HW.LED.Ins
	if len(raws) == 0 {
		raws = cfg.Outputs // fallback shape
	}
	for i, raw := range raws {
		out, ok := parseInsEntry(i, raw)
		if !ok {
			continue
		}
		info.Outputs = append(info.Outputs, out)
	}
	if len(raws) > 0 {
		info.OutputsModel = outputsModelFromEntries(raws)
	}
	if cfg.HW.LED.Total > 0 {
		info.PixelCount = cfg.HW.LED.Total
	}

	// --- /json: identity + total count + segment "out" support (optional) ---
	if stateResp, err := getJSON(ctx, httpClient, baseURL+"/json"); err == nil {
		var doc struct {
			WLED *struct {
				Name string `json:"name"`
				Ver  string `json:"ver"`
			} `json:"wled"`
			Info struct {
				Name string `json:"name"`
				Ver  string `json:"ver"`
				Leds struct {
					Count int `json:"count"`
				} `json:"leds"`
			} `json:"info"`
			State struct {
				Seg []map[string]any `json:"seg"`
			} `json:"state"`
		}
		if err := json.Unmarshal(stateResp, &doc); err == nil {
			if doc.WLED != nil {
				info.Name, info.Version = doc.WLED.Name, doc.WLED.Ver
			} else {
				info.Name, info.Version = doc.Info.Name, doc.Info.Ver
			}
			if info.PixelCount == 0 {
				info.PixelCount = doc.Info.Leds.Count
			}
			info.SegCount = len(doc.State.Seg)
			for _, seg := range doc.State.Seg {
				if _, has := seg["out"]; has {
					info.SegmentOutSupported = true
					break
				}
			}
		}
	}

	// --- /json/pins: friendly function labels (optional, 16.0.0+) ---
	info.PinFunctions = fetchPinFunctions(ctx, httpClient, baseURL)

	// --- Names + addressable classification, per output ---
	// The device's own led_types table wins when it served one (and the code
	// is in it); otherwise the built-in era tables answer; otherwise "Type N".
	// Classification is always the era-aware built-in rule — the device's
	// table has no non-addressable flag we could trust across forks.
	deviceNames := fetchLEDTypeNames(ctx, httpClient, baseURL)
	for i := range info.Outputs {
		if name, ok := deviceNames[info.Outputs[i].Type]; ok && strings.TrimSpace(name) != "" {
			info.Outputs[i].TypeName = name
		} else {
			info.Outputs[i].TypeName = LEDTypeName(info.Outputs[i].Type, info.OutputsModel)
		}
		info.Outputs[i].Addressable = IsAddressableType(info.Outputs[i].Type, info.OutputsModel)
	}

	return info, nil
}

// DeclaredOutput looks up one declared output by its device index.
func (i *WLEDOutputsInfo) DeclaredOutput(index int) (*WLEDOutput, bool) {
	for j := range i.Outputs {
		if i.Outputs[j].Index == index {
			return &i.Outputs[j], true
		}
	}
	return nil, false
}

// getJSON performs a bounded GET of a JSON endpoint.
func getJSON(ctx context.Context, httpClient *http.Client, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: status %d", url, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 1<<20))
}

// fetchLEDTypeNames reads the device's own LED type name table
// (/json/data/led_types, as the WLED web UI uses it). Returns nil when the
// endpoint is absent (older builds, some forks) or unreadable.
//
// Two shapes exist in the wild: a plain string array (index = code, as the
// 0.15.x builds served it) and an object array of {i, n, ...} records (16.x
// mainline). Both map to code → name here.
func fetchLEDTypeNames(ctx context.Context, httpClient *http.Client, baseURL string) map[int]string {
	body, err := getJSON(ctx, httpClient, baseURL+"/json/data/led_types")
	if err != nil {
		return nil
	}
	return fetchLEDTypeNamesBody(body)
}

// fetchLEDTypeNamesBody decodes one of the two known led_types shapes into a
// code → name map. Pure (no HTTP) so tests can exercise it directly; returns
// nil when neither shape fits.
func fetchLEDTypeNamesBody(body []byte) map[int]string {
	if names, err := decodeStringArray(body); err == nil {
		m := make(map[int]string, len(names))
		for code, name := range names {
			if strings.TrimSpace(name) != "" {
				m[code] = name
			}
		}
		if len(m) > 0 {
			return m
		}
		return nil
	}

	var records []struct {
		ID   int    `json:"i"`
		Name string `json:"n"`
	}
	if err := json.Unmarshal(body, &records); err != nil {
		return nil
	}
	m := make(map[int]string, len(records))
	for _, rec := range records {
		if rec.ID < 0 || strings.TrimSpace(rec.Name) == "" {
			continue
		}
		m[rec.ID] = rec.Name
	}
	if len(m) == 0 {
		return nil
	}
	return m
}

// decodeStringArray decodes a JSON array of strings, indexing names by their
// position in the array (the 0.15.x led_types shape: position IS the code).
func decodeStringArray(body []byte) ([]string, error) {
	var raw []json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}
	names := make([]string, len(raw))
	for i, cell := range raw {
		var s string
		if err := json.Unmarshal(cell, &s); err != nil {
			return nil, err
		}
		names[i] = s
	}
	return names, nil
}

// fetchPinFunctions reads the pin-allocation endpoint. WLED reports it as an
// object map (pin number → function name); some builds serve a list of
// {pin, function} pairs, so both shapes are accepted. Absent → nil.
func fetchPinFunctions(ctx context.Context, httpClient *http.Client, baseURL string) map[string]string {
	body, err := getJSON(ctx, httpClient, baseURL+"/json/pins")
	if err != nil {
		return nil
	}
	if m, err := unmarshalPinMap(body); err == nil {
		return m
	}
	var pairs []struct {
		Pin      int    `json:"pin"`
		Function string `json:"function"`
	}
	if err := json.Unmarshal(body, &pairs); err != nil {
		return nil
	}
	m := make(map[string]string, len(pairs))
	for _, p := range pairs {
		m[fmt.Sprintf("%d", p.Pin)] = p.Function
	}
	return m
}

// unmarshalPinMap decodes the object-map shape of /json/pins, keeping only
// string values (a build could report non-string metadata).
func unmarshalPinMap(body []byte) (map[string]string, error) {
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}
	m := make(map[string]string, len(raw))
	for k, v := range raw {
		if s, ok := v.(string); ok {
			m[k] = s
		}
	}
	return m, nil
}
