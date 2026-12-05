// Package database provides the SQLite implementation of the database Store.
package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	_ "modernc.org/sqlite"

	simplelib "simplelibrary/config"
	"simplelibrary/models"
)

// SQLiteStore implements database.Store using a local SQLite file.
type SQLiteStore struct {
	db     *sql.DB
	path   string
	appEnv simplelib.AppEnv
}

// NewSQLiteStore creates a new SQLite-backed store.
func NewSQLiteStore(cfg *simplelib.Config) (*SQLiteStore, error) {
	path := cfg.Database.SQLite.Path
	if path == "" {
		path = "./simplelibrary.db"
	}

	db, err := sql.Open("sqlite", path+"?_journal_mode=WAL&_foreign_keys=on&_busy_timeout=5000")
	if err != nil {
		return nil, fmt.Errorf("sqlite open: %w", err)
	}

	return &SQLiteStore{
		db:     db,
		path:   path,
		appEnv: cfg.AppEnv,
	}, nil
}

// BackendType returns "sqlite".
func (s *SQLiteStore) BackendType() string {
	return "sqlite"
}

// Initialize creates all required tables if they don't exist.
//
// Environment-aware: development runs the full bootstrap
// (schema + seeds + auto-migration). Staging/production NEVER auto-migrate an
// existing database — schema upgrades there are a deliberate, supervised step
// — but a brand-new file is still bootstrapped so a fresh first-run install
// works in any environment.
func (s *SQLiteStore) Initialize(ctx context.Context) error {
	fresh, err := s.hasNoUserTables(ctx)
	if err != nil {
		return fmt.Errorf("sqlite schema check: %w", err)
	}

	if s.appEnv.IsDevelopment() {
		return s.createSchema(ctx, false)
	}
	if !fresh {
		log.Printf("SQLite: %s mode — existing schema present, skipping auto-migration (development-only)", s.appEnv)
		return nil
	}
	log.Printf("SQLite: %s mode — bootstrapping a fresh database (auto-migration is development-only)", s.appEnv)
	return s.createSchema(ctx, true)
}

// createSchema creates all required tables (IF NOT EXISTS) and seeds the
// singleton rows. When skipMigrations is set the column-upgrade path is not
// run — a freshly created database already carries the current schema.
func (s *SQLiteStore) createSchema(ctx context.Context, skipMigrations bool) error {
	schema := `
	CREATE TABLE IF NOT EXISTS library_config (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		library_name TEXT NOT NULL DEFAULT '',
		timezone TEXT NOT NULL DEFAULT 'UTC',
		setup_complete INTEGER NOT NULL DEFAULT 0,
		sort_by TEXT NOT NULL DEFAULT 'none',
		database_type TEXT NOT NULL DEFAULT 'sqlite',
		fit_clearance_threshold_pct INTEGER DEFAULT 10,
		overflow_removal_mode TEXT NOT NULL DEFAULT 'positional',
		checkin_auto_navigate INTEGER NOT NULL DEFAULT 0,
		spine_display TEXT NOT NULL DEFAULT 'selected',
		updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS books (
		book_uuid TEXT PRIMARY KEY,
		isbn13 TEXT NOT NULL,
		asin TEXT DEFAULT '',
		asin_store TEXT DEFAULT '',
		title TEXT NOT NULL DEFAULT '',
		authors TEXT NOT NULL DEFAULT '',
		edition TEXT DEFAULT '',
		publisher TEXT DEFAULT '',
		publisher_country TEXT DEFAULT '',
		language TEXT DEFAULT '',
		pages INTEGER DEFAULT 0,
		release_year INTEGER DEFAULT 0,
		spine_depth REAL NOT NULL DEFAULT 0.0,
		spine_length REAL NOT NULL DEFAULT 0.0,
		spine_width REAL NOT NULL DEFAULT 0.0,
		is_checked_in INTEGER NOT NULL DEFAULT 1,
		is_missing INTEGER NOT NULL DEFAULT 0,
		fit_override INTEGER NOT NULL DEFAULT 0,
		needs_placement INTEGER NOT NULL DEFAULT 0,
		last_location TEXT DEFAULT '',
		cover_url TEXT DEFAULT '',
		spine_colour TEXT DEFAULT '',
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	);
	CREATE INDEX IF NOT EXISTS idx_books_isbn13 ON books(isbn13);

	-- The book_inbox staging table was RETIRED: no code reads or
	-- writes it. Older database files may still contain an orphaned table with
	-- stale rows — do NOT resurrect it (the Inbox page lists books-table rows
	-- via the awaiting semantics instead).

	CREATE TABLE IF NOT EXISTS shelves (
		shelf_uuid TEXT PRIMARY KEY,
		letter TEXT NOT NULL DEFAULT 'A',
		description TEXT DEFAULT '',
		width REAL DEFAULT 0.0,
		height REAL DEFAULT 0.0,
		depth REAL DEFAULT 0.0,
		ignored INTEGER NOT NULL DEFAULT 0,
		image_url TEXT DEFAULT '',
		photo_x REAL DEFAULT 0.0,
		photo_y REAL DEFAULT 0.0,
		photo_w REAL DEFAULT 0.0,
		photo_h REAL DEFAULT 0.0,
		fill_colour TEXT NOT NULL DEFAULT '#F5F5F5',
		canvas_x REAL DEFAULT 0.0,
		canvas_y REAL DEFAULT 0.0,
		grid_rows INTEGER DEFAULT 0,
		grid_columns INTEGER DEFAULT 0,
		fill_order TEXT DEFAULT 'reading',
		container_width REAL DEFAULT 0.0,
		container_height REAL DEFAULT 0.0,
		container_depth REAL DEFAULT 0.0,
		tab_order INTEGER NOT NULL DEFAULT 0,
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS containers (
		container_uuid TEXT PRIMARY KEY,
		belongs_to_shelf TEXT NOT NULL DEFAULT '',
		grid_row INTEGER NOT NULL DEFAULT 0,
		grid_column INTEGER NOT NULL DEFAULT 0,
		display_label TEXT NOT NULL DEFAULT '',
		description TEXT DEFAULT '',
		width REAL DEFAULT 0.0,
		height REAL DEFAULT 0.0,
		depth REAL DEFAULT 0.0,
		diagonal_edge TEXT DEFAULT '',
		canvas_x REAL DEFAULT 0.0,
		canvas_y REAL DEFAULT 0.0,
		canvas_w REAL DEFAULT 0.0,
		canvas_h REAL DEFAULT 0.0,
		adjusted_width_mm REAL,
		adjusted_height_mm REAL,
		adjusted_x_mm REAL,
		adjusted_y_mm REAL,
		span_rows INTEGER DEFAULT 1,
		span_cols INTEGER DEFAULT 1,
		spanned_by TEXT DEFAULT '',
		ignored INTEGER NOT NULL DEFAULT 0,
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	);
	CREATE INDEX IF NOT EXISTS idx_containers_shelf ON containers(belongs_to_shelf);

	CREATE TABLE IF NOT EXISTS led_mappings (
		mapping_uuid TEXT PRIMARY KEY,
		belongs_to_container TEXT NOT NULL DEFAULT '',
		controller_uuid TEXT NOT NULL DEFAULT '',
		pixel_start INTEGER NOT NULL DEFAULT 0,
		pixel_end INTEGER NOT NULL DEFAULT 0,
		output INTEGER NOT NULL DEFAULT 0,
		wled_segment INTEGER NOT NULL DEFAULT -1,
		position TEXT NOT NULL DEFAULT '',
		layout TEXT NOT NULL DEFAULT 'horizontal-lefttoright',
		order_index INTEGER NOT NULL DEFAULT 0,
		pixel_pitch_mm REAL DEFAULT 0.0,
		strip_width_mm REAL DEFAULT 0.0,
		strip_height_mm REAL DEFAULT 0.0,
		strip_length_mm REAL DEFAULT 0.0,
		mount_offset_x REAL DEFAULT 0.0,
		mount_offset_y REAL DEFAULT 0.0,
		leds_per_m REAL DEFAULT 0.0,
		px_per_m REAL DEFAULT 0.0,
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	);
	CREATE INDEX IF NOT EXISTS idx_led_mappings_container ON led_mappings(belongs_to_container);
	CREATE INDEX IF NOT EXISTS idx_led_mappings_controller ON led_mappings(controller_uuid);

	CREATE TABLE IF NOT EXISTS led_controllers (
		controller_uuid TEXT PRIMARY KEY,
		name TEXT DEFAULT '',
		avahi_name TEXT DEFAULT '',
		lan_url TEXT DEFAULT '',
		controller_type TEXT NOT NULL DEFAULT 'wled',
		connection_type TEXT NOT NULL DEFAULT 'websocket',
		connected INTEGER NOT NULL DEFAULT 0,
		pixel_count INTEGER DEFAULT 0,
		configured INTEGER NOT NULL DEFAULT 0,
		confirmed_outputs TEXT DEFAULT '[]',
		effect_table TEXT DEFAULT '[]',
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS transactions (
		transaction_uuid TEXT PRIMARY KEY,
		book_uuid TEXT NOT NULL,
		type TEXT NOT NULL,
		description TEXT DEFAULT '',
		user TEXT DEFAULT '',
		timezone TEXT DEFAULT '',
		timestamp DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	);
	CREATE INDEX IF NOT EXISTS idx_transactions_book ON transactions(book_uuid);

	CREATE TABLE IF NOT EXISTS system_logs (
		log_uuid TEXT PRIMARY KEY,
		type TEXT NOT NULL,
		notes TEXT DEFAULT '',
		timestamp DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS users (
		user_uuid TEXT PRIMARY KEY,
		username TEXT NOT NULL UNIQUE,
		email_address TEXT NOT NULL DEFAULT '',
		first_name TEXT DEFAULT '',
		last_name TEXT DEFAULT '',
		password_hash TEXT NOT NULL DEFAULT '',
		permission_level TEXT NOT NULL DEFAULT 'member',
		timezone TEXT DEFAULT '',
		moodlight_hex TEXT DEFAULT '',
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		last_seen DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS wled_settings (
		id INTEGER PRIMARY KEY,
		global_brightness INTEGER NOT NULL DEFAULT 128,
		highlight_color_locate TEXT NOT NULL DEFAULT '#FFD500',
		highlight_color_return TEXT NOT NULL DEFAULT '#00FF66',
		highlight_colour_suggested_return TEXT NOT NULL DEFAULT '#00FF66',
		highlight_duration INTEGER NOT NULL DEFAULT 10,
		status_color_missing TEXT NOT NULL DEFAULT '#BF0000',
		status_color_override TEXT NOT NULL DEFAULT '#BF5000',
		mdns_enabled INTEGER,
		updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS couchdb_config (
		id INTEGER PRIMARY KEY,
		type TEXT NOT NULL DEFAULT 'sqlite',
		host TEXT NOT NULL DEFAULT '',
		port INTEGER NOT NULL DEFAULT 0,
		user TEXT NOT NULL DEFAULT '',
		password TEXT NOT NULL DEFAULT '',
		updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	);

	-- Ensure at least one library_config row exists
	INSERT OR IGNORE INTO library_config (id) VALUES (1);

	-- Seed the wled_settings singleton with schema defaults
	INSERT OR IGNORE INTO wled_settings (id) VALUES (1);
	-- NOTE: couchdb_config is deliberately NOT seeded — an absent row means
	-- "the wizard never chose" and the environment governs.
	`

	_, err := s.db.ExecContext(ctx, schema)
	if err != nil {
		return fmt.Errorf("sqlite schema initialization: %w", err)
	}

	if !skipMigrations {
		if err := s.applyMigrations(ctx); err != nil {
			return fmt.Errorf("sqlite migrations: %w", err)
		}
	}

	log.Println("SQLite database schema initialized successfully.")
	return nil
}

// hasNoUserTables reports whether the database contains no user tables (a
// brand-new file) — the one case in which a non-development startup may
// write the schema (a first-run bootstrap). SQLite's internal tables
// (sqlite_*) are excluded.
func (s *SQLiteStore) hasNoUserTables(ctx context.Context) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`).Scan(&n)
	if err != nil {
		return false, err
	}
	return n == 0, nil
}

// schemaMigration is a single column addition that upgrades databases created
// before part of the current schema.
type schemaMigration struct {
	table  string
	column string
	ddl    string
}

// schemaMigrations is the ordered upgrade path from earlier v1 schemas to the
// current one. Entries are append-only: never remove or rewrite an entry, as
// older user databases rely on them to gain the column exactly once.
var schemaMigrations = []schemaMigration{
	{"books", "release_year", "ALTER TABLE books ADD COLUMN release_year INTEGER DEFAULT 0"},
	{"led_mappings", "pixel_pitch_mm", "ALTER TABLE led_mappings ADD COLUMN pixel_pitch_mm REAL DEFAULT 0.0"},
	{"led_mappings", "strip_width_mm", "ALTER TABLE led_mappings ADD COLUMN strip_width_mm REAL DEFAULT 0.0"},
	{"led_mappings", "strip_height_mm", "ALTER TABLE led_mappings ADD COLUMN strip_height_mm REAL DEFAULT 0.0"},
	{"led_mappings", "mount_offset_x", "ALTER TABLE led_mappings ADD COLUMN mount_offset_x REAL DEFAULT 0.0"},
	{"led_mappings", "mount_offset_y", "ALTER TABLE led_mappings ADD COLUMN mount_offset_y REAL DEFAULT 0.0"},
	{"led_mappings", "position", "ALTER TABLE led_mappings ADD COLUMN position TEXT DEFAULT ''"},
	{"shelves", "image_url", "ALTER TABLE shelves ADD COLUMN image_url TEXT DEFAULT ''"},
	{"shelves", "grid_rows", "ALTER TABLE shelves ADD COLUMN grid_rows INTEGER DEFAULT 0"},
	{"shelves", "grid_columns", "ALTER TABLE shelves ADD COLUMN grid_columns INTEGER DEFAULT 0"},
	{"shelves", "fill_order", "ALTER TABLE shelves ADD COLUMN fill_order TEXT DEFAULT 'reading'"},
	{"shelves", "container_width", "ALTER TABLE shelves ADD COLUMN container_width REAL DEFAULT 0.0"},
	{"shelves", "container_height", "ALTER TABLE shelves ADD COLUMN container_height REAL DEFAULT 0.0"},
	{"shelves", "container_depth", "ALTER TABLE shelves ADD COLUMN container_depth REAL DEFAULT 0.0"},
	{"containers", "canvas_x", "ALTER TABLE containers ADD COLUMN canvas_x REAL DEFAULT 0.0"},
	{"containers", "canvas_y", "ALTER TABLE containers ADD COLUMN canvas_y REAL DEFAULT 0.0"},
	{"containers", "canvas_w", "ALTER TABLE containers ADD COLUMN canvas_w REAL DEFAULT 0.0"},
	{"containers", "canvas_h", "ALTER TABLE containers ADD COLUMN canvas_h REAL DEFAULT 0.0"},
	{"led_controllers", "controller_type", "ALTER TABLE led_controllers ADD COLUMN controller_type TEXT NOT NULL DEFAULT 'wled'"},
	{"books", "spine_colour", "ALTER TABLE books ADD COLUMN spine_colour TEXT DEFAULT ''"},
	{"books", "fit_override", "ALTER TABLE books ADD COLUMN fit_override INTEGER NOT NULL DEFAULT 0"},
	{"books", "needs_placement", "ALTER TABLE books ADD COLUMN needs_placement INTEGER NOT NULL DEFAULT 0"},
	{"containers", "adjusted_width_mm", "ALTER TABLE containers ADD COLUMN adjusted_width_mm REAL"},
	{"containers", "adjusted_height_mm", "ALTER TABLE containers ADD COLUMN adjusted_height_mm REAL"},
	{"containers", "adjusted_x_mm", "ALTER TABLE containers ADD COLUMN adjusted_x_mm REAL"},
	{"containers", "adjusted_y_mm", "ALTER TABLE containers ADD COLUMN adjusted_y_mm REAL"},
	{"library_config", "fit_clearance_threshold_pct", "ALTER TABLE library_config ADD COLUMN fit_clearance_threshold_pct INTEGER DEFAULT 10"},
	{"library_config", "overflow_removal_mode", "ALTER TABLE library_config ADD COLUMN overflow_removal_mode TEXT DEFAULT 'positional'"},
	{"library_config", "checkin_auto_navigate", "ALTER TABLE library_config ADD COLUMN checkin_auto_navigate INTEGER NOT NULL DEFAULT 0"},
	{"shelves", "fill_colour", "ALTER TABLE shelves ADD COLUMN fill_colour TEXT NOT NULL DEFAULT '" + models.DefaultShelfFillColour + "'"},
	{"shelves", "photo_x", "ALTER TABLE shelves ADD COLUMN photo_x REAL DEFAULT 0.0"},
	{"shelves", "photo_y", "ALTER TABLE shelves ADD COLUMN photo_y REAL DEFAULT 0.0"},
	{"shelves", "photo_w", "ALTER TABLE shelves ADD COLUMN photo_w REAL DEFAULT 0.0"},
	{"shelves", "photo_h", "ALTER TABLE shelves ADD COLUMN photo_h REAL DEFAULT 0.0"},
	{"shelves", "canvas_x", "ALTER TABLE shelves ADD COLUMN canvas_x REAL DEFAULT 0.0"},
	{"shelves", "canvas_y", "ALTER TABLE shelves ADD COLUMN canvas_y REAL DEFAULT 0.0"},
	{"library_config", "spine_display", "ALTER TABLE library_config ADD COLUMN spine_display TEXT NOT NULL DEFAULT 'selected'"},
	{"containers", "span_rows", "ALTER TABLE containers ADD COLUMN span_rows INTEGER DEFAULT 1"},
	{"containers", "span_cols", "ALTER TABLE containers ADD COLUMN span_cols INTEGER DEFAULT 1"},
	{"containers", "spanned_by", "ALTER TABLE containers ADD COLUMN spanned_by TEXT DEFAULT ''"},
	{"shelves", "tab_order", "ALTER TABLE shelves ADD COLUMN tab_order INTEGER NOT NULL DEFAULT 0"},
	{"led_mappings", "output", "ALTER TABLE led_mappings ADD COLUMN output INTEGER NOT NULL DEFAULT 0"},
	{"led_controllers", "configured", "ALTER TABLE led_controllers ADD COLUMN configured INTEGER NOT NULL DEFAULT 0"},
	{"led_controllers", "confirmed_outputs", "ALTER TABLE led_controllers ADD COLUMN confirmed_outputs TEXT DEFAULT '[]'"},
	{"led_controllers", "effect_table", "ALTER TABLE led_controllers ADD COLUMN effect_table TEXT DEFAULT '[]'"},
	{"led_mappings", "strip_length_mm", "ALTER TABLE led_mappings ADD COLUMN strip_length_mm REAL DEFAULT 0.0"},
	{"led_mappings", "leds_per_m", "ALTER TABLE led_mappings ADD COLUMN leds_per_m REAL DEFAULT 0.0"},
	{"led_mappings", "px_per_m", "ALTER TABLE led_mappings ADD COLUMN px_per_m REAL DEFAULT 0.0"},
	{"led_mappings", "wled_segment", "ALTER TABLE led_mappings ADD COLUMN wled_segment INTEGER NOT NULL DEFAULT -1"},
	{"wled_settings", "highlight_colour_suggested_return", "ALTER TABLE wled_settings ADD COLUMN highlight_colour_suggested_return TEXT DEFAULT '#00FF66'"},
	// Nullable by design: no DEFAULT, so pre-existing rows stay NULL (= unset;
	// the MDNS_ENABLED env var governs) rather than inheriting a guess.
	{"wled_settings", "mdns_enabled", "ALTER TABLE wled_settings ADD COLUMN mdns_enabled"},
}

// Close releases the database handle (checkpointing the WAL on close).
func (s *SQLiteStore) Close(ctx context.Context) error {
	return s.db.Close()
}

// columnExists reports whether the named column is present on the table.
// Table names are internal constants, so interpolation is safe.
func (s *SQLiteStore) columnExists(ctx context.Context, table, column string) (bool, error) {
	rows, err := s.db.QueryContext(ctx, "PRAGMA table_info("+table+")")
	if err != nil {
		return false, fmt.Errorf("pragma table_info %s: %w", table, err)
	}
	defer rows.Close() //nolint:errcheck

	for rows.Next() {
		var (
			cid      int
			name     string
			ctype    string
			notnull  int
			defValue sql.NullString
			pkFlag   int
		)
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &defValue, &pkFlag); err != nil {
			return false, fmt.Errorf("scan table_info %s: %w", table, err)
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

// applyMigrations upgrades databases created by earlier schemas. Each column
// is added only when absent, so a fresh database is a no-op while older user
// databases pick up missing columns in place. Unexpected failures are fatal
// (previously all migration errors were silently swallowed).
func (s *SQLiteStore) applyMigrations(ctx context.Context) error {
	for _, m := range schemaMigrations {
		exists, err := s.columnExists(ctx, m.table, m.column)
		if err != nil {
			return fmt.Errorf("%s.%s: %w", m.table, m.column, err)
		}
		if exists {
			continue
		}
		if _, err := s.db.ExecContext(ctx, m.ddl); err != nil {
			return fmt.Errorf("add %s.%s: %w", m.table, m.column, err)
		}
		log.Printf("SQLite migration applied: ADD COLUMN %s.%s", m.table, m.column)
	}
	return nil
}

// --- Library Config ---

// GetLibraryConfig returns the library configuration.
func (s *SQLiteStore) GetLibraryConfig(ctx context.Context) (*models.LibraryConfig, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT library_name, timezone, setup_complete, sort_by, database_type, fit_clearance_threshold_pct, overflow_removal_mode, checkin_auto_navigate, spine_display, updated_at
		FROM library_config WHERE id = 1
	`)

	var lc models.LibraryConfig
	var setupComplete, autoNavigate int64
	err := row.Scan(&lc.LibraryName, &lc.Timezone, &setupComplete, &lc.SortBy, &lc.DatabaseType, &lc.FitClearanceThresholdPct, &lc.OverflowRemovalMode, &autoNavigate, &lc.SpineDisplay, &lc.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("query library_config: %w", err)
	}
	lc.SetupComplete = setupComplete == 1
	lc.CheckInAutoNavigate = autoNavigate == 1
	return &lc, nil
}

// SaveLibraryConfig persists the library configuration.
func (s *SQLiteStore) SaveLibraryConfig(ctx context.Context, config *models.LibraryConfig) error {
	setupComplete := 0
	if config.SetupComplete {
		setupComplete = 1
	}
	autoNavigate := 0
	if config.CheckInAutoNavigate {
		autoNavigate = 1
	}

	_, err := s.db.ExecContext(ctx, `
		UPDATE library_config SET
			library_name = ?,
			timezone = ?,
			setup_complete = ?,
			sort_by = ?,
			database_type = ?,
			fit_clearance_threshold_pct = ?,
			overflow_removal_mode = ?,
			checkin_auto_navigate = ?,
			spine_display = ?,
			updated_at = CURRENT_TIMESTAMP
		WHERE id = 1
	`, config.LibraryName, config.Timezone, setupComplete, config.SortBy, config.DatabaseType, config.FitClearanceThresholdPct, config.OverflowRemovalMode, autoNavigate, config.SpineDisplay)
	return err
}

// --- WLED Settings ---

// GetWLEDSettings returns the WLED lighting settings.
func (s *SQLiteStore) GetWLEDSettings(ctx context.Context) (*models.WLEDSettings, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, global_brightness, highlight_color_locate, highlight_color_return,
			highlight_colour_suggested_return, highlight_duration, status_color_missing,
			status_color_override, mdns_enabled, updated_at
		FROM wled_settings WHERE id = 1
	`)

	var ws models.WLEDSettings
	var mdnsEnabled sql.NullInt64
	err := row.Scan(&ws.ID, &ws.GlobalBrightness, &ws.HighlightColorLocate, &ws.HighlightColorReturn,
		&ws.HighlightColourSuggestedReturn, &ws.HighlightDuration, &ws.StatusColorMissing,
		&ws.StatusColorOverride, &mdnsEnabled, &ws.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil // No row yet — caller falls back to config defaults
	}
	if err != nil {
		return nil, fmt.Errorf("query wled_settings: %w", err)
	}
	if mdnsEnabled.Valid {
		b := mdnsEnabled.Int64 == 1
		ws.MDNSEnabled = &b
	}
	return &ws, nil
}

// SaveWLEDSettings persists the WLED lighting settings.
func (s *SQLiteStore) SaveWLEDSettings(ctx context.Context, settings *models.WLEDSettings) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO wled_settings (id, global_brightness, highlight_color_locate, highlight_color_return,
			highlight_colour_suggested_return, highlight_duration, status_color_missing,
			status_color_override, mdns_enabled, updated_at)
		VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(id) DO UPDATE SET
			global_brightness = excluded.global_brightness,
			highlight_color_locate = excluded.highlight_color_locate,
			highlight_color_return = excluded.highlight_color_return,
			highlight_colour_suggested_return = excluded.highlight_colour_suggested_return,
			highlight_duration = excluded.highlight_duration,
			status_color_missing = excluded.status_color_missing,
			status_color_override = excluded.status_color_override,
			mdns_enabled = excluded.mdns_enabled,
			updated_at = CURRENT_TIMESTAMP
	`,
		settings.GlobalBrightness, settings.HighlightColorLocate, settings.HighlightColorReturn,
		settings.HighlightColourSuggestedReturn, settings.HighlightDuration,
		settings.StatusColorMissing, settings.StatusColorOverride, wledSettingsMDNSEnabledParam(settings))
	return err
}

// wledSettingsMDNSEnabledParam renders the nullable discovery flag as a
// bindable value: nil stays NULL ("never chosen" — the env var governs).
func wledSettingsMDNSEnabledParam(settings *models.WLEDSettings) any {
	if settings.MDNSEnabled == nil {
		return nil
	}
	if *settings.MDNSEnabled {
		return 1
	}
	return 0
}

// --- CouchDB Connection Config (the setup wizard's backend choice) ---

// couchdbConfigSchema creates the singleton table on demand. A database that
// predates the table (a non-development boot never auto-migrates an existing
// file) still gets it here, because the SAVE is an explicit user action from
// the wizard — unlike the boot schema, which must stay read-only.
const couchdbConfigSchema = `
CREATE TABLE IF NOT EXISTS couchdb_config (
	id INTEGER PRIMARY KEY,
	type TEXT NOT NULL DEFAULT 'sqlite',
	host TEXT NOT NULL DEFAULT '',
	port INTEGER NOT NULL DEFAULT 0,
	user TEXT NOT NULL DEFAULT '',
	password TEXT NOT NULL DEFAULT '',
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
)`

// tableMissingErr reports whether the error is SQLite's "no such table".
func tableMissingErr(err error) bool {
	return err != nil && strings.Contains(err.Error(), "no such table")
}

// GetCouchDBConfig returns the CouchDB connection settings.
func (s *SQLiteStore) GetCouchDBConfig(ctx context.Context) (*models.CouchDBConfig, error) {
	var cc models.CouchDBConfig
	err := s.db.QueryRowContext(ctx, `
		SELECT id, type, host, port, user, password, updated_at
		FROM couchdb_config WHERE id = 1
	`).Scan(&cc.ID, &cc.Type, &cc.Host, &cc.Port, &cc.User, &cc.Password, &cc.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil // The wizard never saved a choice — the environment governs
	}
	if tableMissingErr(err) {
		return nil, nil // A database from before this table existed (non-dev boots never auto-migrate)
	}
	if err != nil {
		return nil, fmt.Errorf("query couchdb_config: %w", err)
	}
	return &cc, nil
}

// SaveCouchDBConfig persists the CouchDB connection settings.
func (s *SQLiteStore) SaveCouchDBConfig(ctx context.Context, config *models.CouchDBConfig) error {
	// Ensure the table exists (a database from before this feature lacks it in a non-dev boot).
	if _, err := s.db.ExecContext(ctx, couchdbConfigSchema); err != nil {
		return fmt.Errorf("create couchdb_config table: %w", err)
	}
	config.ID = 1
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO couchdb_config (id, type, host, port, user, password, updated_at)
		VALUES (1, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(id) DO UPDATE SET
			type = excluded.type,
			host = excluded.host,
			port = excluded.port,
			user = excluded.user,
			password = excluded.password,
			updated_at = CURRENT_TIMESTAMP
	`, config.Type, config.Host, config.Port, config.User, config.Password)
	return err
}

// --- Books ---

// CreateBook adds a book to the library.
func (s *SQLiteStore) CreateBook(ctx context.Context, book *models.Book) error {
	if book.BookUUID == "" {
		book.BookUUID = uuid.New().String()
	}
	now := time.Now()
	book.CreatedAt = now
	book.UpdatedAt = now

	isCheckedInInt := 0
	if book.IsCheckedIn {
		isCheckedInInt = 1
	}
	isMissingInt := 0
	if book.IsMissing {
		isMissingInt = 1
	}
	fitOverrideInt := 0
	if book.FitOverride {
		fitOverrideInt = 1
	}
	needsPlacementInt := 0
	if book.NeedsPlacement {
		needsPlacementInt = 1
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO books (book_uuid, isbn13, asin, asin_store, title, authors, edition,
			publisher, publisher_country, language, pages, release_year, spine_depth, spine_length, spine_width,
			is_checked_in, is_missing, fit_override, needs_placement, last_location, cover_url, spine_colour, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		book.BookUUID, book.ISBN13, book.ASIN, book.ASINStore, book.Title, book.Authors,
		book.Edition, book.Publisher, book.PublisherCountry, book.Language, book.Pages,
		book.ReleaseYear, book.SpineDepth, book.SpineLength, book.SpineWidth,
		isCheckedInInt, isMissingInt, fitOverrideInt, needsPlacementInt, book.LastLocation, book.CoverURL, book.SpineColour,
		book.CreatedAt.Format(time.RFC3339), book.UpdatedAt.Format(time.RFC3339),
	)
	return err
}

// GetBookByUUID returns the book with the given UUID.
func (s *SQLiteStore) GetBookByUUID(ctx context.Context, uuidStr string) (*models.Book, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT book_uuid, isbn13, asin, asin_store, title, authors, edition,
			publisher, publisher_country, language, pages, release_year, spine_depth, spine_length, spine_width,
			is_checked_in, is_missing, fit_override, needs_placement, last_location, cover_url, spine_colour, created_at, updated_at
		FROM books WHERE book_uuid = ?
	`, uuidStr)

	return scanBook(row)
}

// GetBookByISBN13 returns the book with the given ISBN-13.
func (s *SQLiteStore) GetBookByISBN13(ctx context.Context, isbn13 string) (*models.Book, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT book_uuid, isbn13, asin, asin_store, title, authors, edition,
			publisher, publisher_country, language, pages, release_year, spine_depth, spine_length, spine_width,
			is_checked_in, is_missing, fit_override, needs_placement, last_location, cover_url, spine_colour, created_at, updated_at
		FROM books WHERE isbn13 = ?
	`, isbn13)

	return scanBook(row)
}

// ListBooks returns the books matching the given filter.
func (s *SQLiteStore) ListBooks(ctx context.Context, filter BookFilter) ([]models.Book, error) {
	query := "SELECT book_uuid, isbn13, asin, asin_store, title, authors, edition, " +
		"publisher, publisher_country, language, pages, release_year, spine_depth, spine_length, spine_width, " +
		"is_checked_in, is_missing, fit_override, needs_placement, last_location, cover_url, spine_colour, created_at, updated_at FROM books WHERE 1=1"

	var args []any

	if filter.CheckedInOnly {
		query += " AND is_checked_in = 1"
	}
	if filter.CheckedOutOnly {
		query += " AND is_checked_in = 0"
	}
	if filter.MissingOnly {
		query += " AND is_missing = 1"
	}
	if filter.Location != "" {
		query += " AND last_location = ?"
		args = append(args, filter.Location)
	}

	switch filter.SortBy {
	case "title":
		query += " ORDER BY title ASC"
	case "author":
		query += " ORDER BY authors ASC"
	default:
		query += " ORDER BY title ASC"
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck

	var books []models.Book
	for rows.Next() {
		book, err := scanBookRow(rows)
		if err != nil {
			return nil, err
		}
		books = append(books, *book)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return books, nil
}

// UpdateBook saves changes to a book.
func (s *SQLiteStore) UpdateBook(ctx context.Context, book *models.Book) error {
	isCheckedInInt := 0
	if book.IsCheckedIn {
		isCheckedInInt = 1
	}
	isMissingInt := 0
	if book.IsMissing {
		isMissingInt = 1
	}
	fitOverrideInt := 0
	if book.FitOverride {
		fitOverrideInt = 1
	}
	needsPlacementInt := 0
	if book.NeedsPlacement {
		needsPlacementInt = 1
	}

	log.Printf("UpdateBook: uuid=%s cover_url=%q last_location=%q needs_placement=%v", book.BookUUID, book.CoverURL, book.LastLocation, book.NeedsPlacement)

	// spine_colour is intentionally not in the SET list: it is server-managed
	// (computed from the cover) and must survive ordinary book updates.
	_, err := s.db.ExecContext(ctx, `
		UPDATE books SET
			isbn13 = ?, title = ?, authors = ?, edition = ?, publisher = ?,
			publisher_country = ?, language = ?, pages = ?, release_year = ?, spine_depth = ?,
			spine_length = ?, spine_width = ?, is_checked_in = ?, is_missing = ?, fit_override = ?,
			needs_placement = ?, last_location = ?, cover_url = ?, updated_at = CURRENT_TIMESTAMP
		WHERE book_uuid = ?
	`,
		book.ISBN13, book.Title, book.Authors, book.Edition, book.Publisher,
		book.PublisherCountry, book.Language, book.Pages, book.ReleaseYear,
		book.SpineDepth, book.SpineLength, book.SpineWidth,
		isCheckedInInt, isMissingInt, fitOverrideInt, needsPlacementInt, book.LastLocation, book.CoverURL,
		book.BookUUID,
	)
	return err
}

// DeleteBook removes the book with the given UUID.
func (s *SQLiteStore) DeleteBook(ctx context.Context, uuidStr string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM books WHERE book_uuid = ?", uuidStr)
	return err
}

// UpdateBookSpineColour updates only the computed spine_colour column.
// It deliberately does not bump updated_at, which is the source of truth
// for shelf stack ordering.
func (s *SQLiteStore) UpdateBookSpineColour(ctx context.Context, bookUUID, colour string) error {
	_, err := s.db.ExecContext(ctx,
		"UPDATE books SET spine_colour = ? WHERE book_uuid = ?", colour, bookUUID)
	return err
}

// UpdateBookMissing flips only the is_missing column, preserving updated_at
// (which drives shelf stack ordering) and all other fields.
func (s *SQLiteStore) UpdateBookMissing(ctx context.Context, bookUUID string, isMissing bool) error {
	v := 0
	if isMissing {
		v = 1
	}
	res, err := s.db.ExecContext(ctx, "UPDATE books SET is_missing = ? WHERE book_uuid = ?", v, bookUUID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("book not found")
	}
	return nil
}

// UpdateBookFitOverride flips only the fit_override column. It deliberately does
// not bump updated_at, which is the source of truth for shelf stack ordering.
func (s *SQLiteStore) UpdateBookFitOverride(ctx context.Context, bookUUID string, override bool) error {
	v := 0
	if override {
		v = 1
	}
	res, err := s.db.ExecContext(ctx, "UPDATE books SET fit_override = ? WHERE book_uuid = ?", v, bookUUID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("book not found")
	}
	return nil
}

// SearchBooks returns the books matching the search query.
func (s *SQLiteStore) SearchBooks(ctx context.Context, q SearchQuery) ([]models.Book, error) {
	books, err := s.ListBooks(ctx, BookFilter{})
	if err != nil {
		return nil, err
	}
	containers, err := s.ListContainers(ctx)
	if err != nil {
		return nil, err
	}
	shelves, err := s.ListShelves(ctx)
	if err != nil {
		return nil, err
	}
	return finalizeSearch(books, buildContainerRefs(containers, shelves), q), nil
}

// --- Shelves (furniture pieces with grid layout) ---

// CreateShelf adds a shelf to the library.
func (s *SQLiteStore) CreateShelf(ctx context.Context, shelf *models.Shelf) error {
	if shelf.ShelfUUID == "" {
		shelf.ShelfUUID = uuid.New().String()
	}
	// The Go zero value would otherwise override the SQL DEFAULT with an empty
	// string; fall back to the canonical default so the canvas always has a colour.
	if shelf.FillColour == "" {
		shelf.FillColour = models.DefaultShelfFillColour
	}
	ignored := 0
	if shelf.Ignored {
		ignored = 1
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO shelves (shelf_uuid, letter, description, width, height, depth, ignored,
			image_url, photo_x, photo_y, photo_w, photo_h,
			fill_colour, canvas_x, canvas_y, grid_rows, grid_columns, fill_order, container_width, container_height, container_depth,
			tab_order,
			created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
	`, shelf.ShelfUUID, shelf.Letter, shelf.Description, shelf.Width, shelf.Height, shelf.Depth,
		ignored, shelf.ImageURL, shelf.PhotoX, shelf.PhotoY, shelf.PhotoW, shelf.PhotoH,
		shelf.FillColour, shelf.CanvasX, shelf.CanvasY,
		shelf.GridRows, shelf.GridColumns, shelf.FillOrder,
		shelf.ContainerWidth, shelf.ContainerHeight, shelf.ContainerDepth,
		shelf.TabOrder)
	return err
}

// GetShelfByUUID returns the shelf with the given UUID.
func (s *SQLiteStore) GetShelfByUUID(ctx context.Context, uuidStr string) (*models.Shelf, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT shelf_uuid, letter, description, width, height, depth, ignored,
			image_url, photo_x, photo_y, photo_w, photo_h,
			fill_colour, canvas_x, canvas_y, grid_rows, grid_columns, fill_order, container_width, container_height, container_depth,
			tab_order,
			created_at, updated_at
		FROM shelves WHERE shelf_uuid = ?
	`, uuidStr)
	return scanShelf(row)
}

// ListShelves returns all shelves.
func (s *SQLiteStore) ListShelves(ctx context.Context) ([]models.Shelf, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT shelf_uuid, letter, description, width, height, depth, ignored,
			image_url, photo_x, photo_y, photo_w, photo_h,
			fill_colour, canvas_x, canvas_y, grid_rows, grid_columns, fill_order, container_width, container_height, container_depth,
			tab_order,
			created_at, updated_at
		FROM shelves ORDER BY letter ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck

	var shelves []models.Shelf
	for rows.Next() {
		shelf, err := scanShelfRow(rows)
		if err != nil {
			return nil, err
		}
		shelves = append(shelves, *shelf)
	}
	return shelves, nil
}

// UpdateShelf saves changes to a shelf.
func (s *SQLiteStore) UpdateShelf(ctx context.Context, shelf *models.Shelf) error {
	ignored := 0
	if shelf.Ignored {
		ignored = 1
	}

	_, err := s.db.ExecContext(ctx, `
		UPDATE shelves SET letter = ?, description = ?, width = ?, height = ?, depth = ?,
			ignored = ?, image_url = ?, photo_x = ?, photo_y = ?, photo_w = ?, photo_h = ?,
			fill_colour = ?, canvas_x = ?, canvas_y = ?,
			grid_rows = ?, grid_columns = ?, fill_order = ?,
			container_width = ?, container_height = ?, container_depth = ?,
			tab_order = ?, updated_at = CURRENT_TIMESTAMP
		WHERE shelf_uuid = ?
	`, shelf.Letter, shelf.Description, shelf.Width, shelf.Height, shelf.Depth,
		ignored, shelf.ImageURL, shelf.PhotoX, shelf.PhotoY, shelf.PhotoW, shelf.PhotoH,
		shelf.FillColour, shelf.CanvasX, shelf.CanvasY,
		shelf.GridRows, shelf.GridColumns, shelf.FillOrder,
		shelf.ContainerWidth, shelf.ContainerHeight, shelf.ContainerDepth,
		shelf.TabOrder, shelf.ShelfUUID)
	return err
}

// DeleteShelfByUUID removes the shelf with the given UUID.
func (s *SQLiteStore) DeleteShelfByUUID(ctx context.Context, uuidStr string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	// Delete all containers belonging to this shelf (and their LED mappings)
	if _, err := tx.ExecContext(ctx, "DELETE FROM led_mappings WHERE belongs_to_container IN (SELECT container_uuid FROM containers WHERE belongs_to_shelf = ?)", uuidStr); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM containers WHERE belongs_to_shelf = ?", uuidStr); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM shelves WHERE shelf_uuid = ?", uuidStr); err != nil {
		return err
	}
	return tx.Commit()
}

// --- Containers (individual cells within a shelf grid) ---

// CreateContainer adds a container.
func (s *SQLiteStore) CreateContainer(ctx context.Context, container *models.Container) error {
	if container.ContainerUUID == "" {
		container.ContainerUUID = uuid.New().String()
	}
	ignored := 0
	if container.Ignored {
		ignored = 1
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO containers (container_uuid, belongs_to_shelf, grid_row, grid_column, display_label,
			description, width, height, depth, diagonal_edge, canvas_x, canvas_y, canvas_w, canvas_h,
			adjusted_width_mm, adjusted_height_mm, adjusted_x_mm, adjusted_y_mm,
			span_rows, span_cols, spanned_by, ignored, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
	`, container.ContainerUUID, container.BelongsToShelf, container.GridRow, container.GridColumn,
		container.DisplayLabel, container.Description, container.Width, container.Height, container.Depth,
		container.DiagonalEdge, container.CanvasX, container.CanvasY, container.CanvasW, container.CanvasH,
		nullableFloat(container.AdjustedWidthMM), nullableFloat(container.AdjustedHeightMM),
		nullableFloat(container.AdjustedXMM), nullableFloat(container.AdjustedYMM),
		nullableInt(container.SpanRows), nullableInt(container.SpanCols),
		container.SpannedBy, ignored)
	return err
}

// GetContainerByUUID returns the container with the given UUID.
func (s *SQLiteStore) GetContainerByUUID(ctx context.Context, uuidStr string) (*models.Container, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT container_uuid, belongs_to_shelf, grid_row, grid_column, display_label,
			description, width, height, depth, diagonal_edge, canvas_x, canvas_y, canvas_w, canvas_h,
			adjusted_width_mm, adjusted_height_mm, adjusted_x_mm, adjusted_y_mm,
			span_rows, span_cols, spanned_by, ignored, created_at, updated_at
		FROM containers WHERE container_uuid = ?
	`, uuidStr)
	return scanContainer(row)
}

// ListContainers returns all containers.
func (s *SQLiteStore) ListContainers(ctx context.Context) ([]models.Container, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT container_uuid, belongs_to_shelf, grid_row, grid_column, display_label,
			description, width, height, depth, diagonal_edge, canvas_x, canvas_y, canvas_w, canvas_h,
			adjusted_width_mm, adjusted_height_mm, adjusted_x_mm, adjusted_y_mm,
			span_rows, span_cols, spanned_by, ignored, created_at, updated_at
		FROM containers ORDER BY belongs_to_shelf ASC, grid_row ASC, grid_column ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck

	var containers []models.Container
	for rows.Next() {
		c, err := scanContainerRow(rows)
		if err != nil {
			return nil, err
		}
		containers = append(containers, *c)
	}
	return containers, nil
}

// UpdateContainer saves changes to a container.
func (s *SQLiteStore) UpdateContainer(ctx context.Context, container *models.Container) error {
	ignored := 0
	if container.Ignored {
		ignored = 1
	}

	_, err := s.db.ExecContext(ctx, `
		UPDATE containers SET belongs_to_shelf = ?, grid_row = ?, grid_column = ?, display_label = ?,
			description = ?, width = ?, height = ?, depth = ?, diagonal_edge = ?,
			canvas_x = ?, canvas_y = ?, canvas_w = ?, canvas_h = ?,
			adjusted_width_mm = ?, adjusted_height_mm = ?, adjusted_x_mm = ?, adjusted_y_mm = ?,
			span_rows = ?, span_cols = ?,
			spanned_by = ?,
			ignored = ?, updated_at = CURRENT_TIMESTAMP
		WHERE container_uuid = ?
	`, container.BelongsToShelf, container.GridRow, container.GridColumn, container.DisplayLabel,
		container.Description, container.Width, container.Height, container.Depth, container.DiagonalEdge,
		container.CanvasX, container.CanvasY, container.CanvasW, container.CanvasH,
		nullableFloat(container.AdjustedWidthMM), nullableFloat(container.AdjustedHeightMM),
		nullableFloat(container.AdjustedXMM), nullableFloat(container.AdjustedYMM),
		nullableInt(container.SpanRows), nullableInt(container.SpanCols),
		container.SpannedBy, ignored, container.ContainerUUID)
	return err
}

// UpdateCanvasPosition updates the canvas position for a container.
func (s *SQLiteStore) UpdateCanvasPosition(ctx context.Context, containerUUID string, x, y, w, h float64) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE containers SET canvas_x = ?, canvas_y = ?, canvas_w = ?, canvas_h = ?,
			updated_at = CURRENT_TIMESTAMP
		WHERE container_uuid = ?
	`, x, y, w, h, containerUUID)
	return err
}

// UpdateShelfImage updates the reference image URL for a shelf.
func (s *SQLiteStore) UpdateShelfImage(ctx context.Context, shelfUUID string, imageURL string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE shelves SET image_url = ?, updated_at = CURRENT_TIMESTAMP
		WHERE shelf_uuid = ?
	`, imageURL, shelfUUID)
	return err
}

// DeleteContainerByUUID removes the container with the given UUID.
func (s *SQLiteStore) DeleteContainerByUUID(ctx context.Context, uuidStr string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	// Delete LED mappings for this container first
	if _, err := tx.ExecContext(ctx, "DELETE FROM led_mappings WHERE belongs_to_container = ?", uuidStr); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM containers WHERE container_uuid = ?", uuidStr); err != nil {
		return err
	}
	return tx.Commit()
}

// --- LED Mappings (pixel ranges mapped to containers) ---

// CreateLEDMapping adds an LED mapping.
func (s *SQLiteStore) CreateLEDMapping(ctx context.Context, mapping *models.LEDMapping) error {
	if mapping.MappingUUID == "" {
		mapping.MappingUUID = uuid.New().String()
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO led_mappings (mapping_uuid, belongs_to_container, controller_uuid,
			pixel_start, pixel_end, output, wled_segment, position, layout, order_index,
			pixel_pitch_mm, strip_width_mm, strip_height_mm, strip_length_mm, mount_offset_x, mount_offset_y,
			leds_per_m, px_per_m, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
	`, mapping.MappingUUID, mapping.BelongsToContainer, mapping.ControllerUUID,
		mapping.PixelStart, mapping.PixelEnd, mapping.Output, mapping.WLEDSegment, mapping.Position, mapping.Layout, mapping.OrderIndex,
		mapping.PixelPitchMM, mapping.StripWidthMM, mapping.StripHeightMM, mapping.StripLengthMM,
		mapping.MountOffsetX, mapping.MountOffsetY,
		mapping.LedPerM, mapping.PxPerM)
	return err
}

// GetLEDMappingByUUID returns the LED mapping with the given UUID.
func (s *SQLiteStore) GetLEDMappingByUUID(ctx context.Context, uuidStr string) (*models.LEDMapping, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT mapping_uuid, belongs_to_container, controller_uuid, pixel_start, pixel_end, output, wled_segment,
			position, layout, order_index, pixel_pitch_mm, strip_width_mm, strip_height_mm,
			strip_length_mm, mount_offset_x, mount_offset_y, leds_per_m, px_per_m, created_at, updated_at
		FROM led_mappings WHERE mapping_uuid = ?
	`, uuidStr)
	return scanLEDMapping(row)
}

// ListLEDMappingsByContainer returns the LED mappings for a container.
func (s *SQLiteStore) ListLEDMappingsByContainer(ctx context.Context, containerUUID string) ([]models.LEDMapping, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT mapping_uuid, belongs_to_container, controller_uuid, pixel_start, pixel_end, output, wled_segment,
			position, layout, order_index, pixel_pitch_mm, strip_width_mm, strip_height_mm,
			strip_length_mm, mount_offset_x, mount_offset_y, leds_per_m, px_per_m, created_at, updated_at
		FROM led_mappings WHERE belongs_to_container = ? ORDER BY order_index ASC
	`, containerUUID)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck

	var mappings []models.LEDMapping
	for rows.Next() {
		m, err := scanLEDMappingRow(rows)
		if err != nil {
			return nil, err
		}
		mappings = append(mappings, *m)
	}
	return mappings, nil
}

// ListLEDMappings returns every mapping in the library — the Shelves page's
// all-shelves canvas renders a summary strip for each container from one
// fetch instead of one per container.
func (s *SQLiteStore) ListLEDMappings(ctx context.Context) ([]models.LEDMapping, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT mapping_uuid, belongs_to_container, controller_uuid, pixel_start, pixel_end, output, wled_segment,
			position, layout, order_index, pixel_pitch_mm, strip_width_mm, strip_height_mm,
			strip_length_mm, mount_offset_x, mount_offset_y, leds_per_m, px_per_m, created_at, updated_at
		FROM led_mappings ORDER BY belongs_to_container ASC, order_index ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck

	var mappings []models.LEDMapping
	for rows.Next() {
		m, err := scanLEDMappingRow(rows)
		if err != nil {
			return nil, err
		}
		mappings = append(mappings, *m)
	}
	return mappings, nil
}

// ListLEDMappingsByController returns the LED mappings for a controller.
func (s *SQLiteStore) ListLEDMappingsByController(ctx context.Context, controllerUUID string) ([]models.LEDMapping, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT mapping_uuid, belongs_to_container, controller_uuid, pixel_start, pixel_end, output, wled_segment,
			position, layout, order_index, pixel_pitch_mm, strip_width_mm, strip_height_mm,
			strip_length_mm, mount_offset_x, mount_offset_y, leds_per_m, px_per_m, created_at, updated_at
		FROM led_mappings WHERE controller_uuid = ? ORDER BY belongs_to_container ASC, order_index ASC
	`, controllerUUID)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck

	var mappings []models.LEDMapping
	for rows.Next() {
		m, err := scanLEDMappingRow(rows)
		if err != nil {
			return nil, err
		}
		mappings = append(mappings, *m)
	}
	return mappings, nil
}

// UpdateLEDMapping saves changes to an LED mapping.
func (s *SQLiteStore) UpdateLEDMapping(ctx context.Context, mapping *models.LEDMapping) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE led_mappings SET belongs_to_container = ?, controller_uuid = ?,
			pixel_start = ?, pixel_end = ?, output = ?, wled_segment = ?, position = ?, layout = ?, order_index = ?,
			pixel_pitch_mm = ?, strip_width_mm = ?, strip_height_mm = ?, strip_length_mm = ?,
			mount_offset_x = ?, mount_offset_y = ?, leds_per_m = ?, px_per_m = ?,
			updated_at = CURRENT_TIMESTAMP
		WHERE mapping_uuid = ?
	`, mapping.BelongsToContainer, mapping.ControllerUUID,
		mapping.PixelStart, mapping.PixelEnd, mapping.Output, mapping.WLEDSegment, mapping.Position, mapping.Layout, mapping.OrderIndex,
		mapping.PixelPitchMM, mapping.StripWidthMM, mapping.StripHeightMM, mapping.StripLengthMM,
		mapping.MountOffsetX, mapping.MountOffsetY, mapping.LedPerM, mapping.PxPerM, mapping.MappingUUID)
	return err
}

// DeleteLEDMappingByUUID removes the LED mapping with the given UUID.
func (s *SQLiteStore) DeleteLEDMappingByUUID(ctx context.Context, uuidStr string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM led_mappings WHERE mapping_uuid = ?", uuidStr)
	return err
}

// DeleteLEDMappingsByController removes all LED mappings for a controller, returning the count.
func (s *SQLiteStore) DeleteLEDMappingsByController(ctx context.Context, controllerUUID string) (int, error) {
	res, err := s.db.ExecContext(ctx, "DELETE FROM led_mappings WHERE controller_uuid = ?", controllerUUID)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	return int(n), nil
}

// --- LED Controllers (WLED devices on the network) ---

// CreateLEDController adds an LED controller.
func (s *SQLiteStore) CreateLEDController(ctx context.Context, ctrl *models.LEDController) error {
	if ctrl.ControllerUUID == "" {
		ctrl.ControllerUUID = uuid.New().String()
	}
	if ctrl.ControllerType == "" {
		ctrl.ControllerType = models.LEDControllerWLED
	}
	connected := 0
	if ctrl.Connected {
		connected = 1
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO led_controllers (controller_uuid, name, avahi_name, lan_url,
			controller_type, connection_type, connected, pixel_count, configured, confirmed_outputs,
			effect_table, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
	`, ctrl.ControllerUUID, ctrl.Name, ctrl.AvahiName, ctrl.LANURL,
		ctrl.ControllerType, ctrl.ConnectionType, connected, ctrl.PixelCount,
		boolToInt(ctrl.Configured), confirmedOutputsJSON(ctrl.ConfirmedOutputs),
		effectTableJSON(ctrl.EffectTable))
	return err
}

// GetLEDControllerByUUID returns the LED controller with the given UUID.
func (s *SQLiteStore) GetLEDControllerByUUID(ctx context.Context, uuidStr string) (*models.LEDController, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT controller_uuid, name, avahi_name, lan_url, controller_type, connection_type, connected,
			pixel_count, configured, confirmed_outputs, effect_table, created_at, updated_at FROM led_controllers WHERE controller_uuid = ?
	`, uuidStr)
	return scanLEDController(row)
}

// ListLEDControllers returns all LED controllers.
func (s *SQLiteStore) ListLEDControllers(ctx context.Context) ([]models.LEDController, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT controller_uuid, name, avahi_name, lan_url, controller_type, connection_type, connected,
			pixel_count, configured, confirmed_outputs, effect_table, created_at, updated_at FROM led_controllers WHERE controller_type = 'wled' ORDER BY name ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck

	var controllers []models.LEDController
	for rows.Next() {
		c, err := scanLEDControllerRow(rows)
		if err != nil {
			return nil, err
		}
		controllers = append(controllers, *c)
	}
	return controllers, nil
}

// UpdateLEDController saves changes to an LED controller.
func (s *SQLiteStore) UpdateLEDController(ctx context.Context, ctrl *models.LEDController) error {
	connected := 0
	if ctrl.Connected {
		connected = 1
	}

	_, err := s.db.ExecContext(ctx, `
		UPDATE led_controllers SET name = ?, avahi_name = ?, lan_url = ?, controller_type = ?, connection_type = ?,
			connected = ?, pixel_count = ?, configured = ?, confirmed_outputs = ?, effect_table = ?,
			updated_at = CURRENT_TIMESTAMP
		WHERE controller_uuid = ?
	`, ctrl.Name, ctrl.AvahiName, ctrl.LANURL, ctrl.ControllerType, ctrl.ConnectionType,
		connected, ctrl.PixelCount, boolToInt(ctrl.Configured), confirmedOutputsJSON(ctrl.ConfirmedOutputs),
		effectTableJSON(ctrl.EffectTable), ctrl.ControllerUUID)
	return err
}

// DeleteLEDController removes the LED controller with the given UUID.
func (s *SQLiteStore) DeleteLEDController(ctx context.Context, uuidStr string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM led_controllers WHERE controller_uuid = ?", uuidStr)
	return err
}

// --- Transactions ---

// CreateTransaction records a book transaction.
func (s *SQLiteStore) CreateTransaction(ctx context.Context, tx *models.BookTransaction) error {
	if tx.TransactionUUID == "" {
		tx.TransactionUUID = uuid.New().String()
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO transactions (transaction_uuid, book_uuid, type, description, user, timezone, timestamp)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, tx.TransactionUUID, tx.BookUUID, tx.Type, tx.Description, tx.User, tx.Timezone,
		tx.Timestamp.Format(time.RFC3339))
	return err
}

// GetTransactionsByBook returns the transactions for a book.
func (s *SQLiteStore) GetTransactionsByBook(ctx context.Context, bookUUID string) ([]models.BookTransaction, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT transaction_uuid, book_uuid, type, description, user, timezone, timestamp
		FROM transactions WHERE book_uuid = ? ORDER BY timestamp DESC
	`, bookUUID)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck

	var transactions []models.BookTransaction
	for rows.Next() {
		t, err := scanTransaction(rows)
		if err != nil {
			return nil, err
		}
		transactions = append(transactions, *t)
	}
	return transactions, nil
}

// --- System Logs ---

// CreateSystemLog records a system log entry.
func (s *SQLiteStore) CreateSystemLog(ctx context.Context, logEntry *models.SystemLog) error {
	if logEntry.LogUUID == "" {
		logEntry.LogUUID = uuid.New().String()
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO system_logs (log_uuid, type, notes, timestamp) VALUES (?, ?, ?, ?)
	`, logEntry.LogUUID, logEntry.Type, logEntry.Notes, logEntry.Timestamp.Format(time.RFC3339))
	return err
}

// --- Users ---

// CreateUser adds a user.
func (s *SQLiteStore) CreateUser(ctx context.Context, user *models.User) error {
	if user.UserUUID == "" {
		user.UserUUID = uuid.New().String()
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO users (user_uuid, username, email_address, first_name, last_name,
			password_hash, permission_level, timezone, moodlight_hex, created_at, last_seen)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
	`, user.UserUUID, user.Username, user.EmailAddress, user.FirstName, user.LastName,
		user.PasswordHash, user.PermissionLevel, user.Timezone, user.MoodLightHex)
	return err
}

// GetUserByUUID returns the user with the given UUID.
func (s *SQLiteStore) GetUserByUUID(ctx context.Context, uuidStr string) (*models.User, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT user_uuid, username, email_address, first_name, last_name, password_hash,
			permission_level, timezone, moodlight_hex, created_at, last_seen
		FROM users WHERE user_uuid = ?
	`, uuidStr)
	return scanUser(row)
}

// GetUserByUsername returns the user with the given username.
func (s *SQLiteStore) GetUserByUsername(ctx context.Context, username string) (*models.User, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT user_uuid, username, email_address, first_name, last_name, password_hash,
			permission_level, timezone, moodlight_hex, created_at, last_seen
		FROM users WHERE username = ?
	`, username)
	return scanUser(row)
}

// ListUsers returns all users.
func (s *SQLiteStore) ListUsers(ctx context.Context) ([]models.User, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT user_uuid, username, email_address, first_name, last_name, password_hash,
			permission_level, timezone, moodlight_hex, created_at, last_seen
		FROM users ORDER BY username ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck

	var users []models.User
	for rows.Next() {
		u, err := scanUserRow(rows)
		if err != nil {
			return nil, err
		}
		users = append(users, *u)
	}
	return users, nil
}

// UpdateUser saves changes to a user.
func (s *SQLiteStore) UpdateUser(ctx context.Context, user *models.User) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE users SET email_address = ?, first_name = ?, last_name = ?,
			password_hash = ?, permission_level = ?, timezone = ?, moodlight_hex = ?,
			last_seen = CURRENT_TIMESTAMP
		WHERE user_uuid = ?
	`, user.EmailAddress, user.FirstName, user.LastName, user.PasswordHash,
		user.PermissionLevel, user.Timezone, user.MoodLightHex, user.UserUUID)
	return err
}

// DeleteUserByUUID removes the user with the given UUID.
func (s *SQLiteStore) DeleteUserByUUID(ctx context.Context, uuidStr string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM users WHERE user_uuid = ?", uuidStr)
	return err
}

// --- Aggregate Stats ---

// GetLibraryStats returns aggregate library statistics.
func (s *SQLiteStore) GetLibraryStats(ctx context.Context) (*models.LibraryStats, error) {
	stats := &models.LibraryStats{}

	err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM books").Scan(&stats.TotalBooks)
	if err != nil {
		return nil, err
	}

	err = s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM books WHERE is_checked_in = 0").Scan(&stats.CheckedOut)
	if err != nil {
		return nil, err
	}

	err = s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM books WHERE is_checked_in = 1 AND is_missing = 0").Scan(&stats.CheckedIn)
	if err != nil {
		return nil, err
	}

	err = s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM books WHERE is_missing = 1").Scan(&stats.Missing)
	if err != nil {
		return nil, err
	}

	// InboxCount reflects the books the Inbox page lists (awaiting attention:
	// no location, missing, or checked-in awaiting shelving).
	err = s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM books WHERE last_location = '' OR last_location IS NULL OR is_missing = 1 OR needs_placement = 1").Scan(&stats.InboxCount)
	if err != nil {
		return nil, err
	}

	err = s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM shelves").Scan(&stats.TotalShelves)
	if err != nil {
		return nil, err
	}

	err = s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM containers").Scan(&stats.TotalContainers)
	if err != nil {
		return nil, err
	}

	return stats, nil
}

// --- Row Scanning Helpers ---

func scanBook(row scanner) (*models.Book, error) {
	book, err := scanBookRow(row)
	if err != nil {
		return nil, err
	}
	return book, nil
}

func scanBookRow(row scanner) (*models.Book, error) {
	var book models.Book
	var isCheckedIn, isMissing, fitOverride, needsPlacement int64

	err := row.Scan(
		&book.BookUUID, &book.ISBN13, &book.ASIN, &book.ASINStore,
		&book.Title, &book.Authors, &book.Edition,
		&book.Publisher, &book.PublisherCountry, &book.Language, &book.Pages, &book.ReleaseYear,
		&book.SpineDepth, &book.SpineLength, &book.SpineWidth,
		&isCheckedIn, &isMissing, &fitOverride, &needsPlacement, &book.LastLocation, &book.CoverURL, &book.SpineColour,
		&book.CreatedAt, &book.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}

	book.IsCheckedIn = isCheckedIn == 1
	book.IsMissing = isMissing == 1
	book.FitOverride = fitOverride == 1
	book.NeedsPlacement = needsPlacement == 1

	return &book, nil
}

func scanShelf(row scanner) (*models.Shelf, error) {
	shelf, err := scanShelfRow(row)
	if err != nil {
		return nil, err
	}
	return shelf, nil
}

func scanShelfRow(row scanner) (*models.Shelf, error) {
	var shelf models.Shelf
	var ignored int64

	err := row.Scan(
		&shelf.ShelfUUID, &shelf.Letter, &shelf.Description,
		&shelf.Width, &shelf.Height, &shelf.Depth, &ignored,
		&shelf.ImageURL, &shelf.PhotoX, &shelf.PhotoY, &shelf.PhotoW, &shelf.PhotoH,
		&shelf.FillColour, &shelf.CanvasX, &shelf.CanvasY,
		&shelf.GridRows, &shelf.GridColumns, &shelf.FillOrder,
		&shelf.ContainerWidth, &shelf.ContainerHeight, &shelf.ContainerDepth,
		&shelf.TabOrder,
		&shelf.CreatedAt, &shelf.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}

	shelf.Ignored = ignored == 1
	return &shelf, nil
}

func scanContainer(row scanner) (*models.Container, error) {
	c, err := scanContainerRow(row)
	if err != nil {
		return nil, err
	}
	return c, nil
}

func scanContainerRow(row scanner) (*models.Container, error) {
	var c models.Container
	var ignored int64
	var adjW, adjH, adjX, adjY sql.NullFloat64
	var spanRows, spanCols sql.NullInt64
	var spannedBy sql.NullString

	err := row.Scan(
		&c.ContainerUUID, &c.BelongsToShelf, &c.GridRow, &c.GridColumn,
		&c.DisplayLabel, &c.Description,
		&c.Width, &c.Height, &c.Depth, &c.DiagonalEdge,
		&c.CanvasX, &c.CanvasY, &c.CanvasW, &c.CanvasH,
		&adjW, &adjH, &adjX, &adjY,
		&spanRows, &spanCols, &spannedBy,
		&ignored, &c.CreatedAt, &c.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}

	c.Ignored = ignored == 1
	if adjW.Valid {
		v := adjW.Float64
		c.AdjustedWidthMM = &v
	}
	if adjH.Valid {
		v := adjH.Float64
		c.AdjustedHeightMM = &v
	}
	if adjX.Valid {
		v := adjX.Float64
		c.AdjustedXMM = &v
	}
	if adjY.Valid {
		v := adjY.Float64
		c.AdjustedYMM = &v
	}
	// NULL (legacy rows / never set) and 1 are semantically identical (a
	// single cell); keep the pointer non-nil only when the span is >1 so the
	// JSON omitempty round-trip stays stable.
	if spanRows.Valid && spanRows.Int64 > 1 {
		v := int(spanRows.Int64)
		c.SpanRows = &v
	}
	if spanCols.Valid && spanCols.Int64 > 1 {
		v := int(spanCols.Int64)
		c.SpanCols = &v
	}
	c.SpannedBy = spannedBy.String
	return &c, nil
}

func scanLEDMapping(row scanner) (*models.LEDMapping, error) {
	m, err := scanLEDMappingRow(row)
	if err != nil {
		return nil, err
	}
	return m, nil
}

func scanLEDMappingRow(row scanner) (*models.LEDMapping, error) {
	var m models.LEDMapping

	err := row.Scan(
		&m.MappingUUID, &m.BelongsToContainer, &m.ControllerUUID,
		&m.PixelStart, &m.PixelEnd, &m.Output, &m.WLEDSegment, &m.Position, &m.Layout, &m.OrderIndex,
		&m.PixelPitchMM, &m.StripWidthMM, &m.StripHeightMM, &m.StripLengthMM,
		&m.MountOffsetX, &m.MountOffsetY, &m.LedPerM, &m.PxPerM,
		&m.CreatedAt, &m.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}

	return &m, nil
}

func scanLEDController(row scanner) (*models.LEDController, error) {
	ctrl, err := scanLEDControllerRow(row)
	if err != nil {
		return nil, err
	}
	return ctrl, nil
}

func scanLEDControllerRow(row scanner) (*models.LEDController, error) {
	var ctrl models.LEDController
	var connected, configured int64
	var confirmedJSON, effectJSON string

	err := row.Scan(
		&ctrl.ControllerUUID, &ctrl.Name, &ctrl.AvahiName, &ctrl.LANURL,
		&ctrl.ControllerType, &ctrl.ConnectionType, &connected, &ctrl.PixelCount,
		&configured, &confirmedJSON, &effectJSON, &ctrl.CreatedAt, &ctrl.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}

	ctrl.Connected = connected == 1
	ctrl.Configured = configured == 1
	// The JSON column round-trips the confirmed-output snapshot; a corrupt
	// value degrades to "no snapshot" rather than failing the whole row.
	if strings.TrimSpace(confirmedJSON) != "" {
		_ = json.Unmarshal([]byte(confirmedJSON), &ctrl.ConfirmedOutputs)
	}
	// Same degrade-to-empty rule for the effect table: a corrupt value simply
	// means the stock WLED table is the resolution fallback.
	if strings.TrimSpace(effectJSON) != "" && strings.TrimSpace(effectJSON) != "[]" {
		_ = json.Unmarshal([]byte(effectJSON), &ctrl.EffectTable)
	}
	return &ctrl, nil
}

// boolToInt renders a bool for the INTEGER columns (1/0).
func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// effectTableJSON serializes the captured effect table for the TEXT column;
// nil (never captured) is stored as an empty JSON array so every row carries
// valid JSON.
func effectTableJSON(table []string) string {
	if len(table) == 0 {
		return "[]"
	}
	b, err := json.Marshal(table)
	if err != nil {
		return "[]"
	}
	return string(b)
}

// confirmedOutputsJSON serializes the confirmed-output snapshot for the TEXT
// column; nil (never configured) is stored as an empty JSON array so every
// row carries valid JSON.
func confirmedOutputsJSON(bindings []models.WLEDOutputBinding) string {
	if len(bindings) == 0 {
		return "[]"
	}
	b, err := json.Marshal(bindings)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func scanTransaction(row scanner) (*models.BookTransaction, error) {
	var t models.BookTransaction
	err := row.Scan(
		&t.TransactionUUID, &t.BookUUID, &t.Type, &t.Description,
		&t.User, &t.Timezone, &t.Timestamp,
	)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func scanUser(row scanner) (*models.User, error) {
	u, err := scanUserRow(row)
	if err != nil {
		return nil, err
	}
	return u, nil
}

func scanUserRow(row scanner) (*models.User, error) {
	var u models.User
	err := row.Scan(
		&u.UserUUID, &u.Username, &u.EmailAddress, &u.FirstName, &u.LastName,
		&u.PasswordHash, &u.PermissionLevel, &u.Timezone, &u.MoodLightHex,
		&u.CreatedAt, &u.LastSeen,
	)
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// DestroyStaged tears the SQLite database down by running the one-shot
// Destroy (SQLite is a single local file, so there is nothing to stage),
// reporting the single step up front; a nil report keeps the plain Destroy
// behaviour. Destroy itself wipes all data, deleting the file and recreating
// a fresh schema.
func (s *SQLiteStore) DestroyStaged(ctx context.Context, report func(step int, total int, label string)) error {
	if report != nil {
		report(1, 1, "Wiping the database file")
	}
	return s.Destroy(ctx)
}

// Destroy tears the store down, deleting its data.
func (s *SQLiteStore) Destroy(ctx context.Context) error {
	// Close existing connection
	_ = s.db.Close()

	// Delete the SQLite file (and WAL/SHM files if they exist)
	err := os.Remove(s.path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("sqlite destroy: failed to remove database file: %w", err)
	}
	_ = os.Remove(s.path + "-wal")
	_ = os.Remove(s.path + "-shm")

	// Open a fresh database connection
	db, err := sql.Open("sqlite", s.path+"?_journal_mode=WAL&_foreign_keys=on&_busy_timeout=5000")
	if err != nil {
		return fmt.Errorf("sqlite destroy: failed to reopen database: %w", err)
	}
	s.db = db

	// Re-initialize with fresh schema
	if err := s.Initialize(ctx); err != nil {
		return fmt.Errorf("sqlite destroy: failed to reinitialize schema: %w", err)
	}

	log.Printf("SQLite database destroyed and reinitialized at %s", s.path)
	return nil
}

// scanner is the common interface for sql.Row and sql.Rows
type scanner interface {
	Scan(dest ...any) error
}
