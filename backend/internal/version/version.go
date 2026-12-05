// Package version carries the build metadata stamped at compile time.
//
// The Makefile (and any release build) overrides both variables with
// -ldflags, e.g. -X simplelibrary/internal/version.Version=1.0.2
// -X simplelibrary/internal/version.GitCommit=$(git rev-parse --short HEAD).
// A plain `go run .` / `go build` without the flags reports the dev values.
package version

// Version is the application version (the semver release tag, or dev).
var Version = "0.1.0-dev"

// GitCommit is the short commit hash the build was made from (or unknown).
var GitCommit = "unknown"
