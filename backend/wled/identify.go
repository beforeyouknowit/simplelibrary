// Package wled — identify.go: the user-initiated "identify" test animation.
//
// When a controller has several outputs (or the user is simply unsure which
// physical strip plugs where), the UI offers an Identify button — one for the
// whole device, one per declared output, and (in the LED wizard) one for an
// explicit pixel range. The run animates a TEMPORARY segment — the user's
// own WLED segments are never written — with the CONFIGURED effect (default
// "Running": a moving band in the identify hue, which animates on its own,
// so the run loop only liveness-pings the master switch — the vendor build
// silently ignores it, and a dead write still ends the run): the hue is the
// button's random pick (its swatch echoes it, so the physical strip matches
// the button even across several). A build without the configured effect
// falls back to Solid + the single-hue brightness pulse (the previous look,
// kept because the vendor build honours segment brightness but drops
// palette fields).
//
// A run either plays for a fixed duration (the adopt modal) or HOLDS
// (duration <= 0; the LED wizard) until StopIdentify cancels it. Every exit
// — duration elapsed, cancel, or the handler's backstop — runs the same stop
// sequence on a FRESH context: fade the temp segment to black, return the box
// to the neutral resting state (the 78 takeover: the user's WLED effects are
// stopped, not resumed), and delete the temp segment.
//
// It runs over plain HTTP (no WebSocket, no manager registration), because it
// must also work on controllers SimpleLibrary has NOT adopted yet: the
// adopt-configuration modal offers it before the box exists in the database.
package wled

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

// identifyEffect is WLED's "Solid" effect — registration index 0 on every
// build (mainline and fork alike). It is the FALLBACK fx when the configured
// effect name resolves on neither the build's table nor the stock table; the
// run itself selects by name (IdentifyOptions.EffectName), because vendor
// builds reorder/rename the effect list.
const identifyEffect = 0

// identifyPulseBris is the brightness band the SOLID-FALLBACK pulse
// alternates between (the previous look, re-driven by segment brightness:
// the vendor build honours it but drops palette fields). Self-animating
// effects (the default "Running") don't use it.
var identifyPulseBris = [2]int{255, 128}

// identifyPulsePeriod is half a pulse cycle (one 500 ms step = a 1 Hz
// pulse), and the liveness-ping period for self-animating effects. A
// package var so tests can shorten it.
var identifyPulsePeriod = 500 * time.Millisecond

// IdentifyOptions customises the identify run. Zero values are the defaults:
// the whole targeted span, the given hue at full brightness.
type IdentifyOptions struct {
	// Colour is the run's single hue (0xRRGGBB) — the button's random pick,
	// echoed by its swatch. Posted as the temp segment's colour.
	Colour int
	// PixelStart/PixelEnd are a 1-based sub-range WITHIN the targeted output
	// (the wizard's local space; the UI counts pixels from 1). Zero = no
	// sub-range → the whole output / device.
	PixelStart int
	PixelEnd   int
	// EffectName is the run's animation, resolved by name against the
	// build's effect table (vendor builds reorder/rename — a number would
	// select a different effect per hardware). Empty = "Solid".
	EffectName string
	// NeutralName is the resting effect the stop sequence assigns (empty =
	// "Solid"; "Solid" is index 0 on every build, so the fallback is safe).
	NeutralName string
	// Speed/Width are the effect's sx/ix parameters, posted when non-zero.
	Speed int
	Width int
}

// inFlightIdentify holds one in-flight identify run per controller address.
// A new run for the same address supersedes the old one: repeated [Identify]
// presses (or a range change mid-run) must not race — the older run's stop
// sequence would clobber the newer one.
var inFlightIdentify sync.Map // normalised URL (string) -> *identifyRun

// identifyRun wraps a cancel func in a comparable (pointer) value so the
// sync.Map can CompareAndDelete it.
type identifyRun struct {
	cancel context.CancelFunc
	done   chan struct{} // closed when the run fully returns (stop sequence included)
}

// supersedeWaitCap bounds how long a replacement run waits for a
// superseded run's cleanup to finish. The cleanup is already bounded by its
// own fresh context, so this is insurance against a wedged box, not a
// normal-path delay.
var supersedeWaitCap = 45 * time.Second

// SupersedeIdentify registers this run under key (the controller's
// normalised URL), cancelling any run already in flight for the same
// controller. done must be closed when the run fully returns (its stop
// sequence included). The returned cleanup removes the entry when this run
// finishes (only if it is still the current one — a newer run owns the
// entry then); the returned channel (nil when there was no previous run)
// is closed when the superseded run's cleanup completes, so a replacement
// can WaitSuperseded on it before creating its own temp segment.
func SupersedeIdentify(key string, cancel context.CancelFunc, done chan struct{}) (cleanup func(), superseded <-chan struct{}) {
	run := &identifyRun{cancel: cancel, done: done}
	if prev, ok := inFlightIdentify.Load(key); ok {
		p := prev.(*identifyRun)
		superseded = p.done
		p.cancel()
	}
	inFlightIdentify.Store(key, run)
	return func() { inFlightIdentify.CompareAndDelete(key, run) }, superseded
}

// WaitSuperseded blocks a replacement run until the superseded run's stop
// sequence (fade → neutral takeover → temp-segment delete) has completed,
// so the replacement's own temp segment is created only AFTER the neutral
// has already run and can no longer disable it. (The neutral disables every
// LIVE segment it reads — a replacement that created its segment while the
// superseded cleanup was still in flight would be killed by it: the new
// band flashes, the whole strip goes dark, and the run keeps "playing" on
// a disabled segment.) A cancelled ctx (a stop or a newer press won the
// race) returns immediately — the superseded run's cleanup still completes
// on its own fresh context and leaves the box neutral.
func WaitSuperseded(ctx context.Context, superseded <-chan struct{}) error {
	if superseded == nil {
		return nil
	}
	select {
	case <-superseded:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(supersedeWaitCap):
		return nil // a wedged cleanup: proceed; the replacement's own writes decide
	}
}

// StopIdentify cancels the in-flight identify run for the controller at the
// given (normalised) address, if any. The run's cancellation triggers its
// stop sequence (fade + neutral takeover + temp-segment deletion) on a fresh
// context — a cancelled context cannot carry the cleanup writes. Reports
// whether a run was actually in flight.
func StopIdentify(key string) bool {
	if prev, ok := inFlightIdentify.Load(key); ok {
		prev.(*identifyRun).cancel()
		return true
	}
	return false
}

// RunIdentify plays the identify animation on a controller: it creates a
// temporary segment spanning the target (whole device, one declared output,
// or a 1-based sub-range of that output) and pulses it in opts.Colour.
//
// The run ends when `duration` elapses — or, in hold mode (duration <= 0),
// when ctx is cancelled (a stop request, a superseder, or the handler's
// backstop). EVERY end runs the stop sequence (below), so the box always
// returns to its neutral resting state and the temp segment is always
// removed. The return is nil on a clean duration-elapsed end, the context
// error when the run was interrupted (its cleanup still ran), and a real
// error only when the run or its cleanup failed.
//
// outputIdx < 0 targets the whole device; outputIdx >= 0 targets one declared
// output (and, with opts.PixelStart/End, a sub-range of it).
//
// The caller is expected to run this in a goroutine on a context that
// outlives the HTTP request (the animation can outlive the request by
// minutes; the request returns 200 immediately).
func RunIdentify(ctx context.Context, httpClient *http.Client, baseURL string, info *OutputsInfo, outputIdx int, duration, fade time.Duration, opts IdentifyOptions) error {
	baseURL = strings.TrimSuffix(baseURL, "/")

	// Live state, read from /json/state (the bare state object on every
	// build — vendor included): the current segments give the next free id
	// and the whole-buffer span, and the stop sequence re-reads the same
	// endpoint for its neutral payload (which needs the channel counts).
	state, err := readStateRaw(ctx, httpClient, baseURL)
	if err != nil {
		return fmt.Errorf("read state from %s: %w", baseURL, err)
	}
	segs := stateSegs(state)

	// Resolve the effect NAMES against the build's own table. A build that
	// serves no table falls back to the stock one; an unresolvable name
	// falls back to the legacy index. (One fetch per run — runs are
	// user-initiated and infrequent.)
	table := StockEffects
	if t, err := FetchEffects(ctx, httpClient, baseURL); err != nil {
		log.Printf("WLED identify: effect table from %s unavailable: %v — using the stock table", baseURL, err)
	} else {
		table = t
	}
	effectName := strings.TrimSpace(opts.EffectName)
	if effectName == "" {
		effectName = "Solid"
	}
	neutralName := strings.TrimSpace(opts.NeutralName)
	if neutralName == "" {
		neutralName = "Solid"
	}
	fxIdx := IndexOfOr(table, effectName, identifyEffect)
	neutralFx := IndexOfOr(table, neutralName, 0)

	start, stop, err := identifyRange(info, segs, outputIdx, opts)
	if err != nil {
		return err
	}
	tempID := nextSegmentID(segs)

	// A segment only shines through the master switch.
	if err := postState(ctx, httpClient, baseURL, map[string]any{"on": true}); err != nil {
		return fmt.Errorf("power on the master switch of %s: %w", baseURL, err)
	}

	// Create the temp segment — ONE full-list write: every live
	// segment verbatim + the new one. Its span is in the device's flat pixel
	// space (0-based, inclusive); where the build routes segments per output
	// the "out" key pins it to the targeted one, and where it doesn't the
	// span alone addresses the right pixels (a legacy build ignores "out").
	// The name tag is the check-in reconciliation's ownership marker: a box
	// left mid-run by a server restart gets settled and cleaned when it next
	// checks in.
	create := map[string]any{
		"id":    tempID,
		"name":  slIdentifySegmentName,
		"start": start,
		"stop":  stop,
		"len":   stop - start + 1,
		"on":    true,
		"bri":   255,
		"fx":    fxIdx,
		"col":   []any{hueRGB(opts.Colour)},
	}
	if opts.Speed > 0 {
		create["sx"] = opts.Speed
	}
	if opts.Width > 0 {
		create["ix"] = opts.Width
	}
	if outputIdx >= 0 && info != nil && info.SegmentOutSupported {
		create["out"] = outputIdx
	}
	if err := postFullSegList(ctx, httpClient, baseURL, func(existing []map[string]any) []map[string]any {
		return append(append([]map[string]any(nil), existing...), create)
	}); err != nil {
		return fmt.Errorf("create the identify segment on %s: %w", baseURL, err)
	}

	// The wait loop. Self-animating effects (the default "Running") move on
	// their own: the loop only liveness-pings the MASTER switch — a no-op the
	// build silently ignores (vendor and official alike) whose FAILED write
	// still ends the run and fires the stop sequence. The Solid fallback
	// instead drives its brightness pulse here (the previous look).
	deadline := time.Time{}
	if duration > 0 {
		deadline = time.Now().Add(duration)
	}
	pulsing := fxIdx == identifyEffect
	phase := 1 // the create frame was already at full brightness
	var pulseErr error
	for {
		if !deadline.IsZero() && time.Now().After(deadline) { //nolint:staticcheck // deadline check must stay in-loop (time advances each iteration)
			break
		}
		if pulsing {
			phase = 1 - phase
			// Full-list patch: a bare-object seg write applies at the MASTER
			// level on vendor builds (the whole strip pulsing); the patch
			// targets the temp segment alone, inside one full-list write.
			if pulseErr = patchTempSegment(ctx, httpClient, baseURL, tempID, slIdentifySegmentName,
				map[string]any{"on": true, "bri": identifyPulseBris[phase]}); pulseErr != nil {
				break
			}
		} else {
			// Self-animating effect: master liveness ping only (ignored).
			if pulseErr = postState(ctx, httpClient, baseURL, map[string]any{"on": true}); pulseErr != nil {
				break
			}
		}
		if !sleepCtx(ctx, identifyPulsePeriod) {
			break // cancelled: a stop request, a superseder, or the backstop
		}
	}

	// The stop sequence always runs, on a fresh context.
	stopErr := finishIdentify(httpClient, baseURL, tempID, fade, neutralFx)
	if pulseErr != nil {
		if errors.Is(pulseErr, ctx.Err()) && stopErr == nil {
			// The write was torn down by the run's own cancellation (a stop
			// request, a superseder, or the backstop) and the cleanup
			// completed: report the interruption, not a failure.
			return ctx.Err()
		}
		if stopErr != nil {
			return fmt.Errorf("identify run on %s: %w (stop sequence: %v)", baseURL, pulseErr, stopErr)
		}
		return pulseErr
	}
	if ctx.Err() != nil {
		// Interrupted between writes, cleanup completed: same as above.
		return ctx.Err()
	}
	return stopErr
}

// slIdentifySegmentName / slConfirmSegmentName tag the temp segments these
// flows create — the check-in reconciliation (ReconcileOnCheckin) deletes
// any it finds still on a box (a run the server died mid-way leaves).
const (
	slIdentifySegmentName = slSegmentNamePrefix + "identify"
	slConfirmSegmentName  = slSegmentNamePrefix + "confirm"
)

// postFullSegList is the raw-HTTP counterpart of the client's
// sendFullSegStates: read the box's live segment list, carry it
// verbatim, apply the mutation, and write the WHOLE list in one state
// write. A seg array REPLACES the box's segment list (official WLED's
// documented behaviour) and makes vendor builds re-merge their saved config
// (the flap) — so a partial list is never posted from any SL path.
func postFullSegList(ctx context.Context, httpClient *http.Client, baseURL string, mutate func(existing []map[string]any) []map[string]any) error {
	state, err := readStateRaw(ctx, httpClient, baseURL)
	if err != nil {
		return fmt.Errorf("read the live segment list: %w", err)
	}
	return postState(ctx, httpClient, baseURL, map[string]any{"seg": mutate(stateSegs(state))})
}

// patchTempSegment applies the patch fields to ONE temp segment inside a
// full-list write, re-locating it in the live list: by its posted id first,
// then by the SL name tag (a box that reassigns ids keeps the name on builds
// that report names). A temp that is no longer live at all (deleted from
// under us) leaves the list unchanged — a no-op write that mirrors the
// vendor build's ignored-write behaviour, so a run whose segment vanished
// simply plays out harmlessly to its deadline instead of erroring.
func patchTempSegment(ctx context.Context, httpClient *http.Client, baseURL string, id int, name string, patch map[string]any) error {
	return postFullSegList(ctx, httpClient, baseURL, func(existing []map[string]any) []map[string]any {
		for _, seg := range existing {
			if segIDOf(seg) == id {
				for k, v := range patch {
					seg[k] = v
				}
				return existing
			}
		}
		for _, seg := range existing {
			if n, _ := seg["name"].(string); n == name {
				for k, v := range patch {
					seg[k] = v
				}
				return existing
			}
		}
		return existing
	})
}

// isSlTempSegment reports whether a live segment is one of the run's temp
// segments (by posted id or by the SL name tag — the id is not trusted
// across builds that reassign it).
func isSlTempSegment(seg map[string]any, ids map[int]bool, name string) bool {
	if ids[segIDOf(seg)] {
		return true
	}
	n, _ := seg["name"].(string)
	return n == name
}

// finishIdentify is the single-segment convenience form of finishRun.
func finishIdentify(httpClient *http.Client, baseURL string, tempID int, fade time.Duration, neutralFx int) error {
	return finishRun(httpClient, baseURL, []int{tempID}, slIdentifySegmentName, fade, neutralFx)
}

// finishRun runs the temp-segment stop sequence on a FRESH context (the
// caller's may already be cancelled — it cannot carry the cleanup writes):
//
//  1. fade the temp segments to black over `fade` (one state write per step,
//     all of them in the same object),
//  2. neutralise every live segment (the 78 takeover — read-back verified
//     and retried, because a concurrently open WLED web UI re-asserts its
//     own model and can clobber a single write),
//  3. delete the temp segments (a zero-length write removes each on every
//     build — bench-verified on the vendor fork).
func finishRun(httpClient *http.Client, baseURL string, tempIDs []int, tempName string, fade time.Duration, neutralFx int) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	idSet := make(map[int]bool, len(tempIDs))
	for _, id := range tempIDs {
		idSet[id] = true
	}

	// 1. Graceful fade of the temp segments — one FULL-LIST write per step:
	// the temp segments get the fading brightness, every other
	// segment rides along verbatim.
	const steps = 5
	for step := 0; step < steps; step++ {
		bri := (steps - 1 - step) * 255 / (steps - 1)
		if len(tempIDs) > 0 {
			if err := postFullSegList(ctx, httpClient, baseURL, func(existing []map[string]any) []map[string]any {
				for _, seg := range existing {
					if isSlTempSegment(seg, idSet, tempName) {
						seg["on"] = true
						seg["bri"] = bri
					}
				}
				return existing
			}); err != nil {
				return fmt.Errorf("fade the temp segments: %w", err)
			}
		}
		if !sleepCtx(ctx, fade/time.Duration(steps)) {
			return ctx.Err()
		}
	}

	// 2. Neutral takeover of every live segment (the user's own WLED layout
	//    included — its effects stop, the box rests dark).
	confirmed := false
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 && !sleepCtx(ctx, 300*time.Millisecond) {
			return ctx.Err()
		}
		state, err := readStateRaw(ctx, httpClient, baseURL)
		if err != nil {
			return fmt.Errorf("re-read state for the neutral reset: %w", err)
		}
		if err := postState(ctx, httpClient, baseURL, neutralPayload(state, neutralFx)); err != nil {
			return fmt.Errorf("write the neutral reset: %w", err)
		}
		verified, err := readStateRaw(ctx, httpClient, baseURL)
		if err != nil {
			return fmt.Errorf("verify the neutral reset: %w", err)
		}
		if allSegsDisabled(verified) {
			confirmed = true
			break
		}
	}
	if !confirmed {
		return fmt.Errorf("neutral reset not confirmed (a segment is still enabled)")
	}

	// 3. Delete the temp segments (the neutral already darkened them) — a
	// zero-length entry for each INSIDE the full list, so the deletion cannot
	// drop a segment it does not enumerate (the clobber fix).
	if len(tempIDs) > 0 {
		if err := postFullSegList(ctx, httpClient, baseURL, func(existing []map[string]any) []map[string]any {
			out := make([]map[string]any, 0, len(existing))
			for _, seg := range existing {
				if isSlTempSegment(seg, idSet, tempName) {
					out = append(out, map[string]any{"id": segIDOf(seg), "start": 0, "stop": 0, "len": 0, "on": false})
				} else {
					out = append(out, seg)
				}
			}
			return out
		}); err != nil {
			return fmt.Errorf("delete the temp segments: %w", err)
		}
	}
	return nil
}

// confirmStepPeriod is one frame of the confirmation animation: the sparkle
// toggle period, and 1/5 of it per fade step (a 250 ms fade). A package var
// so tests can shorten the run.
var confirmStepPeriod = 250 * time.Millisecond

// confirmationGreen / confirmationWhite are the sparkle's two colours (the
// previous master-scoped implementation's palette, kept as the look).
const (
	confirmationGreen = 0x00FF00
	confirmationWhite = 0xFFFFFF
)

// RunConfirmation plays the checkout/return confirmation animation — a
// green fade-in, a white sparkle, a fade-out — on a TEMPORARY segment
// spanning the target range: the same vendor-proof lifecycle as RunIdentify
// (the user's own WLED segments are never written; the stop sequence fades,
// takes the box back to the neutral resting state, and deletes the temp
// segment). The previous implementation wrote MASTER colour frames, so a box
// with a slice of mappings blinked the WHOLE strip.
//
// outputIdx < 0 targets the whole device; outputIdx >= 0 targets one
// declared output (and, with opts.PixelStart/End, a 1-based sub-range of it
// — the mapping's range, re-based by runConfirmationAnimation). opts.Colour
// is unused (the confirmation palette is fixed); opts.NeutralName selects
// the resting effect (empty = "Solid").
func RunConfirmation(ctx context.Context, httpClient *http.Client, baseURL string, info *OutputsInfo, outputIdx int, opts IdentifyOptions) error {
	baseURL = strings.TrimSuffix(baseURL, "/")

	state, err := readStateRaw(ctx, httpClient, baseURL)
	if err != nil {
		return fmt.Errorf("read state from %s: %w", baseURL, err)
	}
	segs := stateSegs(state)

	neutralName := strings.TrimSpace(opts.NeutralName)
	if neutralName == "" {
		neutralName = "Solid"
	}
	table := StockEffects
	if t, err := FetchEffects(ctx, httpClient, baseURL); err != nil {
		log.Printf("WLED confirmation: effect table from %s unavailable: %v — using the stock table", baseURL, err)
	} else {
		table = t
	}
	neutralFx := IndexOfOr(table, neutralName, 0)

	start, stop, err := identifyRange(info, segs, outputIdx, opts)
	if err != nil {
		return err
	}
	tempID := nextSegmentID(segs)

	// A segment only shines through the master switch.
	if err := postState(ctx, httpClient, baseURL, map[string]any{"on": true}); err != nil {
		return fmt.Errorf("power on the master switch of %s: %w", baseURL, err)
	}

	// Create the temp segment dark: the fade-in below ramps it in — ONE
	// full-list write, tagged for the check-in reconciliation.
	create := map[string]any{
		"id":    tempID,
		"name":  slConfirmSegmentName,
		"start": start,
		"stop":  stop,
		"len":   stop - start + 1,
		"on":    true,
		"bri":   0,
		"fx":    identifyEffect,
		"col":   []any{hueRGB(confirmationGreen)},
	}
	if outputIdx >= 0 && info != nil && info.SegmentOutSupported {
		create["out"] = outputIdx
	}
	if err := postFullSegList(ctx, httpClient, baseURL, func(existing []map[string]any) []map[string]any {
		return append(append([]map[string]any(nil), existing...), create)
	}); err != nil {
		return fmt.Errorf("create the confirmation segment on %s: %w", baseURL, err)
	}

	// The animation body: fade in, sparkle, fade out. Every frame is a
	// full-list patch of the ONE temp segment — the old bare
	// object seg writes applied at the master level on vendor builds.
	animErr := func() error {
		const fadeSteps = 5
		for step := 1; step <= fadeSteps; step++ {
			if err := patchTempSegment(ctx, httpClient, baseURL, tempID, slConfirmSegmentName,
				map[string]any{"on": true, "bri": step * 255 / fadeSteps}); err != nil {
				return err
			}
			if !sleepCtx(ctx, confirmStepPeriod/time.Duration(fadeSteps)) {
				return ctx.Err()
			}
		}
		for i := 0; i < 5; i++ {
			col := confirmationGreen
			if i%2 == 1 {
				col = confirmationWhite
			}
			if err := patchTempSegment(ctx, httpClient, baseURL, tempID, slConfirmSegmentName,
				map[string]any{"on": true, "col": []any{hueRGB(col)}}); err != nil {
				return err
			}
			if !sleepCtx(ctx, confirmStepPeriod) {
				return ctx.Err()
			}
		}
		for step := fadeSteps; step >= 1; step-- {
			if err := patchTempSegment(ctx, httpClient, baseURL, tempID, slConfirmSegmentName,
				map[string]any{"on": true, "bri": step * 255 / fadeSteps}); err != nil {
				return err
			}
			if !sleepCtx(ctx, confirmStepPeriod/time.Duration(fadeSteps)) {
				return ctx.Err()
			}
		}
		return nil
	}()

	// The stop sequence always runs, on a fresh context (the segment ends
	// dark from the fade-out, so the run passes zero fade — the neutral
	// takeover and the temp deletion still run).
	finishErr := finishRun(httpClient, baseURL, []int{tempID}, slConfirmSegmentName, 0, neutralFx)
	if animErr != nil {
		if errors.Is(animErr, ctx.Err()) && finishErr == nil {
			return ctx.Err()
		}
		if finishErr != nil {
			return fmt.Errorf("confirmation run on %s: %w (stop sequence: %v)", baseURL, animErr, finishErr)
		}
		return animErr
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return finishErr
}

// identifyRange computes the temp segment's span (0-based, inclusive) for
// the run's target: the whole device, one declared output, or an explicit
// 1-based sub-range within that output.
func identifyRange(info *OutputsInfo, segs []map[string]any, outputIdx int, opts IdentifyOptions) (int, int, error) {
	wholeEnd := -1
	if info != nil && info.PixelCount >= 1 {
		wholeEnd = info.PixelCount - 1
	}
	if wholeEnd < 0 {
		// No declared pixel count: derive the buffer's far end from the live
		// segments (their spans are in the same flat pixel space).
		for _, seg := range segs {
			s, _ := seg["start"].(float64)
			l, _ := seg["len"].(float64)
			st, _ := seg["stop"].(float64)
			end := int(s)
			if l > 0 && int(s)+int(l)-1 > end {
				end = int(s) + int(l) - 1
			}
			if int(st) > end {
				end = int(st)
			}
			if end > wholeEnd {
				wholeEnd = end
			}
		}
	}
	if wholeEnd < 0 {
		wholeEnd = 0
	}

	if outputIdx < 0 {
		return 0, wholeEnd, nil
	}
	if info == nil {
		return 0, 0, fmt.Errorf("no output information available for output %d", outputIdx)
	}
	out, ok := info.DeclaredOutput(outputIdx)
	if !ok {
		return 0, 0, fmt.Errorf("output %d is not declared on this controller (it declares %d output(s))", outputIdx, len(info.Outputs))
	}
	if out.PixelLen <= 0 {
		return 0, 0, fmt.Errorf("output %d declares no pixels", outputIdx)
	}

	start := out.PixelStart
	stop := out.PixelStart + out.PixelLen - 1
	if opts.PixelStart > 0 || opts.PixelEnd > 0 {
		// The UI's 1-based local space → device pixels, clamped to the
		// output's declared span.
		ps := opts.PixelStart
		if ps < 1 {
			ps = 1
		}
		pe := opts.PixelEnd
		if pe < 1 {
			pe = 1
		}
		start = out.PixelStart + ps - 1
		stop = out.PixelStart + pe - 1
		if start < out.PixelStart {
			start = out.PixelStart
		}
		if stop > out.PixelStart+out.PixelLen-1 {
			stop = out.PixelStart + out.PixelLen - 1
		}
	}
	if stop < start {
		stop = start
	}
	return start, stop, nil
}

// nextSegmentID is one past the highest live segment id — WLED assigns ids
// in order, so this is the next id a new segment will receive (and a
// higher-id segment renders above the live ones on overlapping pixels).
func nextSegmentID(segs []map[string]any) int {
	id := -1
	for _, seg := range segs {
		if v, ok := seg["id"].(float64); ok && int(v) > id {
			id = int(v)
		}
	}
	return id + 1
}

// readStateRaw reads the box's live state (/json/state) as a raw map. The
// identify needs segment lists and channel counts verbatim; the typed state
// model predates multi-channel strips and would lose both.
func readStateRaw(ctx context.Context, httpClient *http.Client, baseURL string) (map[string]any, error) {
	body, err := getJSON(ctx, httpClient, baseURL+"/json/state")
	if err != nil {
		return nil, err
	}
	var state map[string]any
	if err := json.Unmarshal(body, &state); err != nil {
		return nil, err
	}
	return state, nil
}

// stateSegs extracts the live segment objects from a raw state document.
func stateSegs(state map[string]any) []map[string]any {
	raw, _ := state["seg"].([]any)
	segs := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		if m, ok := r.(map[string]any); ok {
			segs = append(segs, m)
		}
	}
	return segs
}

// allSegsDisabled reports whether every segment in a raw state is disabled —
// the neutral reset's read-back confirmation.
func allSegsDisabled(state map[string]any) bool {
	for _, seg := range stateSegs(state) {
		if on, _ := seg["on"].(bool); on {
			return false
		}
	}
	return true
}

// hueRGB splits a 0xRRGGBB colour int into the WLED colour-array channels.
// A three-channel array is enough on every build: WLED zero-extends short
// arrays to the segment's channel count.
func hueRGB(c int) []int {
	return []int{(c >> 16) & 0xFF, (c >> 8) & 0xFF, c & 0xFF}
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
	defer resp.Body.Close() //nolint:errcheck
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
