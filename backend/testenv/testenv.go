// Package testenv pins the Go test suite to a development environment
// (development tooling may only run under development).
package testenv

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// RequireDevelopment is called from each test package's TestMain. The Go
// suite exercises development behaviour (schema auto-migration, the dev test
// WLED controller, debug paths), so it is only valid in a development
// context: an ambient APP_ENV that is unset or staging/production fails the
// run with a loud message. A development value (or the dev alias) is
// normalised and exported for the duration of the run.
func RequireDevelopment(m *testing.M) int {
	raw := os.Getenv("APP_ENV")
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "development", "dev":
		_ = os.Setenv("APP_ENV", "development")
		return m.Run()
	case "":
		fmt.Fprintln(os.Stderr, "testenv: APP_ENV is not set; the Go test suite requires APP_ENV=development.")
		return 1
	default:
		fmt.Fprintf(os.Stderr, "testenv: APP_ENV=%q; the Go test suite can only run under APP_ENV=development, not in %q.\n", raw, raw)
		return 1
	}
}
