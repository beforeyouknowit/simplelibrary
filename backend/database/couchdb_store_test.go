package database_test

// Parity suite for the CouchDB store, mirroring the SQLite suite
// (sqlite_store_test.go) test-for-test. The CouchDB store is the higher-risk
// backend — it was the one that could never be exercised before — so the
// contract is defined here and asserted against a live server.
//
// Target: the local development CouchDB container by default, overridable
// with COUCHDB_TEST_HOST / COUCHDB_TEST_PORT / COUCHDB_TEST_USER /
// COUCHDB_TEST_PASS. When no CouchDB is reachable every test skips, so
// `go test ./...` stays green on machines without the dev container.
//
// Isolation: each test takes a clean slate — the store hardcodes its
// sl_* database names, and the dev container is a scratch store, so
// Destroy() + Initialize() between tests is the isolation boundary.
//
// Not mirrored: TestSQLiteStore_MigrateLegacyDatabase. SQLite's store has a
// column-upgrade migration path; the doc-based CouchDB store is
// schemaless and has no equivalent (its "never rewrite an existing store"
// contract is covered by TestCouchDBStore_InitializeIdempotent).

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	simplelib "simplelibrary/config"
	"simplelibrary/database"
	"simplelibrary/models"
)

func testEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// newCouchDBTestStore returns a store pointed at the test CouchDB with a
// clean slate (all sl_* databases dropped and re-bootstrapped). Skips when
// the target is unreachable.
func newCouchDBTestStore(t *testing.T) database.Store {
	t.Helper()
	ctx := context.Background()

	cfg := &simplelib.Config{
		AppEnv: simplelib.AppEnvDevelopment,
		Database: simplelib.DatabaseConfig{
			Type: "couchdb",
			CouchDB: simplelib.CouchDBConfig{
				Host:     testEnv("COUCHDB_TEST_HOST", "localhost"),
				Port:     mustInt(testEnv("COUCHDB_TEST_PORT", "5984")),
				User:     testEnv("COUCHDB_TEST_USER", "admin"),
				Password: testEnv("COUCHDB_TEST_PASS", "password"),
			},
		},
	}

	store, err := database.NewStore(cfg)
	if err != nil {
		t.Skipf("couchdb test target unavailable (%s:%d): %v — start a CouchDB instance or set COUCHDB_TEST_HOST/PORT/USER/PASS",
			cfg.Database.CouchDB.Host, cfg.Database.CouchDB.Port, err)
	}
	t.Cleanup(func() { store.Close(ctx) })

	if err := store.Initialize(ctx); err != nil {
		t.Skipf("couchdb test target %s:%d unreachable: %v — start a CouchDB instance or set COUCHDB_TEST_HOST/PORT/USER/PASS",
			cfg.Database.CouchDB.Host, cfg.Database.CouchDB.Port, err)
	}

	// Clean slate for this test.
	if err := store.Destroy(ctx); err != nil {
		t.Fatalf("fresh slate (Destroy): %v", err)
	}
	return store
}

func mustInt(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return 5984
	}
	return n
}

func TestCouchDBStore_Initialize(t *testing.T) {
	store := newCouchDBTestStore(t)

	if store.BackendType() != "couchdb" {
		t.Errorf("BackendType = %q, want %q", store.BackendType(), "couchdb")
	}
}

// Initialize against an EXISTING store is a no-op: the CouchDB backend has
// no migration path, so a non-first start must leave data and configuration
// exactly as found.
func TestCouchDBStore_InitializeIdempotent(t *testing.T) {
	store := newCouchDBTestStore(t)
	ctx := context.Background()

	cfg, err := store.GetLibraryConfig(ctx)
	if err != nil {
		t.Fatalf("GetLibraryConfig: %v", err)
	}
	cfg.LibraryName = "Pre-existing Library"
	if err := store.SaveLibraryConfig(ctx, cfg); err != nil {
		t.Fatalf("SaveLibraryConfig: %v", err)
	}
	if err := store.CreateBook(ctx, &models.Book{
		ISBN13: "9780307887917", Title: "The Da Vinci Code", Authors: "Dan Brown",
	}); err != nil {
		t.Fatalf("CreateBook: %v", err)
	}

	// Re-initialize: must succeed and change nothing.
	if err := store.Initialize(ctx); err != nil {
		t.Fatalf("second Initialize must be a no-op, got: %v", err)
	}

	books, err := store.ListBooks(ctx, database.BookFilter{})
	if err != nil {
		t.Fatalf("ListBooks after Initialize: %v", err)
	}
	if len(books) != 1 || books[0].Title != "The Da Vinci Code" {
		t.Fatalf("data lost after Initialize: got %d books (first=%q), want 1/The Da Vinci Code",
			len(books), bookTitleOrEmpty(books))
	}
	after, err := store.GetLibraryConfig(ctx)
	if err != nil {
		t.Fatalf("GetLibraryConfig after Initialize: %v", err)
	}
	if after.LibraryName != "Pre-existing Library" {
		t.Errorf("config clobbered by Initialize: %q", after.LibraryName)
	}
}

// A brand-new store is still fully bootstrapped, so a first-run install
// works regardless of environment.
func TestCouchDBStore_InitializeBootstrapsFresh(t *testing.T) {
	store := newCouchDBTestStore(t)
	ctx := context.Background()

	cfg, err := store.GetLibraryConfig(ctx)
	if err != nil {
		t.Fatalf("fresh GetLibraryConfig: %v", err)
	}
	if cfg.SetupComplete {
		t.Error("fresh config must not be setup-complete")
	}
	if err := store.CreateBook(ctx, &models.Book{
		ISBN13: "9780307887917", Title: "The Da Vinci Code", Authors: "Dan Brown",
	}); err != nil {
		t.Fatalf("CreateBook after bootstrap: %v", err)
	}
	books, err := store.ListBooks(ctx, database.BookFilter{})
	if err != nil || len(books) != 1 {
		t.Fatalf("bootstrap incomplete: books=%d err=%v, want 1/nil", len(books), err)
	}
}

func TestCouchDBStore_BookCRUD(t *testing.T) {
	store := newCouchDBTestStore(t)
	ctx := context.Background()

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

	if err := store.CreateBook(ctx, book); err != nil {
		t.Fatalf("CreateBook failed: %v", err)
	}
	if book.BookUUID == "" {
		t.Error("Book should have a generated UUID after creation")
	}

	retrieved, err := store.GetBookByUUID(ctx, book.BookUUID)
	if err != nil {
		t.Fatalf("GetBookByUUID failed: %v", err)
	}
	if retrieved.Title != book.Title {
		t.Errorf("Retrieved title = %q, want %q", retrieved.Title, book.Title)
	}
	if retrieved.Publisher != "Test Publisher" || retrieved.Pages != 300 {
		t.Errorf("publisher/pages = %q/%d, want Test Publisher/300", retrieved.Publisher, retrieved.Pages)
	}

	// By ISBN13 (the design-doc view path).
	retrievedByISBN, err := store.GetBookByISBN13(ctx, book.ISBN13)
	if err != nil {
		t.Fatalf("GetBookByISBN13 failed: %v", err)
	}
	if retrievedByISBN.Title != book.Title {
		t.Errorf("Retrieved title = %q, want %q", retrievedByISBN.Title, book.Title)
	}

	retrieved.Authors = "Updated Author"
	if err := store.UpdateBook(ctx, retrieved); err != nil {
		t.Fatalf("UpdateBook failed: %v", err)
	}
	updated, err := store.GetBookByUUID(ctx, book.BookUUID)
	if err != nil {
		t.Fatalf("GetBookByUUID after update failed: %v", err)
	}
	if updated.Authors != "Updated Author" {
		t.Errorf("Updated authors = %q, want %q", updated.Authors, "Updated Author")
	}

	if err := store.DeleteBook(ctx, book.BookUUID); err != nil {
		t.Fatalf("DeleteBook failed: %v", err)
	}
	if _, err := store.GetBookByUUID(ctx, book.BookUUID); err == nil {
		t.Error("GetBookByUUID should fail after deletion")
	}
}

func TestCouchDBStore_ListBooks(t *testing.T) {
	store := newCouchDBTestStore(t)
	ctx := context.Background()

	for i := 1; i <= 5; i++ {
		book := &models.Book{
			ISBN13:    "978000000000" + string(rune('0'+i)),
			Title:     "Book " + string(rune('A'+i-1)),
			Authors:   "Author " + string(rune('A'+i-1)),
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
		}
		if err := store.CreateBook(ctx, book); err != nil {
			t.Fatalf("CreateBook %d failed: %v", i, err)
		}
	}

	books, err := store.ListBooks(ctx, database.BookFilter{})
	if err != nil {
		t.Fatalf("ListBooks failed: %v", err)
	}
	if len(books) != 5 {
		t.Errorf("ListBooks returned %d books, want 5", len(books))
	}
}

func TestCouchDBStore_SearchBooks(t *testing.T) {
	store := newCouchDBTestStore(t)
	ctx := context.Background()

	for _, title := range []string{"The Great Gatsby", "1984", "To Kill a Mockingbird"} {
		book := &models.Book{
			ISBN13:    "978000000" + title[:4],
			Title:     title,
			Authors:   "Author",
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
		}
		if err := store.CreateBook(ctx, book); err != nil {
			t.Fatalf("CreateBook failed: %v", err)
		}
	}

	results, err := store.SearchBooks(ctx, database.NewSearchQuery("Great", 0))
	if err != nil {
		t.Fatalf("SearchBooks failed: %v", err)
	}
	if len(results) != 1 {
		t.Errorf("SearchBooks('Great') returned %d results, want 1", len(results))
	} else if results[0].Title != "The Great Gatsby" {
		t.Errorf("SearchBooks('Great') returned %q, want 'The Great Gatsby'", results[0].Title)
	}

	results, err = store.SearchBooks(ctx, database.NewSearchQuery("Author", 0))
	if err != nil {
		t.Fatalf("SearchBooks failed: %v", err)
	}
	if len(results) != 3 {
		t.Errorf("SearchBooks('Author') returned %d results, want 3", len(results))
	}

	results, err = store.SearchBooks(ctx, database.NewSearchQuery("Nonexistent", 0))
	if err != nil {
		t.Fatalf("SearchBooks failed: %v", err)
	}
	if len(results) != 0 {
		t.Errorf("SearchBooks('Nonexistent') returned %d results, want 0", len(results))
	}
}

func TestCouchDBStore_LibraryConfig(t *testing.T) {
	store := newCouchDBTestStore(t)
	ctx := context.Background()

	cfg, err := store.GetLibraryConfig(ctx)
	if err != nil {
		t.Fatalf("GetLibraryConfig failed: %v", err)
	}
	if cfg.LibraryName != "" {
		t.Errorf("Initial LibraryName = %q, want empty", cfg.LibraryName)
	}

	cfg.LibraryName = "My Test Library"
	cfg.Timezone = "America/Vancouver"
	cfg.SortBy = "author"
	cfg.UpdatedAt = time.Now()

	if err := store.SaveLibraryConfig(ctx, cfg); err != nil {
		t.Fatalf("SaveLibraryConfig failed: %v", err)
	}

	retrieved, err := store.GetLibraryConfig(ctx)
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

func TestCouchDBStore_ShelfCRUD(t *testing.T) {
	store := newCouchDBTestStore(t)
	ctx := context.Background()

	shelf := &models.Shelf{
		Letter:      "A",
		Description: "Test Shelf A",
		GridRows:    4,
		GridColumns: 3,
		FillOrder:   "reading",
	}

	if err := store.CreateShelf(ctx, shelf); err != nil {
		t.Fatalf("CreateShelf failed: %v", err)
	}
	if shelf.ShelfUUID == "" {
		t.Error("Shelf should have a generated UUID after creation")
	}

	retrieved, err := store.GetShelfByUUID(ctx, shelf.ShelfUUID)
	if err != nil {
		t.Fatalf("GetShelfByUUID failed: %v", err)
	}
	if retrieved.Description != shelf.Description {
		t.Errorf("Retrieved Description = %q, want %q", retrieved.Description, shelf.Description)
	}
	if retrieved.GridRows != 4 || retrieved.GridColumns != 3 {
		t.Errorf("grid = %dx%d, want 4x3", retrieved.GridRows, retrieved.GridColumns)
	}
	// Shelves created without an explicit colour get the canonical default.
	if retrieved.FillColour != "#F5F5F5" {
		t.Errorf("default FillColour = %q, want %q", retrieved.FillColour, "#F5F5F5")
	}

	shelves, err := store.ListShelves(ctx)
	if err != nil {
		t.Fatalf("ListShelves failed: %v", err)
	}
	if len(shelves) != 1 {
		t.Errorf("ListShelves returned %d shelves, want 1", len(shelves))
	}

	retrieved.Description = "Updated Shelf A"
	if err := store.UpdateShelf(ctx, retrieved); err != nil {
		t.Fatalf("UpdateShelf failed: %v", err)
	}
	updated, err := store.GetShelfByUUID(ctx, shelf.ShelfUUID)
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
	if err := store.UpdateShelf(ctx, updated); err != nil {
		t.Fatalf("UpdateShelf (canvas fields) failed: %v", err)
	}
	recoloured, err := store.GetShelfByUUID(ctx, shelf.ShelfUUID)
	if err != nil {
		t.Fatalf("GetShelfByUUID after colour update failed: %v", err)
	}
	if recoloured.FillColour != "#123456" || recoloured.CanvasX != 100.5 || recoloured.CanvasY != -50 {
		t.Errorf("canvas fields = (%q, %v, %v), want (\"#123456\", 100.5, -50)",
			recoloured.FillColour, recoloured.CanvasX, recoloured.CanvasY)
	}

	if err := store.DeleteShelfByUUID(ctx, shelf.ShelfUUID); err != nil {
		t.Fatalf("DeleteShelfByUUID failed: %v", err)
	}
	if _, err := store.GetShelfByUUID(ctx, shelf.ShelfUUID); err == nil {
		t.Error("GetShelfByUUID should fail after deletion")
	}
}

func TestCouchDBStore_ContainerCRUD(t *testing.T) {
	store := newCouchDBTestStore(t)
	ctx := context.Background()

	shelf := &models.Shelf{Letter: "B"}
	if err := store.CreateShelf(ctx, shelf); err != nil {
		t.Fatalf("CreateShelf failed: %v", err)
	}

	container := &models.Container{
		BelongsToShelf: shelf.ShelfUUID,
		GridRow:        0,
		GridColumn:     0,
		DisplayLabel:   "B-1",
		Description:    "Top-left container",
	}

	if err := store.CreateContainer(ctx, container); err != nil {
		t.Fatalf("CreateContainer failed: %v", err)
	}
	if container.ContainerUUID == "" {
		t.Error("Container should have a generated UUID after creation")
	}

	retrieved, err := store.GetContainerByUUID(ctx, container.ContainerUUID)
	if err != nil {
		t.Fatalf("GetContainerByUUID failed: %v", err)
	}
	if retrieved.DisplayLabel != "B-1" {
		t.Errorf("Retrieved DisplayLabel = %q, want 'B-1'", retrieved.DisplayLabel)
	}

	containers, err := store.ListContainers(ctx)
	if err != nil {
		t.Fatalf("ListContainers failed: %v", err)
	}
	if len(containers) != 1 {
		t.Errorf("ListContainers returned %d containers, want 1", len(containers))
	}

	if err := store.DeleteContainerByUUID(ctx, container.ContainerUUID); err != nil {
		t.Fatalf("DeleteContainerByUUID failed: %v", err)
	}
	if _, err := store.GetContainerByUUID(ctx, container.ContainerUUID); err == nil {
		t.Error("GetContainerByUUID should fail after deletion")
	}
}

func TestCouchDBStore_LEDMappingCRUD(t *testing.T) {
	store := newCouchDBTestStore(t)
	ctx := context.Background()

	shelf := &models.Shelf{Letter: "C"}
	if err := store.CreateShelf(ctx, shelf); err != nil {
		t.Fatalf("CreateShelf failed: %v", err)
	}
	container := &models.Container{
		BelongsToShelf: shelf.ShelfUUID,
		DisplayLabel:   "C-1",
	}
	if err := store.CreateContainer(ctx, container); err != nil {
		t.Fatalf("CreateContainer failed: %v", err)
	}

	mapping := &models.LEDMapping{
		BelongsToContainer: container.ContainerUUID,
		PixelStart:         0,
		PixelEnd:           29,
		Layout:             models.LayoutHorizontalLTR,
		OrderIndex:         0,
	}

	if err := store.CreateLEDMapping(ctx, mapping); err != nil {
		t.Fatalf("CreateLEDMapping failed: %v", err)
	}
	if mapping.MappingUUID == "" {
		t.Error("LEDMapping should have a generated UUID after creation")
	}

	retrieved, err := store.GetLEDMappingByUUID(ctx, mapping.MappingUUID)
	if err != nil {
		t.Fatalf("GetLEDMappingByUUID failed: %v", err)
	}
	if retrieved.PixelStart != 0 || retrieved.PixelEnd != 29 {
		t.Errorf("Retrieved pixel range = %d-%d, want 0-29", retrieved.PixelStart, retrieved.PixelEnd)
	}

	mappings, err := store.ListLEDMappingsByContainer(ctx, container.ContainerUUID)
	if err != nil {
		t.Fatalf("ListLEDMappingsByContainer failed: %v", err)
	}
	if len(mappings) != 1 {
		t.Errorf("ListLEDMappingsByContainer returned %d mappings, want 1", len(mappings))
	}

	if err := store.DeleteLEDMappingByUUID(ctx, mapping.MappingUUID); err != nil {
		t.Fatalf("DeleteLEDMappingByUUID failed: %v", err)
	}
	if _, err := store.GetLEDMappingByUUID(ctx, mapping.MappingUUID); err == nil {
		t.Error("GetLEDMappingByUUID should fail after deletion")
	}
}

func TestCouchDBStore_LEDControllerCRUD(t *testing.T) {
	store := newCouchDBTestStore(t)
	ctx := context.Background()

	ctrl := &models.LEDController{
		Name:           "wled-livingroom",
		AvahiName:      "wled-livingroom.local",
		LANURL:         "http://192.0.2.100",
		ControllerType: models.LEDControllerWLED,
		ConnectionType: "websocket",
		PixelCount:     300,
	}

	if err := store.CreateLEDController(ctx, ctrl); err != nil {
		t.Fatalf("CreateLEDController failed: %v", err)
	}
	if ctrl.ControllerUUID == "" {
		t.Error("LEDController should have a generated UUID after creation")
	}

	controllers, err := store.ListLEDControllers(ctx)
	if err != nil {
		t.Fatalf("ListLEDControllers failed: %v", err)
	}
	if len(controllers) != 1 {
		t.Fatalf("ListLEDControllers returned %d controllers, want 1", len(controllers))
	}
	if controllers[0].Name != "wled-livingroom" {
		t.Errorf("Controller name = %q, want 'wled-livingroom'", controllers[0].Name)
	}
	if controllers[0].PixelCount != 300 {
		t.Errorf("PixelCount = %d, want 300", controllers[0].PixelCount)
	}

	ctrl.Connected = true
	if err := store.UpdateLEDController(ctx, ctrl); err != nil {
		t.Fatalf("UpdateLEDController failed: %v", err)
	}
	updated, err := store.GetLEDControllerByUUID(ctx, ctrl.ControllerUUID)
	if err != nil {
		t.Fatalf("GetLEDControllerByUUID failed: %v", err)
	}
	if !updated.Connected {
		t.Error("Updated Connected = false, want true")
	}
}

func TestCouchDBStore_LibraryStats(t *testing.T) {
	store := newCouchDBTestStore(t)
	ctx := context.Background()

	for i := 0; i < 5; i++ {
		book := &models.Book{
			ISBN13:       "978000000" + string(rune('0'+i)),
			Title:        "Book " + string(rune('A'+i)),
			IsCheckedIn:  i < 3, // First 3 checked in, last 2 checked out
			LastLocation: "A-1",
			CreatedAt:    time.Now(),
			UpdatedAt:    time.Now(),
		}
		if err := store.CreateBook(ctx, book); err != nil {
			t.Fatalf("CreateBook %d failed: %v", i, err)
		}
	}

	stats, err := store.GetLibraryStats(ctx)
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

	// A located book losing its location (or marked missing) must show up
	// in InboxCount.
	books, err := store.ListBooks(ctx, database.BookFilter{})
	if err != nil || len(books) != 5 {
		t.Fatalf("ListBooks returned %d books (err=%v), want 5", len(books), err)
	}
	books[0].LastLocation = ""
	books[0].NeedsPlacement = true
	if err := store.UpdateBook(ctx, &books[0]); err != nil {
		t.Fatalf("UpdateBook failed: %v", err)
	}
	books[1].IsMissing = true
	if err := store.UpdateBook(ctx, &books[1]); err != nil {
		t.Fatalf("UpdateBook failed: %v", err)
	}

	stats, err = store.GetLibraryStats(ctx)
	if err != nil {
		t.Fatalf("GetLibraryStats failed: %v", err)
	}
	if stats.InboxCount != 2 {
		t.Errorf("InboxCount = %d, want 2 (one no-location, one missing)", stats.InboxCount)
	}
}

func TestCouchDBStore_Transactions(t *testing.T) {
	store := newCouchDBTestStore(t)
	ctx := context.Background()

	book := &models.Book{
		ISBN13:    "9780000000030",
		Title:     "Transaction Test Book",
		CreatedAt: time.Now(),
	}
	if err := store.CreateBook(ctx, book); err != nil {
		t.Fatalf("CreateBook failed: %v", err)
	}

	tx := &models.BookTransaction{
		BookUUID:  book.BookUUID,
		Type:      "checkout",
		User:      "testuser",
		Timestamp: time.Now(),
	}
	if err := store.CreateTransaction(ctx, tx); err != nil {
		t.Fatalf("CreateTransaction failed: %v", err)
	}
	if tx.TransactionUUID == "" {
		t.Error("Transaction should have a generated UUID after creation")
	}

	txs, err := store.GetTransactionsByBook(ctx, book.BookUUID)
	if err != nil {
		t.Fatalf("GetTransactionsByBook failed: %v", err)
	}
	if len(txs) != 1 {
		t.Errorf("GetTransactionsByBook returned %d transactions, want 1", len(txs))
	}
	if len(txs) == 1 && txs[0].Type != "checkout" {
		t.Errorf("Transaction type = %q, want 'checkout'", txs[0].Type)
	}
}

func TestCouchDBStore_SystemLogs(t *testing.T) {
	store := newCouchDBTestStore(t)
	ctx := context.Background()

	logEntry := &models.SystemLog{
		Type:      "alert",
		Notes:     "Test alert message",
		Timestamp: time.Now(),
	}
	if err := store.CreateSystemLog(ctx, logEntry); err != nil {
		t.Fatalf("CreateSystemLog failed: %v", err)
	}
	if logEntry.LogUUID == "" {
		t.Error("SystemLog should have a generated UUID after creation")
	}
}

func TestCouchDBStore_ConcurrentAccess(t *testing.T) {
	store := newCouchDBTestStore(t)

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

	for i := 0; i < 10; i++ {
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("Concurrent access timed out")
		}
	}

	books, err := store.ListBooks(context.Background(), database.BookFilter{})
	if err != nil {
		t.Fatalf("ListBooks failed: %v", err)
	}
	if len(books) != 10 {
		t.Errorf("ListBooks returned %d books, want 10", len(books))
	}
}

func TestCouchDBStore_SpineColour(t *testing.T) {
	store := newCouchDBTestStore(t)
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

func TestCouchDBStore_WLEDSettings(t *testing.T) {
	store := newCouchDBTestStore(t)
	ctx := context.Background()

	// A freshly bootstrapped store is seeded with the default singleton row.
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
	if again == nil {
		t.Fatal("wled settings row vanished after save")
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
	// null (never chosen — the env var governs).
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
		if got == nil {
			t.Fatalf("wled settings row vanished (mdns save)")
		}
		if want == nil {
			if got.MDNSEnabled != nil {
				t.Errorf("MDNSEnabled = %v, want nil (unset)", *got.MDNSEnabled)
			}
		} else if got.MDNSEnabled == nil || *got.MDNSEnabled != *want {
			t.Errorf("MDNSEnabled = %v, want %v", got.MDNSEnabled, *want)
		}
	}
}

func TestCouchDBStore_ShelfTabOrderRoundTrip(t *testing.T) {
	store := newCouchDBTestStore(t)
	ctx := context.Background()

	sh := &models.Shelf{Letter: "T", Description: "Tab order shelf", TabOrder: 5}
	if err := store.CreateShelf(ctx, sh); err != nil {
		t.Fatalf("CreateShelf: %v", err)
	}

	got, err := store.GetShelfByUUID(ctx, sh.ShelfUUID)
	if err != nil {
		t.Fatalf("GetShelfByUUID: %v", err)
	}
	if got.TabOrder != 5 {
		t.Errorf("TabOrder after create/get = %d, want 5", got.TabOrder)
	}

	got.TabOrder = 9
	if err := store.UpdateShelf(ctx, got); err != nil {
		t.Fatalf("UpdateShelf: %v", err)
	}
	updated, err := store.GetShelfByUUID(ctx, sh.ShelfUUID)
	if err != nil {
		t.Fatalf("GetShelfByUUID after update: %v", err)
	}
	if updated.TabOrder != 9 {
		t.Errorf("TabOrder after update = %d, want 9", updated.TabOrder)
	}

	listed, err := store.ListShelves(ctx)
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

// The couchdb_config singleton mirrors the SQLite contract: a freshly
// bootstrapped store reports (nil, nil) until the wizard saves a choice, and
// every field round-trips through a save (the singleton stays at id = 1).
func TestCouchDBStore_CouchDBConfig(t *testing.T) {
	store := newCouchDBTestStore(t)
	ctx := context.Background()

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

// bookTitleOrEmpty is a tiny formatting helper for failure messages.
func bookTitleOrEmpty(books []models.Book) string {
	if len(books) == 0 {
		return ""
	}
	return books[0].Title
}
