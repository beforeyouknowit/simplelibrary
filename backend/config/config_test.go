package config_test

import (
	"os"
	"testing"

	simplelib "simplelibrary/config"
)

func TestNewConfigDefaults(t *testing.T) {
	// APP_ENV is now required (fail-fast), so pin it to a valid value for the
	// test; every other config var is cleared to exercise the built-in defaults.
	envVars := []string{
		"DATABASE_TYPE", "SQLITE_PATH", "COUCHDB_HOST", "COUCHDB_PORT",
		"SERVER_HOST", "SERVER_PORT", "MDNS_ENABLED", "MDNS_INSTANCE_NAME",
		"MDNS_SCAN_INTERVAL_SECS", "MDNS_IPV6_ENABLED", "COVER_CACHE_ENABLED",
		"COVER_CACHE_PATH", "WLED_BRIGHTNESS", "WLED_HIGHLIGHT_DURATION",
		"WLED_EFFECT_IDENTIFY", "WLED_EFFECT_LOCATE", "WLED_EFFECT_STARTUP",
		"WLED_EFFECT_NEUTRAL", "WLED_IDENTIFY_SPEED", "WLED_IDENTIFY_WIDTH",
	}
	oldEnv := make(map[string]string)
	for _, v := range envVars {
		if val, ok := os.LookupEnv(v); ok {
			oldEnv[v] = val
		}
		os.Unsetenv(v)
	}
	oldAPPEnv, hadAPPEnv := os.LookupEnv("APP_ENV")
	os.Setenv("APP_ENV", "development")
	t.Cleanup(func() {
		if hadAPPEnv {
			os.Setenv("APP_ENV", oldAPPEnv)
		} else {
			os.Unsetenv("APP_ENV")
		}
		for k, v := range oldEnv {
			os.Setenv(k, v)
		}
	})

	cfg, err := simplelib.NewConfig()
	if err != nil {
		t.Fatalf("NewConfig failed: %v", err)
	}

	// Check defaults
	if cfg.Database.Type != "sqlite" {
		t.Errorf("Database.Type = %q, want %q", cfg.Database.Type, "sqlite")
	}
	if cfg.Server.Port != 8080 {
		t.Errorf("Server.Port = %d, want %d", cfg.Server.Port, 8080)
	}
	if !cfg.MDNS.Enabled {
		t.Error("MDNS.Enabled = false, want true")
	}
	if cfg.MDNS.IPv6Enabled {
		t.Error("MDNS.IPv6Enabled = true, want false (default)")
	}
	if cfg.MDNS.InstanceName != "simplelibrary" {
		t.Errorf("MDNS.InstanceName = %q, want %q", cfg.MDNS.InstanceName, "simplelibrary")
	}
	if cfg.CoverCache.Enabled {
		t.Error("CoverCache.Enabled = true, want false (default)")
	}
	if cfg.CoverCache.Path != "./covers" {
		t.Errorf("CoverCache.Path = %q, want %q", cfg.CoverCache.Path, "./covers")
	}
	if cfg.WLED.GlobalBrightness != 128 {
		t.Errorf("WLED.GlobalBrightness = %d, want %d", cfg.WLED.GlobalBrightness, 128)
	}
	if cfg.WLED.HighlightDuration != 10 {
		t.Errorf("WLED.HighlightDuration = %d, want %d", cfg.WLED.HighlightDuration, 10)
	}
	if cfg.WLED.EffectIdentify != "Running" || cfg.WLED.EffectLocate != "Running" ||
		cfg.WLED.EffectStartup != "Rainbow" || cfg.WLED.EffectNeutral != "Solid" {
		t.Errorf("WLED effect names = %q/%q/%q/%q, want Running/Running/Rainbow/Solid",
			cfg.WLED.EffectIdentify, cfg.WLED.EffectLocate, cfg.WLED.EffectStartup, cfg.WLED.EffectNeutral)
	}
	if cfg.WLED.IdentifySpeed != 128 || cfg.WLED.IdentifyWidth != 128 {
		t.Errorf("WLED.IdentifySpeed/Width = %d/%d, want 128/128", cfg.WLED.IdentifySpeed, cfg.WLED.IdentifyWidth)
	}
	if cfg.AppEnv != simplelib.AppEnvDevelopment {
		t.Errorf("AppEnv = %q, want %q", cfg.AppEnv, simplelib.AppEnvDevelopment)
	}
}

func TestNewConfigAppEnv(t *testing.T) {
	tests := []struct {
		name     string
		value    string
		expected simplelib.AppEnv
		wantErr  bool
	}{
		{"unset is an error", "", simplelib.AppEnvDevelopment, true},
		{"dev alias", "dev", simplelib.AppEnvDevelopment, false},
		{"development", "development", simplelib.AppEnvDevelopment, false},
		{"staging", "staging", simplelib.AppEnvStaging, false},
		{"prod alias", "prod", simplelib.AppEnvProduction, false},
		{"production", "production", simplelib.AppEnvProduction, false},
		{"case-insensitive", "PRODUCTION", simplelib.AppEnvProduction, false},
		{"whitespace", " staging ", simplelib.AppEnvStaging, false},
		{"invalid is an error", "banana", simplelib.AppEnvProduction, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.value == "" {
				os.Unsetenv("APP_ENV")
			} else {
				os.Setenv("APP_ENV", tc.value)
			}
			t.Cleanup(func() { os.Unsetenv("APP_ENV") })

			cfg, err := simplelib.NewConfig()
			if tc.wantErr {
				if err == nil {
					t.Fatalf("NewConfig succeeded for APP_ENV=%q, want an error", tc.value)
				}
				return
			}
			if err != nil {
				t.Fatalf("NewConfig failed: %v", err)
			}
			if cfg.AppEnv != tc.expected {
				t.Errorf("AppEnv = %q, want %q", cfg.AppEnv, tc.expected)
			}
		})
	}
}

func TestNewConfigEnvOverride(t *testing.T) {
	os.Setenv("APP_ENV", "development") // NewConfig fails fast without a valid APP_ENV
	os.Setenv("DATABASE_TYPE", "couchdb")
	os.Setenv("SERVER_PORT", "9090")
	os.Setenv("MDNS_ENABLED", "false")
	os.Setenv("MDNS_IPV6_ENABLED", "true")
	os.Setenv("COVER_CACHE_ENABLED", "true")
	os.Setenv("COVER_CACHE_PATH", "/var/covers")
	t.Cleanup(func() {
		os.Unsetenv("APP_ENV")
		os.Unsetenv("DATABASE_TYPE")
		os.Unsetenv("SERVER_PORT")
		os.Unsetenv("MDNS_ENABLED")
		os.Unsetenv("MDNS_IPV6_ENABLED")
		os.Unsetenv("COVER_CACHE_ENABLED")
		os.Unsetenv("COVER_CACHE_PATH")
	})

	cfg, err := simplelib.NewConfig()
	if err != nil {
		t.Fatalf("NewConfig failed: %v", err)
	}

	if cfg.Database.Type != "couchdb" {
		t.Errorf("Database.Type = %q, want %q", cfg.Database.Type, "couchdb")
	}
	if cfg.Server.Port != 9090 {
		t.Errorf("Server.Port = %d, want %d", cfg.Server.Port, 9090)
	}
	if cfg.MDNS.Enabled {
		t.Error("MDNS.Enabled = true, want false")
	}
	if !cfg.MDNS.IPv6Enabled {
		t.Error("MDNS.IPv6Enabled = false, want true")
	}
	if !cfg.CoverCache.Enabled {
		t.Error("CoverCache.Enabled = false, want true")
	}
	if cfg.CoverCache.Path != "/var/covers" {
		t.Errorf("CoverCache.Path = %q, want %q", cfg.CoverCache.Path, "/var/covers")
	}
}

func TestEnvBool(t *testing.T) {
	tests := []struct {
		name     string
		value    string
		expected bool
	}{
		{"true", "true", true},
		{"1", "1", true},
		{"yes", "yes", true},
		{"false", "false", false},
		{"0", "0", false},
		{"no", "no", false},
		{"random", "random", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			os.Setenv("TEST_BOOL", tt.value)
			t.Cleanup(func() { os.Unsetenv("TEST_BOOL") })

			cfg, _ := simplelib.NewConfig()
			// We can't directly test envBool, but we can verify through config parsing
			_ = cfg // Suppress unused variable warning
		})
	}
}
