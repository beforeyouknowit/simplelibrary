package wled

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// awaitCond polls cond until it is true or the timeout elapses.
func awaitCond(t *testing.T, timeout time.Duration, cond func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return cond()
}

// newFakeWLED starts a fake WLED WebSocket server counting successful
// upgrades. If dropImmediately is set, the server closes each connection
// right after the upgrade (to force a real disconnect); otherwise it holds
// the connection open, sending a state message every 50ms.
func newFakeWLED(t *testing.T, dials *int64, dropImmediately bool) *httptest.Server {
	t.Helper()
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ws" {
			http.NotFound(w, r)
			return
		}
		atomic.AddInt64(dials, 1)
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		if dropImmediately {
			conn.Close()
			return
		}
		msg := []byte(`{"bri":255,"on":true,"idx":0}`)
		for {
			if err := conn.WriteMessage(websocket.TextMessage, msg); err != nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// Regression: many concurrent writers on one WLED WebSocket must
// not panic. gorilla/websocket aborts the process on two concurrent writes
// to one conn; the held "highlight available" pulse loops (250 ms ticks) and
// the manager's own SetPower/SetColor/SetSegment writes now race constantly,
// so every write is serialised on writeMu. Pre-fix this test crashed the
// whole process (the dev server died on the first 12-candidate held request).
func TestSendWebSocketMessage_ConcurrentWriters(t *testing.T) {
	var msgs int64
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
			atomic.AddInt64(&msgs, 1)
		}
	}))
	t.Cleanup(srv.Close)

	c := NewWLEDClient(srv.URL, "concurrent-ctrl")
	if err := c.ConnectWebSocket(); err != nil {
		t.Fatalf("ConnectWebSocket: %v", err)
	}
	if !awaitCond(t, 2*time.Second, c.IsConnected) {
		t.Fatal("client never reported connected")
	}

	// 8 goroutines × 50 messages, no coordination: with the mutex this is a
	// serialised burst; without it gorilla panics the process (the test
	// binary dies, so a PASS here is the regression proof).
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				if err := c.SetBrightness(128); err != nil {
					return // disconnected mid-test (shutdown) — stop, no retry storm
				}
			}
		}()
	}
	wg.Wait()
	c.Close()

	if got := atomic.LoadInt64(&msgs); got == 0 {
		t.Error("no messages received by the fake WLED — the writers never landed")
	}
}

// Regression: a read error caused by our own Close() must NOT spawn a
// reconnect. Pre-fix, Close() would log "reconnecting..." and start a
// reconnect goroutine that immediately dies (and, with a short interval,
// dials again).
func TestReadLoop_NoReconnectAfterClose(t *testing.T) {
	var dials int64
	srv := newFakeWLED(t, &dials, false)

	c := NewWLEDClient(srv.URL, "test-ctrl")
	// Short enough that a stray post-Close reconnect would dial again well
	// before we assert below (the default is 10s, which the test window
	// would miss).
	c.reconnectInterval = 50 * time.Millisecond

	if err := c.ConnectWebSocket(); err != nil {
		t.Fatalf("ConnectWebSocket: %v", err)
	}
	if !awaitCond(t, 2*time.Second, c.IsConnected) {
		t.Fatal("client never reported connected")
	}
	time.Sleep(100 * time.Millisecond) // let readLoop settle

	c.Close()
	time.Sleep(100 * time.Millisecond) // let readLoop observe the close

	baseline := atomic.LoadInt64(&dials)
	time.Sleep(300 * time.Millisecond)

	if got := atomic.LoadInt64(&dials); got != baseline {
		t.Errorf("reconnect after Close(): dials=%d, baseline=%d", got, baseline)
	}
}

// Regression: the locate fade-out must be BOUNDED. The original
// `for bri := uint8(255); bri > 0; bri -= 26` loop wrapped on uint8
// underflow (0-26 = 230) and never terminated — `close(done)` was
// unreachable, so PlayLocateAnimation's done channel never closed (and on
// real hardware the strip's brightness cycled forever instead of fading).
func TestPlayLocateAnimation_FadeOutBounded(t *testing.T) {
	var msgs int64
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
			atomic.AddInt64(&msgs, 1)
		}
	}))
	t.Cleanup(srv.Close)

	c := NewWLEDClient(srv.URL, "fade-ctrl")
	if err := c.ConnectWebSocket(); err != nil {
		t.Fatalf("ConnectWebSocket: %v", err)
	}
	if !awaitCond(t, 2*time.Second, c.IsConnected) {
		t.Fatal("client never reported connected")
	}

	// out=0: let the device route (this test's strip is a single output)
	done, err := c.PlayLocateAnimation(0, 0, 5, "#FFD500", 1, 0)
	if err != nil {
		t.Fatalf("PlayLocateAnimation: %v", err)
	}

	// 1s hold + 10×200ms fade ≈ 3.1s — generous window; the unbounded loop
	// would time out here forever.
	select {
	case <-done:
	case <-time.After(8 * time.Second):
		t.Fatal("done channel never closed (unbounded fade-out loop?)")
	}

	// Bounded wire traffic: 1 start + 10 fade steps + 1 final off = 12.
	if got := atomic.LoadInt64(&msgs); got > 15 {
		t.Errorf("fade sent %d client→server messages, want ≤ 15 (unbounded loop?)", got)
	}
	c.Close()
}

// A genuine server-side disconnect must still trigger reconnection, and a
// subsequent Close() must stop the reconnect attempts.
func TestReadLoop_ReconnectsOnRealDisconnect(t *testing.T) {
	var dials int64
	srv := newFakeWLED(t, &dials, true)

	c := NewWLEDClient(srv.URL, "flaky-ctrl")
	c.reconnectInterval = 10 * time.Millisecond

	if err := c.ConnectWebSocket(); err != nil {
		t.Fatalf("ConnectWebSocket: %v", err)
	}

	if !awaitCond(t, 2*time.Second, func() bool { return atomic.LoadInt64(&dials) >= 2 }) {
		t.Fatalf("expected reconnection after real disconnect; dials=%d", atomic.LoadInt64(&dials))
	}

	c.Close()
	time.Sleep(100 * time.Millisecond)

	baseline := atomic.LoadInt64(&dials)
	time.Sleep(300 * time.Millisecond)

	if got := atomic.LoadInt64(&dials); got != baseline {
		t.Errorf("reconnect after Close(): dials=%d, baseline=%d", got, baseline)
	}
}
