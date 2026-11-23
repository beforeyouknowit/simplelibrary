package tz

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// utc returns the Unix timestamp for a calendar date at 12:00 UTC.
func utc(t *testing.T, y int, m time.Month, d int) int64 {
	t.Helper()
	return time.Date(y, m, d, 12, 0, 0, 0, time.UTC).Unix()
}

// buildTZIf renders a minimal tzif file from its logical parts. version is the
// file version byte: 0 for the 32-bit form, '2' for the 64-bit form (which
// repeats the 32-bit form, mirroring real tzif files). It is a test oracle for
// parseTZIf and the staleness logic, independent of any shipped data.
func buildTZIf(t *testing.T, version byte, times []int64, typeIdx []byte, gmtoffs []int32, isdsts []byte, abbrs []string) []byte {
	t.Helper()
	if len(times) != len(typeIdx) || len(gmtoffs) != len(isdsts) || len(gmtoffs) != len(abbrs) {
		t.Fatalf("inconsistent fixture shapes")
	}
	// Abbreviation characters, null-separated, with each type's index into it.
	var chars []byte
	abbrIdx := make([]byte, len(abbrs))
	for i, a := range abbrs {
		abbrIdx[i] = byte(len(chars))
		chars = append(chars, a...)
		chars = append(chars, 0)
	}
	timecnt := uint32(len(times))
	typecnt := uint32(len(gmtoffs))
	charcnt := uint32(len(chars))

	var buf bytes.Buffer
	writeHeader := func() {
		buf.WriteString("TZif")
		buf.WriteByte(version)
		buf.Write(make([]byte, 15))
		for _, c := range []uint32{0, 0, 0, timecnt, typecnt, charcnt} {
			var b [4]byte
			binary.BigEndian.PutUint32(b[:], c)
			buf.Write(b[:])
		}
	}
	writeData := func(sixtyFour bool) {
		for _, ts := range times {
			if sixtyFour {
				var b [8]byte
				binary.BigEndian.PutUint64(b[:], uint64(ts))
				buf.Write(b[:])
			} else {
				var b [4]byte
				binary.BigEndian.PutUint32(b[:], uint32(int32(ts)))
				buf.Write(b[:])
			}
		}
		buf.Write(typeIdx)
		for i := range gmtoffs {
			var b [4]byte
			binary.BigEndian.PutUint32(b[:], uint32(gmtoffs[i]))
			buf.Write(b[:])
			buf.WriteByte(isdsts[i])
			buf.WriteByte(abbrIdx[i])
		}
		buf.Write(chars)
	}

	writeHeader()
	writeData(false)
	if version != 0 {
		writeHeader()
		writeData(true)
	}
	return buf.Bytes()
}

// An 8-hour and 7-hour offset west of UTC.
const (
	offPST = -8 * 3600
	offPDT = -7 * 3600
)

// TestParseTZIf_EMBEDded pins the item's core hermetic assertion: the embedded
// America/Vancouver reflects current tzdata — UTC-8 before the 2026
// spring-forward and UTC-7 after 2026-11-01 (no fall-back).
func TestParseTZIf_EMBEDded(t *testing.T) {
	data, ok := zoneBytes(probeZone)
	if !ok {
		t.Fatalf("embedded archive is missing %s", probeZone)
	}
	zi, err := parseTZIf(data)
	if err != nil {
		t.Fatalf("parse embedded %s: %v", probeZone, err)
	}
	if got := zi.offsetAt(winterInstant); got != winterOffset {
		t.Errorf("winter 2026 offset = %d, want %d", got, winterOffset)
	}
	if got := zi.offsetAt(autumnInstant); got != autumnOffset {
		t.Errorf("autumn 2026 offset = %d, want %d (no fall-back)", got, autumnOffset)
	}
	if !isCurrent(zi) {
		t.Errorf("isCurrent(embedded %s) = false, want true", probeZone)
	}
}

// TestParseTZIf_Fixture covers the reader against hand-built zones (32-bit and
// 64-bit forms) with known transition behaviour.
func TestParseTZIf_Fixture(t *testing.T) {
	// A zone that is -8 in winter and -7 in summer (DST), with one spring
	// forward and one fall back in 2026.
	spring := utc(t, 2026, time.March, 8)
	fall := utc(t, 2026, time.November, 1)
	for _, version := range []byte{0, '2'} {
		data := buildTZIf(t, version,
			[]int64{spring, fall},
			[]byte{1, 0},
			[]int32{offPST, offPDT},
			[]byte{0, 1},
			[]string{"PST", "PDT"})
		zi, err := parseTZIf(data)
		if err != nil {
			t.Fatalf("version %q: parse: %v", version, err)
		}
		// Winter (before spring forward): standard -8.
		if got := zi.offsetAt(utc(t, 2026, time.February, 15)); got != offPST {
			t.Errorf("version %q winter = %d, want %d", version, got, offPST)
		}
		// Summer (after spring, before fall): -7.
		if got := zi.offsetAt(utc(t, 2026, time.June, 15)); got != offPDT {
			t.Errorf("version %q summer = %d, want %d", version, got, offPDT)
		}
		// Autumn (after fall-back): -8 again.
		if got := zi.offsetAt(autumnInstant); got != offPST {
			t.Errorf("version %q autumn = %d, want %d", version, got, offPST)
		}
	}
}

// TestParseTZIf_RejectsGarbage ensures non-tzif input is an error, not a
// silent zero.
func TestParseTZIf_RejectsGarbage(t *testing.T) {
	for _, in := range [][]byte{
		nil,
		{0, 1, 2},
		[]byte("definitely not a time zone file"),
		{byte('T'), byte('Z'), byte('i'), byte('f'), 0x7f, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, // bad version
	} {
		if _, err := parseTZIf(in); err == nil {
			t.Errorf("parseTZIf(%q) succeeded, want error", in)
		}
	}
}

// TestIsCurrent_StaleAndCurrent checks the staleness criterion against the two
// shapes of data that matter: data that predates the change (stale) and data
// that models it (current).
func TestIsCurrent_StaleAndCurrent(t *testing.T) {
	spring := utc(t, 2026, time.March, 8)
	fall := utc(t, 2026, time.November, 1)

	// Stale: normal DST — -8 winter, -7 summer, back to -8 after the fall.
	stale := buildTZIf(t, '2',
		[]int64{spring, fall},
		[]byte{1, 0},
		[]int32{offPST, offPDT},
		[]byte{0, 1},
		[]string{"PST", "PDT"})
	if zi, err := parseTZIf(stale); err != nil {
		t.Fatal(err)
	} else if isCurrent(zi) {
		t.Errorf("isCurrent(stale) = true, want false (autumn should fall back to -8)")
	}

	// Current: spring forward to -7, then a TYPE-only change to a permanent
	// -7 (no offset shift) at the fall boundary.
	current := buildTZIf(t, '2',
		[]int64{spring, fall},
		[]byte{1, 2},
		[]int32{offPST, offPDT, offPDT}, // third type: permanent -7
		[]byte{0, 1, 0},
		[]string{"PST", "PDT", "PCT"})
	if zi, err := parseTZIf(current); err != nil {
		t.Fatal(err)
	} else if !isCurrent(zi) {
		t.Errorf("isCurrent(current) = false, want true")
	}
}

// TestCheck_UsesZoneinfo verifies check() honours a ZONEINFO directory and
// reports the correct verdict for both current and stale data.
func TestCheck_UsesZoneinfo(t *testing.T) {
	cases := []struct {
		name    string
		current bool
		build   func() []byte
	}{
		{"current", true, func() []byte {
			spring := utc(t, 2026, time.March, 8)
			fall := utc(t, 2026, time.November, 1)
			return buildTZIf(t, '2', []int64{spring, fall}, []byte{1, 2},
				[]int32{offPST, offPDT, offPDT}, []byte{0, 1, 0}, []string{"PST", "PDT", "PCT"})
		}},
		{"stale", false, func() []byte {
			spring := utc(t, 2026, time.March, 8)
			fall := utc(t, 2026, time.November, 1)
			return buildTZIf(t, '2', []int64{spring, fall}, []byte{1, 0},
				[]int32{offPST, offPDT}, []byte{0, 1}, []string{"PST", "PDT"})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeZoneFile(t, dir, probeZone, tc.build())
			t.Setenv("ZONEINFO", dir)

			// The source must be found (present + parseable) and match the verdict.
			if source, got := check(); source == "none" {
				t.Fatalf("check() found no source, want the ZONEINFO dir")
			} else if got != tc.current {
				t.Errorf("check() current = %v, want %v (source %q)", got, tc.current, source)
			}
		})
	}
}

// writeZoneFile writes a zone's bytes to dir/name, creating parent dirs.
func writeZoneFile(t *testing.T, dir, name string, data []byte) {
	t.Helper()
	full := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", name, err)
	}
	if err := os.WriteFile(full, data, 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

// TestRelease returns the stamp embedded in the shipped archive.
func TestRelease(t *testing.T) {
	if got := Release(); got == "" {
		t.Errorf("Release() = empty, want a tzdata release tag")
	}
	t.Logf("embedded archive is tzdata %s with %d entries", Release(), len(entryNames()))
}
