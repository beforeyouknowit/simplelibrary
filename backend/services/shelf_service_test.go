package services_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"testing"

	simplelib "simplelibrary/config"
	"simplelibrary/database"
	"simplelibrary/models"
	"simplelibrary/services"
)

// newTestStore creates a temporary SQLite store for testing.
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

func TestSuggestShelfLetter_NoExisting(t *testing.T) {
	store := newTestStore(t)
	svc := services.NewShelfService(store)

	letter := svc.SuggestShelfLetter(context.Background())
	if letter != "A" {
		t.Errorf("SuggestShelfLetter = %q, want %q", letter, "A")
	}
}

func TestSuggestShelfLetter_WithExisting(t *testing.T) {
	store := newTestStore(t)
	svc := services.NewShelfService(store)

	// Create shelves A, B, C
	for _, letter := range []string{"A", "B", "C"} {
		shelf := &models.Shelf{
			Letter: letter,
		}
		if err := store.CreateShelf(context.Background(), shelf); err != nil {
			t.Fatalf("CreateShelf(%q) failed: %v", letter, err)
		}
	}

	suggested := svc.SuggestShelfLetter(context.Background())
	if suggested != "D" {
		t.Errorf("SuggestShelfLetter = %q, want %q", suggested, "D")
	}
}

func TestSuggestShelfLetter_SkipsExisting(t *testing.T) {
	store := newTestStore(t)
	svc := services.NewShelfService(store)

	// Create shelves A and C (skip B)
	for _, letter := range []string{"A", "C"} {
		shelf := &models.Shelf{
			Letter: letter,
		}
		if err := store.CreateShelf(context.Background(), shelf); err != nil {
			t.Fatalf("CreateShelf(%q) failed: %v", letter, err)
		}
	}

	suggested := svc.SuggestShelfLetter(context.Background())
	if suggested != "B" {
		t.Errorf("SuggestShelfLetter = %q, want %q", suggested, "B")
	}
}

func TestCreateShelfWithGrid_ReadingOrder(t *testing.T) {
	store := newTestStore(t)
	svc := services.NewShelfService(store)

	// Create a 2x3 grid (2 rows, 3 columns) with reading order
	shelf, containers, err := svc.CreateShelfWithGrid(context.Background(), "A", "Test shelf",
		2400, 300, 250, 2, 3, "reading", 200, 280, 230, nil, nil, nil)
	if err != nil {
		t.Fatalf("CreateShelfWithGrid failed: %v", err)
	}

	if len(containers) != 6 {
		t.Fatalf("Expected 6 containers, got %d", len(containers))
	}

	// Reading order: A-1 (0,0), A-2 (0,1), A-3 (0,2), A-4 (1,0), A-5 (1,1), A-6 (1,2)
	expected := []struct {
		label string
		row   int
		col   int
	}{
		{"A-1", 0, 0}, {"A-2", 0, 1}, {"A-3", 0, 2},
		{"A-4", 1, 0}, {"A-5", 1, 1}, {"A-6", 1, 2},
	}

	for i, exp := range expected {
		c := containers[i]
		if c.DisplayLabel != exp.label {
			t.Errorf("Container %d: DisplayLabel = %q, want %q", i, c.DisplayLabel, exp.label)
		}
		if c.GridRow != exp.row {
			t.Errorf("Container %d: GridRow = %d, want %d", i, c.GridRow, exp.row)
		}
		if c.GridColumn != exp.col {
			t.Errorf("Container %d: GridColumn = %d, want %d", i, c.GridColumn, exp.col)
		}
	}

	// Verify shelf was created with correct properties
	if shelf.Letter != "A" {
		t.Errorf("Shelf letter = %q, want 'A'", shelf.Letter)
	}

	if shelf.GridRows != 2 || shelf.GridColumns != 3 {
		t.Errorf("Shelf grid = %dx%d, want 2x3", shelf.GridRows, shelf.GridColumns)
	}
}

func TestCreateShelfWithGrid_WaterfallOrder(t *testing.T) {
	store := newTestStore(t)
	svc := services.NewShelfService(store)

	// Create a 3x2 grid (3 rows, 2 columns) with waterfall order
	shelf, containers, err := svc.CreateShelfWithGrid(context.Background(), "B", "Waterfall shelf",
		2400, 300, 250, 3, 2, "waterfall", 200, 280, 230, nil, nil, nil)
	if err != nil {
		t.Fatalf("CreateShelfWithGrid failed: %v", err)
	}

	if len(containers) != 6 {
		t.Fatalf("Expected 6 containers, got %d", len(containers))
	}

	// Waterfall order: B-1 (0,0), B-2 (1,0), B-3 (2,0), B-4 (0,1), B-5 (1,1), B-6 (2,1)
	expected := []struct {
		label string
		row   int
		col   int
	}{
		{"B-1", 0, 0}, {"B-2", 1, 0}, {"B-3", 2, 0},
		{"B-4", 0, 1}, {"B-5", 1, 1}, {"B-6", 2, 1},
	}

	for i, exp := range expected {
		c := containers[i]
		if c.DisplayLabel != exp.label {
			t.Errorf("Container %d: DisplayLabel = %q, want %q", i, c.DisplayLabel, exp.label)
		}
		if c.GridRow != exp.row {
			t.Errorf("Container %d: GridRow = %d, want %d", i, c.GridRow, exp.row)
		}
		if c.GridColumn != exp.col {
			t.Errorf("Container %d: GridColumn = %d, want %d", i, c.GridColumn, exp.col)
		}
	}

	_ = shelf // Suppress unused variable warning
}

func TestCreateShelfWithGrid_UniformDimensions(t *testing.T) {
	store := newTestStore(t)
	svc := services.NewShelfService(store)

	_, containers, err := svc.CreateShelfWithGrid(context.Background(), "C", "Uniform shelf",
		2400, 300, 250, 2, 2, "reading", 200.0, 300.0, 250.0, nil, nil, nil)
	if err != nil {
		t.Fatalf("CreateShelfWithGrid failed: %v", err)
	}

	for i, c := range containers {
		if c.Width != 200.0 {
			t.Errorf("Container %d: Width = %.1f, want 200.0", i, c.Width)
		}
		if c.Height != 300.0 {
			t.Errorf("Container %d: Height = %.1f, want 300.0", i, c.Height)
		}
		if c.Depth != 250.0 {
			t.Errorf("Container %d: Depth = %.1f, want 250.0", i, c.Depth)
		}
	}
}

func TestCreateShelfWithGrid_DuplicateLetter(t *testing.T) {
	store := newTestStore(t)
	svc := services.NewShelfService(store)

	// Create shelf A first
	if _, _, err := svc.CreateShelfWithGrid(context.Background(), "A", "First shelf",
		2400, 300, 250, 2, 2, "reading", 200.0, 300.0, 250.0, nil, nil, nil); err != nil {
		t.Fatalf("First CreateShelfWithGrid failed: %v", err)
	}

	// Try to create another shelf with letter A - should fail
	if _, _, err := svc.CreateShelfWithGrid(context.Background(), "A", "Duplicate shelf",
		2400, 300, 250, 2, 2, "reading", 200.0, 300.0, 250.0, nil, nil, nil); err == nil {
		t.Error("CreateShelfWithGrid should fail for duplicate letter")
	}
}

func TestDeleteShelf_RemovesContainersAndMappings(t *testing.T) {
	store := newTestStore(t)
	svc := services.NewShelfService(store)

	// Create shelf with grid
	shelf, containers, err := svc.CreateShelfWithGrid(context.Background(), "D", "Test shelf",
		2400, 300, 250, 2, 2, "reading", 200.0, 300.0, 250.0, nil, nil, nil)
	if err != nil {
		t.Fatalf("CreateShelfWithGrid failed: %v", err)
	}

	// Create an LED mapping for one container
	mapping := &models.LEDMapping{
		BelongsToContainer: containers[0].ContainerUUID,
		PixelStart:         0,
		PixelEnd:           9,
		Layout:             models.LayoutHorizontalLTR,
	}
	if err := store.CreateLEDMapping(context.Background(), mapping); err != nil {
		t.Fatalf("CreateLEDMapping failed: %v", err)
	}

	// Delete the shelf (this should cascade to containers and mappings)
	if err := store.DeleteShelfByUUID(context.Background(), shelf.ShelfUUID); err != nil {
		t.Fatalf("DeleteShelfByUUID failed: %v", err)
	}

	// Verify shelf is gone
	if _, err := store.GetShelfByUUID(context.Background(), shelf.ShelfUUID); err == nil {
		t.Error("Shelf should be deleted")
	}

	// Verify containers are gone (they should have been cascaded)
	allContainers, err := store.ListContainers(context.Background())
	if err != nil {
		t.Fatalf("ListContainers failed: %v", err)
	}

	for _, c := range allContainers {
		if c.BelongsToShelf == shelf.ShelfUUID {
			t.Errorf("Container %s should be deleted (belongs to deleted shelf)", c.ContainerUUID)
		}
	}

	// Verify LED mappings are gone (they should have been cascaded)
	allMappings, err := store.ListLEDMappingsByContainer(context.Background(), containers[0].ContainerUUID)
	if err != nil {
		t.Fatalf("ListLEDMappingsByContainer failed: %v", err)
	}

	if len(allMappings) != 0 {
		t.Errorf("Expected 0 LED mappings after delete, got %d", len(allMappings))
	}

	_ = svc // Suppress unused variable warning
}

// TestUpdateShelf_FootprintChangeInvalidatesContainerPositions covers the
// "first container stays anchored" bug: a container with a SAVED canvas
// position (a byproduct of the canvas-adjusted-rect save persisting the rect's
// drawn position) is pinned by the frontend's grid layout, so a shelf
// footprint change must zero the saved positions to force a full reflow.
func TestUpdateShelf_FootprintChangeInvalidatesContainerPositions(t *testing.T) {
	store := newTestStore(t)
	svc := services.NewShelfService(store)
	ctx := context.Background()

	shelf, containers, err := svc.CreateShelfWithGrid(ctx, "A", "Test shelf",
		2400, 200, 120, 2, 2, "reading", 200, 60, 230, nil, nil, nil)
	if err != nil {
		t.Fatalf("CreateShelfWithGrid failed: %v", err)
	}
	if len(containers) != 4 {
		t.Fatalf("Expected 4 containers, got %d", len(containers))
	}

	// Simulate the adjusted-rect-save byproduct: the first container has a
	// saved canvas position; the other three don't.
	first := containers[0]
	first.CanvasX = 20
	first.CanvasY = 33.3
	if err := store.UpdateContainer(ctx, &first); err != nil {
		t.Fatalf("UpdateContainer (seed saved position) failed: %v", err)
	}

	// A second shelf with a saved position must be untouched.
	_, otherContainers, err := svc.CreateShelfWithGrid(ctx, "B", "Other shelf",
		800, 400, 100, 1, 2, "reading", 100, 180, 90, nil, nil, nil)
	if err != nil {
		t.Fatalf("CreateShelfWithGrid (B) failed: %v", err)
	}
	otherFirst := otherContainers[0]
	otherFirst.CanvasX = 5
	otherFirst.CanvasY = 5
	if err := store.UpdateContainer(ctx, &otherFirst); err != nil {
		t.Fatalf("UpdateContainer (B seed) failed: %v", err)
	}

	// No footprint change → saved positions preserved.
	err = svc.UpdateShelf(ctx, shelf.ShelfUUID, "A", "Renamed", shelf.Width, shelf.Height,
		shelf.Depth, shelf.GridRows, shelf.GridColumns, shelf.FillOrder,
		shelf.ContainerWidth, shelf.ContainerHeight, shelf.ContainerDepth, "")
	if err != nil {
		t.Fatalf("UpdateShelf (no footprint change) failed: %v", err)
	}
	got, err := store.GetContainerByUUID(ctx, first.ContainerUUID)
	if err != nil {
		t.Fatalf("GetContainerByUUID failed: %v", err)
	}
	if got.CanvasX != 20 || got.CanvasY != 33.3 {
		t.Errorf("No-change save: saved position = %v/%v, want 20/33.3", got.CanvasX, got.CanvasY)
	}

	// Width change → this shelf's saved positions zeroed; the other shelf
	// keeps its saved position.
	err = svc.UpdateShelf(ctx, shelf.ShelfUUID, "A", "Renamed", shelf.Width-400, shelf.Height,
		shelf.Depth, shelf.GridRows, shelf.GridColumns, shelf.FillOrder,
		shelf.ContainerWidth, shelf.ContainerHeight, shelf.ContainerDepth, "")
	if err != nil {
		t.Fatalf("UpdateShelf (resize) failed: %v", err)
	}
	got, err = store.GetContainerByUUID(ctx, first.ContainerUUID)
	if err != nil {
		t.Fatalf("GetContainerByUUID failed: %v", err)
	}
	if got.CanvasX != 0 || got.CanvasY != 0 {
		t.Errorf("Resize: saved position = %v/%v, want 0/0", got.CanvasX, got.CanvasY)
	}
	otherGot, err := store.GetContainerByUUID(ctx, otherFirst.ContainerUUID)
	if err != nil {
		t.Fatalf("GetContainerByUUID (B) failed: %v", err)
	}
	if otherGot.CanvasX != 5 || otherGot.CanvasY != 5 {
		t.Errorf("Other shelf's saved position = %v/%v, want 5/5 (untouched)", otherGot.CanvasX, otherGot.CanvasY)
	}
}

// TestUpdateShelf_RenameRelabelsContainers covers the shelf-global-rename
// bug: renaming a shelf's letter re-labels its containers to follow the new
// prefix (D-2 → F-2), while leaving a user's fully custom label alone and
// not touching other shelves' containers.
func TestUpdateShelf_RenameRelabelsContainers(t *testing.T) {
	store := newTestStore(t)
	svc := services.NewShelfService(store)
	ctx := context.Background()

	shelf, containers, err := svc.CreateShelfWithGrid(ctx, "D", "Test shelf",
		2400, 200, 120, 2, 2, "reading", 200, 60, 230, nil, nil, nil)
	if err != nil {
		t.Fatalf("CreateShelfWithGrid (D) failed: %v", err)
	}
	if len(containers) != 4 {
		t.Fatalf("Expected 4 containers, got %d", len(containers))
	}

	// One fully custom label (the user-renamed case) — must survive the
	// shelf rename untouched.
	custom := containers[0]
	custom.DisplayLabel = "MyShelf"
	if err := store.UpdateContainer(ctx, &custom); err != nil {
		t.Fatalf("seed custom label: %v", err)
	}

	// A second shelf (E) whose containers must not be touched by D's rename.
	_, otherContainers, err := svc.CreateShelfWithGrid(ctx, "E", "Other shelf",
		800, 400, 100, 1, 2, "reading", 100, 180, 90, nil, nil, nil)
	if err != nil {
		t.Fatalf("CreateShelfWithGrid (E) failed: %v", err)
	}

	// Rename D → F (F is free; E is taken, so no letter collision).
	err = svc.UpdateShelf(ctx, shelf.ShelfUUID, "F", "Test shelf", shelf.Width, shelf.Height,
		shelf.Depth, shelf.GridRows, shelf.GridColumns, shelf.FillOrder,
		shelf.ContainerWidth, shelf.ContainerHeight, shelf.ContainerDepth, "")
	if err != nil {
		t.Fatalf("UpdateShelf (rename D→F) failed: %v", err)
	}

	gotShelf, err := store.GetShelfByUUID(ctx, shelf.ShelfUUID)
	if err != nil {
		t.Fatalf("GetShelfByUUID: %v", err)
	}
	if gotShelf.Letter != "F" {
		t.Errorf("shelf letter after rename = %q, want F", gotShelf.Letter)
	}

	want := map[string]string{
		containers[0].ContainerUUID: "MyShelf", // custom — unchanged
		containers[1].ContainerUUID: "F-2",
		containers[2].ContainerUUID: "F-3",
		containers[3].ContainerUUID: "F-4",
	}
	for uuid, wantLabel := range want {
		got, err := store.GetContainerByUUID(ctx, uuid)
		if err != nil {
			t.Fatalf("GetContainerByUUID(%s): %v", uuid, err)
		}
		if got.DisplayLabel != wantLabel {
			t.Errorf("container %s label = %q, want %q", uuid, got.DisplayLabel, wantLabel)
		}
	}

	// The other shelf's container keeps its own prefix.
	if otherContainers[0].DisplayLabel != "E-1" {
		got, _ := store.GetContainerByUUID(ctx, otherContainers[0].ContainerUUID)
		t.Errorf("other shelf's container label = %q, want E-1 (untouched)", got.DisplayLabel)
	}
}

// TestUpdateShelf_RenameRepairsStrandedPrefixes reproduces the field-test bug:
// a shelf that is now "D" but whose containers still carry a stale "E-" prefix
// (from a rename made before the cascade existed). Renaming the shelf must
// re-prefix them on the new letter (E-2 → F-2), while a custom label survives.
func TestUpdateShelf_RenameRepairsStrandedPrefixes(t *testing.T) {
	store := newTestStore(t)
	svc := services.NewShelfService(store)
	ctx := context.Background()

	shelf, containers, err := svc.CreateShelfWithGrid(ctx, "D", "Test shelf",
		2400, 200, 120, 2, 2, "reading", 200, 60, 230, nil, nil, nil)
	if err != nil {
		t.Fatalf("CreateShelfWithGrid failed: %v", err)
	}

	// Simulate the stranded state: the shelf is D, but this container was
	// labelled back when it was E.
	stranded := containers[1]
	stranded.DisplayLabel = "E-2"
	if err := store.UpdateContainer(ctx, &stranded); err != nil {
		t.Fatalf("seed stranded label: %v", err)
	}
	// A genuinely custom label must survive the rename.
	custom := containers[2]
	custom.DisplayLabel = "My Label"
	if err := store.UpdateContainer(ctx, &custom); err != nil {
		t.Fatalf("seed custom label: %v", err)
	}

	err = svc.UpdateShelf(ctx, shelf.ShelfUUID, "F", "Test shelf", shelf.Width, shelf.Height,
		shelf.Depth, shelf.GridRows, shelf.GridColumns, shelf.FillOrder,
		shelf.ContainerWidth, shelf.ContainerHeight, shelf.ContainerDepth, "")
	if err != nil {
		t.Fatalf("UpdateShelf (rename D→F) failed: %v", err)
	}

	// D-1 (in-sync) → F-1; E-2 (stranded) → F-2; custom → unchanged; D-4 → F-4.
	want := map[string]string{
		containers[0].ContainerUUID: "F-1",
		containers[1].ContainerUUID: "F-2",
		containers[2].ContainerUUID: "My Label",
		containers[3].ContainerUUID: "F-4",
	}
	for uuid, wantLabel := range want {
		got, err := store.GetContainerByUUID(ctx, uuid)
		if err != nil {
			t.Fatalf("GetContainerByUUID(%s): %v", uuid, err)
		}
		if got.DisplayLabel != wantLabel {
			t.Errorf("container %s label = %q, want %q", uuid, got.DisplayLabel, wantLabel)
		}
	}
}

// --- SuggestCanvasPosition: new-shelf auto-placement ---

func assertPoint(t *testing.T, gotX, gotY, wantX, wantY float64) {
	t.Helper()
	const tol = 0.01
	if math.Abs(gotX-wantX) > tol || math.Abs(gotY-wantY) > tol {
		t.Errorf("position = (%g, %g), want (%g, %g)", gotX, gotY, wantX, wantY)
	}
}

// savedShelf builds a shelf with a non-sentinel saved canvas position.
// (0,0 is the "no saved position" sentinel — never use it for fixtures.)
func savedShelf(letter string, x, y, w, h float64) *models.Shelf {
	return &models.Shelf{Letter: letter, Width: w, Height: h, CanvasX: x, CanvasY: y}
}

func TestSuggestCanvasPosition_EmptyLibrary(t *testing.T) {
	store := newTestStore(t)
	x, y := services.SuggestCanvasPosition(store, context.Background(), savedShelf("A", 0, 0, 650, 700))
	assertPoint(t, x, y, 0, 0)
}

func TestSuggestCanvasPosition_AllUnsentinel(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	// Two shelves, both at the (0,0) sentinel — owned by the frontend reflow.
	for _, letter := range []string{"A", "B"} {
		shelf := &models.Shelf{Letter: letter, Width: 800, Height: 1000}
		if err := store.CreateShelf(ctx, shelf); err != nil {
			t.Fatalf("CreateShelf(%q): %v", letter, err)
		}
	}
	x, y := services.SuggestCanvasPosition(store, ctx, savedShelf("C", 0, 0, 650, 700))
	assertPoint(t, x, y, 0, 0)
}

func TestSuggestCanvasPosition_SingleSavedShelf(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	// One saved shelf: 800x1000 at (100,200) → floor 1200, right edge 900.
	// No measurable gap → fallback 25% of 800 = 200.
	// New 650x700 shelf → x = 900+200 = 1100, y = 1200-700 = 500.
	if err := store.CreateShelf(ctx, savedShelf("A", 100, 200, 800, 1000)); err != nil {
		t.Fatalf("CreateShelf: %v", err)
	}
	x, y := services.SuggestCanvasPosition(store, ctx, savedShelf("B", 0, 0, 650, 700))
	assertPoint(t, x, y, 1100, 500)
}

func TestSuggestCanvasPosition_AverageGap(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	// Two same-floor 800x1000 shelves with a single 250mm gap.
	// New 650x1000 shelf → x = 1900+250 = 2150, y = 1200-1000 = 200.
	if err := store.CreateShelf(ctx, savedShelf("A", 50, 200, 800, 1000)); err != nil {
		t.Fatalf("CreateShelf(A): %v", err)
	}
	if err := store.CreateShelf(ctx, savedShelf("B", 1100, 200, 800, 1000)); err != nil {
		t.Fatalf("CreateShelf(B): %v", err)
	}
	x, y := services.SuggestCanvasPosition(store, ctx, savedShelf("C", 0, 0, 650, 1000))
	assertPoint(t, x, y, 2150, 200)
}

func TestSuggestCanvasPosition_DominantRowWins(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	// Lower row (floor 1200): TWO shelves, 250mm gap → would give x=2150.
	// Upper row (floor 3200): ONE narrow shelf, no gap (25% of 500) →
	// would give x=2625. The dominant (bigger) row must win.
	if err := store.CreateShelf(ctx, savedShelf("A", 50, 200, 800, 1000)); err != nil {
		t.Fatalf("CreateShelf(A): %v", err)
	}
	if err := store.CreateShelf(ctx, savedShelf("B", 1100, 200, 800, 1000)); err != nil {
		t.Fatalf("CreateShelf(B): %v", err)
	}
	if err := store.CreateShelf(ctx, savedShelf("C", 2000, 2400, 500, 800)); err != nil {
		t.Fatalf("CreateShelf(C): %v", err)
	}
	x, y := services.SuggestCanvasPosition(store, ctx, savedShelf("D", 0, 0, 650, 700))
	assertPoint(t, x, y, 2150, 500)
}

func TestCreateShelfWithGrid_SecondShelfLandsRightOfSavedShelf(t *testing.T) {
	store := newTestStore(t)
	svc := services.NewShelfService(store)
	ctx := context.Background()

	// First shelf: fresh library → (0,0) sentinel.
	first, _, err := svc.CreateShelfWithGrid(ctx, "A", "First", 800, 1000, 300, 2, 2, "reading", 390, 470, 280, nil, nil, nil)
	if err != nil {
		t.Fatalf("CreateShelfWithGrid(A): %v", err)
	}
	if first.CanvasX != 0 || first.CanvasY != 0 {
		t.Fatalf("first shelf = (%g,%g), want (0,0) sentinel on a fresh library", first.CanvasX, first.CanvasY)
	}

	// The user arranges it on the canvas ("Save Layout"):
	first.CanvasX, first.CanvasY = 100, 200
	if err := store.UpdateShelf(ctx, first); err != nil {
		t.Fatalf("UpdateShelf (saved position): %v", err)
	}

	// Second shelf created through the wizard flow → right of the saved one,
	// bottom-aligned on its floor.
	second, _, err := svc.CreateShelfWithGrid(ctx, "B", "Second", 650, 700, 300, 2, 2, "reading", 300, 330, 280, nil, nil, nil)
	if err != nil {
		t.Fatalf("CreateShelfWithGrid(B): %v", err)
	}
	assertPoint(t, second.CanvasX, second.CanvasY, 1100, 500)
}

// TestCreateShelfWithGrid_Spans pins the wizard's drag-to-merge: a span's
// origin cell gets a record carrying the span + the union of the covered
// cells' dimensions; the OTHER covered cells get no records; numbering runs
// over every cell so the surviving labels never renumber.
func TestCreateShelfWithGrid_Spans(t *testing.T) {
	store := newTestStore(t)
	svc := services.NewShelfService(store)
	ctx := context.Background()

	// 2×4 reading-order shelf, uniform 300×300×300 cells (K-1..K-8, row 0 =
	// 1-4, row 1 = 5-8). One span merges cells (0,0)+(0,1) = K-1 + K-2.
	shelf, containers, err := svc.CreateShelfWithGrid(ctx, "K", "Span shelf",
		1200, 600, 300, 2, 4, "reading", 300, 300, 300,
		[]services.ContainerSpanSpec{{GridRow: 0, GridColumn: 0, SpanRows: 1, SpanCols: 2}}, nil, nil)
	if err != nil {
		t.Fatalf("CreateShelfWithGrid: %v", err)
	}
	if shelf.GridRows != 2 || shelf.GridColumns != 4 {
		t.Fatalf("grid = %dx%d, want 2x4", shelf.GridRows, shelf.GridColumns)
	}
	if len(containers) != 7 { // 8 cells - 1 absorbed
		t.Fatalf("%d containers, want 7 (one cell absorbed into the span)", len(containers))
	}

	labels := map[string]*models.Container{}
	for i := range containers {
		labels[containers[i].DisplayLabel] = &containers[i]
	}

	// The absorbed cell has NO record.
	if _, exists := labels["K-2"]; exists {
		t.Error("K-2 (covered by the span) must have no record")
	}
	// Numbering must not renumber: every other label survives intact.
	for _, want := range []string{"K-1", "K-3", "K-4", "K-5", "K-6", "K-7", "K-8"} {
		if _, exists := labels[want]; !exists {
			t.Errorf("label %s missing — numbering renumbered around the absorbed cell?", want)
		}
	}

	// The spanner: span 1×2 + the union size (600×300) + its origin cell.
	origin := labels["K-1"]
	if origin == nil {
		t.Fatal("K-1 missing")
	}
	if origin.RowSpan() != 1 || origin.ColSpan() != 2 {
		t.Errorf("spanner span = %dx%d, want 1x2", origin.RowSpan(), origin.ColSpan())
	}
	if origin.GridRow != 0 || origin.GridColumn != 0 {
		t.Errorf("spanner cell = (%d,%d), want (0,0)", origin.GridRow, origin.GridColumn)
	}
	if origin.Width != 600 || origin.Height != 300 {
		t.Errorf("spanner dims = %vx%v, want 600x300 (the union)", origin.Width, origin.Height)
	}
	// A non-spanned cell keeps the standard size.
	if c := labels["K-3"]; c == nil || c.Width != 300 || c.Height != 300 || c.RowSpan() != 1 || c.ColSpan() != 1 {
		t.Errorf("K-3 = %+v, want the plain 300x300 1x1 cell", c)
	}

	// The store agrees (the returned slice is the source of the API payload).
	all, err := store.ListContainers(ctx)
	if err != nil {
		t.Fatalf("ListContainers: %v", err)
	}
	if len(all) != 7 {
		t.Errorf("store has %d containers, want 7", len(all))
	}
}

// TestCreateShelfWithGrid_SpanWaterfall pins the same merge in waterfall
// fill order (a vertical span, top cell as origin) — numbering follows the
// waterfall, and the union is a height sum.
func TestCreateShelfWithGrid_SpanWaterfall(t *testing.T) {
	store := newTestStore(t)
	svc := services.NewShelfService(store)
	ctx := context.Background()

	// Waterfall 2×4: column 0 = 1,2 · column 1 = 3,4 · column 2 = 5,6 ·
	// column 3 = 7,8. A 2×1 span at (0,1) merges K-3 over K-4.
	_, containers, err := svc.CreateShelfWithGrid(ctx, "M", "Waterfall span",
		1200, 600, 300, 2, 4, "waterfall", 300, 300, 300,
		[]services.ContainerSpanSpec{{GridRow: 0, GridColumn: 1, SpanRows: 2, SpanCols: 1}}, nil, nil)
	if err != nil {
		t.Fatalf("CreateShelfWithGrid: %v", err)
	}
	if len(containers) != 7 {
		t.Fatalf("%d containers, want 7", len(containers))
	}
	labels := map[string]*models.Container{}
	for i := range containers {
		labels[containers[i].DisplayLabel] = &containers[i]
	}
	if _, exists := labels["M-4"]; exists {
		t.Error("M-4 (covered) must have no record")
	}
	origin := labels["M-3"]
	if origin == nil {
		t.Fatal("M-3 missing")
	}
	if origin.RowSpan() != 2 || origin.ColSpan() != 1 {
		t.Errorf("span = %dx%d, want 2x1", origin.RowSpan(), origin.ColSpan())
	}
	if origin.Width != 300 || origin.Height != 600 {
		t.Errorf("spanner dims = %vx%v, want 300x600", origin.Width, origin.Height)
	}
}

// TestCreateShelfWithGrid_SpanValidation pins the 400-class failures: an
// out-of-bounds span and overlapping spans are rejected, and nothing is
// written (no orphan shelf).
func TestCreateShelfWithGrid_SpanValidation(t *testing.T) {
	store := newTestStore(t)
	svc := services.NewShelfService(store)
	ctx := context.Background()

	if _, _, err := svc.CreateShelfWithGrid(ctx, "N", "Overshoot",
		1200, 600, 300, 2, 4, "reading", 300, 300, 300,
		[]services.ContainerSpanSpec{{GridRow: 1, GridColumn: 3, SpanRows: 1, SpanCols: 2}}, nil, nil); err == nil {
		t.Error("a span running off the grid must be rejected")
	} else {
		var specErr *services.GridSpecValidationError
		if !errors.As(err, &specErr) {
			t.Errorf("want GridSpecValidationError, got %T: %v", err, err)
		}
	}

	if _, _, err := svc.CreateShelfWithGrid(ctx, "N", "Overlap",
		1200, 600, 300, 2, 4, "reading", 300, 300, 300,
		[]services.ContainerSpanSpec{
			{GridRow: 0, GridColumn: 0, SpanRows: 1, SpanCols: 2},
			{GridRow: 0, GridColumn: 1, SpanRows: 1, SpanCols: 2}, // shares cell (0,1)
		}, nil, nil); err == nil {
		t.Error("overlapping spans must be rejected")
	}

	shelves, err := store.ListShelves(ctx)
	if err != nil {
		t.Fatalf("ListShelves: %v", err)
	}
	if len(shelves) != 0 {
		t.Errorf("rejected creations must not leave shelves behind, got %d", len(shelves))
	}
}

// TestCreateShelfWithGrid_IgnoredCells pins the wizard's per-cell disable
// toggle: a disabled PLAIN cell and a disabled span
// ORIGIN both get Ignored=true records (reserved compartments — ghosted on
// the canvas, excluded from storage), every other container is enabled, and
// the store round-trips the flag (the API payload is the store's).
func TestCreateShelfWithGrid_IgnoredCells(t *testing.T) {
	store := newTestStore(t)
	svc := services.NewShelfService(store)
	ctx := context.Background()

	// 2×2 reading shelf (K-1..K-4), one 1×2 span over the top row (K-1
	// absorbs K-2). The span ORIGIN is disabled + the bottom-left cell.
	_, containers, err := svc.CreateShelfWithGrid(ctx, "K", "Reserved shelf",
		1200, 600, 300, 2, 2, "reading", 300, 300, 300,
		[]services.ContainerSpanSpec{{GridRow: 0, GridColumn: 0, SpanRows: 1, SpanCols: 2}},
		nil,
		[]services.ContainerIgnoredSpec{
			{GridRow: 0, GridColumn: 0}, // the span origin
			{GridRow: 1, GridColumn: 0}, // a plain cell
		})
	if err != nil {
		t.Fatalf("CreateShelfWithGrid: %v", err)
	}
	if len(containers) != 3 { // 4 cells - 1 absorbed
		t.Fatalf("%d containers, want 3 (one absorbed into the span)", len(containers))
	}
	labels := map[string]*models.Container{}
	for i := range containers {
		labels[containers[i].DisplayLabel] = &containers[i]
	}
	if c := labels["K-1"]; c == nil || !c.Ignored {
		t.Errorf("K-1 (disabled span origin) = %+v, want Ignored=true", c)
	}
	if c := labels["K-3"]; c == nil || !c.Ignored {
		t.Errorf("K-3 (disabled plain cell) = %+v, want Ignored=true", c)
	}
	if c := labels["K-4"]; c == nil || c.Ignored {
		t.Errorf("K-4 (untouched) Ignored = %v, want false", c.Ignored)
	}
	if _, exists := labels["K-2"]; exists {
		t.Error("K-2 (absorbed into the span) must have no record at all")
	}
	// The store agrees (the returned slice is the source of the API payload).
	all, err := store.ListContainers(ctx)
	if err != nil {
		t.Fatalf("ListContainers: %v", err)
	}
	ignored := 0
	for i := range all {
		if all[i].Ignored {
			ignored++
		}
	}
	if ignored != 2 {
		t.Errorf("store has %d ignored containers, want 2", ignored)
	}
}

// TestCreateShelfWithGrid_IgnoredOutOfBounds pins the 400-class failure: an
// out-of-bounds disabled coordinate is a user-input spec error, and nothing
// is written (no orphan shelf).
func TestCreateShelfWithGrid_IgnoredOutOfBounds(t *testing.T) {
	store := newTestStore(t)
	svc := services.NewShelfService(store)
	ctx := context.Background()

	if _, _, err := svc.CreateShelfWithGrid(ctx, "L", "OOB reserved",
		1200, 600, 300, 2, 2, "reading", 300, 300, 300,
		nil, nil,
		[]services.ContainerIgnoredSpec{{GridRow: 5, GridColumn: 0}}); err == nil {
		t.Error("an out-of-bounds disabled cell must be rejected")
	} else {
		var specErr *services.GridSpecValidationError
		if !errors.As(err, &specErr) {
			t.Errorf("want GridSpecValidationError, got %T: %v", err, err)
		}
	}
	shelves, err := store.ListShelves(ctx)
	if err != nil {
		t.Fatalf("ListShelves: %v", err)
	}
	if len(shelves) != 0 {
		t.Errorf("rejected creation must not leave shelves behind, got %d", len(shelves))
	}
}

// TestCreateShelfWithGrid_DimensionOverrides pins the per-cell sizing
// overrides (the wizard's non-uniform modes): an overridden axis replaces
// the standard, the other axis falls back to it.
func TestCreateShelfWithGrid_DimensionOverrides(t *testing.T) {
	store := newTestStore(t)
	svc := services.NewShelfService(store)
	ctx := context.Background()

	_, containers, err := svc.CreateShelfWithGrid(ctx, "P", "Varied shelf",
		1200, 600, 300, 2, 2, "reading", 300, 200, 300, nil,
		[]services.ContainerDimOverride{
			{GridRow: 0, GridColumn: 0, Width: 400},  // wider bin
			{GridRow: 1, GridColumn: 1, Height: 250}, // taller cell
		}, nil)
	if err != nil {
		t.Fatalf("CreateShelfWithGrid: %v", err)
	}
	labels := map[string]*models.Container{}
	for i := range containers {
		labels[containers[i].DisplayLabel] = &containers[i]
	}
	checks := map[string][2]float64{
		"P-1": {400, 200}, // overridden width, standard height
		"P-2": {300, 200}, // untouched
		"P-3": {300, 200}, // untouched
		"P-4": {300, 250}, // standard width, overridden height
	}
	for label, want := range checks {
		c := labels[label]
		if c == nil {
			t.Errorf("%s missing", label)
			continue
		}
		if c.Width != want[0] || c.Height != want[1] {
			t.Errorf("%s = %vx%v, want %vx%v", label, c.Width, c.Height, want[0], want[1])
		}
	}
}

// TestCreateShelfWithGrid_SpanWithOverrides pins the composition: the
// spanner's union size is computed from the covered cells' EFFECTIVE
// dimensions (overrides included) — the non-uniform modes and the merge
// compose (the union rule is dimension-source-agnostic).
func TestCreateShelfWithGrid_SpanWithOverrides(t *testing.T) {
	store := newTestStore(t)
	svc := services.NewShelfService(store)
	ctx := context.Background()

	// 2×2, standard 300 wide × 200 high; row 1's cells are 300 tall (the
	// "vary-height" mode: per-row heights, width stays 300).
	_, containers, err := svc.CreateShelfWithGrid(ctx, "Q", "Varied span",
		1200, 800, 300, 2, 2, "reading", 300, 200, 300,
		[]services.ContainerSpanSpec{{GridRow: 1, GridColumn: 0, SpanRows: 1, SpanCols: 2}},
		[]services.ContainerDimOverride{
			{GridRow: 1, GridColumn: 0, Height: 300},
			{GridRow: 1, GridColumn: 1, Height: 300},
		}, nil)
	if err != nil {
		t.Fatalf("CreateShelfWithGrid: %v", err)
	}
	if len(containers) != 3 {
		t.Fatalf("%d containers, want 3 (one absorbed)", len(containers))
	}
	labels := map[string]*models.Container{}
	for i := range containers {
		labels[containers[i].DisplayLabel] = &containers[i]
	}
	origin := labels["Q-3"] // the spanner (row 1, col 0)
	if origin == nil {
		t.Fatal("Q-3 missing")
	}
	if origin.Width != 600 || origin.Height != 300 {
		t.Errorf("spanner dims = %vx%v, want 600x300 (the overridden row height)", origin.Width, origin.Height)
	}
	if c := labels["Q-1"]; c == nil || c.Height != 200 {
		t.Errorf("Q-1 = %+v, want the standard 200 height (unspanned row)", c)
	}
}

// TestCreateShelfWithGrid_DimensionValidation pins the 400-class failures
// for the overrides: out-of-bounds, negative, and duplicate cell addresses.
func TestCreateShelfWithGrid_DimensionValidation(t *testing.T) {
	store := newTestStore(t)
	svc := services.NewShelfService(store)
	ctx := context.Background()

	if _, _, err := svc.CreateShelfWithGrid(ctx, "R", "OOB",
		1200, 600, 300, 2, 2, "reading", 300, 200, 300, nil,
		[]services.ContainerDimOverride{{GridRow: 5, GridColumn: 0, Width: 400}}, nil); err == nil {
		t.Error("an out-of-bounds override must be rejected")
	}
	if _, _, err := svc.CreateShelfWithGrid(ctx, "R", "Negative",
		1200, 600, 300, 2, 2, "reading", 300, 200, 300, nil,
		[]services.ContainerDimOverride{{GridRow: 0, GridColumn: 0, Height: -5}}, nil); err == nil {
		t.Error("a negative override must be rejected")
	}
	if _, _, err := svc.CreateShelfWithGrid(ctx, "R", "Duplicate",
		1200, 600, 300, 2, 2, "reading", 300, 200, 300, nil,
		[]services.ContainerDimOverride{
			{GridRow: 0, GridColumn: 0, Width: 400},
			{GridRow: 0, GridColumn: 0, Height: 250},
		}, nil); err == nil {
		t.Error("a duplicate override for one cell must be rejected")
	}

	shelves, err := store.ListShelves(ctx)
	if err != nil {
		t.Fatalf("ListShelves: %v", err)
	}
	if len(shelves) != 0 {
		t.Errorf("rejected creations must not leave shelves behind, got %d", len(shelves))
	}
}

// TestCreateShelfWithGrid_BlankContainerDims_TilesShelf reproduces a
// regression: the wizard's "each container sized individually" mode with
// every per-cell entry blank sends NO standard AND no overrides, so without
// the share fallback every container would be stored 0×0 (the canvas then
// rendered its 400×250 last resort, one column past the shelf frame). The
// containers must be stored at the shelf's share per cell — tiling it
// exactly — and their depth must default to the shelf's.
func TestCreateShelfWithGrid_BlankContainerDims_TilesShelf(t *testing.T) {
	store := newTestStore(t)
	svc := services.NewShelfService(store)

	shelf, containers, err := svc.CreateShelfWithGrid(context.Background(), "A", "blank dims",
		1200, 1200, 300, 4, 4, "reading", 0, 0, 0, nil, nil, nil)
	if err != nil {
		t.Fatalf("CreateShelfWithGrid failed: %v", err)
	}
	if len(containers) != 16 {
		t.Fatalf("Expected 16 containers, got %d", len(containers))
	}
	wantW := shelf.Width / float64(shelf.GridColumns)
	wantH := shelf.Height / float64(shelf.GridRows)
	for i := range containers {
		c := &containers[i]
		if c.Width != wantW || c.Height != wantH {
			t.Errorf("%s: dims = %g×%g, want %g×%g (the shelf's share per cell)", c.DisplayLabel, c.Width, c.Height, wantW, wantH)
		}
		if c.Depth != shelf.Depth {
			t.Errorf("%s: depth = %g, want %g (the shelf's depth)", c.DisplayLabel, c.Depth, shelf.Depth)
		}
	}
}

// TestCreateShelfWithGrid_BlankDims_SpanUnion — a span whose covered cells
// were all blank gets the UNION of their shares (a 1×2 vertical span on a
// 1200×1200 4×4 shelf → 300×600), and the absorbed cells get no records.
func TestCreateShelfWithGrid_BlankDims_SpanUnion(t *testing.T) {
	store := newTestStore(t)
	svc := services.NewShelfService(store)

	spans := []services.ContainerSpanSpec{{GridRow: 1, GridColumn: 1, SpanRows: 2, SpanCols: 1}}
	_, containers, err := svc.CreateShelfWithGrid(context.Background(), "A", "span",
		1200, 1200, 300, 4, 4, "reading", 0, 0, 300, spans, nil, nil)
	if err != nil {
		t.Fatalf("CreateShelfWithGrid failed: %v", err)
	}
	if len(containers) != 15 {
		t.Fatalf("Expected 15 containers (16 cells − 1 absorbed), got %d", len(containers))
	}
	foundSpan := false
	for i := range containers {
		c := &containers[i]
		if c.SpanRows == nil || *c.SpanRows != 2 {
			continue
		}
		foundSpan = true
		if c.Width != 300 || c.Height != 600 {
			t.Errorf("span origin %s: %g×%g, want 300×600 (union of the covered cells' shares)", c.DisplayLabel, c.Width, c.Height)
		}
	}
	if !foundSpan {
		t.Fatal("no span origin container found")
	}
}

// --- Shelf tab order ---

// createTabShelf creates a minimal lettered shelf (no grid) and returns it.
func createTabShelf(t *testing.T, store database.Store, letter string) *models.Shelf {
	t.Helper()
	sh := &models.Shelf{Letter: letter}
	if err := store.CreateShelf(context.Background(), sh); err != nil {
		t.Fatalf("CreateShelf(%q): %v", letter, err)
	}
	return sh
}

// TestNormalizeTabOrder_DemoFirstThenAZ — the canonical sequence is the demo
// shelf (if present) first, then A->Z by letter, dense 1..N; a second pass
// changes nothing (idempotent, no updated_at churn).
func TestNormalizeTabOrder_DemoFirstThenAZ(t *testing.T) {
	store := newTestStore(t)
	svc := services.NewShelfService(store)

	// Create in non-alphabetical order, plus the demo shelf.
	createTabShelf(t, store, "C")
	createTabShelf(t, store, "A")
	createTabShelf(t, store, "B")
	demo := &models.Shelf{ShelfUUID: services.DemoShelfUUID, Letter: "DEMO"}
	if err := store.CreateShelf(context.Background(), demo); err != nil {
		t.Fatalf("CreateShelf(DEMO): %v", err)
	}

	changed, err := svc.NormalizeTabOrder(context.Background())
	if err != nil {
		t.Fatalf("NormalizeTabOrder: %v", err)
	}
	if changed != 4 {
		t.Errorf("changed = %d, want 4 (all were unassigned)", changed)
	}

	got, err := svc.ListShelves(context.Background())
	if err != nil {
		t.Fatalf("ListShelves: %v", err)
	}
	want := []string{"DEMO", "A", "B", "C"}
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d", len(got), len(want))
	}
	for i, sh := range got {
		if sh.Letter != want[i] {
			t.Errorf("position %d = %q, want %q", i+1, sh.Letter, want[i])
		}
		if sh.TabOrder != i+1 {
			t.Errorf("%s: tab_order = %d, want %d (dense)", sh.Letter, sh.TabOrder, i+1)
		}
	}

	// Idempotent: a second pass changes nothing.
	again, err := svc.NormalizeTabOrder(context.Background())
	if err != nil {
		t.Fatalf("second NormalizeTabOrder: %v", err)
	}
	if again != 0 {
		t.Errorf("second pass changed = %d, want 0 (idempotent)", again)
	}
}

// TestNormalizeTabOrder_ResequencesOnLetterChange — renaming a shelf moves it
// in the A->Z sequence; the UpdateShelf hook re-canonicalizes automatically.
func TestNormalizeTabOrder_ResequencesOnLetterChange(t *testing.T) {
	store := newTestStore(t)
	svc := services.NewShelfService(store)

	a := createTabShelf(t, store, "A")
	createTabShelf(t, store, "B")
	createTabShelf(t, store, "C")

	if _, err := svc.NormalizeTabOrder(context.Background()); err != nil {
		t.Fatalf("NormalizeTabOrder: %v", err)
	}

	// Rename A -> D; the hook re-canonicalizes (D now sorts last).
	if err := svc.UpdateShelf(context.Background(), a.ShelfUUID, "D", "moved", 100, 100, 100,
		0, 0, "reading", 0, 0, 0, ""); err != nil {
		t.Fatalf("UpdateShelf: %v", err)
	}

	got, err := svc.ListShelves(context.Background())
	if err != nil {
		t.Fatalf("ListShelves: %v", err)
	}
	want := []string{"B", "C", "D"}
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d", len(got), len(want))
	}
	for i, sh := range got {
		if sh.Letter != want[i] {
			t.Errorf("position %d = %q, want %q", i+1, sh.Letter, want[i])
		}
	}
}

// TestNormalizeTabOrder_RenumberDenseOnDelete — deleting a shelf renumbers
// the survivors densely (no gaps) via the DeleteShelf hook.
func TestNormalizeTabOrder_RenumberDenseOnDelete(t *testing.T) {
	store := newTestStore(t)
	svc := services.NewShelfService(store)

	createTabShelf(t, store, "A")
	b := createTabShelf(t, store, "B")
	createTabShelf(t, store, "C")
	createTabShelf(t, store, "D")

	if _, err := svc.NormalizeTabOrder(context.Background()); err != nil {
		t.Fatalf("NormalizeTabOrder: %v", err)
	}

	if _, err := svc.DeleteShelf(context.Background(), b.ShelfUUID); err != nil {
		t.Fatalf("DeleteShelf: %v", err)
	}

	got, err := svc.ListShelves(context.Background())
	if err != nil {
		t.Fatalf("ListShelves: %v", err)
	}
	want := []string{"A", "C", "D"}
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d", len(got), len(want))
	}
	for i, sh := range got {
		if sh.Letter != want[i] {
			t.Errorf("position %d = %q, want %q", i+1, sh.Letter, want[i])
		}
		if sh.TabOrder != i+1 {
			t.Errorf("%s: tab_order = %d, want %d (dense, no gaps)", sh.Letter, sh.TabOrder, i+1)
		}
	}
}

// TestDeleteShelf_RehomesBooksToInbox — the delete re-homes residents per
// book class: present books are flagged for the Inbox (and counted); missing
// and checked-out books only lose the (now-dangling) home pointer. Books not
// on the shelf are untouched.
func TestDeleteShelf_RehomesBooksToInbox(t *testing.T) {
	store := newTestStore(t)
	svc := services.NewShelfService(store)

	shelf, containers, err := svc.CreateShelfWithGrid(ctx, "E", "Delete test",
		2400, 300, 250, 2, 2, "reading", 200.0, 300.0, 250.0, nil, nil, nil)
	if err != nil {
		t.Fatalf("CreateShelfWithGrid failed: %v", err)
	}
	if len(containers) != 4 {
		t.Fatalf("got %d containers, want 4", len(containers))
	}
	c0 := containers[0].ContainerUUID

	mk := func(isbn, title string, loc string, checkedIn, missing, needsPlacement bool) *models.Book {
		t.Helper()
		b := &models.Book{
			ISBN13:         isbn,
			Title:          title,
			SpineLength:    200,
			SpineWidth:     30,
			SpineDepth:     15,
			LastLocation:   loc,
			IsCheckedIn:    checkedIn,
			IsMissing:      missing,
			NeedsPlacement: needsPlacement,
		}
		if err := store.CreateBook(ctx, b); err != nil {
			t.Fatalf("CreateBook(%s): %v", title, err)
		}
		return b
	}

	// A second shelf hosts the "elsewhere" book — a resident of a SURVIVING
	// shelf, which the delete must leave completely alone.
	_, otherContainers, err := svc.CreateShelfWithGrid(ctx, "F", "Survivor shelf",
		2400, 300, 250, 1, 1, "reading", 200.0, 300.0, 250.0, nil, nil, nil)
	if err != nil {
		t.Fatalf("CreateShelfWithGrid(F) failed: %v", err)
	}
	elsewhereLoc := otherContainers[0].ContainerUUID

	present := mk("9780000000011", "Present Book", c0, true, false, false)
	missing := mk("9780000000022", "Missing Book", c0, true, true, false)
	out := mk("9780000000033", "Checked-Out Book", c0, false, false, false)
	elsewhere := mk("9780000000044", "Elsewhere Book", elsewhereLoc, true, false, false)

	n, err := svc.DeleteShelf(ctx, shelf.ShelfUUID)
	if err != nil {
		t.Fatalf("DeleteShelf: %v", err)
	}
	if n != 1 {
		t.Errorf("rehomed = %d, want 1 (only the PRESENT book is counted)", n)
	}

	// Shelf and its containers are gone.
	if _, err := store.GetShelfByUUID(ctx, shelf.ShelfUUID); err == nil {
		t.Error("shelf should be deleted")
	}

	check := func(b *models.Book, wantLoc string, wantNeedsPlacement bool) {
		t.Helper()
		got, err := store.GetBookByUUID(ctx, b.BookUUID)
		if err != nil {
			t.Fatalf("GetBookByUUID(%s): %v", b.Title, err)
		}
		if got.LastLocation != wantLoc {
			t.Errorf("%s: LastLocation = %q, want %q", b.Title, got.LastLocation, wantLoc)
		}
		if got.NeedsPlacement != wantNeedsPlacement {
			t.Errorf("%s: NeedsPlacement = %v, want %v", b.Title, got.NeedsPlacement, wantNeedsPlacement)
		}
	}

	check(present, "", true)
	check(missing, "", false)
	check(out, "", false)
	check(elsewhere, elsewhereLoc, false) // untouched

	// The inbox condition: present + missing + checked-out all surface now.
	books, err := store.ListBooks(ctx, database.BookFilter{})
	if err != nil {
		t.Fatalf("ListBooks: %v", err)
	}
	awaiting := 0
	for _, b := range books {
		if b.LastLocation == "" || b.IsMissing || b.NeedsPlacement {
			awaiting++
		}
	}
	if awaiting != 3 {
		t.Errorf("inbox count = %d, want 3", awaiting)
	}
}

// TestNormalizeTabOrder_EmptyLibrary — nothing to do, no error.
func TestNormalizeTabOrder_EmptyLibrary(t *testing.T) {
	store := newTestStore(t)
	svc := services.NewShelfService(store)
	if n, err := svc.NormalizeTabOrder(context.Background()); err != nil {
		t.Fatalf("NormalizeTabOrder: %v", err)
	} else if n != 0 {
		t.Errorf("n = %d, want 0", n)
	}
}

// TestListShelves_DisplayOrder — the display sort: demo shelf first no matter
// its stored order value, then the assigned tab_order ascending, and
// UNASSIGNED (0) shelves sort LAST, with the letter tie-break among them.
// (The store returns letter-ASC; the service must reorder by tab_order.)
func TestListShelves_DisplayOrder(t *testing.T) {
	store := newTestStore(t)
	svc := services.NewShelfService(store)

	mk := func(uuid, letter string, tabOrder int) {
		sh := &models.Shelf{ShelfUUID: uuid, Letter: letter, TabOrder: tabOrder}
		if err := store.CreateShelf(context.Background(), sh); err != nil {
			t.Fatalf("CreateShelf(%s): %v", letter, err)
		}
	}

	mk("u-z", "Z", 0) // unassigned
	mk("u-a", "A", 0) // unassigned
	mk("s-3", "C", 3)
	mk("s-1", "A", 1)
	mk("s-2", "B", 2)
	mk(services.DemoShelfUUID, "DEMO", 9) // stale order value: still first

	got, err := svc.ListShelves(context.Background())
	if err != nil {
		t.Fatalf("ListShelves: %v", err)
	}
	wantUUIDs := []string{
		services.DemoShelfUUID, // demo always first
		"s-1", "s-2", "s-3",    // assigned, ascending
		"u-a", "u-z", // unassigned last (letter tie-break)
	}
	if len(got) != len(wantUUIDs) {
		t.Fatalf("len = %d, want %d", len(got), len(wantUUIDs))
	}
	for i, want := range wantUUIDs {
		if got[i].ShelfUUID != want {
			t.Errorf("position %d = %s (%s), want %s", i+1, got[i].ShelfUUID, got[i].Letter, want)
		}
	}
}

// TestDuplicateShelf_NotFound pins the service-level not-found sentinel (the
// handler maps it to HTTP 404).
func TestDuplicateShelf_NotFound(t *testing.T) {
	store := newTestStore(t)
	svc := services.NewShelfService(store)

	_, _, err := svc.DuplicateShelf(context.Background(), "no-such-shelf")
	if !errors.Is(err, services.ErrShelfNotFound) {
		t.Errorf("DuplicateShelf error = %v, want ErrShelfNotFound", err)
	}
}

// TestDuplicateShelf_HardwareCopy covers the duplicate-shelf contract: next-free
// letter, full container copy (span / state / adjustments / diagonal edge),
// label re-derivation, SpannedBy re-aim, no photo, source untouched.
func TestDuplicateShelf_HardwareCopy(t *testing.T) {
	store := newTestStore(t)
	svc := services.NewShelfService(store)
	ctx := context.Background()

	// Source shelf A: 2×2 with a 1×2 span merged at the top-left, a per-cell
	// dimension override at (1,0), a disabled cell at (1,1).
	shelfA, contA, err := svc.CreateShelfWithGrid(ctx, "A", "source shelf",
		1200, 2000, 350, 2, 2, "reading", 300, 250, 300,
		[]services.ContainerSpanSpec{{GridRow: 0, GridColumn: 0, SpanRows: 1, SpanCols: 2}},
		[]services.ContainerDimOverride{{GridRow: 1, GridColumn: 0, Width: 280, Height: 240}},
		[]services.ContainerIgnoredSpec{{GridRow: 1, GridColumn: 1}})
	if err != nil {
		t.Fatalf("CreateShelfWithGrid(A): %v", err)
	}
	if len(contA) != 3 {
		t.Fatalf("source containers = %d, want 3 (the span absorbs one cell)", len(contA))
	}

	// Consume letter B so the duplicate must take C.
	if _, _, err := svc.CreateShelfWithGrid(ctx, "B", "other shelf",
		800, 1600, 300, 1, 1, "reading", 400, 300, 300, nil, nil, nil); err != nil {
		t.Fatalf("CreateShelfWithGrid(B): %v", err)
	}

	// Index the source containers by grid cell.
	byCell := make(map[string]models.Container, len(contA))
	for _, c := range contA {
		byCell[fmt.Sprintf("%d,%d", c.GridRow, c.GridColumn)] = c
	}
	midCell, ok := byCell["1,0"]
	if !ok {
		t.Fatal("no container at (1,0)")
	}
	ignoredCell, ok := byCell["1,1"]
	if !ok {
		t.Fatal("no container at (1,1)")
	}

	// Post-creation changes the duplicate must carry over: a span-merge at
	// (1,0) absorbing the disabled (1,1) (the SpannedBy back-reference), a
	// canvas-resized adjusted width, a diagonal edge.
	span2 := 2
	adjW := 260.0
	mid := midCell
	mid.SpanCols = &span2
	mid.AdjustedWidthMM = &adjW
	mid.DiagonalEdge = `{"type":"slope","angle":30.5,"side":"top"}`
	if err := store.UpdateContainer(ctx, &mid); err != nil {
		t.Fatalf("UpdateContainer(mid): %v", err)
	}
	ign := ignoredCell
	ign.SpannedBy = midCell.ContainerUUID
	if err := store.UpdateContainer(ctx, &ign); err != nil {
		t.Fatalf("UpdateContainer(ignored): %v", err)
	}

	dup, dupCont, err := svc.DuplicateShelf(ctx, shelfA.ShelfUUID)
	if err != nil {
		t.Fatalf("DuplicateShelf: %v", err)
	}

	// The shelf row.
	if dup.Letter != "C" {
		t.Errorf("duplicate letter = %q, want C (A+B taken)", dup.Letter)
	}
	if dup.ShelfUUID == shelfA.ShelfUUID {
		t.Error("duplicate reused the source shelf UUID")
	}
	if dup.Description != "source shelf" || dup.Width != 1200 || dup.Height != 2000 ||
		dup.Depth != 350 || dup.FillColour != shelfA.FillColour {
		t.Errorf("shelf hardware not copied: %+v", dup)
	}
	if dup.ImageURL != "" || dup.PhotoX != 0 || dup.PhotoY != 0 || dup.PhotoW != 0 || dup.PhotoH != 0 {
		t.Errorf("photo must not carry over: %+v", dup)
	}
	if dup.TabOrder == 0 {
		t.Error("duplicate tab_order not canonicalized")
	}
	if len(dupCont) != 3 {
		t.Fatalf("duplicate containers = %d, want 3", len(dupCont))
	}

	// The container copies, matched back to their source twins by cell.
	dupByCell := make(map[string]models.Container, len(dupCont))
	seenUUIDs := make(map[string]bool)
	for i := range dupCont {
		c := &dupCont[i]
		if c.BelongsToShelf != dup.ShelfUUID {
			t.Errorf("%s belongs to %s, want the duplicate %s", c.DisplayLabel, c.BelongsToShelf, dup.ShelfUUID)
		}
		if seenUUIDs[c.ContainerUUID] {
			t.Errorf("duplicate container UUID reused: %s", c.ContainerUUID)
		}
		seenUUIDs[c.ContainerUUID] = true
		dupByCell[fmt.Sprintf("%d,%d", c.GridRow, c.GridColumn)] = *c
	}

	for _, key := range []string{"0,0", "1,0", "1,1"} {
		src, ok1 := byCell[key]
		dst, ok2 := dupByCell[key]
		if !ok1 || !ok2 {
			t.Errorf("cell %s missing from source or duplicate", key)
			continue
		}
		if dst.ContainerUUID == src.ContainerUUID {
			t.Errorf("cell %s: source container UUID reused in the duplicate", key)
		}
		// The label suffix (including the letter prefix) survives intact.
		wantLabel := dup.Letter + strings.TrimPrefix(src.DisplayLabel, shelfA.Letter)
		if dst.DisplayLabel != wantLabel {
			t.Errorf("cell %s label = %q, want %q", key, dst.DisplayLabel, wantLabel)
		}
	}

	if got := dupByCell["0,0"]; got.SpanCols == nil || *got.SpanCols != 2 {
		t.Errorf("span origin (0,0) SpanCols = %v, want 2", got.SpanCols)
	}
	if got := dupByCell["1,0"]; got.SpanCols == nil || *got.SpanCols != 2 ||
		got.AdjustedWidthMM == nil || *got.AdjustedWidthMM != 260.0 ||
		got.DiagonalEdge == "" {
		t.Errorf("(1,0) copy lost its post-creation state: %+v", got)
	}
	gotIgnored := dupByCell["1,1"]
	if !gotIgnored.Ignored {
		t.Error("(1,1) copy lost its disabled (ignored) state")
	}
	if gotIgnored.SpannedBy != dupByCell["1,0"].ContainerUUID {
		t.Errorf("(1,1) SpannedBy = %q, want the duplicate (1,0) %q", gotIgnored.SpannedBy, dupByCell["1,0"].ContainerUUID)
	}

	// The source must be untouched.
	if fresh, err := store.GetShelfByUUID(ctx, shelfA.ShelfUUID); err != nil || fresh.Letter != "A" {
		t.Errorf("source shelf mutated: %v (letter %q)", err, fresh.Letter)
	}
	freshAll, err := store.ListContainers(ctx)
	if err != nil {
		t.Fatalf("ListContainers: %v", err)
	}
	var freshIgnored *models.Container
	for i := range freshAll {
		if freshAll[i].BelongsToShelf == shelfA.ShelfUUID && freshAll[i].GridRow == 1 && freshAll[i].GridColumn == 1 {
			freshIgnored = &freshAll[i]
		}
	}
	if freshIgnored == nil || freshIgnored.SpannedBy != midCell.ContainerUUID {
		t.Errorf("source (1,1) SpannedBy mutated: %+v", freshIgnored)
	}
}
