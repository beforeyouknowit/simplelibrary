// Package wled provides communication with WLED LED controllers.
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
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	simplelib "simplelibrary/config"
	"simplelibrary/models"
)

// State represents the current state of a WLED controller.
type State struct {
	Bri uint8      `json:"bri"` // Brightness 0-255
	On  bool       `json:"on"`
	Col [][3]uint8 `json:"col"` // RGB colors
	Idx int        `json:"idx"` // Active color index
	Dt  string     `json:"dt"`  // Day/night mode
	Ml  int        `json:"ml"`  // Master brightness limit
	Sel int        `json:"sel"` // Selected segment
	Seg []Segment  `json:"seg"`
}

// Segment represents an LED segment on a WLED controller.
type Segment struct {
	IDs  string     `json:"ids"` // Segment IDs
	Fx   int        `json:"fx"`  // Effect index
	Col  [][3]uint8 `json:"col"` // Colors
	On   bool       `json:"on"`
	Bri  uint8      `json:"bri"`
	Mode int        `json:"mode"` // Transition mode
}

// Instance represents a single connected WLED controller.
type Instance struct {
	URL        string      // Base URL (e.g., "http://192.0.2.100")
	Name       string      // Controller name
	PixelCount int         // Total number of pixels
	Connected  atomic.Bool // WebSocket connection status
	wsConn     *websocket.Conn
	lastState  *State
	// effectMu guards effectTable: the build's /json/effects list, fetched
	// once per instance (vendor builds rename/reorder effects, so lookups
	// must use this table, not a baked-in number).
	effectMu    sync.Mutex
	effectTable EffectTable
}

// Client handles HTTP and WebSocket communication with a single WLED controller.
type Client struct {
	instance          *Instance
	httpClient        *http.Client
	reconnectInterval time.Duration
	stopChan          chan struct{}
	// cfg carries the effect names / parameters; nil in bare test clients
	// (wledSettings then yields the built-in defaults).
	cfg *simplelib.Config
	// onStatusChange fires (from the client's own goroutines, never while the
	// manager lock is held) when the connection state transitions. The manager
	// wires it to broadcast a live status snapshot to connected clients.
	onStatusChange func()
	// onCheckin fires on the CONNECTED transition only (a fresh dial, a
	// reconnect, or a new adoption all land here — the one place every
	// "the box is ours again" moment passes through). The manager wires it
	// to the check-in reconciliation: settle a non-resting box to
	// the neutral state + delete SL's tagged temp-segment leftovers.
	onCheckin func()
	// writeMu serialises every write (and the conn swap / close) on the WLED
	// WebSocket. gorilla/websocket panics ("concurrent write to websocket
	// connection") if two goroutines write one conn at once — and the held
	// pulse loops make that routine: the pulse goroutine ticks
	// SetBrightness every 250 ms while the manager's request path issues
	// SetPower / SetColor / SetSegment* on the SAME client. One reader
	// (readLoop) plus many serialized writers is safe per gorilla's rules.
	writeMu sync.Mutex
	// connGen is bumped on every conn swap (reconnect). A readLoop woken by
	// the close of a SUPERSEDED conn must exit quietly instead of spawning
	// another reconnect (which would churn connections forever).
	connGen int
}

// SetConfig injects the process configuration (effect names and parameters
// are read from it). Clients created without one (bare tests) fall back to
// the built-in defaults.
func (c *Client) SetConfig(cfg *simplelib.Config) {
	c.cfg = cfg
}

// SetEffectTable seeds (or replaces) the cached effect table from the
// persisted controller row, so effect-by-name resolution needs no runtime
// fetch for a box whose table was captured at adoption.
func (c *Client) SetEffectTable(table EffectTable) {
	c.instance.effectMu.Lock()
	c.instance.effectTable = table
	c.instance.effectMu.Unlock()
}

// wledSettings returns the WLED section of the injected config, with any
// empty name filled from the built-in defaults (a zero-value config must
// behave exactly like the defaults), or the defaults outright when no config
// was injected.
func (c *Client) wledSettings() simplelib.WLEDConfig {
	var w simplelib.WLEDConfig
	if c.cfg != nil {
		w = c.cfg.WLED
	}
	if w.EffectIdentify == "" {
		w.EffectIdentify = models.DefaultWLEDEffectIdentify
	}
	if w.EffectLocate == "" {
		w.EffectLocate = models.DefaultWLEDEffectLocate
	}
	if w.EffectStartup == "" {
		w.EffectStartup = models.DefaultWLEDEffectStartup
	}
	if w.EffectNeutral == "" {
		w.EffectNeutral = models.DefaultWLEDEffectNeutral
	}
	if w.IdentifySpeed <= 0 {
		w.IdentifySpeed = models.DefaultWLEDIdentifySpeed
	}
	if w.IdentifyWidth <= 0 {
		w.IdentifyWidth = models.DefaultWLEDIdentifyWidth
	}
	return w
}

// NewWLEDClient creates a new client for a WLED controller.
func NewWLEDClient(url string, name string) *Client {
	return &Client{
		instance: &Instance{
			URL:  strings.TrimSuffix(url, "/"),
			Name: name,
		},
		httpClient:        &http.Client{Timeout: 5 * time.Second},
		reconnectInterval: 10 * time.Second,
		stopChan:          make(chan struct{}),
	}
}

// ConnectWebSocket establishes a WebSocket connection to the WLED controller.
func (c *Client) ConnectWebSocket() error {
	wsURL := fmt.Sprintf("ws://%s/ws", strings.TrimPrefix(c.instance.URL, "http://"))

	dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	conn, _, err := dialer.Dial(wsURL, nil)
	if err != nil {
		return fmt.Errorf("websocket dial %s: %w", wsURL, err)
	}

	// Swap under writeMu so in-flight writers keep targeting the conn they
	// locked (they finish or time out on it — never on a half-swapped one).
	// Closing the superseded conn unblocks its old readLoop, which sees the
	// bumped generation and exits without re-spawning a reconnect.
	c.writeMu.Lock()
	old := c.instance.wsConn
	c.instance.wsConn = conn
	c.connGen++
	c.writeMu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	c.setConnected(true)
	log.Printf("WLED WebSocket connected: %s (%s)", c.instance.Name, c.instance.URL)

	// Start reading messages in a goroutine
	go c.readLoop()

	return nil
}

// readLoop continuously reads WebSocket messages for real-time state updates.
func (c *Client) readLoop() {
	for {
		select {
		case <-c.stopChan:
			return
		default:
			// Snapshot the conn (and its generation) under writeMu: the swap
			// and the close are serialised there, so this pointer read races
			// nothing. The subsequent ReadMessage is the single reader of that
			// conn instance — legal alongside serialized writers.
			c.writeMu.Lock()
			conn := c.instance.wsConn
			gen := c.connGen
			c.writeMu.Unlock()
			if conn == nil {
				return
			}

			_, message, err := conn.ReadMessage()
			if err != nil {
				// If we're shutting down, the "error" was our own Close()
				// (which closes stopChan before the conn) — exit quietly
				// instead of spawning a reconnect that immediately dies.
				select {
				case <-c.stopChan:
					return
				default:
				}

				// A superseded conn (reconnect swapped in a newer one and closed
				// this one) is expected — exit quietly, no re-spawn.
				c.writeMu.Lock()
				stale := gen != c.connGen
				c.writeMu.Unlock()
				if stale {
					return
				}

				log.Printf("WLED WebSocket read error (%s): %v — reconnecting...", c.instance.Name, err)
				c.setConnected(false)

				// Attempt reconnection
				go c.reconnect()
				return
			}

			// Parse WLED state update (WLED sends full state on connection)
			var state State
			if err := json.Unmarshal(message, &state); err == nil {
				c.instance.lastState = &state
			}
		}
	}
}

// reconnect attempts to re-establish the WebSocket connection.
func (c *Client) reconnect() {
	for i := 0; i < 5; i++ {
		select {
		case <-c.stopChan:
			return
		case <-time.After(c.reconnectInterval):
			if err := c.ConnectWebSocket(); err == nil {
				log.Printf("WLED reconnected: %s", c.instance.Name)
				return
			}
			log.Printf("WLED reconnect attempt %d failed for %s", i+1, c.instance.Name)
		}
	}
	log.Printf("WLED gave up reconnecting: %s", c.instance.Name)
}

// Close stops the WebSocket connection.
func (c *Client) Close() error {
	close(c.stopChan)
	// Close under writeMu: gorilla's Conn is not safe for a Close racing a
	// write (the in-flight pulse loop).
	c.writeMu.Lock()
	conn := c.instance.wsConn
	c.instance.wsConn = nil
	c.writeMu.Unlock()
	c.setConnected(false)
	if conn != nil {
		return conn.Close()
	}
	return nil
}

// IsConnected reports whether the controller's WebSocket is currently up.
func (c *Client) IsConnected() bool {
	return c.instance != nil && c.instance.Connected.Load()
}

// setConnected updates the connection flag and fires the status-change
// callback only on a real transition (avoids broadcast storms from
// reconnect attempts that fail).
func (c *Client) setConnected(v bool) {
	if c.instance.Connected.Load() == v {
		return
	}
	c.instance.Connected.Store(v)
	if c.onStatusChange != nil {
		c.onStatusChange()
	}
	if v && c.onCheckin != nil {
		c.onCheckin()
	}
}

// SendHTTPState sends a state change via WLED's HTTP API.
func (c *Client) SendHTTPState(state map[string]any) error {
	body, err := json.Marshal(state)
	if err != nil {
		return err
	}

	url := fmt.Sprintf("%s/json/state", c.instance.URL)
	req, err := http.NewRequest("POST", url, strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close() //nolint:errcheck

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("WLED HTTP state update returned status: %d", resp.StatusCode)
	}

	return nil
}

// SendWebSocketMessage sends a message via WebSocket (preferred for real-time).
func (c *Client) SendWebSocketMessage(message string) error {
	if !c.instance.Connected.Load() {
		return fmt.Errorf("WebSocket not connected for %s", c.instance.Name)
	}

	// Serialise the whole write (deadline + frame) on writeMu — gorilla
	// panics on two concurrent writes to one conn, and the held pulse loops
	// interleave with the manager's own command writes all the
	// time. The write deadline stays part of the critical section: a
	// half-dead TCP connection can block WriteMessage indefinitely, and an
	// unbounded write would stall the locate animation's fade-out loop — and
	// with it the done channel, the led_highlight_done broadcast, and the
	// canvas highlight that never turns off again.
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	conn := c.instance.wsConn
	if conn == nil {
		return fmt.Errorf("WebSocket not connected for %s", c.instance.Name)
	}

	if err := conn.SetWriteDeadline(time.Now().Add(2 * time.Second)); err != nil {
		return fmt.Errorf("set WebSocket write deadline for %s: %w", c.instance.Name, err)
	}

	return conn.WriteMessage(websocket.TextMessage, []byte(message))
}

// SetBrightness sets the master brightness (0-255).
func (c *Client) SetBrightness(bri uint8) error {
	if c.instance.Connected.Load() && c.instance.wsConn != nil {
		return c.SendWebSocketMessage(fmt.Sprintf("bri=%d", bri))
	}
	return c.SendHTTPState(map[string]any{"bri": bri})
}

// SetPower turns the controller's master power on or off. A held highlight
// needs the master ON (a locate ending with off would otherwise swallow the
// pulse); release switches it off again.
func (c *Client) SetPower(on bool) error {
	if c.instance.Connected.Load() && c.instance.wsConn != nil {
		if on {
			return c.SendWebSocketMessage("on=1")
		}
		return c.SendWebSocketMessage("on=0")
	}
	return c.SendHTTPState(map[string]any{"on": on})
}

// SetColor sets the active color (hex string like "#FF6600").
func (c *Client) SetColor(hexColor string) error {
	// Convert hex to RGB
	r, g, b := parseHexColor(hexColor)

	if c.instance.Connected.Load() && c.instance.wsConn != nil {
		return c.SendWebSocketMessage(fmt.Sprintf("col=3,%d,%d,%d", r, g, b))
	}
	return c.SendHTTPState(map[string]any{
		"col": [][3]uint8{{r, g, b}},
	})
}

// SetEffect sets the active effect by index.
func (c *Client) SetEffect(effectIndex int) error {
	if c.instance.Connected.Load() && c.instance.wsConn != nil {
		return c.SendWebSocketMessage(fmt.Sprintf("fx=%d", effectIndex))
	}
	return c.SendHTTPState(map[string]any{"fx": effectIndex})
}

// addOut annotates a segment object with an output routing key when the
// mapping confirmed a specific output (out > 0). Modern WLED (16.x) routes
// the segment's pixels to that output; builds that don't understand the key
// ignore it, so including it is always safe — the pixel range still
// addresses the device's flat pixel buffer either way.
func addOut(seg map[string]any, out int) map[string]any {
	if out > 0 {
		seg["out"] = out
	}
	return seg
}

// SetSegment sets a specific LED segment's properties.
func (c *Client) SetSegment(segmentID int, on bool, bri uint8, colorHex string, effect int, out int) error {
	r, g, b := parseHexColor(colorHex)

	seg := addOut(map[string]any{
		"id":  segmentID,
		"on":  on,
		"bri": bri,
		"col": [][3]uint8{{r, g, b}},
		"fx":  effect,
	}, out)

	return c.sendStatePayload(map[string]any{"seg": seg})
}

// sendStatePayload writes one state object, preferring WebSocket JSON when
// connected. Vendor builds apply a bare top-level object at the MASTER level
// (and silently ignore master fx/col), so the wrapped JSON form is the
// reliable path for anything with segment content.
func (c *Client) sendStatePayload(payload map[string]any) error {
	if c.instance.Connected.Load() && c.instance.wsConn != nil {
		msg, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		return c.SendWebSocketMessage(string(msg))
	}
	return c.SendHTTPState(payload)
}

// slSegmentNamePrefix marks a segment SimpleLibrary created. Builds that
// report segment names (official WLED) echo it back in /json/state, which is
// how the check-in reconciliation (ReconcileOnCheckin) finds SL's own
// leftovers. Vendor builds that DROP the name (the bench-verified Gledopto
// fork: posted name → null) simply never match, so the tag-deletion is a
// safe no-op there — and, critically, a segment the USER created can never
// be deleted, because untagged segments are never touched.
const slSegmentNamePrefix = "SL-"

// slHeldSegmentName tags the held-highlight temp segments (one per coalesced
// span).
const slHeldSegmentName = slSegmentNamePrefix + "held"

// sendSegmentList writes one COMPLETE segment list in a single state write
// ({"seg": [...]}), preferring WebSocket JSON when connected. The complete
// list is the contract: a "seg" array REPLACES the box's segment list (the
// documented official-WLED behaviour), so every segment the box should keep
// must be in the array. This is also the bench-verified STABLE form on the
// vendor fork: partial seg-array writes make it re-merge its saved config
// (the segment list flapped under partial writes — the root of the recurring
// "Segment 0 brightness slider disappeared" UI flapping), while full-list
// writes are stable across repeated reads. Callers build the list via
// sendFullSegStates (read the live list, carry it verbatim, mutate).
func (c *Client) sendSegmentList(states []map[string]any) error {
	return c.sendStatePayload(map[string]any{"seg": states})
}

// sendFullSegStates is the ONLY segment-array write path on the client: read
// the box's live segment list, carry every existing segment VERBATIM into a
// single full-list write, applying the caller's mutation to that copy. A
// segment that changed on the box between the read and the write is carried
// as read (never dropped, never re-created from stale values), which keeps
// the write stable no matter what else is touching the box (a concurrently
// open WLED web UI re-asserting its own model included).
func (c *Client) sendFullSegStates(mutate func(existing []map[string]any) []map[string]any) error {
	state, err := c.getStateRaw()
	if err != nil {
		return fmt.Errorf("read the live segment list: %w", err)
	}
	return c.sendSegmentList(mutate(stateSegs(state)))
}

// RemoveTempSegments removes temporary segments with zero-length writes (the
// WLED deletion idiom — bench-verified on the vendor fork): they go into one
// FULL-LIST write alongside every other live segment verbatim, so the
// deletion cannot drop a segment the write did not enumerate (a partial
// zero-length list would — the vendor fork re-merges its saved config and
// official WLED replaces the list outright). A stale id the box no longer
// knows is simply not in the live list, so an out-of-date id list is
// harmless.
// segIDOf extracts a segment's numeric id from a raw state entry (0 when the
// entry carries none).
func segIDOf(seg map[string]any) int {
	id, _ := seg["id"].(float64)
	return int(id)
}

// RemoveTempSegments removes temporary segments with zero-length writes (the
// WLED deletion idiom — bench-verified on the vendor fork): they go into one
// FULL-LIST write alongside every other live segment verbatim, so the
// deletion cannot drop a segment the write did not enumerate (a partial
// zero-length list would — the vendor fork re-merges its saved config and
// official WLED replaces the list outright). A stale id the box no longer
// knows is simply not in the live list, so an out-of-date id list is
// harmless.
func (c *Client) RemoveTempSegments(ids []int) error {
	if len(ids) == 0 {
		return nil
	}
	dead := make(map[int]bool, len(ids))
	for _, id := range ids {
		dead[id] = true
	}
	return c.sendFullSegStates(func(existing []map[string]any) []map[string]any {
		out := make([]map[string]any, 0, len(existing))
		for _, seg := range existing {
			id := segIDOf(seg)
			if dead[id] {
				// Zero-length entry = the deletion (the box prunes it).
				out = append(out, map[string]any{"id": id, "start": 0, "stop": 0, "len": 0, "on": false})
			} else {
				out = append(out, seg)
			}
		}
		return out
	})
}

// CreateHeldSegments creates the held-highlight temporary segments — one per
// coalesced span — in the given colour at full segment brightness, with the
// master switch on (a segment only shines through the master switch). The
// spans are in the device's flat 0-based pixel space; a span's out >= 0
// routes it to that declared output (the caller sets it only where the build
// supports the key — otherwise the flat span addresses the pixels). fx is
// Solid so the held light holds no effect RAM. Returns the created ids.
// The user's own segments are never written.
func (c *Client) CreateHeldSegments(spans []heldSpan, colourHex string) ([]int, error) {
	if len(spans) == 0 {
		return nil, nil
	}
	state, err := c.getStateRaw()
	if err != nil {
		return nil, fmt.Errorf("read state for the held segments: %w", err)
	}
	r, g, b := parseHexColor(colourHex)
	firstID := nextSegmentID(stateSegs(state))
	existing := stateSegs(state)
	segs := make([]any, 0, len(spans))
	ids := make([]int, 0, len(spans))
	for i, s := range spans {
		seg := map[string]any{
			"id":    firstID + i,
			"name":  slHeldSegmentName, // the check-in reconciliation's ownership tag
			"start": s.start,
			"stop":  s.stop,
			// stop is exclusive, so len = stop - start — the posted triple
			// agrees whether the build honours the posted len or recomputes
			// it from start/stop (vendor builds do the latter).
			"len": s.stop - s.start,
			"on":  true,
			"bri": 255,
			"fx":  0, // Solid — the held light is a colour pulse, not an effect
			"col": []any{[]int{int(r), int(g), int(b)}},
		}
		if s.out >= 0 {
			seg["out"] = s.out
		}
		segs = append(segs, seg)
		ids = append(ids, firstID+i)
	}
	// ONE full-list write: every live segment verbatim + the new temps.
	// (The old partial write left the user's segments out of the seg array —
	// the vendor fork re-merges its saved config in response, which is what
	// flapped the WLED UI's segment tiles. The box may also reassign the
	// posted ids from its own high-water mark, so callers must re-locate the
	// created segments in the live list rather than trusting `ids`; the span
	// and name match in pulseHeld is that re-location.)
	full := make([]map[string]any, 0, len(existing)+len(spans))
	full = append(full, existing...)
	for _, s := range segs {
		full = append(full, s.(map[string]any))
	}
	if err := c.sendStatePayload(map[string]any{"on": true, "seg": full}); err != nil {
		return nil, err
	}
	return ids, nil
}

// GetState fetches the current state via HTTP.
func (c *Client) GetState() (*State, error) {
	url := fmt.Sprintf("%s/json/state", c.instance.URL)
	resp, err := c.httpClient.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close() //nolint:errcheck

	var state State
	if err := json.NewDecoder(resp.Body).Decode(&state); err != nil {
		return nil, err
	}

	c.instance.lastState = &state
	return &state, nil
}

// parseHexColor converts a hex color string to RGB values.
func parseHexColor(hex string) (uint8, uint8, uint8) {
	hex = strings.TrimPrefix(hex, "#")
	var r, g, b uint16
	_, _ = fmt.Sscanf(hex, "%02x%02x%02x", &r, &g, &b)
	return uint8(r), uint8(g), uint8(b)
}

// SetSegmentColor sets the color for a specific pixel range on the controller.
func (c *Client) SetSegmentColor(pixelStart, pixelEnd int, colorHex string) error {
	r, g, b := parseHexColor(colorHex)

	// WLED uses segment-based addressing; we approximate by setting the master color
	// For precise pixel-range control, we'd need to manipulate individual segments.
	// For MVP, we set the global color and rely on segment mapping at the application layer.
	if c.instance.Connected.Load() && c.instance.wsConn != nil {
		return c.SendWebSocketMessage(fmt.Sprintf("col=3,%d,%d,%d", r, g, b))
	}
	return c.SendHTTPState(map[string]any{
		"col": [][3]uint8{{r, g, b}},
	})
}

// SetSegmentOff turns the controller's MASTER power off. Despite its name
// and parameters it is a whole-device switch (the pixel-range parameters are
// not addressed by the master `on` key) — callers that need a pixel range
// dark must use a temp-segment write (RemoveTempSegments / the segment
// writes in held.go and identify.go) instead.
func (c *Client) SetSegmentOff(pixelStart, pixelEnd int) error {
	if c.instance.Connected.Load() && c.instance.wsConn != nil {
		return c.SendWebSocketMessage("on=0")
	}
	return c.SendHTTPState(map[string]any{"on": false})
}

// StopAnimations stops all animations on the controller by setting effect to static.
func (c *Client) StopAnimations() error {
	if c.instance.Connected.Load() && c.instance.wsConn != nil {
		return c.SendWebSocketMessage("fx=0") // Static/Off
	}
	return c.SendHTTPState(map[string]any{"fx": 0})
}

// ResetToNeutral stops every animation on the controller and returns it to
// the canonical resting state: master powered at full brightness with a
// solid black colour, every segment disabled, Solid (fx 0) and black.
//
// Disabled segments and Solid effects release the box's effect RAM, so this
// gracefully takes over from whatever the user (or a stale run) left
// playing instead of fighting it. The write is one atomic state; it is
// verified by read-back (every segment must report off) and retried, because
// a concurrently open WLED web UI re-asserts its own model and can clobber a
// single write.
//
// It returns an error if the neutral state never confirms; callers should
// treat that as "the controller is not safely ours" rather than assuming
// the animation ran.
func (c *Client) ResetToNeutral() error {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			time.Sleep(300 * time.Millisecond)
		}
		if _, err := c.applyNeutral(); err != nil {
			lastErr = fmt.Errorf("%s: neutral reset: %w", c.instance.Name, err)
			continue
		}
		if err := c.verifyNeutral(); err != nil {
			lastErr = fmt.Errorf("%s: neutral reset not confirmed: %w", c.instance.Name, err)
			continue
		}
		return nil
	}
	return lastErr
}

// ReconcileOnCheckin settles a controller to its canonical resting state the
// moment it (re)connects — the check-in reconciliation. Two
// steps, each a no-op when there is nothing to fix:
//
//  1. If ANY segment is enabled, the box is not resting (a locate/identify/
//     held run the previous session left playing — the box outlives the
//     server, and this is how a dangling effect ran for 90 minutes after a
//     restart). The 78 neutral takeover stops it: every segment disabled,
//     Solid, black; the box rests dark. A box that is already resting gets
//     no writes at all.
//
//  2. Any segments carrying the SL name tag (leftover temp segments the box
//     reported) are deleted with a full-list zero-length write. Conservative
//     by construction: UNTAGGED segments are never touched — on builds that
//     drop names (the bench-verified vendor fork) nothing matches, so this
//     step is a safe no-op and a segment the user created can never be
//     deleted. Legacy leftovers from before the tag existed stay; those are
//     a one-time WLED-UI cleanup, not something SL guesses at.
//
// Errors are logged, never returned: a check-in that cannot be reconciled
// still leaves the client connected (every subsequent flow takes the device
// over to neutral at its start, the pre-existing safety net).
func (c *Client) ReconcileOnCheckin() {
	state, err := c.getStateRaw()
	if err != nil {
		log.Printf("WLED check-in reconciliation for %s: state read failed: %v — skipped", c.instance.Name, err)
		return
	}
	if !allSegsDisabled(state) {
		if err := c.ResetToNeutral(); err != nil {
			log.Printf("WLED check-in reconciliation on %s: neutral takeover failed: %v", c.instance.Name, err)
		} else {
			log.Printf("WLED check-in reconciliation on %s: a non-resting device was settled to the neutral state", c.instance.Name)
		}
		// Re-read after the takeover (it may have reshaped the list).
		if state, err = c.getStateRaw(); err != nil {
			log.Printf("WLED check-in reconciliation for %s: post-neutral state read failed: %v — skipped", c.instance.Name, err)
			return
		}
	}
	var tagged []int
	for _, seg := range stateSegs(state) {
		name, _ := seg["name"].(string)
		if strings.HasPrefix(name, slSegmentNamePrefix) {
			tagged = append(tagged, segIDOf(seg))
		}
	}
	if len(tagged) > 0 {
		if err := c.RemoveTempSegments(tagged); err != nil {
			log.Printf("WLED check-in reconciliation on %s: leftover removal failed: %v", c.instance.Name, err)
		} else {
			log.Printf("WLED check-in reconciliation on %s: removed %d leftover SL segment(s)", c.instance.Name, len(tagged))
		}
	}
}

// applyNeutral reads the box's live state and writes the neutral payload
// (WebSocket when connected, HTTP otherwise).
func (c *Client) applyNeutral() (map[string]any, error) {
	state, err := c.getStateRaw()
	if err != nil {
		return nil, err
	}
	neutralFx := c.ResolveEffectIndex(c.wledSettings().EffectNeutral, 0)
	payload := neutralPayload(state, neutralFx)
	if c.instance.Connected.Load() && c.instance.wsConn != nil {
		msg, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		return payload, c.SendWebSocketMessage(string(msg))
	}
	return payload, c.SendHTTPState(payload)
}

// getStateRaw reads /json/state as a raw map. The neutral reset needs the
// box's segment list and per-segment channel counts verbatim; the typed
// State model predates multi-channel strips and would lose both.
func (c *Client) getStateRaw() (map[string]any, error) {
	resp, err := c.httpClient.Get(fmt.Sprintf("%s/json/state", c.instance.URL))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET /json/state returned status %d", resp.StatusCode)
	}
	var state map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&state); err != nil {
		return nil, err
	}
	return state, nil
}

// verifyNeutral re-reads the box and confirms every segment is disabled.
func (c *Client) verifyNeutral() error {
	state, err := c.getStateRaw()
	if err != nil {
		return err
	}
	segsRaw, _ := state["seg"].([]any)
	for _, raw := range segsRaw {
		seg, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if on, _ := seg["on"].(bool); on {
			return fmt.Errorf("a segment is still enabled")
		}
	}
	return nil
}

// neutralPayload builds the one-shot neutral state from a live box state:
// master on, full brightness, Solid, black; every reported segment
// disabled, Solid (fx 0), black. Each colour carries as many zero channels
// as the box reports for it (its lc — RGB 3, RGBW 4, RGBWW 5), so the
// neutral is exact for whatever LED type the user configured.
func neutralPayload(state map[string]any, neutralFx int) map[string]any {
	lc := 3
	if lcRaw, ok := state["lc"].(float64); ok && lcRaw > 0 {
		lc = int(lcRaw)
	}
	segsRaw, _ := state["seg"].([]any)
	segs := make([]any, 0, len(segsRaw))
	for _, raw := range segsRaw {
		seg, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		id := 0
		if idRaw, ok := seg["id"].(float64); ok {
			id = int(idRaw)
		}
		segLC := lc
		if lcRaw, ok := seg["lc"].(float64); ok && lcRaw > 0 {
			segLC = int(lcRaw)
		}
		segs = append(segs, map[string]any{
			"id":  id,
			"on":  false,
			"fx":  neutralFx, // Solid — releases the effect RAM held by this segment
			"col": []any{zeroCol(segLC)},
		})
	}
	return map[string]any{
		"on":  true,
		"bri": 255,
		"fx":  neutralFx, // honoured where builds apply master fx; inert where ignored
		"col": []any{zeroCol(lc)},
		"seg": segs,
	}
}

// zeroCol returns a fully-dark colour with n channels.
func zeroCol(n int) []int {
	if n < 1 {
		n = 3
	}
	z := make([]int, n)
	return z
}

// runLocateAnimation plays the locate animation on the mapping's OWN pixel
// range. It re-expresses locate as the vendor-proof identify lifecycle (a
// TEMPORARY segment whose span is exactly the range; the user's own WLED
// segments are never written; the stop sequence fades, takes every segment
// back to neutral, and deletes the temp segment) — the mapping range is the
// only difference from an identify run. The previous implementation wrote the
// wave onto the user's segment 0 with the pixel range silently dropped, so the
// effect played across the whole strip.
//
// The mapping's pixel_start/pixel_end are 0-based GLOBAL device pixels; the
// identify machinery addresses 1-based pixels WITHIN a declared output, so the
// range is re-based onto the output whose declared span contains it (found by
// scanning the hardware report rather than trusting the stored output index —
// the stored 0 means "device routing" on single-strip controllers). Without a
// readable hardware report the run degrades to the whole device in the locate
// colour — still better than the old whole-segment wave.
//
// It blocks until the run has fully settled. The identify stop sequence IS the
// neutral settle, so the caller needs no post-takeover of its own; it is
// expected to have taken the device over to neutral first.
func (c *Client) runLocateAnimation(ctx context.Context, m models.LEDMapping, colorHex string, durationSecs int) {
	r, g, b := parseHexColor(colorHex)
	set := c.wledSettings()

	opts := IdentifyOptions{
		Colour:      (int(r) << 16) | (int(g) << 8) | int(b),
		EffectName:  set.EffectLocate,
		NeutralName: set.EffectNeutral,
		Speed:       set.IdentifySpeed,
		Width:       set.IdentifyWidth,
	}

	info, err := FetchOutputsInfo(ctx, c.httpClient, c.instance.URL)
	if err != nil {
		log.Printf("WLED locate: hardware report from %s unavailable: %v — running across the whole device in the locate colour", c.instance.Name, err)
	}
	outputIdx, ps, pe := outputForMapping(info, m)
	opts.PixelStart = ps
	opts.PixelEnd = pe

	if err := RunIdentify(ctx, c.httpClient, c.instance.URL, info, outputIdx, time.Duration(durationSecs)*time.Second, 500*time.Millisecond, opts); err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		log.Printf("WLED locate run for mapping %s on %s: %v", m.MappingUUID, c.instance.Name, err)
	}
}

// outputForMapping finds the declared output whose pixel span contains the
// mapping's 0-based global range and re-bases the range onto 1-based local
// pixels within it (RunIdentify's identifyRange addresses local pixels; the
// mapping's own values are 0-based GLOBAL device pixels). The stored mapping
// Output is not trusted (its 0 means "device routing" on single-strip
// controllers). It returns outputIdx -1 and a zero range when the hardware
// report is absent or no declared output contains the range — the run then
// degrades to the whole device, the documented fallback.
func outputForMapping(info *OutputsInfo, m models.LEDMapping) (outputIdx, pixelStart, pixelEnd int) {
	outputIdx = -1
	if info == nil {
		return outputIdx, 0, 0
	}
	for i := range info.Outputs {
		out := &info.Outputs[i]
		if out.PixelLen <= 0 {
			continue
		}
		spanStart := out.PixelStart
		spanEnd := out.PixelStart + out.PixelLen - 1
		if m.PixelStart >= spanStart && m.PixelEnd <= spanEnd {
			outputIdx = out.Index
			pixelStart = m.PixelStart - spanStart + 1
			pixelEnd = m.PixelEnd - spanStart + 1
			break
		}
	}
	return outputIdx, pixelStart, pixelEnd
}

// runConfirmationAnimation plays the checkout/return confirmation animation
// on the mapping's OWN pixel range — the same vendor-proof temp-segment
// lifecycle as the locate (the previous implementation wrote
// master colour frames and blinked the whole strip). It is expected to have
// taken the device over to neutral first (the manager does, mirroring
// locate); the run ends in the neutral stop sequence, so the caller needs
// no further reset.
func (c *Client) runConfirmationAnimation(ctx context.Context, m models.LEDMapping) {
	set := c.wledSettings()
	opts := IdentifyOptions{
		NeutralName: set.EffectNeutral,
	}

	info, err := FetchOutputsInfo(ctx, c.httpClient, c.instance.URL)
	if err != nil {
		log.Printf("WLED confirmation: hardware report from %s unavailable: %v — running across the whole device", c.instance.Name, err)
	}
	outputIdx, ps, pe := outputForMapping(info, m)
	opts.PixelStart = ps
	opts.PixelEnd = pe

	if err := RunConfirmation(ctx, c.httpClient, c.instance.URL, info, outputIdx, opts); err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		log.Printf("WLED confirmation run for mapping %s on %s: %v", m.MappingUUID, c.instance.Name, err)
	}
}
