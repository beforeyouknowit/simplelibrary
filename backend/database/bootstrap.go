package database

import (
	"context"
	"fmt"

	simplelib "simplelibrary/config"
)

// BootstrapCouchDBConfig applies the setup wizard's persisted database-backend
// choice (the couchdb_config row) over the environment config
// BEFORE the real store is created — the engine selection itself comes from
// the row, so this must precede NewStore.
//
// Rules:
//   - env explicitly selects couchdb → no merge: .env fully governs that
//     advanced-user mode.
//   - env selects sqlite (the default) → a throwaway sqlite store reads the
//     row; a row pointing at couchdb supplies the engine type + the
//     COUCHDB_* credentials (DB wins per field). An absent row (or one of
//     type "sqlite") changes nothing.
//
// A failure here must never abort the boot: the caller logs it and the
// environment config stands (the wizard is the recovery path).
func BootstrapCouchDBConfig(ctx context.Context, cfg *simplelib.Config) error {
	if cfg.Database.Type != "sqlite" {
		return nil // env explicitly selected couchdb — .env governs
	}

	// A throwaway handle on the CURRENT (env-selected) sqlite file. Opening
	// it may create an empty file on a first-ever boot — harmless: the real
	// store bootstraps the schema a moment later.
	tmp, err := NewSQLiteStore(cfg)
	if err != nil {
		return fmt.Errorf("throwaway sqlite store: %w", err)
	}
	defer tmp.Close(ctx) //nolint:errcheck

	// A brand-new file has no couchdb_config table (a non-dev boot never
	// auto-migrates an existing file, and the table is created lazily by the
	// wizard's save): treat "table missing" as "no choice yet".
	var tableCount int
	if err := tmp.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'couchdb_config'`).
		Scan(&tableCount); err != nil {
		return fmt.Errorf("couchdb_config table check: %w", err)
	}
	if tableCount == 0 {
		return nil
	}

	row, err := tmp.GetCouchDBConfig(ctx)
	if err != nil {
		return fmt.Errorf("read couchdb_config: %w", err)
	}
	if row == nil || row.Type != "couchdb" {
		return nil // no choice, or an explicit switch-back to sqlite
	}

	// DB wins over env, per field.
	cfg.Database.Type = "couchdb"
	if row.Host != "" {
		cfg.Database.CouchDB.Host = row.Host
	}
	if row.Port > 0 {
		cfg.Database.CouchDB.Port = row.Port
	}
	cfg.Database.CouchDB.User = row.User
	cfg.Database.CouchDB.Password = row.Password
	return nil
}
