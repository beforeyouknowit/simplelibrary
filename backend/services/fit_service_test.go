// Tests for the fit-check / suggestion engine (FitService). These exercise the
// backend rules that Phase 5 relies on: the three fit rules, the dual-rect
// (canvas-adjusted) model, per-container occupancy, tight-clearance flags, the
// suggestion ordering, and the Settings-driven tight-fit threshold.
package services_test

import (
	"context"
	"strings"
	"testing"

	"simplelibrary/database"
	"simplelibrary/models"
	"simplelibrary/services"
)

var ctx = context.Background()

// mkShelf creates a shelf and returns its generated UUID.
func mkShelf(t *testing.T, store database.Store, letter string) string {
	t.Helper()
	sh := &models.Shelf{Letter: letter}
	if err := store.CreateShelf(ctx, sh); err != nil {
		t.Fatalf("CreateShelf(%q) failed: %v", letter, err)
	}
	return sh.ShelfUUID
}

// mkContainer creates a container in the given shelf and returns its UUID.
func mkContainer(t *testing.T, store database.Store, shelfUUID, label string, w, h, d float64) string {
	t.Helper()
	c := &models.Container{
		BelongsToShelf: shelfUUID,
		DisplayLabel:   label,
		Width:          w,
		Height:         h,
		Depth:          d,
	}
	if err := store.CreateContainer(ctx, c); err != nil {
		t.Fatalf("CreateContainer(%q) failed: %v", label, err)
	}
	return c.ContainerUUID
}

// mkBook creates a book and returns its UUID.
func mkBook(t *testing.T, store database.Store, loc string, sl, sw, sd float64, checkedIn bool) string {
	t.Helper()
	b := &models.Book{
		Title:        "Test Book",
		SpineLength:  sl,
		SpineWidth:   sw,
		SpineDepth:   sd,
		LastLocation: loc,
		IsCheckedIn:  checkedIn,
	}
	if err := store.CreateBook(ctx, b); err != nil {
		t.Fatalf("CreateBook failed: %v", err)
	}
	return b.BookUUID
}

// newFit builds a fresh temp store and its fit service.
func newFit(t *testing.T) (database.Store, *services.FitService) {
	t.Helper()
	store := newTestStore(t)
	return store, services.NewFitService(store)
}

// --- CheckFit ---

func TestCheckFit_Fits(t *testing.T) {
	store, svc := newFit(t)
	shA := mkShelf(t, store, "A")
	c := mkContainer(t, store, shA, "A-1", 300, 300, 300)

	res, err := svc.CheckFit(ctx, &models.Book{SpineLength: 200, SpineWidth: 100, SpineDepth: 20}, c)
	if err != nil {
		t.Fatalf("CheckFit failed: %v", err)
	}
	if !res.Checked {
		t.Fatal("expected Checked=true")
	}
	if !res.Fits {
		t.Fatalf("expected Fits=true, got reasons=%v", res.Reasons)
	}
}

func TestCheckFit_TooTall(t *testing.T) {
	store, svc := newFit(t)
	shA := mkShelf(t, store, "A")
	c := mkContainer(t, store, shA, "A-1", 300, 300, 300)

	// Book height (spine_length) exceeds the container height.
	res, err := svc.CheckFit(ctx, &models.Book{SpineLength: 400, SpineWidth: 100, SpineDepth: 20}, c)
	if err != nil {
		t.Fatalf("CheckFit failed: %v", err)
	}
	if res.Fits {
		t.Fatal("expected Fits=false for an over-tall book")
	}
	if len(res.Reasons) == 0 {
		t.Fatal("expected at least one reason")
	}
}

func TestCheckFit_TooDeep(t *testing.T) {
	store, svc := newFit(t)
	shA := mkShelf(t, store, "A")
	c := mkContainer(t, store, shA, "A-1", 300, 300, 300)

	// Book width (spine_width) exceeds the container depth.
	res, err := svc.CheckFit(ctx, &models.Book{SpineLength: 100, SpineWidth: 400, SpineDepth: 20}, c)
	if err != nil {
		t.Fatalf("CheckFit failed: %v", err)
	}
	if res.Fits {
		t.Fatal("expected Fits=false for an over-deep book")
	}
}

func TestCheckFit_WidthFull(t *testing.T) {
	store, svc := newFit(t)
	shA := mkShelf(t, store, "A")
	c := mkContainer(t, store, shA, "A-1", 300, 300, 300)

	// A neighbour already reserves 290mm of the 300mm width, leaving 10mm free.
	mkBook(t, store, c, 200, 100, 290, true)

	res, err := svc.CheckFit(ctx, &models.Book{SpineLength: 200, SpineWidth: 100, SpineDepth: 20}, c)
	if err != nil {
		t.Fatalf("CheckFit failed: %v", err)
	}
	if res.Fits {
		t.Fatal("expected Fits=false when the free width (10mm) is less than the book depth (20mm)")
	}
}

func TestCheckFit_SkipsIncompleteDims(t *testing.T) {
	store, svc := newFit(t)
	shA := mkShelf(t, store, "A")
	c := mkContainer(t, store, shA, "A-1", 300, 300, 300)

	// Missing depth → validate-when-present: skip the check entirely.
	res, err := svc.CheckFit(ctx, &models.Book{SpineLength: 9999, SpineWidth: 9999, SpineDepth: 0}, c)
	if err != nil {
		t.Fatalf("CheckFit failed: %v", err)
	}
	if res.Checked {
		t.Fatal("expected Checked=false for a book with incomplete dimensions")
	}
	if !res.Fits {
		t.Fatal("an unchecked book must report Fits=true")
	}
}

func TestCheckFit_NoContainer(t *testing.T) {
	_, svc := newFit(t)
	res, err := svc.CheckFit(ctx, &models.Book{SpineLength: 9999, SpineWidth: 9999, SpineDepth: 9999}, "")
	if err != nil {
		t.Fatalf("CheckFit failed: %v", err)
	}
	if res.Checked {
		t.Fatal("expected Checked=false when there is no target container")
	}
}

func TestCheckFit_UsesAdjustedHeight(t *testing.T) {
	store, svc := newFit(t)
	shA := mkShelf(t, store, "A")
	// Physical height is far too short, but the canvas-adjusted height is tall enough.
	c := mkContainer(t, store, shA, "A-1", 300, 100, 300)

	adjustedH := 300.0
	existing, err := store.GetContainerByUUID(ctx, c)
	if err != nil {
		t.Fatalf("GetContainerByUUID failed: %v", err)
	}
	existing.AdjustedHeightMM = &adjustedH
	if err := store.UpdateContainer(ctx, existing); err != nil {
		t.Fatalf("UpdateContainer failed: %v", err)
	}

	// spine_length=200 would fail against the physical 100mm height, but fits the
	// adjusted 300mm height — proving the fit-check uses the effective dimension.
	res, err := svc.CheckFit(ctx, &models.Book{SpineLength: 200, SpineWidth: 50, SpineDepth: 10}, c)
	if err != nil {
		t.Fatalf("CheckFit failed: %v", err)
	}
	if !res.Fits {
		t.Fatalf("expected the adjusted height to let the book fit, got reasons=%v", res.Reasons)
	}
}

// --- SuggestLocations ---

func TestSuggest_SameShelfFirst(t *testing.T) {
	store, svc := newFit(t)
	shA := mkShelf(t, store, "A")
	shB := mkShelf(t, store, "B")
	mkContainer(t, store, shA, "A-1", 300, 300, 300)
	currentA2 := mkContainer(t, store, shA, "A-2", 300, 300, 300)
	mkContainer(t, store, shB, "B-1", 300, 300, 300)

	book := &models.Book{SpineLength: 200, SpineWidth: 100, SpineDepth: 20}
	resp, err := svc.SuggestLocations(ctx, book, currentA2, 8)
	if err != nil {
		t.Fatalf("SuggestLocations failed: %v", err)
	}
	if len(resp.Suggestions) != 2 {
		t.Fatalf("expected 2 suggestions, got %d", len(resp.Suggestions))
	}
	// The same-shelf candidate (A-1) must be ranked before the other shelf (B-1).
	if got := resp.Suggestions[0].DisplayLabel; got != "A-1" {
		t.Errorf("first suggestion = %q, want A-1 (same shelf)", got)
	}
	if got := resp.Suggestions[1].DisplayLabel; got != "B-1" {
		t.Errorf("second suggestion = %q, want B-1", got)
	}
	if !resp.AnyFitFound {
		t.Error("expected AnyFitFound=true")
	}
}

func TestSuggest_LabelNumericOrder(t *testing.T) {
	store, svc := newFit(t)
	shA := mkShelf(t, store, "A")
	// Created deliberately out of order.
	mkContainer(t, store, shA, "A-10", 300, 300, 300)
	mkContainer(t, store, shA, "A-2", 300, 300, 300)
	mkContainer(t, store, shA, "A-1", 300, 300, 300)

	book := &models.Book{SpineLength: 200, SpineWidth: 100, SpineDepth: 20}
	resp, err := svc.SuggestLocations(ctx, book, "", 8)
	if err != nil {
		t.Fatalf("SuggestLocations failed: %v", err)
	}
	want := []string{"A-1", "A-2", "A-10"}
	if len(resp.Suggestions) != len(want) {
		t.Fatalf("expected %d suggestions, got %d", len(want), len(resp.Suggestions))
	}
	for i, w := range want {
		if got := resp.Suggestions[i].DisplayLabel; got != w {
			t.Errorf("suggestion[%d] = %q, want %q", i, got, w)
		}
	}
}

func TestSuggest_TightHeightFlag(t *testing.T) {
	store, svc := newFit(t)
	shA := mkShelf(t, store, "A")
	mkContainer(t, store, shA, "A-1", 300, 300, 300)

	// Height clearance is 15mm (300-285), under the default 10% (30mm) threshold.
	book := &models.Book{SpineLength: 285, SpineWidth: 50, SpineDepth: 10}
	resp, err := svc.SuggestLocations(ctx, book, "", 8)
	if err != nil {
		t.Fatalf("SuggestLocations failed: %v", err)
	}
	if len(resp.Suggestions) != 1 {
		t.Fatalf("expected 1 suggestion, got %d", len(resp.Suggestions))
	}
	s := resp.Suggestions[0]
	if !s.Fits {
		t.Fatalf("expected the candidate to fit, got tight=%v", s)
	}
	if !s.TightHeight {
		t.Error("expected TightHeight=true (clearance 15mm < 30mm threshold)")
	}
	if s.TightWidth || s.TightDepth {
		t.Errorf("did not expect tight width/depth, got %v", s)
	}
	if !s.Tight {
		t.Error("expected the aggregate Tight flag to be true")
	}
}

func TestSuggest_NoneFit(t *testing.T) {
	store, svc := newFit(t)
	shA := mkShelf(t, store, "A")
	mkContainer(t, store, shA, "A-1", 100, 100, 100)
	mkContainer(t, store, shA, "A-2", 100, 100, 100)

	book := &models.Book{SpineLength: 500, SpineWidth: 500, SpineDepth: 500}
	resp, err := svc.SuggestLocations(ctx, book, "", 8)
	if err != nil {
		t.Fatalf("SuggestLocations failed: %v", err)
	}
	if len(resp.Suggestions) != 0 {
		t.Errorf("expected no suggestions, got %d", len(resp.Suggestions))
	}
	if resp.AnyFitFound {
		t.Error("expected AnyFitFound=false")
	}
}

func TestSuggest_Limit(t *testing.T) {
	store, svc := newFit(t)
	shA := mkShelf(t, store, "A")
	mkContainer(t, store, shA, "A-1", 300, 300, 300)
	mkContainer(t, store, shA, "A-2", 300, 300, 300)
	mkContainer(t, store, shA, "A-3", 300, 300, 300)

	book := &models.Book{SpineLength: 200, SpineWidth: 100, SpineDepth: 20}
	resp, err := svc.SuggestLocations(ctx, book, "", 2)
	if err != nil {
		t.Fatalf("SuggestLocations failed: %v", err)
	}
	if len(resp.Suggestions) != 2 {
		t.Errorf("expected 2 suggestions (limit), got %d", len(resp.Suggestions))
	}
}

// --- AttachUsage / occupancy ---

func TestAttachUsage(t *testing.T) {
	store, svc := newFit(t)
	shA := mkShelf(t, store, "A")
	c := mkContainer(t, store, shA, "A-1", 300, 300, 300)

	// Two books reserving 50mm + 100mm of the 300mm width.
	mkBook(t, store, c, 200, 100, 50, true)
	mkBook(t, store, c, 200, 100, 100, true)

	containers, err := store.ListContainers(ctx)
	if err != nil {
		t.Fatalf("ListContainers failed: %v", err)
	}
	svc.AttachUsage(ctx, containers)

	var u *models.ContainerUsage
	for i := range containers {
		if containers[i].ContainerUUID == c {
			u = containers[i].Usage
		}
	}
	if u == nil {
		t.Fatal("expected usage to be attached")
	}
	if u.BookCount != 2 {
		t.Errorf("BookCount = %d, want 2", u.BookCount)
	}
	if u.UsedWidthMM != 150 {
		t.Errorf("UsedWidthMM = %v, want 150", u.UsedWidthMM)
	}
	if u.AvailableWidthMM != 150 {
		t.Errorf("AvailableWidthMM = %v, want 150", u.AvailableWidthMM)
	}
	if u.EffectiveWidthMM != 300 {
		t.Errorf("EffectiveWidthMM = %v, want 300", u.EffectiveWidthMM)
	}
}

func TestAttachUsage_ReservesMissingAndCheckedOut(t *testing.T) {
	store, svc := newFit(t)
	shA := mkShelf(t, store, "A")
	c := mkContainer(t, store, shA, "A-1", 300, 300, 300)

	// A checked-out book (60mm) and a checked-in-but-missing book (40mm) both
	// reserve their slot: occupancy is keyed on last_location, not presence.
	mkBook(t, store, c, 200, 100, 60, false) // checked out
	missingUUID := mkBook(t, store, c, 200, 100, 40, true)
	if err := store.UpdateBookMissing(ctx, missingUUID, true); err != nil {
		t.Fatalf("UpdateBookMissing failed: %v", err)
	}

	containers, _ := store.ListContainers(ctx)
	svc.AttachUsage(ctx, containers)
	var u *models.ContainerUsage
	for i := range containers {
		if containers[i].ContainerUUID == c {
			u = containers[i].Usage
		}
	}
	if u == nil {
		t.Fatal("expected usage to be attached")
	}
	if u.BookCount != 2 {
		t.Errorf("BookCount = %d, want 2", u.BookCount)
	}
	if u.UsedWidthMM != 100 { // 60 + 40
		t.Errorf("UsedWidthMM = %v, want 100", u.UsedWidthMM)
	}
}

// --- Settings-driven tight-fit threshold ---

func TestTightThreshold_FromConfig(t *testing.T) {
	store, svc := newFit(t)
	shA := mkShelf(t, store, "A")
	mkContainer(t, store, shA, "A-1", 300, 100, 300)

	book := &models.Book{SpineLength: 80, SpineWidth: 50, SpineDepth: 10} // height clearance 20mm

	// Default 10% threshold of 100mm = 10mm; clearance 20mm is NOT tight.
	resp, err := svc.SuggestLocations(ctx, book, "", 5)
	if err != nil {
		t.Fatalf("SuggestLocations failed: %v", err)
	}
	if len(resp.Suggestions) != 1 {
		t.Fatalf("expected 1 suggestion, got %d", len(resp.Suggestions))
	}
	if resp.Suggestions[0].TightHeight {
		t.Errorf("with the default 10%% threshold, 20mm clearance should not be tight")
	}

	// Raise the threshold to 25% (25mm); now 20mm clearance IS tight.
	cfg, err := store.GetLibraryConfig(ctx)
	if err != nil {
		t.Fatalf("GetLibraryConfig failed: %v", err)
	}
	cfg.FitClearanceThresholdPct = 25
	if err := store.SaveLibraryConfig(ctx, cfg); err != nil {
		t.Fatalf("SaveLibraryConfig failed: %v", err)
	}

	resp, err = svc.SuggestLocations(ctx, book, "", 5)
	if err != nil {
		t.Fatalf("SuggestLocations failed: %v", err)
	}
	if len(resp.Suggestions) != 1 {
		t.Fatalf("expected 1 suggestion, got %d", len(resp.Suggestions))
	}
	if !resp.Suggestions[0].TightHeight {
		t.Error("with a 25% threshold, 20mm clearance should be tight")
	}
}

// TestLabelNumber guards the label-numeric ordering helper against regressions.
func TestLabelNumber_OrderingHelpers(t *testing.T) {
	// exercise the same numeric ordering SuggestLocations relies on via the public API
	store, svc := newFit(t)
	shA := mkShelf(t, store, "A")
	mkContainer(t, store, shA, "A-9", 300, 300, 300)
	mkContainer(t, store, shA, "A-10", 300, 300, 300)
	mkContainer(t, store, shA, "A-2", 300, 300, 300)

	book := &models.Book{SpineLength: 100, SpineWidth: 50, SpineDepth: 10}
	resp, _ := svc.SuggestLocations(ctx, book, "", 8)
	// 2 < 9 < 10 numerically (a naive string sort would give 10,2,9).
	got := make([]string, 0, len(resp.Suggestions))
	for _, s := range resp.Suggestions {
		got = append(got, s.DisplayLabel)
	}
	if strings.Join(got, ",") != "A-2,A-9,A-10" {
		t.Errorf("label numeric ordering = %v, want [A-2 A-9 A-10]", got)
	}
}
