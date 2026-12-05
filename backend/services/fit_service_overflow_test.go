// Tests for the shrink-overflow engine (container shrink → overflow
// warning → override/inbox resolution). These live in the internal test package
// so they can exercise the unexported pure helpers (overflowFor,
// removalOrder, isPresent) directly; the exported AssessShrinkOverflow is
// also covered end-to-end by the server handler tests.
package services

import (
	"context"
	"path/filepath"
	"testing"

	simplelib "simplelibrary/config"
	"simplelibrary/database"
	"simplelibrary/models"
)

var octx = context.Background()

// newOverflowStore builds a fresh temp-dir SQLite store.
func newOverflowStore(t *testing.T) database.Store {
	t.Helper()
	dir := t.TempDir()
	cfg := &simplelib.Config{
		Database: simplelib.DatabaseConfig{
			Type: "sqlite",
			SQLite: simplelib.SQLiteConfig{
				Path: filepath.Join(dir, "overflow-test.db"),
			},
		},
	}
	store, err := database.NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}
	if err := store.Initialize(octx); err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}
	return store
}

// expectUUIDs asserts the overflow set contains exactly the given UUIDs, in order.
func expectUUIDs(t *testing.T, got []models.Book, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("overflow size = %d, want %d (got %v)", len(got), len(want), uuids(got))
	}
	for i := range want {
		if got[i].BookUUID != want[i] {
			t.Errorf("overflow[%d] = %q, want %q (all: %v)", i, got[i].BookUUID, want[i], uuids(got))
		}
	}
}

func uuids(books []models.Book) []string {
	out := make([]string, 0, len(books))
	for i := range books {
		out = append(out, books[i].BookUUID)
	}
	return out
}

// mkResident builds a checked-in book; callers set UUID/Title and the dimensions.
func mkResident(uuid, title string, depth, length float64) models.Book {
	return models.Book{
		BookUUID:    uuid,
		Title:       title,
		SpineDepth:  depth,
		SpineLength: length,
		SpineWidth:  20,
		IsCheckedIn: true,
	}
}

// --- overflowFor (pure) ---

func TestOverflowFor_WidthFits_NoOverflow(t *testing.T) {
	svc := &FitService{}
	residents := []models.Book{
		mkResident("b1", "A", 40, 200),
		mkResident("b2", "B", 30, 150),
		mkResident("b3", "C", 30, 100), // total 100 ≤ 300
	}
	for _, mode := range []string{models.OverflowRemovalModePositional, models.OverflowRemovalModePresentFirst} {
		if got := svc.overflowFor(residents, 300, 300, mode); len(got) != 0 {
			t.Errorf("mode=%s: expected no overflow, got %v", mode, uuids(got))
		}
	}
}

func TestOverflowFor_WidthOverflow_Positional(t *testing.T) {
	svc := &FitService{}
	// 100mm container; stack left→right: 40 + 30 + 30 + 30 = 130 → 30 over.
	// Positional pops rightmost-first: remove D (30) → 100 ≤ 100 → stop.
	residents := []models.Book{
		mkResident("b1", "A", 40, 100),
		mkResident("b2", "B", 30, 100),
		mkResident("b3", "C", 30, 100),
		mkResident("b4", "D", 30, 100),
	}
	expectUUIDs(t, svc.overflowFor(residents, 100, 300, models.OverflowRemovalModePositional), "b4")
}

func TestOverflowFor_WidthOverflow_PresentFirst(t *testing.T) {
	svc := &FitService{}
	// Same pack, but B is checked out (not present). Present-first yields
	// not-present books before present ones → B overflows, D stays.
	residents := []models.Book{
		mkResident("b1", "A", 40, 100),
		mkResident("b2", "B", 30, 100),
		mkResident("b3", "C", 30, 100),
		mkResident("b4", "D", 30, 100),
	}
	residents[1].IsCheckedIn = false // B checked out
	expectUUIDs(t, svc.overflowFor(residents, 100, 300, models.OverflowRemovalModePresentFirst), "b2")
}

func TestOverflowFor_HeightOverflow_LastAddedFirst(t *testing.T) {
	svc := &FitService{}
	// Width is fine (30 ≤ 300); height 150 rules out A (200) and C (180).
	// Listed last-added-first (input is stack order left→right): C (rightmost)
	// comes before A — not tallest-first.
	residents := []models.Book{
		mkResident("b1", "A", 10, 200),
		mkResident("b2", "B", 10, 100),
		mkResident("b3", "C", 10, 180),
	}
	expectUUIDs(t, svc.overflowFor(residents, 300, 150, models.OverflowRemovalModePositional), "b3", "b1")
}

func TestOverflowFor_HeightOverflow_PresentFirst(t *testing.T) {
	svc := &FitService{}
	// All three are too tall for 150; B is checked out. The removal mode
	// partitions the set: not-present (rightmost-first) → B, then present
	// (rightmost-first) → C, A.
	residents := []models.Book{
		mkResident("b1", "A", 10, 200),
		mkResident("b2", "B", 10, 180),
		mkResident("b3", "C", 10, 250),
	}
	residents[1].IsCheckedIn = false
	expectUUIDs(t, svc.overflowFor(residents, 300, 150, models.OverflowRemovalModePresentFirst), "b2", "b3", "b1")
}

func TestOverflowFor_WidthThenHeight_Order(t *testing.T) {
	svc := &FitService{}
	// Width 100: pack 40+30+30+30 = 130 → pop D (rightmost) → 100 ≤ 100, stop.
	// Height 150: A (200) and C (250) are too tall. Combined set: the width
	// pops first, then the too-tall books last-added-first.
	residents := []models.Book{
		mkResident("b1", "A", 40, 200),
		mkResident("b2", "B", 30, 100),
		mkResident("b3", "C", 30, 250),
		mkResident("b4", "D", 30, 100),
	}
	expectUUIDs(t, svc.overflowFor(residents, 100, 150, models.OverflowRemovalModePositional), "b4", "b3", "b1")
}

func TestOverflowFor_ZeroDepthPlaceholder_NotStranded(t *testing.T) {
	svc := &FitService{}
	// A 28mm book does not fit a 25mm container. The undimensioned
	// placeholder (zero depth) consumes no width, so it must not be part of
	// the overflow set — only the real culprit is stranded.
	residents := []models.Book{
		mkResident("b1", "A", 28, 200),
		mkResident("b2", "B", 0, 150),
	}
	for _, mode := range []string{models.OverflowRemovalModePositional, models.OverflowRemovalModePresentFirst} {
		expectUUIDs(t, svc.overflowFor(residents, 25, 300, mode), "b1")
	}
}

func TestOverflowFor_ZeroDepthPlaceholder_TallStillOverflows(t *testing.T) {
	svc := &FitService{}
	// Width is fine (0 ≤ 300); the placeholder is too tall, so the zero-depth
	// width exemption must not suppress the height check.
	residents := []models.Book{
		mkResident("b1", "A", 0, 400),
	}
	expectUUIDs(t, svc.overflowFor(residents, 300, 300, models.OverflowRemovalModePositional), "b1")
}

func TestOverflowFor_DepthIgnored(t *testing.T) {
	svc := &FitService{}
	// The virtual rect is 2-D: an absurdly deep book must not overflow.
	residents := []models.Book{mkResident("b1", "A", 10, 10)}
	residents[0].SpineWidth = 9999
	if got := svc.overflowFor(residents, 50, 50, models.OverflowRemovalModePositional); len(got) != 0 {
		t.Errorf("depth should not be checked, got %v", uuids(got))
	}
}

func TestOverflowFor_NoResidents(t *testing.T) {
	svc := &FitService{}
	if got := svc.overflowFor(nil, 1, 1, models.OverflowRemovalModePositional); len(got) != 0 {
		t.Errorf("expected no overflow with no residents, got %v", uuids(got))
	}
}

func TestOverflowFor_DedupesWideAndTall(t *testing.T) {
	svc := &FitService{}
	// A is rightmost (popped by the width rule) AND too tall (the height rule
	// would list it again) → it must appear exactly once.
	residents := []models.Book{
		mkResident("b2", "B", 30, 100),
		mkResident("b1", "A", 80, 250),
	}
	expectUUIDs(t, svc.overflowFor(residents, 100, 150, models.OverflowRemovalModePositional), "b1")
}

// --- removalOrder / isPresent (pure) ---

func TestRemovalOrder_Positional_IsReverseStack(t *testing.T) {
	svc := &FitService{}
	residents := []models.Book{
		mkResident("b1", "A", 10, 100),
		mkResident("b2", "B", 10, 100),
		mkResident("b3", "C", 10, 100),
	}
	expectUUIDs(t, svc.removalOrder(residents, models.OverflowRemovalModePositional), "b3", "b2", "b1")
}

func TestRemovalOrder_PresentFirst(t *testing.T) {
	svc := &FitService{}
	residents := []models.Book{
		mkResident("b1", "A", 10, 100),
		mkResident("b2", "B", 10, 100), // checked out
		mkResident("b3", "C", 10, 100),
		mkResident("b4", "D", 10, 100), // missing
	}
	residents[1].IsCheckedIn = false
	residents[3].IsMissing = true
	// reverse = [D C B A]; not-present (rightmost-first) = [D, B]; present = [C, A]
	expectUUIDs(t, svc.removalOrder(residents, models.OverflowRemovalModePresentFirst), "b4", "b2", "b3", "b1")
}

func TestIsPresent(t *testing.T) {
	if !isPresent(&models.Book{IsCheckedIn: true}) {
		t.Error("checked-in, not-missing should be present")
	}
	if isPresent(&models.Book{IsCheckedIn: false}) {
		t.Error("checked-out should not be present")
	}
	if isPresent(&models.Book{IsCheckedIn: true, IsMissing: true}) {
		t.Error("missing should not be present")
	}
}

// --- AssessShrinkOverflow (store-backed) ---

// mkOverflowBook creates a book in the store; titles are alphabetical so the
// title-ordered ListBooks fallback agrees with the creation (stack) order even
// when second-resolution timestamps tie.
func mkOverflowBook(t *testing.T, store database.Store, loc, title string, depth, length float64, checkedIn, missing bool) {
	t.Helper()
	if err := store.CreateBook(octx, &models.Book{
		Title:        title,
		SpineDepth:   depth,
		SpineLength:  length,
		SpineWidth:   20,
		LastLocation: loc,
		IsCheckedIn:  checkedIn,
		IsMissing:    missing,
	}); err != nil {
		t.Fatalf("CreateBook(%s): %v", title, err)
	}
}

func TestAssessShrinkOverflow_FiltersResidentsAndHonoursMode(t *testing.T) {
	store := newOverflowStore(t)
	svc := NewFitService(store)

	shelf := &models.Shelf{Letter: "A"}
	if err := store.CreateShelf(octx, shelf); err != nil {
		t.Fatalf("CreateShelf: %v", err)
	}
	c1 := &models.Container{BelongsToShelf: shelf.ShelfUUID, DisplayLabel: "A-1", Width: 100, Height: 300, Depth: 300}
	c2 := &models.Container{BelongsToShelf: shelf.ShelfUUID, DisplayLabel: "A-2", Width: 300, Height: 300, Depth: 300}
	if err := store.CreateContainer(octx, c1); err != nil {
		t.Fatalf("CreateContainer c1: %v", err)
	}
	if err := store.CreateContainer(octx, c2); err != nil {
		t.Fatalf("CreateContainer c2: %v", err)
	}

	// A-1 (100mm wide) holds four 30mm books = 120mm → 30 over. B is missing.
	mkOverflowBook(t, store, c1.ContainerUUID, "Book A", 30, 100, true, false)
	mkOverflowBook(t, store, c1.ContainerUUID, "Book B", 30, 100, true, true)
	mkOverflowBook(t, store, c1.ContainerUUID, "Book C", 30, 100, true, false)
	mkOverflowBook(t, store, c1.ContainerUUID, "Book D", 30, 100, true, false)
	// A resident of the *other* container must never appear in A-1's overflow.
	mkOverflowBook(t, store, c2.ContainerUUID, "Book E", 30, 100, true, false)

	// Default (positional): pop rightmost-first → D.
	got, err := svc.AssessShrinkOverflow(octx, c1.ContainerUUID, 100, 300)
	if err != nil {
		t.Fatalf("AssessShrinkOverflow: %v", err)
	}
	// (The UUIDs are generated, so verify by title instead.)
	if len(got) != 1 || got[0].Title != "Book D" {
		t.Fatalf("positional overflow = %v, want [Book D]", titles(got))
	}

	// Present-first: the missing book (B) yields before the present ones.
	if err := store.SaveLibraryConfig(octx, &models.LibraryConfig{OverflowRemovalMode: models.OverflowRemovalModePresentFirst}); err != nil {
		t.Fatalf("SaveLibraryConfig: %v", err)
	}
	got, err = svc.AssessShrinkOverflow(octx, c1.ContainerUUID, 100, 300)
	if err != nil {
		t.Fatalf("AssessShrinkOverflow (present-first): %v", err)
	}
	if len(got) != 1 || got[0].Title != "Book B" {
		t.Fatalf("present-first overflow = %v, want [Book B]", titles(got))
	}
}

func TestAssessShrinkOverflow_NoResidents(t *testing.T) {
	store := newOverflowStore(t)
	svc := NewFitService(store)

	shelf := &models.Shelf{Letter: "A"}
	if err := store.CreateShelf(octx, shelf); err != nil {
		t.Fatalf("CreateShelf: %v", err)
	}
	c1 := &models.Container{BelongsToShelf: shelf.ShelfUUID, DisplayLabel: "A-1", Width: 100, Height: 300, Depth: 300}
	if err := store.CreateContainer(octx, c1); err != nil {
		t.Fatalf("CreateContainer: %v", err)
	}
	got, err := svc.AssessShrinkOverflow(octx, c1.ContainerUUID, 50, 50)
	if err != nil {
		t.Fatalf("AssessShrinkOverflow: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("expected no overflow, got %v", titles(got))
	}
}

func titles(books []models.Book) []string {
	out := make([]string, 0, len(books))
	for i := range books {
		out = append(out, books[i].Title)
	}
	return out
}

// --- ClearStaleFitOverrides (store-backed) ---

func TestClearStaleFitOverrides_ClearsFitsOnly(t *testing.T) {
	store := newOverflowStore(t)
	svc := NewFitService(store)

	shelf := &models.Shelf{Letter: "A"}
	if err := store.CreateShelf(octx, shelf); err != nil {
		t.Fatalf("CreateShelf: %v", err)
	}
	c1 := &models.Container{BelongsToShelf: shelf.ShelfUUID, DisplayLabel: "A-1", Width: 200, Height: 200, Depth: 300}
	c2 := &models.Container{BelongsToShelf: shelf.ShelfUUID, DisplayLabel: "A-2", Width: 200, Height: 200, Depth: 300}
	if err := store.CreateContainer(octx, c1); err != nil {
		t.Fatalf("CreateContainer c1: %v", err)
	}
	if err := store.CreateContainer(octx, c2); err != nil {
		t.Fatalf("CreateContainer c2: %v", err)
	}

	mkFlagged := func(loc, title string, depth, length, width float64) {
		t.Helper()
		if err := store.CreateBook(octx, &models.Book{
			Title:        title,
			SpineDepth:   depth,
			SpineLength:  length,
			SpineWidth:   width,
			LastLocation: loc,
			IsCheckedIn:  true,
			FitOverride:  true,
		}); err != nil {
			t.Fatalf("CreateBook(%s): %v", title, err)
		}
	}
	// Fits (30 ≤ free width, 100 ≤ 200, 50 ≤ 300) → cleared.
	mkFlagged(c1.ContainerUUID, "Fits", 30, 100, 50)
	// Too tall (250 > 200) → kept.
	mkFlagged(c1.ContainerUUID, "Tall", 30, 250, 50)
	// Incomplete dims (no length) → check skipped → kept.
	mkFlagged(c1.ContainerUUID, "NoDims", 30, 0, 50)
	// A flagged resident of the other container → untouched.
	mkFlagged(c2.ContainerUUID, "Other", 30, 100, 50)

	n, err := svc.ClearStaleFitOverrides(octx, c1.ContainerUUID)
	if err != nil {
		t.Fatalf("ClearStaleFitOverrides: %v", err)
	}
	if n != 1 {
		t.Fatalf("cleared = %d, want 1", n)
	}

	books, err := store.ListBooks(octx, database.BookFilter{})
	if err != nil {
		t.Fatalf("ListBooks: %v", err)
	}
	want := map[string]bool{"Fits": false, "Tall": true, "NoDims": true, "Other": true}
	for i := range books {
		if got, ok := want[books[i].Title]; ok && books[i].FitOverride != got {
			t.Errorf("%s: FitOverride = %v, want %v", books[i].Title, books[i].FitOverride, got)
		}
	}
}

func TestClearStaleFitOverrides_NoFlags(t *testing.T) {
	store := newOverflowStore(t)
	svc := NewFitService(store)

	shelf := &models.Shelf{Letter: "A"}
	if err := store.CreateShelf(octx, shelf); err != nil {
		t.Fatalf("CreateShelf: %v", err)
	}
	c1 := &models.Container{BelongsToShelf: shelf.ShelfUUID, DisplayLabel: "A-1", Width: 200, Height: 200, Depth: 300}
	if err := store.CreateContainer(octx, c1); err != nil {
		t.Fatalf("CreateContainer: %v", err)
	}
	mkOverflowBook(t, store, c1.ContainerUUID, "Book A", 30, 100, true, false)
	if n, err := svc.ClearStaleFitOverrides(octx, c1.ContainerUUID); err != nil {
		t.Fatalf("ClearStaleFitOverrides: %v", err)
	} else if n != 0 {
		t.Fatalf("cleared = %d, want 0", n)
	}
}
