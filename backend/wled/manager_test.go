// Unit tests for the live connection-status plumbing: the client's
// transition callback, the manager's status snapshot, and the notifier.
package wled

import (
	"context"
	"testing"
	"time"

	simplelib "simplelibrary/config"
	"simplelibrary/database"
	"simplelibrary/models"
)

func newTestManager(t *testing.T) *Manager {
	t.Helper()
	return NewManager(&simplelib.Config{}, nil)
}

// addClient registers a client directly in the manager's map, mirroring the
// real registration path (wire the status notifier before any connect) with
// no network: NewWLEDClient does not dial until ConnectWebSocket is called.
func addClient(t *testing.T, m *Manager, uuid, name string) *Client {
	t.Helper()
	c := NewWLEDClient("http://127.0.0.1:1", name)
	m.mu.Lock()
	m.clients[uuid] = c
	c.onStatusChange = m.notifyStatus
	m.mu.Unlock()
	return c
}

// fakeStore implements database.Store by embedding the interface (every
// promoted method is unused and would panic if called) and overriding only
// ListLEDControllers — the single method Start() depends on. This lets the
// start-up gate be exercised without a real database or any network.
type fakeStore struct {
	database.Store
	controllers []models.LEDController
}

func (f *fakeStore) ListLEDControllers(ctx context.Context) ([]models.LEDController, error) {
	return f.controllers, nil
}

// mappingStore is the same embed-the-interface fake, overriding the single
// method LocateContainer/HighlightLocation depend on.
type mappingStore struct {
	database.Store
	mappings []models.LEDMapping
}

func (f *mappingStore) ListLEDMappingsByContainer(ctx context.Context, containerUUID string) ([]models.LEDMapping, error) {
	return f.mappings, nil
}

func TestActiveHighlightsRegistry(t *testing.T) {
	m := newTestManager(t)

	// Track a highlight: visible, with the duration + 5s expiry bound.
	m.trackHighlight("container-a", "#FFD500", 10)
	hs := m.ActiveHighlights()
	if len(hs) != 1 || hs[0].ContainerUUID != "container-a" || hs[0].ColorHex != "#FFD500" {
		t.Fatalf("ActiveHighlights after track = %+v, want one container-a/#FFD500 entry", hs)
	}
	if delta := hs[0].ExpiresAt.Sub(hs[0].StartedAt); delta != 15*time.Second {
		t.Errorf("expiry bound = %v, want 15s (10s duration + fade + margin)", delta)
	}

	// A second key is additive; re-tracking the same key replaces the entry.
	m.trackHighlight("container-b", "#00FF00", 5)
	if got := len(m.ActiveHighlights()); got != 2 {
		t.Fatalf("two tracked highlights = %d, want 2", got)
	}
	m.trackHighlight("container-a", "#00FF00", 5)
	for _, h := range m.ActiveHighlights() {
		if h.ContainerUUID == "container-a" && h.ColorHex != "#00FF00" {
			t.Errorf("re-track of container-a = %+v, want the replaced #00FF00 entry", h)
		}
	}

	// Untrack removes.
	m.untrackHighlight("container-b")
	if got := len(m.ActiveHighlights()); got != 1 {
		t.Fatalf("after untrack = %d, want 1", got)
	}

	// Expired entries are pruned on read (and out of the map itself).
	m.hlMu.Lock()
	m.activeHighlights["stale"] = ActiveHighlight{
		ContainerUUID: "stale",
		StartedAt:     time.Now().Add(-2 * time.Hour),
		ExpiresAt:     time.Now().Add(-time.Hour),
	}
	m.hlMu.Unlock()
	if got := len(m.ActiveHighlights()); got != 1 {
		t.Fatalf("ActiveHighlights with one expired entry = %d, want 1 (pruned)", got)
	}
	m.hlMu.Lock()
	_, stillThere := m.activeHighlights["stale"]
	m.hlMu.Unlock()
	if stillThere {
		t.Errorf("expired entry was not pruned from the map")
	}
}

func TestLocateContainerTracksAndUntracksHighlight(t *testing.T) {
	m := NewManager(&simplelib.Config{}, &mappingStore{mappings: []models.LEDMapping{{
		MappingUUID: "map-1", BelongsToContainer: "container-1", ControllerUUID: "controller-1",
		PixelStart: 0, PixelEnd: 9,
	}}})
	addClient(t, m, "controller-1", "Test Controller") // registered but never connected — sends fail fast

	done := m.LocateContainer("container-1", "#FFD500", 1)

	// Tracked immediately after start…
	if got := m.ActiveHighlights(); len(got) != 1 || got[0].ContainerUUID != "container-1" {
		t.Fatalf("ActiveHighlights right after start = %+v, want one container-1 entry", got)
	}

	// …and untracked once the animation's done channel closes (a disconnected
	// client fails its first HTTP send immediately, so this is fast).
	<-done
	deadline := time.Now().Add(5 * time.Second)
	for len(m.ActiveHighlights()) != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("highlight still tracked after done: %+v", m.ActiveHighlights())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestIsDevOnlyController(t *testing.T) {
	cases := []struct {
		name string
		env  simplelib.AppEnv
		ctrl string
		skip bool
	}{
		{"development, exact name", simplelib.AppEnvDevelopment, "Dev Test Controller", false},
		{"production, exact name", simplelib.AppEnvProduction, "Dev Test Controller", true},
		{"staging, exact name", simplelib.AppEnvStaging, "Dev Test Controller", true},
		{"production, case-insensitive", simplelib.AppEnvProduction, "dev test controller", true},
		{"production, surrounding whitespace", simplelib.AppEnvProduction, "  Dev Test Controller  ", true},
		{"production, other name", simplelib.AppEnvProduction, "Living Room", false},
		{"development, other name", simplelib.AppEnvDevelopment, "Living Room", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := NewManager(&simplelib.Config{AppEnv: tc.env}, nil)
			got := m.isDevOnlyController(&models.LEDController{Name: tc.ctrl})
			if got != tc.skip {
				t.Errorf("isDevOnlyController(%q, env=%s) = %v, want %v", tc.ctrl, tc.env, got, tc.skip)
			}
		})
	}
}

func TestStart_SkipsDevOnlyControllerOutsideDevelopment(t *testing.T) {
	devCtrl := models.LEDController{
		ControllerUUID: "dev-uuid",
		Name:           "Dev Test Controller",
		LANURL:         "http://127.0.0.1:1", // nothing listens — fails fast
	}
	realCtrl := models.LEDController{
		ControllerUUID: "real-uuid",
		Name:           "Living Room",
		LANURL:         "http://127.0.0.1:1",
	}

	statusUUIDs := func(m *Manager) map[string]bool {
		seen := map[string]bool{}
		for _, s := range m.ControllerStatuses() {
			seen[s.ControllerUUID] = true
		}
		return seen
	}

	// Production: the dev-only controller is skipped (no client, no dial); a
	// real controller is still dialed exactly as before.
	prod := NewManager(&simplelib.Config{AppEnv: simplelib.AppEnvProduction},
		&fakeStore{controllers: []models.LEDController{devCtrl, realCtrl}})
	if err := prod.Start(); err != nil {
		t.Fatalf("Start() in production: %v", err)
	}
	if seen := statusUUIDs(prod); seen["dev-uuid"] {
		t.Errorf("production must not manage the dev-only controller")
	}
	if seen := statusUUIDs(prod); !seen["real-uuid"] {
		t.Errorf("production should still manage a real controller")
	}

	// Staging: the same gate applies (also non-development).
	staging := NewManager(&simplelib.Config{AppEnv: simplelib.AppEnvStaging},
		&fakeStore{controllers: []models.LEDController{devCtrl}})
	if err := staging.Start(); err != nil {
		t.Fatalf("Start() in staging: %v", err)
	}
	if seen := statusUUIDs(staging); seen["dev-uuid"] {
		t.Errorf("staging must not manage the dev-only controller")
	}

	// Development: the dev-only controller is dialed like any other.
	dev := NewManager(&simplelib.Config{AppEnv: simplelib.AppEnvDevelopment},
		&fakeStore{controllers: []models.LEDController{devCtrl}})
	if err := dev.Start(); err != nil {
		t.Fatalf("Start() in development: %v", err)
	}
	if seen := statusUUIDs(dev); !seen["dev-uuid"] {
		t.Errorf("development should manage the dev-only controller")
	}
}

func TestControllerStatuses_ReflectsLiveFlags(t *testing.T) {
	m := newTestManager(t)
	a := addClient(t, m, "uuid-a", "Ctrl A")
	b := addClient(t, m, "uuid-b", "Ctrl B")
	a.instance.Connected.Store(true) // b stays disconnected

	statuses := m.ControllerStatuses()
	if len(statuses) != 2 {
		t.Fatalf("expected 2 statuses, got %d", len(statuses))
	}

	byUUID := map[string]models.WLEDControllerStatus{}
	for _, s := range statuses {
		byUUID[s.ControllerUUID] = s
	}
	if !byUUID["uuid-a"].Connected {
		t.Errorf("uuid-a should report connected")
	}
	if byUUID["uuid-b"].Connected {
		t.Errorf("uuid-b should report disconnected")
	}
	if !a.IsConnected() || b.IsConnected() {
		t.Errorf("client flags disagree with the scenario: a=%v b=%v", a.IsConnected(), b.IsConnected())
	}
	if byUUID["uuid-a"].Name != "Ctrl A" {
		t.Errorf("name = %q, want %q", byUUID["uuid-a"].Name, "Ctrl A")
	}
}

func TestControllerStatuses_Empty(t *testing.T) {
	m := newTestManager(t)
	statuses := m.ControllerStatuses()
	if statuses == nil || len(statuses) != 0 {
		t.Fatalf("expected non-nil empty slice, got %#v", statuses)
	}
}

func TestSetConnected_FiresOnlyOnTransition(t *testing.T) {
	c := NewWLEDClient("http://127.0.0.1:1", "Ctrl")
	var calls int
	c.onStatusChange = func() { calls++ }

	c.setConnected(true)
	if calls != 1 {
		t.Errorf("calls after connect = %d, want 1", calls)
	}
	if !c.IsConnected() {
		t.Errorf("IsConnected = false after connect")
	}

	c.setConnected(true) // same state → no callback
	if calls != 1 {
		t.Errorf("calls after no-op = %d, want 1", calls)
	}

	c.setConnected(false)
	if calls != 2 {
		t.Errorf("calls after disconnect = %d, want 2", calls)
	}
	if c.IsConnected() {
		t.Errorf("IsConnected = true after disconnect")
	}
}

func TestSetConnected_NilCallbackIsSafe(t *testing.T) {
	c := NewWLEDClient("http://127.0.0.1:1", "Ctrl")
	c.setConnected(true) // no notifier wired — must not panic
	c.setConnected(false)
}

func TestNotifyStatus_FiresRegisteredNotifier(t *testing.T) {
	m := newTestManager(t)
	c := addClient(t, m, "uuid-a", "Ctrl A")
	c.instance.Connected.Store(true)

	var got []models.WLEDControllerStatus
	m.SetStatusNotifier(func(statuses []models.WLEDControllerStatus) { got = statuses })

	c.setConnected(false) // client was wired at registration → transition notifies

	if len(got) != 1 {
		t.Fatalf("notifier fired with %d statuses, want 1", len(got))
	}
	if got[0].ControllerUUID != "uuid-a" || got[0].Connected {
		t.Errorf("unexpected status: %+v", got[0])
	}
}

// connStatusStore is the embed-the-interface fake, overriding the two methods
// persistConnectionStates depends on.
type connStatusStore struct {
	database.Store
	row         *models.LEDController
	updateCalls int
}

func (f *connStatusStore) GetLEDControllerByUUID(ctx context.Context, uuid string) (*models.LEDController, error) {
	if f.row != nil && f.row.ControllerUUID == uuid {
		return f.row, nil
	}
	return nil, nil
}

func (f *connStatusStore) UpdateLEDController(ctx context.Context, c *models.LEDController) error {
	f.updateCalls++
	f.row = c
	return nil
}

// Regression: connection transitions keep the database `connected` column in
// sync (it used to be written only on discovery and stayed stale until the
// next discovery pass), without rewriting unchanged rows.
func TestPersistConnectionStates_SyncsTransitions(t *testing.T) {
	row := &models.LEDController{ControllerUUID: "uuid-a", Name: "Ctrl A", Connected: true}
	store := &connStatusStore{row: row}
	m := NewManager(&simplelib.Config{}, store)
	c := addClient(t, m, "uuid-a", "Ctrl A")

	// The row already matches the post-transition state → no write.
	c.setConnected(true)
	if store.updateCalls != 0 {
		t.Fatalf("update calls after a no-change transition = %d, want 0", store.updateCalls)
	}

	// A real transition writes the new state.
	c.setConnected(false)
	if store.updateCalls != 1 || row.Connected {
		t.Fatalf("after disconnect: calls=%d row.Connected=%v, want 1 / false", store.updateCalls, row.Connected)
	}

	// And back again.
	c.setConnected(true)
	if store.updateCalls != 2 || !row.Connected {
		t.Fatalf("after reconnect: calls=%d row.Connected=%v, want 2 / true", store.updateCalls, row.Connected)
	}

	// A client with no database row is skipped, not a failure.
	orphan := addClient(t, m, "uuid-b", "Orphan")
	orphan.setConnected(true)
	if store.updateCalls != 2 {
		t.Errorf("orphan transition must not write: calls=%d", store.updateCalls)
	}
}

// perContainerMappingStore is the embed-the-interface fake, overriding the
// single method the held-highlight flow depends on — but keyed by container so
// one test can mix mapped and unmapped containers.
type perContainerMappingStore struct {
	database.Store
	byContainer map[string][]models.LEDMapping
}

func (f *perContainerMappingStore) ListLEDMappingsByContainer(ctx context.Context, containerUUID string) ([]models.LEDMapping, error) {
	return f.byContainer[containerUUID], nil
}

func newHeldTestManager(t *testing.T) *Manager {
	t.Helper()
	m := NewManager(&simplelib.Config{}, &perContainerMappingStore{byContainer: map[string][]models.LEDMapping{
		// 1-based pixel ranges (0 would be invalid — the wizard's minimum is 1).
		"container-1": {{MappingUUID: "map-1", BelongsToContainer: "container-1", ControllerUUID: "controller-1", PixelStart: 1, PixelEnd: 10}},
		"container-2": {{MappingUUID: "map-2", BelongsToContainer: "container-2", ControllerUUID: "controller-2", PixelStart: 11, PixelEnd: 20}},
	}})
	addClient(t, m, "controller-1", "Test Controller 1")
	addClient(t, m, "controller-2", "Test Controller 2")
	return m
}

// TestNormaliseHeldKind pins the absent/unknown → return contract:
// pre-split clients that send no kind keep the pre-split colour.
func TestNormaliseHeldKind(t *testing.T) {
	if got := NormaliseHeldKind(HeldContextSuggestion); got != HeldContextSuggestion {
		t.Errorf("NormaliseHeldKind(suggestion) = %q, want %q", got, HeldContextSuggestion)
	}
	for _, kind := range []string{"", HeldContextReturn, "bogus", "SUGGESTION"} {
		if got := NormaliseHeldKind(kind); got != HeldContextReturn {
			t.Errorf("NormaliseHeldKind(%q) = %q, want %q", kind, got, HeldContextReturn)
		}
	}
}

// TestStartHeldHighlights_LitRegistryAndRelease pins the held "highlight
// available" contract: only containers with a strip on a registered
// controller are lit; the registry tracks them under kind "held"; release
// (nil = all) drains the registry; release is idempotent.
func TestStartHeldHighlights_LitRegistryAndRelease(t *testing.T) {
	m := newHeldTestManager(t)

	old := HeldBackstop
	HeldBackstop = time.Minute // keep the backstop goroutines out of this test
	defer func() { HeldBackstop = old }()

	lit := m.StartHeldHighlights([]string{"container-1", "container-2", "container-3"}, "#00FF66", HeldContextReturn)
	if len(lit) != 2 {
		t.Fatalf("lit = %v, want both mapped containers (container-3 has no strip)", lit)
	}

	hs := m.ActiveHighlights()
	if len(hs) != 2 {
		t.Fatalf("registry = %+v, want 2 entries", hs)
	}
	for _, h := range hs {
		if h.Kind != HighlightKindHeld || h.ColorHex != "#00FF66" {
			t.Errorf("registry entry = %+v, want kind held / #00FF66", h)
		}
	}

	released := m.ReleaseHeldHighlights(nil)
	if len(released) != 2 {
		t.Fatalf("released = %v, want both", released)
	}
	if got := len(m.ActiveHighlights()); got != 0 {
		t.Errorf("registry after release = %d, want 0", got)
	}
	if r := m.ReleaseHeldHighlights(nil); len(r) != 0 {
		t.Errorf("second release = %v, want empty (idempotent)", r)
	}
}

// TestStartHeldHighlights_ReplaceSemantics: a new fire releases the previous
// held set, so re-firing with a newly-revealed chip set simply replaces it.
func TestStartHeldHighlights_ReplaceSemantics(t *testing.T) {
	m := newHeldTestManager(t)

	old := HeldBackstop
	HeldBackstop = time.Minute
	defer func() { HeldBackstop = old }()

	m.StartHeldHighlights([]string{"container-1", "container-2"}, "#00FF66", HeldContextReturn)
	lit := m.StartHeldHighlights([]string{"container-2"}, "#00FF66", HeldContextSuggestion)
	if len(lit) != 1 || lit[0] != "container-2" {
		t.Fatalf("second fire lit = %v, want [container-2]", lit)
	}

	hs := m.ActiveHighlights()
	if len(hs) != 1 || hs[0].ContainerUUID != "container-2" {
		t.Fatalf("registry after re-fire = %+v, want only container-2", hs)
	}
	// The re-fire carried the suggestion context: the registry entry must
	// track it (a canvas re-seeding from locate-state resolves the matching
	// spine/strip colour).
	if hs[0].Context != HeldContextSuggestion {
		t.Errorf("registry context = %q, want %q", hs[0].Context, HeldContextSuggestion)
	}
	m.ReleaseHeldHighlights(nil)
}

// TestHeldHighlight_BackstopExpiry: if the client never releases, the registry
// entry expires on its own (the strip is switched off by the backstop path).
func TestHeldHighlight_BackstopExpiry(t *testing.T) {
	m := newHeldTestManager(t)

	old := HeldBackstop
	HeldBackstop = 80 * time.Millisecond
	defer func() { HeldBackstop = old }()

	m.StartHeldHighlights([]string{"container-1"}, "#00FF66", HeldContextReturn)

	deadline := time.Now().Add(3 * time.Second)
	for {
		if len(m.ActiveHighlights()) == 0 { //nolint:staticcheck // polling loop must re-check registry each iteration
			break // the backstop released it
		}
		if time.Now().After(deadline) {
			t.Fatalf("registry never drained: %+v", m.ActiveHighlights())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestNotifyStatus_NoNotifierIsSafe(t *testing.T) {
	m := newTestManager(t)
	c := addClient(t, m, "uuid-a", "Ctrl A")
	c.setConnected(true) // no notifier registered — must not panic
}
