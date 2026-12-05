// Package wled provides the manager for multiple WLED controllers.
package wled

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	simplelib "simplelibrary/config"
	"simplelibrary/database"
	"simplelibrary/models"
)

// Manager handles multiple WLED controllers and coordinates LED animations.
type Manager struct {
	cfg     *simplelib.Config
	store   database.Store
	clients map[string]*Client // keyed by controller UUID
	mu      sync.RWMutex
	// statusNotifier is fired with the live status snapshot whenever any
	// controller's connection state transitions (wired by the HTTP server
	// to broadcast to connected clients).
	statusNotifier func(statuses []models.WLEDControllerStatus)
	// activeHighlights tracks in-flight locate/highlight animations so a UI
	// that mounts mid-animation (the user navigates to the Shelves page while
	// a locate is still playing) can re-light its canvas. Guarded by hlMu,
	// NOT by mu: mu is a read-lock held for the whole body of
	// LocateContainer/HighlightLocation, so a registration there would
	// deadlock against this write lock.
	activeHighlights map[string]ActiveHighlight
	// heldHighlights tracks held "highlight available" lights (fit-
	// suggestion candidates + the return-confirmation container): container
	// UUID → the temp-segment spans of the held light. Guarded by hlMu (the
	// same lock as activeHighlights — both are registry state, never mu
	// state); see held.go for the engine.
	heldHighlights map[string]*heldHighlight
	// heldPulses is the per-CONTROLLER held pulse (one regardless of how
	// many held containers share the box): the live temp segment ids + the
	// pulse loop's stop channel. Guarded by hlMu.
	heldPulses map[*Client]*heldPulse
	hlMu       sync.Mutex
}

// NewManager creates a new WLED manager.
func NewManager(cfg *simplelib.Config, store database.Store) *Manager {
	return &Manager{
		cfg:              cfg,
		store:            store,
		clients:          make(map[string]*Client),
		activeHighlights: make(map[string]ActiveHighlight),
		heldHighlights:   make(map[string]*heldHighlight),
		heldPulses:       make(map[*Client]*heldPulse),
	}
}

// devControllerName is the name of the user-created "Dev Test Controller" row:
// a development artifact whose stored URL points at the local dev server
// (http://localhost:8081). It exists only to exercise the local dev stack.
//
// The gate below is deliberately NAME-based (an approved trade-off): it
// keys on a user-editable string, so renaming the controller disables the gate.
// That is acceptable for a dev artifact — in a non-dev database the row can
// simply be deleted if it is not wanted at all.
const devControllerName = "Dev Test Controller"

// isDevOnlyController reports whether the manager must not connect to this
// controller in the current environment. The dev-only test controller runs
// only in development; in staging/production it is skipped so a non-dev
// instance never dials the local dev server (the source of the spurious
// "[::1]:8081" connection noise) or drives its LED mappings.
func (m *Manager) isDevOnlyController(ctrl *models.LEDController) bool {
	return !m.cfg.AppEnv.IsDevelopment() &&
		strings.EqualFold(strings.TrimSpace(ctrl.Name), devControllerName)
}

// Start initializes the WLED manager and connects to known controllers.
// Connection attempts run concurrently with a short timeout so stale entries
// don't block startup.
func (m *Manager) Start() error {
	controllers, err := m.store.ListLEDControllers(context.Background())
	if err != nil {
		return fmt.Errorf("list LED controllers: %w", err)
	}

	// Decide which controllers to dial: skip those with no URL (inert), and
	// skip the dev-only test controller outside development (it would point a
	// staging/production instance at the local dev server).
	var toConnect []models.LEDController
	for i := range controllers {
		ctrl := controllers[i]
		if ctrl.LANURL == "" {
			continue
		}
		if m.isDevOnlyController(&ctrl) {
			log.Printf("WLED: skipping dev-only controller %q in %s mode", ctrl.Name, m.cfg.AppEnv)
			continue
		}
		toConnect = append(toConnect, ctrl)
	}

	// Connect to each controller concurrently with a short timeout.
	type connectResult struct {
		ctrl   *models.LEDController
		client *Client
	}
	results := make(chan connectResult, len(toConnect))

	for i := range toConnect {
		ctrl := toConnect[i]
		cfg := m.cfg

		go func(ctrl models.LEDController, cfg *simplelib.Config) {
			client := NewWLEDClient(ctrl.LANURL, ctrl.Name)
			client.SetConfig(cfg)
			if len(ctrl.EffectTable) > 0 {
				client.SetEffectTable(ctrl.EffectTable)
			}

			// Register the (not-yet-connected) client and wire the live status
			// notifier before dialing, so connect/disconnect transitions
			// broadcast a complete snapshot.
			m.mu.Lock()
			m.clients[ctrl.ControllerUUID] = client
			client.onStatusChange = m.notifyStatus
			client.onCheckin = func() { go client.ReconcileOnCheckin() }
			m.mu.Unlock()

			// Try WebSocket with a short timeout — don't block startup for stale entries
			done := make(chan error, 1)
			go func() { done <- client.ConnectWebSocket() }()

			select {
			case err := <-done:
				if err != nil {
					// Silently try HTTP fallback
					if state, err := client.GetState(); err == nil {
						client.instance.PixelCount = len(state.Seg)
					}
					// The device may simply not be up yet at boot (most notably
					// the dev-only test controller, which points at OUR OWN HTTP
					// server that has not started listening yet). Schedule the
					// bounded reconnect loop so it comes up once it is — without
					// this a failed initial dial left the client dead forever,
					// which silently collapses the locate-animation lifecycle.
					go client.reconnect()
				}
			case <-time.After(3 * time.Second):
				// Controller didn't respond in time — the dial is still in
				// flight (the handshake can take up to 5 s). Reap its result and
				// start the reconnect loop from there; never race two dials for
				// the same client.
				go func() {
					if err := <-done; err != nil {
						if state, err := client.GetState(); err == nil {
							client.instance.PixelCount = len(state.Seg)
						}
						go client.reconnect()
					}
				}()
			}

			results <- connectResult{ctrl: &ctrl, client: client}
		}(ctrl, cfg)
	}

	// Collect results (bounded by the number of controllers we dial)
	activeCount := 0
	for i := 0; i < len(toConnect); i++ {
		select {
		case res := <-results:
			m.mu.Lock()
			m.clients[res.ctrl.ControllerUUID] = res.client
			m.mu.Unlock()
			if res.client.instance.Connected.Load() {
				activeCount++
			}
		case <-time.After(2 * time.Second):
			// Safety valve: don't wait forever for stragglers (select falls through)
		}
	}

	if activeCount > 0 {
		log.Printf("Connected to %d WLED controller(s)", activeCount)
	}

	return nil
}

// Stop disconnects all WLED clients.
func (m *Manager) Stop() {
	// Disable status notifications first: shutdown transitions shouldn't
	// broadcast to (already vanishing) clients.
	m.mu.Lock()
	m.statusNotifier = nil
	for _, client := range m.clients {
		client.onStatusChange = nil
		client.onCheckin = nil
	}
	m.mu.Unlock()

	m.mu.RLock()
	defer m.mu.RUnlock()

	for uuid, client := range m.clients {
		if err := client.Close(); err != nil {
			log.Printf("WLED close error for %s: %v", uuid, err)
		}
	}
	log.Println("WLED manager stopped.")
}

// AddController adds a newly discovered WLED controller.
func (m *Manager) AddController(ctrl *models.LEDController) error {
	if ctrl.LANURL == "" {
		return fmt.Errorf("no LAN URL for controller")
	}

	client := NewWLEDClient(ctrl.LANURL, ctrl.Name)
	client.SetConfig(m.cfg)
	if len(ctrl.EffectTable) > 0 {
		client.SetEffectTable(ctrl.EffectTable)
	}

	// Register the (not-yet-connected) client and wire the live status
	// notifier before dialing, so connect/disconnect transitions
	// broadcast a complete snapshot.
	m.mu.Lock()
	m.clients[ctrl.ControllerUUID] = client
	client.onStatusChange = m.notifyStatus
	client.onCheckin = func() { go client.ReconcileOnCheckin() }
	m.mu.Unlock()

	// Try WebSocket first — silently fall back to HTTP on failure
	if err := client.ConnectWebSocket(); err != nil {
		if state, err := client.GetState(); err == nil {
			client.instance.PixelCount = len(state.Seg)
		}
		// The device may come up after we first saw it (mDNS can announce a
		// controller whose network stack is still booting) — retry in the
		// background rather than leaving it permanently disconnected.
		go client.reconnect()
	}

	// Record the dial outcome in the row we are about to create: the status
	// transition already fired before the row existed, so persistConnectionStates
	// could not have seen it.
	ctrl.Connected = client.instance.Connected.Load()

	// Save to database — only log if we actually persist it
	if err := m.store.CreateLEDController(context.Background(), ctrl); err != nil {
		log.Printf("Warning: could not save WLED controller %s to database: %v", ctrl.Name, err)
		return fmt.Errorf("save controller: %w", err)
	}

	log.Printf("WLED controller added: %s (%s)", ctrl.Name, ctrl.LANURL)
	return nil
}

// RemoveController disconnects and forgets a controller's client (its
// record was abandoned). Safe to call for an unknown UUID. The status
// snapshot is re-broadcast so client panels update.
func (m *Manager) RemoveController(controllerUUID string) {
	m.mu.Lock()
	client, ok := m.clients[controllerUUID]
	if ok {
		// Detach the notifier before Close: the disconnect transition this
		// close produces is internal to the abandon flow, not a live event.
		client.onStatusChange = nil
		client.onCheckin = nil
		delete(m.clients, controllerUUID)
	}
	m.mu.Unlock()
	if ok {
		_ = client.Close()
		m.notifyStatus()
	}
}

// HighlightLocation illuminates the LEDs for a given container location using LED
// mappings. It returns a done channel that is closed when every started
// highlight has finished (auto-off after durationSecs). The channel is
// pre-closed when no mappings / controllers exist, so callers can always
// block on it safely.
func (m *Manager) HighlightLocation(location string, colorHex string, durationSecs int) <-chan struct{} {
	m.mu.RLock()
	defer m.mu.RUnlock()

	// Find LED mappings for this container location
	mappings, err := m.store.ListLEDMappingsByContainer(context.Background(), location)
	if err != nil || len(mappings) == 0 {
		done := make(chan struct{})
		close(done)
		return done // No mappings — silently skip
	}

	var wg sync.WaitGroup
	done := make(chan struct{})
	started := 0
	for _, mapping := range mappings {
		client, ok := m.clients[mapping.ControllerUUID]
		if !ok {
			continue
		}

		wg.Add(1)
		started++

		// Highlight this mapping's pixel range
		go func(c *Client, mapID string) {
			defer wg.Done()
			if err := c.SetSegmentColor(mapping.PixelStart, mapping.PixelEnd, colorHex); err != nil {
				log.Printf("WLED highlight error for mapping %s: %v", mapID, err)
			}

			// Auto-turn off after duration
			time.Sleep(time.Duration(durationSecs) * time.Second)
			_ = c.SetSegmentOff(mapping.PixelStart, mapping.PixelEnd)
		}(client, mapping.MappingUUID)
	}

	if started == 0 {
		close(done)
		return done
	}

	m.trackHighlight(location, colorHex, durationSecs)

	go func() {
		wg.Wait()
		m.untrackHighlight(location)
		close(done)
	}()
	return done
}

// PlayConfirmationAnimation plays the 3-second confirmation animation
// (green fade-in → white sparkle → fade-out) after a successful LED
// mapping — on each mapping's OWN pixel range via a temporary segment (the
// user's own WLED segments are never written and every run ends in the 78
// neutral resting state — the old implementation wrote master
// colour frames and blinked the whole strip). One neutral takeover per
// controller first, then the runs, so a box with two of the container's
// strips settles before any run writes.
func (m *Manager) PlayConfirmationAnimation(containerUUID string) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	// Find LED mappings for this container
	mappings, err := m.store.ListLEDMappingsByContainer(context.Background(), containerUUID)
	if err != nil || len(mappings) == 0 {
		return // No mappings — silently skip
	}

	byClient := make(map[*Client][]models.LEDMapping)
	for _, mapping := range mappings {
		client, ok := m.clients[mapping.ControllerUUID]
		if !ok {
			continue
		}
		byClient[client] = append(byClient[client], mapping)
	}

	for c, ms := range byClient {
		go func(c *Client, ms []models.LEDMapping) {
			// Take over the device first (the locate pattern): the
			// confirmation must not fight the user's preset for the pixels.
			if err := c.ResetToNeutral(); err != nil {
				log.Printf("WLED takeover before confirmation on %s failed: %v — proceeding", c.instance.Name, err)
			}
			var wg sync.WaitGroup
			for _, mapping := range ms {
				wg.Add(1)
				go func(mm models.LEDMapping) {
					defer wg.Done()
					c.runConfirmationAnimation(context.Background(), mm)
				}(mapping)
			}
			wg.Wait()
		}(c, ms)
	}
}

// SetGlobalBrightness sets brightness across all connected controllers.
func (m *Manager) SetGlobalBrightness(brightness uint8) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	for uuid, client := range m.clients {
		if err := client.SetBrightness(brightness); err != nil {
			log.Printf("WLED brightness error for %s: %v", uuid, err)
		}
	}
}

// SetGlobalColor sets color across all connected controllers.
func (m *Manager) SetGlobalColor(hexColor string) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	for uuid, client := range m.clients {
		if err := client.SetColor(hexColor); err != nil {
			log.Printf("WLED color error for %s: %v", uuid, err)
		}
	}
}

// SetGlobalEffect sets effect across all connected controllers.
func (m *Manager) SetGlobalEffect(effectIndex int) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	for uuid, client := range m.clients {
		if err := client.SetEffect(effectIndex); err != nil {
			log.Printf("WLED effect error for %s: %v", uuid, err)
		}
	}
}

// playStartupAnimation plays a brief rainbow wave on all controllers.
func (m *Manager) playStartupAnimation() { //nolint:unused // startup animation not yet triggered on boot; kept for the adoption flow
	m.mu.RLock()
	defer m.mu.RUnlock()

	for _, client := range m.clients {
		// The startup wave effect, resolved BY NAME against this build's
		// effect table (vendor tables rename/reorder — the old baked-in 1
		// was "Static" on official WLED and "Blink" on the vendor builds).
		rainbow := client.ResolveEffectIndex(m.cfg.WLED.EffectStartup, 1)
		_ = client.SetEffect(rainbow)

		// Reset to off after a brief duration
		go func(c *Client) {
			time.Sleep(3 * time.Second)
			solid := c.ResolveEffectIndex(c.wledSettings().EffectNeutral, 0)
			_ = c.SetEffect(solid)
		}(client)
	}
}

// SetEffectTable replaces the cached effect table of one managed controller
// (the refresh endpoint calls it after re-reading the device, so the next
// effect-by-name write in this process uses the fresh table).
func (m *Manager) SetEffectTable(controllerUUID string, table EffectTable) {
	m.mu.RLock()
	client, ok := m.clients[controllerUUID]
	m.mu.RUnlock()
	if !ok {
		return
	}
	client.SetEffectTable(table)
}

// GetConnectedCount returns the number of connected controllers.
func (m *Manager) GetConnectedCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()

	count := 0
	for _, client := range m.clients {
		if client.instance.Connected.Load() {
			count++
		}
	}
	return count
}

// ControllerStatuses returns the live (in-memory) connection status of every
// managed controller. This is the source of truth for the UI; the database
// `connected` column is kept in sync with these transitions (see
// persistConnectionStates) and is a convenience snapshot, not a live view.
// Controllers known to the database but not managed (e.g. no LAN URL) are
// not included.
func (m *Manager) ControllerStatuses() []models.WLEDControllerStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()

	statuses := make([]models.WLEDControllerStatus, 0, len(m.clients))
	for uuid, client := range m.clients {
		statuses = append(statuses, models.WLEDControllerStatus{
			ControllerUUID: uuid,
			Name:           client.instance.Name,
			Connected:      client.instance.Connected.Load(),
		})
	}
	return statuses
}

// SetStatusNotifier registers a callback fired with the current live status
// snapshot whenever any controller's connection state transitions.
func (m *Manager) SetStatusNotifier(fn func(statuses []models.WLEDControllerStatus)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.statusNotifier = fn
}

// notifyStatus is the per-client callback target (see Client.onStatusChange).
// It is invoked from controller goroutines without the manager lock held, so
// ControllerStatuses' RLock cannot deadlock.
func (m *Manager) notifyStatus() {
	m.mu.RLock()
	fn := m.statusNotifier
	m.mu.RUnlock()
	if fn != nil {
		fn(m.ControllerStatuses())
	}
	m.persistConnectionStates()
}

// persistConnectionStates keeps the database `connected` column in sync after
// any connection transition, so a row no longer stays stale until the next
// discovery pass (a controller adopted while its WS dial was still settling
// used to read connected=false in the database while the UI showed it live).
// Only rows whose stored value differs from the live state are written, so
// steady state costs nothing; the live snapshot remains the source of truth
// for the UI either way. A persistence failure logs and moves on —
// connection state is reconstructable on the next transition or boot.
func (m *Manager) persistConnectionStates() {
	if m.store == nil {
		return
	}
	for _, s := range m.ControllerStatuses() {
		if s.ControllerUUID == "" {
			continue
		}
		ctrl, err := m.store.GetLEDControllerByUUID(context.Background(), s.ControllerUUID)
		if err != nil || ctrl == nil {
			continue // row not (yet) persisted — the creating path stores it
		}
		if ctrl.Connected == s.Connected {
			continue
		}
		ctrl.Connected = s.Connected
		if err := m.store.UpdateLEDController(context.Background(), ctrl); err != nil {
			log.Printf("WLED: failed to persist connection state for %s: %v", s.Name, err)
		}
	}
}

// GetClient returns a WLED client by controller UUID (for direct state access).
func (m *Manager) GetClient(controllerUUID string) *Client {
	m.mu.RLock()
	defer m.mu.RUnlock()

	client, ok := m.clients[controllerUUID]
	if !ok {
		return nil
	}
	return client
}

// StopAllAnimations stops all animations on a controller: the neutral reset
// stops every effect, darks the device, and confirms it by read-back. An
// empty controllerUUID targets EVERY registered controller (the dashboard's
// dev-only kill switch).
func (m *Manager) StopAllAnimations(controllerUUID string) {
	m.mu.RLock()
	var clients []*Client
	if controllerUUID == "" {
		for _, c := range m.clients {
			clients = append(clients, c)
		}
	} else if c, ok := m.clients[controllerUUID]; ok {
		clients = append(clients, c)
	}
	m.mu.RUnlock()

	for _, c := range clients {
		go func(c *Client) {
			if err := c.ResetToNeutral(); err != nil {
				log.Printf("WLED stop-animations for %s: %v", c.instance.Name, err)
			}
		}(c)
	}
}

// LocateContainer plays a locate animation on all LED strips mapped to the given
// container. Animation: color wave in the specified color for durationSecs, then
// fade to black over 2 seconds.
//
// It returns a done channel that is closed when every started animation has
// fully finished (duration + fade + off). The channel is pre-closed when no
// mappings / controllers exist, so callers can always block on it safely.
func (m *Manager) LocateContainer(containerUUID string, colorHex string, durationSecs int) <-chan struct{} {
	m.mu.RLock()
	defer m.mu.RUnlock()

	// Find LED mappings for this container
	mappings, err := m.store.ListLEDMappingsByContainer(context.Background(), containerUUID)
	if err != nil || len(mappings) == 0 {
		done := make(chan struct{})
		close(done)
		return done // No mappings — silently skip
	}

	var wg sync.WaitGroup
	done := make(chan struct{})
	started := 0

	for _, mapping := range mappings {
		client, ok := m.clients[mapping.ControllerUUID]
		if !ok {
			continue
		}

		wg.Add(1)
		started++

		// Play the locate animation scoped to this mapping's own pixel range
		// (a temp segment whose span is exactly the range — the user's WLED
		// segments are never written). The mapping is passed BY VALUE: the loop
		// variable is shared across the spawned goroutines.
		go func(c *Client, mm models.LEDMapping) {
			defer wg.Done()
			// Take over the device first: stop whatever the user (or a stale
			// run) left playing and confirm it, so a preset cannot visually
			// win the band. On failure proceed anyway — the band may still
			// land — but log loudly.
			if err := c.ResetToNeutral(); err != nil {
				log.Printf("WLED takeover before locate on %s failed: %v — proceeding", c.instance.Name, err)
			}
			// Blocks until the run has fully settled. The identify stop sequence
			// (fade + read-verified neutral takeover + temp-segment delete) IS
			// the settle, so there is no post-takeover reset of its own.
			c.runLocateAnimation(context.Background(), mm, colorHex, durationSecs)
		}(client, mapping)
	}

	if started == 0 {
		close(done)
		return done
	}

	m.trackHighlight(containerUUID, colorHex, durationSecs)

	go func() {
		wg.Wait()
		m.untrackHighlight(containerUUID)
		close(done)
	}()
	return done
}

// Highlight kinds tracked in the in-flight registry. Both ride the same
// led_highlight_active / led_highlight_done WebSocket events and the same
// GET /api/wled/locate-state seed, with the kind in the payload telling the
// canvases which highlight class the entry belongs to.
const (
	HighlightKindLocate = "locate" // the timed locate wave animation
	HighlightKindHeld   = "held"   // the 5 Hz pulsing held "highlight available" light
)

// Held contexts: the held "highlight available" light serves two
// flows with distinct persisted colours. "suggestion" = the fit-suggestion
// candidates; "return" = the return-confirmation / inbox destination.
// Absent/unknown kinds resolve to the return colour (old clients keep
// working — the pre-split behaviour).
const (
	HeldContextSuggestion = "suggestion"
	HeldContextReturn     = "return"
)

// ActiveHighlight describes a locate/highlight animation currently in flight,
// as seen by the client. A canvas that mounts while the animation is still
// playing fetches this (GET /api/wled/locate-state) and re-lights the matching
// container — the one-shot led_highlight_active WebSocket broadcast is missed
// by canvases that were not alive when it fired. ExpiresAt is a GENEROUS upper
// bound on the animation (duration + the 2s fade-out + a 3s margin): the entry
// is removed as soon as the animation's done channel closes, and clients use
// the expiry to arm a bounded safety timer in case a done event is ever lost.
type ActiveHighlight struct {
	ContainerUUID string    `json:"container_uuid"`
	Kind          string    `json:"kind"`              // HighlightKindLocate or HighlightKindSuggest
	Context       string    `json:"context,omitempty"` // held only: "suggestion" | "return"
	ColorHex      string    `json:"color_hex"`
	StartedAt     time.Time `json:"started_at"`
	ExpiresAt     time.Time `json:"expires_at"`
}

// highlightTTL is the conservative expiry bound for a tracked highlight: the
// fixed animation duration plus the 2s fade-out plus a 3s margin for
// scheduling jitter.
func highlightTTL(durationSecs int) time.Duration {
	if durationSecs <= 0 {
		durationSecs = models.DefaultWLEDHighlightDuration
	}
	return time.Duration(durationSecs)*time.Second + 5*time.Second
}

// trackHighlight records an in-flight highlight (keyed by container UUID —
// the book-locate path passes the book's last_location, which is the same
// value its led_highlight_* broadcasts use). A new locate for the same key
// replaces the previous entry.
func (m *Manager) trackHighlight(key, colorHex string, durationSecs int) {
	if key == "" {
		return
	}
	now := time.Now()
	m.hlMu.Lock()
	m.activeHighlights[key] = ActiveHighlight{
		ContainerUUID: key,
		Kind:          HighlightKindLocate,
		ColorHex:      colorHex,
		StartedAt:     now,
		ExpiresAt:     now.Add(highlightTTL(durationSecs)),
	}
	m.hlMu.Unlock()
}

// untrackHighlight removes a finished highlight from the in-flight registry.
func (m *Manager) untrackHighlight(key string) {
	if key == "" {
		return
	}
	m.hlMu.Lock()
	delete(m.activeHighlights, key)
	m.hlMu.Unlock()
}

// ActiveHighlights returns a copy of the in-flight highlights, pruning any
// whose expiry has passed (a safety net in case a done channel is ever lost).
func (m *Manager) ActiveHighlights() []ActiveHighlight {
	m.hlMu.Lock()
	defer m.hlMu.Unlock()
	now := time.Now()
	out := make([]ActiveHighlight, 0, len(m.activeHighlights))
	for key, h := range m.activeHighlights {
		if now.Before(h.ExpiresAt) {
			out = append(out, h)
		} else {
			delete(m.activeHighlights, key)
			// A registry entry that expired on its own must not leave the
			// physical strip lit: settle the affected controllers to the
			// (possibly empty) remaining registry state — the resync stops
			// the pulse, removes the temp segments, and settles the box to
			// the 78 neutral state when nothing is held (the registry TTL
			// is the held-highlight backstop). The resync re-takes hlMu for
			// its bookkeeping, so it runs in a goroutine (it waits for this
			// method to return before its snapshot).
			if h.Kind == HighlightKindHeld {
				if hh, ok := m.heldHighlights[key]; ok {
					delete(m.heldHighlights, key)
					seenClients := make(map[*Client]bool)
					for _, sp := range hh.spans {
						seenClients[sp.client] = true
					}
					for c := range seenClients {
						go m.resyncHeldClient(c)
					}
				}
			}
		}
	}
	return out
}

// HeldBackstop is the maximum time a held highlight stays lit if the client
// never releases it (browser closed mid-flow, tab killed, release request
// lost). The strip is physically switched off when the backstop elapses — a
// suggestion/return light must never get stuck the way an unbounded
// client-side timer could. Five minutes comfortably covers a user reading
// the modal and walking to the shelf.
var HeldBackstop = 5 * time.Minute

// HasLEDMapping reports whether the container has at least one LED mapping
// (regardless of the controller's live connection state) — the suggest and
// 409 fit-block responses expose this per candidate so the UI can mark
// which chips are physically mappable.
func (m *Manager) HasLEDMapping(containerUUID string) bool {
	if m.store == nil || containerUUID == "" {
		return false
	}
	mappings, err := m.store.ListLEDMappingsByContainer(context.Background(), containerUUID)
	if err != nil {
		return false
	}
	return len(mappings) > 0
}

// NormaliseHeldKind maps a request's kind onto one of the two held contexts
// (a blank or unknown kind is "return" — the pre-split behaviour, so old
// clients keep working). The held engine itself (StartHeldHighlights,
// releaseHeldLocked, ReleaseHeldHighlights, the pulse) lives in held.go.
func NormaliseHeldKind(kind string) string {
	if kind == HeldContextSuggestion {
		return HeldContextSuggestion
	}
	return HeldContextReturn
}
