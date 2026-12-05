// Package devctl resolves the development bench WLED controller's address
// for the test suites.
//
// The bench controller's IP lives in the project .env file
// (DEV_WLED_CONTROLLER_IP — gitignored, templatized in .env.example) or the
// environment. When unset, the helpers fall back to a documentation-range
// address (RFC 5737) that never resolves to a real machine, so the suites
// run on machines without a bench controller.
package devctl

import (
	"os"
	"strings"

	"github.com/joho/godotenv"
)

// fallbackHost is in the 192.0.2.0/24 documentation range (RFC 5737,
// TEST-NET-1) — reserved for documentation and never routed, so it cannot
// collide with a real device on any home network.
const fallbackHost = "192.0.2.50"

// WLEDControllerHost returns the bench controller's host: from the
// environment, else from a project .env file, else the fallback.
func WLEDControllerHost() string {
	if host := normalise(os.Getenv("DEV_WLED_CONTROLLER_IP")); host != "" {
		return host
	}
	// The paths cover running from backend/ (../.env) and from the repo
	// root (.env).
	for _, path := range []string{"../.env", ".env"} {
		if host := hostFromEnvFile(path); host != "" {
			return host
		}
	}
	return fallbackHost
}

// WLEDControllerURL is the bench controller's base URL (http scheme, no
// port — WLED's default 80).
func WLEDControllerURL() string {
	return "http://" + WLEDControllerHost()
}

// hostFromEnvFile reads one variable from a .env-format file without
// publishing the file's other values into the test process (godotenv.Read
// returns a map; Load would mutate the environment and could perturb
// unrelated tests). A missing file yields "".
func hostFromEnvFile(path string) string {
	vars, err := godotenv.Read(path)
	if err != nil {
		return ""
	}
	return normalise(vars["DEV_WLED_CONTROLLER_IP"])
}

// normalise tolerates a scheme prefix and trailing slashes in the value.
func normalise(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "http://")
	v = strings.TrimPrefix(v, "https://")
	return strings.TrimSuffix(v, "/")
}
