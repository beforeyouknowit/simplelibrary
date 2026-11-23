package services_test

import (
	"context"
	"testing"

	simplelib "simplelibrary/config"
	"simplelibrary/database"
	"simplelibrary/models"
	"simplelibrary/services"
)

// newDemoTestStore wraps a temporary SQLite store (shared helper, same as the
// other service tests) in a DemoDataService with a disabled cover cache, so
// the tests stay fully offline: covers/spine colours resolve to the neutral
// fallback, and no bundled demo cover assets exist in the test directory.
func newDemoTestStore(t *testing.T) (database.Store, *services.DemoDataService) {
	t.Helper()
	store := newTestStore(t)
	cc := services.NewCoverCacheService(simplelib.CoverCacheConfig{Enabled: false, Path: t.TempDir()})
	return store, services.NewDemoDataService(store, cc)
}

func TestDemoAdd_CreatesFullDataset(t *testing.T) {
	store, svc := newDemoTestStore(t)
	ctx := context.Background()

	res, err := svc.Add(ctx)
	if err != nil {
		t.Fatalf("Add failed: %v", err)
	}
	if res.Status != "added" {
		t.Fatalf("status = %q, want \"added\"", res.Status)
	}
	if len(res.Created) != 7 {
		t.Errorf("created = %v (len %d), want 7 objects", res.Created, len(res.Created))
	}

	shelves, err := store.ListShelves(ctx)
	if err != nil {
		t.Fatalf("ListShelves: %v", err)
	}
	if len(shelves) != 1 {
		t.Fatalf("shelves = %d, want 1", len(shelves))
	}
	if shelves[0].Letter != "DEMO" {
		t.Errorf("shelf letter = %q, want DEMO", shelves[0].Letter)
	}
	if shelves[0].Description != "White KALLAX bookshelf" {
		t.Errorf("shelf description = %q, want %q", shelves[0].Description, "White KALLAX bookshelf")
	}
	if shelves[0].Width != 765 || shelves[0].Height != 765 || shelves[0].Depth != 390 {
		t.Errorf("shelf dims = %vx%vx%v, want 765x765x390", shelves[0].Width, shelves[0].Height, shelves[0].Depth)
	}
	if shelves[0].FillColour != "#F2F2F2" {
		t.Errorf("shelf fill colour = %q, want #F2F2F2", shelves[0].FillColour)
	}

	containers, err := store.ListContainers(ctx)
	if err != nil {
		t.Fatalf("ListContainers: %v", err)
	}
	if len(containers) != 4 {
		t.Fatalf("containers = %d, want 4", len(containers))
	}
	for i, c := range containers {
		want := "DEMO-" + string(rune('1'+i))
		if c.DisplayLabel != want {
			t.Errorf("container %d label = %q, want %q", i, c.DisplayLabel, want)
		}
		if c.Width != 335 || c.Height != 335 || c.Depth != 390 {
			t.Errorf("container %s dims = %vx%vx%v, want 335x335x390", c.DisplayLabel, c.Width, c.Height, c.Depth)
		}
	}

	books, err := store.ListBooks(ctx, database.BookFilter{})
	if err != nil {
		t.Fatalf("ListBooks: %v", err)
	}
	if len(books) != 2 {
		t.Fatalf("books = %d, want 2", len(books))
	}
	for _, b := range books {
		if !b.IsCheckedIn {
			t.Errorf("book %s: IsCheckedIn = false, want true", b.ISBN13)
		}
		if b.IsMissing {
			t.Errorf("book %s: IsMissing = true, want false", b.ISBN13)
		}
		if b.NeedsPlacement {
			t.Errorf("book %s: NeedsPlacement = true, want false (must never surface in the Inbox)", b.ISBN13)
		}
		if b.LastLocation == "" {
			t.Errorf("book %s: LastLocation empty, want demo container", b.ISBN13)
		} else if c, err := store.GetContainerByUUID(ctx, b.LastLocation); err != nil || c == nil || c.DisplayLabel != "DEMO-1" {
			t.Errorf("book %s: LastLocation does not resolve to DEMO-1", b.ISBN13)
		}
		if b.SpineColour == "" {
			t.Errorf("book %s: SpineColour empty, want neutral fallback", b.ISBN13)
		}
	}
}

func TestDemoAdd_Idempotent(t *testing.T) {
	store, svc := newDemoTestStore(t)
	ctx := context.Background()

	if _, err := svc.Add(ctx); err != nil {
		t.Fatalf("first Add failed: %v", err)
	}

	res, err := svc.Add(ctx)
	if err != nil {
		t.Fatalf("second Add failed: %v", err)
	}
	if res.Status != "already" {
		t.Fatalf("second Add status = %q, want \"already\"", res.Status)
	}
	if len(res.Created) != 0 {
		t.Errorf("second Add created = %v, want none", res.Created)
	}

	// No duplicates: the object counts must be unchanged.
	shelves, _ := store.ListShelves(ctx)
	containers, _ := store.ListContainers(ctx)
	books, _ := store.ListBooks(ctx, database.BookFilter{})
	if len(shelves) != 1 || len(containers) != 4 || len(books) != 2 {
		t.Errorf("after double Add: %d shelves, %d containers, %d books; want 1/4/2", len(shelves), len(containers), len(books))
	}
}

func TestDemoAdd_PartialReadds(t *testing.T) {
	store, svc := newDemoTestStore(t)
	ctx := context.Background()

	if _, err := svc.Add(ctx); err != nil {
		t.Fatalf("Add failed: %v", err)
	}

	// The user deleted one demo container and one demo book (and moved a real
	// shelf into the mix to prove coexistence).
	containers, _ := store.ListContainers(ctx)
	if err := store.DeleteContainerByUUID(ctx, containers[1].ContainerUUID); err != nil {
		t.Fatalf("DeleteContainer: %v", err)
	}
	books, _ := store.ListBooks(ctx, database.BookFilter{})
	if err := store.DeleteBook(ctx, books[0].BookUUID); err != nil {
		t.Fatalf("DeleteBook: %v", err)
	}
	if err := store.CreateShelf(ctx, &models.Shelf{Letter: "A", Description: "real shelf"}); err != nil {
		t.Fatalf("CreateShelf A: %v", err)
	}

	res, err := svc.Add(ctx)
	if err != nil {
		t.Fatalf("re-Add failed: %v", err)
	}
	if res.Status != "added" {
		t.Fatalf("re-Add status = %q, want \"added\"", res.Status)
	}
	if len(res.Created) != 2 {
		t.Errorf("re-Add created = %v (len %d), want the 2 missing objects", res.Created, len(res.Created))
	}

	// Everything is whole again, alongside the real shelf.
	shelves, _ := store.ListShelves(ctx)
	cs, _ := store.ListContainers(ctx)
	bs, _ := store.ListBooks(ctx, database.BookFilter{})
	if len(shelves) != 2 || len(cs) != 4 || len(bs) != 2 {
		t.Errorf("after re-Add: %d shelves, %d containers, %d books; want 2/4/2", len(shelves), len(cs), len(bs))
	}
}

func TestDemoAdd_RehomesDanglingBook(t *testing.T) {
	store, svc := newDemoTestStore(t)
	ctx := context.Background()

	if _, err := svc.Add(ctx); err != nil {
		t.Fatalf("Add failed: %v", err)
	}

	// Delete the demo shelf (dangling the books' LastLocation), then re-Add:
	// the books already exist, so they must be re-pointed at DEMO-1, not
	// re-created or left dangling.
	if err := store.DeleteShelfByUUID(ctx, services.DemoShelfUUID); err != nil {
		t.Fatalf("DeleteShelf: %v", err)
	}
	books, _ := store.ListBooks(ctx, database.BookFilter{})
	// Both books live in the same container (DEMO-1) — delete it once.
	for i, b := range books {
		if i > 0 && b.LastLocation == books[0].LastLocation {
			continue
		}
		if err := store.DeleteContainerByUUID(ctx, b.LastLocation); err != nil {
			t.Fatalf("DeleteContainer: %v", err)
		}
	}

	res, err := svc.Add(ctx)
	if err != nil {
		t.Fatalf("re-Add failed: %v", err)
	}
	if res.Status != "added" {
		t.Fatalf("re-Add status = %q, want \"added\"", res.Status)
	}
	for _, b := range books {
		refreshed, err := store.GetBookByUUID(ctx, b.BookUUID)
		if err != nil {
			t.Fatalf("GetBookByUUID: %v", err)
		}
		c, err := store.GetContainerByUUID(ctx, refreshed.LastLocation)
		if err != nil || c == nil || c.DisplayLabel != "DEMO-1" {
			t.Errorf("book %s: LastLocation %q does not resolve to DEMO-1 after re-Add", b.ISBN13, refreshed.LastLocation)
		}
	}
	// The user's book must not have been re-created (metadata preserved).
	refreshed, _ := store.GetBookByUUID(ctx, books[0].BookUUID)
	if refreshed.Title != books[0].Title {
		t.Errorf("existing demo book title changed: %q", refreshed.Title)
	}
}

func TestDemoRemove_DeletesEverythingAndSilentlySkips(t *testing.T) {
	store, svc := newDemoTestStore(t)
	ctx := context.Background()

	if _, err := svc.Add(ctx); err != nil {
		t.Fatalf("Add failed: %v", err)
	}

	res, err := svc.Remove(ctx)
	if err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	if res.Status != "removed" {
		t.Fatalf("status = %q, want \"removed\"", res.Status)
	}
	if len(res.Removed) != 7 {
		t.Errorf("removed = %v (len %d), want 7", res.Removed, len(res.Removed))
	}

	shelves, _ := store.ListShelves(ctx)
	containers, _ := store.ListContainers(ctx)
	books, _ := store.ListBooks(ctx, database.BookFilter{})
	if len(shelves) != 0 || len(containers) != 0 || len(books) != 0 {
		t.Errorf("after Remove: %d shelves, %d containers, %d books; want 0/0/0", len(shelves), len(containers), len(books))
	}

	// A second Remove is a silent no-op.
	res, err = svc.Remove(ctx)
	if err != nil {
		t.Fatalf("second Remove failed: %v", err)
	}
	if res.Status != "nothing" {
		t.Fatalf("second Remove status = %q, want \"nothing\"", res.Status)
	}
}

func TestDemoRemove_PartialIsSilent(t *testing.T) {
	store, svc := newDemoTestStore(t)
	ctx := context.Background()

	if _, err := svc.Add(ctx); err != nil {
		t.Fatalf("Add failed: %v", err)
	}
	// The user deleted the demo shelf themselves (the store cascades its
	// containers) and one of the demo books; Remove must skip the gone
	// objects silently and take the surviving book.
	if err := store.DeleteShelfByUUID(ctx, services.DemoShelfUUID); err != nil {
		t.Fatalf("DeleteShelf: %v", err)
	}
	books, _ := store.ListBooks(ctx, database.BookFilter{})
	if err := store.DeleteBook(ctx, books[0].BookUUID); err != nil {
		t.Fatalf("DeleteBook: %v", err)
	}

	res, err := svc.Remove(ctx)
	if err != nil {
		t.Fatalf("Remove failed (must not error on missing shelf/containers): %v", err)
	}
	if res.Status != "removed" || len(res.Removed) != 1 {
		t.Errorf("removed = %v (status %q), want exactly the surviving book", res.Removed, res.Status)
	}

	containers, _ := store.ListContainers(ctx)
	books, _ = store.ListBooks(ctx, database.BookFilter{})
	if len(containers) != 0 || len(books) != 0 {
		t.Errorf("after Remove: %d containers, %d books remain; want 0/0", len(containers), len(books))
	}
}

func TestDemoCoexistsWithRealShelves(t *testing.T) {
	store, svc := newDemoTestStore(t)
	ctx := context.Background()

	// A library that already has real shelves A and C.
	if err := store.CreateShelf(ctx, &models.Shelf{Letter: "A", Description: "real A"}); err != nil {
		t.Fatalf("CreateShelf A: %v", err)
	}
	if err := store.CreateShelf(ctx, &models.Shelf{Letter: "C", Description: "real C"}); err != nil {
		t.Fatalf("CreateShelf C: %v", err)
	}
	// A real book in a real container (must survive the demo Add/Remove).
	if err := store.CreateContainer(ctx, &models.Container{BelongsToShelf: mustShelfUUID(t, store, "A"), DisplayLabel: "A-1"}); err != nil {
		t.Fatalf("CreateContainer: %v", err)
	}
	realBook := &models.Book{ISBN13: "9781234567890", Title: "Real Book", IsCheckedIn: true}
	if err := store.CreateBook(ctx, realBook); err != nil {
		t.Fatalf("CreateBook: %v", err)
	}

	if _, err := svc.Add(ctx); err != nil {
		t.Fatalf("Add failed: %v", err)
	}
	shelves, _ := store.ListShelves(ctx)
	if len(shelves) != 3 {
		t.Fatalf("after Add: %d shelves, want 3 (A, C, DEMO)", len(shelves))
	}

	if _, err := svc.Remove(ctx); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	shelves, _ = store.ListShelves(ctx)
	if len(shelves) != 2 {
		t.Fatalf("after Remove: %d shelves, want 2 (A, C — the real ones)", len(shelves))
	}
	books, _ := store.ListBooks(ctx, database.BookFilter{})
	if len(books) != 1 || books[0].ISBN13 != "9781234567890" {
		t.Errorf("after Remove: real book must survive; got %d books", len(books))
	}
}

func mustShelfUUID(t *testing.T, store database.Store, letter string) string {
	t.Helper()
	shelves, err := store.ListShelves(context.Background())
	if err != nil {
		t.Fatalf("ListShelves: %v", err)
	}
	for _, s := range shelves {
		if s.Letter == letter {
			return s.ShelfUUID
		}
	}
	t.Fatalf("shelf %q not found", letter)
	return ""
}
