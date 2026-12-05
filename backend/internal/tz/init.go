package tz

import (
	"log"
	"os"
	"path/filepath"
)

// Init makes the process's timezone interpretation correct regardless of the
// host it runs on. It inspects the host's own timezone data (check):
//
//   - If that data is current, the host is left alone (the better of host and
//     embedded is, plainly, the host).
//   - If that data is stale or absent, Init extracts the embedded IANA
//     snapshot to a private temporary directory and points ZONEINFO at it. The
//     Go runtime consults ZONEINFO first, so the process then interprets time
//     with current data even though the host's own tzdata is not.
//
// Init must run before the process's first timezone resolution: the time
// package latches its data source on the first location lookup, so the
// ZONEINFO override has to be in place before anything resolves a zone. Call
// it once, early in startup, and run the returned cleanup during shutdown.
// On any failure it logs and leaves the host data in place rather than
// degrading the process.
func Init() (cleanup func()) {
	source, current := check()
	if current {
		log.Printf("tz: host time zone data is current (via %s); using host data", source)
		return func() {}
	}

	dir, err := os.MkdirTemp("", "simplelibrary-tzdata-")
	if err != nil {
		log.Printf("tz: host time zone data is stale or absent (via %s); could not create fallback dir (%v); keeping host data", source, err)
		return func() {}
	}
	if err := extractArchive(dir); err != nil {
		_ = os.RemoveAll(dir)
		log.Printf("tz: host time zone data is stale or absent (via %s); extracting the embedded snapshot failed (%v); keeping host data", source, err)
		return func() {}
	}

	_ = os.Setenv("ZONEINFO", dir)
	log.Printf("tz: host time zone data is stale or absent (via %s); using embedded tzdata %s (ZONEINFO=%s)", source, Release(), dir)
	return func() { _ = os.RemoveAll(dir) }
}

// extractArchive writes every zone in the embedded snapshot under dir,
// preserving each zone's relative path (dir/America/Vancouver, etc.). The
// version-stamp entry is skipped; every zone is written as a regular file.
func extractArchive(dir string) error {
	for _, name := range entryNames() {
		if name == tzdbVersionName {
			continue
		}
		data, ok := zoneBytes(name)
		if !ok {
			continue
		}
		full := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}
