// Package database provides the CouchDB implementation of the database Store.
package database

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/go-kivik/couchdb/v3"
	"github.com/go-kivik/kivik/v3"
	"github.com/google/uuid"

	simplelib "simplelibrary/config"
	"simplelibrary/models"
)

const designDocID = "_design/simplelibrary"

// couchHTTPTimeout bounds every request to the CouchDB server. The
// driver's default (zero-value) http.Client has no timeout, so an
// unresponsive server would otherwise block callers indefinitely.
const couchHTTPTimeout = 30 * time.Second

// couchDriver is this store's driver registration. Importing the couchdb
// package registers a timeout-less instance under the name "couch" (kivik
// v3 renamed the driver from "couchdb" \u2014 kivik.New("couchdb", \u2026) fails
// with "unknown driver"). Because kivik.Register panics on a duplicate
// name, the bounded instance is registered under a distinct name and
// NewCouchDBStore selects it explicitly.
var couchDriver = &couchdb.Couch{
	HTTPClient: &http.Client{Timeout: couchHTTPTimeout},
}

func init() {
	kivik.Register("couch-bounded", couchDriver)
}

// ErrDocNotFound is the store-level sentinel for a definitive 404 (the
// document does not exist), distinct from transport failures such as
// timeouts or refused connections.
var ErrDocNotFound = errors.New("document not found")

// isNotFound reports whether err is a definitive 404, as opposed to a
// transport or protocol failure. Kivik exposes the underlying HTTP status
// via StatusCode; errors without a status code (dial failures, timeouts)
// are never "not found".
func isNotFound(err error) bool {
	return kivik.StatusCode(err) == http.StatusNotFound
}

// rowErr maps a raw error from a document Get into a store-level error: a
// definitive 404 becomes a clean "<noun> not found" (ErrDocNotFound) so
// logs never confuse a missing document with a connection failure; any
// other error keeps its honest transport/protocol shape.
func (s *CouchDBStore) rowErr(noun string, err error) error {
	if isNotFound(err) {
		return fmt.Errorf("%s not found: %w", noun, ErrDocNotFound)
	}
	return fmt.Errorf("%s: %w", noun, err)
}

// listDocIDs returns the IDs of documents in db whose body matches match.
// include_docs is required \u2014 a bare _all_docs row carries no body to match
// against, which is why the previous inline filters never fired.
func listDocIDs[T any](ctx context.Context, db *kivik.DB, match func(T) bool) ([]string, error) {
	rows, err := db.AllDocs(ctx, kivik.Options{"include_docs": true})
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck

	var ids []string
	for rows.Next() {
		var doc T
		if err := rows.ScanDoc(&doc); err != nil {
			continue
		}
		if match(doc) {
			ids = append(ids, rows.ID())
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return ids, nil
}

// deleteDocByUUID deletes a document by ID, treating a definitive 404 as
// success (the document vanished between listing and deletion).
func (s *CouchDBStore) deleteDocByUUID(ctx context.Context, dbName, docID string) error {
	row := s.dbHandle(ctx, dbName).Get(ctx, docID)
	if row.Err != nil {
		if isNotFound(row.Err) {
			return nil
		}
		return fmt.Errorf("%s %s: %w", dbName, docID, row.Err)
	}
	var existing map[string]any
	if err := row.ScanDoc(&existing); err != nil {
		return fmt.Errorf("scan %s %s: %w", dbName, docID, err)
	}
	rev, _ := existing["_rev"].(string)
	_, err := s.dbHandle(ctx, dbName).Delete(ctx, docID, rev)
	return err
}

// CouchDBStore implements database.Store using a CouchDB instance.
type CouchDBStore struct {
	client *kivik.Client
	addr   string // "host:port", surfaced in failure messages
}

// dbHandle returns the *kivik.DB handle for a given database name.
func (s *CouchDBStore) dbHandle(ctx context.Context, name string) *kivik.DB {
	return s.client.DB(ctx, name)
}

// couchDBName returns the CouchDB database name for a given entity prefix.
// CouchDB database names are case-sensitive and restricted to lowercase
// letters, digits, and _ $ ( ) + - /, and must begin with a letter (not an
// underscore) — hence "sl_wledsettings", not "_SL_WLEDSettings".
func couchDBName(prefix string) string {
	return "sl_" + strings.ToLower(prefix)
}

// CouchDBName is the exported form of couchDBName: database names follow a
// fixed convention, so callers outside the package (e.g. the server's
// remote-config probe) can build them without re-deriving it.
func CouchDBName(prefix string) string {
	return couchDBName(prefix)
}

// NewCouchDBStore creates a new CouchDB-backed store.
func NewCouchDBStore(cfg *simplelib.Config) (*CouchDBStore, error) {
	var couchURL string
	if cfg.Database.CouchDB.User != "" && cfg.Database.CouchDB.Password != "" {
		couchURL = fmt.Sprintf("http://%s:%s@%s:%d",
			cfg.Database.CouchDB.User,
			cfg.Database.CouchDB.Password,
			cfg.Database.CouchDB.Host,
			cfg.Database.CouchDB.Port)
	} else {
		couchURL = fmt.Sprintf("http://%s:%d", cfg.Database.CouchDB.Host, cfg.Database.CouchDB.Port)
	}

	client, err := kivik.New("couch-bounded", couchURL)
	if err != nil {
		return nil, fmt.Errorf("couchdb new client: %w", err)
	}

	return &CouchDBStore{
		client: client,
		addr:   fmt.Sprintf("%s:%d", cfg.Database.CouchDB.Host, cfg.Database.CouchDB.Port),
	}, nil
}

// BackendType returns "couchdb".
func (s *CouchDBStore) BackendType() string {
	return "couchdb"
}

// Initialize creates all required CouchDB databases and design documents.
func (s *CouchDBStore) Initialize(ctx context.Context) error {
	databases := []string{
		couchDBName("Books"),
		couchDBName("Shelves"),
		couchDBName("Containers"),
		couchDBName("LEDMappings"),
		couchDBName("LEDControllers"),
		couchDBName("Transactions"),
		couchDBName("SystemLogs"),
		couchDBName("Users"),
		couchDBName("Config"),
		couchDBName("WLEDSettings"),
		couchDBName("CouchDBConfig"),
	}

	// Track which databases THIS bootstrap created: a pre-existing database
	// is never rewritten below, so a staging/production start against an
	// existing store is a no-op.
	created := make(map[string]bool)
	var failures []string
	for _, dbName := range databases {
		err := s.client.CreateDB(ctx, dbName)
		switch {
		case err == nil:
			log.Printf("Created CouchDB database: %s", dbName)
			created[dbName] = true
		case kivik.StatusCode(err) == http.StatusPreconditionFailed || kivik.StatusCode(err) == http.StatusConflict:
			// CouchDB answers 412 to a duplicate PUT; the database is
			// pre-existing and deliberately left untouched below.
			log.Printf("CouchDB database %s already exists", dbName)
		default:
			// A refused connection, a timeout, or an auth/permission
			// rejection means the server is not usable. Fail fast with an
			// actionable message instead of continuing into the
			// silently-skipping upserts below.
			failures = append(failures, fmt.Sprintf("%s: %v", dbName, err))
		}
	}
	if len(failures) > 0 {
		return fmt.Errorf("couchdb %s not usable (%d of %d databases failed; first: %v) \u2014 is the server running and reachable?", s.addr, len(failures), len(databases), failures[0])
	}

	if err := s.createDesignDocs(ctx, created); err != nil {
		return fmt.Errorf("create design documents: %w", err)
	}

	if err := s.ensureDefaultConfig(ctx); err != nil {
		return fmt.Errorf("ensure default config: %w", err)
	}

	if err := s.ensureDefaultWLEDSettings(ctx); err != nil {
		return fmt.Errorf("ensure default wled settings: %w", err)
	}

	log.Println("CouchDB databases and design documents initialized successfully.")
	return nil
}

// Close releases the underlying CouchDB client resources.
func (s *CouchDBStore) Close(ctx context.Context) error {
	return s.client.Close(ctx)
}

// createDesignDocs upserts the fixed design documents — only into the
// databases that were just created (the `created` set from Initialize).
// Pre-existing databases are never rewritten, so a staging/production start
// is a no-op.
func (s *CouchDBStore) createDesignDocs(ctx context.Context, created map[string]bool) error {
	booksDDoc := map[string]any{
		"_id":      designDocID,
		"language": "javascript",
		"views": map[string]any{
			// by_isbn13 is the only view any code path queries; the rest
			// of the lookups run as Mango finds or in-Go filters.
			"by_isbn13": map[string]string{"map": "function(doc) { if (doc.isbn13) { emit(doc.isbn13, doc._id); } }"},
		},
	}

	shelvesDDoc := map[string]any{
		"_id":      designDocID,
		"language": "javascript",
		"views": map[string]any{
			"by_letter": map[string]string{"map": "function(doc) { if (doc.letter) { emit(doc.letter, doc._id); } }"},
		},
	}

	containersDDoc := map[string]any{
		"_id":      designDocID,
		"language": "javascript",
		"views": map[string]any{
			"by_shelf": map[string]string{"map": "function(doc) { if (doc.belongs_to_shelf) { emit([doc.belongs_to_shelf, doc.grid_row, doc.grid_column], doc._id); } }"},
		},
	}

	ledMappingsDDoc := map[string]any{
		"_id":      designDocID,
		"language": "javascript",
		"views": map[string]any{
			"by_container":  map[string]string{"map": "function(doc) { if (doc.belongs_to_container) { emit([doc.belongs_to_container, doc.order_index], doc._id); } }"},
			"by_controller": map[string]string{"map": "function(doc) { if (doc.controller_uuid) { emit([doc.controller_uuid, doc.belongs_to_container, doc.order_index], doc._id); } }"},
		},
	}

	transactionsDDoc := map[string]any{
		"_id":      designDocID,
		"language": "javascript",
		"views": map[string]any{
			"by_book": map[string]string{"map": "function(doc) { if (doc.book_uuid) { emit([doc.book_uuid, doc.timestamp], doc._id); } }"},
		},
	}

	docs := []struct {
		dbName string
		doc    map[string]any
	}{
		{couchDBName("Books"), booksDDoc},
		{couchDBName("Shelves"), shelvesDDoc},
		{couchDBName("Containers"), containersDDoc},
		{couchDBName("LEDMappings"), ledMappingsDDoc},
		{couchDBName("Transactions"), transactionsDDoc},
	}

	for _, d := range docs {
		if !created[d.dbName] {
			continue // pre-existing database — never rewritten outside a bootstrap
		}
		db := s.dbHandle(ctx, d.dbName)
		row := db.Get(ctx, designDocID)
		var rev string
		if row != nil && row.Err == nil {
			var existing map[string]any
			if err := row.ScanDoc(&existing); err == nil {
				if r, ok := existing["_rev"].(string); ok {
					rev = r
				}
			}
		} else if row != nil && row.Err != nil && !isNotFound(row.Err) {
			log.Printf("Design doc lookup in %s: %v", d.dbName, row.Err)
		}

		// A missing document is created without _rev; an empty-string _rev
		// is not a valid revision and would make the PUT fail.
		if rev != "" {
			d.doc["_rev"] = rev
		}
		if _, err := db.Put(ctx, designDocID, d.doc); err != nil {
			log.Printf("Warning: upsert design doc in %s: %v", d.dbName, err)
		} else {
			log.Printf("Upserted design doc in %s", d.dbName)
		}
	}

	return nil
}

func (s *CouchDBStore) ensureDefaultConfig(ctx context.Context) error {
	configDB := s.dbHandle(ctx, couchDBName("Config"))

	rows, err := configDB.AllDocs(ctx, kivik.Options{"include_docs": true})
	if err != nil {
		return fmt.Errorf("query config db: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	hasConfig := rows.Next()

	if !hasConfig {
		defaultConfig := &models.LibraryConfig{
			LibraryName:              "",
			Timezone:                 "UTC",
			SetupComplete:            false,
			SortBy:                   "none",
			DatabaseType:             "couchdb",
			FitClearanceThresholdPct: models.DefaultFitClearanceThresholdPct,
			OverflowRemovalMode:      models.DefaultOverflowRemovalMode,
			UpdatedAt:                time.Now(),
		}
		if err := s.SaveLibraryConfig(ctx, defaultConfig); err != nil {
			return fmt.Errorf("insert default config: %w", err)
		}
	}

	return nil
}

// --- Library Config ---

// GetLibraryConfig returns the library configuration.
func (s *CouchDBStore) GetLibraryConfig(ctx context.Context) (*models.LibraryConfig, error) {
	configDB := s.dbHandle(ctx, couchDBName("Config"))

	rows, err := configDB.AllDocs(ctx, kivik.Options{"include_docs": true})
	if err != nil {
		return nil, fmt.Errorf("all docs: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	if !rows.Next() {
		return nil, fmt.Errorf("config not found")
	}

	var lc models.LibraryConfig
	if err := rows.ScanDoc(&lc); err != nil {
		return nil, fmt.Errorf("scan config: %w", err)
	}

	if lc.DatabaseType == "" {
		return nil, fmt.Errorf("config not found")
	}

	return &lc, nil
}

// SaveLibraryConfig persists the library configuration.
func (s *CouchDBStore) SaveLibraryConfig(ctx context.Context, config *models.LibraryConfig) error {
	configDB := s.dbHandle(ctx, couchDBName("Config"))

	rows, err := configDB.AllDocs(ctx, kivik.Options{"include_docs": true})
	if err != nil {
		return fmt.Errorf("query existing config: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	config.UpdatedAt = time.Now()

	if rows.Next() {
		docID := rows.ID()
		var existing map[string]any
		if err := rows.ScanDoc(&existing); err == nil {
			rev, _ := existing["_rev"].(string)
			payload := configToMap(config)
			payload["_id"] = docID
			payload["_rev"] = rev
			if _, err := configDB.Put(ctx, docID, payload); err != nil {
				return fmt.Errorf("update config: %w", err)
			}
			return nil
		}
	}

	payload := configToMap(config)
	if _, err := configDB.Put(ctx, "config", payload); err != nil {
		return fmt.Errorf("create config: %w", err)
	}
	return nil
}

func configToMap(config *models.LibraryConfig) map[string]any {
	return map[string]any{
		"type":                        "library_config",
		"library_name":                config.LibraryName,
		"timezone":                    config.Timezone,
		"setup_complete":              config.SetupComplete,
		"sort_by":                     config.SortBy,
		"database_type":               config.DatabaseType,
		"fit_clearance_threshold_pct": config.FitClearanceThresholdPct,
		"overflow_removal_mode":       config.OverflowRemovalMode,
		"checkin_auto_navigate":       config.CheckInAutoNavigate,
		"spine_display":               config.SpineDisplay,
		"updated_at":                  config.UpdatedAt.Format(time.RFC3339),
	}
}

// --- WLED Settings ---

func (s *CouchDBStore) ensureDefaultWLEDSettings(ctx context.Context) error {
	wledDB := s.dbHandle(ctx, couchDBName("WLEDSettings"))

	rows, err := wledDB.AllDocs(ctx, kivik.Options{"include_docs": true})
	if err != nil {
		return fmt.Errorf("query wled settings db: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	if !rows.Next() {
		defaults := &models.WLEDSettings{
			ID:                             1,
			GlobalBrightness:               models.DefaultWLEDBrightness,
			HighlightColorLocate:           models.DefaultWLEDColorLocate,
			HighlightColorReturn:           models.DefaultWLEDColorReturn,
			HighlightColourSuggestedReturn: models.DefaultWLEDColourSuggestedReturn,
			HighlightDuration:              models.DefaultWLEDHighlightDuration,
			StatusColorMissing:             models.DefaultWLEDStatusMissing,
			StatusColorOverride:            models.DefaultWLEDStatusOverride,
			UpdatedAt:                      time.Now(),
		}
		if err := s.SaveWLEDSettings(ctx, defaults); err != nil {
			return fmt.Errorf("insert default wled settings: %w", err)
		}
	}

	return nil
}

// GetWLEDSettings returns the WLED lighting settings.
func (s *CouchDBStore) GetWLEDSettings(ctx context.Context) (*models.WLEDSettings, error) {
	wledDB := s.dbHandle(ctx, couchDBName("WLEDSettings"))

	rows, err := wledDB.AllDocs(ctx, kivik.Options{"include_docs": true})
	if err != nil {
		return nil, fmt.Errorf("all docs: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	if !rows.Next() {
		return nil, nil // No row yet — caller falls back to config defaults
	}

	var ws models.WLEDSettings
	if err := rows.ScanDoc(&ws); err != nil {
		return nil, fmt.Errorf("scan wled settings: %w", err)
	}
	if ws.HighlightColorLocate == "" {
		return nil, nil
	}
	return &ws, nil
}

// SaveWLEDSettings persists the WLED lighting settings.
func (s *CouchDBStore) SaveWLEDSettings(ctx context.Context, settings *models.WLEDSettings) error {
	wledDB := s.dbHandle(ctx, couchDBName("WLEDSettings"))

	rows, err := wledDB.AllDocs(ctx, kivik.Options{"include_docs": true})
	if err != nil {
		return fmt.Errorf("query existing wled settings: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	settings.ID = 1
	settings.UpdatedAt = time.Now()

	if rows.Next() {
		docID := rows.ID()
		var existing map[string]any
		if err := rows.ScanDoc(&existing); err == nil {
			rev, _ := existing["_rev"].(string)
			payload := wledSettingsToMap(settings)
			payload["_id"] = docID
			payload["_rev"] = rev
			if _, err := wledDB.Put(ctx, docID, payload); err != nil {
				return fmt.Errorf("update wled settings: %w", err)
			}
			return nil
		}
	}

	payload := wledSettingsToMap(settings)
	if _, err := wledDB.Put(ctx, "wled-settings", payload); err != nil {
		return fmt.Errorf("create wled settings: %w", err)
	}
	return nil
}

// --- CouchDB Connection Config (the setup wizard's backend choice) ---

// couchDBConfigDocID is the singleton document id in the sl_couchdbconfig db.
const couchDBConfigDocID = "couchdb-config"

// GetCouchDBConfig returns the CouchDB connection settings.
func (s *CouchDBStore) GetCouchDBConfig(ctx context.Context) (*models.CouchDBConfig, error) {
	cfgDB := s.dbHandle(ctx, couchDBName("CouchDBConfig"))

	rows, err := cfgDB.AllDocs(ctx, kivik.Options{"include_docs": true})
	if err != nil {
		return nil, fmt.Errorf("all docs: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	if !rows.Next() {
		return nil, nil // The wizard never saved a choice — the environment governs
	}

	var cc models.CouchDBConfig
	if err := rows.ScanDoc(&cc); err != nil {
		return nil, fmt.Errorf("scan couchdb config: %w", err)
	}
	if cc.Type == "" {
		return nil, nil
	}
	return &cc, nil
}

// SaveCouchDBConfig persists the CouchDB connection settings.
func (s *CouchDBStore) SaveCouchDBConfig(ctx context.Context, config *models.CouchDBConfig) error {
	cfgDB := s.dbHandle(ctx, couchDBName("CouchDBConfig"))

	rows, err := cfgDB.AllDocs(ctx, kivik.Options{"include_docs": true})
	if err != nil {
		return fmt.Errorf("query existing couchdb config: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	config.ID = 1
	config.UpdatedAt = time.Now()

	if rows.Next() {
		docID := rows.ID()
		var existing map[string]any
		if err := rows.ScanDoc(&existing); err == nil {
			rev, _ := existing["_rev"].(string)
			payload := couchDBConfigToMap(config)
			payload["_id"] = docID
			payload["_rev"] = rev
			if _, err := cfgDB.Put(ctx, docID, payload); err != nil {
				return fmt.Errorf("update couchdb config: %w", err)
			}
			return nil
		}
	}

	payload := couchDBConfigToMap(config)
	if _, err := cfgDB.Put(ctx, couchDBConfigDocID, payload); err != nil {
		return fmt.Errorf("create couchdb config: %w", err)
	}
	return nil
}

func couchDBConfigToMap(config *models.CouchDBConfig) map[string]any {
	return map[string]any{
		"type":       config.Type,
		"host":       config.Host,
		"port":       config.Port,
		"user":       config.User,
		"password":   config.Password,
		"updated_at": config.UpdatedAt,
	}
}

func wledSettingsToMap(settings *models.WLEDSettings) map[string]any {
	return map[string]any{
		"type":                              "wled_settings",
		"id":                                settings.ID,
		"global_brightness":                 settings.GlobalBrightness,
		"highlight_color_locate":            settings.HighlightColorLocate,
		"highlight_color_return":            settings.HighlightColorReturn,
		"highlight_colour_suggested_return": settings.HighlightColourSuggestedReturn,
		"highlight_duration":                settings.HighlightDuration,
		"status_color_missing":              settings.StatusColorMissing,
		"status_color_override":             settings.StatusColorOverride,
		"mdns_enabled":                      settings.MDNSEnabled,
		"updated_at":                        settings.UpdatedAt.Format(time.RFC3339),
	}
}

// --- Books ---

// CreateBook adds a book to the library.
func (s *CouchDBStore) CreateBook(ctx context.Context, book *models.Book) error {
	if book.BookUUID == "" {
		book.BookUUID = uuid.New().String()
	}
	book.CreatedAt = time.Now()
	book.UpdatedAt = time.Now()

	payload := bookToMap(book)
	_, err := s.dbHandle(ctx, couchDBName("Books")).Put(ctx, book.BookUUID, payload)
	return err
}

// GetBookByUUID returns the book with the given UUID.
func (s *CouchDBStore) GetBookByUUID(ctx context.Context, uuidStr string) (*models.Book, error) {
	row := s.dbHandle(ctx, couchDBName("Books")).Get(ctx, uuidStr)
	if row.Err != nil {
		return nil, s.rowErr("book not found", row.Err)
	}

	var book models.Book
	if err := row.ScanDoc(&book); err != nil {
		return nil, fmt.Errorf("scan book: %w", err)
	}
	return &book, nil
}

// GetBookByISBN13 returns the book with the given ISBN-13.
func (s *CouchDBStore) GetBookByISBN13(ctx context.Context, isbn13 string) (*models.Book, error) {
	booksDB := s.dbHandle(ctx, couchDBName("Books"))
	rows, err := booksDB.Query(ctx, designDocID, "by_isbn13", kivik.Options{"reduce": false, "key": isbn13, "include_docs": true})
	if err != nil {
		return nil, fmt.Errorf("query by isbn: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	if !rows.Next() {
		return nil, fmt.Errorf("book with ISBN13 %s not found", isbn13)
	}

	var book models.Book
	if err := rows.ScanDoc(&book); err != nil {
		return nil, fmt.Errorf("scan book: %w", err)
	}

	if book.BookUUID == "" {
		return nil, fmt.Errorf("book with ISBN13 %s not found", isbn13)
	}
	return &book, nil
}

// ListBooks returns the books matching the given filter.
func (s *CouchDBStore) ListBooks(ctx context.Context, filter BookFilter) ([]models.Book, error) {
	booksDB := s.dbHandle(ctx, couchDBName("Books"))
	rows, err := booksDB.AllDocs(ctx, kivik.Options{"include_docs": true})
	if err != nil {
		return nil, fmt.Errorf("all docs: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	var books []models.Book
	for rows.Next() {
		if strings.HasPrefix(rows.ID(), "_design/") {
			continue // a design document, not a library entity
		}
		var book models.Book
		if err := rows.ScanDoc(&book); err != nil {
			return nil, fmt.Errorf("scan book: %w", err)
		}

		if filter.CheckedInOnly && !book.IsCheckedIn {
			continue
		}
		if filter.CheckedOutOnly && book.IsCheckedIn {
			continue
		}
		if filter.MissingOnly && !book.IsMissing {
			continue
		}
		if filter.Location != "" && book.LastLocation != filter.Location {
			continue
		}

		books = append(books, book)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows error: %w", err)
	}

	if books == nil {
		books = []models.Book{}
	}
	return books, nil
}

// UpdateBook saves changes to a book.
func (s *CouchDBStore) UpdateBook(ctx context.Context, book *models.Book) error {
	booksDB := s.dbHandle(ctx, couchDBName("Books"))

	row := booksDB.Get(ctx, book.BookUUID)
	if row.Err != nil {
		return s.rowErr("book not found", row.Err)
	}

	var existing map[string]any
	if err := row.ScanDoc(&existing); err != nil {
		return fmt.Errorf("scan existing book: %w", err)
	}

	book.UpdatedAt = time.Now()
	payload := bookToMap(book)
	// Preserve the server-managed spine colour: it is computed from the
	// cover image and never carried meaningfully in client payloads.
	if v, ok := existing["spine_colour"]; ok {
		payload["spine_colour"] = v
	}
	if rev, ok := existing["_rev"].(string); ok {
		payload["_rev"] = rev
	}

	_, err := booksDB.Put(ctx, book.BookUUID, payload)
	return err
}

// UpdateBookSpineColour updates only the computed spine colour field,
// preserving all other document fields and leaving updated_at untouched.
func (s *CouchDBStore) UpdateBookSpineColour(ctx context.Context, bookUUID, colour string) error {
	booksDB := s.dbHandle(ctx, couchDBName("Books"))

	row := booksDB.Get(ctx, bookUUID)
	if row.Err != nil {
		return s.rowErr("book not found", row.Err)
	}

	var existing map[string]any
	if err := row.ScanDoc(&existing); err != nil {
		return fmt.Errorf("scan existing book: %w", err)
	}

	existing["spine_colour"] = colour

	_, err := booksDB.Put(ctx, bookUUID, existing)
	return err
}

// UpdateBookMissing flips only the is_missing flag, preserving all other
// document fields and leaving updated_at untouched (so stack ordering is
// stable) and so it does not perturb the spine/colour pipeline.
func (s *CouchDBStore) UpdateBookMissing(ctx context.Context, bookUUID string, isMissing bool) error {
	booksDB := s.dbHandle(ctx, couchDBName("Books"))

	row := booksDB.Get(ctx, bookUUID)
	if row.Err != nil {
		return s.rowErr("book not found", row.Err)
	}

	var existing map[string]any
	if err := row.ScanDoc(&existing); err != nil {
		return fmt.Errorf("scan existing book: %w", err)
	}

	existing["is_missing"] = isMissing

	_, err := booksDB.Put(ctx, bookUUID, existing)
	return err
}

// UpdateBookFitOverride flips only the fit_override flag, preserving all other
// document fields and leaving updated_at untouched (so stack ordering is stable).
func (s *CouchDBStore) UpdateBookFitOverride(ctx context.Context, bookUUID string, override bool) error {
	booksDB := s.dbHandle(ctx, couchDBName("Books"))

	row := booksDB.Get(ctx, bookUUID)
	if row.Err != nil {
		return s.rowErr("book not found", row.Err)
	}

	var existing map[string]any
	if err := row.ScanDoc(&existing); err != nil {
		return fmt.Errorf("scan existing book: %v", err)
	}

	existing["fit_override"] = override

	_, err := booksDB.Put(ctx, bookUUID, existing)
	return err
}

// DeleteBook removes the book with the given UUID.
func (s *CouchDBStore) DeleteBook(ctx context.Context, uuidStr string) error {
	booksDB := s.dbHandle(ctx, couchDBName("Books"))
	row := booksDB.Get(ctx, uuidStr)
	if row.Err != nil {
		return s.rowErr("book not found", row.Err)
	}

	var existing map[string]any
	if err := row.ScanDoc(&existing); err != nil {
		return fmt.Errorf("scan existing book: %w", err)
	}

	rev, _ := existing["_rev"].(string)
	_, err := booksDB.Delete(ctx, uuidStr, rev)
	return err
}

// SearchBooks returns the books matching the search query.
func (s *CouchDBStore) SearchBooks(ctx context.Context, q SearchQuery) ([]models.Book, error) {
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

func bookToMap(book *models.Book) map[string]any {
	return map[string]any{
		"type":              "book",
		"book_uuid":         book.BookUUID,
		"isbn13":            book.ISBN13,
		"asin":              book.ASIN,
		"asin_store":        book.ASINStore,
		"title":             book.Title,
		"authors":           book.Authors,
		"edition":           book.Edition,
		"publisher":         book.Publisher,
		"publisher_country": book.PublisherCountry,
		"language":          book.Language,
		"pages":             book.Pages,
		"spine_depth":       book.SpineDepth,
		"spine_length":      book.SpineLength,
		"spine_width":       book.SpineWidth,
		"is_checked_in":     book.IsCheckedIn,
		"is_missing":        book.IsMissing,
		"fit_override":      book.FitOverride,
		"needs_placement":   book.NeedsPlacement,
		"last_location":     book.LastLocation,
		"cover_url":         book.CoverURL,
		"spine_colour":      book.SpineColour,
		"created_at":        book.CreatedAt.Format(time.RFC3339),
		"updated_at":        book.UpdatedAt.Format(time.RFC3339),
	}
}

// --- Shelves (furniture pieces with grid layout) ---

// CreateShelf adds a shelf to the library.
func (s *CouchDBStore) CreateShelf(ctx context.Context, shelf *models.Shelf) error {
	if shelf.ShelfUUID == "" {
		shelf.ShelfUUID = uuid.New().String()
	}
	// The Go zero value would otherwise persist as an empty colour; fall back
	// to the canonical default so the canvas always has a colour.
	if shelf.FillColour == "" {
		shelf.FillColour = models.DefaultShelfFillColour
	}
	shelf.CreatedAt = time.Now()
	shelf.UpdatedAt = time.Now()

	payload := shelfToMap(shelf)
	_, err := s.dbHandle(ctx, couchDBName("Shelves")).Put(ctx, shelf.ShelfUUID, payload)
	return err
}

// GetShelfByUUID returns the shelf with the given UUID.
func (s *CouchDBStore) GetShelfByUUID(ctx context.Context, uuidStr string) (*models.Shelf, error) {
	row := s.dbHandle(ctx, couchDBName("Shelves")).Get(ctx, uuidStr)
	if row.Err != nil {
		return nil, s.rowErr("shelf not found", row.Err)
	}

	var shelf models.Shelf
	if err := row.ScanDoc(&shelf); err != nil {
		return nil, fmt.Errorf("scan shelf: %w", err)
	}
	return &shelf, nil
}

// ListShelves returns all shelves.
func (s *CouchDBStore) ListShelves(ctx context.Context) ([]models.Shelf, error) {
	rows, err := s.dbHandle(ctx, couchDBName("Shelves")).AllDocs(ctx, kivik.Options{"include_docs": true})
	if err != nil {
		return nil, fmt.Errorf("all docs: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	var shelves []models.Shelf
	for rows.Next() {
		if strings.HasPrefix(rows.ID(), "_design/") {
			continue // a design document, not a library entity
		}
		var shelf models.Shelf
		if err := rows.ScanDoc(&shelf); err != nil {
			return nil, fmt.Errorf("scan shelf: %w", err)
		}
		shelves = append(shelves, shelf)
	}

	if shelves == nil {
		shelves = []models.Shelf{}
	}
	return shelves, nil
}

// UpdateShelf saves changes to a shelf.
func (s *CouchDBStore) UpdateShelf(ctx context.Context, shelf *models.Shelf) error {
	db := s.dbHandle(ctx, couchDBName("Shelves"))

	row := db.Get(ctx, shelf.ShelfUUID)
	if row.Err != nil {
		return s.rowErr("shelf not found", row.Err)
	}

	var existing map[string]any
	if err := row.ScanDoc(&existing); err != nil {
		return fmt.Errorf("scan existing: %w", err)
	}

	shelf.UpdatedAt = time.Now()
	payload := shelfToMap(shelf)
	if rev, ok := existing["_rev"].(string); ok {
		payload["_rev"] = rev
	}

	_, err := db.Put(ctx, shelf.ShelfUUID, payload)
	return err
}

// DeleteShelfByUUID removes the shelf with the given UUID.
func (s *CouchDBStore) DeleteShelfByUUID(ctx context.Context, uuidStr string) error {
	db := s.dbHandle(ctx, couchDBName("Shelves"))

	// Delete the shelf's containers and their LED mappings first. The
	// listings use include_docs (a bare _all_docs row carries no body to
	// match on) and the two cascades keep separate ID lists.
	containerIDs, err := listDocIDs(ctx, s.dbHandle(ctx, couchDBName("Containers")), func(c models.Container) bool {
		return c.BelongsToShelf == uuidStr
	})
	if err != nil {
		log.Printf("Warning: could not list containers for shelf %s: %v", uuidStr, err)
	}
	for _, id := range containerIDs {
		if err := s.deleteDocByUUID(ctx, couchDBName("Containers"), id); err != nil {
			log.Printf("Warning: deleting container %s: %v", id, err)
		}
	}

	mappingIDs, err := listDocIDs(ctx, s.dbHandle(ctx, couchDBName("LEDMappings")), func(m models.LEDMapping) bool {
		for _, cid := range containerIDs {
			if m.BelongsToContainer == cid {
				return true
			}
		}
		return false
	})
	if err != nil {
		log.Printf("Warning: could not list LED mappings for shelf %s: %v", uuidStr, err)
	}
	for _, id := range mappingIDs {
		if err := s.deleteDocByUUID(ctx, couchDBName("LEDMappings"), id); err != nil {
			log.Printf("Warning: deleting LED mapping %s: %v", id, err)
		}
	}

	row := db.Get(ctx, uuidStr)
	if row.Err != nil {
		return s.rowErr("shelf", row.Err)
	}

	var existing map[string]any
	if err := row.ScanDoc(&existing); err != nil {
		return fmt.Errorf("scan existing: %w", err)
	}

	rev, _ := existing["_rev"].(string)
	_, err = db.Delete(ctx, uuidStr, rev)
	return err
}

func shelfToMap(shelf *models.Shelf) map[string]any {
	return map[string]any{
		"type":             "shelf",
		"shelf_uuid":       shelf.ShelfUUID,
		"letter":           shelf.Letter,
		"description":      shelf.Description,
		"width":            shelf.Width,
		"height":           shelf.Height,
		"depth":            shelf.Depth,
		"ignored":          shelf.Ignored,
		"image_url":        shelf.ImageURL,
		"photo_x":          shelf.PhotoX,
		"photo_y":          shelf.PhotoY,
		"photo_w":          shelf.PhotoW,
		"photo_h":          shelf.PhotoH,
		"fill_colour":      shelf.FillColour,
		"canvas_x":         shelf.CanvasX,
		"canvas_y":         shelf.CanvasY,
		"grid_rows":        shelf.GridRows,
		"grid_columns":     shelf.GridColumns,
		"fill_order":       shelf.FillOrder,
		"container_width":  shelf.ContainerWidth,
		"container_height": shelf.ContainerHeight,
		"container_depth":  shelf.ContainerDepth,
		"tab_order":        shelf.TabOrder,
		"created_at":       shelf.CreatedAt.Format(time.RFC3339),
		"updated_at":       shelf.UpdatedAt.Format(time.RFC3339),
	}
}

// --- Containers (individual cells within a shelf grid) ---

// CreateContainer adds a container.
func (s *CouchDBStore) CreateContainer(ctx context.Context, container *models.Container) error {
	if container.ContainerUUID == "" {
		container.ContainerUUID = uuid.New().String()
	}
	container.CreatedAt = time.Now()
	container.UpdatedAt = time.Now()

	payload := containerToMap(container)
	_, err := s.dbHandle(ctx, couchDBName("Containers")).Put(ctx, container.ContainerUUID, payload)
	return err
}

// GetContainerByUUID returns the container with the given UUID.
func (s *CouchDBStore) GetContainerByUUID(ctx context.Context, uuidStr string) (*models.Container, error) {
	row := s.dbHandle(ctx, couchDBName("Containers")).Get(ctx, uuidStr)
	if row.Err != nil {
		return nil, s.rowErr("container not found", row.Err)
	}

	var c models.Container
	if err := row.ScanDoc(&c); err != nil {
		return nil, fmt.Errorf("scan container: %w", err)
	}
	return &c, nil
}

// ListContainers returns all containers.
func (s *CouchDBStore) ListContainers(ctx context.Context) ([]models.Container, error) {
	rows, err := s.dbHandle(ctx, couchDBName("Containers")).AllDocs(ctx, kivik.Options{"include_docs": true})
	if err != nil {
		return nil, fmt.Errorf("all docs: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	var containers []models.Container
	for rows.Next() {
		if strings.HasPrefix(rows.ID(), "_design/") {
			continue // a design document, not a library entity
		}
		var c models.Container
		if err := rows.ScanDoc(&c); err != nil {
			return nil, fmt.Errorf("scan container: %w", err)
		}
		containers = append(containers, c)
	}

	if containers == nil {
		containers = []models.Container{}
	}
	return containers, nil
}

// UpdateContainer saves changes to a container.
func (s *CouchDBStore) UpdateContainer(ctx context.Context, container *models.Container) error {
	db := s.dbHandle(ctx, couchDBName("Containers"))

	row := db.Get(ctx, container.ContainerUUID)
	if row.Err != nil {
		return s.rowErr("container not found", row.Err)
	}

	var existing map[string]any
	if err := row.ScanDoc(&existing); err != nil {
		return fmt.Errorf("scan existing: %w", err)
	}

	container.UpdatedAt = time.Now()
	payload := containerToMap(container)
	if rev, ok := existing["_rev"].(string); ok {
		payload["_rev"] = rev
	}

	_, err := db.Put(ctx, container.ContainerUUID, payload)
	return err
}

// DeleteContainerByUUID removes the container with the given UUID.
func (s *CouchDBStore) DeleteContainerByUUID(ctx context.Context, uuidStr string) error {
	// Delete this container's LED mappings first (include_docs: a bare
	// _all_docs row carries no body, so the previous filter never matched).
	mappingIDs, err := listDocIDs(ctx, s.dbHandle(ctx, couchDBName("LEDMappings")), func(m models.LEDMapping) bool {
		return m.BelongsToContainer == uuidStr
	})
	if err != nil {
		log.Printf("Warning: could not list LED mappings for container %s: %v", uuidStr, err)
	}
	for _, id := range mappingIDs {
		if err := s.deleteDocByUUID(ctx, couchDBName("LEDMappings"), id); err != nil {
			log.Printf("Warning: deleting LED mapping %s: %v", id, err)
		}
	}

	db := s.dbHandle(ctx, couchDBName("Containers"))
	row := db.Get(ctx, uuidStr)
	if row.Err != nil {
		return s.rowErr("container", row.Err)
	}

	var existing map[string]any
	if err := row.ScanDoc(&existing); err != nil {
		return fmt.Errorf("scan existing: %w", err)
	}

	rev, _ := existing["_rev"].(string)
	_, err = db.Delete(ctx, uuidStr, rev)
	return err
}

func containerToMap(container *models.Container) map[string]any {
	return map[string]any{
		"type":               "container",
		"container_uuid":     container.ContainerUUID,
		"belongs_to_shelf":   container.BelongsToShelf,
		"grid_row":           container.GridRow,
		"grid_column":        container.GridColumn,
		"display_label":      container.DisplayLabel,
		"description":        container.Description,
		"width":              container.Width,
		"height":             container.Height,
		"depth":              container.Depth,
		"diagonal_edge":      container.DiagonalEdge,
		"canvas_x":           container.CanvasX,
		"canvas_y":           container.CanvasY,
		"canvas_w":           container.CanvasW,
		"canvas_h":           container.CanvasH,
		"adjusted_width_mm":  container.AdjustedWidthMM,
		"adjusted_height_mm": container.AdjustedHeightMM,
		// Span helpers normalise nil to 1, so documents always carry a
		// concrete integer (ScanDoc into *int treats a missing/zero key as
		// nil = single cell on legacy docs).
		"span_rows":  container.RowSpan(),
		"span_cols":  container.ColSpan(),
		"spanned_by": container.SpannedBy,
		"ignored":    container.Ignored,
		"created_at": container.CreatedAt.Format(time.RFC3339),
		"updated_at": container.UpdatedAt.Format(time.RFC3339),
	}
}

// UpdateCanvasPosition updates the canvas position for a container (stub for CouchDB).
func (s *CouchDBStore) UpdateCanvasPosition(ctx context.Context, containerUUID string, x, y, w, h float64) error {
	c, err := s.GetContainerByUUID(ctx, containerUUID)
	if err != nil {
		return err
	}
	c.CanvasX = x
	c.CanvasY = y
	c.CanvasW = w
	c.CanvasH = h
	return s.UpdateContainer(ctx, c)
}

// UpdateShelfImage updates the reference image URL for a shelf (stub for CouchDB).
func (s *CouchDBStore) UpdateShelfImage(ctx context.Context, shelfUUID string, imageURL string) error {
	shelf, err := s.GetShelfByUUID(ctx, shelfUUID)
	if err != nil {
		return err
	}
	shelf.ImageURL = imageURL
	return s.UpdateShelf(ctx, shelf)
}

// --- LED Mappings (pixel ranges mapped to containers) ---

// CreateLEDMapping adds an LED mapping.
func (s *CouchDBStore) CreateLEDMapping(ctx context.Context, mapping *models.LEDMapping) error {
	if mapping.MappingUUID == "" {
		mapping.MappingUUID = uuid.New().String()
	}

	payload := ledMappingToMap(mapping)
	_, err := s.dbHandle(ctx, couchDBName("LEDMappings")).Put(ctx, mapping.MappingUUID, payload)
	return err
}

// GetLEDMappingByUUID returns the LED mapping with the given UUID.
func (s *CouchDBStore) GetLEDMappingByUUID(ctx context.Context, uuidStr string) (*models.LEDMapping, error) {
	row := s.dbHandle(ctx, couchDBName("LEDMappings")).Get(ctx, uuidStr)
	if row.Err != nil {
		return nil, s.rowErr("led mapping not found", row.Err)
	}

	var m models.LEDMapping
	if err := row.ScanDoc(&m); err != nil {
		return nil, fmt.Errorf("scan mapping: %w", err)
	}
	return &m, nil
}

// ListLEDMappingsByContainer returns the LED mappings for a container.
func (s *CouchDBStore) ListLEDMappingsByContainer(ctx context.Context, containerUUID string) ([]models.LEDMapping, error) {
	db := s.dbHandle(ctx, couchDBName("LEDMappings"))

	// Try Mango Find first
	findQuery := map[string]any{
		"selector": map[string]string{"belongs_to_container": containerUUID},
		"sort":     []map[string]any{{"order_index": "asc"}},
	}

	rows, err := db.Find(ctx, findQuery)
	if err != nil {
		rows, err = db.AllDocs(ctx, kivik.Options{"include_docs": true})
		if err != nil {
			return nil, fmt.Errorf("all docs fallback: %w", err)
		}
	}
	defer rows.Close() //nolint:errcheck

	var mappings []models.LEDMapping
	for rows.Next() {
		if strings.HasPrefix(rows.ID(), "_design/") {
			continue // a design document, not a library entity
		}
		var m models.LEDMapping
		if err := rows.ScanDoc(&m); err != nil {
			continue
		}
		if m.BelongsToContainer == containerUUID {
			mappings = append(mappings, m)
		}
	}

	if mappings == nil {
		mappings = []models.LEDMapping{}
	}
	return mappings, nil
}

// ListLEDMappings returns every mapping in the library (Shelves-page summary).
func (s *CouchDBStore) ListLEDMappings(ctx context.Context) ([]models.LEDMapping, error) {
	db := s.dbHandle(ctx, couchDBName("LEDMappings"))

	rows, err := db.AllDocs(ctx, kivik.Options{"include_docs": true})
	if err != nil {
		return nil, fmt.Errorf("all docs: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	var mappings []models.LEDMapping
	for rows.Next() {
		if strings.HasPrefix(rows.ID(), "_design/") {
			continue // a design document, not a library entity
		}
		var m models.LEDMapping
		if err := rows.ScanDoc(&m); err != nil {
			continue
		}
		mappings = append(mappings, m)
	}
	if mappings == nil {
		mappings = []models.LEDMapping{}
	}
	return mappings, nil
}

// ListLEDMappingsByController returns the LED mappings for a controller.
func (s *CouchDBStore) ListLEDMappingsByController(ctx context.Context, controllerUUID string) ([]models.LEDMapping, error) {
	db := s.dbHandle(ctx, couchDBName("LEDMappings"))

	findQuery := map[string]any{
		"selector": map[string]string{"controller_uuid": controllerUUID},
		"sort":     []map[string]any{{"belongs_to_container": "asc"}, {"order_index": "asc"}},
	}

	rows, err := db.Find(ctx, findQuery)
	if err != nil {
		rows, err = db.AllDocs(ctx, kivik.Options{"include_docs": true})
		if err != nil {
			return nil, fmt.Errorf("all docs fallback: %w", err)
		}
	}
	defer rows.Close() //nolint:errcheck

	var mappings []models.LEDMapping
	for rows.Next() {
		if strings.HasPrefix(rows.ID(), "_design/") {
			continue // a design document, not a library entity
		}
		var m models.LEDMapping
		if err := rows.ScanDoc(&m); err != nil {
			continue
		}
		if m.ControllerUUID == controllerUUID {
			mappings = append(mappings, m)
		}
	}

	if mappings == nil {
		mappings = []models.LEDMapping{}
	}
	return mappings, nil
}

// UpdateLEDMapping saves changes to an LED mapping.
func (s *CouchDBStore) UpdateLEDMapping(ctx context.Context, mapping *models.LEDMapping) error {
	db := s.dbHandle(ctx, couchDBName("LEDMappings"))

	row := db.Get(ctx, mapping.MappingUUID)
	if row.Err != nil {
		return s.rowErr("led mapping not found", row.Err)
	}

	var existing map[string]any
	if err := row.ScanDoc(&existing); err != nil {
		return fmt.Errorf("scan existing: %w", err)
	}

	mapping.UpdatedAt = time.Now()
	payload := ledMappingToMap(mapping)
	if rev, ok := existing["_rev"].(string); ok {
		payload["_rev"] = rev
	}

	_, err := db.Put(ctx, mapping.MappingUUID, payload)
	return err
}

// DeleteLEDMappingByUUID removes the LED mapping with the given UUID.
func (s *CouchDBStore) DeleteLEDMappingByUUID(ctx context.Context, uuidStr string) error {
	db := s.dbHandle(ctx, couchDBName("LEDMappings"))
	row := db.Get(ctx, uuidStr)
	if row.Err != nil {
		return s.rowErr("led mapping not found", row.Err)
	}

	var existing map[string]any
	if err := row.ScanDoc(&existing); err != nil {
		return fmt.Errorf("scan existing: %w", err)
	}

	rev, _ := existing["_rev"].(string)
	_, err := db.Delete(ctx, uuidStr, rev)
	return err
}

// DeleteLEDMappingsByController removes every mapping the controller drives
// (abandoning it orphans them) and returns how many were removed.
func (s *CouchDBStore) DeleteLEDMappingsByController(ctx context.Context, controllerUUID string) (int, error) {
	ids, err := listDocIDs(ctx, s.dbHandle(ctx, couchDBName("LEDMappings")), func(m models.LEDMapping) bool {
		return m.ControllerUUID == controllerUUID
	})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		if err := s.deleteDocByUUID(ctx, couchDBName("LEDMappings"), id); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func ledMappingToMap(mapping *models.LEDMapping) map[string]any {
	return map[string]any{
		"type":                 "led_mapping",
		"mapping_uuid":         mapping.MappingUUID,
		"belongs_to_container": mapping.BelongsToContainer,
		"controller_uuid":      mapping.ControllerUUID,
		"pixel_start":          mapping.PixelStart,
		"pixel_end":            mapping.PixelEnd,
		"output":               mapping.Output,
		"position":             mapping.Position,
		"layout":               mapping.Layout,
		"order_index":          mapping.OrderIndex,
		"pixel_pitch_mm":       mapping.PixelPitchMM,
		"strip_width_mm":       mapping.StripWidthMM,
		"strip_height_mm":      mapping.StripHeightMM,
		"strip_length_mm":      mapping.StripLengthMM,
		"mount_offset_x":       mapping.MountOffsetX,
		"mount_offset_y":       mapping.MountOffsetY,
		"leds_per_m":           mapping.LedPerM,
		"px_per_m":             mapping.PxPerM,
		"created_at":           mapping.CreatedAt.Format(time.RFC3339),
		"updated_at":           mapping.UpdatedAt.Format(time.RFC3339),
	}
}

// --- LED Controllers (WLED devices on the network) ---

// CreateLEDController adds an LED controller.
func (s *CouchDBStore) CreateLEDController(ctx context.Context, ctrl *models.LEDController) error {
	if ctrl.ControllerUUID == "" {
		ctrl.ControllerUUID = uuid.New().String()
	}
	if ctrl.ControllerType == "" {
		ctrl.ControllerType = models.LEDControllerWLED
	}
	ctrl.CreatedAt = time.Now()
	ctrl.UpdatedAt = time.Now()

	payload := ledControllerToMap(ctrl)
	_, err := s.dbHandle(ctx, couchDBName("LEDControllers")).Put(ctx, ctrl.ControllerUUID, payload)
	return err
}

// GetLEDControllerByUUID returns the LED controller with the given UUID.
func (s *CouchDBStore) GetLEDControllerByUUID(ctx context.Context, uuidStr string) (*models.LEDController, error) {
	row := s.dbHandle(ctx, couchDBName("LEDControllers")).Get(ctx, uuidStr)
	if row.Err != nil {
		return nil, s.rowErr("led controller not found", row.Err)
	}

	var ctrl models.LEDController
	if err := row.ScanDoc(&ctrl); err != nil {
		return nil, fmt.Errorf("scan controller: %w", err)
	}
	return &ctrl, nil
}

// ListLEDControllers returns all LED controllers.
func (s *CouchDBStore) ListLEDControllers(ctx context.Context) ([]models.LEDController, error) {
	rows, err := s.dbHandle(ctx, couchDBName("LEDControllers")).AllDocs(ctx, kivik.Options{"include_docs": true})
	if err != nil {
		return nil, fmt.Errorf("all docs: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	var controllers []models.LEDController
	for rows.Next() {
		if strings.HasPrefix(rows.ID(), "_design/") {
			continue // a design document, not a library entity
		}
		var ctrl models.LEDController
		if err := rows.ScanDoc(&ctrl); err != nil {
			return nil, fmt.Errorf("scan controller: %w", err)
		}
		// Only return WLED controllers (discovered via mDNS)
		if ctrl.ControllerType == models.LEDControllerWLED {
			controllers = append(controllers, ctrl)
		}
	}

	if controllers == nil {
		controllers = []models.LEDController{}
	}
	return controllers, nil
}

// UpdateLEDController saves changes to an LED controller.
func (s *CouchDBStore) UpdateLEDController(ctx context.Context, ctrl *models.LEDController) error {
	db := s.dbHandle(ctx, couchDBName("LEDControllers"))

	row := db.Get(ctx, ctrl.ControllerUUID)
	if row.Err != nil {
		return s.rowErr("led controller not found", row.Err)
	}

	var existing map[string]any
	if err := row.ScanDoc(&existing); err != nil {
		return fmt.Errorf("scan existing: %w", err)
	}

	ctrl.UpdatedAt = time.Now()
	payload := ledControllerToMap(ctrl)
	if rev, ok := existing["_rev"].(string); ok {
		payload["_rev"] = rev
	}

	_, err := db.Put(ctx, ctrl.ControllerUUID, payload)
	return err
}

// DeleteLEDController removes the LED controller with the given UUID.
func (s *CouchDBStore) DeleteLEDController(ctx context.Context, uuidStr string) error {
	db := s.dbHandle(ctx, couchDBName("LEDControllers"))
	row := db.Get(ctx, uuidStr)
	if row.Err != nil {
		return s.rowErr("led controller not found", row.Err)
	}

	var existing map[string]any
	if err := row.ScanDoc(&existing); err != nil {
		return fmt.Errorf("scan existing: %w", err)
	}

	rev, _ := existing["_rev"].(string)
	_, err := db.Delete(ctx, uuidStr, rev)
	return err
}

func ledControllerToMap(ctrl *models.LEDController) map[string]any {
	return map[string]any{
		"type":              "led_controller",
		"controller_uuid":   ctrl.ControllerUUID,
		"name":              ctrl.Name,
		"avahi_name":        ctrl.AvahiName,
		"lan_url":           ctrl.LANURL,
		"controller_type":   string(ctrl.ControllerType),
		"connection_type":   ctrl.ConnectionType,
		"connected":         ctrl.Connected,
		"pixel_count":       ctrl.PixelCount,
		"configured":        ctrl.Configured,
		"confirmed_outputs": ctrl.ConfirmedOutputs,
		"effect_table":      ctrl.EffectTable,
		"created_at":        ctrl.CreatedAt.Format(time.RFC3339),
		"updated_at":        ctrl.UpdatedAt.Format(time.RFC3339),
	}
}

// --- Transactions ---

// CreateTransaction records a book transaction.
func (s *CouchDBStore) CreateTransaction(ctx context.Context, tx *models.BookTransaction) error {
	if tx.TransactionUUID == "" {
		tx.TransactionUUID = uuid.New().String()
	}

	payload := transactionToMap(tx)
	_, err := s.dbHandle(ctx, couchDBName("Transactions")).Put(ctx, tx.TransactionUUID, payload)
	return err
}

// GetTransactionsByBook returns the transactions for a book.
func (s *CouchDBStore) GetTransactionsByBook(ctx context.Context, bookUUID string) ([]models.BookTransaction, error) {
	db := s.dbHandle(ctx, couchDBName("Transactions"))

	findQuery := map[string]any{
		"selector": map[string]string{"book_uuid": bookUUID},
		"sort":     []map[string]any{{"timestamp": "desc"}},
	}

	rows, err := db.Find(ctx, findQuery)
	if err != nil {
		rows, err = db.AllDocs(ctx, kivik.Options{"include_docs": true})
		if err != nil {
			return nil, fmt.Errorf("all docs fallback: %w", err)
		}
	}
	defer rows.Close() //nolint:errcheck

	var transactions []models.BookTransaction
	for rows.Next() {
		var t models.BookTransaction
		if err := rows.ScanDoc(&t); err != nil {
			continue
		}
		if t.BookUUID == bookUUID {
			transactions = append(transactions, t)
		}
	}

	if transactions == nil {
		transactions = []models.BookTransaction{}
	}
	return transactions, nil
}

// The "type" key carries the transaction's own type value (checkin /
// checkout / …): the model's Type field unmarshals from "type", so a
// document-kind discriminator there would be clobbered on read.
func transactionToMap(tx *models.BookTransaction) map[string]any {
	return map[string]any{
		"type":             tx.Type,
		"transaction_uuid": tx.TransactionUUID,
		"book_uuid":        tx.BookUUID,
		"description":      tx.Description,
		"user":             tx.User,
		"timezone":         tx.Timezone,
		"timestamp":        tx.Timestamp.Format(time.RFC3339),
	}
}

// --- System Logs ---

// CreateSystemLog records a system log entry.
func (s *CouchDBStore) CreateSystemLog(ctx context.Context, logEntry *models.SystemLog) error {
	if logEntry.LogUUID == "" {
		logEntry.LogUUID = uuid.New().String()
	}

	payload := systemLogToMap(logEntry)
	_, err := s.dbHandle(ctx, couchDBName("SystemLogs")).Put(ctx, logEntry.LogUUID, payload)
	return err
}

// The "type" key carries the log's own type value (alert / status / …):
// the model's Type field unmarshals from "type", so a document-kind
// discriminator there would be clobbered on read.
func systemLogToMap(logEntry *models.SystemLog) map[string]any {
	return map[string]any{
		"type":      logEntry.Type,
		"log_uuid":  logEntry.LogUUID,
		"notes":     logEntry.Notes,
		"timestamp": logEntry.Timestamp.Format(time.RFC3339),
	}
}

// --- Users ---

// CreateUser adds a user.
func (s *CouchDBStore) CreateUser(ctx context.Context, user *models.User) error {
	if user.UserUUID == "" {
		user.UserUUID = uuid.New().String()
	}

	payload := userToMap(user)
	_, err := s.dbHandle(ctx, couchDBName("Users")).Put(ctx, user.UserUUID, payload)
	return err
}

// GetUserByUUID returns the user with the given UUID.
func (s *CouchDBStore) GetUserByUUID(ctx context.Context, uuidStr string) (*models.User, error) {
	row := s.dbHandle(ctx, couchDBName("Users")).Get(ctx, uuidStr)
	if row.Err != nil {
		return nil, s.rowErr("user not found", row.Err)
	}

	var user models.User
	if err := row.ScanDoc(&user); err != nil {
		return nil, fmt.Errorf("scan user: %w", err)
	}
	return &user, nil
}

// GetUserByUsername returns the user with the given username.
func (s *CouchDBStore) GetUserByUsername(ctx context.Context, username string) (*models.User, error) {
	rows, err := s.dbHandle(ctx, couchDBName("Users")).AllDocs(ctx, kivik.Options{"include_docs": true})
	if err != nil {
		return nil, fmt.Errorf("all docs: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	for rows.Next() {
		if strings.HasPrefix(rows.ID(), "_design/") {
			continue // a design document, not a library entity
		}
		var u models.User
		if err := rows.ScanDoc(&u); err != nil {
			continue
		}
		if u.Username == username {
			return &u, nil
		}
	}

	return nil, fmt.Errorf("user %q not found", username)
}

// ListUsers returns all users.
func (s *CouchDBStore) ListUsers(ctx context.Context) ([]models.User, error) {
	rows, err := s.dbHandle(ctx, couchDBName("Users")).AllDocs(ctx, kivik.Options{"include_docs": true})
	if err != nil {
		return nil, fmt.Errorf("all docs: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	var users []models.User
	for rows.Next() {
		if strings.HasPrefix(rows.ID(), "_design/") {
			continue // a design document, not a library entity
		}
		var u models.User
		if err := rows.ScanDoc(&u); err != nil {
			return nil, fmt.Errorf("scan user: %w", err)
		}
		users = append(users, u)
	}

	if users == nil {
		users = []models.User{}
	}
	return users, nil
}

// UpdateUser saves changes to a user.
func (s *CouchDBStore) UpdateUser(ctx context.Context, user *models.User) error {
	db := s.dbHandle(ctx, couchDBName("Users"))

	row := db.Get(ctx, user.UserUUID)
	if row.Err != nil {
		return s.rowErr("user not found", row.Err)
	}

	var existing map[string]any
	if err := row.ScanDoc(&existing); err != nil {
		return fmt.Errorf("scan existing: %w", err)
	}

	payload := userToMap(user)
	if rev, ok := existing["_rev"].(string); ok {
		payload["_rev"] = rev
	}

	_, err := db.Put(ctx, user.UserUUID, payload)
	return err
}

// DeleteUserByUUID removes the user with the given UUID.
func (s *CouchDBStore) DeleteUserByUUID(ctx context.Context, uuidStr string) error {
	db := s.dbHandle(ctx, couchDBName("Users"))
	row := db.Get(ctx, uuidStr)
	if row.Err != nil {
		return s.rowErr("user not found", row.Err)
	}

	var existing map[string]any
	if err := row.ScanDoc(&existing); err != nil {
		return fmt.Errorf("scan existing: %w", err)
	}

	rev, _ := existing["_rev"].(string)
	_, err := db.Delete(ctx, uuidStr, rev)
	return err
}

func userToMap(user *models.User) map[string]any {
	return map[string]any{
		"type":             "user",
		"user_uuid":        user.UserUUID,
		"username":         user.Username,
		"email_address":    user.EmailAddress,
		"first_name":       user.FirstName,
		"last_name":        user.LastName,
		"password_hash":    user.PasswordHash,
		"permission_level": user.PermissionLevel,
		"timezone":         user.Timezone,
		"moodlight_hex":    user.MoodLightHex,
		"created_at":       user.CreatedAt.Format(time.RFC3339),
		"last_seen":        user.LastSeen.Format(time.RFC3339),
	}
}

// --- Aggregate Stats ---

// GetLibraryStats returns aggregate library statistics.
func (s *CouchDBStore) GetLibraryStats(ctx context.Context) (*models.LibraryStats, error) {
	stats := &models.LibraryStats{}

	// Totals come from _all_docs (skipping design documents) rather than the
	// database Stats() doc_count, so every backend counts the same thing:
	// live, non-design documents. At personal-library scale the extra
	// round trips are negligible and the counts stay exact.
	countDocs := func(entity string) (int, error) {
		rows, err := s.dbHandle(ctx, couchDBName(entity)).AllDocs(ctx)
		if err != nil {
			return 0, fmt.Errorf("stats %s: %w", entity, err)
		}
		defer rows.Close() //nolint:errcheck
		n := 0
		for rows.Next() {
			if strings.HasPrefix(rows.ID(), "_design/") {
				continue
			}
			n++
		}
		if err := rows.Err(); err != nil {
			return 0, fmt.Errorf("stats %s: %w", entity, err)
		}
		return n, nil
	}

	var err error
	if stats.TotalBooks, err = countDocs("Books"); err != nil {
		return nil, err
	}
	if stats.TotalShelves, err = countDocs("Shelves"); err != nil {
		return nil, err
	}
	if stats.TotalContainers, err = countDocs("Containers"); err != nil {
		return nil, err
	}

	bookRows, err := s.dbHandle(ctx, couchDBName("Books")).AllDocs(ctx, kivik.Options{"include_docs": true})
	if err != nil {
		return nil, fmt.Errorf("stats books: %w", err)
	}
	defer bookRows.Close() //nolint:errcheck

	// The flag counters mirror the SQLite definitions exactly: a missing
	// book that was also checked out counts as checked-out AND missing, and
	// is never double-subtracted from CheckedIn.
	var checkedOut, checkedIn, missing, awaiting int
	for bookRows.Next() {
		if strings.HasPrefix(bookRows.ID(), "_design/") {
			continue // a design document, not a library entity
		}
		var book models.Book
		if err := bookRows.ScanDoc(&book); err != nil {
			continue
		}
		if !book.IsCheckedIn {
			checkedOut++
		}
		if book.IsCheckedIn && !book.IsMissing {
			checkedIn++
		}
		if book.IsMissing {
			missing++
		}
		// InboxCount is the books the Inbox page lists: awaiting attention
		// (no location, missing, or checked in awaiting shelving).
		if book.LastLocation == "" || book.IsMissing || book.NeedsPlacement {
			awaiting++
		}
	}
	if err := bookRows.Err(); err != nil {
		return nil, fmt.Errorf("stats books: %w", err)
	}
	stats.CheckedOut = checkedOut
	stats.CheckedIn = checkedIn
	stats.Missing = missing
	stats.InboxCount = awaiting

	return stats, nil
}

// destroyDatabaseNames lists every database the store creates, paired with a
// user-facing label for staged-destroy progress reporting.
var destroyDatabaseNames = []struct {
	Name  string
	Label string
}{
	{couchDBName("CouchDBConfig"), "CouchDB configuration"}, // the wizard's backend choice
	{couchDBName("Books"), "Books"},
	{couchDBName("Shelves"), "Shelves"},
	{couchDBName("Containers"), "Containers"},
	{couchDBName("LEDMappings"), "LED mappings"},
	{couchDBName("LEDControllers"), "LED controllers"},
	{couchDBName("Transactions"), "Transactions"},
	{couchDBName("SystemLogs"), "System logs"},
	{couchDBName("Users"), "Users"},
	{couchDBName("Config"), "Library settings"},
	{couchDBName("WLEDSettings"), "WLED settings"},
}

// DestroyStaged wipes all data and resets the database to its initial state,
// reporting progress through report (step, total, label): one step per
// database plus the final reinitialize. A nil report runs the plain
// one-shot destroy.
func (s *CouchDBStore) DestroyStaged(ctx context.Context, report func(step int, total int, label string)) error {
	total := len(destroyDatabaseNames) + 1 // the final reinitialize step

	// A missing database is expected (nothing to drop); any other failure
	// means the server is not usable and must surface.
	var failures []string
	for i, db := range destroyDatabaseNames {
		if report != nil {
			report(i+1, total, fmt.Sprintf("Dropping the %s database", db.Label))
		}
		if err := s.client.DestroyDB(ctx, db.Name); err != nil {
			if kivik.StatusCode(err) == http.StatusNotFound {
				continue
			}
			failures = append(failures, fmt.Sprintf("%s: %v", db.Name, err))
		}
	}
	if len(failures) > 0 {
		return fmt.Errorf("couchdb destroy: %s \u2014 %d database(s) could not be dropped (first: %v)", s.addr, len(failures), failures[0])
	}

	// Re-initialize with fresh schema and databases
	if report != nil {
		report(total, total, "Reinitializing the library")
	}
	if err := s.Initialize(ctx); err != nil {
		return fmt.Errorf("couchdb destroy: failed to reinitialize databases: %w", err)
	}

	log.Printf("CouchDB databases destroyed and reinitialized")
	return nil
}

// Destroy wipes all data and resets the database to its initial state.
// For CouchDB, this drops all databases and recreates them with a fresh schema.
func (s *CouchDBStore) Destroy(ctx context.Context) error {
	return s.DestroyStaged(ctx, nil)
}
