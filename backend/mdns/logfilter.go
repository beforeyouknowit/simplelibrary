package mdns

import (
	"io"
	"log"
	"strings"
	"sync"
)

// errMarker prefixes every error the hashicorp/mdns library logs, from
// both its query handler (server.go) and its client read loop
// (client.go). LAN peers routinely send packets this responder / query
// client cannot or need not answer ("dns: empty NSEC block",
// "Failed to read packet", "Failed to unpack packet", …), so those lines
// are expected noise rather than real failures — the discovery itself
// works regardless.
const errMarker = "[ERR] mdns: Failed to"

// bindMarker identifies the one class of library error line that is NOT
// noise: a bind failure means our own socket could not open, which is a
// real startup problem the user needs to see.
const bindMarker = "Failed to bind to udp"

// isNoisyMDNSLogLine reports whether a std-log line is expected
// hashicorp/mdns LAN noise (dropped) rather than a real failure
// (kept, e.g. the udp bind errors).
func isNoisyMDNSLogLine(line string) bool {
	return strings.Contains(line, errMarker) &&
		!strings.Contains(line, bindMarker)
}

// mdnsLogFilter wraps an io.Writer and drops the expected
// hashicorp/mdns LAN-noise lines above, passing every other message
// through unchanged. It filters by marker rather than by replacing
// the whole std log destination, so the backend's other std-log
// callers are unaffected.
type mdnsLogFilter struct {
	// delegate is the std log's writer as it was before the filter was
	// installed. It is set once at install time and never replaced, so
	// no lock is needed.
	delegate io.Writer
}

// Write drops the hashicorp/mdns query-error spam and forwards
// everything else. The std log performs one write per record, so a
// per-write marker check is sufficient.
func (f *mdnsLogFilter) Write(p []byte) (int, error) {
	if isNoisyMDNSLogLine(string(p)) {
		return len(p), nil
	}
	return f.delegate.Write(p)
}

var (
	logFilterMu     sync.Mutex
	logFilterActive bool
)

// installMDNSLogFilter installs the LAN-noise filter on the std log
// once for the process lifetime. The hashicorp/mdns server handles
// queries in long-lived goroutines (and we run up to two servers —
// IPv4 + IPv6), so a lifetime filter is deliberately not restored on
// Stop: it is inert until such a line is actually logged, and saving /
// restoring around the server lifecycle would race those goroutines.
func installMDNSLogFilter() {
	logFilterMu.Lock()
	defer logFilterMu.Unlock()
	if logFilterActive {
		return
	}
	log.SetOutput(&mdnsLogFilter{delegate: log.Writer()})
	logFilterActive = true
}
