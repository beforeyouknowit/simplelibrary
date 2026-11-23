// Package wled — identify.go: the user-initiated "identify" test animation.
//
// When a controller has several outputs (or the user is simply unsure which
// physical strip plugs where), the UI offers an Identify button — one for the
// whole device and one per declared output. The animation is a rainbow wave
// on the targeted segments, then a brightness fade to black.
//
// It runs over plain HTTP (no WebSocket, no manager registration), because it
// must also work on controllers SimpleLibrary has NOT adopted yet: the
// adopt-configuration modal offers it before the box exists in the database.
package wled

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// identifyEffect is WLED's "Rainbow - moving" effect: the classic rainbow
// wave, stable across firmware eras (and their forks).
const identifyEffect = 5

// IdentifyOptions customises the identify animation. Zero values keep the
// classic behaviour: the Rainbow wave at full brightness.
type IdentifyOptions struct {
	// EffectName is a WLED effect name from the controller's live /json
	// table (e.g. "Rainbow"). Resolved case-insensitively to its
	// registration index (array position == effect id on every build); an
	// empty or unresolvable name falls back to identifyEffect.
	EffectName string
	// C1/C2 are 0xRRGGBB colour ints of a two-stop palette (c1 → c2). Both
	// are set together by the caller (a hue at full brightness + the same
	// hue at half brightness = the two-brightness-band look); when either
	// is zero the effect's own palette is used instead.
	C1 int
	C2 int
	// Palette is the WLED palette index paired with C1/C2 (2 = "Fixed",
	// the built-in two-stop c1→c2 palette). Ignored unless both colours are
	// set.
	Palette int
}

// inFlightIdentify holds one in-flight identify run per controller address.
// A new run for the same address supersedes the old one: repeated [Identify]
// presses must not race, because the older run's end-of-wave fade would
// switch off the newer run's animation partway through.
var inFlightIdentify sync.Map // normalised URL (string) -> *identifyRun

// identifyRun wraps a cancel func in a comparable (pointer) value so the
// sync.Map can CompareAndDelete it.
type identifyRun struct {
	cancel context.CancelFunc
}

// SupersedeIdentify registers this run under key (the controller's
// normalised URL), cancelling any run already in flight for the same
// controller. The returned cleanup removes the entry when this run finishes
// (only if it is still the current one — a newer run owns the entry then).
func SupersedeIdentify(key string, cancel context.CancelFunc) (cleanup func()) {
	run := &identifyRun{cancel: cancel}
	if prev, ok := inFlightIdentify.Load(key); ok {
		prev.(*identifyRun).cancel()
	}
	inFlightIdentify.Store(key, run)
	return func() { inFlightIdentify.CompareAndDelete(key, run) }
}

// RunIdentify plays the identify animation on a controller: a wave effect on
// the targeted segments for `duration`, then a brightness fade to black over
// `fade`.
//
// outputIdx < 0 targets every segment (the whole device). outputIdx >= 0
// targets one declared output: on builds whose live segments carry an "out"
// key the segment filter is exact; on builds without per-segment routing it
// falls back to the output's declared pixel range (every segment whose span
// overlaps that range), which addresses correctly on flat pixel buffers.
//
// The wave effect is identifyEffect (the Rainbow wave) unless opts.EffectName
// names one of the controller's live effects (resolved against the /json
// table in the same response the segments come from); opts.C1/C2/Palette add
// a two-stop "Fixed" palette on top (the two-brightness-band identify look).
//
// The caller is expected to run this in a goroutine on a context that outlives
// the HTTP request (the animation is 15 s + fade; the request returns 200
// immediately). A cancelled context aborts mid-sequence.
func RunIdentify(ctx context.Context, httpClient *http.Client, baseURL string, info *WLEDOutputsInfo, outputIdx int, duration, fade time.Duration, opts IdentifyOptions) error {
	baseURL = strings.TrimSuffix(baseURL, "/")

	stateResp, err := getJSON(ctx, httpClient, baseURL+"/json")
	if err != nil {
		return fmt.Errorf("read state from %s: %w", baseURL, err)
	}
	var doc struct {
		State struct {
			Seg []map[string]any `json:"seg"`
		} `json:"state"`
		// WLED serves its effect name table here, in registration order —
		// array position == effect id, so a name can be resolved to its
		// index without a second round-trip.
		Effects []string `json:"effects"`
	}
	if err := json.Unmarshal(stateResp, &doc); err != nil {
		return fmt.Errorf("decode state from %s: %w", baseURL, err)
	}

	fx := identifyEffect
	if opts.EffectName != "" {
		if i, ok := resolveEffectIndex(doc.Effects, opts.EffectName); ok {
			fx = i
		}
	}

	targets := identifySegmentIDs(doc.State.Seg, info, outputIdx)
	if len(targets) == 0 {
		if outputIdx < 0 {
			return fmt.Errorf("controller %s reports no segments", baseURL)
		}
		return fmt.Errorf("no segments matched output %d on %s — check the strip is plugged in and the output is declared", outputIdx, baseURL)
	}

	// A segment only shines through the master switch.
	postState(ctx, httpClient, baseURL, map[string]any{"on": true})

	for _, id := range targets {
		seg := map[string]any{"id": id, "on": true, "bri": 255, "fx": fx, "sp": 128, "i": 255}
		if opts.C1 != 0 && opts.C2 != 0 {
			// Two-stop palette (WLED "Fixed" = c1 → c2): the wave walks the
			// two bands of the same hue, so every pixel reads as that hue.
			seg["c1"] = opts.C1
			seg["c2"] = opts.C2
			seg["pl"] = opts.Palette
		}
		if err := postState(ctx, httpClient, baseURL, map[string]any{"seg": seg}); err != nil {
			return fmt.Errorf("start identify on segment %d: %w", id, err)
		}
	}

	if !sleepCtx(ctx, duration) {
		return ctx.Err()
	}

	// Fade to black: brightness steps down over `fade`, then the segments
	// switch off.
	const steps = 5
	for step := 0; step < steps; step++ {
		bri := uint8((steps - 1 - step) * 255 / (steps - 1))
		for _, id := range targets {
			if err := postState(ctx, httpClient, baseURL, map[string]any{"seg": map[string]any{"id": id, "bri": bri}}); err != nil {
				return fmt.Errorf("fade segment %d: %w", id, err)
			}
		}
		if !sleepCtx(ctx, fade/time.Duration(steps)) {
			return ctx.Err()
		}
	}
	for _, id := range targets {
		if err := postState(ctx, httpClient, baseURL, map[string]any{"seg": map[string]any{"id": id, "on": false, "bri": 0, "fx": 0}}); err != nil {
			return fmt.Errorf("switch off segment %d: %w", id, err)
		}
	}
	return nil
}

// resolveEffectIndex maps a WLED effect NAME to its registration index from
// the /json effects table (array position == effect id on every build).
// Matching is case-insensitive (the UI passes "Rainbow"; firmware casing
// varies across eras); the first match wins.
func resolveEffectIndex(effects []string, name string) (int, bool) {
	name = strings.TrimSpace(name)
	if name == "" {
		return 0, false
	}
	for i, e := range effects {
		if strings.EqualFold(strings.TrimSpace(e), name) {
			return i, true
		}
	}
	return 0, false
}

// identifySegmentIDs picks the live segment ids the animation targets.
func identifySegmentIDs(segs []map[string]any, info *WLEDOutputsInfo, outputIdx int) []int {
	var ids []int
	for _, seg := range segs {
		id, _ := seg["id"].(float64)
		if outputIdx < 0 {
			ids = append(ids, int(id))
			continue
		}
		if info != nil && info.SegmentOutSupported {
			if f, ok := seg["out"].(float64); ok && int(f) == outputIdx {
				ids = append(ids, int(id))
			}
			continue
		}
		// No per-segment routing on this build: overlap the segment's pixel
		// span against the requested output's declared range.
		if info == nil {
			continue
		}
		declared, ok := info.DeclaredOutput(outputIdx)
		if !ok {
			continue
		}
		start, _ := seg["start"].(float64)
		length, _ := seg["len"].(float64)
		if length <= 0 {
			length = 1
		}
		outStart := float64(declared.PixelStart)
		outEnd := float64(declared.PixelStart + declared.PixelLen)
		if start+length > outStart && start < outEnd {
			ids = append(ids, int(id))
		}
	}
	return ids
}

// postState POSTs one state payload to the controller's /json/state endpoint.
func postState(ctx context.Context, httpClient *http.Client, baseURL string, state map[string]any) error {
	body, err := json.Marshal(state)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/json/state", strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s/json/state: status %d", baseURL, resp.StatusCode)
	}
	return nil
}

// sleepCtx waits `d` or until ctx is cancelled; reports whether the full wait
// elapsed.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}
