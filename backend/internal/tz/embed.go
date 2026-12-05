package tz

import (
	"archive/zip"
	"bytes"
	"embed"
	"io"
	"sort"
	"strings"
)

// tzdbVersionName is the archive entry that records the tzdata release the
// embedded snapshot was built from. It is not a zone (no TZif header); it
// exists only so a running process can report the snapshot's vintage.
const tzdbVersionName = "tzdb-version"

//go:embed zoneinfo.zip
var embeddedArchive embed.FS

// archiveBytes is the embedded snapshot as a single byte slice, ready for a
// zip reader.
var archiveBytes = func() []byte {
	b, err := embeddedArchive.ReadFile("zoneinfo.zip")
	if err != nil {
		// A build that lacks the generated archive is a packaging bug; surface
		// it rather than fail at an obscure later call site.
		panic("tz: embedded zoneinfo.zip is missing: " + err.Error())
	}
	return b
}()

// archiveZip is a reader over the embedded snapshot.
var archiveZip = func() *zip.Reader {
	zr, err := zip.NewReader(bytes.NewReader(archiveBytes), int64(len(archiveBytes)))
	if err != nil {
		panic("tz: embedded zoneinfo.zip is not a valid zip: " + err.Error())
	}
	return zr
}()

// Release returns the tzdata release tag the embedded snapshot was built from
// (for example "2026f"), or "" if the archive carries no stamp.
func Release() string {
	for _, e := range archiveZip.File {
		if e.Name == tzdbVersionName {
			rc, err := e.Open()
			if err != nil {
				return ""
			}
			defer rc.Close() //nolint:errcheck
			b, err := io.ReadAll(rc)
			if err != nil {
				return ""
			}
			return strings.TrimSpace(string(b))
		}
	}
	return ""
}

// entryNames returns the sorted names of all entries in the embedded snapshot,
// including the version stamp.
func entryNames() []string {
	names := make([]string, 0, len(archiveZip.File))
	for _, e := range archiveZip.File {
		if strings.HasSuffix(e.Name, "/") {
			continue
		}
		names = append(names, e.Name)
	}
	sort.Strings(names)
	return names
}

// zoneBytes returns the raw tzif bytes for a single zone from the embedded
// snapshot, or false if the zone is absent.
func zoneBytes(name string) ([]byte, bool) {
	for _, e := range archiveZip.File {
		if e.Name == name {
			rc, err := e.Open()
			if err != nil {
				return nil, false
			}
			defer rc.Close() //nolint:errcheck
			b, err := io.ReadAll(rc)
			if err != nil {
				return nil, false
			}
			return b, true
		}
	}
	return nil, false
}
