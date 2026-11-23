// Demo data seeding: a small, fixed demo dataset so a fresh
// library isn't empty — one "DEMO" shelf with a 2x2 container grid and two
// real books, checked in and resting in the first container (they appear on
// the Books page and the Shelves canvas, never in the Inbox).
//
// Design notes:
//   - Every demo object has a FIXED, deterministic UUID (v5, derived from
//     demoNamespace below). Add is therefore idempotent: objects that already
//     exist are left untouched, and Remove finds them by UUID even if the user
//     renamed the shelf.
//   - The demo shelf's letter is "DEMO" — it is exempt from the
//     A-Z / AA-ZZ shelf-letter suggestion logic (which only ever yields 1-2
//     letters) and can never collide with a real shelf. Its container labels
//     ("DEMO-1".."DEMO-4") fit the widened location grammar (1-4 letters,
//     hyphen, 1-2 digits).
//   - Remove fails silently per object: whatever still exists is deleted,
//     whatever is already gone is skipped.
//   - Covers/spine colours are best-effort (bundled drop-in asset, cover cache,
//     then a live OpenLibrary fetch) and never fail the seed; without a cover
//     the books get a neutral spine colour.
//   - No demo WLED controller / LED mappings / inbox items (skipped by
//     design decision).
//
// The seed goes through the Store interface, so it behaves identically on
// SQLite and CouchDB. It is a user-facing feature (Settings buttons + the
// setup wizard), not dev tooling, so it is intentionally NOT gated on
// APP_ENV=development.
package services

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"

	"simplelibrary/database"
	"simplelibrary/models"
)

// demoNamespace makes all demo UUIDs deterministic: uuid v5 of a stable name
// in this namespace. (A fixed, RFC-conformant namespace value; it is not one
// of the well-known IANA/URL/DNS namespaces on purpose.)
var demoNamespace = uuid.MustParse("d35646d2-3d8a-4c9e-9a7b-001122334455")

// demoUUID derives the fixed UUID for one demo object.
func demoUUID(name string) string {
	return uuid.NewSHA1(demoNamespace, []byte("simplelibrary:demo:"+name)).String()
}

// DemoShelfUUID is the fixed ID of the demo shelf. Exported so the server
// layer can clean up a user-attached shelf photo file when the demo data is
// removed.
var DemoShelfUUID = demoUUID("shelf")

// demoShelfLetter is the demo shelf's letter. "DEMO" is deliberately outside
// the 1-2 letter suggestion space, so the next-available-letter logic can
// never propose it, and it cannot clash with a real shelf.
const demoShelfLetter = "DEMO"

// demoContainerUUIDs are the fixed IDs of the demo containers, in the
// shelf's reading-order grid positions (2x2): DEMO-1..DEMO-4.
var demoContainerUUIDs = [4]string{
	demoUUID("container:DEMO-1"),
	demoUUID("container:DEMO-2"),
	demoUUID("container:DEMO-3"),
	demoUUID("container:DEMO-4"),
}

// demoBookUUID derives a demo book's fixed UUID from its ISBN.
func demoBookUUID(isbn13 string) string {
	return demoUUID("book:" + isbn13)
}

// Demo shelf geometry (mm) — the final spec:
// a white KALLAX-style unit, 765 x 765 x 390 shelf, 2x2 grid of
// 335 x 335 x 390 containers. (Matches the real IKEA KALLAX 120x120 outer
// dimensions; the containers run the full 390 depth.)
const (
	demoShelfName     = "White KALLAX bookshelf"
	demoShelfWidthMM  = 765
	demoShelfHeightMM = 765
	demoShelfDepthMM  = 390
	demoGridRows      = 2
	demoGridColumns   = 2
	demoContainerWMM  = 335
	demoContainerHMM  = 335
	demoContainerDMM  = 390
	// The canvas body colour for the demo shelf (a near-white, per the approved
	// re-specification — distinct from the generic DefaultShelfFillColour).
	demoShelfFillColour = "#F2F2F2"
)

// demoBookSpec is the canonical (OpenLibrary) metadata for one demo book.
type demoBookSpec struct {
	isbn13        string
	title         string
	authors       string
	publisher     string
	releaseYear   int
	pages         int
	spineLengthMM float64 // book height when upright (mm)
	spineWidthMM  float64 // book depth into the shelf (mm)
	spineDepthMM  float64 // spine thickness (mm)
}

// demoBooks — both land checked in in the first demo container (DEMO-1).
// Physical dimensions are fixed here because neither OpenLibrary nor Google
// Books publishes them for these titles.
var demoBooks = []demoBookSpec{
	{
		isbn13:        "9781538152546",
		title:         "Records and Information Management",
		authors:       "William Saffady",
		publisher:     "Rowman & Littlefield Publishers, Incorporated",
		releaseYear:   2021,
		pages:         288,
		spineLengthMM: 254,
		spineWidthMM:  178,
		spineDepthMM:  15,
	},
	{
		isbn13:        "9781538127209",
		title:         "Practical Guide to Dewey Decimal Classification",
		authors:       "Karen Snow",
		publisher:     "Rowman & Littlefield Publishers, Incorporated",
		releaseYear:   2024,
		pages:         133,
		spineLengthMM: 223,
		spineWidthMM:  152,
		spineDepthMM:  10,
	},
}

// DemoActionResult reports what Add/Remove did, in human-readable terms.
type DemoActionResult struct {
	Status  string   `json:"status"` // "already", "added", "removed", or "nothing"
	Created []string `json:"created,omitempty"`
	Removed []string `json:"removed,omitempty"`
}

// DemoDataService adds and removes the fixed demo dataset through the Store
// interface (backend-agnostic: SQLite and CouchDB).
type DemoDataService struct {
	store      database.Store
	coverCache *CoverCacheService
	olClient   *OpenLibraryClient
}

// NewDemoDataService creates the demo-data service. coverCache may be nil
// (covers/spine colours are then skipped entirely).
func NewDemoDataService(store database.Store, coverCache *CoverCacheService) *DemoDataService {
	return &DemoDataService{
		store:      store,
		coverCache: coverCache,
		olClient:   NewOpenLibraryClient(),
	}
}

// AllDemoPresent reports whether every demo object (shelf, containers, books)
// currently exists.
func (s *DemoDataService) AllDemoPresent(ctx context.Context) bool {
	shelf, err := s.store.GetShelfByUUID(ctx, DemoShelfUUID)
	if err != nil || shelf == nil {
		return false
	}
	for _, cuuid := range demoContainerUUIDs {
		if c, err := s.store.GetContainerByUUID(ctx, cuuid); err != nil || c == nil {
			return false
		}
	}
	for _, spec := range demoBooks {
		if b, err := s.store.GetBookByUUID(ctx, demoBookUUID(spec.isbn13)); err != nil || b == nil {
			return false
		}
	}
	return true
}

// Add seeds the demo dataset, idempotently. If ALL demo objects already
// exist, nothing is written and the result status is "already". Otherwise the
// missing objects are created; objects that exist are left untouched, so user
// edits to a demo book survive re-adding. A demo book whose LastLocation is
// empty or dangling (its container was deleted) is re-pointed at DEMO-1.
// Covers and spine colours are best-effort and never fail the seed.
func (s *DemoDataService) Add(ctx context.Context) (*DemoActionResult, error) {
	if s.AllDemoPresent(ctx) {
		return &DemoActionResult{Status: "already"}, nil
	}

	now := time.Now()
	res := &DemoActionResult{Status: "added"}

	shelf, err := s.store.GetShelfByUUID(ctx, DemoShelfUUID)
	shelfExists := err == nil && shelf != nil
	if !shelfExists {
		shelf := &models.Shelf{
			ShelfUUID:       DemoShelfUUID,
			Letter:          demoShelfLetter,
			Description:     demoShelfName,
			Width:           demoShelfWidthMM,
			Height:          demoShelfHeightMM,
			Depth:           demoShelfDepthMM,
			FillColour:      demoShelfFillColour,
			GridRows:        demoGridRows,
			GridColumns:     demoGridColumns,
			FillOrder:       "reading",
			ContainerWidth:  demoContainerWMM,
			ContainerHeight: demoContainerHMM,
			ContainerDepth:  demoContainerDMM,
			CreatedAt:       now,
			UpdatedAt:       now,
		}
		// Place the demo shelf next to the user's existing shelves (right of
		// the dominant row, at their average spacing); (0,0) on a fresh
		// library, where the frontend reflow packs everything uniformly.
		shelf.CanvasX, shelf.CanvasY = SuggestCanvasPosition(s.store, ctx, shelf)
		if err := s.store.CreateShelf(ctx, shelf); err != nil {
			return nil, fmt.Errorf("create demo shelf: %w", err)
		}
		res.Created = append(res.Created, "shelf DEMO")
	}

	for i, cuuid := range demoContainerUUIDs {
		c, err := s.store.GetContainerByUUID(ctx, cuuid)
		if err == nil && c != nil {
			continue
		}
		label := fmt.Sprintf("%s-%d", demoShelfLetter, i+1)
		container := &models.Container{
			ContainerUUID:  cuuid,
			BelongsToShelf: DemoShelfUUID,
			GridRow:        i / demoGridColumns,
			GridColumn:     i % demoGridColumns,
			DisplayLabel:   label,
			Width:          demoContainerWMM,
			Height:         demoContainerHMM,
			Depth:          demoContainerDMM,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		if err := s.store.CreateContainer(ctx, container); err != nil {
			return nil, fmt.Errorf("create demo container %s: %w", label, err)
		}
		res.Created = append(res.Created, "container "+label)
	}

	for _, spec := range demoBooks {
		buuid := demoBookUUID(spec.isbn13)
		existing, err := s.store.GetBookByUUID(ctx, buuid)
		if err == nil && existing != nil {
			// The book exists (possibly user-edited) — leave its metadata
			// alone, but repair a missing/dangling LastLocation so it
			// surfaces on its demo container again.
			if existing.LastLocation == "" || s.containerGone(ctx, existing.LastLocation) {
				existing.LastLocation = demoContainerUUIDs[0]
				existing.IsCheckedIn = true
				existing.UpdatedAt = now
				if err := s.store.UpdateBook(ctx, existing); err != nil {
					return nil, fmt.Errorf("re-home demo book %s: %w", spec.isbn13, err)
				}
				res.Created = append(res.Created, "re-homed "+spec.title)
			}
			continue
		}
		book := &models.Book{
			BookUUID:    buuid,
			ISBN13:      spec.isbn13,
			Title:       spec.title,
			Authors:     spec.authors,
			Publisher:   spec.publisher,
			ReleaseYear: spec.releaseYear,
			Pages:       spec.pages,
			SpineLength: spec.spineLengthMM,
			SpineWidth:  spec.spineWidthMM,
			SpineDepth:  spec.spineDepthMM,
			// Checked in, resting on the shelf, not missing, not awaiting
			// placement — so it appears on the Books page and the Shelves
			// canvas, and NEVER in the Inbox.
			IsCheckedIn:  true,
			LastLocation: demoContainerUUIDs[0],
			CreatedAt:    now,
			UpdatedAt:    now,
		}
		book.CoverURL, book.SpineColour = s.ensureCoverAndSpine(spec.isbn13)
		if err := s.store.CreateBook(ctx, book); err != nil {
			return nil, fmt.Errorf("create demo book %s: %w", spec.isbn13, err)
		}
		res.Created = append(res.Created, "book "+spec.title)
	}

	return res, nil
}

// Remove deletes every demo object that still exists, silently skipping the
// missing ones (fail-silently), then cleans up
// any cached demo covers. Safe to call repeatedly; a second call reports
// status "nothing".
//
// The stores' DeleteShelfByUUID cascades to the shelf's containers (and their
// LED mappings), so container existence is snapshotted BEFORE the shelf is
// deleted: containers are only deleted explicitly when the shelf was already
// gone (in which case the cascade cannot have taken them).
func (s *DemoDataService) Remove(ctx context.Context) (*DemoActionResult, error) {
	res := &DemoActionResult{Status: "nothing"}

	containerExisted := make([]bool, len(demoContainerUUIDs))
	for i, cuuid := range demoContainerUUIDs {
		if c, err := s.store.GetContainerByUUID(ctx, cuuid); err == nil && c != nil {
			containerExisted[i] = true
		}
	}

	shelfExisted := false
	if shelf, err := s.store.GetShelfByUUID(ctx, DemoShelfUUID); err == nil && shelf != nil {
		shelfExisted = true
		if err := s.store.DeleteShelfByUUID(ctx, DemoShelfUUID); err != nil {
			return nil, fmt.Errorf("remove demo shelf: %w", err)
		}
		res.Removed = append(res.Removed, "shelf DEMO")
	}

	for i, cuuid := range demoContainerUUIDs {
		if !containerExisted[i] {
			continue
		}
		label := fmt.Sprintf("%s-%d", demoShelfLetter, i+1)
		if !shelfExisted {
			// The shelf was already gone, so the cascade cannot have taken
			// this container — delete it explicitly.
			if err := s.store.DeleteContainerByUUID(ctx, cuuid); err != nil {
				return nil, fmt.Errorf("remove demo container %s: %w", label, err)
			}
		}
		res.Removed = append(res.Removed, "container "+label)
	}

	removedBooks := 0
	for _, spec := range demoBooks {
		buuid := demoBookUUID(spec.isbn13)
		if b, err := s.store.GetBookByUUID(ctx, buuid); err == nil && b != nil {
			if err := s.store.DeleteBook(ctx, buuid); err != nil {
				return nil, fmt.Errorf("remove demo book %s: %w", spec.isbn13, err)
			}
			res.Removed = append(res.Removed, "book "+spec.title)
			removedBooks++
		}
	}

	// The demo books are the only books with these ISBNs (duplicate ISBNs are
	// rejected on create), so once they are gone the cached covers are
	// orphans. Best-effort cleanup only.
	if removedBooks > 0 && s.coverCache != nil && s.coverCache.IsEnabled() {
		for _, spec := range demoBooks {
			if err := s.coverCache.DeleteCover(spec.isbn13); err != nil {
				log.Printf("Demo data: cover cleanup for %s: %v", spec.isbn13, err)
			}
		}
	}

	if len(res.Removed) > 0 {
		res.Status = "removed"
	}
	return res, nil
}

// containerGone reports whether no container exists for the UUID.
func (s *DemoDataService) containerGone(ctx context.Context, uuid string) bool {
	if uuid == "" {
		return true
	}
	c, err := s.store.GetContainerByUUID(ctx, uuid)
	return err != nil || c == nil
}

// bundledCoverDir is where user-provided demo cover assets live, relative to
// the app working directory (backend/ locally, /app in Docker). Drop a file
// named <isbn13>.jpg or <isbn13>.png in demo-assets/covers/ and the next Add
// installs it as that book's user-uploaded cover.
const bundledCoverDir = "demo-assets/covers"

// ensureCoverAndSpine makes a best-effort attempt to give a demo book a cover
// and a spine colour derived from it. Resolution order: a bundled drop-in
// asset (installed into the cover cache as a user upload), then whatever the
// cover cache already holds, then a live OpenLibrary fetch. Any failure
// (disabled cover cache, offline box, no cover in OpenLibrary) falls back to
// the neutral spine colour with no cover — the demo books are always created.
func (s *DemoDataService) ensureCoverAndSpine(isbn13 string) (coverURL, hex string) {
	if s.coverCache == nil || !s.coverCache.IsEnabled() {
		return "", models.NeutralSpineColour
	}

	// 1. Bundled drop-in asset (only if the user hasn't uploaded their own).
	if s.coverCache.GetUserUploadURL(isbn13) == "" {
		s.installBundledCover(isbn13)
	}

	// 2. Anything the cache now holds (drop-in, user upload, earlier OL cache).
	if s.coverCache.HasCoverFile(isbn13) {
		hex, _ = s.coverCache.AverageCoverColour(isbn13)
		if hex == "" {
			hex = models.NeutralSpineColour
		}
		url := s.coverCache.GetCachedURL(isbn13, "M")
		if url == "" {
			url = s.coverCache.GetUserUploadURL(isbn13)
		}
		return url, hex
	}

	// 3. Live OpenLibrary fetch (GetCoverURL uses ?default=false, so a missing
	//    cover is a clean 404, not the blank placeholder).
	if olURL, err := s.olClient.GetCoverURL(isbn13); err == nil {
		if local, err := s.coverCache.CacheCover(isbn13, olURL); err == nil {
			hex, _ = s.coverCache.AverageCoverColour(isbn13)
			if hex == "" {
				hex = models.NeutralSpineColour
			}
			return local, hex
		}
	}

	return "", models.NeutralSpineColour
}

// installBundledCover copies a bundled demo cover asset (if present) into the
// cover cache as a user upload. Silent when no asset exists.
func (s *DemoDataService) installBundledCover(isbn13 string) {
	for _, ext := range []string{".jpg", ".jpeg", ".png"} {
		src := filepath.Join(bundledCoverDir, isbn13+ext)
		data, err := os.ReadFile(src)
		if err != nil {
			continue
		}
		if _, err := s.coverCache.UploadCover(isbn13, bytes.NewReader(data)); err != nil {
			log.Printf("Demo data: installing bundled cover %s: %v", src, err)
		} else {
			log.Printf("Demo data: installed bundled cover %s", src)
		}
		return
	}
}
