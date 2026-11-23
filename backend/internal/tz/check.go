package tz

import (
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// The zone whose 2026 behaviour discriminates current tzdata from stale tzdata.
//
// British Columbia moved to a permanent UTC-07:00 in 2026 (its last clock
// change was the 2026 spring-forward, so it no longer falls back in autumn).
// The zone name is unchanged (America/Vancouver); only the tzdata *data*
// differs. Probing it at two fixed instants pins the difference:
//
//   - winter 2026 (before the spring-forward): standard time, UTC-8.
//   - autumn 2026 (after the 2026-11-01 boundary): UTC-7 (no fall-back) in
//     current data, but UTC-8 in data that predates the change.
//
// So a source is current iff winter is UTC-8 AND autumn is UTC-7.
const probeZone = "America/Vancouver"

const (
	winterOffset = -8 * 3600 // UTC-8 before the 2026 spring-forward
	autumnOffset = -7 * 3600 // UTC-7 after 2026-11-01 (permanent)
)

// probeInstants are fixed UTC instants (as seconds since the Unix epoch) used
// by the staleness test. They are computed once from calendar dates, not from
// the host's timezone data, so the test is independent of whatever data is
// under inspection.
var (
	winterInstant = dateInstant(2026, 2, 15)
	autumnInstant = dateInstant(2026, 11, 15)
)

func dateInstant(year int, month, day int) int64 {
	// time.Date + time.UTC are stable and deterministic; using the UTC location
	// (never the host "Local") keeps the probe independent of the data under test.
	return time.Date(year, time.Month(month), day, 12, 0, 0, 0, time.UTC).Unix()
}

// isCurrent reports whether the parsed zone reflects current tzdata (see the
// constants above).
func isCurrent(zi *tzif) bool {
	winter := zi.offsetAt(winterInstant)
	autumn := zi.offsetAt(autumnInstant)
	return winter == winterOffset && autumn == autumnOffset
}

// zoneSource is one place a timezone database might live, in the order the
// Go runtime consults them.
type zoneSource struct {
	label string                // human-readable, for logging
	read  func() ([]byte, bool) // zone bytes and whether the zone is present
}

// check() inspects the host's timezone data and reports whether it is current.
//
// It walks the same sources the Go runtime uses to resolve a zone name — the
// ZONEINFO environment variable, then the standard OS zoneinfo directories,
// then the archive bundled with the Go toolchain — in that order, and evaluates
// the staleness test on the first source that actually contains a parseable
// America/Vancouver. That mirrors the runtime: an absent or unparseable source
// is skipped, and the first good one is the one the process would use.
//
// check never calls the time package's location loader, so it cannot pin the
// process's timezone-source choice; that decision is left to Init.
func check() (source string, current bool) {
	for _, s := range hostSources() {
		data, ok := s.read()
		if !ok {
			continue // absent: the runtime skips to the next source
		}
		zi, err := parseTZIf(data)
		if err != nil {
			continue // present but unparseable: the runtime falls through
		}
		return s.label, isCurrent(zi)
	}
	return "none", false
}

// hostSources returns the candidate timezone sources in the Go runtime's
// precedence order.
func hostSources() []zoneSource {
	var out []zoneSource

	if z := os.Getenv("ZONEINFO"); z != "" {
		out = append(out, zoneSource{
			label: "ZONEINFO=" + z,
			read:  readFromZONEINFO(z),
		})
	}

	for _, dir := range osZoneDirs() {
		dir := dir
		out = append(out, zoneSource{
			label: dir,
			read: func() ([]byte, bool) {
				b, err := os.ReadFile(filepath.Join(dir, probeZone))
				if err != nil {
					return nil, false
				}
				return b, true
			},
		})
	}

	if root := runtime.GOROOT(); root != "" {
		gorootZip := filepath.Join(root, "lib", "time", "zoneinfo.zip")
		out = append(out, zoneSource{
			label: gorootZip,
			read:  func() ([]byte, bool) { return readFromZip(gorootZip, probeZone) },
		})
	}

	return out
}

// osZoneDirs are the standard system zoneinfo directories, in the order the Go
// runtime probes them (plus one common variant).
func osZoneDirs() []string {
	return []string{
		"/usr/share/zoneinfo",
		"/usr/share/lib/zoneinfo",
		"/usr/lib/locale/TZ",
		"/etc/zoneinfo",
		"/usr/lib/zoneinfo",
	}
}

// readFromZONEINFO returns a reader for probeZone from the ZONEINFO value,
// which may name a directory or an uncompressed zip archive.
func readFromZONEINFO(value string) func() ([]byte, bool) {
	if filepath.Ext(value) == ".zip" {
		return func() ([]byte, bool) { return readFromZip(value, probeZone) }
	}
	return func() ([]byte, bool) {
		b, err := os.ReadFile(filepath.Join(value, probeZone))
		if err != nil {
			return nil, false
		}
		return b, true
	}
}
