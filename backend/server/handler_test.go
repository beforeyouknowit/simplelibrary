package server_test

import (
	"context"
	"path/filepath"
	"testing"

	simplelib "simplelibrary/config"
	"simplelibrary/database"
)

// newTestStore is the shared in-memory (temp-dir) SQLite store used by the
// domain test files (handlers_*_test.go).
func newTestStore(t *testing.T) database.Store {
	t.Helper()
	dir := t.TempDir()
	cfg := &simplelib.Config{
		Database: simplelib.DatabaseConfig{
			Type: "sqlite",
			SQLite: simplelib.SQLiteConfig{
				Path: filepath.Join(dir, "test.db"),
			},
		},
		AppEnv: simplelib.AppEnvDevelopment,
	}

	store, err := database.NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}

	if err := store.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	return store
}
