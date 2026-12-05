package devctl

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWLEDControllerHost(t *testing.T) {
	// The environment wins, and a full-URL spelling is stripped to the host.
	t.Setenv("DEV_WLED_CONTROLLER_IP", "http://192.0.2.20")
	if got := WLEDControllerHost(); got != "192.0.2.20" {
		t.Errorf("WLEDControllerHost() = %q, want %q (env wins, scheme stripped)", got, "192.0.2.20")
	}

	// .env file fallback: a temporary file in the documented KEY=VALUE form.
	prev, hadPrev := os.LookupEnv("DEV_WLED_CONTROLLER_IP")
	os.Unsetenv("DEV_WLED_CONTROLLER_IP")
	defer func() {
		if hadPrev {
			os.Setenv("DEV_WLED_CONTROLLER_IP", prev)
		}
	}()

	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte("DEV_WLED_CONTROLLER_IP=192.0.2.30\n"), 0o600); err != nil {
		t.Fatalf("write temp .env: %v", err)
	}
	if got := hostFromEnvFile(path); got != "192.0.2.30" {
		t.Errorf("hostFromEnvFile() = %q, want %q", got, "192.0.2.30")
	}
	if got := hostFromEnvFile(filepath.Join(t.TempDir(), "missing.env")); got != "" {
		t.Errorf("hostFromEnvFile(missing) = %q, want empty", got)
	}

	// Neither set: the documentation-range fallback (never a real machine).
	if got := WLEDControllerHost(); got != fallbackHost {
		t.Errorf("WLEDControllerHost() = %q, want fallback %q", got, fallbackHost)
	}
	if got := WLEDControllerURL(); got != "http://"+fallbackHost {
		t.Errorf("WLEDControllerURL() = %q, want %q", got, "http://"+fallbackHost)
	}
}
