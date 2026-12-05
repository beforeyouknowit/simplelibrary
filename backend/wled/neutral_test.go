// Vendor-semantics tests for the WLED client and manager: a stateful fake
// of the Gledopto WLED 16.x build's write behaviour as discovered on real
// hardware (2026-11-30 bench session):
//
//   - POST /json/state 400s unless Content-Type is application/json
//   - a bare (unwrapped) JSON object applies at the MASTER level, and master
//     fx/col writes are silently ignored
//   - {"seg":[...]} writes apply per segment (on/bri/fx/col); short col
//     arrays zero-extend to the box's channel count
//
// The client must therefore speak wrapped-seg writes and the JSON content
// type or the device state will not change — the exact reasons the locate
// animation silently failed on the real box (its wave effect never started).
package wled

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	simplelib "simplelibrary/config"
	"simplelibrary/models"

	"github.com/gorilla/websocket"
)

// vendorFake is an in-memory WLED box with the vendor write semantics above,
// shared across one HTTP server (/json/state) and one WebSocket endpoint.
type vendorFake struct {
	mu         sync.Mutex
	lc         int
	total      int // pixel count declared by /json/cfg (distinct from lc, the channel count)
	on         bool
	bri        int
	segIDs     []int
	segs       map[int]*vendorSegState
	posted     []map[string]any // every state object the box applied (in order)
	dropWrites int              // first N state writes are silently lost (clobber sim)
	wedged     bool             // box refuses every POST and ignores every WS write
	// nameDropping models the bench-verified vendor-fork behaviour of DROPPING
	// posted segment names (official WLED keeps + reports them).
	nameDropping bool
	// strictReplace models a seg-array write as a REPLACE of the whole segment
	// list (official WLED's documented behaviour). The lenient default applies
	// listed segments in place; strictReplace is what makes a PARTIAL list
	// destructive — the bug class the full-list convention fixes.
	strictReplace bool
}

type vendorSegState struct {
	ID      int
	Name    string
	On      bool
	Bri     int
	Fx      int
	Col     []int
	Start   int // pixel span geometry, reported in the snapshot when set
	Stop    int
	HasSpan bool
}

func newVendorFake(t *testing.T, lc int) *vendorFake {
	t.Helper()
	return &vendorFake{lc: lc, total: lc, on: true, bri: 255, segs: map[int]*vendorSegState{}}
}

func (v *vendorFake) seedSeg(id int, on bool, fx int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	col := make([]int, v.lc)
	v.segIDs = append(v.segIDs, id)
	v.segs[id] = &vendorSegState{ID: id, On: on, Bri: 255, Fx: fx, Col: col}
}

// seedSegSpan seeds a segment WITH the pixel span geometry a real /json/state
// reports (start/stop/len), so span-matching code paths can be exercised.
func (v *vendorFake) seedSegSpan(id, start, stop int, on bool, fx int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	col := make([]int, v.lc)
	v.segIDs = append(v.segIDs, id)
	v.segs[id] = &vendorSegState{ID: id, On: on, Bri: 255, Fx: fx, Col: col, Start: start, Stop: stop, HasSpan: true}
}

// allSegsOffAndSolid reports whether every segment is disabled and Solid.
func (v *vendorFake) allSegsOffAndSolid() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, s := range v.segs {
		if s.On || s.Fx != 0 {
			return false
		}
	}
	return true
}

func (v *vendorFake) segState(id int) vendorSegState {
	v.mu.Lock()
	defer v.mu.Unlock()
	s := v.segs[id]
	out := *s
	col := make([]int, len(s.Col))
	copy(col, s.Col)
	out.Col = col
	return out
}

func asInt(v any) (int, bool) {
	f, ok := v.(float64)
	return int(f), ok
}

// applyState applies one parsed JSON state object with the vendor semantics:
// a bare object is master-level (fx/col ignored); "seg" entries apply per
// segment.
func (v *vendorFake) applyState(obj map[string]any) {
	if v.dropWrites > 0 {
		v.mu.Lock()
		v.dropWrites--
		v.mu.Unlock()
		return
	}
	if v.wedged {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.posted = append(v.posted, obj)

	if on, ok := obj["on"].(bool); ok {
		v.on = on
	}
	if bri, ok := asInt(obj["bri"]); ok {
		v.bri = bri
	}
	// Vendor quirk: JSON master fx/col writes are silently ignored.

	// WLED accepts "seg" as a single object or an array; so do we.
	var segsRaw []any
	switch sr := obj["seg"].(type) {
	case map[string]any:
		segsRaw = []any{sr}
	case []any:
		segsRaw = sr
	default:
		return
	}
	if v.strictReplace {
		// A seg-array write REPLACES the whole list: anything not enumerated
		// is dropped (official WLED semantics — the partial-write clobber).
		v.segs = map[int]*vendorSegState{}
		v.segIDs = nil
	}
	for _, raw := range segsRaw {
		so, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		id, _ := asInt(so["id"])
		s, exists := v.segs[id]
		if !exists {
			s = &vendorSegState{ID: id, Bri: 255, Col: make([]int, v.lc)}
			v.segs[id] = s
			v.segIDs = append(v.segIDs, id)
		}
		if !v.nameDropping {
			if name, ok := so["name"].(string); ok {
				s.Name = name
			}
		}
		// A posted span is retained (a real box reports the geometry back).
		if st, ok := asInt(so["stop"]); ok {
			if sStart, ok2 := asInt(so["start"]); ok2 && st > sStart {
				s.Start, s.Stop, s.HasSpan = sStart, st, true
			}
		}
		if on, ok := so["on"].(bool); ok {
			s.On = on
		}
		if bri, ok := asInt(so["bri"]); ok {
			s.Bri = bri
		}
		if fx, ok := asInt(so["fx"]); ok {
			s.Fx = fx
		}
		if cols, ok := so["col"].([]any); ok && len(cols) > 0 {
			if c0, ok := cols[0].([]any); ok {
				for i := 0; i < v.lc; i++ {
					if i < len(c0) {
						if n, ok := asInt(c0[i]); ok {
							s.Col[i] = n
						}
					} else {
						s.Col[i] = 0 // zero-extend
					}
				}
			}
		}
		// A zero-length write removes the segment (WLED behaviour — the
		// identify stop sequence's temp-segment deletion relies on it).
		if st, ok := asInt(so["stop"]); ok {
			if sStart, ok2 := asInt(so["start"]); ok2 && st <= sStart {
				delete(v.segs, id)
				for i, existing := range v.segIDs {
					if existing == id {
						v.segIDs = append(v.segIDs[:i], v.segIDs[i+1:]...)
						break
					}
				}
			}
		}
	}
}

// postsToSeg returns the applied payloads (in order) that addressed segment
// id — for asserting on frame contents the live state no longer retains.
func (v *vendorFake) postsToSeg(id int) []map[string]any {
	v.mu.Lock()
	defer v.mu.Unlock()
	var out []map[string]any
	for _, obj := range v.posted {
		var segsRaw []any
		switch sr := obj["seg"].(type) {
		case map[string]any:
			segsRaw = []any{sr}
		case []any:
			segsRaw = sr
		}
		for _, raw := range segsRaw {
			so, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if sid, _ := asInt(so["id"]); sid == id {
				out = append(out, so)
			}
		}
	}
	return out
}

func (v *vendorFake) snapshot() map[string]any {
	v.mu.Lock()
	defer v.mu.Unlock()
	segs := []any{}
	for _, id := range v.segIDs {
		s := v.segs[id]
		col := make([]any, len(s.Col))
		for i, c := range s.Col {
			col[i] = c
		}
		entry := map[string]any{
			"id": id, "on": s.On, "bri": s.Bri, "fx": s.Fx,
			"lc": v.lc, "col": []any{col},
		}
		if !v.nameDropping {
			entry["name"] = s.Name
		}
		if s.HasSpan {
			entry["start"] = s.Start
			entry["stop"] = s.Stop
			entry["len"] = s.Stop - s.Start
		}
		segs = append(segs, entry)
	}
	return map[string]any{"on": v.on, "bri": v.bri, "seg": segs}
}

func (v *vendorFake) handleState(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		json.NewEncoder(w).Encode(v.snapshot())
	case http.MethodPost:
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			http.Error(w, "bad request", http.StatusBadRequest) // vendor quirk
			return
		}
		if v.wedged {
			http.Error(w, "refused", http.StatusBadRequest)
			return
		}
		var obj map[string]any
		if err := json.NewDecoder(r.Body).Decode(&obj); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		v.applyState(obj)
		w.Write([]byte(`{"success":true}`))
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// vendorEffectTable is a vendor-firmware effect table (names and ordering as
// benched from a vendor build in 2026-11): reordered and renamed relative to
// official WLED — "Running" sits at 15 where official WLED has 2, and the
// early entries (Blink/Breathe/Wipe/...) are a different family altogether.
var vendorEffectTable = EffectTable{
	"Solid", "Blink", "Breathe", "Wipe", "Wipe Random", "Random Colors",
	"Sweep", "Dynamic", "Colorloop", "Rainbow", "Scan", "Scan Dual", "Fade",
	"Theater", "Theater Rainbow", "Running", "Saw", "Twinkle", "Dissolve",
	"Dissolve Rnd", "Sparkle", "Sparkle Dark", "Sparkle+", "Strobe",
	"Strobe Rainbow", "Strobe Mega", "Blink Rainbow", "Android", "Chase",
	"Chase Random", "Chase Rainbow", "Chase Flash", "Chase Flash Rnd",
}

// server exposes the fake on /json/state (HTTP), /json/effects, and /ws
// (WebSocket).
func (v *vendorFake) server(t *testing.T) *httptest.Server {
	t.Helper()
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/json/state":
			v.handleState(w, r)
		case "/json/cfg":
			// A single addressable output owning every pixel — the shape a
			// single-strip controller reports, so the hardware-report read
			// succeeds and the range re-basing is exercised.
			w.Header().Set("Content-Type", "application/json")
			v.mu.Lock()
			pixels := v.total
			v.mu.Unlock()
			json.NewEncoder(w).Encode(map[string]any{
				"hw": map[string]any{"led": map[string]any{
					"total": pixels,
					"ins": []any{map[string]any{
						"type": 22, "pin": 5, "start": 0, "len": pixels,
					}},
				}},
			})
		case "/json/effects":
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(vendorEffectTable)
		case "/ws":
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			for {
				_, msg, err := conn.ReadMessage()
				if err != nil {
					return
				}
				var obj map[string]any
				if json.Unmarshal(msg, &obj) == nil {
					v.applyState(obj)
				}
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// addFakeClient registers a client aimed at the fake box in the manager.
func addFakeClient(t *testing.T, m *Manager, uuid, url string) *Client {
	t.Helper()
	c := NewWLEDClient(url, "vendor-fake")
	m.mu.Lock()
	m.clients[uuid] = c
	m.mu.Unlock()
	return c
}

// Regression: ResetToNeutral takes over a box with armed effects — every
// segment ends disabled + Solid, over the HTTP transport.
func TestResetToNeutral_HTTP_TakesOverArmedEffects(t *testing.T) {
	v := newVendorFake(t, 4)
	v.seedSeg(0, true, 9)  // the user's rainbow
	v.seedSeg(1, true, 13) // a second armed effect
	srv := v.server(t)

	c := NewWLEDClient(srv.URL, "vendor") // no WS connection → HTTP path
	if err := c.ResetToNeutral(); err != nil {
		t.Fatalf("ResetToNeutral: %v", err)
	}
	if !v.allSegsOffAndSolid() {
		t.Errorf("segments not all off+Solid after neutral: seg0=%+v seg1=%+v",
			v.segState(0), v.segState(1))
	}
	s := v.segState(0)
	if len(s.Col) != 4 {
		t.Errorf("neutral col width = %d, want 4 (lc-derived)", len(s.Col))
	}
	for i, ch := range s.Col {
		if ch != 0 {
			t.Errorf("neutral col channel %d = %d, want 0", i, ch)
		}
	}
}

// The same takeover over the WebSocket transport (the path SL prefers).
func TestResetToNeutral_WS_TakesOverArmedEffects(t *testing.T) {
	v := newVendorFake(t, 4)
	v.seedSeg(0, true, 9)
	srv := v.server(t)

	c := NewWLEDClient(srv.URL, "vendor-ws")
	if err := c.ConnectWebSocket(); err != nil {
		t.Fatalf("ConnectWebSocket: %v", err)
	}
	defer c.Close()
	if !awaitCond(t, 2*time.Second, c.IsConnected) {
		t.Fatal("client never reported connected")
	}

	if err := c.ResetToNeutral(); err != nil {
		t.Fatalf("ResetToNeutral: %v", err)
	}
	if !v.allSegsOffAndSolid() {
		t.Errorf("segments not all off+Solid after WS neutral: %+v", v.segState(0))
	}
}

// A single clobbered write (an open WLED UI re-asserting its model) must not
// defeat the read-back-and-retry loop.
func TestResetToNeutral_RetriesThroughClobber(t *testing.T) {
	v := newVendorFake(t, 4)
	v.seedSeg(0, true, 9)
	v.dropWrites = 1 // the first write is lost; the read-back sees the preset
	srv := v.server(t)

	c := NewWLEDClient(srv.URL, "vendor-clobber")
	if err := c.ResetToNeutral(); err != nil {
		t.Fatalf("ResetToNeutral should retry through a lost write, got: %v", err)
	}
	if !v.allSegsOffAndSolid() {
		t.Errorf("segments not neutral after retried reset: %+v", v.segState(0))
	}
}

// A box that refuses every write must surface an error, not a silent
// "success" (the controller is not safely ours).
func TestResetToNeutral_WedgedBoxErrors(t *testing.T) {
	v := newVendorFake(t, 4)
	v.seedSeg(0, true, 9)
	v.wedged = true
	srv := v.server(t)

	c := NewWLEDClient(srv.URL, "vendor-wedged")
	if err := c.ResetToNeutral(); err == nil {
		t.Fatal("ResetToNeutral on a wedged box returned nil, want an error")
	}
}

// The core regression for the locate range bug: the locate band must play on
// the mapping's OWN pixel range, not the whole strip. Locate re-uses the
// identify temp-segment lifecycle, so the temp segment's posted span must equal
// the mapping range (0-based global) and the run must settle the box back to
// neutral (the user's segment dark + Solid, the temp segment deleted).
func TestRunLocateAnimation_RangeScoped(t *testing.T) {
	v := newVendorFake(t, 3) // RGB channels
	v.total = 12             // a 12-pixel single-output strip
	v.seedSeg(0, true, 9)    // the user's preset running
	srv := v.server(t)

	c := NewWLEDClient(srv.URL, "vendor-locate")

	m := models.LEDMapping{
		MappingUUID:    "map-1",
		ControllerUUID: "ctrl-1",
		PixelStart:     4, // 0-based GLOBAL device pixels
		PixelEnd:       7,
		Output:         0,
	}

	done := make(chan struct{})
	go func() {
		c.runLocateAnimation(context.Background(), m, "#FFD500", 1)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("locate run did not settle within the window")
	}

	// The temp segment (next id after the seeded 0) must have been created
	// spanning EXACTLY the mapping range — not the whole 12-pixel strip.
	created := v.postsToSeg(1)
	if len(created) == 0 {
		t.Fatal("no writes were ever made for the temp segment (id 1)")
	}
	frame := created[0]
	if st, _ := asInt(frame["start"]); st != 4 {
		t.Errorf("temp segment start = %d, want 4 (the mapping range, not the whole strip)", st)
	}
	if sp, _ := asInt(frame["stop"]); sp != 7 {
		t.Errorf("temp segment stop = %d, want 7", sp)
	}
	// The band effect (Running = 15 on the vendor table) must have started on
	// the temp segment.
	if fx, _ := asInt(frame["fx"]); fx != 15 {
		t.Errorf("temp segment effect = %d, want 15 (Running on the vendor table)", fx)
	}

	// And the box must end neutral: user segment dark + Solid, temp deleted.
	if !v.allSegsOffAndSolid() {
		t.Errorf("box not neutral after locate: %+v", v.segState(0))
	}
}

// Same wrapping guarantee for the generic segment setter.
func TestSetSegment_VendorBox_Wrapped(t *testing.T) {
	v := newVendorFake(t, 4)
	v.seedSeg(0, true, 9)
	srv := v.server(t)

	c := NewWLEDClient(srv.URL, "vendor-seg")
	if err := c.ConnectWebSocket(); err != nil {
		t.Fatalf("ConnectWebSocket: %v", err)
	}
	defer c.Close()
	if !awaitCond(t, 2*time.Second, c.IsConnected) {
		t.Fatal("client never reported connected")
	}

	if err := c.SetSegment(0, true, 200, "#00FF00", 13, 0); err != nil {
		t.Fatalf("SetSegment: %v", err)
	}
	// The WS frame is applied asynchronously; wait for it to land.
	if !awaitCond(t, 2*time.Second, func() bool {
		s := v.segState(0)
		return s.Fx == 13 && s.Bri == 200
	}) {
		t.Fatalf("segment never received the SetSegment write: %+v", v.segState(0))
	}
	s := v.segState(0)
	if s.Fx != 13 || s.Bri != 200 || len(s.Col) < 3 || s.Col[1] != 255 {
		t.Errorf("segment after SetSegment = %+v, want fx 13, bri 200, green col", s)
	}
}

// Manager: StopAllAnimations is now the neutral reset (not the old master
// fx=0 solid-colour trap).
func TestStopAllAnimations_NeutralResets(t *testing.T) {
	v := newVendorFake(t, 4)
	v.seedSeg(0, true, 9)
	srv := v.server(t)

	m := newTestManager(t)
	addFakeClient(t, m, "ctrl-1", srv.URL)

	m.StopAllAnimations("ctrl-1")
	if !awaitCond(t, 3*time.Second, v.allSegsOffAndSolid) {
		t.Fatalf("controller never reached the neutral state: %+v", v.segState(0))
	}
}

// Manager: a locate with a preset running takes the device over, plays the
// band on the mapping's range, and settles back to the neutral state.
func TestLocateContainer_TakesOverAndSettles(t *testing.T) {
	v := newVendorFake(t, 3)
	v.total = 12 // so the mapping's range fits the declared output
	v.seedSeg(0, true, 9)
	srv := v.server(t)

	m := NewManager(&simplelib.Config{}, &mappingStore{mappings: []models.LEDMapping{{
		MappingUUID:    "map-1",
		ControllerUUID: "ctrl-1",
		PixelStart:     1,
		PixelEnd:       5,
		Output:         0,
	}}})
	addFakeClient(t, m, "ctrl-1", srv.URL)

	done := m.LocateContainer("container-1", "#FFD500", 1)
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("locate never finished")
	}
	if !v.allSegsOffAndSolid() {
		t.Errorf("box not neutral after locate settled: %+v", v.segState(0))
	}
	// The band must have run on the mapping's range (0-based global 1..5),
	// not the whole 12-pixel strip.
	created := v.postsToSeg(1)
	if len(created) == 0 {
		t.Fatal("no temp segment was created for the locate band")
	}
	if st, _ := asInt(created[0]["start"]); st != 1 {
		t.Errorf("locate temp segment start = %d, want 1 (the mapping range, not the whole strip)", st)
	}
	if sp, _ := asInt(created[0]["stop"]); sp != 5 {
		t.Errorf("locate temp segment stop = %d, want 5", sp)
	}
}
