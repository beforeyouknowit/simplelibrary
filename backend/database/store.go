// Package database defines the pluggable backend interface and factory.
//
// All data access goes through the Store interface, allowing SQLite and CouchDB
// (and future backends) to be swapped without changing business logic.
package database

import (
	"context"
	"fmt"
	"log"

	simplelib "simplelibrary/config"
	"simplelibrary/models"
)

// Store defines the interface that all database backends must implement.
// This is the contract between business logic and persistence layer.
type Store interface {
	// Initialize creates tables/databases and indexes if they don't exist.
	// Environment-aware: a non-development start never
	// auto-migrates an EXISTING database — only a brand-new one is
	// bootstrapped.
	Initialize(ctx context.Context) error

	// Close releases the underlying database handle (called on shutdown,
	// after all integrations have stopped).
	Close(ctx context.Context) error

	// --- Library Config (setup wizard state) ---
	GetLibraryConfig(ctx context.Context) (*models.LibraryConfig, error)
	SaveLibraryConfig(ctx context.Context, config *models.LibraryConfig) error

	// --- WLED Settings (persisted singleton; DB is the source of truth) ---
	// GetWLEDSettings returns the persisted row, or (nil, nil) when none exists.
	GetWLEDSettings(ctx context.Context) (*models.WLEDSettings, error)
	SaveWLEDSettings(ctx context.Context, settings *models.WLEDSettings) error

	// --- CouchDB Connection Config (the setup wizard's backend choice; DB wins over env at boot) ---
	// GetCouchDBConfig returns the persisted row, or (nil, nil) when the wizard
	// has never saved a choice (the environment governs).
	GetCouchDBConfig(ctx context.Context) (*models.CouchDBConfig, error)
	SaveCouchDBConfig(ctx context.Context, config *models.CouchDBConfig) error

	// --- Books ---
	CreateBook(ctx context.Context, book *models.Book) error
	GetBookByUUID(ctx context.Context, uuid string) (*models.Book, error)
	GetBookByISBN13(ctx context.Context, isbn13 string) (*models.Book, error)
	ListBooks(ctx context.Context, filter BookFilter) ([]models.Book, error)
	UpdateBook(ctx context.Context, book *models.Book) error
	// UpdateBookSpineColour writes the computed spine colour without touching
	// updated_at (which drives shelf stack ordering).
	UpdateBookSpineColour(ctx context.Context, bookUUID, colour string) error
	// UpdateBookMissing flips the missing flag without touching updated_at
	// (which drives shelf stack ordering) or the other fields.
	UpdateBookMissing(ctx context.Context, bookUUID string, isMissing bool) error
	// UpdateBookFitOverride flips the fit-check override flag without touching
	// updated_at (which drives shelf stack ordering) or the other fields.
	UpdateBookFitOverride(ctx context.Context, bookUUID string, override bool) error
	DeleteBook(ctx context.Context, uuid string) error
	// SearchBooks runs the shared search semantics (search_query.go) over
	// the library: every query token must match at least one of title,
	// authors, publisher, release year, ISBN, container label, or shelf
	// letter/description. Results are title-ascending, capped at q.Limit.
	SearchBooks(ctx context.Context, q SearchQuery) ([]models.Book, error)

	// --- Shelves (furniture pieces with grid layout) ---
	CreateShelf(ctx context.Context, shelf *models.Shelf) error
	GetShelfByUUID(ctx context.Context, uuid string) (*models.Shelf, error)
	ListShelves(ctx context.Context) ([]models.Shelf, error)
	UpdateShelf(ctx context.Context, shelf *models.Shelf) error
	DeleteShelfByUUID(ctx context.Context, uuid string) error

	// --- Containers (individual cells within a shelf grid) ---
	CreateContainer(ctx context.Context, container *models.Container) error
	GetContainerByUUID(ctx context.Context, uuid string) (*models.Container, error)
	ListContainers(ctx context.Context) ([]models.Container, error)
	UpdateContainer(ctx context.Context, container *models.Container) error
	DeleteContainerByUUID(ctx context.Context, uuid string) error
	UpdateCanvasPosition(ctx context.Context, containerUUID string, x, y, w, h float64) error
	UpdateShelfImage(ctx context.Context, shelfUUID string, imageURL string) error

	// --- LED Mappings (pixel ranges mapped to containers) ---
	CreateLEDMapping(ctx context.Context, mapping *models.LEDMapping) error
	GetLEDMappingByUUID(ctx context.Context, uuid string) (*models.LEDMapping, error)
	ListLEDMappingsByContainer(ctx context.Context, containerUUID string) ([]models.LEDMapping, error)
	ListLEDMappingsByController(ctx context.Context, controllerUUID string) ([]models.LEDMapping, error)
	ListLEDMappings(ctx context.Context) ([]models.LEDMapping, error)
	UpdateLEDMapping(ctx context.Context, mapping *models.LEDMapping) error
	DeleteLEDMappingByUUID(ctx context.Context, uuid string) error
	// DeleteLEDMappingsByController removes every mapping a controller drives
	// (abandoning the controller orphans them) and returns how many.
	DeleteLEDMappingsByController(ctx context.Context, controllerUUID string) (int, error)

	// --- LED Controllers (WLED devices on the network) ---
	CreateLEDController(ctx context.Context, ctrl *models.LEDController) error
	GetLEDControllerByUUID(ctx context.Context, uuid string) (*models.LEDController, error)
	ListLEDControllers(ctx context.Context) ([]models.LEDController, error)
	UpdateLEDController(ctx context.Context, ctrl *models.LEDController) error
	DeleteLEDController(ctx context.Context, uuid string) error

	// --- Transactions ---
	CreateTransaction(ctx context.Context, tx *models.BookTransaction) error
	GetTransactionsByBook(ctx context.Context, bookUUID string) ([]models.BookTransaction, error)

	// --- System Logs ---
	CreateSystemLog(ctx context.Context, logEntry *models.SystemLog) error

	// --- Users ---
	CreateUser(ctx context.Context, user *models.User) error
	GetUserByUUID(ctx context.Context, uuid string) (*models.User, error)
	GetUserByUsername(ctx context.Context, username string) (*models.User, error)
	ListUsers(ctx context.Context) ([]models.User, error)
	UpdateUser(ctx context.Context, user *models.User) error
	DeleteUserByUUID(ctx context.Context, uuid string) error

	// --- Aggregate Stats ---
	GetLibraryStats(ctx context.Context) (*models.LibraryStats, error)

	// --- Backend Info ---
	BackendType() string

	// --- Destroy & Reset ---
	Destroy(ctx context.Context) error

	// DestroyStaged is Destroy with per-step progress reporting: report is
	// called (synchronously, in order) before each step with the 1-based
	// step number, the total step count, and a short user-facing label. A
	// nil report = the plain one-shot Destroy. SQLite is a single local file
	// (one step); CouchDB walks its named databases plus the reinitialise.
	DestroyStaged(ctx context.Context, report func(step int, total int, label string)) error
}

// nullableFloat converts an optional *float64 into a SQL parameter value: nil
// (SQL NULL) when the pointer is nil or zero, otherwise the value itself. Used
// for the optional adjusted container dimensions so un-adjusted rows stay NULL.
func nullableFloat(p *float64) any {
	if p == nil || *p == 0 {
		return nil
	}
	return *p
}

// nullableInt converts an optional *int into a SQL parameter value: nil (SQL
// NULL) when unset/zero, otherwise the value. Used for the container grid
// span (the DB default of 1 fills the gap when NULL; the reader maps NULL and
// 1 identically, so the round-trip is stable).
func nullableInt(p *int) any {
	if p == nil || *p == 0 {
		return nil
	}
	return *p
}

// BookFilter holds optional filter criteria for listing books.
type BookFilter struct {
	CheckedInOnly  bool
	CheckedOutOnly bool
	MissingOnly    bool
	Location       string // ContainerUUID or ShelfUUID
	SortBy         string // "title", "author", etc.
}

// NewStore creates the appropriate Store implementation based on configuration.
func NewStore(cfg *simplelib.Config) (Store, error) {
	switch cfg.Database.Type {
	case "sqlite":
		log.Printf("Initializing SQLite backend at %s", cfg.Database.SQLite.Path)
		return NewSQLiteStore(cfg)
	case "couchdb":
		log.Printf("Initializing CouchDB backend at %s:%d", cfg.Database.CouchDB.Host, cfg.Database.CouchDB.Port)
		return NewCouchDBStore(cfg)
	default:
		return nil, fmt.Errorf("unknown database type: %q (supported: sqlite, couchdb)", cfg.Database.Type)
	}
}
