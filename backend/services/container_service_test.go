// Tests for the container lifecycle configuration (ContainerService):
// span validation, label uniqueness, and the ignored on/off book-decision rules.
package services_test

import (
	"strings"
	"testing"

	"simplelibrary/database"
	"simplelibrary/models"
	"simplelibrary/services"
)

func newContainerSvc(t *testing.T) (database.Store, *services.ContainerService) {
	t.Helper()
	store := newTestStore(t)
	return store, services.NewContainerService(store)
}

func ptr(i int) *int          { return &i }
func boolPtr(b bool) *bool    { return &b }
func strPtr(s string) *string { return &s }

// shelfWithGrid creates a shelf with a fixed grid and returns it.
func shelfWithGrid(t *testing.T, store database.Store, letter string, rows, cols int) *models.Shelf {
	t.Helper()
	sh := &models.Shelf{Letter: letter, GridRows: rows, GridColumns: cols}
	if err := store.CreateShelf(ctx, sh); err != nil {
		t.Fatalf("CreateShelf(%q): %v", letter, err)
	}
	return sh
}

func TestConfigureContainer_SpanWithinGrid(t *testing.T) {
	store, svc := newContainerSvc(t)
	sh := shelfWithGrid(t, store, "A", 2, 3)
	c := mkContainer(t, store, sh.ShelfUUID, "A-1", 100, 100, 100)

	res, err := svc.ConfigureContainer(ctx, c, services.ContainerConfigRequest{SpanRows: ptr(2), SpanCols: ptr(2)})
	if err != nil {
		t.Fatalf("ConfigureContainer: %v", err)
	}
	got, err := store.GetContainerByUUID(ctx, c)
	if err != nil {
		t.Fatalf("GetContainerByUUID: %v", err)
	}
	if got.RowSpan() != 2 || got.ColSpan() != 2 {
		t.Errorf("span = %dx%d, want 2x2", got.RowSpan(), got.ColSpan())
	}
	if res.Container.RowSpan() != 2 {
		t.Errorf("result span = %d, want 2", res.Container.RowSpan())
	}
}

func TestConfigureContainer_SpanExceedsGrid(t *testing.T) {
	store, svc := newContainerSvc(t)
	sh := shelfWithGrid(t, store, "B", 2, 3)
	c := mkContainer(t, store, sh.ShelfUUID, "B-1", 100, 100, 100)

	if _, err := svc.ConfigureContainer(ctx, c, services.ContainerConfigRequest{SpanRows: ptr(3)}); err == nil {
		t.Error("span_rows=3 on a 2-row grid must fail")
	}
	if _, err := svc.ConfigureContainer(ctx, c, services.ContainerConfigRequest{SpanCols: ptr(4)}); err == nil {
		t.Error("span_cols=4 on a 3-column grid must fail")
	}
}

func TestConfigureContainer_LabelCollision(t *testing.T) {
	store, svc := newContainerSvc(t)
	sh := shelfWithGrid(t, store, "C", 1, 2)
	mkContainer(t, store, sh.ShelfUUID, "C-1", 100, 100, 100) // sibling occupying the label (side effect only)
	c2 := mkContainer(t, store, sh.ShelfUUID, "C-2", 100, 100, 100)

	// A sibling already uses "C-1" (case-insensitive): reported, nothing written.
	res, err := svc.ConfigureContainer(ctx, c2, services.ContainerConfigRequest{DisplayLabel: strPtr("c-1")})
	if err != nil {
		t.Fatalf("label collision must not error: %v", err)
	}
	if res.LabelBusy == "" {
		t.Fatal("expected LabelBusy to be set")
	}
	if res.LabelBusy != "C-1" {
		t.Errorf("LabelBusy = %q, want C-1", res.LabelBusy)
	}
	got, err := store.GetContainerByUUID(ctx, c2)
	if err != nil {
		t.Fatalf("GetContainerByUUID: %v", err)
	}
	if got.DisplayLabel != "C-2" {
		t.Errorf("label was written on collision: %q, want C-2 unchanged", got.DisplayLabel)
	}

	// A free label applies.
	if _, err := svc.ConfigureContainer(ctx, c2, services.ContainerConfigRequest{DisplayLabel: strPtr("C-Top")}); err != nil {
		t.Fatalf("free label: %v", err)
	}
	got, _ = store.GetContainerByUUID(ctx, c2)
	if got.DisplayLabel != "C-Top" {
		t.Errorf("label = %q, want C-Top", got.DisplayLabel)
	}
}

// TestConfigureContainer_IgnoredBookRules pins the ignore decision rules:
// present residents are flagged (Inbox), missing ghosts are skipped, inbox
// books are untouched, the LastLocation pointer is KEPT, and re-enabling
// writes nothing to books.
func TestConfigureContainer_IgnoredBookRules(t *testing.T) {
	store, svc := newContainerSvc(t)
	sh := shelfWithGrid(t, store, "D", 1, 4)
	c := mkContainer(t, store, sh.ShelfUUID, "D-1", 300, 300, 300)
	// A second container for the checked-out book's home.
	other := mkContainer(t, store, sh.ShelfUUID, "D-2", 300, 300, 300)

	present := mkBook(t, store, c, 200, 100, 20, true)  // resting here → flagged
	missing := mkBook(t, store, c, 200, 100, 20, false) // ghost → skipped
	m := true
	if err := store.UpdateBook(ctx, bookAt(t, store, missing, &m)); err != nil {
		t.Fatalf("mark missing: %v", err)
	}
	inbox := mkBook(t, store, c, 200, 100, 20, true) // checked in, needs placement → untouched
	np := true
	ib := bookAt(t, store, inbox, &np)
	ib.NeedsPlacement = true
	if err := store.UpdateBook(ctx, ib); err != nil {
		t.Fatalf("set needs-placement: %v", err)
	}
	checkedOut := mkBook(t, store, other, 200, 100, 20, false) // lives elsewhere → untouched

	res, err := svc.ConfigureContainer(ctx, c, services.ContainerConfigRequest{Ignored: boolPtr(true)})
	if err != nil {
		t.Fatalf("ignore: %v", err)
	}
	if len(res.Flagged) != 1 || res.Flagged[0] != present {
		t.Fatalf("flagged = %v, want exactly [%s]", res.Flagged, present)
	}

	// The flagged book: NeedsPlacement + pointer kept.
	pb, err := store.GetBookByUUID(ctx, present)
	if err != nil {
		t.Fatalf("GetBookByUUID(present): %v", err)
	}
	if !pb.NeedsPlacement {
		t.Error("present book not flagged NeedsPlacement")
	}
	if pb.LastLocation != c {
		t.Error("LastLocation pointer must be kept (re-enable self-heals)")
	}
	// Missing book: untouched (NeedsPlacement false, pointer kept).
	mb, err := store.GetBookByUUID(ctx, missing)
	if err != nil {
		t.Fatalf("GetBookByUUID(missing): %v", err)
	}
	if mb.NeedsPlacement {
		t.Error("missing book must be skipped")
	}
	// Checked-out book: untouched.
	cb, _ := store.GetBookByUUID(ctx, checkedOut)
	if cb.NeedsPlacement {
		t.Error("checked-out book must be untouched")
	}

	// Re-enable: no book writes at all.
	if _, err := svc.ConfigureContainer(ctx, c, services.ContainerConfigRequest{Ignored: boolPtr(false)}); err != nil {
		t.Fatalf("re-enable: %v", err)
	}
	pb, _ = store.GetBookByUUID(ctx, present)
	if !pb.NeedsPlacement {
		t.Error("re-enable must NOT clear the placement flag (the user stores deliberately)")
	}
}

// bookAt fetches a book and sets its flags in one round-trip helper.
func bookAt(t *testing.T, store database.Store, uuid string, isMissing *bool) *models.Book {
	t.Helper()
	b, err := store.GetBookByUUID(ctx, uuid)
	if err != nil {
		t.Fatalf("GetBookByUUID: %v", err)
	}
	if isMissing != nil {
		b.IsMissing = *isMissing
	}
	return b
}

// containerAt moves a fixture container to a specific grid cell (mkContainer
// leaves every container at the default 0,0 origin).
func containerAt(t *testing.T, store database.Store, uuid string, row, col int) *models.Container {
	t.Helper()
	c, err := store.GetContainerByUUID(ctx, uuid)
	if err != nil {
		t.Fatalf("GetContainerByUUID: %v", err)
	}
	c.GridRow, c.GridColumn = row, col
	if err := store.UpdateContainer(ctx, c); err != nil {
		t.Fatalf("UpdateContainer(grid): %v", err)
	}
	return c
}

// TestConfigureContainer_SpanMerge pins the span "merge" semantics: spanning
// over a live sibling absorbs it (ignored + spanned_by pointer, present books
// flagged to the Inbox with the LastLocation pointer kept); shrinking the span
// re-enables it (no book writes); a user's own off under the span is never
// resurrected; non-covered siblings are untouched.
func TestConfigureContainer_SpanMerge(t *testing.T) {
	store, svc := newContainerSvc(t)
	sh := shelfWithGrid(t, store, "F", 2, 4)
	u6 := mkContainer(t, store, sh.ShelfUUID, "C-6", 300, 300, 300)
	u8 := mkContainer(t, store, sh.ShelfUUID, "C-8", 300, 300, 300)
	u2 := mkContainer(t, store, sh.ShelfUUID, "C-2", 300, 300, 300)
	containerAt(t, store, u6, 1, 2)
	containerAt(t, store, u8, 1, 3)
	containerAt(t, store, u2, 1, 0)

	// (C-6 and C-8 positioned; the service calls below use the UUIDs.)

	// A book resting in C-8 (present: checked in, not missing).
	u8Book := mkBook(t, store, u8, 200, 100, 20, true)

	// 1. Span C-6 over C-8's cell → C-8 absorbed, its resident flagged.
	res, err := svc.ConfigureContainer(ctx, u6, services.ContainerConfigRequest{SpanCols: ptr(2)})
	if err != nil {
		t.Fatalf("span 2: %v", err)
	}
	if len(res.Absorbed) != 1 || res.Absorbed[0] != "C-8" {
		t.Fatalf("absorbed = %v, want [C-8]", res.Absorbed)
	}
	if len(res.Flagged) != 1 || res.Flagged[0] != u8Book {
		t.Fatalf("flagged = %v, want [%s]", res.Flagged, u8Book)
	}
	got8, err := store.GetContainerByUUID(ctx, u8)
	if err != nil {
		t.Fatalf("GetContainerByUUID(C-8): %v", err)
	}
	if !got8.Ignored || got8.SpannedBy != u6 {
		t.Errorf("C-8 = ignored:%v spannedBy:%q, want ignored + pointer to C-6", got8.Ignored, got8.SpannedBy)
	}
	b, _ := store.GetBookByUUID(ctx, u8Book)
	if !b.NeedsPlacement || b.LastLocation != u8 {
		t.Errorf("resident book: needsPlacement=%v lastLoc=%s, want flagged + pointer kept", b.NeedsPlacement, b.LastLocation)
	}
	// The non-covered sibling must be untouched.
	got2, _ := store.GetContainerByUUID(ctx, u2)
	if got2.Ignored || got2.SpannedBy != "" {
		t.Errorf("C-2 must be untouched, got ignored:%v spannedBy:%q", got2.Ignored, got2.SpannedBy)
	}

	// 2. Shrink the span → C-8 re-enabled, no book writes.
	if _, err := svc.ConfigureContainer(ctx, u6, services.ContainerConfigRequest{SpanCols: ptr(1)}); err != nil {
		t.Fatalf("span 1: %v", err)
	}
	got8, _ = store.GetContainerByUUID(ctx, u8)
	if got8.Ignored || got8.SpannedBy != "" {
		t.Errorf("C-8 must be re-enabled, got ignored:%v spannedBy:%q", got8.Ignored, got8.SpannedBy)
	}
	b, _ = store.GetBookByUUID(ctx, u8Book)
	if !b.NeedsPlacement {
		t.Error("re-release must NOT clear the placement flag")
	}

	// 3. A user's own off under the span is never resurrected by un-spanning.
	if _, err := svc.ConfigureContainer(ctx, u8, services.ContainerConfigRequest{Ignored: boolPtr(true)}); err != nil {
		t.Fatalf("user off: %v", err)
	}
	if _, err := svc.ConfigureContainer(ctx, u6, services.ContainerConfigRequest{SpanCols: ptr(2)}); err != nil {
		t.Fatalf("re-span: %v", err)
	}
	got8, _ = store.GetContainerByUUID(ctx, u8)
	if got8.SpannedBy != "" {
		t.Errorf("a user's own off must not gain a span pointer, got %q", got8.SpannedBy)
	}
	if _, err := svc.ConfigureContainer(ctx, u6, services.ContainerConfigRequest{SpanCols: ptr(1)}); err != nil {
		t.Fatalf("un-span: %v", err)
	}
	got8, _ = store.GetContainerByUUID(ctx, u8)
	if !got8.Ignored {
		t.Error("un-spanning must not resurrect a user's deliberate off")
	}
}

// TestConfigureContainer_StaleSpanSelfHeals pins the idempotent re-resolution:
// a span covering a live sibling (saved by an older client, or a manual DB
// edit) is re-absorbed on the next config call, even one that changes nothing
// about the span (a plain label rename).
func TestConfigureContainer_StaleSpanSelfHeals(t *testing.T) {
	store, svc := newContainerSvc(t)
	sh := shelfWithGrid(t, store, "G", 2, 4)
	u6 := mkContainer(t, store, sh.ShelfUUID, "C-6", 300, 300, 300)
	u8 := mkContainer(t, store, sh.ShelfUUID, "C-8", 300, 300, 300)
	c6 := containerAt(t, store, u6, 1, 2)
	containerAt(t, store, u8, 1, 3)

	// Seed the stale state directly through the store (no service call — an
	// older client would have written the span without the coverage rules).
	two := 2
	c6.SpanCols = &two
	if err := store.UpdateContainer(ctx, c6); err != nil {
		t.Fatalf("seed stale span: %v", err)
	}

	// A label-only change triggers the re-resolution.
	if _, err := svc.ConfigureContainer(ctx, u6, services.ContainerConfigRequest{DisplayLabel: strPtr("C-6B")}); err != nil {
		t.Fatalf("label change: %v", err)
	}
	got8, err := store.GetContainerByUUID(ctx, u8)
	if err != nil {
		t.Fatalf("GetContainerByUUID(C-8): %v", err)
	}
	if !got8.Ignored || got8.SpannedBy != c6.ContainerUUID {
		t.Errorf("stale span must self-heal: C-8 ignored:%v spannedBy:%q", got8.Ignored, got8.SpannedBy)
	}
}

func TestConfigureContainer_AbsentFieldsUnchanged(t *testing.T) {
	store, svc := newContainerSvc(t)
	sh := shelfWithGrid(t, store, "E", 2, 2)
	c := mkContainer(t, store, sh.ShelfUUID, "E-1", 100, 200, 300)
	seeded, err := store.GetContainerByUUID(ctx, c)
	if err != nil {
		t.Fatalf("GetContainerByUUID: %v", err)
	}
	one := 1
	seeded.SpanRows = &one
	if err := store.UpdateContainer(ctx, seeded); err != nil {
		t.Fatalf("seed span: %v", err)
	}

	// Toggle ONLY ignored — span and label must survive the round-trip.
	if _, err := svc.ConfigureContainer(ctx, c, services.ContainerConfigRequest{Ignored: boolPtr(true)}); err != nil {
		t.Fatalf("ignore: %v", err)
	}
	got, err := store.GetContainerByUUID(ctx, c)
	if err != nil {
		t.Fatalf("GetContainerByUUID: %v", err)
	}
	if !got.Ignored {
		t.Error("ignored not set")
	}
	if got.RowSpan() != 1 || got.ColSpan() != 1 {
		t.Errorf("span = %dx%d after ignore, want 1x1", got.RowSpan(), got.ColSpan())
	}
	// The container was ALWAYS 1×1 (seeded 1×1, request touched only
	// ignored): its custom size must survive the sync untouched.
	if got.Width != 100 || got.Height != 200 {
		t.Errorf("1×1 dims = %vx%v after ignore, want 100x200 (identity)", got.Width, got.Height)
	}
	if !strings.EqualFold(got.DisplayLabel, "E-1") {
		t.Errorf("label = %q, want E-1 unchanged", got.DisplayLabel)
	}
}

// shelfWithDims is shelfWithGrid with the standard container size set (the
// plain helper leaves the shelf's ContainerWidth/Height at zero, which would
// make the dimension-sync fallback (400/250) dominate the assertions).
func shelfWithDims(t *testing.T, store database.Store, letter string, rows, cols int, cw, ch, cd float64) *models.Shelf {
	t.Helper()
	sh := &models.Shelf{Letter: letter, GridRows: rows, GridColumns: cols,
		ContainerWidth: cw, ContainerHeight: ch, ContainerDepth: cd}
	if err := store.CreateShelf(ctx, sh); err != nil {
		t.Fatalf("CreateShelf(%q): %v", letter, err)
	}
	return sh
}

// TestConfigureContainer_SpanDimensionsUnion pins the span-dimension model:
// when a span changes, the stored Width/Height become the
// UNION of the covered cells' physical dimensions — 2 columns → 2× the cell
// width, 2 rows → 2× the cell height, depth untouched.
func TestConfigureContainer_SpanDimensionsUnion(t *testing.T) {
	store, svc := newContainerSvc(t)
	sh := shelfWithDims(t, store, "H", 2, 4, 300, 300, 300)
	u1 := mkContainer(t, store, sh.ShelfUUID, "H-1", 300, 300, 300)
	u2 := mkContainer(t, store, sh.ShelfUUID, "H-2", 300, 300, 300)
	containerAt(t, store, u1, 0, 0)
	containerAt(t, store, u2, 0, 1)

	// Span 2 columns → width 600 (the union), height 300, depth untouched.
	if _, err := svc.ConfigureContainer(ctx, u1, services.ContainerConfigRequest{SpanCols: ptr(2)}); err != nil {
		t.Fatalf("span 2 cols: %v", err)
	}
	got, err := store.GetContainerByUUID(ctx, u1)
	if err != nil {
		t.Fatalf("GetContainerByUUID: %v", err)
	}
	if got.Width != 600 || got.Height != 300 {
		t.Errorf("dims = %vx%v, want 600x300 (2-col union)", got.Width, got.Height)
	}
	if got.Depth != 300 {
		t.Errorf("depth = %v, want 300 (depth never syncs)", got.Depth)
	}

	// Span 2 rows instead → height 600, width back to a single cell.
	if _, err := svc.ConfigureContainer(ctx, u1, services.ContainerConfigRequest{SpanCols: ptr(1), SpanRows: ptr(2)}); err != nil {
		t.Fatalf("span 2 rows: %v", err)
	}
	got, _ = store.GetContainerByUUID(ctx, u1)
	if got.Width != 300 || got.Height != 600 {
		t.Errorf("dims = %vx%v, want 300x600 (2-row union)", got.Width, got.Height)
	}
}

// TestConfigureContainer_UnspannedDimsIdentity pins the identity rule: a
// 1×1 container that was ALWAYS 1×1 keeps its stored (possibly custom,
// smaller-than-cell) size across a config save — the sync must not clobber
// it to the shelf standard.
func TestConfigureContainer_UnspannedDimsIdentity(t *testing.T) {
	store, svc := newContainerSvc(t)
	sh := shelfWithDims(t, store, "I", 2, 2, 400, 250, 300)
	c := mkContainer(t, store, sh.ShelfUUID, "I-1", 100, 200, 300) // custom: smaller than the 400×250 standard
	containerAt(t, store, c, 0, 0)

	// A label-only save runs the full sync; the custom size survives.
	if _, err := svc.ConfigureContainer(ctx, c, services.ContainerConfigRequest{DisplayLabel: strPtr("I-1X")}); err != nil {
		t.Fatalf("label save: %v", err)
	}
	got, err := store.GetContainerByUUID(ctx, c)
	if err != nil {
		t.Fatalf("GetContainerByUUID: %v", err)
	}
	if got.Width != 100 || got.Height != 200 {
		t.Errorf("dims = %vx%v, want 100x200 (a 1×1 that was always 1×1 keeps its size)", got.Width, got.Height)
	}
	if got.DisplayLabel != "I-1X" {
		t.Errorf("label = %q, want I-1X", got.DisplayLabel)
	}
}

// TestConfigureContainer_SpanShrinkRiderives pins that shrinking a span
// back to 1×1 re-derives the dimensions to the single-cell size (the stored
// union would otherwise leak into fit-checks and exports).
func TestConfigureContainer_SpanShrinkRiderives(t *testing.T) {
	store, svc := newContainerSvc(t)
	sh := shelfWithDims(t, store, "J", 2, 4, 300, 300, 300)
	u1 := mkContainer(t, store, sh.ShelfUUID, "J-1", 300, 300, 300)
	u2 := mkContainer(t, store, sh.ShelfUUID, "J-2", 300, 300, 300)
	containerAt(t, store, u1, 0, 0)
	containerAt(t, store, u2, 0, 1)

	if _, err := svc.ConfigureContainer(ctx, u1, services.ContainerConfigRequest{SpanCols: ptr(2)}); err != nil {
		t.Fatalf("span 2: %v", err)
	}
	got, _ := store.GetContainerByUUID(ctx, u1)
	if got.Width != 600 {
		t.Fatalf("precondition: span width = %v, want 600", got.Width)
	}

	// Shrink to 1 column → width re-derives to the cell size.
	if _, err := svc.ConfigureContainer(ctx, u1, services.ContainerConfigRequest{SpanCols: ptr(1)}); err != nil {
		t.Fatalf("shrink: %v", err)
	}
	got, _ = store.GetContainerByUUID(ctx, u1)
	if got.Width != 300 || got.Height != 300 {
		t.Errorf("dims after shrink = %vx%v, want 300x300 (re-derived cell size)", got.Width, got.Height)
	}
}

// TestConfigureContainer_StaleSpanHealsDims pins the self-heal for a span
// written by an older client (whose dimensions were never synced): a plain
// label save re-derives the union size.
func TestConfigureContainer_StaleSpanHealsDims(t *testing.T) {
	store, svc := newContainerSvc(t)
	sh := shelfWithDims(t, store, "K", 2, 4, 300, 300, 300)
	u6 := mkContainer(t, store, sh.ShelfUUID, "K-6", 300, 300, 300)
	u8 := mkContainer(t, store, sh.ShelfUUID, "K-8", 300, 300, 300)
	c6 := containerAt(t, store, u6, 1, 2)
	containerAt(t, store, u8, 1, 3)

	// Seed the stale state directly (an older client wrote the span but its
	// dimensions stayed at the cell size).
	two := 2
	c6.SpanCols = &two
	if err := store.UpdateContainer(ctx, c6); err != nil {
		t.Fatalf("seed stale span: %v", err)
	}

	// A label-only change triggers the re-resolution…
	if _, err := svc.ConfigureContainer(ctx, u6, services.ContainerConfigRequest{DisplayLabel: strPtr("K-6B")}); err != nil {
		t.Fatalf("label change: %v", err)
	}
	got, err := store.GetContainerByUUID(ctx, u6)
	if err != nil {
		t.Fatalf("GetContainerByUUID: %v", err)
	}
	if got.Width != 600 || got.Height != 300 {
		t.Errorf("stale span dims = %vx%v, want 600x300 (healed union)", got.Width, got.Height)
	}
}

// --- HealSpanConsistency (the startup / post-import consistency pass) ---

func TestHealSpanConsistency_StaleUnionDims(t *testing.T) {
	// The span-heal regression shape: a 2×2 span written by an older
	// build whose dimensions were never synced (stored 300×300, covering
	// four 300×300 cells) → the pass re-derives the 600×600 union, absorbs
	// the covered cells, and a second pass changes nothing (idempotent).
	store, svc := newContainerSvc(t)
	sh := shelfWithDims(t, store, "C", 2, 4, 300, 300, 300)
	u5 := mkContainer(t, store, sh.ShelfUUID, "C-5", 300, 300, 300)
	u6 := mkContainer(t, store, sh.ShelfUUID, "C-6", 300, 300, 300)
	u7 := mkContainer(t, store, sh.ShelfUUID, "C-7", 300, 300, 300)
	u8 := mkContainer(t, store, sh.ShelfUUID, "C-8", 300, 300, 300)
	c5 := containerAt(t, store, u5, 0, 2)
	containerAt(t, store, u6, 1, 2)
	containerAt(t, store, u7, 0, 3)
	containerAt(t, store, u8, 1, 3)
	two := 2
	c5.SpanRows, c5.SpanCols = &two, &two
	if err := store.UpdateContainer(ctx, c5); err != nil {
		t.Fatalf("seed stale span: %v", err)
	}

	if _, err := svc.HealSpanConsistency(ctx); err != nil {
		t.Fatalf("HealSpanConsistency: %v", err)
	}
	got, err := store.GetContainerByUUID(ctx, u5)
	if err != nil {
		t.Fatalf("GetContainerByUUID: %v", err)
	}
	if got.Width != 600 || got.Height != 600 {
		t.Errorf("healed dims = %vx%v, want 600x600 (the 2×2 union)", got.Width, got.Height)
	}
	for _, u := range []string{u6, u7, u8} {
		sib, err := store.GetContainerByUUID(ctx, u)
		if err != nil {
			t.Fatalf("GetContainerByUUID: %v", err)
		}
		if !sib.Ignored || sib.SpannedBy != u5 {
			t.Errorf("%s: ignored=%v pointer=%q, want absorbed into C-5", sib.DisplayLabel, sib.Ignored, sib.SpannedBy)
		}
	}
	// Idempotent: a second pass over the healed library changes nothing.
	if n, err := svc.HealSpanConsistency(ctx); err != nil || n != 0 {
		t.Errorf("second pass = %d modified (err %v), want 0 / nil", n, err)
	}
}

func TestHealSpanConsistency_ReleasesStalePointer(t *testing.T) {
	// A sibling absorbed by an origin whose span has since shrunk away from
	// it (and was never re-saved): the pointer + off state must be undone —
	// but the shrunk origin's own (stale) 1×1 dimensions are LEFT ALONE
	// (the identity rule: a 1×1 can't be told from a deliberate size).
	store, svc := newContainerSvc(t)
	sh := shelfWithDims(t, store, "D", 2, 4, 300, 300, 300)
	uo := mkContainer(t, store, sh.ShelfUUID, "D-1", 600, 300, 300)
	us := mkContainer(t, store, sh.ShelfUUID, "D-2", 300, 300, 300)
	co := containerAt(t, store, uo, 0, 0)
	cs := containerAt(t, store, us, 0, 1)
	cs.SpannedBy = uo
	cs.Ignored = true
	if err := store.UpdateContainer(ctx, cs); err != nil {
		t.Fatalf("seed pointer: %v", err)
	}
	one := 1
	co.SpanRows, co.SpanCols = &one, &one // shrunk, never re-saved
	if err := store.UpdateContainer(ctx, co); err != nil {
		t.Fatalf("seed shrink: %v", err)
	}

	if _, err := svc.HealSpanConsistency(ctx); err != nil {
		t.Fatalf("HealSpanConsistency: %v", err)
	}
	got, _ := store.GetContainerByUUID(ctx, us)
	if got.SpannedBy != "" {
		t.Errorf("pointer = %q, want cleared (origin no longer covers)", got.SpannedBy)
	}
	if got.Ignored {
		t.Error("sibling still ignored, want re-enabled")
	}
	gotO, _ := store.GetContainerByUUID(ctx, uo)
	if gotO.Width != 600 {
		t.Errorf("1×1 origin width = %v, want 600 untouched (identity rule)", gotO.Width)
	}
}

func TestHealSpanConsistency_AbsorbsLiveCoveredCell(t *testing.T) {
	// A covered live sibling (an absorption missed by an older build) is
	// absorbed: ignored + pointer — the same merge semantics as configure.
	store, svc := newContainerSvc(t)
	sh := shelfWithDims(t, store, "E", 2, 2, 300, 300, 300)
	uo := mkContainer(t, store, sh.ShelfUUID, "E-1", 600, 600, 300)
	us := mkContainer(t, store, sh.ShelfUUID, "E-3", 300, 300, 300)
	co := containerAt(t, store, uo, 0, 0)
	containerAt(t, store, us, 1, 1)
	two := 2
	co.SpanRows, co.SpanCols = &two, &two // dims already the correct union
	if err := store.UpdateContainer(ctx, co); err != nil {
		t.Fatalf("seed: %v", err)
	}

	if _, err := svc.HealSpanConsistency(ctx); err != nil {
		t.Fatalf("HealSpanConsistency: %v", err)
	}
	got, _ := store.GetContainerByUUID(ctx, us)
	if !got.Ignored || got.SpannedBy != uo {
		t.Errorf("sibling = ignored %v pointer %q, want absorbed into the span", got.Ignored, got.SpannedBy)
	}
}

func TestHealSpanConsistency_DanglingPointer(t *testing.T) {
	// A sibling whose origin was deleted: pointer cleared + re-enabled.
	store, svc := newContainerSvc(t)
	sh := shelfWithDims(t, store, "F", 2, 2, 300, 300, 300)
	uo := mkContainer(t, store, sh.ShelfUUID, "F-1", 600, 600, 300)
	us := mkContainer(t, store, sh.ShelfUUID, "F-2", 300, 300, 300)
	containerAt(t, store, uo, 0, 0)
	cs := containerAt(t, store, us, 0, 1)
	two := 2
	co := containerAt(t, store, uo, 0, 0)
	co.SpanRows, co.SpanCols = &two, &two
	cs.SpannedBy = uo
	cs.Ignored = true
	if err := store.UpdateContainer(ctx, cs); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := store.DeleteContainerByUUID(ctx, uo); err != nil {
		t.Fatalf("delete origin: %v", err)
	}

	if _, err := svc.HealSpanConsistency(ctx); err != nil {
		t.Fatalf("HealSpanConsistency: %v", err)
	}
	got, _ := store.GetContainerByUUID(ctx, us)
	if got.SpannedBy != "" || got.Ignored {
		t.Errorf("sibling = pointer %q ignored %v, want cleared + re-enabled", got.SpannedBy, got.Ignored)
	}
}

func TestHealSpanConsistency_WizardSpanNoSpuriousWrite(t *testing.T) {
	// A wizard-created span (no absorbed records; the union stored at
	// creation) must heal to itself: an already-consistent library takes
	// zero writes.
	store, svc := newContainerSvc(t)
	sh := shelfWithDims(t, store, "G", 2, 2, 300, 300, 300)
	uo := mkContainer(t, store, sh.ShelfUUID, "G-1", 600, 600, 300)
	co := containerAt(t, store, uo, 0, 0)
	two := 2
	co.SpanRows, co.SpanCols = &two, &two
	if err := store.UpdateContainer(ctx, co); err != nil {
		t.Fatalf("seed: %v", err)
	}

	n, err := svc.HealSpanConsistency(ctx)
	if err != nil {
		t.Fatalf("HealSpanConsistency: %v", err)
	}
	if n != 0 {
		t.Errorf("consistent library healed %d container(s), want 0", n)
	}
}

func TestHealSpanConsistency_NonUniformUnion(t *testing.T) {
	// Covered cells of differing sizes: the union is the max row-sum / max
	// column-sum (the wizard's bounding-box semantics, now shared) — not
	// any single member's size.
	store, svc := newContainerSvc(t)
	sh := shelfWithDims(t, store, "L", 2, 2, 300, 300, 300)
	uo := mkContainer(t, store, sh.ShelfUUID, "L-1", 300, 300, 300)
	ub := mkContainer(t, store, sh.ShelfUUID, "L-2", 400, 300, 300)
	usm := mkContainer(t, store, sh.ShelfUUID, "L-3", 200, 300, 300)
	ut := mkContainer(t, store, sh.ShelfUUID, "L-4", 200, 400, 300)
	co := containerAt(t, store, uo, 0, 0)
	containerAt(t, store, ub, 0, 1)
	containerAt(t, store, usm, 1, 0)
	containerAt(t, store, ut, 1, 1)
	two := 2
	co.SpanRows, co.SpanCols = &two, &two
	if err := store.UpdateContainer(ctx, co); err != nil {
		t.Fatalf("seed: %v", err)
	}

	if _, err := svc.HealSpanConsistency(ctx); err != nil {
		t.Fatalf("HealSpanConsistency: %v", err)
	}
	got, _ := store.GetContainerByUUID(ctx, uo)
	// row 0 = 300 (self→standard) + 400 = 700; row 1 = 200 + 200 = 400 → w = 700
	// col 0 = 300 + 200 = 500; col 1 = 300 + 400 = 700 → h = 700
	if got.Width != 700 || got.Height != 700 {
		t.Errorf("union = %vx%v, want 700x700 (max row-sum / max column-sum)", got.Width, got.Height)
	}
}
