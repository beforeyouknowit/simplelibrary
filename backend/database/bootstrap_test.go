package database_test

import (
	"context"
	"path/filepath"
	"testing"

	simplelib "simplelibrary/config"
	"simplelibrary/database"
	"simplelibrary/models"
)

// bootstrapTestPath returns a temp SQLite path plus a store that has
// Initialize'd on it (dev environment). The store is left open; the test
// closes it before exercising the bootstrap.
func bootstrapTestStore(t *testing.T, path string) database.Store {
	t.Helper()
	store, err := database.NewStore(&simplelib.Config{
		AppEnv: simplelib.AppEnvDevelopment,
		Database: simplelib.DatabaseConfig{
			Type:   "sqlite",
			SQLite: simplelib.SQLiteConfig{Path: path},
		},
	})
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	if err := store.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	return store
}

func freshSQLiteConfig(path string) *simplelib.Config {
	return &simplelib.Config{
		AppEnv: simplelib.AppEnvDevelopment,
		Database: simplelib.DatabaseConfig{
			Type:   "sqlite",
			SQLite: simplelib.SQLiteConfig{Path: path},
			CouchDB: simplelib.CouchDBConfig{
				Host: "localhost",
				Port: 5984,
			},
		},
	}
}

// A persisted couchdb choice switches the engine at boot: env selects
// sqlite, the row points at couchdb → the type flips and the credentials
// are copied over.
func TestBootstrapCouchDBConfig_SwitchesEngineToCouchDB(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lib.db")
	store := bootstrapTestStore(t, path)
	if err := store.SaveCouchDBConfig(context.Background(), &models.CouchDBConfig{
		Type: "couchdb", Host: "db.example", Port: 1234, User: "wiz", Password: "pw",
	}); err != nil {
		t.Fatalf("SaveCouchDBConfig: %v", err)
	}
	store.Close(context.Background())

	cfg := freshSQLiteConfig(path)
	if err := database.BootstrapCouchDBConfig(context.Background(), cfg); err != nil {
		t.Fatalf("BootstrapCouchDBConfig: %v", err)
	}
	if cfg.Database.Type != "couchdb" {
		t.Errorf("Type = %q, want couchdb", cfg.Database.Type)
	}
	if cfg.Database.CouchDB.Host != "db.example" || cfg.Database.CouchDB.Port != 1234 ||
		cfg.Database.CouchDB.User != "wiz" || cfg.Database.CouchDB.Password != "pw" {
		t.Errorf("credentials = %+v, want the row's values", cfg.Database.CouchDB)
	}
}

// An env that explicitly selects couchdb is fully governed by the
// environment: the bootstrap must not merge the row over it.
func TestBootstrapCouchDBConfig_EnvCouchDBUnmerged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lib.db")
	store := bootstrapTestStore(t, path)
	if err := store.SaveCouchDBConfig(context.Background(), &models.CouchDBConfig{
		Type: "couchdb", Host: "db.example", Port: 1234, User: "wiz", Password: "pw",
	}); err != nil {
		t.Fatalf("SaveCouchDBConfig: %v", err)
	}
	store.Close(context.Background())

	cfg := freshSQLiteConfig(path)
	cfg.Database.Type = "couchdb"
	cfg.Database.CouchDB = simplelib.CouchDBConfig{Host: "env.example", Port: 5985, User: "env"}

	if err := database.BootstrapCouchDBConfig(context.Background(), cfg); err != nil {
		t.Fatalf("BootstrapCouchDBConfig: %v", err)
	}
	if cfg.Database.Type != "couchdb" || cfg.Database.CouchDB.Host != "env.example" ||
		cfg.Database.CouchDB.Port != 5985 || cfg.Database.CouchDB.User != "env" ||
		cfg.Database.CouchDB.Password != "" {
		t.Errorf("env-governed config was modified: %+v", cfg.Database)
	}
}

// No saved choice: the environment stands untouched.
func TestBootstrapCouchDBConfig_NoRowNoop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lib.db")
	store := bootstrapTestStore(t, path)
	store.Close(context.Background())

	cfg := freshSQLiteConfig(path)
	if err := database.BootstrapCouchDBConfig(context.Background(), cfg); err != nil {
		t.Fatalf("BootstrapCouchDBConfig: %v", err)
	}
	if cfg.Database.Type != "sqlite" || cfg.Database.CouchDB.Host != "localhost" ||
		cfg.Database.CouchDB.Port != 5984 {
		t.Errorf("config changed with no stored row: %+v", cfg.Database)
	}
}

// An explicit switch-back row (type sqlite) keeps the engine on sqlite.
func TestBootstrapCouchDBConfig_SqliteRowNoop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lib.db")
	store := bootstrapTestStore(t, path)
	if err := store.SaveCouchDBConfig(context.Background(), &models.CouchDBConfig{Type: "sqlite"}); err != nil {
		t.Fatalf("SaveCouchDBConfig: %v", err)
	}
	store.Close(context.Background())

	cfg := freshSQLiteConfig(path)
	if err := database.BootstrapCouchDBConfig(context.Background(), cfg); err != nil {
		t.Fatalf("BootstrapCouchDBConfig: %v", err)
	}
	if cfg.Database.Type != "sqlite" {
		t.Errorf("Type = %q, want sqlite (switch-back row)", cfg.Database.Type)
	}
}
