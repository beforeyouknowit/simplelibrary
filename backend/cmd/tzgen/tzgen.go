// Command tzgen regenerates the embedded IANA time zone archive that the
// server ships as a fallback for stale host timezone data.
//
// It repackages a *source* of compiled tzif files (a directory tree such as
// the tzdata "posix" output, or a .zip archive) into a new .zip, keeping only
// the canonical set of zone names and stamping the archive with the tzdata
// release the source was built from.
//
// Why a canonical name set? Go's $GOROOT/lib/time/zoneinfo.zip is the
// reference: it is the exact set of zones the runtime knows how to serve and
// the exact (stored, standard tzif) file format that time.LoadLocation reads
// from a ZONEINFO directory. By selecting the same names from the source we
// produce an archive that is a drop-in replacement for that fallback, but
// carrying whichever tzdata release the source was compiled from.
//
// The tool uses only long-stable standard-library APIs so it builds on the
// same toolchains the module targets.
//
// Usage:
//
//	tzgen -from <dir-or-zip> -o <out.zip> -release <tag> [-names-from <zip>]
//
// Example:
//
//	tzgen -from /path/to/tzdata/posix -release 2026f -o internal/tz/zoneinfo.zip
package main

import (
	"archive/zip"
	"flag"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// tzdbVersionName is the archive entry that records which tzdata release the
// embedded archive was built from. It is not a zone (it has no TZif header);
// it exists only so a running process can report the data's vintage.
const tzdbVersionName = "tzdb-version"

func main() {
	from := flag.String("from", "", "source of compiled tzif files: a directory tree (e.g. tzdata 'posix') or a .zip archive")
	namesFrom := flag.String("names-from", defaultNamesSource(), "a .zip archive whose entries define the canonical set of zone names to include (default: the Go toolchain zoneinfo.zip)")
	release := flag.String("release", "", "tzdata release tag to stamp into the archive (required)")
	out := flag.String("o", "zoneinfo.zip", "output .zip path")
	flag.Parse()

	if *from == "" {
		fatal("--from is required (a directory of compiled tzif files or a .zip archive)")
	}
	if *release == "" {
		fatal("--release is required (e.g. 2026f)")
	}
	if strings.TrimSpace(*release) != *release {
		fatal("--release must not contain leading/trailing whitespace")
	}

	names, err := canonicalNames(*namesFrom)
	if err != nil {
		fatal(fmt.Sprintf("reading canonical name set from %s: %v", *namesFrom, err))
	}

	src := &source{path: *from}
	if err := src.open(); err != nil {
		fatal(fmt.Sprintf("opening source %s: %v", *from, err))
	}

	missing, included, err := writeArchive(*out, *release, names, src)
	if err != nil {
		fatal(fmt.Sprintf("writing %s: %v", *out, err))
	}
	if len(missing) > 0 {
		fmt.Fprintf(os.Stderr, "tzgen: warning: %d canonical zone(s) missing from the source (skipped):", len(missing))
		for _, n := range missing {
			fmt.Fprintf(os.Stderr, " %s", n)
		}
		fmt.Fprintln(os.Stderr)
	}
	fmt.Printf("tzgen: wrote %s (%d zones, stored) stamped as tzdata %s\n", *out, included, *release)
}

// defaultNamesSource returns the Go toolchain's zoneinfo archive: the
// reference for both the canonical zone-name set and the stored/tzif file
// format. It is not a hard dependency — pass -names-from to override.
func defaultNamesSource() string {
	if root := runtime.GOROOT(); root != "" {
		return filepath.Join(root, "lib", "time", "zoneinfo.zip")
	}
	return ""
}

// canonicalNames returns the sorted list of zone names in a .zip archive,
// excluding directory entries and the version-stamp entry.
func canonicalNames(archivePath string) ([]string, error) {
	if archivePath == "" {
		return nil, fmt.Errorf("no name source specified")
	}
	f, err := os.Open(archivePath)
	if err != nil {
		return nil, err
	}
	defer f.Close() //nolint:errcheck
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	zr, err := zip.NewReader(f, st.Size())
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(zr.File))
	for _, e := range zr.File {
		name := strings.TrimPrefix(e.Name, "zoneinfo/")
		if name == "" || strings.HasSuffix(name, "/") {
			continue // directory entry
		}
		if name == tzdbVersionName {
			continue
		}
		seen[name] = true
	}
	names := make([]string, 0, len(seen))
	for n := range seen {
		names = append(names, n)
	}
	sort.Strings(names)
	return names, nil
}

// source is an open directory tree or .zip archive of tzif files.
type source struct {
	path  string
	isDir bool
}

func (s *source) open() error {
	fi, err := os.Stat(s.path)
	if err != nil {
		return err
	}
	s.isDir = fi.IsDir()
	return nil
}

// read returns the raw tzif bytes for a zone name, or false if absent.
func (s *source) read(name string) ([]byte, bool) {
	if s.isDir {
		data, err := os.ReadFile(filepath.Join(s.dir(), filepath.FromSlash(name)))
		if err != nil {
			return nil, false
		}
		return data, true
	}
	f, err := os.Open(s.path)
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
		if e.Name == name || e.Name == "zoneinfo/"+name {
			r, err := e.Open()
			if err != nil {
				return nil, false
			}
			data, err := io.ReadAll(r)
			_ = r.Close()
			if err != nil {
				return nil, false
			}
			return data, true
		}
	}
	return nil, false
}

// dir is the source root; only valid when isDir is true.
func (s *source) dir() string { return s.path }

// writeArchive writes the stored-entry output archive for the given names,
// reading each zone's bytes from src and stamping the release. It returns the
// names that were missing (skipped) and the count of zones written.
func writeArchive(outPath, release string, names []string, src *source) (missing []string, included int, err error) {
	tmp := outPath + ".tmp"
	_ = os.Remove(tmp)
	f, err := os.Create(tmp)
	if err != nil {
		return nil, 0, err
	}
	zw := zip.NewWriter(f)
	defer zw.Close() //nolint:errcheck

	add := func(name string, data []byte) error {
		h := &zip.FileHeader{
			Name:               name,
			Method:             zip.Store, // uncompressed, matching the reference archive
			UncompressedSize64: uint64(len(data)),
			CompressedSize64:   uint64(len(data)),
			CRC32:              crc32.ChecksumIEEE(data),
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	}

	for _, name := range names {
		data, ok := src.read(name)
		if !ok {
			missing = append(missing, name)
			continue
		}
		if err := add(name, data); err != nil {
			_ = f.Close()
			_ = os.Remove(tmp)
			return missing, included, fmt.Errorf("write %s: %w", name, err)
		}
		included++
	}

	if err := add(tzdbVersionName, []byte(release+"\n")); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return missing, included, fmt.Errorf("write %s: %w", tzdbVersionName, err)
	}

	if err := zw.Close(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return missing, included, fmt.Errorf("close archive: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return missing, included, fmt.Errorf("close file: %w", err)
	}
	if err := os.Rename(tmp, outPath); err != nil {
		_ = os.Remove(tmp)
		return missing, included, fmt.Errorf("rename into place: %w", err)
	}
	return missing, included, nil
}

func fatal(msg string) {
	fmt.Fprintln(os.Stderr, "tzgen: "+msg)
	os.Exit(2)
}
