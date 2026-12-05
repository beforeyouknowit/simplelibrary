package tz

import (
	"archive/zip"
	"io"
	"os"
)

// readFromZip returns the bytes of a single zone entry from a .zip archive,
// or false if the archive cannot be opened or the entry is absent.
func readFromZip(zipPath, name string) ([]byte, bool) {
	f, err := os.Open(zipPath)
	if err != nil {
		return nil, false
	}
	defer f.Close() //nolint:errcheck
	st, err := f.Stat()
	if err != nil {
		return nil, false
	}
	zr, err := zip.NewReader(f, st.Size())
	if err != nil {
		return nil, false
	}
	for _, e := range zr.File {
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
