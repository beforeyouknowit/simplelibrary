package database

// Bounded retry + backoff for fire-and-forget database callers.
//
// Scope (deliberate): the decorator is passed ONLY to the background
// services — the WLED manager, mDNS discovery, and the Home Assistant
// client — whose goroutines persist state and poll stats from
// fire-and-forget loops that must ride through flaky LAN connections
// (the Pi-deployment case) without wedging. Synchronous request paths
// use the raw store: a user's check-in should fail fast and honestly,
// not sit through backoff.
//
// This decorator is also the seam a future offline write queue would
// slot into: swap run() for a persist-and-replay implementation and
// nothing upstream changes.

import (
	"context"
	"errors"
	"log"
	"math/rand"
	"net/http"
	"net/url"
	"time"

	"simplelibrary/models"
)

// RetryPolicy bounds how often a failed database operation is retried and
// how long the backoff may last.
type RetryPolicy struct {
	// Attempts is the total number of tries (1 = never retry).
	Attempts int
	// BaseDelay is the backoff after the first failure; it doubles after
	// each subsequent failure (capped at MaxDelay) with jitter applied.
	BaseDelay time.Duration
	// MaxDelay caps each individual wait.
	MaxDelay time.Duration
}

// BackgroundRetry is the policy for fire-and-forget services: three
// attempts with ~0.5 s → ~1 s waits ride through a brief network blip; a
// dependency that is truly down costs at most a couple of seconds of
// backoff before the caller logs and drops the update (and the next 30 s
// ticker / reconnect cycle simply tries again).
var BackgroundRetry = RetryPolicy{
	Attempts:  3,
	BaseDelay: 500 * time.Millisecond,
	MaxDelay:  5 * time.Second,
}

// statusCoder mirrors the (unexported) interface the kivik core uses to
// read an error's HTTP status. An error that carries a status code came
// from the HTTP layer; one that does not is an application-level failure.
type statusCoder interface{ StatusCode() int }

// isRetryable reports whether a failed database operation is worth a
// bounded retry:
//   - a transport failure (dial refused, timeout, connection reset) — the
//     request never completed, so repeating it is safe. The couchdb
//     driver surfaces these as *url.Error or as a 502;
//   - a server-side failure (5xx — the server is overloaded or errored) —
//     CouchDB may well recover on the next attempt.
//
// Application-level 4xx (not found, conflict, bad request) and
// non-HTTP errors (a failed scan, a missing doc id) are never retried:
// repeating them cannot possibly succeed.
func isRetryable(err error) bool {
	if err == nil {
		return false
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		return true
	}
	var sc statusCoder
	if !errors.As(err, &sc) {
		return false
	}
	switch sc.StatusCode() {
	case http.StatusBadGateway, http.StatusInternalServerError, http.StatusServiceUnavailable:
		return true
	}
	return false
}

// ResilientStore decorates a Store with bounded retry + backoff
// (BackgroundRetry by default).
type ResilientStore struct {
	inner  Store
	policy RetryPolicy
}

var _ Store = &ResilientStore{}

// NewResilientStore wraps inner with BackgroundRetry. It is a no-op in
// behaviour for backends whose failures never classify as retryable (e.g.
// local SQLite), so it is safe to pass to any Store.
func NewResilientStore(inner Store) Store {
	return &ResilientStore{inner: inner, policy: BackgroundRetry}
}

// run executes fn with the store's policy: a retryable failure waits a
// jittered, capped backoff (observing ctx) and tries again; a
// non-retryable failure or a cancelled context returns immediately with
// the last error. fn must not hold caller-visible state across attempts
// beyond the operation's own inputs.
func (s *ResilientStore) run(ctx context.Context, op string, fn func() error) error {
	p := s.policy
	if p.Attempts < 1 {
		p.Attempts = 1
	}
	if p.BaseDelay <= 0 {
		p.BaseDelay = time.Millisecond
	}
	if p.MaxDelay < p.BaseDelay {
		p.MaxDelay = p.BaseDelay
	}

	var last error
	for attempt := 1; attempt <= p.Attempts; attempt++ {
		if err := ctx.Err(); err != nil {
			if last == nil {
				return err
			}
			return last
		}
		last = fn()
		if last == nil {
			return nil
		}
		if !isRetryable(last) || attempt == p.Attempts {
			return last
		}

		delay := p.BaseDelay
		for i := 1; i < attempt; i++ {
			delay *= 2
			if delay >= p.MaxDelay {
				delay = p.MaxDelay
				break
			}
		}
		// Jitter keeps a fleet of retrying services from hammering a
		// recovering server in lockstep: uniform in [delay/2, delay].
		wait := delay/2 + time.Duration(rand.Int63n(int64(delay)/2))
		if wait < time.Millisecond {
			wait = time.Millisecond
		}
		log.Printf("resilience: %s failed (attempt %d/%d): %v — retrying in %s",
			op, attempt, p.Attempts, last, wait)

		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return last
		}
	}
	return last
}

// --- Lifecycle: plain delegation (boot/shutdown must fail or finish
// honestly; retrying them adds nothing) ---

func (s *ResilientStore) Initialize(ctx context.Context) error {
	return s.inner.Initialize(ctx)
}

func (s *ResilientStore) Close(ctx context.Context) error {
	return s.inner.Close(ctx)
}

func (s *ResilientStore) Destroy(ctx context.Context) error {
	return s.inner.Destroy(ctx)
}

func (s *ResilientStore) BackendType() string {
	return s.inner.BackendType()
}

// --- Library Config ---

func (s *ResilientStore) GetLibraryConfig(ctx context.Context) (*models.LibraryConfig, error) {
	var out *models.LibraryConfig
	err := s.run(ctx, "GetLibraryConfig", func() error {
		var e error
		out, e = s.inner.GetLibraryConfig(ctx)
		return e
	})
	return out, err
}

func (s *ResilientStore) SaveLibraryConfig(ctx context.Context, config *models.LibraryConfig) error {
	return s.run(ctx, "SaveLibraryConfig", func() error {
		return s.inner.SaveLibraryConfig(ctx, config)
	})
}

// --- WLED Settings ---

func (s *ResilientStore) GetWLEDSettings(ctx context.Context) (*models.WLEDSettings, error) {
	var out *models.WLEDSettings
	err := s.run(ctx, "GetWLEDSettings", func() error {
		var e error
		out, e = s.inner.GetWLEDSettings(ctx)
		return e
	})
	return out, err
}

func (s *ResilientStore) SaveWLEDSettings(ctx context.Context, settings *models.WLEDSettings) error {
	return s.run(ctx, "SaveWLEDSettings", func() error {
		return s.inner.SaveWLEDSettings(ctx, settings)
	})
}

// --- CouchDB Connection Config ---

func (s *ResilientStore) GetCouchDBConfig(ctx context.Context) (*models.CouchDBConfig, error) {
	var out *models.CouchDBConfig
	err := s.run(ctx, "GetCouchDBConfig", func() error {
		var e error
		out, e = s.inner.GetCouchDBConfig(ctx)
		return e
	})
	return out, err
}

func (s *ResilientStore) SaveCouchDBConfig(ctx context.Context, config *models.CouchDBConfig) error {
	return s.run(ctx, "SaveCouchDBConfig", func() error {
		return s.inner.SaveCouchDBConfig(ctx, config)
	})
}

// --- Books ---

func (s *ResilientStore) CreateBook(ctx context.Context, book *models.Book) error {
	return s.run(ctx, "CreateBook", func() error {
		return s.inner.CreateBook(ctx, book)
	})
}

func (s *ResilientStore) GetBookByUUID(ctx context.Context, uuid string) (*models.Book, error) {
	var out *models.Book
	err := s.run(ctx, "GetBookByUUID", func() error {
		var e error
		out, e = s.inner.GetBookByUUID(ctx, uuid)
		return e
	})
	return out, err
}

func (s *ResilientStore) GetBookByISBN13(ctx context.Context, isbn13 string) (*models.Book, error) {
	var out *models.Book
	err := s.run(ctx, "GetBookByISBN13", func() error {
		var e error
		out, e = s.inner.GetBookByISBN13(ctx, isbn13)
		return e
	})
	return out, err
}

func (s *ResilientStore) ListBooks(ctx context.Context, filter BookFilter) ([]models.Book, error) {
	var out []models.Book
	err := s.run(ctx, "ListBooks", func() error {
		var e error
		out, e = s.inner.ListBooks(ctx, filter)
		return e
	})
	return out, err
}

func (s *ResilientStore) UpdateBook(ctx context.Context, book *models.Book) error {
	return s.run(ctx, "UpdateBook", func() error {
		return s.inner.UpdateBook(ctx, book)
	})
}

func (s *ResilientStore) UpdateBookSpineColour(ctx context.Context, bookUUID, colour string) error {
	return s.run(ctx, "UpdateBookSpineColour", func() error {
		return s.inner.UpdateBookSpineColour(ctx, bookUUID, colour)
	})
}

func (s *ResilientStore) UpdateBookMissing(ctx context.Context, bookUUID string, isMissing bool) error {
	return s.run(ctx, "UpdateBookMissing", func() error {
		return s.inner.UpdateBookMissing(ctx, bookUUID, isMissing)
	})
}

func (s *ResilientStore) UpdateBookFitOverride(ctx context.Context, bookUUID string, override bool) error {
	return s.run(ctx, "UpdateBookFitOverride", func() error {
		return s.inner.UpdateBookFitOverride(ctx, bookUUID, override)
	})
}

func (s *ResilientStore) DeleteBook(ctx context.Context, uuid string) error {
	return s.run(ctx, "DeleteBook", func() error {
		return s.inner.DeleteBook(ctx, uuid)
	})
}

func (s *ResilientStore) SearchBooks(ctx context.Context, q SearchQuery) ([]models.Book, error) {
	var out []models.Book
	err := s.run(ctx, "SearchBooks", func() error {
		var e error
		out, e = s.inner.SearchBooks(ctx, q)
		return e
	})
	return out, err
}

// --- Shelves ---

func (s *ResilientStore) CreateShelf(ctx context.Context, shelf *models.Shelf) error {
	return s.run(ctx, "CreateShelf", func() error {
		return s.inner.CreateShelf(ctx, shelf)
	})
}

func (s *ResilientStore) GetShelfByUUID(ctx context.Context, uuid string) (*models.Shelf, error) {
	var out *models.Shelf
	err := s.run(ctx, "GetShelfByUUID", func() error {
		var e error
		out, e = s.inner.GetShelfByUUID(ctx, uuid)
		return e
	})
	return out, err
}

func (s *ResilientStore) ListShelves(ctx context.Context) ([]models.Shelf, error) {
	var out []models.Shelf
	err := s.run(ctx, "ListShelves", func() error {
		var e error
		out, e = s.inner.ListShelves(ctx)
		return e
	})
	return out, err
}

func (s *ResilientStore) UpdateShelf(ctx context.Context, shelf *models.Shelf) error {
	return s.run(ctx, "UpdateShelf", func() error {
		return s.inner.UpdateShelf(ctx, shelf)
	})
}

func (s *ResilientStore) DeleteShelfByUUID(ctx context.Context, uuid string) error {
	return s.run(ctx, "DeleteShelfByUUID", func() error {
		return s.inner.DeleteShelfByUUID(ctx, uuid)
	})
}

// --- Containers ---

func (s *ResilientStore) CreateContainer(ctx context.Context, container *models.Container) error {
	return s.run(ctx, "CreateContainer", func() error {
		return s.inner.CreateContainer(ctx, container)
	})
}

func (s *ResilientStore) GetContainerByUUID(ctx context.Context, uuid string) (*models.Container, error) {
	var out *models.Container
	err := s.run(ctx, "GetContainerByUUID", func() error {
		var e error
		out, e = s.inner.GetContainerByUUID(ctx, uuid)
		return e
	})
	return out, err
}

func (s *ResilientStore) ListContainers(ctx context.Context) ([]models.Container, error) {
	var out []models.Container
	err := s.run(ctx, "ListContainers", func() error {
		var e error
		out, e = s.inner.ListContainers(ctx)
		return e
	})
	return out, err
}

func (s *ResilientStore) UpdateContainer(ctx context.Context, container *models.Container) error {
	return s.run(ctx, "UpdateContainer", func() error {
		return s.inner.UpdateContainer(ctx, container)
	})
}

func (s *ResilientStore) DeleteContainerByUUID(ctx context.Context, uuid string) error {
	return s.run(ctx, "DeleteContainerByUUID", func() error {
		return s.inner.DeleteContainerByUUID(ctx, uuid)
	})
}

func (s *ResilientStore) UpdateCanvasPosition(ctx context.Context, containerUUID string, x, y, w, h float64) error {
	return s.run(ctx, "UpdateCanvasPosition", func() error {
		return s.inner.UpdateCanvasPosition(ctx, containerUUID, x, y, w, h)
	})
}

func (s *ResilientStore) UpdateShelfImage(ctx context.Context, shelfUUID string, imageURL string) error {
	return s.run(ctx, "UpdateShelfImage", func() error {
		return s.inner.UpdateShelfImage(ctx, shelfUUID, imageURL)
	})
}

// --- LED Mappings ---

func (s *ResilientStore) CreateLEDMapping(ctx context.Context, mapping *models.LEDMapping) error {
	return s.run(ctx, "CreateLEDMapping", func() error {
		return s.inner.CreateLEDMapping(ctx, mapping)
	})
}

func (s *ResilientStore) GetLEDMappingByUUID(ctx context.Context, uuid string) (*models.LEDMapping, error) {
	var out *models.LEDMapping
	err := s.run(ctx, "GetLEDMappingByUUID", func() error {
		var e error
		out, e = s.inner.GetLEDMappingByUUID(ctx, uuid)
		return e
	})
	return out, err
}

func (s *ResilientStore) ListLEDMappingsByContainer(ctx context.Context, containerUUID string) ([]models.LEDMapping, error) {
	var out []models.LEDMapping
	err := s.run(ctx, "ListLEDMappingsByContainer", func() error {
		var e error
		out, e = s.inner.ListLEDMappingsByContainer(ctx, containerUUID)
		return e
	})
	return out, err
}

func (s *ResilientStore) ListLEDMappingsByController(ctx context.Context, controllerUUID string) ([]models.LEDMapping, error) {
	var out []models.LEDMapping
	err := s.run(ctx, "ListLEDMappingsByController", func() error {
		var e error
		out, e = s.inner.ListLEDMappingsByController(ctx, controllerUUID)
		return e
	})
	return out, err
}

func (s *ResilientStore) ListLEDMappings(ctx context.Context) ([]models.LEDMapping, error) {
	var out []models.LEDMapping
	err := s.run(ctx, "ListLEDMappings", func() error {
		var e error
		out, e = s.inner.ListLEDMappings(ctx)
		return e
	})
	return out, err
}

func (s *ResilientStore) UpdateLEDMapping(ctx context.Context, mapping *models.LEDMapping) error {
	return s.run(ctx, "UpdateLEDMapping", func() error {
		return s.inner.UpdateLEDMapping(ctx, mapping)
	})
}

func (s *ResilientStore) DeleteLEDMappingByUUID(ctx context.Context, uuid string) error {
	return s.run(ctx, "DeleteLEDMappingByUUID", func() error {
		return s.inner.DeleteLEDMappingByUUID(ctx, uuid)
	})
}

func (s *ResilientStore) DeleteLEDMappingsByController(ctx context.Context, controllerUUID string) (int, error) {
	var n int
	err := s.run(ctx, "DeleteLEDMappingsByController", func() error {
		var e error
		n, e = s.inner.DeleteLEDMappingsByController(ctx, controllerUUID)
		return e
	})
	return n, err
}

// --- LED Controllers ---

func (s *ResilientStore) CreateLEDController(ctx context.Context, ctrl *models.LEDController) error {
	return s.run(ctx, "CreateLEDController", func() error {
		return s.inner.CreateLEDController(ctx, ctrl)
	})
}

func (s *ResilientStore) GetLEDControllerByUUID(ctx context.Context, uuid string) (*models.LEDController, error) {
	var out *models.LEDController
	err := s.run(ctx, "GetLEDControllerByUUID", func() error {
		var e error
		out, e = s.inner.GetLEDControllerByUUID(ctx, uuid)
		return e
	})
	return out, err
}

func (s *ResilientStore) ListLEDControllers(ctx context.Context) ([]models.LEDController, error) {
	var out []models.LEDController
	err := s.run(ctx, "ListLEDControllers", func() error {
		var e error
		out, e = s.inner.ListLEDControllers(ctx)
		return e
	})
	return out, err
}

func (s *ResilientStore) UpdateLEDController(ctx context.Context, ctrl *models.LEDController) error {
	return s.run(ctx, "UpdateLEDController", func() error {
		return s.inner.UpdateLEDController(ctx, ctrl)
	})
}

func (s *ResilientStore) DeleteLEDController(ctx context.Context, uuid string) error {
	return s.run(ctx, "DeleteLEDController", func() error {
		return s.inner.DeleteLEDController(ctx, uuid)
	})
}

// --- Transactions ---

func (s *ResilientStore) CreateTransaction(ctx context.Context, tx *models.BookTransaction) error {
	return s.run(ctx, "CreateTransaction", func() error {
		return s.inner.CreateTransaction(ctx, tx)
	})
}

func (s *ResilientStore) GetTransactionsByBook(ctx context.Context, bookUUID string) ([]models.BookTransaction, error) {
	var out []models.BookTransaction
	err := s.run(ctx, "GetTransactionsByBook", func() error {
		var e error
		out, e = s.inner.GetTransactionsByBook(ctx, bookUUID)
		return e
	})
	return out, err
}

// --- System Logs ---

func (s *ResilientStore) CreateSystemLog(ctx context.Context, logEntry *models.SystemLog) error {
	return s.run(ctx, "CreateSystemLog", func() error {
		return s.inner.CreateSystemLog(ctx, logEntry)
	})
}

// --- Users ---

func (s *ResilientStore) CreateUser(ctx context.Context, user *models.User) error {
	return s.run(ctx, "CreateUser", func() error {
		return s.inner.CreateUser(ctx, user)
	})
}

func (s *ResilientStore) GetUserByUUID(ctx context.Context, uuid string) (*models.User, error) {
	var out *models.User
	err := s.run(ctx, "GetUserByUUID", func() error {
		var e error
		out, e = s.inner.GetUserByUUID(ctx, uuid)
		return e
	})
	return out, err
}

func (s *ResilientStore) GetUserByUsername(ctx context.Context, username string) (*models.User, error) {
	var out *models.User
	err := s.run(ctx, "GetUserByUsername", func() error {
		var e error
		out, e = s.inner.GetUserByUsername(ctx, username)
		return e
	})
	return out, err
}

func (s *ResilientStore) ListUsers(ctx context.Context) ([]models.User, error) {
	var out []models.User
	err := s.run(ctx, "ListUsers", func() error {
		var e error
		out, e = s.inner.ListUsers(ctx)
		return e
	})
	return out, err
}

func (s *ResilientStore) UpdateUser(ctx context.Context, user *models.User) error {
	return s.run(ctx, "UpdateUser", func() error {
		return s.inner.UpdateUser(ctx, user)
	})
}

func (s *ResilientStore) DeleteUserByUUID(ctx context.Context, uuid string) error {
	return s.run(ctx, "DeleteUserByUUID", func() error {
		return s.inner.DeleteUserByUUID(ctx, uuid)
	})
}

// --- Aggregate Stats ---

func (s *ResilientStore) GetLibraryStats(ctx context.Context) (*models.LibraryStats, error) {
	var out *models.LibraryStats
	err := s.run(ctx, "GetLibraryStats", func() error {
		var e error
		out, e = s.inner.GetLibraryStats(ctx)
		return e
	})
	return out, err
}
