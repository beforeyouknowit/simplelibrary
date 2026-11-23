// Package services — ContainerService: the container lifecycle operations:
// grid span, free labels, and the ignored on/off switch with its
// book-decision rules.
package services

import (
	"context"
	"fmt"
	"math"
	"strings"

	"simplelibrary/database"
	"simplelibrary/models"
)

// ContainerService handles per-container lifecycle configuration.
type ContainerService struct {
	store database.Store
}

// NewContainerService creates a new container service.
func NewContainerService(store database.Store) *ContainerService {
	return &ContainerService{store: store}
}

// ContainerConfigRequest is the partial configuration a client may apply.
// Pointer fields: nil = absent = unchanged. A *DisplayLabel of "" deliberately
// clears the label; the pointer distinguishes that from absence.
type ContainerConfigRequest struct {
	SpanRows     *int    `json:"span_rows"`
	SpanCols     *int    `json:"span_cols"`
	DisplayLabel *string `json:"display_label"`
	Ignored      *bool   `json:"ignored"`
}

// ContainerConfigResult is the outcome of a configuration update.
type ContainerConfigResult struct {
	Container     models.Container `json:"container"`
	LabelBusy     string           `json:"label_busy,omitempty"`    // sibling label that already uses the requested label
	Flagged       []string         `json:"flagged_books,omitempty"` // book UUIDs moved to the Inbox by the ignore / an absorption
	FlaggedTitles []string         `json:"flagged_titles,omitempty"`
	Absorbed      []string         `json:"absorbed,omitempty"` // sibling labels turned off by the span-coverage resolution
	Released      []string         `json:"released,omitempty"` // sibling labels re-enabled by the span-coverage resolution
}

// ConfigureContainer applies the request's fields to the container and
// persists the result. Span values are validated against the parent shelf's
// grid; the display label must be unique among the shelf's sibling containers
// (case-insensitive); ignoring the container runs the book-decision rules
// (FlaggedIgnoredBooks). Re-enabling never writes book records.
//
// It returns the updated container; the LabelBusy conflict is reported, not
// an error, so the UI can render it the way the shelf-letter chip does.
func (s *ContainerService) ConfigureContainer(ctx context.Context, containerUUID string, req ContainerConfigRequest) (*ContainerConfigResult, error) {
	container, err := s.store.GetContainerByUUID(ctx, containerUUID)
	if err != nil {
		return nil, fmt.Errorf("get container: %w", err)
	}

	shelf, err := s.store.GetShelfByUUID(ctx, container.BelongsToShelf)
	if err != nil {
		// A dangling parent shelf makes span bounds unknowable; treat the
		// grid as 1×1-safe by validating only positivity below.
		shelf = &models.Shelf{ShelfUUID: container.BelongsToShelf}
	}

	// The span BEFORE the request is applied — syncSpanDimensions needs it
	// to tell a container that was ALWAYS 1×1 (its stored size is its own,
	// possibly deliberately smaller than the cell: leave it untouched) from
	// a span that just shrank TO 1×1 (its stored size is a stale union:
	// re-derive the single-cell size).
	prevSpanRows, prevSpanCols := container.RowSpan(), container.ColSpan()

	// --- Span (validated against the parent shelf's grid) ---
	if req.SpanRows != nil {
		if *req.SpanRows < 1 || shelf.GridRows > 0 && *req.SpanRows > shelf.GridRows {
			return nil, fmt.Errorf("span_rows must be between 1 and the shelf's %d grid rows", maxInt(shelf.GridRows, 1))
		}
		container.SpanRows = req.SpanRows
	}
	if req.SpanCols != nil {
		if *req.SpanCols < 1 || shelf.GridColumns > 0 && *req.SpanCols > shelf.GridColumns {
			return nil, fmt.Errorf("span_cols must be between 1 and the shelf's %d grid columns", maxInt(shelf.GridColumns, 1))
		}
		container.SpanCols = req.SpanCols
	}

	// --- Span dimensions (the union size — the confirmed model) ---
	// A spanned container's stored Width/Height must reflect its footprint so
	// fit-checks, the details modal, and exports see the merged size. Runs on
	// EVERY call (idempotent): a span written by an older client — whose
	// dimensions were never synced — heals on the next save.
	if err := s.syncSpanDimensions(ctx, container, shelf, prevSpanRows, prevSpanCols); err != nil {
		return nil, fmt.Errorf("sync span dimensions: %w", err)
	}

	// --- Display label (unique within the parent shelf, case-insensitive) ---
	if req.DisplayLabel != nil {
		wanted := strings.TrimSpace(*req.DisplayLabel)
		siblings, err := s.store.ListContainers(ctx)
		if err != nil {
			return nil, fmt.Errorf("list sibling containers: %w", err)
		}
		for _, sib := range siblings {
			if sib.ContainerUUID == container.ContainerUUID ||
				sib.BelongsToShelf != container.BelongsToShelf {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(sib.DisplayLabel), wanted) && wanted != "" {
				res := &ContainerConfigResult{Container: *container, LabelBusy: sib.DisplayLabel}
				return res, nil // conflict reported, nothing written
			}
		}
		container.DisplayLabel = wanted
	}

	// --- Ignored on/off (the book-decision rules, server-side) ---
	if req.Ignored != nil {
		container.Ignored = *req.Ignored
	}

	// Persist first: the flagged-books step needs the ignore state durable in
	// case the book updates partially fail.
	if err := s.store.UpdateContainer(ctx, container); err != nil {
		return nil, fmt.Errorf("update container: %w", err)
	}

	res := &ContainerConfigResult{Container: *container}

	// --- Span coverage (the "merge" semantics) --- runs on EVERY call so a
	// stale span (saved by an older client, or a manual DB edit) self-heals.
	if err := s.resolveSpanCoverage(ctx, container, res); err != nil {
		return res, fmt.Errorf("resolving span coverage: %w", err)
	}

	if container.Ignored {
		// "Defer to Inbox": present books resting in the container become
		// needs-placement (the Inbox predicate surfaces them). Missing books
		// are skipped (ghosts route there naturally at their next
		// check-in); inbox books are already flagged.
		if err := s.FlaggedIgnoredBooks(ctx, container, res); err != nil {
			return res, fmt.Errorf("container ignored, but flagging its books failed: %w", err)
		}
	}
	return res, nil
}

// standardCellDims resolves the "standard" per-cell size the way every layout
// path does: the shelf's explicit standard, else the shelf's share per grid
// cell (so a shelf recorded without container sizes still yields a tiling
// share instead of zero), else the historical 400×250 last resort for a
// shelf with no dimensions at all.
func standardCellDims(shelf *models.Shelf) (w, h float64) {
	w, h = shelf.ContainerWidth, shelf.ContainerHeight
	if w <= 0 && shelf.Width > 0 && shelf.GridColumns > 0 {
		w = shelf.Width / float64(shelf.GridColumns)
	}
	if h <= 0 && shelf.Height > 0 && shelf.GridRows > 0 {
		h = shelf.Height / float64(shelf.GridRows)
	}
	if w <= 0 {
		w = 400
	}
	if h <= 0 {
		h = 250
	}
	return w, h
}

// spanUnionDimensions computes a spanned container's bounding-box size with
// the wizard's generateContainers semantics: for every covered ROW, the
// covered cells' widths are summed and the widest such row wins; for every
// covered COLUMN, the covered cells' heights are summed and the tallest wins.
// A span configured on an existing shelf therefore sizes IDENTICALLY to one
// created in the wizard (on a uniform shelf: sc×width / sr×height).
//
// Each covered cell resolves to the record living in that exact cell — the
// spanner's own record is EXCLUDED (once spanned, its stored size is a union,
// not a cell size) — falling back to the shelf's standard. Depth never
// changes (the canvas is 2-D; the third axis is per-cell).
func (s *ContainerService) spanUnionDimensions(ctx context.Context, container *models.Container, shelf *models.Shelf) (float64, float64, error) {
	stdW, stdH := standardCellDims(shelf)

	// One pass: this shelf's records keyed by exact grid cell.
	byCell := make(map[gridCellKey]*models.Container)
	siblings, err := s.store.ListContainers(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("list containers for span union: %w", err)
	}
	for i := range siblings {
		sib := &siblings[i]
		if sib.BelongsToShelf != container.BelongsToShelf {
			continue
		}
		byCell[gridCellKey{sib.GridRow, sib.GridColumn}] = sib
	}

	sr, sc := container.RowSpan(), container.ColSpan()
	w, h := 0.0, 0.0
	for r := container.GridRow; r < container.GridRow+sr; r++ {
		rowW := 0.0
		for c := container.GridColumn; c < container.GridColumn+sc; c++ {
			if c < 0 || (shelf.GridColumns > 0 && c >= shelf.GridColumns) {
				rowW += stdW
				continue
			}
			rec := byCell[gridCellKey{r, c}]
			if rec != nil && rec.ContainerUUID != container.ContainerUUID && rec.Width > 0 {
				rowW += rec.Width
			} else {
				rowW += stdW
			}
		}
		if rowW > w {
			w = rowW
		}
	}
	for c := container.GridColumn; c < container.GridColumn+sc; c++ {
		colH := 0.0
		for r := container.GridRow; r < container.GridRow+sr; r++ {
			if r < 0 || (shelf.GridRows > 0 && r >= shelf.GridRows) {
				colH += stdH
				continue
			}
			rec := byCell[gridCellKey{r, c}]
			if rec != nil && rec.ContainerUUID != container.ContainerUUID && rec.Height > 0 {
				colH += rec.Height
			} else {
				colH += stdH
			}
		}
		if colH > h {
			h = colH
		}
	}
	return w, h, nil
}

// syncSpanDimensions keeps a spanned container's stored Width/Height equal to
// the UNION of its covered cells ("the span changes, the width and height
// update to the union size"). Runs on EVERY
// ConfigureContainer call (idempotent), so a span written by an older client
// — whose dimensions were never synced — heals on the next save.
//
// Identity rule: a container that is 1×1 AND was already 1×1 keeps its
// stored size verbatim (a user may have deliberately sized it smaller than
// its cell); a config save on such a container must never clobber it to the
// shelf standard. Only a span that CHANGED (grew, shrank, or was a stale
// non-1 span from an older client) re-derives the dimensions.
func (s *ContainerService) syncSpanDimensions(ctx context.Context, container *models.Container, shelf *models.Shelf, prevSpanRows, prevSpanCols int) error {
	sr, sc := container.RowSpan(), container.ColSpan()
	if sr == 1 && sc == 1 && prevSpanRows == 1 && prevSpanCols == 1 {
		return nil
	}
	w, h, err := s.spanUnionDimensions(ctx, container, shelf)
	if err != nil {
		return err
	}
	container.Width, container.Height = w, h
	return nil
}

// containerCovers reports whether span origin o's span extent includes c's
// ORIGIN cell (a partially-spanned sibling counts as covered — the wizard's
// rule). Different shelves never cover.
func containerCovers(o, c *models.Container) bool {
	if c.BelongsToShelf != o.BelongsToShelf {
		return false
	}
	return c.GridColumn >= o.GridColumn && c.GridColumn < o.GridColumn+o.ColSpan() &&
		c.GridRow >= o.GridRow && c.GridRow < o.GridRow+o.RowSpan()
}

// HealSpanConsistency is the idempotent consistency pass: it runs at
// startup in ALL environments, and after config imports:
// it repairs the span-derived state that one ConfigureContainer call keeps
// whole, across the WHOLE library, so stale data written by older builds,
// CSV imports, or manual edits self-heals without waiting for a user save:
//
//  1. A non-1×1 container whose stored Width/Height don't match the union of
//     its covered cells (±0.5mm) is re-derived to the union — the user's
//     "span changes → dims become the union" model applied library-wide.
//     A 1×1 container is NEVER touched: a deliberately-small cell cannot be
//     distinguished from a shrink-stale one at startup (the configure path
//     knows the previous span; this pass doesn't), so those still heal on
//     the user's next save.
//  2. Span coverage is re-resolved for every span origin — live covered
//     siblings absorbed, no-longer-covered pointers released — the same
//     idempotent rules as ConfigureContainer (including the book rules; the
//     user-facing result is discarded, the writes are the point).
//  3. A sibling whose spanned_by pointer is stale — its origin deleted, or
//     its origin no longer covers it (span shrunk, never re-saved) — is
//     re-enabled and the pointer cleared.
//
// Returns the number of container rows modified; a failure is the caller's
// warning, never fatal (a heal hiccup must not block server startup).
func (s *ContainerService) HealSpanConsistency(ctx context.Context) (int, error) {
	containers, err := s.store.ListContainers(ctx)
	if err != nil {
		return 0, fmt.Errorf("list containers: %w", err)
	}
	if len(containers) == 0 {
		return 0, nil
	}
	shelves, err := s.store.ListShelves(ctx)
	if err != nil {
		return 0, fmt.Errorf("list shelves: %w", err)
	}
	shelfByUUID := make(map[string]*models.Shelf, len(shelves))
	for i := range shelves {
		shelfByUUID[shelves[i].ShelfUUID] = &shelves[i]
	}
	byUUID := make(map[string]*models.Container, len(containers))
	for i := range containers {
		byUUID[containers[i].ContainerUUID] = &containers[i]
	}

	modified := 0
	for i := range containers {
		c := &containers[i]

		// 3. Stale spanned_by pointer (origin deleted, or no longer covering
		// this cell): re-enable + clear — the release rule of
		// resolveSpanCoverage, applied where the origin will never be
		// configured again. (No continue: a container that is ALSO a span
		// origin still gets its own checks below.)
		if c.SpannedBy != "" {
			origin := byUUID[c.SpannedBy]
			if origin == nil || !containerCovers(origin, c) {
				c.SpannedBy = ""
				c.Ignored = false
				if err := s.store.UpdateContainer(ctx, c); err != nil {
					return modified, fmt.Errorf("release %s: %w", c.DisplayLabel, err)
				}
				modified++
			}
		}

		sr, sc := c.RowSpan(), c.ColSpan()
		if sr == 1 && sc == 1 {
			continue // 1×1: never touch (the identity rule above)
		}

		shelf := shelfByUUID[c.BelongsToShelf]
		if shelf == nil {
			continue // dangling parent — the union is unknowable, leave alone
		}

		// 1. Stale union dimensions.
		w, h, err := s.spanUnionDimensions(ctx, c, shelf)
		if err != nil {
			return modified, fmt.Errorf("union for %s: %w", c.DisplayLabel, err)
		}
		if math.Abs(w-c.Width) > 0.5 || math.Abs(h-c.Height) > 0.5 {
			c.Width, c.Height = w, h
			if err := s.store.UpdateContainer(ctx, c); err != nil {
				return modified, fmt.Errorf("heal %s: %w", c.DisplayLabel, err)
			}
			modified++
		}

		// 2. Coverage (absorb / release; idempotent).
		res := &ContainerConfigResult{}
		if err := s.resolveSpanCoverage(ctx, c, res); err != nil {
			return modified, fmt.Errorf("coverage for %s: %w", c.DisplayLabel, err)
		}
		modified += len(res.Absorbed) + len(res.Released)
	}
	return modified, nil
}

// resolveSpanCoverage enforces the span "merge" semantics: a span covers every
// grid cell it spans, and the sibling records
// sitting inside those cells are resolved idempotently on EVERY config call —
//   - a LIVE covered sibling is ABSORBED: ignored + spanned_by pointer, and
//     its books run through the same ignore rules (present residents flag to
//     the Inbox with the LastLocation pointer kept; missing skipped);
//   - a sibling this container absorbed BEFORE (spanned_by pointer) that the
//     span no longer covers is RE-ENABLED (no book writes — the flagged books
//     simply surface "Return to …" again; the user stores them anew).
//
// A user-initiated ignore under the span (no pointer) is never touched, so a
// deliberate off is never resurrected by an un-span. Coverage is tested on a
// sibling's ORIGIN cell; a partially-spanned sibling (origin inside, extent
// outside) counts as covered — the on-canvas handles do proper cell-range math.
func (s *ContainerService) resolveSpanCoverage(ctx context.Context, container *models.Container, res *ContainerConfigResult) error {
	siblings, err := s.store.ListContainers(ctx)
	if err != nil {
		return fmt.Errorf("list containers for span coverage: %w", err)
	}

	covered := func(c *models.Container) bool {
		// The origin never covers itself; the extent test is shared with the
		// heal pass (containerCovers).
		return c.ContainerUUID != container.ContainerUUID && containerCovers(container, c)
	}

	for i := range siblings {
		sib := &siblings[i]
		if !covered(sib) {
			// No longer covered: undo a previous absorption, but only one WE
			// performed (the pointer); a user's own off has no pointer.
			if sib.SpannedBy == container.ContainerUUID {
				sib.Ignored = false
				sib.SpannedBy = ""
				if err := s.store.UpdateContainer(ctx, sib); err != nil {
					return fmt.Errorf("re-enable absorbed container %s: %w", sib.DisplayLabel, err)
				}
				res.Released = append(res.Released, sib.DisplayLabel)
			}
			continue
		}
		if sib.Ignored {
			continue // already off (by the user or by a prior call) — leave it
		}
		// Absorb the live cell into the span.
		sib.Ignored = true
		sib.SpannedBy = container.ContainerUUID
		if err := s.store.UpdateContainer(ctx, sib); err != nil {
			return fmt.Errorf("absorb covered container %s: %w", sib.DisplayLabel, err)
		}
		if err := s.FlaggedIgnoredBooks(ctx, sib, res); err != nil {
			return fmt.Errorf("absorb covered container %s: %w", sib.DisplayLabel, err)
		}
		res.Absorbed = append(res.Absorbed, sib.DisplayLabel)
	}
	return nil
}

// FlaggedIgnoredBooks applies the ignore decision rules to a just-ignored
// container's residents: every PRESENT (checked-in, not missing) book gets
// NeedsPlacement=true — the existing missing-container fallback does exactly
// this, so the semantics are proven; the only new piece is surfacing the
// affected set in res. The LastLocation pointer is deliberately kept, so
// re-enabling the container self-heals the books.
func (s *ContainerService) FlaggedIgnoredBooks(ctx context.Context, container *models.Container, res *ContainerConfigResult) error {
	books, err := s.store.ListBooks(ctx, database.BookFilter{})
	if err != nil {
		return fmt.Errorf("list books: %w", err)
	}
	for i := range books {
		b := &books[i]
		if b.LastLocation != container.ContainerUUID {
			continue
		}
		if b.IsMissing {
			continue // ghost: routes to the Inbox naturally at its next check-in
		}
		if !b.IsCheckedIn || b.NeedsPlacement {
			continue // not resting here / already flagged
		}
		b.NeedsPlacement = true
		if err := s.store.UpdateBook(ctx, b); err != nil {
			return fmt.Errorf("flag book %s: %w", b.Title, err)
		}
		res.Flagged = append(res.Flagged, b.BookUUID)
		res.FlaggedTitles = append(res.FlaggedTitles, b.Title)
	}
	return nil
}

// maxInt returns the larger of two ints (kept local to avoid the Go 1.21
// builtin dependency in older toolchains).
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
