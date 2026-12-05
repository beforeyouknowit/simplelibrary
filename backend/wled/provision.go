// Package wled — provision.go: the SL-managed layout provisioning engine.
//
// Provision makes the device's layout track SL's model. Most users have never
// opened the WLED web UI, and a vendor-configured box (leftover segments,
// hand-assigned LEDs, split outputs) can make SL's writes light the wrong
// thing. SL's convention (user decision 2026-12-02): on each DATA output,
// SL's one-segment-per-mapping layout SUPERSEDES all previous segments —
// SL side-steps WLED's segmentation and owns pixel addressing on the outputs
// it manages.
//
// What Provision does, in order:
//
//  1. Reads the device's declared outputs (/json/cfg) and the cfg document.
//  2. Builds the plan: one segment per SL mapping, for mappings bound to a
//     declared ADDRESSABLE output. The mapping's 1-based local range is
//     re-based onto the output's global span (identifyRange's exact math)
//     and clamped to it; segment ids are stable across re-provisions (a
//     mapping keeps the id it already holds, new mappings take the next
//     free ones, in (output, order) sequence). Non-addressable outputs are
//     byte-for-byte untouched; mappings bound to undeclared/non-addressable
//     outputs are skipped and counted, never written.
//  3. Writes the cfg: the seg array is REPLACED with the plan (possibly
//     empty — re-provisioning a controller whose mappings were all deleted
//     clears SL's segments), and the pixel buffer is extended, never
//     shrunk. Every other cfg key survives byte-for-byte (the 78 rules).
//  4. Drives the box to the neutral resting state (the 78 takeover shape,
//     over plain HTTP so it works before a manager client exists).
//
// The return value is the applied plan: the caller persists the segment ids
// onto the mapping rows and the snapshot for drift detection. Provision is
// idempotent — a second call with the same model is a no-op write of the
// same document.
package wled

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"simplelibrary/models"
)

// ProvisionedSegment is one segment the plan places on the device (the
// drift baseline the UI's confirm dialog summarizes).
type ProvisionedSegment struct {
	ID       int    `json:"id"`
	Output   int    `json:"output"`
	Start    int    `json:"start"` // 0-based global device pixel
	Stop     int    `json:"stop"`  // 0-based global, inclusive
	Name     string `json:"name"`
	Mapping  string `json:"mapping"` // the mapping UUID that owns this segment
	ReusedID bool   `json:"reused_id"`
}

// ProvisionPlan is the full applied layout: the segment set (possibly empty)
// plus the buffer size it leaves and the mappings it could not place.
type ProvisionPlan struct {
	Segments    []ProvisionedSegment `json:"segments"`
	BufferCount int                  `json:"buffer_count"`
	Skipped     int                  `json:"skipped"` // mappings bound to undeclared / non-addressable outputs
}

// Provision writes the plan described above to the controller at baseURL and
// returns it. mappings are the controller's SL mappings in any order (the
// plan sorts them deterministically); names maps container UUID → display
// label for the segment names (a missing label falls back to the UUID).
// A mapping with WLEDSegment >= 0 keeps that id if no other mapping in this
// plan claims it; otherwise ids are assigned sequentially.
func Provision(ctx context.Context, httpClient *http.Client, baseURL string, mappings []models.LEDMapping, names map[string]string) (*ProvisionPlan, error) {
	baseURL = strings.TrimSuffix(baseURL, "/")

	info, err := FetchOutputsInfo(ctx, httpClient, baseURL)
	if err != nil {
		return nil, fmt.Errorf("read the declared outputs of %s: %w", baseURL, err)
	}
	cfgResp, err := getJSON(ctx, httpClient, baseURL+"/json/cfg")
	if err != nil {
		return nil, fmt.Errorf("read /json/cfg from %s: %w", baseURL, err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(cfgResp, &cfg); err != nil {
		return nil, fmt.Errorf("decode /json/cfg from %s: %w", baseURL, err)
	}

	addressable := map[int]bool{}
	for i := range info.Outputs {
		if info.Outputs[i].Addressable {
			addressable[info.Outputs[i].Index] = true
		}
	}

	// Deterministic order: by output, then order index, then UUID — the
	// sequence the segment ids follow.
	sorted := append([]models.LEDMapping(nil), mappings...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Output != sorted[j].Output {
			return sorted[i].Output < sorted[j].Output
		}
		if sorted[i].OrderIndex != sorted[j].OrderIndex {
			return sorted[i].OrderIndex < sorted[j].OrderIndex
		}
		return sorted[i].MappingUUID < sorted[j].MappingUUID
	})

	// A stored id is reusable only when exactly one mapping in the plan
	// holds it (two mappings sharing an id means an out-of-band edit).
	claimed := map[int]int{} // id -> count
	for i := range sorted {
		if sorted[i].WLEDSegment >= 0 {
			claimed[sorted[i].WLEDSegment]++
		}
	}

	plan := &ProvisionPlan{Segments: []ProvisionedSegment{}}
	nextID := 0
	maxEnd := 0
	for i := range sorted {
		m := &sorted[i]
		if !addressable[m.Output] {
			plan.Skipped++
			continue
		}
		out, ok := info.DeclaredOutput(m.Output)
		if !ok || out.PixelLen <= 0 {
			plan.Skipped++
			continue
		}
		// 1-based local (the wizard's space) → 0-based global, clamped to
		// the output's declared span — identifyRange's exact math.
		start := out.PixelStart + m.PixelStart - 1
		stop := out.PixelStart + m.PixelEnd - 1
		if start < out.PixelStart {
			start = out.PixelStart
		}
		if stop > out.PixelStart+out.PixelLen-1 {
			stop = out.PixelStart + out.PixelLen - 1
		}
		if stop < start {
			stop = start
		}

		id := -1
		if m.WLEDSegment >= 0 && claimed[m.WLEDSegment] == 1 {
			id = m.WLEDSegment
		}
		if id < 0 {
			// The next free id: skip over any stored ids already placed.
			for segIDTaken(plan, nextID) {
				nextID++
			}
			id = nextID
			nextID++
		}

		name := names[m.BelongsToContainer]
		if name == "" {
			name = m.BelongsToContainer
		}
		plan.Segments = append(plan.Segments, ProvisionedSegment{
			ID:       id,
			Output:   m.Output,
			Start:    start,
			Stop:     stop,
			Name:     name,
			Mapping:  m.MappingUUID,
			ReusedID: m.WLEDSegment == id && m.WLEDSegment >= 0,
		})
		if stop+1 > maxEnd {
			maxEnd = stop + 1
		}
	}

	// The buffer must cover the farthest placed pixel (extend, never shrink).
	if count, _ := cfgBufferCount(cfg); maxEnd > count {
		cfg["leds"] = ensureLedObject(cfg)
		leds := cfg["leds"].(map[string]any)
		leds["count"] = float64(maxEnd) // the cfg world is float64 (JSON)
	}
	plan.BufferCount = bufferCount(cfg)

	// The segment array is superseded in full (possibly emptied).
	segs := make([]any, 0, len(plan.Segments))
	for _, s := range plan.Segments {
		segs = append(segs, map[string]any{
			"id":    float64(s.ID),
			"start": float64(s.Start),
			"stop":  float64(s.Stop),
			"out":   float64(s.Output),
			"nm":    s.Name,
			"on":    false,
			"fx":    0, // Solid — the resting state; nothing plays after a provision
			"col":   []any{zeroCol(3)},
		})
	}
	cfg["seg"] = segs

	body, err := json.Marshal(cfg)
	if err != nil {
		return nil, fmt.Errorf("encode updated cfg: %w", err)
	}
	if err := postJSON(ctx, httpClient, baseURL+"/json/cfg", body); err != nil {
		return nil, fmt.Errorf("write /json/cfg to %s: %w", baseURL, err)
	}

	// The cfg save re-inits the device: the fresh segment set lands in the
	// live state, possibly still carrying the previous frame. Drive it to
	// the neutral resting state so a provision never leaves a strip lit.
	if err := resetNeutralRaw(ctx, httpClient, baseURL, 0); err != nil {
		// The layout IS saved; a failed resting-state write is reported so
		// the caller can say "provisioned (the resting state write failed)"
		// rather than "provisioned".
		return plan, fmt.Errorf("layout written to %s, but the neutral resting state failed: %w", baseURL, err)
	}
	return plan, nil
}

// segIDTaken reports whether the plan already places a segment with id.
func segIDTaken(plan *ProvisionPlan, id int) bool {
	for i := range plan.Segments {
		if plan.Segments[i].ID == id {
			return true
		}
	}
	return false
}

// cfgBufferCount returns the cfg's pixel buffer size (0 when absent).
func cfgBufferCount(cfg map[string]any) (int, bool) {
	if leds, ok := cfg["leds"].(map[string]any); ok {
		if count, ok := leds["count"].(float64); ok {
			return int(count), true
		}
	}
	return 0, false
}

// ensureLedObject returns the cfg's "leds" object, creating it if absent.
func ensureLedObject(cfg map[string]any) map[string]any {
	if leds, ok := cfg["leds"].(map[string]any); ok {
		return leds
	}
	leds := map[string]any{}
	cfg["leds"] = leds
	return leds
}

// bufferCount is cfgBufferCount with the bool dropped.
func bufferCount(cfg map[string]any) int {
	n, _ := cfgBufferCount(cfg)
	return n
}

// resetNeutralRaw drives the box to the neutral resting state over plain
// HTTP (the 78 takeover shape without a manager client): master on at full
// brightness, solid black, every live segment disabled. neutralFx 0 = Solid.
func resetNeutralRaw(ctx context.Context, httpClient *http.Client, baseURL string, neutralFx int) error {
	state, err := readStateRaw(ctx, httpClient, baseURL)
	if err != nil {
		return fmt.Errorf("read /json/state from %s: %w", baseURL, err)
	}
	payload := neutralPayload(state, neutralFx)
	return postState(ctx, httpClient, baseURL, payload)
}
