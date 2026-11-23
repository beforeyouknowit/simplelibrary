// Package tz keeps the process's IANA time zone data current.
//
// A self-hosted server reads its time zone from whatever the operating
// environment provides: the ZONEINFO environment variable, the OS zoneinfo
// directory, or the archive bundled with the Go toolchain. None of those is
// guaranteed to be up to date. Time zone rules change in the real world (a
// region adopts a permanent UTC offset, a country stops observing daylight
// saving, and so on), and a runtime whose tzdata predates such a change would
// silently apply the wrong offset.
//
// This package embeds a snapshot of the IANA time zone database built from a
// known-good release. At startup it inspects the host's own timezone data and,
// if that data is stale or absent, points ZONEINFO at the embedded snapshot so
// the process's time interpretation is correct regardless of the host. When the
// host is already current, the host wins and nothing is overridden.
package tz
