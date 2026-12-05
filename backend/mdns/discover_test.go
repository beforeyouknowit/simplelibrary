package mdns

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/hashicorp/mdns"

	simplelib "simplelibrary/config"
	"simplelibrary/database"
	"simplelibrary/internal/devctl"
	"simplelibrary/models"
	"simplelibrary/wled"
)

// devWLEDURL is the bench controller's base URL (DEV_WLED_CONTROLLER_IP in
// the project .env, a documentation-range IP when unset). The registry
// lifecycle tests below need one consistent "box" address that is never a
// real machine.
var devWLEDURL = devctl.WLEDControllerURL()

// newTestDiscoverer builds a Discoverer with an env-driven config. The store
// and WLED manager are left nil: the reader-loop tests below feed entries
// that carry neither a WLED service name nor an address, so handleEntry
// returns at its gates before touching either dependency.
func newTestDiscoverer(t *testing.T) *Discoverer {
	t.Helper()
	t.Setenv("APP_ENV", "development") // NewConfig fails fast without a valid APP_ENV
	cfg, err := simplelib.NewConfig()
	if err != nil {
		t.Fatalf("NewConfig: %v", err)
	}
	return NewDiscoverer(cfg, nil, nil)
}

// newTestDiscovererFull builds a Discoverer backed by a real temp-file
// SQLite store and a real WLED manager, for end-to-end adoption tests.
func newTestDiscovererFull(t *testing.T) (*Discoverer, database.Store, *wled.Manager) {
	t.Helper()
	t.Setenv("APP_ENV", "development") // NewConfig fails fast without a valid APP_ENV
	cfg, err := simplelib.NewConfig()
	if err != nil {
		t.Fatalf("NewConfig: %v", err)
	}
	cfg.Database.SQLite.Path = filepath.Join(t.TempDir(), "mdns-test.db")
	store, err := database.NewSQLiteStore(cfg)
	if err != nil {
		t.Fatalf("NewSQLiteStore: %v", err)
	}
	if err := store.Initialize(context.Background()); err != nil {
		t.Fatalf("store Initialize: %v", err)
	}
	t.Cleanup(func() { store.Close(context.Background()) })
	mgr := wled.NewManager(cfg, store)
	t.Cleanup(mgr.Stop)
	return NewDiscoverer(cfg, store, mgr), store, mgr
}

// Regression: Stop() on a discoverer that was never started must return
// immediately (it used to wait on a scanDone channel that no scan loop
// would ever close, stalling shutdown for the full 3s safety timeout).
func TestStopNeverStartedReturnsImmediately(t *testing.T) {
	d := newTestDiscoverer(t)

	start := time.Now()
	d.Stop()

	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Errorf("Stop() on never-started discoverer took %v; want < 500ms", elapsed)
	}
}

// Regression (shutdown stall): with mDNS disabled, Start() returns early
// without starting a scan loop, so Stop() must not wait out the 3s
// safety timeout.
func TestStopDisabledReturnsImmediately(t *testing.T) {
	t.Setenv("APP_ENV", "development") // NewConfig fails fast without a valid APP_ENV
	cfg, err := simplelib.NewConfig()
	if err != nil {
		t.Fatalf("NewConfig: %v", err)
	}
	cfg.MDNS.Enabled = false

	d := NewDiscoverer(cfg, nil, nil)
	if err := d.Start(); err != nil {
		t.Fatalf("Start() with mDNS disabled: %v", err)
	}

	start := time.Now()
	d.Stop()

	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Errorf("Stop() after disabled Start() took %v; want < 500ms", elapsed)
	}
}

// The entry reader must exit (closing its done channel) once the query is
// signalled complete, draining any entries still buffered in the channel
// first. handleEntry no-ops on these entries (no WLED service name, no
// address) before touching the nil store / WLED manager.
func TestEntryReader_ExitsOnQueryDoneAndDrains(t *testing.T) {
	d := newTestDiscoverer(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	entries := make(chan *mdns.ServiceEntry, 2)
	queryDone := make(chan struct{})

	// Trailing dot is normal for mDNS names; handleEntry trims it.
	entries <- &mdns.ServiceEntry{Host: "drain-test.local."}
	entries <- &mdns.ServiceEntry{Host: "drain-test.local."}

	done := d.startEntryReader(ctx, entries, queryDone)
	close(queryDone)

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("entry reader did not exit after queryDone closed")
	}
}

// The entry reader must exit promptly when its context is cancelled, even
// if the (uncancellable) mdns query keeps running.
func TestEntryReader_ExitsOnCancel(t *testing.T) {
	d := newTestDiscoverer(t)

	ctx, cancel := context.WithCancel(context.Background())

	entries := make(chan *mdns.ServiceEntry, 2)
	queryDone := make(chan struct{})
	defer close(queryDone)

	entries <- &mdns.ServiceEntry{Host: "drain-test.local."}

	done := d.startEntryReader(ctx, entries, queryDone)
	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("entry reader did not exit after context cancel")
	}
}

// First gate: the hashicorp library zone-dumps every service a responding
// device advertises, so entries must be filtered to _wled._tcp by their
// DNS record name (a completed entry's Name is "instance.<service>.<domain>").
func TestIsWLEDService(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{"My WLED._wled._tcp.local.", true},
		{"my wled._wled._tcp.local", true},
		{"MY WLED._WLED._TCP.LOCAL.", true},
		{"a.b._wled._tcp.local.", true}, // dotted instance name
		{"Living Room APE._airplay._tcp.local.", false},
		{"Users-MacBook-Pro._companion-link._tcp.local.", false},
		{"00602F8666FF0000._hap._tcp.local.", false},
		{"Canonb0aa6e._ipps._tcp.local.", false},
		{"den.local.", false}, // bare hostname (never completes, but never WLED)
		{"", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isWLEDService(&mdns.ServiceEntry{Name: tc.name}); got != tc.want {
				t.Errorf("isWLEDService(%q) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}

// The base URL must use the advertised SRV port (custom ports included) and
// bracket IPv6 addresses; port 80 is the WLED default and stays implicit.
func TestWledBaseURL(t *testing.T) {
	cases := []struct {
		ip   string
		port int
		want string
	}{
		{"192.0.2.10", 80, "http://192.0.2.10"},
		{"192.0.2.10", 0, "http://192.0.2.10"},
		{"192.0.2.10", 8080, "http://192.0.2.10:8080"},
		{"fe80::1", 80, "http://[fe80::1]"},
		{"fe80::1", 8080, "http://[fe80::1]:8080"},
	}
	for _, tc := range cases {
		if got := wledBaseURL(net.ParseIP(tc.ip), tc.port); got != tc.want {
			t.Errorf("wledBaseURL(%s, %d) = %q, want %q", tc.ip, tc.port, got, tc.want)
		}
	}
}

// Second gate: only an unambiguous WLED /json verifies — a top-level state
// object plus an identity object in EITHER firmware era (legacy "wled" ≤0.14
// or restructured "info" 0.15+/forks; both carry name + ver).
func TestProbeWLEDURL(t *testing.T) {
	fast := &http.Client{Timeout: 200 * time.Millisecond}

	jsonServer := func(body string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/json" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, body)
		}))
	}

	t.Run("accepts legacy wled identity object", func(t *testing.T) {
		srv := jsonServer(`{"wled":{"name":"Test","ver":"0.14.3"},"state":{"on":true}}`)
		defer srv.Close()
		p := ProbeWLEDURL(fast, srv.URL)
		if !p.Valid() {
			t.Fatal("expected a legacy WLED /json to verify")
		}
		if p.Name != "Test" || p.Version != "0.14.3" {
			t.Errorf("identity = %q %q, want Test 0.14.3", p.Name, p.Version)
		}
	})

	t.Run("accepts restructured info identity object", func(t *testing.T) {
		srv := jsonServer(`{"info":{"name":"WLED-VendorFork","ver":"16.0.1"},"state":{"on":true,"seg":[{"id":0}]}}`)
		defer srv.Close()
		p := ProbeWLEDURL(fast, srv.URL)
		if !p.Valid() {
			t.Fatal("expected a 0.15+ / fork WLED /json to verify")
		}
		if p.Name != "WLED-VendorFork" || p.Version != "16.0.1" {
			t.Errorf("identity = %q %q, want WLED-VendorFork 16.0.1", p.Name, p.Version)
		}
	})

	t.Run("accepts version-only identity", func(t *testing.T) {
		srv := jsonServer(`{"wled":{"ver":"0.12.9"},"state":{}}`)
		defer srv.Close()
		if !ProbeWLEDURL(fast, srv.URL).Valid() {
			t.Error("expected a version-only identity to verify")
		}
	})

	t.Run("rejects state without any identity object", func(t *testing.T) {
		srv := jsonServer(`{"state":{"on":true}}`)
		defer srv.Close()
		if ProbeWLEDURL(fast, srv.URL).Valid() {
			t.Error("state alone is not a WLED signature")
		}
	})

	t.Run("rejects identity object without state", func(t *testing.T) {
		srv := jsonServer(`{"info":{"name":"X","ver":"1"}}`)
		defer srv.Close()
		if ProbeWLEDURL(fast, srv.URL).Valid() {
			t.Error("an arbitrary JSON doc with an info key must not verify without state")
		}
	})

	t.Run("rejects empty identity objects", func(t *testing.T) {
		srv := jsonServer(`{"wled":{},"info":{},"state":{}}`)
		defer srv.Close()
		if ProbeWLEDURL(fast, srv.URL).Valid() {
			t.Error("empty identity objects must not verify")
		}
	})

	t.Run("rejects 404", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.NotFound(w, r)
		}))
		defer srv.Close()
		if ProbeWLEDURL(fast, srv.URL).Valid() {
			t.Error("expected a 404 to fail verification")
		}
	})

	t.Run("rejects unrelated json", func(t *testing.T) {
		srv := jsonServer(`{"foo":1}`)
		defer srv.Close()
		if ProbeWLEDURL(fast, srv.URL).Valid() {
			t.Error("expected unrelated JSON to fail verification")
		}
	})

	t.Run("rejects html", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, "<html><body>not a wled</body></html>")
		}))
		defer srv.Close()
		if ProbeWLEDURL(fast, srv.URL).Valid() {
			t.Error("expected HTML to fail verification")
		}
	})

	t.Run("rejects timeout", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(time.Second) // slower than the client's timeout
		}))
		defer srv.Close()
		if ProbeWLEDURL(fast, srv.URL).Valid() {
			t.Error("expected a slow device to fail verification")
		}
	})
}

// End-to-end: a discovered device that passes BOTH gates is NOT adopted —
// adoption is the user's explicit choice. It must land in the in-memory
// available registry with the device-reported identity, leave the store
// untouched, and be marked known (regression: before the gates, every
// zone-dumped device — iPhones, Hue bridges, printers — was adopted).
func TestHandleEntry_RegistersAvailableWithoutAdopting(t *testing.T) {
	d, store, _ := newTestDiscovererFull(t)

	srv := newFakeWLEDServer(t, true)
	port, _ := strconv.Atoi(mustPort(t, srv))

	d.handleEntry(&mdns.ServiceEntry{
		Name:   "Fake WLED._wled._tcp.local.",
		Host:   "fake-wled.local.",
		AddrV4: net.ParseIP("127.0.0.1"),
		Port:   port,
	})

	ctrls, err := store.ListLEDControllers(context.Background())
	if err != nil {
		t.Fatalf("ListLEDControllers: %v", err)
	}
	if len(ctrls) != 0 {
		t.Fatalf("discovery must never write the database, got %d controller row(s)", len(ctrls))
	}

	discovered := d.GetDiscovered()
	if len(discovered) != 1 {
		t.Fatalf("expected one available entry, got %d", len(discovered))
	}
	entry := discovered[0]
	if entry.Name != "Fake WLED" {
		t.Errorf("available name = %q, want Fake WLED", entry.Name)
	}
	if entry.AvahiName != "fake-wled.local" {
		t.Errorf("avahi = %q, want fake-wled.local", entry.AvahiName)
	}
	if want := "http://127.0.0.1:" + mustPort(t, srv); entry.LANURL != want {
		t.Errorf("LANURL = %q, want %q", entry.LANURL, want)
	}
}

// A discovered box the user already adopted keeps its single row (the URL
// silently refreshed to the box's current address) and never enters the
// available registry.
func TestHandleEntry_UpdatesExistingAdopted(t *testing.T) {
	d, store, _ := newTestDiscovererFull(t)

	if err := store.CreateLEDController(context.Background(), &models.LEDController{
		ControllerUUID: "ctrl-existing",
		Name:           "fake-wled.local",
		AvahiName:      "fake-wled.local",
		LANURL:         "http://192.0.2.99",
		ControllerType: models.LEDControllerWLED,
		ConnectionType: "websocket",
	}); err != nil {
		t.Fatalf("seed controller: %v", err)
	}

	srv := newFakeWLEDServer(t, true)
	port, _ := strconv.Atoi(mustPort(t, srv))
	d.handleEntry(&mdns.ServiceEntry{
		Name:   "Fake WLED._wled._tcp.local.",
		Host:   "fake-wled.local.",
		AddrV4: net.ParseIP("127.0.0.1"),
		Port:   port,
	})

	ctrls, err := store.ListLEDControllers(context.Background())
	if err != nil || len(ctrls) != 1 {
		t.Fatalf("controllers = %d (err %v), want 1 (the pre-existing row)", len(ctrls), err)
	}
	if want := "http://127.0.0.1:" + mustPort(t, srv); ctrls[0].LANURL != want {
		t.Errorf("LANURL = %q, want %q (the row's URL should track the box)", ctrls[0].LANURL, want)
	}
	if got := d.GetDiscovered(); len(got) != 0 {
		t.Errorf("an adopted box must not be offered as available: %v", got)
	}
}

// The available registry honours the user's choices: a declined (abandoned)
// box is never recorded, re-adopting clears the decline, and the
// name/avahi/IP spellings of one physical box all match — including a
// user-typed URL with a non-default port.
func TestDiscoveredRegistryLifecycle(t *testing.T) {
	d := newTestDiscoverer(t)

	d.MarkDeclined("my wled", "my-wled.local", devWLEDURL)
	d.RegisterDiscovered("my-wled.local", WLEDProbe{Name: "my wled"}, devWLEDURL)
	if got := d.GetDiscovered(); len(got) != 0 {
		t.Fatalf("a declined box must not be re-offered: %v", got)
	}

	d.MarkAdopted("my wled", "my-wled.local", devWLEDURL)
	d.RegisterDiscovered("my-wled.local", WLEDProbe{Name: "my wled"}, devWLEDURL)
	if got := d.GetDiscovered(); len(got) != 1 {
		t.Fatalf("re-adopting must clear the declined record: %v", got)
	}

	// The same box re-announced under a different mDNS name but the same IP
	// must still match the adoption for pruning.
	d.RegisterDiscovered("other.local", WLEDProbe{Name: "Other"}, devWLEDURL)
	d.MarkAdopted("", "", devWLEDURL+":80")
	if got := d.GetDiscovered(); len(got) != 0 {
		t.Fatalf("MarkAdopted by URL must prune every spelling of that box: %v", got)
	}
}

// End-to-end: a device that ADVERTISES _wled._tcp but is not actually a WLED
// server (the "impostor" case) must NOT be recorded as available; the failed
// probe means the next scan simply retries it (a real WLED that was asleep
// must not be blackholed).
func TestHandleEntry_RejectsNonWLEDServer(t *testing.T) {
	d, store, _ := newTestDiscovererFull(t)

	srv := newFakeWLEDServer(t, false) // 404s on /json
	port, _ := strconv.Atoi(mustPort(t, srv))

	d.handleEntry(&mdns.ServiceEntry{
		Name:   "Impostor._wled._tcp.local.",
		Host:   "impostor.local.",
		AddrV4: net.ParseIP("127.0.0.1"),
		Port:   port,
	})

	ctrls, err := store.ListLEDControllers(context.Background())
	if err != nil {
		t.Fatalf("ListLEDControllers: %v", err)
	}
	if len(ctrls) != 0 {
		t.Fatalf("a non-WLED device must not be adopted, got %d controllers", len(ctrls))
	}
	if got := d.GetDiscovered(); len(got) != 0 {
		t.Errorf("a non-WLED device must not appear as available: %v", got)
	}
}

// Non-WLED service entries are rejected before touching the store or the
// WLED manager (nil here on purpose — reaching them would panic).
func TestHandleEntry_IgnoresNonWLEDService(t *testing.T) {
	d := newTestDiscoverer(t)

	d.handleEntry(&mdns.ServiceEntry{
		Name:   "Living Room APE._airplay._tcp.local.",
		Host:   "Living-Room-APE.local.",
		AddrV4: net.ParseIP("192.0.2.127"),
		Port:   7000,
	})
}

// The abandoned (declined) record is session-scoped: it suppresses the box
// while the discovery session runs, but a session restart wipes it, so the
// box can be offered again.
func TestResetRegistryReoffersAbandonedBox(t *testing.T) {
	d := newTestDiscoverer(t)

	// 192.0.2.51 on purpose: devWLEDURL falls back to 192.0.2.50 when no
	// DEV_WLED_CONTROLLER_IP is set, and the suppression keys on the URL —
	// the "other" box must not share the declined box's address.
	d.RegisterDiscovered("other.local", WLEDProbe{Name: "Other"}, "http://192.0.2.51")
	d.MarkDeclined("my wled", "my-wled.local", devWLEDURL)
	d.RegisterDiscovered("my-wled.local", WLEDProbe{Name: "my wled"}, devWLEDURL)
	if got := d.GetDiscovered(); len(got) != 1 || got[0].Hostname != "other.local" {
		t.Fatalf("the declined box must stay suppressed before the reset: %v", got)
	}

	d.ResetRegistry()
	if got := d.GetDiscovered(); len(got) != 0 {
		t.Fatalf("the reset must clear the available list: %v", got)
	}
	d.RegisterDiscovered("my-wled.local", WLEDProbe{Name: "my wled"}, devWLEDURL)
	if got := d.GetDiscovered(); len(got) != 1 || got[0].Hostname != "my-wled.local" {
		t.Fatalf("the abandoned box must be offerable again after the reset: %v", got)
	}
}

// The user's field scenario, end to end through the scan path: the box is
// discovered and offered, the user abandons it (suppressed for the session —
// no re-pop on the next scan), the user toggles mDNS off → on (a session
// restart = registry reset), and the fresh sweep offers the box again.
func TestAbandonedBoxReofferedAfterDiscoveryRestart(t *testing.T) {
	d, _, _ := newTestDiscovererFull(t)

	srv := newFakeWLEDServer(t, true)
	portStr := mustPort(t, srv)
	port, _ := strconv.Atoi(portStr)
	entry := &mdns.ServiceEntry{
		Name:   "Fake WLED._wled._tcp.local.",
		Host:   "fake-wled.local.",
		AddrV4: net.ParseIP("127.0.0.1"),
		Port:   port,
	}

	d.handleEntry(entry)
	if got := d.GetDiscovered(); len(got) != 1 {
		t.Fatalf("the first sweep must offer the box, got %v", got)
	}

	// The user abandons the box; the running session must not re-pop it.
	d.MarkDeclined("Fake WLED", "fake-wled.local", "http://127.0.0.1:"+portStr)
	d.handleEntry(entry)
	if got := d.GetDiscovered(); len(got) != 0 {
		t.Fatalf("an abandoned box must not re-pop on the next scan: %v", got)
	}

	// The user toggles mDNS off → on: the session restarts and the fresh
	// sweep offers the box again.
	d.ResetRegistry()
	d.handleEntry(entry)
	if got := d.GetDiscovered(); len(got) != 1 {
		t.Fatalf("re-enabling discovery must offer the abandoned box again: %v", got)
	}
}

// Regression (the old one-way \"known\" ratchet): once a box had been
// verified, every later scan skipped it outright, so a box that moved to a
// new address kept its stale URL forever. Rescans must now re-probe and keep
// both available entries and adopted rows tracking the box's address.
func TestHandleEntry_TracksMovedBox(t *testing.T) {
	srvA := newFakeWLEDServer(t, true)
	srvB := newFakeWLEDServer(t, true)
	portA, _ := strconv.Atoi(mustPort(t, srvA))
	portB, _ := strconv.Atoi(mustPort(t, srvB))

	entry := func(port int) *mdns.ServiceEntry {
		return &mdns.ServiceEntry{
			Name:   "Fake WLED._wled._tcp.local.",
			Host:   "fake-wled.local.",
			AddrV4: net.ParseIP("127.0.0.1"),
			Port:   port,
		}
	}

	t.Run("available entry tracks the box's address", func(t *testing.T) {
		d, _, _ := newTestDiscovererFull(t)
		d.handleEntry(entry(portA))
		if got := d.GetDiscovered(); len(got) != 1 || got[0].LANURL != "http://127.0.0.1:"+mustPort(t, srvA) {
			t.Fatalf("first sweep: %v", got)
		}
		d.handleEntry(entry(portB)) // the box "moved"
		if got := d.GetDiscovered(); len(got) != 1 || got[0].LANURL != "http://127.0.0.1:"+mustPort(t, srvB) {
			t.Fatalf("the moved box must refresh its recorded URL: %v", got)
		}
	})

	t.Run("adopted row tracks the box's address", func(t *testing.T) {
		d, store, _ := newTestDiscovererFull(t)
		if err := store.CreateLEDController(context.Background(), &models.LEDController{
			ControllerUUID: "ctrl-moved", Name: "fake-wled.local", AvahiName: "fake-wled.local",
			LANURL: "http://192.0.2.99", ControllerType: models.LEDControllerWLED, ConnectionType: "websocket",
		}); err != nil {
			t.Fatalf("seed controller: %v", err)
		}
		d.handleEntry(entry(portA))
		rows, err := store.ListLEDControllers(context.Background())
		if err != nil || len(rows) != 1 || rows[0].LANURL != "http://127.0.0.1:"+mustPort(t, srvA) {
			t.Fatalf("first sweep: %v (err %v)", rows, err)
		}
		d.handleEntry(entry(portB))
		rows, err = store.ListLEDControllers(context.Background())
		if err != nil || len(rows) != 1 || rows[0].LANURL != "http://127.0.0.1:"+mustPort(t, srvB) {
			t.Fatalf("the moved box must refresh the adopted row's URL: %v (err %v)", rows, err)
		}
	})
}

// newFakeWLEDServer serves a fake WLED (wledServer=true: /json returns a WLED
// state and /ws upgrades) or an impostor that merely advertises the service
// (wledServer=false: /json 404s, no /ws).
func newFakeWLEDServer(t *testing.T, wledServer bool) *httptest.Server {
	t.Helper()
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ws":
			if !wledServer {
				http.NotFound(w, r)
				return
			}
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"bri":255,"on":true,"idx":0}`)); err != nil {
				return
			}
			for {
				if _, _, err := conn.ReadMessage(); err != nil {
					return
				}
			}
		case "/json":
			if !wledServer {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			// Realistic /json shape: a top-level state object (every firmware
			// era) plus the legacy wled identity object.
			fmt.Fprint(w, `{"wled":{"name":"Fake WLED","ver":"0.14.3"},"state":{"on":true,"seg":[{"id":0}]}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// mustPort extracts the port from an httptest server URL.
func mustPort(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	_, port, err := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatalf("parse test server URL %q: %v", srv.URL, err)
	}
	return port
}

// The discovery notifier fires only when the in-memory registry ACTUALLY
// changes (new box, moved box, prune-by-adopt, abandon, live reset) and stays
// silent on steady-state calls — otherwise the every-scan MarkAdopted path
// would nudge the UI on every 30 s tick. The callback is invoked
// synchronously, so the reasons accumulate on the test's own goroutine.
func TestDiscoveryNotifierFiresOnRegistryChanges(t *testing.T) {
	d := newTestDiscoverer(t)

	var events []string
	d.SetDiscoveryNotifier(func(reason string) {
		events = append(events, reason)
	})

	// New box → "discovered"; the identical rescan → silent.
	d.RegisterDiscovered("wled-a.local", WLEDProbe{Name: "WLED-A"}, "http://192.0.2.10")
	if len(events) != 1 || events[0] != "discovered" {
		t.Fatalf("new box must fire discovered, got %v", events)
	}
	d.RegisterDiscovered("wled-a.local", WLEDProbe{Name: "WLED-A"}, "http://192.0.2.10")
	if len(events) != 1 {
		t.Fatalf("steady-state re-registration must stay silent, got %v", events)
	}

	// A box that moved (new URL) → "discovered" again.
	d.RegisterDiscovered("wled-a.local", WLEDProbe{Name: "WLED-A"}, "http://192.0.2.11")
	if len(events) != 2 || events[1] != "discovered" {
		t.Fatalf("moved box must fire discovered, got %v", events)
	}

	// An adopt that prunes the available entry → "adopted"; the steady
	// re-adopt that the scan path runs on every tick → silent.
	d.MarkAdopted("WLED-A", "wled-a.local", "http://192.0.2.11")
	if len(events) != 3 || events[2] != "adopted" {
		t.Fatalf("pruning adopt must fire adopted, got %v", events)
	}
	d.MarkAdopted("WLED-A", "wled-a.local", "http://192.0.2.11")
	if len(events) != 3 {
		t.Fatalf("no-op re-adopt (every-scan path) must stay silent, got %v", events)
	}

	// Re-offer then abandon → "declined"; abandoning the same box again →
	// silent.
	d.RegisterDiscovered("wled-b.local", WLEDProbe{Name: "WLED-B"}, "http://192.0.2.20")
	d.MarkDeclined("WLED-B", "wled-b.local", "http://192.0.2.20")
	if len(events) != 5 || events[3] != "discovered" || events[4] != "declined" {
		t.Fatalf("expected re-offer then abandon, got %v", events)
	}
	d.MarkDeclined("WLED-B", "wled-b.local", "http://192.0.2.20")
	if len(events) != 5 {
		t.Fatalf("re-declining the same box must stay silent, got %v", events)
	}

	// Resetting a populated session → "reset"; resetting an empty one →
	// silent.
	d.ResetRegistry()
	if len(events) != 6 || events[5] != "reset" {
		t.Fatalf("populated reset must fire reset, got %v", events)
	}
	d.ResetRegistry()
	if len(events) != 6 {
		t.Fatalf("empty reset must stay silent, got %v", events)
	}
}
