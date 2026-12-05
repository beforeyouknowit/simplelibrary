// Package wled — held.go: the segment-scoped held "highlight available"
// lights (the fit-suggestion and return-confirmation flows).
//
// A held highlight is a TEMPORARY WLED segment per coalesced span of the
// held containers' mapping ranges, pulsed at 5 Hz by SEGMENT brightness
// writes — the same vendor-proof temp-segment convention as the identify
// (identify.go) and the locate (runLocateAnimation): the user's own WLED
// segments and the master colour/brightness are never written, so a box
// with a slice of mappings never pulses the whole strip. The previous
// implementation pulsed the MASTER brightness in the held colour — the whole
// device blinked even when the lit containers mapped a corner of it.
//
// The registry (the manager's heldHighlights map) is the source of truth:
// every mutation (fire, release, backstop expiry) RE-SYNCS each affected
// controller to the registry — the device's held light becomes the coalesced
// union of the still-held containers' ranges on that controller. An empty
// set settles the box to the 78 neutral resting state (everything disabled,
// the box rests black) and removes the temp segments.
package wled

import (
	"context"
	"log"
	"sort"
	"sync"
	"time"
)

// heldSpan is one held range on one controller, in the device's flat 0-based
// pixel space (the identifyRange address space: a segment span addresses
// global pixels). start is the FIRST 0-based pixel; stop is the one-past-the-
// last 0-based pixel (EXCLUSIVE — vendor builds normalise a segment's len
// from start/stop, so posting start/stop/len that agree under both readings
// keeps the range unambiguous across builds). The user's 1-based mapping
// pixels [PixelStart..PixelEnd] become {start: PixelStart-1, stop: PixelEnd}.
// out is the routing key: the declared output index the span
// lies fully within, or -1 = no routing (the build's own flat addressing —
// the documented legacy fallback, and the only option where the build does
// not support the key).
type heldSpan struct {
	client *Client
	start  int
	stop   int
	out    int
}

// heldHighlight is one container's held "highlight available" light: the
// temporary segments it contributes to the registry (one per mapping at
// first; coalescing happens per controller at resync time).
type heldHighlight struct {
	spans []heldSpan
}

// heldPulse is one controller's held pulse (one per controller no matter how
// many held containers share it — the old per-container loops raced on the
// master brightness): the live temp segment ids it is pulsing, the colour
// they were created in (a shrink re-creation reuses it — the replace
// semantics make the last fire's colour the only live one), the pulse
// brightness ceiling (the configured global brightness), and the loop's stop
// channel. resync serialises resyncs for this controller — the registry
// snapshot is taken UNDER that lock (see resyncHeldClient) — so a release
// racing a fire cannot orphan a pulse. Guarded by the manager's hlMu (the ids /
// colour / maxBri / stop bookkeeping) — the pulse goroutine itself works on
// immutable snapshots of these, never the struct.
type heldPulse struct {
	client   *Client
	ids      []int
	colour   string
	maxBri   uint8
	stop     chan struct{}
	stopOnce sync.Once
	resync   sync.Mutex
}

// heldClientState is the target held state for one controller, computed from
// the registry: the (uncoalesced) union spans of every held highlight on it
// (empty = settle to neutral) and the colour / brightness ceiling to create
// and pulse new segments with.
type heldClientState struct {
	client *Client
	spans  []heldSpan
	colour string
	maxBri uint8
}

// coalesceSpans merges overlapping and adjacent spans into the minimum set of
// contiguous ranges: WLED's single start/stop expresses each merged span with
// one segment, so the held light needs one temp segment per merged span, not
// one per mapping. Spans only merge with spans of their own output route — a
// merged span must stay inside one declared output (the out key is single).
// Degenerate spans (stop < start) are dropped.
func coalesceSpans(in []heldSpan) []heldSpan {
	if len(in) == 0 {
		return nil
	}
	sorted := make([]heldSpan, len(in))
	copy(sorted, in)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].start != sorted[j].start {
			return sorted[i].start < sorted[j].start
		}
		return sorted[i].stop < sorted[j].stop
	})
	var out []heldSpan
	for _, s := range sorted {
		if s.stop < s.start {
			continue
		}
		if n := len(out); n > 0 {
			last := &out[n-1]
			if last.out == s.out && s.start <= last.stop+1 {
				if s.stop > last.stop {
					last.stop = s.stop
				}
				continue
			}
		}
		out = append(out, s)
	}
	return out
}

// resolveSpanRouting sets each span's output route from the controller's
// declared outputs: a span fully contained in one declared output is routed
// there (only where the build supports the out key — otherwise the spans
// keep flat addressing), and a span the report no longer contains (the
// layout drifted since the mapping was saved) degrades to flat too. A
// failure to read the report logs and degrades to flat: on single-strip
// boxes the flat span addresses the right pixels anyway.
func resolveSpanRouting(c *Client, spans []heldSpan) []heldSpan {
	if len(spans) == 0 {
		return spans
	}
	info, err := FetchOutputsInfo(context.Background(), c.httpClient, c.instance.URL)
	if err != nil {
		log.Printf("WLED held: hardware report from %s unavailable: %v — using flat pixel addressing", c.instance.Name, err)
	}
	for i := range spans {
		sp := &spans[i]
		sp.out = -1
		if info == nil || !info.SegmentOutSupported {
			continue
		}
		for j := range info.Outputs {
			out := &info.Outputs[j]
			if out.PixelLen <= 0 {
				continue
			}
			// stop is exclusive: the last covered pixel is stop-1, so the span
			// fits while stop <= PixelStart+PixelLen.
			if sp.start >= out.PixelStart && sp.stop <= out.PixelStart+out.PixelLen {
				sp.out = out.Index
				break
			}
		}
	}
	return spans
}

// heldPulseLowBri is the pulse's low brightness floor (a fixed value rather
// than a ratio of the ceiling — the 128↔64 half-brightness dip read as
// "barely breathing" on a bright strip; the 128↔20 dip gives the contrast
// that makes the held range obvious at a glance).
const heldPulseLowBri = 20

// heldPulsePeriod is one pulse half-cycle (100 ms → a 5 Hz pulse). A
// package var so tests can shorten it.
var heldPulsePeriod = 100 * time.Millisecond

// matchesHeldSegment reports whether a live segment (raw state entry) is one
// of this pulse's temporary segments, in order of trust: the ids Create
// HeldSegments posted (the common case), then the SL name tag (a box that
// reassigns ids still reports the name on builds that keep names), then the
// exact posted span (the vendor fork drops BOTH names and honours its own
// id high-water mark — start/stop is the one addressable fact it keeps).
func matchesHeldSegment(seg map[string]any, ids map[int]bool, spans []heldSpan) bool {
	if ids[segIDOf(seg)] {
		return true
	}
	if name, _ := seg["name"].(string); name == slHeldSegmentName {
		return true
	}
	start, okS := seg["start"].(float64)
	stop, okT := seg["stop"].(float64)
	if !okS || !okT {
		return false
	}
	for i := range spans {
		sp := &spans[i]
		if int(start) != sp.start || int(stop) != sp.stop {
			continue
		}
		if sp.out >= 0 {
			if out, _ := seg["out"].(float64); int(out) != sp.out {
				continue
			}
		}
		return true
	}
	return false
}

// pulseHeld runs the 5 Hz pulse for one controller's held temporary
// segments: the segment brightnesses alternate full (the configured global
// brightness) ↔ the low floor, every 100 ms — the same look as the old
// master-brightness pulse, but scoped to the held ranges. All parameters
// are immutable snapshots (the pulse never reads heldPulse fields, so the
// resync's bookkeeping updates cannot race it). It stops on the stop
// channel, or immediately on a failed write (a dead controller cannot
// pulse; the registry backstop still settles the state).
//
// Every tick is one FULL-LIST write: the tick reads the box's
// live segment list, re-locates its own segments in it (matchesHeldSegment —
// the ids posted at creation are not trusted across builds that reassign
// them), patches their brightness, and writes the whole list back verbatim.
// The old partial [ {id, bri} ] list was the vendor fork's flap trigger (it
// re-merged its saved config, dropping the user's segments from the WLED UI
// mid-pulse — the "brightness slider disappeared" bug).
func (m *Manager) pulseHeld(c *Client, ids []int, spans []heldSpan, maxBri uint8, stop <-chan struct{}) {
	idSet := make(map[int]bool, len(ids))
	for _, id := range ids {
		idSet[id] = true
	}
	full := true
	ticker := time.NewTicker(heldPulsePeriod)
	defer ticker.Stop()
	for {
		bri := maxBri
		if !full && maxBri > heldPulseLowBri {
			bri = heldPulseLowBri
		}
		state, err := c.getStateRaw()
		if err != nil {
			log.Printf("WLED held-highlight pulse stopped for %s: %v", c.instance.Name, err)
			return
		}
		live := stateSegs(state)
		matched := 0
		for _, seg := range live {
			if matchesHeldSegment(seg, idSet, spans) {
				seg["bri"] = bri
				matched++
			}
		}
		if matched == 0 {
			log.Printf("WLED held-highlight pulse stopped for %s: none of its segments are live on the box", c.instance.Name)
			return
		}
		if err := c.sendSegmentList(live); err != nil {
			log.Printf("WLED held-highlight pulse stopped for %s: %v", c.instance.Name, err)
			return
		}
		select {
		case <-stop:
			return
		case <-ticker.C:
			full = !full
		}
	}
}

// heldStateSnapshot snapshots the target held state for one controller from
// the registry: the raw (uncoalesced, un-routed) union spans of every held
// highlight on it (empty = nothing held) and the colour to create segments
// in (the registry entries of the last fire; a replace-semantics fire makes
// it single-coloured per client in practice, with the current pulse as
// fallback). The caller holds hlMu.
func (m *Manager) heldStateSnapshot(c *Client) heldClientState {
	s := heldClientState{client: c, maxBri: uint8(m.cfg.WLED.GlobalBrightness)}
	for uuid, h := range m.heldHighlights {
		for i := range h.spans {
			if h.spans[i].client != c {
				continue
			}
			s.spans = append(s.spans, h.spans[i])
			if s.colour == "" {
				if a, ok := m.activeHighlights[uuid]; ok {
					s.colour = a.ColorHex
				}
			}
		}
	}
	if s.colour == "" {
		if p, ok := m.heldPulses[c]; ok {
			s.colour = p.colour
		}
	}
	return s
}

// resyncHeldClient brings one controller's held light in line with the
// registry: it snapshots the registry for the client, resolves output
// routing, coalesces the union (overlapping/adjacent spans on the same
// route become one span), stops the live pulse, removes the old temporary
// segments, and then either settles the box to the 78 neutral resting state
// (nothing held — everything disabled, the box rests black) or recreates
// the temps for the (shrunk) union and restarts the pulse.
//
// EVERYTHING — the registry snapshot, the routing, and the device
// application — runs in one goroutine serialised by the controller's
// per-client resync lock, and the registry is read AFTER that lock is
// held: a release that lands between one resync's start and another's
// application would otherwise be overridden by a stale pre-lock snapshot
// (the fire snapshots its spans, the release deletes them and settles the
// box, and the fire then applies its stale snapshot, resurrecting a pulse
// whose registry entry no longer exists — nothing will ever stop it). The
// last resync to reach the lock therefore snapshots and applies exactly
// the state the registry finally describes.
//
// A failed device write is logged (the next resync self-heals — the registry
// already reflects the intent). The caller must not hold hlMu (the snapshot
// re-takes it) but may hold mu (a read lock — the clients map is read-only
// here).
func (m *Manager) resyncHeldClient(c *Client) {
	go func() {
		m.hlMu.Lock()
		p, ok := m.heldPulses[c]
		if !ok {
			p = &heldPulse{client: c, stop: make(chan struct{})}
			m.heldPulses[c] = p
		}
		m.hlMu.Unlock()
		// If the client was never held for (ok == false) there is nothing
		// live to stop or remove — fall through to the create/neutral below.

		p.resync.Lock()
		defer p.resync.Unlock()

		// Snapshot the registry under the serialization (see above) — never
		// trust an observation taken before the lock was held.
		m.hlMu.Lock()
		s := m.heldStateSnapshot(c)
		m.hlMu.Unlock()
		s.spans = coalesceSpans(resolveSpanRouting(c, s.spans))

		m.hlMu.Lock()
		p.stopOnce.Do(func() { close(p.stop) })
		oldIDs := append([]int(nil), p.ids...)
		p.ids = nil
		if s.colour != "" {
			p.colour = s.colour
		}
		p.maxBri = s.maxBri
		m.hlMu.Unlock()

		if len(s.spans) == 0 {
			// Nothing held on this controller: the 78 neutral takeover (the
			// user's own WLED effects stop, the box rests black) + the temp
			// segment removal.
			if err := c.ResetToNeutral(); err != nil {
				log.Printf("WLED held release: neutral reset on %s: %v", c.instance.Name, err)
			}
			if err := c.RemoveTempSegments(oldIDs); err != nil {
				log.Printf("WLED held release: temp segment removal on %s: %v", c.instance.Name, err)
			}
			return
		}

		if err := c.RemoveTempSegments(oldIDs); err != nil {
			log.Printf("WLED held resync: temp segment removal on %s: %v", c.instance.Name, err)
		}
		ids, err := c.CreateHeldSegments(s.spans, s.colour)
		if err != nil {
			log.Printf("WLED held resync: create on %s: %v", c.instance.Name, err)
			ids = nil
		}

		m.hlMu.Lock()
		p.stop = make(chan struct{})
		p.stopOnce = sync.Once{}
		p.ids = ids
		stopCh := p.stop
		m.hlMu.Unlock()
		if len(ids) > 0 {
			go m.pulseHeld(c, ids, s.spans, s.maxBri, stopCh)
		}
	}()
}

// StartHeldHighlights lights the LED strips of the given containers with a
// 5 Hz brightness pulse (full ↔ the low floor) in the
// given colour — the "highlight available" cue for the fit-suggestion and
// return-confirmation flows: the user is reading the modal and walking to
// the shelf, so the light stays on (pulsing) until explicitly released,
// instead of running a timed wave that expires while they decide.
//
// The light is SEGMENT-scoped: each controller gets a temp
// segment per coalesced span of the containers' mapping ranges, pulsed by
// segment brightness — the user's own WLED segments and the master
// colour/brightness are untouched, so a box with a slice of mappings never
// pulses the whole strip.
//
// It first releases any previously-held highlights (so re-firing with a
// newly-revealed chip set simply replaces the old set), then lights every
// container that has a mapping to a registered controller. Returns the
// subset of the requested UUIDs that were actually lit (the handler echoes
// this back so the client knows exactly which strips are on).
//
// heldKind is the flow context (suggestion | return — see the
// HeldContext* constants); it is stored on the registry entry so a canvas
// that re-seeds while the light is still on resolves the matching
// spine/strip colour. A blank or unknown kind is normalised to "return".
func (m *Manager) StartHeldHighlights(containerUUIDs []string, colorHex string, heldKind string) (lit []string) {
	if m.store == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()

	m.releaseHeldLocked(nil) // replace semantics

	seen := make(map[string]bool)
	affected := make(map[*Client]bool)
	for _, uuid := range containerUUIDs {
		if uuid == "" || seen[uuid] {
			continue
		}
		seen[uuid] = true

		mappings, err := m.store.ListLEDMappingsByContainer(context.Background(), uuid)
		if err != nil || len(mappings) == 0 {
			continue // no strip for this container — the chip still lists it
		}

		var spans []heldSpan
		for _, mapping := range mappings {
			client, ok := m.clients[mapping.ControllerUUID]
			if !ok {
				continue
			}
			// 1-based user pixels → the 0-based span: start = the first pixel,
			// stop = one past the last (exclusive). Without the -1 rebase the
			// held light misses the mapping's first pixel (and would overrun its
			// last by one on builds that honour the posted len).
			if mapping.PixelStart < 1 || mapping.PixelEnd < mapping.PixelStart {
				continue
			}
			spans = append(spans, heldSpan{client: client, start: mapping.PixelStart - 1, stop: mapping.PixelEnd, out: -1})
			affected[client] = true
		}
		if len(spans) == 0 {
			continue // mappings exist but no registered controller — cannot light
		}

		m.hlMu.Lock()
		m.heldHighlights[uuid] = &heldHighlight{spans: spans}
		ttl := HeldBackstop // snapshot: a test may mutate the package var; the backstop goroutine must read this
		now := time.Now()
		m.activeHighlights[uuid] = ActiveHighlight{
			ContainerUUID: uuid,
			Kind:          HighlightKindHeld,
			Context:       NormaliseHeldKind(heldKind),
			ColorHex:      colorHex,
			StartedAt:     now,
			ExpiresAt:     now.Add(ttl),
		}
		m.hlMu.Unlock()

		// Backstop: if the client never releases (tab closed, request
		// lost), the registry entry expires and the box settles (see the
		// prune in ActiveHighlights).
		go func() {
			time.Sleep(ttl)
			m.ReleaseHeldHighlights([]string{uuid})
		}()

		lit = append(lit, uuid)
	}

	// Make each affected controller's device state match the registry.
	for client := range affected {
		m.resyncHeldClient(client)
	}
	return lit
}

// releaseHeldLocked switches off held highlights for the given container
// UUIDs (all of them when nil/empty): it removes the registry entries, then
// re-syncs every affected controller to the (possibly shrunk) remaining
// held set — an empty set settles the box to the 78 neutral resting state
// (everything disabled, the box rests black) and removes the temp segments,
// a shrunk set rewrites the temps to the remaining union and keeps the pulse
// running. The callers hold mu (a read lock suffices — the clients map is
// read-only here) and must not hold hlMu. Idempotent.
func (m *Manager) releaseHeldLocked(containerUUIDs []string) (released []string) {
	if len(containerUUIDs) == 0 {
		m.hlMu.Lock()
		for uuid := range m.heldHighlights {
			containerUUIDs = append(containerUUIDs, uuid)
		}
		m.hlMu.Unlock()
	}

	seen := make(map[string]bool)
	affected := make(map[*Client]bool)
	for _, uuid := range containerUUIDs {
		if uuid == "" || seen[uuid] {
			continue
		}
		seen[uuid] = true

		m.hlMu.Lock()
		h, ok := m.heldHighlights[uuid]
		if ok {
			delete(m.heldHighlights, uuid)
		}
		if a, tracked := m.activeHighlights[uuid]; tracked && a.Kind == HighlightKindHeld {
			delete(m.activeHighlights, uuid)
		}
		m.hlMu.Unlock()
		if !ok {
			continue
		}
		for _, sp := range h.spans {
			affected[sp.client] = true
		}
		released = append(released, uuid)
	}

	// Re-sync AFTER the registry mutations: each resync recomputes its
	// controller's held light from the registry, so the boxes always end in
	// the state the registry describes.
	for c := range affected {
		m.resyncHeldClient(c)
	}
	return released
}

// ReleaseHeldHighlights is the public entry point for releaseHeldLocked: an
// empty/nil list releases ALL held highlights (the modal closed, or the
// placement/return resolved). Safe to call from the backstop goroutine,
// from a repeat fire, and from explicit client releases.
func (m *Manager) ReleaseHeldHighlights(containerUUIDs []string) (released []string) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.releaseHeldLocked(containerUUIDs)
}
