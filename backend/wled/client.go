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

// WLEDState represents the current state of a WLED controller.
type WLEDState struct {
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
	Ids  string     `json:"ids"` // Segment IDs
	Fx   int        `json:"fx"`  // Effect index
	Col  [][3]uint8 `json:"col"` // Colors
	On   bool       `json:"on"`
	Bri  uint8      `json:"bri"`
	Mode int        `json:"mode"` // Transition mode
}

// WLEDInstance represents a single connected WLED controller.
type WLEDInstance struct {
	URL        string      // Base URL (e.g., "http://10.10.1.100")
	Name       string      // Controller name
	PixelCount int         // Total number of pixels
	Connected  atomic.Bool // WebSocket connection status
	wsConn     *websocket.Conn
	lastState  *WLEDState
	// effectMu guards effectTable: the build's /json/effects list, fetched
	// once per instance (vendor builds rename/reorder effects, so lookups
	// must use this table, not a baked-in number).
	effectMu    sync.Mutex
	effectTable EffectTable
}

// WLEDClient handles HTTP and WebSocket communication with a single WLED controller.
type WLEDClient struct {
	instance          *WLEDInstance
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
func (c *WLEDClient) SetConfig(cfg *simplelib.Config) {
	c.cfg = cfg
}

// SetEffectTable seeds (or replaces) the cached effect table from the
// persisted controller row, so effect-by-name resolution needs no runtime
// fetch for a box whose table was captured at adoption.
func (c *WLEDClient) SetEffectTable(table EffectTable) {
	c.instance.effectMu.Lock()
	c.instance.effectTable = table
	c.instance.effectMu.Unlock()
}

// wledSettings returns the WLED section of the injected config, with any
// empty name filled from the built-in defaults (a zero-value config must
// behave exactly like the defaults), or the defaults outright when no config
// was injected.
func (c *WLEDClient) wledSettings() simplelib.WLEDConfig {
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
func NewWLEDClient(url string, name string) *WLEDClient {
	return &WLEDClient{
		instance: &WLEDInstance{
			URL:  strings.TrimSuffix(url, "/"),
			Name: name,
		},
		httpClient:        &http.Client{Timeout: 5 * time.Second},
		reconnectInterval: 10 * time.Second,
		stopChan:          make(chan struct{}),
	}
}

// ConnectWebSocket establishes a WebSocket connection to the WLED controller.
func (c *WLEDClient) ConnectWebSocket() error {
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
		old.Close()
	}
	c.setConnected(true)
	log.Printf("WLED WebSocket connected: %s (%s)", c.instance.Name, c.instance.URL)

	// Start reading messages in a goroutine
	go c.readLoop()

	return nil
}

// readLoop continuously reads WebSocket messages for real-time state updates.
func (c *WLEDClient) readLoop() {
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
			var state WLEDState
			if err := json.Unmarshal(message, &state); err == nil {
				c.instance.lastState = &state
			}
		}
	}
}

// reconnect attempts to re-establish the WebSocket connection.
func (c *WLEDClient) reconnect() {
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
func (c *WLEDClient) Close() error {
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
func (c *WLEDClient) IsConnected() bool {
	return c.instance != nil && c.instance.Connected.Load()
}

// setConnected updates the connection flag and fires the status-change
// callback only on a real transition (avoids broadcast storms from
// reconnect attempts that fail).
func (c *WLEDClient) setConnected(v bool) {
	if c.instance.Connected.Load() == v {
		return
	}
	c.instance.Connected.Store(v)
	if c.onStatusChange != nil {
		c.onStatusChange()
	}
}

// SendHTTPState sends a state change via WLED's HTTP API.
func (c *WLEDClient) SendHTTPState(state map[string]any) error {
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
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("WLED HTTP state update returned status: %d", resp.StatusCode)
	}

	return nil
}

// SendWebSocketMessage sends a message via WebSocket (preferred for real-time).
func (c *WLEDClient) SendWebSocketMessage(message string) error {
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
func (c *WLEDClient) SetBrightness(bri uint8) error {
	if c.instance.Connected.Load() && c.instance.wsConn != nil {
		return c.SendWebSocketMessage(fmt.Sprintf("bri=%d", bri))
	}
	return c.SendHTTPState(map[string]any{"bri": bri})
}

// SetPower turns the controller's master power on or off. A held highlight
// needs the master ON (a locate ending with off would otherwise swallow the
// pulse); release switches it off again.
func (c *WLEDClient) SetPower(on bool) error {
	if c.instance.Connected.Load() && c.instance.wsConn != nil {
		if on {
			return c.SendWebSocketMessage("on=1")
		}
		return c.SendWebSocketMessage("on=0")
	}
	return c.SendHTTPState(map[string]any{"on": on})
}

// SetColor sets the active color (hex string like "#FF6600").
func (c *WLEDClient) SetColor(hexColor string) error {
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
func (c *WLEDClient) SetEffect(effectIndex int) error {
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
func (c *WLEDClient) SetSegment(segmentID int, on bool, bri uint8, colorHex string, effect int, out int) error {
	r, g, b := parseHexColor(colorHex)

	seg := addOut(map[string]any{
		"id":  segmentID,
		"on":  on,
		"bri": bri,
		"col": [][3]uint8{{r, g, b}},
		"fx":  effect,
	}, out)

	if c.instance.Connected.Load() && c.instance.wsConn != nil {
		// The segment object must be wrapped in a "seg" array: WLED applies
		// a bare top-level object as MASTER state, and vendor builds (the
		// 2026-11-30 bench box) silently ignore the master fx/col — the
		// segment would never change.
		msg, _ := json.Marshal(map[string]any{"seg": seg})
		return c.SendWebSocketMessage(string(msg))
	}
	return c.SendHTTPState(map[string]any{"seg": seg})
}

// GetState fetches the current state via HTTP.
func (c *WLEDClient) GetState() (*WLEDState, error) {
	url := fmt.Sprintf("%s/json/state", c.instance.URL)
	resp, err := c.httpClient.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var state WLEDState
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
	fmt.Sscanf(hex, "%02x%02x%02x", &r, &g, &b)
	return uint8(r), uint8(g), uint8(b)
}

// SetSegmentColor sets the color for a specific pixel range on the controller.
func (c *WLEDClient) SetSegmentColor(pixelStart, pixelEnd int, colorHex string) error {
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

// SetSegmentOff turns off LEDs in a specific pixel range.
func (c *WLEDClient) SetSegmentOff(pixelStart, pixelEnd int) error {
	if c.instance.Connected.Load() && c.instance.wsConn != nil {
		return c.SendWebSocketMessage("on=0")
	}
	return c.SendHTTPState(map[string]any{"on": false})
}

// PlayConfirmationAnimation plays the 3-second confirmation animation after successful LED mapping.
// Animation: 250ms fade-in to green → white sparkle overlay for 2.5s → 250ms fade-out
func (c *WLEDClient) PlayConfirmationAnimation(pixelStart, pixelEnd int) error {
	// Green color for confirmation
	greenR, greenG, greenB := uint8(0), uint8(255), uint8(0)

	if c.instance.Connected.Load() && c.instance.wsConn != nil {
		// Phase 1: Fade-in to green (250ms)
		if err := c.SendWebSocketMessage(fmt.Sprintf("col=3,%d,%d,%d", greenR, greenG, greenB)); err != nil {
			return err
		}
		time.Sleep(250 * time.Millisecond)

		// Phase 2: White sparkle overlay (2.5s) — alternate between green and white
		whiteR, whiteG, whiteB := uint8(255), uint8(255), uint8(255)
		for i := 0; i < 10; i++ {
			// Green
			if err := c.SendWebSocketMessage(fmt.Sprintf("col=3,%d,%d,%d", greenR, greenG, greenB)); err != nil {
				return err
			}
			time.Sleep(250 * time.Millisecond)

			// White sparkle
			if err := c.SendWebSocketMessage(fmt.Sprintf("col=3,%d,%d,%d", whiteR, whiteG, whiteB)); err != nil {
				return err
			}
			time.Sleep(250 * time.Millisecond)
		}

		// Phase 3: Fade-out (250ms) — turn off
		if err := c.SendWebSocketMessage("on=0"); err != nil {
			return err
		}
	} else {
		// HTTP fallback: set green, then off after 3 seconds
		if err := c.SendHTTPState(map[string]any{
			"col": [][3]uint8{{greenR, greenG, greenB}},
		}); err != nil {
			return err
		}

		go func() {
			time.Sleep(3 * time.Second)
			c.SendHTTPState(map[string]any{"on": false})
		}()
	}

	return nil
}

// StopAnimations stops all animations on the controller by setting effect to static.
func (c *WLEDClient) StopAnimations() error {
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
func (c *WLEDClient) ResetToNeutral() error {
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

// applyNeutral reads the box's live state and writes the neutral payload
// (WebSocket when connected, HTTP otherwise).
func (c *WLEDClient) applyNeutral() (map[string]any, error) {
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
// WLEDState model predates multi-channel strips and would lose both.
func (c *WLEDClient) getStateRaw() (map[string]any, error) {
	resp, err := c.httpClient.Get(fmt.Sprintf("%s/json/state", c.instance.URL))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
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
func (c *WLEDClient) verifyNeutral() error {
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
func (c *WLEDClient) runLocateAnimation(ctx context.Context, m models.LEDMapping, colorHex string, durationSecs int) {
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
	outputIdx := -1
	if info != nil {
		// Find the declared output whose pixel span contains the mapping's
		// 0-based global range, then re-base the range onto 1-based local.
		for i := range info.Outputs {
			out := &info.Outputs[i]
			if out.PixelLen <= 0 {
				continue
			}
			spanStart := out.PixelStart
			spanEnd := out.PixelStart + out.PixelLen - 1
			if m.PixelStart >= spanStart && m.PixelEnd <= spanEnd {
				outputIdx = out.Index
				opts.PixelStart = m.PixelStart - out.PixelStart + 1
				opts.PixelEnd = m.PixelEnd - out.PixelStart + 1
				break
			}
		}
	}

	if err := RunIdentify(ctx, c.httpClient, c.instance.URL, info, outputIdx, time.Duration(durationSecs)*time.Second, 500*time.Millisecond, opts); err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		log.Printf("WLED locate run for mapping %s on %s: %v", m.MappingUUID, c.instance.Name, err)
	}
}
