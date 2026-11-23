package server_test

import (
	"context"
	"encoding/csv"
	"io"
	"path/filepath"
	"strings"
	"testing"

	simplelib "simplelibrary/config"
	"simplelibrary/database"
	"simplelibrary/models"
	"simplelibrary/services"
)

func TestCSVExportImport(t *testing.T) {
	store := newTestStore(t)

	// Create books for export
	for i := 0; i < 3; i++ {
		book := &models.Book{
			ISBN13:    "978000000" + string(rune('0'+i)),
			Title:     "Export Test Book " + string(rune('A'+i)),
			Authors:   "Author " + string(rune('A'+i)),
			Publisher: "Publisher",
		}
		if err := store.CreateBook(context.Background(), book); err != nil {
			t.Fatalf("CreateBook failed: %v", err)
		}
	}

	csvSvc := services.NewCSVService(store)

	// Export books to CSV
	reader, err := csvSvc.ExportBooks(context.Background())
	if err != nil {
		t.Fatalf("ExportBooks failed: %v", err)
	}

	// Read the CSV data
	var records [][]string
	for {
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("Failed to read CSV record: %v", err)
		}
		records = append(records, record)
	}

	// Should have header + 3 books
	if len(records) != 4 {
		t.Errorf("ExportBooks returned %d records, want 4 (header + 3 books)", len(records))
	}

	// Import books from CSV (into a new store)
	dir := t.TempDir()
	cfg := &simplelib.Config{
		AppEnv: simplelib.AppEnvDevelopment,
		Database: simplelib.DatabaseConfig{
			Type: "sqlite",
			SQLite: simplelib.SQLiteConfig{
				Path: filepath.Join(dir, "import.db"),
			},
		},
	}

	importStore, err := database.NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore for import failed: %v", err)
	}

	if err := importStore.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize for import failed: %v", err)
	}

	importSvc := services.NewCSVService(importStore)

	// Create a CSV reader from the exported records
	var buf strings.Builder
	w := csv.NewWriter(&buf)
	for _, record := range records {
		if err := w.Write(record); err != nil {
			t.Fatalf("Failed to write CSV record: %v", err)
		}
	}
	w.Flush()

	importReader := csv.NewReader(strings.NewReader(buf.String()))

	// Import the CSV data
	result, err := importSvc.ImportBooks(context.Background(), importReader)
	if err != nil {
		t.Fatalf("ImportBooks failed: %v", err)
	}

	if result.Imported != 3 {
		t.Errorf("ImportBooks imported %d books, want 3", result.Imported)
	}

	if len(result.Errors) > 0 {
		t.Errorf("ImportBooks had %d errors, want 0", len(result.Errors))
	}

	// Verify books were imported
	books, err := importStore.ListBooks(context.Background(), database.BookFilter{})
	if err != nil {
		t.Fatalf("ListBooks after import failed: %v", err)
	}

	if len(books) != 3 {
		t.Errorf("ListBooks after import returned %d books, want 3", len(books))
	}
}
