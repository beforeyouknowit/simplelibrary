// Package config handles application configuration from environment variables and .env files.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"

	"simplelibrary/models"
)

// AppEnv identifies the runtime environment the application was started in.
type AppEnv string

// App environment values.
const (
	AppEnvDevelopment AppEnv = "development"
	AppEnvStaging     AppEnv = "staging"
	AppEnvProduction  AppEnv = "production"
)

// IsDevelopment reports whether the app is running in development mode.
func (e AppEnv) IsDevelopment() bool { return e == AppEnvDevelopment }

// IsStaging reports whether the app is running in staging mode.
func (e AppEnv) IsStaging() bool { return e == AppEnvStaging }

// IsProduction reports whether the app is running in production mode.
func (e AppEnv) IsProduction() bool { return e == AppEnvProduction }

// Config holds the full application configuration.
type Config struct {
	AppEnv        AppEnv
	Server        ServerConfig
	Database      DatabaseConfig
	WLED          WLEDConfig
	MDNS          mDNSConfig
	HomeAssistant HomeAssistantConfig
	LetsEncrypt   LetsEncryptConfig
	CoverCache    CoverCacheConfig
}

// ServerConfig holds HTTP/WebSocket server settings.
type ServerConfig struct {
	Host string
	Port int
}

// DatabaseConfig holds database backend selection and connection details.
type DatabaseConfig struct {
	Type    string // "sqlite" or "couchdb"
	SQLite  SQLiteConfig
	CouchDB CouchDBConfig
	Charset string // Character set for host/user names, surfaced to the setup wizard (env DB_CHARSET)
}

// SQLiteConfig holds SQLite-specific settings.
type SQLiteConfig struct {
	Path string // Path to the SQLite database file
}

// CouchDBConfig holds CouchDB connection settings.
type CouchDBConfig struct {
	Host     string
	Port     int
	User     string
	Password string
	NodeName string // Optional, for clustered deployments
}

// WLEDConfig holds WLED integration settings.
// These values are seeded from environment variables, but the database
// (wled_settings) is the source of truth once configured from the Settings
// page — the server merges persisted values over these defaults at startup.
type WLEDConfig struct {
	HighlightColorLocate           string // Hex color for locate animation (also drives canvas highlights + locating status rect)
	HighlightColorReturn           string // Hex color for return animation
	HighlightColourSuggestedReturn string // Hex color for the fit-suggestion held light
	HighlightDuration              int    // Duration in seconds before auto-off
	GlobalBrightness               int    // 0-255 brightness value
	StatusColorMissing             string // Hex for the spine status indicator: missing book
	StatusColorOverride            string // Hex for the spine status indicator: size fit override

	// Effect names, resolved per build against the controller's own effect
	// table (vendor builds reorder/rename the list, so the fx number is never
	// baked in).
	EffectIdentify string
	EffectLocate   string
	EffectStartup  string
	EffectNeutral  string
	IdentifySpeed  int // sx parameter for the identify effect
	IdentifyWidth  int // ix parameter for the identify effect
}

// mDNSConfig holds mDNS discovery settings.
type mDNSConfig struct {
	Enabled          bool
	InstanceName     string // Name published for peer discovery
	ScanIntervalSecs int
	IPv6Enabled      bool // Experimental: enable IPv6 multicast (off by default)
}

// HomeAssistantConfig holds HA integration settings.
type HomeAssistantConfig struct {
	Host  string
	Token string
}

// LetsEncryptConfig holds Let's Encrypt / certbot settings.
type LetsEncryptConfig struct {
	Email  string
	Domain string
}

// CoverCacheConfig holds cover image caching settings.
type CoverCacheConfig struct {
	Enabled bool
	Path    string // Local directory for cached cover images
}

// LoadEnv loads the .env file from the parent directory (for when running from backend/).
func LoadEnv() error {
	// Try .env in parent directory first (common when running from backend/)
	err := godotenv.Load("../.env")
	if err != nil {
		// Fall back to .env in current directory (Docker/container context)
		err = godotenv.Load(".env")
		if err != nil {
			// .env is optional in production if env vars are set externally
			return nil
		}
	}
	return nil
}

// parseAppEnv interprets the APP_ENV variable and returns an error unless it
// is explicitly set to a recognised mode. Unlike the previous behaviour
// (unset → development, invalid → production) this fails fast: a deploy that
// omits or misspells APP_ENV refuses to start rather than silently running in
// the wrong mode. Accepted values are case-insensitive: development (or dev),
// staging, and production (or prod).
func parseAppEnv() (AppEnv, error) {
	valid := `"development" (or "dev"), "staging", or "production" (or "prod")`
	switch v := strings.ToLower(strings.TrimSpace(os.Getenv("APP_ENV"))); v {
	case "development", "dev":
		return AppEnvDevelopment, nil
	case "staging":
		return AppEnvStaging, nil
	case "production", "prod":
		return AppEnvProduction, nil
	case "":
		return "", fmt.Errorf(`APP_ENV is not set; it must be explicitly one of ` + valid)
	default:
		return "", fmt.Errorf(`APP_ENV %q is not recognised; it must be one of `+valid, os.Getenv("APP_ENV"))
	}
}

// NewConfig parses environment variables into a Config struct with sensible defaults.
func NewConfig() (*Config, error) {
	appEnv, err := parseAppEnv()
	if err != nil {
		return nil, err
	}

	port := envInt("SERVER_PORT", 8080)

	couchDBPort := envInt("COUCHDB_PORT", 5984)
	wledBrightness := envInt("WLED_BRIGHTNESS", models.DefaultWLEDBrightness)
	highlightDuration := envInt("WLED_HIGHLIGHT_DURATION", models.DefaultWLEDHighlightDuration)
	mdnsScanInterval := envInt("MDNS_SCAN_INTERVAL_SECS", 30)

	return &Config{
		AppEnv: appEnv,
		Server: ServerConfig{
			Host: envOr("SERVER_HOST", "0.0.0.0"),
			Port: port,
		},
		Database: DatabaseConfig{
			Type: envOr("DATABASE_TYPE", "sqlite"),
			SQLite: SQLiteConfig{
				Path: envOr("SQLITE_PATH", "./simplelibrary.db"),
			},
			CouchDB: CouchDBConfig{
				Host:     envOr("COUCHDB_HOST", "localhost"),
				Port:     couchDBPort,
				User:     envOr("COUCHDB_USER", ""),
				Password: envOr("COUCHDB_PASS", ""),
				NodeName: envOr("COUCHDB_NODENAME", ""),
			},
			Charset: envOr("DB_CHARSET", "utf-8"),
		},
		WLED: WLEDConfig{
			HighlightColorLocate:           envOr("WLED_HIGHLIGHT_COLOR_LOCATE", models.DefaultWLEDColorLocate),
			HighlightColorReturn:           envOr("WLED_HIGHLIGHT_COLOR_RETURN", models.DefaultWLEDColorReturn),
			HighlightColourSuggestedReturn: envOr("WLED_HIGHLIGHT_COLOUR_SUGGESTED_RETURN", models.DefaultWLEDColourSuggestedReturn),
			HighlightDuration:              highlightDuration,
			GlobalBrightness:               wledBrightness,
			StatusColorMissing:             envOr("WLED_STATUS_COLOR_MISSING", models.DefaultWLEDStatusMissing),
			StatusColorOverride:            envOr("WLED_STATUS_COLOR_OVERRIDE", models.DefaultWLEDStatusOverride),
			EffectIdentify:                 envOr("WLED_EFFECT_IDENTIFY", models.DefaultWLEDEffectIdentify),
			EffectLocate:                   envOr("WLED_EFFECT_LOCATE", models.DefaultWLEDEffectLocate),
			EffectStartup:                  envOr("WLED_EFFECT_STARTUP", models.DefaultWLEDEffectStartup),
			EffectNeutral:                  envOr("WLED_EFFECT_NEUTRAL", models.DefaultWLEDEffectNeutral),
			IdentifySpeed:                  envInt("WLED_IDENTIFY_SPEED", models.DefaultWLEDIdentifySpeed),
			IdentifyWidth:                  envInt("WLED_IDENTIFY_WIDTH", models.DefaultWLEDIdentifyWidth),
		},
		MDNS: mDNSConfig{
			Enabled:          envBool("MDNS_ENABLED", true),
			InstanceName:     envOr("MDNS_INSTANCE_NAME", "simplelibrary"),
			ScanIntervalSecs: mdnsScanInterval,
			IPv6Enabled:      envBool("MDNS_IPV6_ENABLED", false),
		},
		HomeAssistant: HomeAssistantConfig{
			Host:  envOr("HOMEASSISTANT_HOST", ""),
			Token: envOr("HOMEASSISTANT_TOKEN", ""),
		},
		LetsEncrypt: LetsEncryptConfig{
			Email:  envOr("LETSENCRYPT_EMAIL", ""),
			Domain: envOr("LETSENCRYPT_DOMAIN", ""),
		},
		CoverCache: CoverCacheConfig{
			Enabled: envBool("COVER_CACHE_ENABLED", false),
			Path:    envOr("COVER_CACHE_PATH", "./covers"),
		},
	}, nil
}

// envOr returns the environment variable value or a default if unset/empty.
func envOr(key, defaultValue string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return defaultValue
}

// envInt returns the environment variable as an integer, or a default if unset/invalid.
func envInt(key string, defaultValue int) int {
	if val := os.Getenv(key); val != "" {
		if parsed, err := strconv.Atoi(val); err == nil {
			return parsed
		}
	}
	return defaultValue
}

// envBool returns the environment variable as a boolean, or a default if unset/invalid.
func envBool(key string, defaultValue bool) bool {
	if val := os.Getenv(key); val != "" {
		return val == "true" || val == "1" || val == "yes"
	}
	return defaultValue
}
