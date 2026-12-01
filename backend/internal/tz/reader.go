package tz

import (
	"errors"
	"sort"
)

// errBadTZif is returned when the input does not look like a tzif file.
var errBadTZif = errors.New("tz: malformed tzif data")

// tzif is the subset of a parsed tzif file (RFC 1341 / tzfile(5)) needed to
// answer "what UTC offset applies at this instant?": the transition times, the
// per-transition type index, the type table, and the abbreviation characters.
type tzif struct {
	version   int
	times     []int64 // transition times, seconds since 1970-01-01 UTC
	typeIdx   []int   // type index that takes effect at each transition
	types     []tzType
	abbrChars []byte // null-separated abbreviation strings
}

// tzType is one entry of the tzif type table. gmtoff is seconds east of UTC
// (the tzif sign convention); a negative value is west of UTC.
type tzType struct {
	gmtoff  int32
	isDST   bool
	abbrIdx int32
}

// offsetAt returns the UTC offset (seconds east of UTC) in force at unixSec.
// Before the first transition the type-0 offset applies; otherwise the type
// associated with the most recent transition at or before unixSec applies.
func (z *tzif) offsetAt(unixSec int64) int {
	if len(z.types) == 0 {
		return 0
	}
	if len(z.times) == 0 || unixSec < z.times[0] {
		return int(z.types[0].gmtoff)
	}
	// First transition strictly after unixSec, minus one, is the active one.
	i := sort.Search(len(z.times), func(j int) bool { return z.times[j] > unixSec }) - 1
	if ti := z.typeIdx[i]; ti >= 0 && ti < len(z.types) {
		return int(z.types[ti].gmtoff)
	}
	return int(z.types[0].gmtoff)
}

// abbrAt returns the abbreviation (e.g. "PDT") for the zone in force at
// unixSec, or "" if it cannot be determined.
func (z *tzif) abbrAt(unixSec int64) string { //nolint:unused // kept for future tz abbreviation support
	if len(z.types) == 0 {
		return ""
	}
	ti := 0
	if len(z.times) > 0 && unixSec >= z.times[0] {
		i := sort.Search(len(z.times), func(j int) bool { return z.times[j] > unixSec }) - 1
		ti = z.typeIdx[i]
	}
	if ti < 0 || ti >= len(z.types) {
		ti = 0
	}
	idx := int(z.types[ti].abbrIdx)
	if idx < 0 || idx >= len(z.abbrChars) {
		return ""
	}
	end := idx
	for end < len(z.abbrChars) && z.abbrChars[end] != 0 {
		end++
	}
	return string(z.abbrChars[idx:end])
}

// tzReader is a bounds-checked, big-endian reader over a tzif byte slice.
type tzReader struct {
	data []byte
	p    int
}

func (r *tzReader) read(n int) []byte {
	if r.p+n > len(r.data) {
		r.p = len(r.data)
		return nil
	}
	b := r.data[r.p : r.p+n]
	r.p += n
	return b
}

func (r *tzReader) big4() (uint32, bool) {
	b := r.read(4)
	if len(b) < 4 {
		return 0, false
	}
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3]), true
}

func (r *tzReader) big8() (uint64, bool) {
	b := r.read(8)
	if len(b) < 8 {
		return 0, false
	}
	var v uint64
	for i := 0; i < 8; i++ {
		v = v<<8 | uint64(b[i])
	}
	return v, true
}

func (r *tzReader) byte() (byte, bool) {
	b := r.read(1)
	if len(b) < 1 {
		return 0, false
	}
	return b[0], true
}

// parseTZIf parses standard tzif bytes into the offset-at-instant view. It is
// independent of time.Location on purpose: it reads the raw file format, so it
// works on the module's supported Go toolchains and can validate zone files
// without the time package's once-per-process source resolution.
func parseTZIf(data []byte) (*tzif, error) {
	if len(data) < 20 || string(data[:4]) != "TZif" {
		return nil, errBadTZif
	}
	var version int
	switch data[4] {
	case 0:
		version = 1
	case '2', '3':
		version = 2 // 64-bit transition times; v2 and v3 are read identically
	default:
		return nil, errBadTZif
	}

	r := &tzReader{data: data, p: 20}
	// The six header counts, in tzfile order:
	// [0] UTC/local indicators  [1] standard/wall indicators
	// [2] leap-second records   [3] transition times
	// [4] local time types      [5] abbreviation characters
	const (
		cIsGMT = iota
		cIsStd
		cLeap
		cTime
		cType
		cChar
	)
	readCounts := func() ([6]uint32, bool) {
		var c [6]uint32
		for i := range c {
			v, ok := r.big4()
			if !ok {
				return c, false
			}
			c[i] = v
		}
		return c, true
	}
	counts, ok := readCounts()
	if !ok {
		return nil, errBadTZif
	}

	// A tzif v2/v3 file repeats its data in a 64-bit form after the 32-bit
	// form. Skip the 32-bit form (and the repeated header) to land on the
	// 64-bit counts; the 64-bit form spans a wider date range.
	if version > 1 {
		skip := int(counts[cTime])*4 + int(counts[cTime]) + int(counts[cType])*6 + int(counts[cChar]) +
			int(counts[cLeap])*8 + int(counts[cIsStd]) + int(counts[cIsGMT]) + 4 + 16
		r.read(skip)
		counts, ok = readCounts()
		if !ok {
			return nil, errBadTZif
		}
	}

	timecnt, typecnt, charcnt := counts[cTime], counts[cType], counts[cChar]

	zi := &tzif{version: version}
	timeSize := 4
	if version > 1 {
		timeSize = 8
	}
	zi.times = make([]int64, timecnt)
	for i := uint32(0); i < timecnt; i++ {
		var t int64
		if timeSize == 8 {
			v, ok := r.big8()
			if !ok {
				return nil, errBadTZif
			}
			t = int64(v)
		} else {
			v, ok := r.big4()
			if !ok {
				return nil, errBadTZif
			}
			t = int64(int32(v))
		}
		zi.times[i] = t
	}
	zi.typeIdx = make([]int, timecnt)
	for i := uint32(0); i < timecnt; i++ {
		b, ok := r.byte()
		if !ok {
			return nil, errBadTZif
		}
		zi.typeIdx[i] = int(b)
	}
	zi.types = make([]tzType, typecnt)
	for i := uint32(0); i < typecnt; i++ {
		gm, ok := r.big4()
		if !ok {
			return nil, errBadTZif
		}
		zi.types[i].gmtoff = int32(gm)
		dst, ok := r.byte()
		if !ok {
			return nil, errBadTZif
		}
		zi.types[i].isDST = dst != 0
		ab, ok := r.byte()
		if !ok {
			return nil, errBadTZif
		}
		zi.types[i].abbrIdx = int32(ab)
	}
	zi.abbrChars = r.read(int(charcnt))
	if len(zi.abbrChars) < int(charcnt) {
		return nil, errBadTZif
	}
	if typecnt == 0 {
		return nil, errBadTZif
	}
	return zi, nil
}
