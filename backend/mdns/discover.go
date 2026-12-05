// Package mdns provides mDNS/Avahi service discovery for WLED controllers and peer SimpleLibrary instances.
package mdns

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/mdns"
	simplelib "simplelibrary/config"
	"simplelibrary/database"
	"simplelibrary/models"
	"simplelibrary/wled"
)

// Discoverer handles mDNS service discovery and publishing.
type Discoverer struct {
	cfg        *simplelib.Config
	store      database.Store
	wledMgr    *wled.Manager
	mdnsServer *mdns.Server
	ctx        context.Context    // cancellable context for all goroutines
	cancel     context.CancelFunc // called during shutdown
	scanDone   chan struct{}      // closed when scanLoop exits
	// regMu guards discovered and declined: the in-memory record of boxes
	// the user has not yet chosen (available) or has chosen to drop
	// (abandoned). Neither is persisted — the database is written only on
	// explicit adoption. Both are discovery-session state: ResetRegistry
	// wipes them on every session restart, so a full mDNS off → on cycle
	// is a fresh sweep that can re-offer a previously abandoned box, while
	// a running session keeps an abandoned box out of the panel.
	regMu      sync.Mutex
	discovered map[string]DiscoveredWLED // verified, awaiting adoption (host → entry)
	declined   map[string]bool           // user-abandoned identities, suppressed for the session
	// notifierMu guards discoveryNotifier. It is deliberately separate from
	// regMu and set AFTER Start() has begun the scan goroutines: an
	// unsynchronised plain field read by the first scan would race with the
	// application entry point registering the callback (same hazard the WLED
	// manager guards against in its status notifier).
	notifierMu        sync.Mutex
	discoveryNotifier func(reason string)
}

// NewDiscoverer creates a new mDNS discoverer.
func NewDiscoverer(cfg *simplelib.Config, store database.Store, wledMgr *wled.Manager) *Discoverer {
	return &Discoverer{
		cfg:        cfg,
		store:      store,
		wledMgr:    wledMgr,
		discovered: make(map[string]DiscoveredWLED),
		declined:   make(map[string]bool),
		scanDone:   make(chan struct{}),
	}
}

// Start initializes mDNS publishing and discovery scanning.
func (d *Discoverer) Start() error {
	if !d.cfg.MDNS.Enabled {
		log.Println("mDNS discovery is disabled.")
		return nil
	}

	// The hashicorp/mdns library logs every unanswerable peer query /
	// malformed LAN packet ("dns: empty NSEC block" and friends)
	// through the std log — expected noise, so filter it out before
	// the server starts.
	installMDNSLogFilter()

	// Create a cancellable context that controls the lifetime of all mDNS goroutines.
	d.ctx, d.cancel = context.WithCancel(context.Background())

	ipv6 := d.cfg.MDNS.IPv6Enabled
	if ipv6 {
		log.Println("mDNS IPv6 multicast enabled (experimental).")
	}

	// Create mDNS service for publishing our own instance.
	service, err := mdns.NewMDNSService(
		d.cfg.MDNS.InstanceName,
		"_simplelibrary._tcp.",
		"local.",
		"", // hostName — auto-detected
		d.cfg.Server.Port,
		nil, // ips — auto-detected
		nil, // txt records
	)
	if err != nil {
		return fmt.Errorf("mdns create service: %w", err)
	}

	// Create the mDNS server with IPv6 explicitly controlled.
	// mdns.NewServer() can hang on macOS due to IPv6 multicast binding issues,
	// so we wrap it in a goroutine with a timeout.
	serverDone := make(chan *mdns.Server, 1)
	serverErr := make(chan error, 1)

	go func() {
		srv, err := d.createServer(service, ipv6)
		if err != nil {
			serverErr <- err
			return
		}
		serverDone <- srv
	}()

	select {
	case srv := <-serverDone:
		d.mdnsServer = srv
	case err := <-serverErr:
		return fmt.Errorf("mdns create server: %w", err)
	case <-time.After(5 * time.Second):
		return fmt.Errorf("mdns create server: timed out")
	}

	log.Printf("mDNS publishing SimpleLibrary service as %s.local", d.cfg.MDNS.InstanceName)

	// Start discovery scanner in a goroutine.
	go func() {
		d.scanLoop()
		close(d.scanDone)
	}()

	return nil
}

// createServer builds an mDNS server, optionally binding to specific interfaces
// to avoid IPv6 multicast issues on macOS.
func (d *Discoverer) createServer(service *mdns.MDNSService, ipv6 bool) (*mdns.Server, error) {
	if !ipv6 {
		// When IPv6 is disabled (default), bind to the default IPv4 interface only.
		// This avoids the "Failed to bind to udp6 port" errors on macOS.
		ifaces, err := net.Interfaces()
		if err != nil {
			return nil, fmt.Errorf("list interfaces: %w", err)
		}
		// Find the first non-loopback, up interface with IPv4 addresses.
		var iface *net.Interface
		for _, ifc := range ifaces {
			if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
				continue
			}
			addrs, _ := ifc.Addrs()
			for range addrs {
				// First non-loopback interface with any addresses is good enough.
				iface = &ifc
				break
			}
			if iface != nil {
				break
			}
		}
		return mdns.NewServer(&mdns.Config{
			Zone:              service,
			Iface:             iface, // Bind to specific interface (IPv4 only)
			LogEmptyResponses: false, // Suppress noisy query logging
		})
	}

	// IPv6 enabled: use default config (binds to all interfaces).
	return mdns.NewServer(&mdns.Config{
		Zone:              service,
		LogEmptyResponses: false, // Suppress noisy query logging
	})
}

// Stop shuts down the mDNS server and cancels all goroutines.
func (d *Discoverer) Stop() {
	// Never started (or disabled): no scan loop and no server exist, so
	// return immediately — otherwise shutdown stalls for the full safety
	// timeout waiting on a scanDone channel that will never close.
	if d.cancel == nil {
		log.Println("mDNS discovery stopped (was not running).")
		return
	}

	d.cancel() // Signal all goroutines to stop immediately

	// Wait for the scan loop to exit (with a safety timeout).
	select {
	case <-d.scanDone:
		log.Println("mDNS scan loop exited.")
	case <-time.After(3 * time.Second):
		log.Println("mDNS scan loop did not exit in time; forcing shutdown.")
	}

	if d.mdnsServer != nil {
		_ = d.mdnsServer.Shutdown()
		d.mdnsServer = nil
	}

	d.scanDone = make(chan struct{}) // Reset for potential restart
	log.Println("mDNS discovery stopped.")
}

// Restart stops and then restarts the mDNS discoverer, picking up any config changes.
//
// The discovery registry is reset once the old session has fully stopped:
// the available/declined records are session state, so a full off → on
// cycle is a fresh discovery sweep. This is how a box the user abandoned
// comes back into the discovered panel — while a session is running the
// declined record keeps it out (no re-pop a few seconds after the user
// removed it), but deliberately re-enabling discovery starts over and
// offers it again.
func (d *Discoverer) Restart() error {
	d.Stop()
	time.Sleep(500 * time.Millisecond) // Brief pause to ensure clean shutdown
	d.ResetRegistry()
	return d.Start()
}

// ResetRegistry wipes the in-memory available and declined records. They are
// discovery-session state, not user data: nothing persisted is touched. The
// next sweep starts from a clean slate, so a box the user abandoned is
// eligible to be offered again. Safe to call at any time; idempotent.
func (d *Discoverer) ResetRegistry() {
	d.regMu.Lock()
	wasPopulated := len(d.discovered) > 0 || len(d.declined) > 0
	d.discovered = make(map[string]DiscoveredWLED)
	d.declined = make(map[string]bool)
	d.regMu.Unlock()
	if wasPopulated {
		log.Println("mDNS discovery registry reset — previously abandoned controllers may be offered again")
		// A running discovery session just became a fresh sweep: the panel's
		// available list may change (e.g. previously abandoned boxes offered
		// again), so tell the UI to re-fetch.
		d.notifyDiscovery("reset")
	}
}

// SetDiscoveryNotifier registers a callback fired whenever the in-memory
// discovery registry actually changes: a box was newly discovered (or its
// recorded identity/address moved), an adopt or abandon altered the
// available list, or the registry was reset. Steady-state rescans that find
// the same state fire nothing, so a quiet network costs no traffic.
// Wired to a WebSocket broadcast by the application entry point.
func (d *Discoverer) SetDiscoveryNotifier(fn func(reason string)) {
	d.notifierMu.Lock()
	defer d.notifierMu.Unlock()
	d.discoveryNotifier = fn
}

// notifyDiscovery calls the registered notifier, if any. It reads the
// callback under notifierMu and invokes it WITHOUT any lock held, so the
// callback (a WebSocket broadcast) cannot deadlock against the registry.
// Callers must release regMu before calling it.
func (d *Discoverer) notifyDiscovery(reason string) {
	d.notifierMu.Lock()
	fn := d.discoveryNotifier
	d.notifierMu.Unlock()
	if fn != nil {
		fn(reason)
	}
}

// Rescan triggers an immediate mDNS scan for WLED controllers without restarting the discoverer.
func (d *Discoverer) Rescan() {
	if d.ctx == nil || d.ctx.Err() != nil {
		log.Println("mDNS discoverer is not running; cannot rescan.")
		return
	}
	log.Println("Triggering immediate mDNS rescan...")
	go d.discoverWLED(d.ctx)
}

// scanLoop periodically scans for WLED controllers on the network.
func (d *Discoverer) scanLoop() {
	ticker := time.NewTicker(time.Duration(d.cfg.MDNS.ScanIntervalSecs) * time.Second)
	defer ticker.Stop()

	// Perform initial scan immediately.
	d.discoverWLED(d.ctx)

	for {
		select {
		case <-d.ctx.Done():
			return // Shutdown requested — exit immediately.
		case <-ticker.C:
			d.discoverWLED(d.ctx)
		}
	}
}

// discoverWLED searches for WLED controllers on the network.
func (d *Discoverer) discoverWLED(ctx context.Context) {
	// Check if shutdown was requested before starting the lookup.
	select {
	case <-ctx.Done():
		return
	default:
	}

	entries := make(chan *mdns.ServiceEntry, 10)
	queryDone := make(chan struct{})
	done := d.startEntryReader(ctx, entries, queryDone)

	// Run mdns.Query in a goroutine so it can never block the shutdown path.
	// The hashicorp/mdns library doesn't support context cancellation and
	// runs until its own Timeout elapses, so we bound our WAIT (below) and
	// signal the reader via queryDone — and deliberately never
	// close(entries): a query still in flight would send on the closed
	// channel and panic. The channel is garbage-collected once both
	// goroutines exit.
	go func() {
		defer close(queryDone)
		params := &mdns.QueryParam{
			Service:     "_wled._tcp",
			Timeout:     3 * time.Second,
			Entries:     entries,
			DisableIPv6: !d.cfg.MDNS.IPv6Enabled, // IPv6 is opt-in (default: off)
		}
		_ = mdns.Query(params)
	}()

	// Wait for results using a context-aware timeout.
	select {
	case <-ctx.Done():
		// Shutdown requested — the reader exits on the context.
	case <-time.After(3 * time.Second):
	}

	// Wait for the reader goroutine to finish processing before returning
	// (it exits on queryDone once the self-terminating lookup completes).
	select {
	case <-done:
	case <-time.After(2 * time.Second): // Safety timeout for reader cleanup.
	}
}

// startEntryReader consumes discovered service entries, calling handleEntry
// for each, and returns a channel that closes when the reader exits. The
// reader exits when ctx is cancelled, or when queryDone closes (the
// self-terminating mdns.Query finished). On queryDone it first drains any
// entries still buffered so no discovered controller is dropped, then exits.
//
// It deliberately never closes the entries channel: the query goroutine may
// still be in flight and would panic sending on a closed channel. Once both
// the query and the reader have exited, the channel is garbage-collected.
func (d *Discoverer) startEntryReader(ctx context.Context, entries <-chan *mdns.ServiceEntry, queryDone <-chan struct{}) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case entry, ok := <-entries:
				if !ok {
					return
				}
				d.handleEntry(entry)
			case <-queryDone:
				// The query is complete, so it can no longer send: everything
				// left in the buffer is a real result. Drain it (non-blocking
				// per entry so we exit as soon as the buffer is empty or the
				// context is cancelled).
				for {
					select {
					case entry, ok := <-entries:
						if !ok {
							return
						}
						d.handleEntry(entry)
					case <-ctx.Done():
						return
					default:
						return // buffer drained
					}
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	return done
}

// isWLEDService reports whether an mDNS entry belongs to a WLED instance.
//
// hashicorp/mdns v1.0.5 never checks that a response corresponds to the
// queried service (see the "TODO(reddaly)" in its client.query): devices that
// answer the query — Apple hardware in particular — reply with a dump of every
// service they advertise, so _airplay / _companion-link / _hap / printer
// instances arrive on the entries channel alongside (or instead of) real
// WLEDs. A completed entry's Name is the full DNS record name
// ("instance.<service>.<domain>."), so we accept only entries whose service
// type is _wled._tcp.
func isWLEDService(entry *mdns.ServiceEntry) bool {
	name := strings.ToLower(strings.TrimSuffix(entry.Name, "."))
	return strings.Contains(name, "_wled._tcp.")
}

// wledProbeClient bounds the WLED verification probe. A home-LAN device that
// does not answer a small GET within this window is not adoptable.
var wledProbeClient = &http.Client{Timeout: 3 * time.Second}

// wledBaseURL builds a WLED controller's base URL from its mDNS address and
// the SRV port the device advertised. Port 80 is WLED's default and is
// omitted for readability; any other SRV port is included so a WLED on a
// custom port produces a usable URL. IPv6 addresses are bracketed.
func wledBaseURL(ip net.IP, port int) string {
	host := ip.String()
	if ip.To4() == nil {
		host = "[" + host + "]"
	}
	if port != 0 && port != 80 {
		return fmt.Sprintf("http://%s:%d", host, port)
	}
	return fmt.Sprintf("http://%s", host)
}

// WLEDProbe is the identity a verified controller reports about itself.
// Name and Version are firmware-reported (display only — never used for
// matching or persistence keys).
type WLEDProbe struct {
	Name    string
	Version string
}

// Valid reports whether the probe confirmed a WLED device.
func (p WLEDProbe) Valid() bool {
	return p.Name != "" || p.Version != ""
}

// ProbeWLEDURL verifies that a base URL is unambiguously a WLED server.
// It is the single source of truth for WLED verification: the mDNS
// discovery gate and the manual URL-add flow both go through it, so the two
// adoption paths can never drift into different notions of "is WLED".
//
// WLED's GET /json carries a top-level "state" object in every firmware
// era, plus a firmware-identity object whose shape changed:
//   - ≤0.14 builds (and forks tracking them): a top-level "wled" {name, ver};
//   - 0.15+ and current forks (which report a 16.x-style "info" object): the
//     "wled" object was restructured into a top-level "info" {name, ver, …}.
//
// Either identity object is accepted, but only when it reports a name or a
// version AND the state object is present too — so both firmware eras verify
// while an arbitrary LAN device that happens to serve /json still does not.
// Anything else (404s, HTML, unrelated JSON, or a timeout) is not WLED.
func ProbeWLEDURL(client *http.Client, baseURL string) WLEDProbe {
	var p WLEDProbe
	resp, err := client.Get(baseURL + "/json")
	if err != nil {
		return p
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusOK {
		return p
	}
	var v struct {
		State *struct{} `json:"state"`
		WLED  *struct {
			Name string `json:"name"`
			Ver  string `json:"ver"`
		} `json:"wled"`
		Info *struct {
			Name string `json:"name"`
			Ver  string `json:"ver"`
		} `json:"info"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&v); err != nil {
		return p
	}
	if v.State == nil {
		return p
	}
	if v.WLED != nil && (v.WLED.Name != "" || v.WLED.Ver != "") {
		p.Name, p.Version = v.WLED.Name, v.WLED.Ver
		return p
	}
	if v.Info != nil && (v.Info.Name != "" || v.Info.Ver != "") {
		p.Name, p.Version = v.Info.Name, v.Info.Ver
	}
	return p
}

// handleEntry processes one discovered WLED entry (best IP pick, URL
// refresh for an adopted row, or register as available). Extracted from the
// reader loop so that loop stays a trivial, fully-cancellable for-select.
//
// Every scan re-probes a verified box over HTTP (one small GET /json):
// a failed probe means the box is simply retried on the next scan (a real
// WLED that was asleep at scan time must not be blackholed, and a junk
// responder costs only one small GET per scan), and a passed probe is what
// keeps a box that moved to a new address tracked (below).
//
// A verified box that has no controller row is NEVER written to the
// database: adoption is the user's explicit choice from the
// discovered-controllers panel. The entry only lands in the in-memory
// available registry (or is skipped if the user abandoned the box earlier
// this discovery session).
func (d *Discoverer) handleEntry(entry *mdns.ServiceEntry) {
	// First gate: the mDNS library hands us every service a responding device
	// advertises (zone-dump replies), so most entries are not WLEDs at all.
	if !isWLEDService(entry) {
		return
	}

	hostname := strings.TrimSuffix(entry.Host, ".")

	// Pick the best available IP.
	ip := entry.AddrV4
	if ip == nil {
		ip = entry.AddrV6
	}
	if ip == nil {
		ip = entry.Addr // deprecated fallback
	}
	if ip == nil {
		return // No IP, skip silently.
	}

	baseURL := wledBaseURL(ip, entry.Port)

	// Second gate: verify over HTTP that the device is actually a WLED
	// (advertising _wled._tcp is not the same as being WLED). Run on every
	// scan on purpose — it is the only way to notice a moved box, and it
	// costs one small GET.
	probe := ProbeWLEDURL(wledProbeClient, baseURL)
	if !probe.Valid() {
		return
	}

	// Already adopted? Keep the row's URL current (the box may have changed
	// address) and make sure it cannot linger in the available list.
	existing, err := d.findExistingWLED(hostname)
	if err == nil && existing != nil {
		if existing.LANURL != baseURL {
			existing.LANURL = baseURL
			if err := d.store.UpdateLEDController(context.Background(), existing); err != nil {
				log.Printf("could not update the LAN URL of adopted controller %s: %v", existing.Name, err)
			}
		}
		d.MarkAdopted(existing.Name, existing.AvahiName, existing.LANURL)
		return
	}

	// A new WLED device is NOT adopted on discovery: adoption is the user's
	// explicit choice from the discovered-controllers panel. Record the box
	// as available (in memory only, refreshed if the box moved) unless the
	// user abandoned it earlier this session.
	recorded, changed := d.RegisterDiscovered(hostname, probe, baseURL)
	if recorded && changed {
		// probe was validated above, so at least one of name/version is set.
		log.Printf("WLED controller available (not adopted): %s (%s) — firmware %s %s",
			probe.Name, baseURL, probe.Name, probe.Version)
	}
}

// DiscoveredWLED is a WLED controller the scan has verified that the user
// has not yet adopted. It lives in memory only: the database is written
// exclusively by the explicit adopt/abandon endpoints.
type DiscoveredWLED struct {
	Hostname  string `json:"hostname"`
	Name      string `json:"name"`
	AvahiName string `json:"avahi_name,omitempty"`
	LANURL    string `json:"lan_url"`
	Version   string `json:"version,omitempty"`
}

// boxKeys returns every normalised spelling of a box's identity: its names
// (with and without the .local suffix) plus its URL host. Matching is
// intersection-based, so an mDNS-announced name and a user-typed IP address
// still resolve to the same registry entry via the URL host.
func boxKeys(name, avahiName, lanURL string) map[string]bool {
	keys := make(map[string]bool)
	add := func(raw string) {
		k := strings.ToLower(strings.TrimSpace(raw))
		k = strings.TrimSuffix(k, ".")
		if k == "" {
			return
		}
		keys[k] = true
		if strings.HasSuffix(k, ".local") {
			keys[strings.TrimSuffix(k, ".local")] = true
		}
	}
	add(name)
	add(avahiName)
	if u, err := url.Parse(lanURL); err == nil {
		add(u.Hostname())
	}
	return keys
}

// sameBox reports whether two identity descriptions refer to the same
// physical controller (any normalised spelling intersects).
func sameBox(a, b map[string]bool) bool {
	for k := range a {
		if b[k] {
			return true
		}
	}
	return false
}

// RegisterDiscovered records a verified WLED the user has not adopted yet,
// refreshing an existing entry if the box moved. Boxes the user abandoned
// (declined) are not recorded while the discovery session is running; the
// record clears on the next session restart (see ResetRegistry), after
// which the box is offered again. It reports whether the box was recorded
// and whether its recorded identity or address changed, so callers log real
// events rather than steady-state rescans.
func (d *Discoverer) RegisterDiscovered(hostname string, probe WLEDProbe, baseURL string) (recorded, changed bool) {
	avahi := hostname
	if !strings.HasSuffix(avahi, ".local") {
		avahi += ".local"
	}
	entry := DiscoveredWLED{
		Hostname:  hostname,
		Name:      probe.Name,
		AvahiName: avahi,
		LANURL:    baseURL,
		Version:   probe.Version,
	}
	d.regMu.Lock()
	for k := range boxKeys(entry.Name, entry.AvahiName, entry.LANURL) {
		if d.declined[k] {
			d.regMu.Unlock()
			return false, false
		}
	}
	if prev, ok := d.discovered[hostname]; ok &&
		prev.LANURL == entry.LANURL && prev.Name == entry.Name &&
		prev.AvahiName == entry.AvahiName && prev.Version == entry.Version {
		d.regMu.Unlock()
		return true, false // already current — no notifier fire on a steady rescan
	}
	d.discovered[hostname] = entry
	d.regMu.Unlock()
	// The registry changed (a new box, or a moved/identity-changed one):
	// the UI's available list is now stale.
	d.notifyDiscovery("discovered")
	return true, true
}

// GetDiscovered returns a copy of the available (verified, not yet adopted,
// not declined) controllers for the settings panel.
func (d *Discoverer) GetDiscovered() []DiscoveredWLED {
	d.regMu.Lock()
	defer d.regMu.Unlock()
	out := make([]DiscoveredWLED, 0, len(d.discovered))
	for _, entry := range d.discovered {
		out = append(out, entry)
	}
	return out
}

// MarkAdopted drops the box from the available list and clears any declined
// record for it (adopting re-declares the user's intent, even immediately
// after an abandon of the same box).
func (d *Discoverer) MarkAdopted(name, avahiName, lanURL string) {
	keys := boxKeys(name, avahiName, lanURL)
	d.regMu.Lock()
	changed := false
	for host, entry := range d.discovered {
		if sameBox(keys, boxKeys(entry.Name, entry.AvahiName, entry.LANURL)) {
			delete(d.discovered, host)
			changed = true
		}
	}
	for k := range keys {
		if _, present := d.declined[k]; present {
			delete(d.declined, k)
			changed = true
		}
	}
	d.regMu.Unlock()
	// The scan path calls this for every adopted box on every scan, so only
	// a REAL change (an entry pruned, a decline cleared) fires — otherwise
	// the UI would be re-fetched on every 30 s tick.
	if changed {
		d.notifyDiscovery("adopted")
	}
}

// MarkDeclined records the box as user-abandoned so the running discovery
// session never re-offers it (it would otherwise bounce back a few seconds
// after the user removed it), and drops it from the available list. The
// record is in-memory and session-scoped: a discovery restart resets it, so
// re-enabling mDNS is a fresh sweep in which the box can be offered again.
func (d *Discoverer) MarkDeclined(name, avahiName, lanURL string) {
	keys := boxKeys(name, avahiName, lanURL)
	d.regMu.Lock()
	changed := false
	for host, entry := range d.discovered {
		if sameBox(keys, boxKeys(entry.Name, entry.AvahiName, entry.LANURL)) {
			delete(d.discovered, host)
			changed = true
		}
	}
	for k := range keys {
		if !d.declined[k] {
			d.declined[k] = true
			changed = true
		}
	}
	d.regMu.Unlock()
	// Same change-guard rationale as MarkAdopted: steady-state calls (a box
	// already declined) must not re-broadcast.
	if changed {
		d.notifyDiscovery("declined")
	}
}

// findExistingWLED checks if a WLED controller with the given hostname exists in the database.
func (d *Discoverer) findExistingWLED(hostname string) (*models.LEDController, error) {
	controllers, err := d.store.ListLEDControllers(context.Background())
	if err != nil {
		return nil, err
	}

	for _, ctrl := range controllers {
		if strings.Contains(ctrl.AvahiName, hostname) || strings.Contains(ctrl.Name, hostname) {
			return &ctrl, nil
		}
	}

	return nil, fmt.Errorf("not found")
}
