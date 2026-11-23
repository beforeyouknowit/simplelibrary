package services_test

import (
	"os"
	"testing"

	"simplelibrary/testenv"
)

// TestMain enforces the development-only test policy: the suite runs only
// when the ambient APP_ENV is development.
func TestMain(m *testing.M) {
	os.Exit(testenv.RequireDevelopment(m))
}
