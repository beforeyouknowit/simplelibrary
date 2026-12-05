package database_test

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	simplelib "simplelibrary/config"
	"simplelibrary/database"
	"simplelibrary/models"
)

// bookColumns returns the books table's column names in order (raw PRAGMA —
// the store exposes no schema-introspection API).
func bookColumns(t *testing.T, path string) []string {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer db.Close()
	rows, err := db.Query(`PRAGMA table_info(books)`)
	if err != nil {
		t.Fatalf("PRAGMA table_info(books): %v", err)
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			t.Fatalf("scan column: %v", err)
		}
		cols = append(cols, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate columns: %v", err)
	}
	return cols
}

// Initialize is environment-aware: a non-development start
// against an EXISTING database is a no-op — it never runs the column-upgrade
// path — while data stays intact and readable.
func TestInitialize_ProductionNeverMigratesExistingDatabase(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "lib.db")

	// 1) development bootstraps the schema and accepts data.
	devStore, err := database.NewStore(&simplelib.Config{
		AppEnv:   simplelib.AppEnvDevelopment,
		Database: simplelib.DatabaseConfig{Type: "sqlite", SQLite: simplelib.SQLiteConfig{Path: path}},
	})
	if err != nil {
		t.Fatalf("NewStore(dev): %v", err)
	}
	if err := devStore.Initialize(context.Background()); err != nil {
		t.Fatalf("dev Initialize: %v", err)
	}
	if err := devStore.CreateBook(context.Background(), &models.Book{
		ISBN13: "9780307887917", Title: "The Da Vinci Code", Authors: "Dan Brown",
	}); err != nil {
		t.Fatalf("CreateBook: %v", err)
	}
	before := bookColumns(t, path)
	devStore.Close(context.Background())

	// 2) production against the same file: Initialize is a no-op.
	prodStore, err := database.NewStore(&simplelib.Config{
		AppEnv:   simplelib.AppEnvProduction,
		Database: simplelib.DatabaseConfig{Type: "sqlite", SQLite: simplelib.SQLiteConfig{Path: path}},
	})
	if err != nil {
		t.Fatalf("NewStore(prod): %v", err)
	}
	defer prodStore.Close(context.Background())

	if err := prodStore.Initialize(context.Background()); err != nil {
		t.Fatalf("prod Initialize must be a no-op, got: %v", err)
	}

	if after := bookColumns(t, path); fmt.Sprint(before) != fmt.Sprint(after) {
		t.Fatalf("production Initialize modified the schema: before=%v after=%v", before, after)
	}
	books, err := prodStore.ListBooks(context.Background(), database.BookFilter{})
	if err != nil {
		t.Fatalf("ListBooks after prod Initialize: %v", err)
	}
	if len(books) != 1 {
		t.Fatalf("data lost after prod Initialize: got %d books, want 1", len(books))
	}
}

// A brand-new database is still bootstrapped in a non-development start, so
// a fresh first-run install works in staging/production.
func TestInitialize_ProductionBootstrapsFreshDatabase(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fresh.db")

	store, err := database.NewStore(&simplelib.Config{
		AppEnv:   simplelib.AppEnvProduction,
		Database: simplelib.DatabaseConfig{Type: "sqlite", SQLite: simplelib.SQLiteConfig{Path: path}},
	})
	if err != nil {
		t.Fatalf("NewStore(prod): %v", err)
	}
	defer store.Close(context.Background())

	if err := store.Initialize(context.Background()); err != nil {
		t.Fatalf("prod Initialize on a fresh file: %v", err)
	}
	if err := store.CreateBook(context.Background(), &models.Book{
		ISBN13: "9780307887917", Title: "The Da Vinci Code", Authors: "Dan Brown",
	}); err != nil {
		t.Fatalf("CreateBook after bootstrap: %v", err)
	}
	books, err := store.ListBooks(context.Background(), database.BookFilter{})
	if err != nil || len(books) != 1 {
		t.Fatalf("bootstrap incomplete: books=%d err=%v, want 1/nil", len(books), err)
	}
}

func newTestStore(t *testing.T) database.Store {
	t.Helper()
	dir := t.TempDir()
	cfg := &simplelib.Config{
		AppEnv: simplelib.AppEnvDevelopment,
		Database: simplelib.DatabaseConfig{
			Type: "sqlite",
			SQLite: simplelib.SQLiteConfig{
				Path: filepath.Join(dir, "test.db"),
			},
		},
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

// TestDestroy_ReseedsConfigRow pins the reset → setup-wizard chain: after a
// full wipe the library_config singleton must exist again with
// setup_complete = false, so a fresh page load can route back to the setup
// wizard. A wiped (missing) config row makes the wizard unreachable: the
// boot gate gets no row to read, and the re-run endpoint fails to clear a
// flag that no longer exists.
func TestDestroy_ReseedsConfigRow(t *testing.T) {
	store := newTestStore(t)
	defer store.Close(context.Background())

	// A configured, completed library — the state a user resets FROM.
	if err := store.SaveLibraryConfig(context.Background(), &models.LibraryConfig{
		LibraryName:   "To Be Wiped",
		Timezone:      "America/Vancouver",
		SetupComplete: true,
	}); err != nil {
		t.Fatalf("SaveLibraryConfig pre-destroy: %v", err)
	}

	if err := store.Destroy(context.Background()); err != nil {
		t.Fatalf("Destroy: %v", err)
	}

	cfg, err := store.GetLibraryConfig(context.Background())
	if err != nil {
		t.Fatalf("config row missing after Destroy: %v", err)
	}
	if cfg.SetupComplete {
		t.Fatalf("setup_complete = true after Destroy, want false (the wizard must re-appear)")
	}
	if cfg.LibraryName != "" || cfg.Timezone != "UTC" {
		t.Fatalf("config not reset to schema defaults after Destroy: name=%q tz=%q", cfg.LibraryName, cfg.Timezone)
	}
}

func TestSQLiteStore_Initialize(t *testing.T) {
	store := newTestStore(t)

	// Verify backend type
	if store.BackendType() != "sqlite" {
		t.Errorf("BackendType = %q, want %q", store.BackendType(), "sqlite")
	}
}

func TestSQLiteStore_BookCRUD(t *testing.T) {
	store := newTestStore(t)

	// Create
	book := &models.Book{
		ISBN13:    "9780000000001",
		Title:     "Test Book",
		Authors:   "Test Author",
		Publisher: "Test Publisher",
		Pages:     300,
		CoverURL:  "https://example.com/cover.jpg",
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}

	if err := store.CreateBook(context.Background(), book); err != nil {
		t.Fatalf("CreateBook failed: %v", err)
	}

	if book.BookUUID == "" {
		t.Error("Book should have a generated UUID after creation")
	}

	// Read by UUID
	retrieved, err := store.GetBookByUUID(context.Background(), book.BookUUID)
	if err != nil {
		t.Fatalf("GetBookByUUID failed: %v", err)
	}
	if retrieved.Title != book.Title {
		t.Errorf("Retrieved title = %q, want %q", retrieved.Title, book.Title)
	}

	// Read by ISBN13
	retrievedByISBN, err := store.GetBookByISBN13(context.Background(), book.ISBN13)
	if err != nil {
		t.Fatalf("GetBookByISBN13 failed: %v", err)
	}
	if retrievedByISBN.Title != book.Title {
		t.Errorf("Retrieved title = %q, want %q", retrievedByISBN.Title, book.Title)
	}

	// Update
	retrieved.Authors = "Updated Author"
	if err := store.UpdateBook(context.Background(), retrieved); err != nil {
		t.Fatalf("UpdateBook failed: %v", err)
	}

	updated, err := store.GetBookByUUID(context.Background(), book.BookUUID)
	if err != nil {
		t.Fatalf("GetBookByUUID after update failed: %v", err)
	}
	if updated.Authors != "Updated Author" {
		t.Errorf("Updated authors = %q, want %q", updated.Authors, "Updated Author")
	}

	// Delete
	if err := store.DeleteBook(context.Background(), book.BookUUID); err != nil {
		t.Fatalf("DeleteBook failed: %v", err)
	}

	if _, err := store.GetBookByUUID(context.Background(), book.BookUUID); err == nil {
		t.Error("GetBookByUUID should fail after deletion")
	}
}

func TestSQLiteStore_ListBooks(t *testing.T) {
	store := newTestStore(t)

	// Create multiple books
	for i := 1; i <= 5; i++ {
		book := &models.Book{
			ISBN13:    "978000000000" + string(rune('0'+i)),
			Title:     "Book " + string(rune('A'+i-1)),
			Authors:   "Author " + string(rune('A'+i-1)),
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
		}
		if err := store.CreateBook(context.Background(), book); err != nil {
			t.Fatalf("CreateBook %d failed: %v", i, err)
		}
	}

	books, err := store.ListBooks(context.Background(), database.BookFilter{})
	if err != nil {
		t.Fatalf("ListBooks failed: %v", err)
	}

	if len(books) != 5 {
		t.Errorf("ListBooks returned %d books, want 5", len(books))
	}
}

func TestSQLiteStore_SearchBooks(t *testing.T) {
	store := newTestStore(t)

	// Create books with different titles/authors
	for _, title := range []string{"The Great Gatsby", "1984", "To Kill a Mockingbird"} {
		book := &models.Book{
			ISBN13:    "978000000" + title[:4],
			Title:     title,
			Authors:   "Author",
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
		}
		if err := store.CreateBook(context.Background(), book); err != nil {
			t.Fatalf("CreateBook failed: %v", err)
		}
	}

	// Search by title
	results, err := store.SearchBooks(context.Background(), database.NewSearchQuery("Great", 0))
	if err != nil {
		t.Fatalf("SearchBooks failed: %v", err)
	}

	if len(results) != 1 {
		t.Errorf("SearchBooks('Great') returned %d results, want 1", len(results))
	} else if results[0].Title != "The Great Gatsby" {
		t.Errorf("SearchBooks('Great') returned %q, want 'The Great Gatsby'", results[0].Title)
	}

	// Search by author
	results, err = store.SearchBooks(context.Background(), database.NewSearchQuery("Author", 0))
	if err != nil {
		t.Fatalf("SearchBooks failed: %v", err)
	}

	if len(results) != 3 {
		t.Errorf("SearchBooks('Author') returned %d results, want 3", len(results))
	}

	// Search with no results
	results, err = store.SearchBooks(context.Background(), database.NewSearchQuery("Nonexistent", 0))
	if err != nil {
		t.Fatalf("SearchBooks failed: %v", err)
	}

	if len(results) != 0 {
		t.Errorf("SearchBooks('Nonexistent') returned %d results, want 0", len(results))
	}
}

// The search joins each book to its container and the container's parent
// shelf, so the container label, the shelf letter (exact match) and the
// shelf description are all searchable — in both spellings the user is
// likely to type (normalization covers case + punctuation).
func TestSQLiteStore_SearchBooks_LocationJoin(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	sh := &models.Shelf{Letter: "B", Description: "White Kallax bookshelf"}
	if err := store.CreateShelf(ctx, sh); err != nil {
		t.Fatalf("CreateShelf: %v", err)
	}
	ct := &models.Container{BelongsToShelf: sh.ShelfUUID, DisplayLabel: "B-2"}
	if err := store.CreateContainer(ctx, ct); err != nil {
		t.Fatalf("CreateContainer: %v", err)
	}

	gibson := &models.Book{ISBN13: "9780060850333", Title: "On Writing",
		Authors: "Stephen King", Publisher: "Doubleday", ReleaseYear: 1999,
		LastLocation: ct.ContainerUUID}
	if err := store.CreateBook(ctx, gibson); err != nil {
		t.Fatalf("CreateBook: %v", err)
	}
	// A book in the Inbox (no home) that must NOT match the location query.
	inbox := &models.Book{ISBN13: "9781234567897", Title: "On Reading",
		Authors: "Someone Else"}
	if err := store.CreateBook(ctx, inbox); err != nil {
		t.Fatalf("CreateBook: %v", err)
	}

	want := func(t *testing.T, q string, n int) []models.Book {
		t.Helper()
		res, err := store.SearchBooks(ctx, database.NewSearchQuery(q, 0))
		if err != nil {
			t.Fatalf("SearchBooks(%q): %v", q, err)
		}
		if len(res) != n {
			t.Fatalf("SearchBooks(%q) returned %d results, want %d: %v",
				q, len(res), n, titlesOf(res))
		}
		return res
	}

	// Container label: both the raw and the punctuation-free spelling.
	for _, q := range []string{"B-2", "b2", "B2"} {
		res := want(t, q, 1)
		if res[0].Title != "On Writing" {
			t.Errorf("SearchBooks(%q) = %q, want 'On Writing'", q, res[0].Title)
		}
	}
	// Shelf letter: exact match only. ('b' also appears in the shelved
	// book's publisher; the other book's fields carry no 'b' at all, so a
	// single-letter token pins to the letter rule here.)
	if res := want(t, "b", 1); res[0].Title != "On Writing" {
		t.Errorf("SearchBooks(\"b\") = %q, want 'On Writing' (letter exact)", res[0].Title)
	}
	if res := want(t, "be", 0); len(res) != 0 {
		t.Errorf("SearchBooks(\"be\") should not match shelf letter 'B' (exact-only rule)")
	}
	// Shelf description.
	if res := want(t, "kallax", 1); res[0].Title != "On Writing" {
		t.Errorf("SearchBooks(\"kallax\") = %q, want 'On Writing' (shelf description)", res[0].Title)
	}
	// Release year: exact and prefix.
	for _, q := range []string{"1999", "199"} {
		res := want(t, q, 1)
		if res[0].Title != "On Writing" {
			t.Errorf("SearchBooks(%q) = %q, want 'On Writing' (year)", q, res[0].Title)
		}
	}
	// Publisher.
	if res := want(t, "doubleday", 1); res[0].Title != "On Writing" {
		t.Errorf("SearchBooks(\"doubleday\") = %q, want 'On Writing' (publisher)", res[0].Title)
	}
	// A token may match a different field per word (author + shelf letter).
	res := want(t, "king d", 1)
	if res[0].Title != "On Writing" {
		t.Errorf("SearchBooks(\"king d\") = %q, want 'On Writing' (multi-token across fields)", res[0].Title)
	}
}

func titlesOf(books []models.Book) []string {
	out := make([]string, len(books))
	for i, b := range books {
		out[i] = b.Title
	}
	return out
}

func TestSQLiteStore_LibraryConfig(t *testing.T) {
	store := newTestStore(t)

	// Get initial config (should return defaults)
	cfg, err := store.GetLibraryConfig(context.Background())
	if err != nil {
		t.Fatalf("GetLibraryConfig failed: %v", err)
	}

	if cfg.LibraryName != "" {
		t.Errorf("Initial LibraryName = %q, want empty", cfg.LibraryName)
	}

	// Save config
	cfg.LibraryName = "My Test Library"
	cfg.Timezone = "America/Vancouver"
	cfg.SortBy = "author"
	cfg.UpdatedAt = time.Now()

	if err := store.SaveLibraryConfig(context.Background(), cfg); err != nil {
		t.Fatalf("SaveLibraryConfig failed: %v", err)
	}

	// Retrieve config
	retrieved, err := store.GetLibraryConfig(context.Background())
	if err != nil {
		t.Fatalf("GetLibraryConfig after save failed: %v", err)
	}

	if retrieved.LibraryName != "My Test Library" {
		t.Errorf("Retrieved LibraryName = %q, want 'My Test Library'", retrieved.LibraryName)
	}

	if retrieved.Timezone != "America/Vancouver" {
		t.Errorf("Retrieved Timezone = %q, want 'America/Vancouver'", retrieved.Timezone)
	}

	if retrieved.SortBy != "author" {
		t.Errorf("Retrieved SortBy = %q, want 'author'", retrieved.SortBy)
	}
}

func TestSQLiteStore_ShelfCRUD(t *testing.T) {
	store := newTestStore(t)

	// Create shelf
	shelf := &models.Shelf{
		Letter:      "A",
		Description: "Test Shelf A",
		GridRows:    4,
		GridColumns: 3,
		FillOrder:   "reading",
	}

	if err := store.CreateShelf(context.Background(), shelf); err != nil {
		t.Fatalf("CreateShelf failed: %v", err)
	}

	if shelf.ShelfUUID == "" {
		t.Error("Shelf should have a generated UUID after creation")
	}

	// Get by UUID
	retrieved, err := store.GetShelfByUUID(context.Background(), shelf.ShelfUUID)
	if err != nil {
		t.Fatalf("GetShelfByUUID failed: %v", err)
	}

	if retrieved.Description != shelf.Description {
		t.Errorf("Retrieved Description = %q, want %q", retrieved.Description, shelf.Description)
	}

	// Canvas presentation fields: the fill colour defaults to the neutral
	// #F5F5F5 for shelves created without an explicit colour.
	if retrieved.FillColour != "#F5F5F5" {
		t.Errorf("default FillColour = %q, want %q", retrieved.FillColour, "#F5F5F5")
	}

	// List shelves
	shelves, err := store.ListShelves(context.Background())
	if err != nil {
		t.Fatalf("ListShelves failed: %v", err)
	}

	if len(shelves) != 1 {
		t.Errorf("ListShelves returned %d shelves, want 1", len(shelves))
	}

	// Update shelf
	retrieved.Description = "Updated Shelf A"
	if err := store.UpdateShelf(context.Background(), retrieved); err != nil {
		t.Fatalf("UpdateShelf failed: %v", err)
	}

	updated, err := store.GetShelfByUUID(context.Background(), shelf.ShelfUUID)
	if err != nil {
		t.Fatalf("GetShelfByUUID after update failed: %v", err)
	}

	if updated.Description != "Updated Shelf A" {
		t.Errorf("Updated Description = %q, want 'Updated Shelf A'", updated.Description)
	}

	// Canvas presentation fields round-trip through an update.
	updated.FillColour = "#123456"
	updated.CanvasX = 100.5
	updated.CanvasY = -50
	if err := store.UpdateShelf(context.Background(), updated); err != nil {
		t.Fatalf("UpdateShelf (canvas fields) failed: %v", err)
	}
	recoloured, err := store.GetShelfByUUID(context.Background(), shelf.ShelfUUID)
	if err != nil {
		t.Fatalf("GetShelfByUUID after colour update failed: %v", err)
	}
	if recoloured.FillColour != "#123456" || recoloured.CanvasX != 100.5 || recoloured.CanvasY != -50 {
		t.Errorf("canvas fields = (%q, %v, %v), want (\"#123456\", 100.5, -50)",
			recoloured.FillColour, recoloured.CanvasX, recoloured.CanvasY)
	}

	// Delete shelf
	if err := store.DeleteShelfByUUID(context.Background(), shelf.ShelfUUID); err != nil {
		t.Fatalf("DeleteShelfByUUID failed: %v", err)
	}

	if _, err := store.GetShelfByUUID(context.Background(), shelf.ShelfUUID); err == nil {
		t.Error("GetShelfByUUID should fail after deletion")
	}
}

func TestSQLiteStore_ContainerCRUD(t *testing.T) {
	store := newTestStore(t)

	// Create a shelf first
	shelf := &models.Shelf{
		Letter: "B",
	}
	if err := store.CreateShelf(context.Background(), shelf); err != nil {
		t.Fatalf("CreateShelf failed: %v", err)
	}

	// Create container
	container := &models.Container{
		BelongsToShelf: shelf.ShelfUUID,
		GridRow:        0,
		GridColumn:     0,
		DisplayLabel:   "B-1",
		Description:    "Top-left container",
	}

	if err := store.CreateContainer(context.Background(), container); err != nil {
		t.Fatalf("CreateContainer failed: %v", err)
	}

	if container.ContainerUUID == "" {
		t.Error("Container should have a generated UUID after creation")
	}

	// Get container by UUID
	retrieved, err := store.GetContainerByUUID(context.Background(), container.ContainerUUID)
	if err != nil {
		t.Fatalf("GetContainerByUUID failed: %v", err)
	}

	if retrieved.DisplayLabel != "B-1" {
		t.Errorf("Retrieved DisplayLabel = %q, want 'B-1'", retrieved.DisplayLabel)
	}

	// List containers
	containers, err := store.ListContainers(context.Background())
	if err != nil {
		t.Fatalf("ListContainers failed: %v", err)
	}

	if len(containers) != 1 {
		t.Errorf("ListContainers returned %d containers, want 1", len(containers))
	}

	// Delete container
	if err := store.DeleteContainerByUUID(context.Background(), container.ContainerUUID); err != nil {
		t.Fatalf("DeleteContainerByUUID failed: %v", err)
	}

	if _, err := store.GetContainerByUUID(context.Background(), container.ContainerUUID); err == nil {
		t.Error("GetContainerByUUID should fail after deletion")
	}
}

func TestSQLiteStore_LEDMappingCRUD(t *testing.T) {
	store := newTestStore(t)

	// Create shelf and container first
	shelf := &models.Shelf{Letter: "C"}
	if err := store.CreateShelf(context.Background(), shelf); err != nil {
		t.Fatalf("CreateShelf failed: %v", err)
	}

	container := &models.Container{
		BelongsToShelf: shelf.ShelfUUID,
		DisplayLabel:   "C-1",
	}
	if err := store.CreateContainer(context.Background(), container); err != nil {
		t.Fatalf("CreateContainer failed: %v", err)
	}

	// Create LED mapping
	mapping := &models.LEDMapping{
		BelongsToContainer: container.ContainerUUID,
		PixelStart:         0,
		PixelEnd:           29,
		Layout:             models.LayoutHorizontalLTR,
		OrderIndex:         0,
		PixelPitchMM:       10,
		StripWidthMM:       12,
		StripHeightMM:      3,
		StripLengthMM:      300,
		MountOffsetX:       5,
		MountOffsetY:       1,
	}

	if err := store.CreateLEDMapping(context.Background(), mapping); err != nil {
		t.Fatalf("CreateLEDMapping failed: %v", err)
	}

	if mapping.MappingUUID == "" {
		t.Error("LEDMapping should have a generated UUID after creation")
	}

	// Get mapping by UUID
	retrieved, err := store.GetLEDMappingByUUID(context.Background(), mapping.MappingUUID)
	if err != nil {
		t.Fatalf("GetLEDMappingByUUID failed: %v", err)
	}

	if retrieved.PixelStart != 0 || retrieved.PixelEnd != 29 {
		t.Errorf("Retrieved pixel range = %d-%d, want 0-29", retrieved.PixelStart, retrieved.PixelEnd)
	}

	if retrieved.StripWidthMM != 12 || retrieved.StripHeightMM != 3 || retrieved.StripLengthMM != 300 || retrieved.PixelPitchMM != 10 {
		t.Errorf("Retrieved physical dims w/h/len/pitch = %v/%v/%v/%v, want 12/3/300/10",
			retrieved.StripWidthMM, retrieved.StripHeightMM, retrieved.StripLengthMM, retrieved.PixelPitchMM)
	}

	if err := store.UpdateLEDMapping(context.Background(), retrieved); err != nil {
		t.Fatalf("UpdateLEDMapping failed: %v", err)
	}
	retrieved.StripLengthMM = 280.4
	if err := store.UpdateLEDMapping(context.Background(), retrieved); err != nil {
		t.Fatalf("UpdateLEDMapping (length) failed: %v", err)
	}
	reup, err := store.GetLEDMappingByUUID(context.Background(), mapping.MappingUUID)
	if err != nil {
		t.Fatalf("GetLEDMappingByUUID after update: %v", err)
	}
	if reup.StripLengthMM != 280.4 {
		t.Errorf("StripLengthMM after update = %v, want 280.4", reup.StripLengthMM)
	}

	// List mappings by container
	mappings, err := store.ListLEDMappingsByContainer(context.Background(), container.ContainerUUID)
	if err != nil {
		t.Fatalf("ListLEDMappingsByContainer failed: %v", err)
	}

	if len(mappings) != 1 {
		t.Errorf("ListLEDMappingsByContainer returned %d mappings, want 1", len(mappings))
	}

	// Delete mapping
	if err := store.DeleteLEDMappingByUUID(context.Background(), mapping.MappingUUID); err != nil {
		t.Fatalf("DeleteLEDMappingByUUID failed: %v", err)
	}

	if _, err := store.GetLEDMappingByUUID(context.Background(), mapping.MappingUUID); err == nil {
		t.Error("GetLEDMappingByUUID should fail after deletion")
	}
}

func TestSQLiteStore_LEDControllerCRUD(t *testing.T) {
	store := newTestStore(t)

	// Create controller
	ctrl := &models.LEDController{
		Name:           "wled-livingroom",
		AvahiName:      "wled-livingroom.local",
		LANURL:         "http://192.0.2.100",
		ControllerType: models.LEDControllerWLED,
		ConnectionType: "websocket",
		PixelCount:     300,
		EffectTable:    []string{"Solid", "Rainbow", "Running"},
	}

	if err := store.CreateLEDController(context.Background(), ctrl); err != nil {
		t.Fatalf("CreateLEDController failed: %v", err)
	}

	if ctrl.ControllerUUID == "" {
		t.Error("LEDController should have a generated UUID after creation")
	}

	// List controllers
	controllers, err := store.ListLEDControllers(context.Background())
	if err != nil {
		t.Fatalf("ListLEDControllers failed: %v", err)
	}

	if len(controllers) != 1 {
		t.Fatalf("ListLEDControllers returned %d controllers, want 1", len(controllers))
	}

	if controllers[0].Name != "wled-livingroom" {
		t.Errorf("Controller name = %q, want 'wled-livingroom'", controllers[0].Name)
	}

	// Update controller
	ctrl.Connected = true
	if err := store.UpdateLEDController(context.Background(), ctrl); err != nil {
		t.Fatalf("UpdateLEDController failed: %v", err)
	}

	updated, err := store.GetLEDControllerByUUID(context.Background(), ctrl.ControllerUUID)
	if err != nil {
		t.Fatalf("GetLEDControllerByUUID failed: %v", err)
	}

	if !updated.Connected {
		t.Error("Updated Connected = false, want true")
	}

	// The effect table column round-trips (the JSON cell degrades to empty,
	// never a failing row, when the value is missing or corrupt).
	if len(updated.EffectTable) != 3 || updated.EffectTable[2] != "Running" {
		t.Errorf("Updated EffectTable = %v, want the 3-entry table", updated.EffectTable)
	}
}

// TestSQLiteStore_LEDControllerDelete — abandoning a controller removes the
// row and orphans nothing: every mapping it drives goes with it.
func TestSQLiteStore_LEDControllerDelete(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	ctrl := &models.LEDController{
		Name:           "wled-to-abandon",
		AvahiName:      "wled-to-abandon.local",
		LANURL:         "http://192.0.2.101",
		ControllerType: models.LEDControllerWLED,
		ConnectionType: "websocket",
	}
	if err := store.CreateLEDController(ctx, ctrl); err != nil {
		t.Fatalf("CreateLEDController: %v", err)
	}

	mappings := 0
	for _, c := range []string{"container-a", "container-b"} {
		m := &models.LEDMapping{
			BelongsToContainer: c,
			ControllerUUID:     ctrl.ControllerUUID,
			PixelStart:         0,
			PixelEnd:           9,
			Layout:             "horizontal",
		}
		if err := store.CreateLEDMapping(ctx, m); err != nil {
			t.Fatalf("CreateLEDMapping: %v", err)
		}
		mappings++
	}

	removed, err := store.DeleteLEDMappingsByController(ctx, ctrl.ControllerUUID)
	if err != nil {
		t.Fatalf("DeleteLEDMappingsByController: %v", err)
	}
	if removed != mappings {
		t.Errorf("removed = %d, want %d", removed, mappings)
	}
	if err := store.DeleteLEDController(ctx, ctrl.ControllerUUID); err != nil {
		t.Fatalf("DeleteLEDController: %v", err)
	}

	if _, err := store.GetLEDControllerByUUID(ctx, ctrl.ControllerUUID); err == nil {
		t.Error("controller still readable after delete")
	}
	left, err := store.ListLEDMappings(ctx)
	if err != nil {
		t.Fatalf("ListLEDMappings: %v", err)
	}
	for _, m := range left {
		if m.ControllerUUID == ctrl.ControllerUUID {
			t.Errorf("mapping %s for the deleted controller survived", m.MappingUUID)
		}
	}

	// Deleting an unknown controller is a clean no-op error-free path.
	if err := store.DeleteLEDController(ctx, "no-such-controller"); err != nil {
		t.Errorf("DeleteLEDController(unknown) = %v, want nil", err)
	}
	if n, err := store.DeleteLEDMappingsByController(ctx, "no-such-controller"); err != nil || n != 0 {
		t.Errorf("DeleteLEDMappingsByController(unknown) = (%d, %v), want (0, nil)", n, err)
	}
}

func TestSQLiteStore_LibraryStats(t *testing.T) {
	store := newTestStore(t)

	// Create books with different statuses. All are located, so none are
	// awaiting attention (InboxCount stays 0).
	for i := 0; i < 5; i++ {
		book := &models.Book{
			ISBN13:       "978000000" + string(rune('0'+i)),
			Title:        "Book " + string(rune('A'+i)),
			IsCheckedIn:  i < 3, // First 3 checked in, last 2 checked out
			LastLocation: "A-1",
			CreatedAt:    time.Now(),
			UpdatedAt:    time.Now(),
		}
		if err := store.CreateBook(context.Background(), book); err != nil {
			t.Fatalf("CreateBook %d failed: %v", i, err)
		}
	}

	stats, err := store.GetLibraryStats(context.Background())
	if err != nil {
		t.Fatalf("GetLibraryStats failed: %v", err)
	}

	if stats.TotalBooks != 5 {
		t.Errorf("TotalBooks = %d, want 5", stats.TotalBooks)
	}

	if stats.CheckedIn != 3 {
		t.Errorf("CheckedIn = %d, want 3", stats.CheckedIn)
	}

	if stats.CheckedOut != 2 {
		t.Errorf("CheckedOut = %d, want 2", stats.CheckedOut)
	}

	if stats.InboxCount != 0 {
		t.Errorf("InboxCount = %d, want 0", stats.InboxCount)
	}

	if stats.TotalShelves != 0 {
		t.Errorf("TotalShelves = %d, want 0", stats.TotalShelves)
	}

	if stats.TotalContainers != 0 {
		t.Errorf("TotalContainers = %d, want 0", stats.TotalContainers)
	}

	// A located book losing its location + flagged awaiting-shelving (or
	// marked missing) must show up in InboxCount.
	books, err := store.ListBooks(context.Background(), database.BookFilter{})
	if err != nil || len(books) != 5 {
		t.Fatalf("ListBooks returned %d books (err=%v), want 5", len(books), err)
	}
	books[0].LastLocation = ""
	books[0].NeedsPlacement = true
	if err := store.UpdateBook(context.Background(), &books[0]); err != nil {
		t.Fatalf("UpdateBook failed: %v", err)
	}
	books[1].IsMissing = true
	if err := store.UpdateBook(context.Background(), &books[1]); err != nil {
		t.Fatalf("UpdateBook failed: %v", err)
	}

	stats, err = store.GetLibraryStats(context.Background())
	if err != nil {
		t.Fatalf("GetLibraryStats failed: %v", err)
	}
	if stats.InboxCount != 2 {
		t.Errorf("InboxCount = %d, want 2 (one no-location, one missing)", stats.InboxCount)
	}
}

func TestSQLiteStore_Transactions(t *testing.T) {
	store := newTestStore(t)

	// Create a book first
	book := &models.Book{
		ISBN13:    "9780000000030",
		Title:     "Transaction Test Book",
		CreatedAt: time.Now(),
	}

	if err := store.CreateBook(context.Background(), book); err != nil {
		t.Fatalf("CreateBook failed: %v", err)
	}

	// Create transaction
	tx := &models.BookTransaction{
		BookUUID:  book.BookUUID,
		Type:      "checkout",
		User:      "testuser",
		Timestamp: time.Now(),
	}

	if err := store.CreateTransaction(context.Background(), tx); err != nil {
		t.Fatalf("CreateTransaction failed: %v", err)
	}

	if tx.TransactionUUID == "" {
		t.Error("Transaction should have a generated UUID after creation")
	}

	// List transactions for book
	txs, err := store.GetTransactionsByBook(context.Background(), book.BookUUID)
	if err != nil {
		t.Fatalf("GetTransactionsByBook failed: %v", err)
	}

	if len(txs) != 1 {
		t.Errorf("GetTransactionsByBook returned %d transactions, want 1", len(txs))
	}

	if txs[0].Type != "checkout" {
		t.Errorf("Transaction type = %q, want 'checkout'", txs[0].Type)
	}
}

func TestSQLiteStore_SystemLogs(t *testing.T) {
	store := newTestStore(t)

	// Create system log entry
	logEntry := &models.SystemLog{
		Type:      "alert",
		Notes:     "Test alert message",
		Timestamp: time.Now(),
	}

	if err := store.CreateSystemLog(context.Background(), logEntry); err != nil {
		t.Fatalf("CreateSystemLog failed: %v", err)
	}

	if logEntry.LogUUID == "" {
		t.Error("SystemLog should have a generated UUID after creation")
	}

	// System logs don't have a list method in the interface, but we can verify creation worked
	// by checking that no error was returned during creation
}

func TestSQLiteStore_ConcurrentAccess(t *testing.T) {
	store := newTestStore(t)

	// Create multiple books concurrently
	done := make(chan bool, 10)
	for i := 0; i < 10; i++ {
		go func(i int) {
			defer func() { done <- true }()

			book := &models.Book{
				ISBN13:    "978000000" + string(rune('0'+i)),
				Title:     "Concurrent Book " + string(rune('A'+i)),
				CreatedAt: time.Now(),
			}

			if err := store.CreateBook(context.Background(), book); err != nil {
				t.Errorf("Concurrent CreateBook %d failed: %v", i, err)
			}
		}(i)
	}

	// Wait for all goroutines to complete
	for i := 0; i < 10; i++ {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("Concurrent access timed out")
		}
	}

	// Verify all books were created
	books, err := store.ListBooks(context.Background(), database.BookFilter{})
	if err != nil {
		t.Fatalf("ListBooks failed: %v", err)
	}

	if len(books) != 10 {
		t.Errorf("ListBooks returned %d books, want 10", len(books))
	}
}

func TestSQLiteStore_SpineColour(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	book := &models.Book{
		ISBN13:    "9780000000030",
		Title:     "Spine Colour Book",
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	if err := store.CreateBook(ctx, book); err != nil {
		t.Fatalf("CreateBook failed: %v", err)
	}

	before, err := store.GetBookByUUID(ctx, book.BookUUID)
	if err != nil {
		t.Fatalf("GetBookByUUID failed: %v", err)
	}
	if before.SpineColour != "" {
		t.Errorf("fresh book spine_colour = %q, want empty", before.SpineColour)
	}

	if err := store.UpdateBookSpineColour(ctx, book.BookUUID, "#a1b2c3"); err != nil {
		t.Fatalf("UpdateBookSpineColour failed: %v", err)
	}

	after, err := store.GetBookByUUID(ctx, book.BookUUID)
	if err != nil {
		t.Fatalf("GetBookByUUID after update failed: %v", err)
	}
	if after.SpineColour != "#a1b2c3" {
		t.Errorf("spine_colour = %q, want %q", after.SpineColour, "#a1b2c3")
	}
	if !before.UpdatedAt.Equal(after.UpdatedAt) {
		t.Errorf("updated_at changed after UpdateBookSpineColour: %v -> %v", before.UpdatedAt, after.UpdatedAt)
	}

	// A regular UpdateBook must not wipe the server-managed spine colour.
	after.Title = "Renamed"
	if err := store.UpdateBook(ctx, after); err != nil {
		t.Fatalf("UpdateBook failed: %v", err)
	}
	re, err := store.GetBookByUUID(ctx, book.BookUUID)
	if err != nil {
		t.Fatalf("GetBookByUUID after UpdateBook failed: %v", err)
	}
	if re.SpineColour != "#a1b2c3" {
		t.Errorf("spine_colour after UpdateBook = %q, want %q (must survive)", re.SpineColour, "#a1b2c3")
	}
}

func TestSQLiteStore_WLEDSettings(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	// A fresh database is seeded with the default singleton row.
	got, err := store.GetWLEDSettings(ctx)
	if err != nil {
		t.Fatalf("GetWLEDSettings failed: %v", err)
	}
	if got == nil {
		t.Fatal("expected a seeded wled_settings row, got nil")
	}
	if got.ID != 1 {
		t.Errorf("ID = %d, want 1", got.ID)
	}
	if got.GlobalBrightness != models.DefaultWLEDBrightness {
		t.Errorf("GlobalBrightness = %d, want %d", got.GlobalBrightness, models.DefaultWLEDBrightness)
	}
	if got.HighlightColorLocate != models.DefaultWLEDColorLocate {
		t.Errorf("HighlightColorLocate = %q, want %q", got.HighlightColorLocate, models.DefaultWLEDColorLocate)
	}
	if got.HighlightColorReturn != models.DefaultWLEDColorReturn {
		t.Errorf("HighlightColorReturn = %q, want %q", got.HighlightColorReturn, models.DefaultWLEDColorReturn)
	}
	if got.HighlightDuration != models.DefaultWLEDHighlightDuration {
		t.Errorf("HighlightDuration = %d, want %d", got.HighlightDuration, models.DefaultWLEDHighlightDuration)
	}
	if got.StatusColorMissing != models.DefaultWLEDStatusMissing {
		t.Errorf("StatusColorMissing = %q, want %q", got.StatusColorMissing, models.DefaultWLEDStatusMissing)
	}
	if got.StatusColorOverride != models.DefaultWLEDStatusOverride {
		t.Errorf("StatusColorOverride = %q, want %q", got.StatusColorOverride, models.DefaultWLEDStatusOverride)
	}

	// Save round-trips every field and keeps the singleton at id = 1.
	got.HighlightColorLocate = "#112233"
	got.StatusColorMissing = "#445566"
	got.StatusColorOverride = "#778899"
	got.GlobalBrightness = 200
	got.HighlightDuration = 25
	if err := store.SaveWLEDSettings(ctx, got); err != nil {
		t.Fatalf("SaveWLEDSettings failed: %v", err)
	}

	again, err := store.GetWLEDSettings(ctx)
	if err != nil {
		t.Fatalf("GetWLEDSettings after save failed: %v", err)
	}
	if again.ID != 1 {
		t.Errorf("ID after save = %d, want 1 (singleton)", again.ID)
	}
	if again.HighlightColorLocate != "#112233" {
		t.Errorf("HighlightColorLocate = %q, want #112233", again.HighlightColorLocate)
	}
	if again.StatusColorMissing != "#445566" {
		t.Errorf("StatusColorMissing = %q, want #445566", again.StatusColorMissing)
	}
	if again.StatusColorOverride != "#778899" {
		t.Errorf("StatusColorOverride = %q, want #778899", again.StatusColorOverride)
	}
	if again.GlobalBrightness != 200 {
		t.Errorf("GlobalBrightness = %d, want 200", again.GlobalBrightness)
	}
	if again.HighlightDuration != 25 {
		t.Errorf("HighlightDuration = %d, want 25", again.HighlightDuration)
	}

	// The nullable mDNS flag round-trips all three states: true, false, and
	// NULL (never chosen — the env var governs).
	off := false
	on := true
	for _, want := range []*bool{&on, &off, nil} {
		again.MDNSEnabled = want
		if err := store.SaveWLEDSettings(ctx, again); err != nil {
			t.Fatalf("SaveWLEDSettings (mdns) failed: %v", err)
		}
		got, err := store.GetWLEDSettings(ctx)
		if err != nil {
			t.Fatalf("GetWLEDSettings (mdns) failed: %v", err)
		}
		if want == nil {
			if got.MDNSEnabled != nil {
				t.Errorf("MDNSEnabled = %v, want nil (NULL)", *got.MDNSEnabled)
			}
		} else if got.MDNSEnabled == nil || *got.MDNSEnabled != *want {
			t.Errorf("MDNSEnabled = %v, want %v", got.MDNSEnabled, *want)
		}
	}
}

// hasColumn reports whether table has the named column (test-only schema probe).
func hasColumn(t *testing.T, db *sql.DB, table, column string) bool {
	t.Helper()
	rows, err := db.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		t.Fatalf("table_info %s: %v", table, err)
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var def sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &def, &pk); err != nil {
			t.Fatalf("scan table_info %s: %v", table, err)
		}
		if name == column {
			return true
		}
	}
	return false
}

// TestSQLiteStore_MigrateLegacyDatabase builds a database modeled on a
// pre-current-schema v1 file (tables present, none of the migrated columns
// present, no wled_settings) and verifies Initialize upgrades it in place:
// every migrated column is added, existing data survives, the wled_settings
// singleton is seeded, and a second Initialize is a clean no-op.
func TestSQLiteStore_MigrateLegacyDatabase(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "legacy.db")

	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open legacy db: %v", err)
	}
	// Each table is the current schema minus the columns that
	// schemaMigrations adds — the worst-case legacy shape the upgrade path
	// must handle. Core identity/index columns are present, as in real files.
	legacySchema := []string{
		`CREATE TABLE books (book_uuid TEXT PRIMARY KEY, isbn13 TEXT NOT NULL, asin TEXT DEFAULT '', asin_store TEXT DEFAULT '', title TEXT NOT NULL DEFAULT '', authors TEXT NOT NULL DEFAULT '', edition TEXT DEFAULT '', publisher TEXT DEFAULT '', publisher_country TEXT DEFAULT '', language TEXT DEFAULT '', pages INTEGER DEFAULT 0, spine_depth REAL NOT NULL DEFAULT 0.0, spine_length REAL NOT NULL DEFAULT 0.0, spine_width REAL NOT NULL DEFAULT 0.0, is_checked_in INTEGER NOT NULL DEFAULT 1, is_missing INTEGER NOT NULL DEFAULT 0, last_location TEXT DEFAULT '', cover_url TEXT DEFAULT '', created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
		`CREATE TABLE shelves (shelf_uuid TEXT PRIMARY KEY, letter TEXT NOT NULL DEFAULT 'A', description TEXT DEFAULT '', width REAL DEFAULT 0.0, height REAL DEFAULT 0.0, depth REAL DEFAULT 0.0, ignored INTEGER NOT NULL DEFAULT 0, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
		`CREATE TABLE containers (container_uuid TEXT PRIMARY KEY, belongs_to_shelf TEXT NOT NULL DEFAULT '', grid_row INTEGER NOT NULL DEFAULT 0, grid_column INTEGER NOT NULL DEFAULT 0, display_label TEXT NOT NULL DEFAULT '', description TEXT DEFAULT '', width REAL DEFAULT 0.0, height REAL DEFAULT 0.0, depth REAL DEFAULT 0.0, diagonal_edge TEXT DEFAULT '', ignored INTEGER NOT NULL DEFAULT 0, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
		`CREATE TABLE led_mappings (mapping_uuid TEXT PRIMARY KEY, belongs_to_container TEXT NOT NULL DEFAULT '', controller_uuid TEXT NOT NULL DEFAULT '', pixel_start INTEGER NOT NULL DEFAULT 0, pixel_end INTEGER NOT NULL DEFAULT 0, layout TEXT NOT NULL DEFAULT 'horizontal-lefttoright', order_index INTEGER NOT NULL DEFAULT 0, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
		`CREATE TABLE led_controllers (controller_uuid TEXT PRIMARY KEY, name TEXT DEFAULT '', avahi_name TEXT DEFAULT '', lan_url TEXT DEFAULT '', connection_type TEXT NOT NULL DEFAULT 'websocket', connected INTEGER NOT NULL DEFAULT 0, pixel_count INTEGER DEFAULT 0, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
		`CREATE TABLE library_config (id INTEGER PRIMARY KEY AUTOINCREMENT, library_name TEXT NOT NULL DEFAULT '', timezone TEXT NOT NULL DEFAULT 'UTC', setup_complete INTEGER NOT NULL DEFAULT 0, sort_by TEXT NOT NULL DEFAULT 'none', database_type TEXT NOT NULL DEFAULT 'sqlite', updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
	}
	for _, stmt := range legacySchema {
		if _, err := db.Exec(stmt); err != nil {
			db.Close()
			t.Fatalf("legacy schema %q: %v", stmt, err)
		}
	}
	if _, err := db.Exec(`INSERT INTO books (book_uuid, isbn13, title) VALUES ('legacy-1', '9780000000099', 'Legacy Book')`); err != nil {
		t.Fatalf("seed books: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO library_config (id, library_name) VALUES (1, 'Legacy Library')`); err != nil {
		t.Fatalf("seed library_config: %v", err)
	}
	db.Close()

	cfg := &simplelib.Config{
		AppEnv: simplelib.AppEnvDevelopment,
		Database: simplelib.DatabaseConfig{
			Type:   "sqlite",
			SQLite: simplelib.SQLiteConfig{Path: path},
		},
	}
	store, err := database.NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	if err := store.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize on legacy db: %v", err)
	}

	// Reopen the file directly to inspect the upgraded schema.
	db, err = sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("reopen migrated db: %v", err)
	}
	defer db.Close()

	migrated := [][2]string{
		{"books", "release_year"}, {"books", "spine_colour"}, {"books", "fit_override"}, {"books", "needs_placement"},
		{"led_mappings", "pixel_pitch_mm"}, {"led_mappings", "strip_width_mm"}, {"led_mappings", "strip_height_mm"},
		{"led_mappings", "mount_offset_x"}, {"led_mappings", "mount_offset_y"}, {"led_mappings", "position"},
		{"shelves", "image_url"}, {"shelves", "grid_rows"}, {"shelves", "grid_columns"}, {"shelves", "fill_order"},
		{"shelves", "container_width"}, {"shelves", "container_height"}, {"shelves", "container_depth"},
		{"containers", "canvas_x"}, {"containers", "canvas_y"}, {"containers", "canvas_w"}, {"containers", "canvas_h"},
		{"containers", "adjusted_width_mm"}, {"containers", "adjusted_height_mm"}, {"containers", "adjusted_x_mm"}, {"containers", "adjusted_y_mm"},
		{"led_controllers", "controller_type"},
		{"led_mappings", "output"},
		{"led_mappings", "strip_length_mm"},
		{"led_controllers", "configured"},
		{"led_controllers", "confirmed_outputs"},
		{"library_config", "fit_clearance_threshold_pct"}, {"library_config", "overflow_removal_mode"}, {"library_config", "checkin_auto_navigate"},
		{"shelves", "fill_colour"}, {"shelves", "canvas_x"}, {"shelves", "canvas_y"},
		{"library_config", "spine_display"},
	}
	for _, tc := range migrated {
		if !hasColumn(t, db, tc[0], tc[1]) {
			t.Errorf("column %s.%s not added by migration", tc[0], tc[1])
		}
	}

	// Existing data must survive the upgrade.
	var title, name string
	if err := db.QueryRow(`SELECT title FROM books WHERE book_uuid = 'legacy-1'`).Scan(&title); err != nil {
		t.Fatalf("read seeded book: %v", err)
	}
	if title != "Legacy Book" {
		t.Errorf("book title = %q, want %q", title, "Legacy Book")
	}
	if err := db.QueryRow(`SELECT library_name FROM library_config WHERE id = 1`).Scan(&name); err != nil {
		t.Fatalf("read seeded config: %v", err)
	}
	if name != "Legacy Library" {
		t.Errorf("library_name = %q, want %q", name, "Legacy Library")
	}

	// The wled_settings singleton is created and seeded on old databases.
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM wled_settings WHERE id = 1`).Scan(&count); err != nil {
		t.Fatalf("query wled_settings: %v", err)
	}
	if count != 1 {
		t.Errorf("wled_settings seed rows = %d, want 1", count)
	}

	// Re-running Initialize on the fully migrated database must be a no-op.
	if err := store.Initialize(context.Background()); err != nil {
		t.Errorf("second Initialize: %v", err)
	}
}

// TestSQLiteStore_ShelfTabOrderRoundTrip — the shelf-tab sequence field
// survives create, get, update, and list.
func TestSQLiteStore_ShelfTabOrderRoundTrip(t *testing.T) {
	store := newTestStore(t)

	sh := &models.Shelf{Letter: "T", Description: "Tab order shelf", TabOrder: 5}
	if err := store.CreateShelf(context.Background(), sh); err != nil {
		t.Fatalf("CreateShelf: %v", err)
	}

	got, err := store.GetShelfByUUID(context.Background(), sh.ShelfUUID)
	if err != nil {
		t.Fatalf("GetShelfByUUID: %v", err)
	}
	if got.TabOrder != 5 {
		t.Errorf("TabOrder after create/get = %d, want 5", got.TabOrder)
	}

	got.TabOrder = 9
	if err := store.UpdateShelf(context.Background(), got); err != nil {
		t.Fatalf("UpdateShelf: %v", err)
	}
	updated, err := store.GetShelfByUUID(context.Background(), sh.ShelfUUID)
	if err != nil {
		t.Fatalf("GetShelfByUUID after update: %v", err)
	}
	if updated.TabOrder != 9 {
		t.Errorf("TabOrder after update = %d, want 9", updated.TabOrder)
	}

	listed, err := store.ListShelves(context.Background())
	if err != nil {
		t.Fatalf("ListShelves: %v", err)
	}
	if len(listed) != 1 {
		t.Fatalf("ListShelves = %d rows, want 1", len(listed))
	}
	if listed[0].TabOrder != 9 {
		t.Errorf("ListShelves tab_order = %d, want 9", listed[0].TabOrder)
	}
}

// The couchdb_config singleton is never seeded: a freshly bootstrapped
// database reports (nil, nil) until the setup wizard makes a choice, and
// every field round-trips through a save (the singleton stays at id = 1).
func TestSQLiteStore_CouchDBConfig(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	defer store.Close(ctx)

	got, err := store.GetCouchDBConfig(ctx)
	if err != nil {
		t.Fatalf("GetCouchDBConfig (absent) failed: %v", err)
	}
	if got != nil {
		t.Fatalf("GetCouchDBConfig (absent) = %+v, want nil (never seeded)", got)
	}

	if err := store.SaveCouchDBConfig(ctx, &models.CouchDBConfig{
		Type: "couchdb", Host: "192.0.2.5", Port: 5985, User: "admin", Password: "secret",
	}); err != nil {
		t.Fatalf("SaveCouchDBConfig failed: %v", err)
	}
	got, err = store.GetCouchDBConfig(ctx)
	if err != nil {
		t.Fatalf("GetCouchDBConfig after save failed: %v", err)
	}
	if got == nil {
		t.Fatal("row vanished after save")
	}
	if got.ID != 1 {
		t.Errorf("ID = %d, want 1 (singleton)", got.ID)
	}
	if got.Type != "couchdb" || got.Host != "192.0.2.5" || got.Port != 5985 ||
		got.User != "admin" || got.Password != "secret" {
		t.Errorf("round-trip mismatch: %+v", got)
	}

	// Switch-back: type sqlite with the credentials nulled.
	got.Type = "sqlite"
	got.Host, got.Port, got.User, got.Password = "", 0, "", ""
	if err := store.SaveCouchDBConfig(ctx, got); err != nil {
		t.Fatalf("SaveCouchDBConfig (switch-back) failed: %v", err)
	}
	again, err := store.GetCouchDBConfig(ctx)
	if err != nil {
		t.Fatalf("GetCouchDBConfig after switch-back failed: %v", err)
	}
	if again == nil {
		t.Fatal("row vanished after switch-back save")
	}
	if again.ID != 1 || again.Type != "sqlite" || again.Host != "" ||
		again.Port != 0 || again.User != "" || again.Password != "" {
		t.Errorf("switch-back mismatch: %+v", again)
	}
}

// A database file from before the couchdb_config table existed (a
// non-development boot never auto-migrates an existing file) must be
// treated as "no choice yet" — (nil, nil), not an error.
func TestSQLiteStore_CouchDBConfigMissingTable(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "old.db")

	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	if _, err := raw.Exec(`CREATE TABLE books (book_uuid TEXT PRIMARY KEY)`); err != nil {
		t.Fatalf("seed a table: %v", err)
	}
	raw.Close()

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
	defer store.Close(context.Background())
	// Deliberately no Initialize — a non-dev boot would not migrate.

	got, err := store.GetCouchDBConfig(context.Background())
	if err != nil {
		t.Fatalf("GetCouchDBConfig on a missing table = %v, want (nil, nil)", err)
	}
	if got != nil {
		t.Fatalf("GetCouchDBConfig on a missing table = %+v, want nil", got)
	}
}
