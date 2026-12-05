// Command tzcheck reports how a named IANA zone behaves under a specific
// tzdata source, so a deployment (or a dev machine) can confirm in seconds
// whether its timezone data is current.
//
// Two sources, chosen by flag:
//
//	(default)   time.LoadLocation — the *effective* source for this binary:
//	            the ZONEINFO env var, then the OS zoneinfo directory, then
//	            $GOROOT/lib/time/zoneinfo.zip, then the embedded
//	            time/tzdata archive (last resort only — the OS file wins
//	            whenever it exists).
//	-zip FILE   read one zone from a zoneinfo zip archive (e.g. the copy
//	            bundled with the Go toolchain at $(go env GOROOT)/lib/time/
//	            zoneinfo.zip) via time.LoadLocationFromTZData — the
//	            archive's data, independent of the host OS.
//
// Usage:
//
//	tzcheck [zone]                 # effective source (default America/Vancouver)
//	tzcheck -zip FILE [zone]       # archive source
//
// It prints the zone abbreviation + UTC offset at three fixed local instants
// that discriminate stale from current data for BC's 2026 move to permanent
// UTC-7: before the 2026-03-08 spring-forward, in summer, and after the
// 2026-11-01 boundary where stale data would fall back to UTC-8.
package main

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"time"
)

func main() {
	args := os.Args[1:]
	zipPath := ""
	if len(args) > 0 && args[0] == "-zip" {
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "usage: tzcheck -zip FILE [zone]")
			os.Exit(2)
		}
		zipPath = args[1]
		args = args[2:]
	}
	zone := "America/Vancouver"
	if len(args) > 0 {
		zone = args[0]
	}

	var (
		loc *time.Location
		err error
		src string
	)
	if zipPath != "" {
		loc, err = loadFromZip(zipPath, zone)
		src = fmt.Sprintf("zip archive %s", zipPath)
	} else {
		loc, err = time.LoadLocation(zone)
		src = "effective (ZONEINFO env → OS zoneinfo → $GOROOT zip → embedded time/tzdata)"
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "tzcheck: %s: %v\n", zone, err)
		os.Exit(1)
	}

	fmt.Printf("zone: %s  source: %s\n", zone, src)
	for _, t := range []time.Time{
		time.Date(2026, 2, 15, 12, 0, 0, 0, loc),
		time.Date(2026, 6, 15, 12, 0, 0, 0, loc),
		time.Date(2026, 11, 15, 12, 0, 0, 0, loc),
	} {
		abbr, off := t.Zone()
		fmt.Printf("  %s  %-8s  UTC%+03d:%02d\n", t.Format("2006-01-02"), abbr, off/3600, (off%3600)/60)
	}
}

// loadFromZip extracts one zone file from a zoneinfo zip archive (the
// container format used by $GOROOT/lib/time/zoneinfo.zip) and builds a
// Location from it.
func loadFromZip(zipPath, zone string) (*time.Location, error) {
	f, err := os.Open(zipPath)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", zipPath, err)
	}
	defer f.Close() //nolint:errcheck

	st, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat %s: %w", zipPath, err)
	}
	zr, err := zip.NewReader(f, st.Size())
	if err != nil {
		return nil, fmt.Errorf("read zip %s: %w", zipPath, err)
	}
	for _, entry := range zr.File {
		if entry.Name == zone || entry.Name == "zoneinfo/"+zone {
			rc, err := entry.Open()
			if err != nil {
				return nil, fmt.Errorf("open %s in zip: %w", entry.Name, err)
			}
			defer rc.Close() //nolint:errcheck
			raw, err := io.ReadAll(rc)
			if err != nil {
				return nil, fmt.Errorf("read %s: %w", entry.Name, err)
			}
			return time.LoadLocationFromTZData(zone, raw)
		}
	}
	return nil, fmt.Errorf("zone %q not found in %s", zone, zipPath)
}
