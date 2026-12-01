// Package services provides business logic for shelf, container, and LED mapping operations.
package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"simplelibrary/database"
	"simplelibrary/models"
)

// ShelfService handles shelf, container, and LED mapping business logic.
type ShelfService struct {
	store database.Store
}

// NewShelfService creates a new shelf service.
func NewShelfService(store database.Store) *ShelfService {
	return &ShelfService{store: store}
}

// ErrShelfNotFound reports a lookup/duplicate for a shelf UUID that does not
// exist; handlers map it to HTTP 404 (the ErrBookNotFound pattern).
var ErrShelfNotFound = errors.New("shelf not found")

// ContainerSpanSpec is one merged region of a grid being created (the New
// Shelf wizard's drag-to-merge): a rectangle of cells whose ORIGIN is
// (GridRow, GridColumn) and which spans SpanRows × SpanCols cells (zero or
// negative values are normalised to 1 — a 1×1 "span" is simply a normal
// cell). The origin cell becomes a container carrying the span and the union
// of the covered cells' physical dimensions; the OTHER covered cells get no
// records at all (the wizard's "merge" — one big container). Spans are
// defined at creation only: post-creation span editing was retired with the
// Edit-Containers sidebar.
type ContainerSpanSpec struct {
	GridRow    int `json:"grid_row"`
	GridColumn int `json:"grid_column"`
	SpanRows   int `json:"span_rows"`
	SpanCols   int `json:"span_cols"`
}

// ContainerDimOverride is a per-cell physical-dimension override applied at
// creation time — the wizard's non-uniform sizing modes (same width with
// per-row heights, same height with per-column widths, or per-cell sizes).
// A zero width/height leaves that axis at the shelf's standard container
// dimension, so callers only send the axis that varies.
type ContainerDimOverride struct {
	GridRow    int     `json:"grid_row"`
	GridColumn int     `json:"grid_column"`
	Width      float64 `json:"width"`
	Height     float64 `json:"height"`
}

// ContainerIgnoredSpec is one DISABLED (reserved) grid unit at creation
// time — the New Shelf wizard's per-cell checkbox: the
// ORIGIN coordinate of a single cell or a span. The surviving container
// created there gets Ignored=true — reserved for a drawer, cupboard or décor
// (no books, no fit suggestions, no LED mapping; ghosted on the canvas).
// Absorbed cells never get records, so a disabled unit is always exactly one
// record's origin: the wizard sends one entry per disabled checkbox, never
// one per absorbed cell.
type ContainerIgnoredSpec struct {
	GridRow    int `json:"grid_row"`
	GridColumn int `json:"grid_column"`
}

// GridSpecValidationError reports a user-input validation failure of a
// create-shelf-grid request (an out-of-bounds or overlapping span, a
// malformed dimension override). The handler maps it to HTTP 400; any other
// service error is a 500.
type GridSpecValidationError struct{ Err error }

func (e *GridSpecValidationError) Error() string { return e.Err.Error() }
func (e *GridSpecValidationError) Unwrap() error { return e.Err }

// gridCellKey is a map key for (row, column) grid coordinates.
type gridCellKey struct{ row, col int }

// validateGridSpec checks the wizard's optional grid specs against the grid:
// spans must stay in bounds and never overlap, dimension overrides must
// address distinct in-bounds cells with non-negative sizes, and disabled
// (reserved) cells must be in bounds (duplicates are a harmless no-op — they
// just point at the same cell). Returns a plain error; CreateShelfWithGrid
// wraps it.
func validateGridSpec(gridRows, gridColumns int, spans []ContainerSpanSpec, dims []ContainerDimOverride, ignored []ContainerIgnoredSpec) error {
	if gridRows < 1 || gridColumns < 1 {
		return fmt.Errorf("grid must be at least 1×1")
	}
	covered := make(map[gridCellKey]bool)
	for i := range spans {
		sp := &spans[i]
		sr, sc := maxInt(sp.SpanRows, 1), maxInt(sp.SpanCols, 1)
		if sp.GridRow < 0 || sp.GridColumn < 0 ||
			sp.GridRow+sr > gridRows || sp.GridColumn+sc > gridColumns {
			return fmt.Errorf("span at row %d, column %d extends beyond the %d×%d grid",
				sp.GridRow, sp.GridColumn, gridRows, gridColumns)
		}
		for r := sp.GridRow; r < sp.GridRow+sr; r++ {
			for c := sp.GridColumn; c < sp.GridColumn+sc; c++ {
				if covered[gridCellKey{r, c}] {
					return fmt.Errorf("spans overlap at grid cell row %d, column %d", r, c)
				}
				covered[gridCellKey{r, c}] = true
			}
		}
	}
	seen := make(map[gridCellKey]bool)
	for i := range dims {
		d := &dims[i]
		if d.GridRow < 0 || d.GridRow >= gridRows || d.GridColumn < 0 || d.GridColumn >= gridColumns {
			return fmt.Errorf("dimension override at row %d, column %d is outside the %d×%d grid",
				d.GridRow, d.GridColumn, gridRows, gridColumns)
		}
		if d.Width < 0 || d.Height < 0 {
			return fmt.Errorf("dimension override at row %d, column %d must not be negative",
				d.GridRow, d.GridColumn)
		}
		k := gridCellKey{d.GridRow, d.GridColumn}
		if seen[k] {
			return fmt.Errorf("duplicate dimension override for grid cell row %d, column %d",
				d.GridRow, d.GridColumn)
		}
		seen[k] = true
	}
	for i := range ignored {
		g := &ignored[i]
		if g.GridRow < 0 || g.GridRow >= gridRows || g.GridColumn < 0 || g.GridColumn >= gridColumns {
			return fmt.Errorf("disabled cell at row %d, column %d is outside the %d×%d grid",
				g.GridRow, g.GridColumn, gridRows, gridColumns)
		}
	}
	return nil
}

// CreateShelfWithGrid creates a new shelf and auto-generates containers from
// the grid layout. spans, dimOverrides and ignoredCells are the wizard's
// optional grid specs (see their types); they are validated before anything
// is written.
func (s *ShelfService) CreateShelfWithGrid(ctx context.Context, letter string, description string,
	width, height, depth float64, gridRows, gridColumns int, fillOrder string,
	containerWidth, containerHeight, containerDepth float64,
	spans []ContainerSpanSpec, dimOverrides []ContainerDimOverride,
	ignoredCells []ContainerIgnoredSpec) (*models.Shelf, []models.Container, error) {

	// Validate letter uniqueness
	if err := s.validateShelfLetter(ctx, letter); err != nil {
		return nil, nil, fmt.Errorf("shelf letter validation: %w", err)
	}

	// Validate the grid specs BEFORE creating the shelf, so a bad spec never
	// leaves an orphan shelf behind.
	if err := validateGridSpec(gridRows, gridColumns, spans, dimOverrides, ignoredCells); err != nil {
		return nil, nil, &GridSpecValidationError{Err: err}
	}

	shelf := &models.Shelf{
		ShelfUUID:       uuid.New().String(),
		Letter:          letter,
		Description:     description,
		Width:           width,
		Height:          height,
		Depth:           depth,
		GridRows:        gridRows,
		GridColumns:     gridColumns,
		FillOrder:       fillOrder, // "reading" or "waterfall"
		ContainerWidth:  containerWidth,
		ContainerHeight: containerHeight,
		ContainerDepth:  containerDepth,
		CreatedAt:       time.Now(),
		UpdatedAt:       time.Now(),
	}
	// Canvas presentation: the wizard does not expose the colour yet, so shelves
	// created through the grid flow get the canonical default (also guards the
	// CouchDB backend, whose zero-value handling differs from SQLite's).
	shelf.FillColour = models.DefaultShelfFillColour

	// Place the new shelf on the aggregate canvas: right of the user's
	// existing shelves, on their dominant floor, at their average spacing
	// . (0,0) when there's nothing to place against
	// — the frontend reflow packs those.
	shelf.CanvasX, shelf.CanvasY = SuggestCanvasPosition(s.store, ctx, shelf)

	if err := s.store.CreateShelf(ctx, shelf); err != nil {
		return nil, nil, fmt.Errorf("create shelf: %w", err)
	}

	// Generate containers from grid layout (spans + dimension overrides +
	// disabled/reserved units)
	containers, err := s.generateContainers(ctx, shelf, spans, dimOverrides, ignoredCells)
	if err != nil {
		return nil, nil, fmt.Errorf("generate containers: %w", err)
	}

	log.Printf("Shelf created: %s (%s) with %d containers", letter, shelf.ShelfUUID, len(containers))

	// Best-effort: the new shelf was created unassigned (tab_order 0), so
	// re-canonicalize the sequence to give it its display position
	// immediately. A failure is logged, never returned — the shelf
	// itself was created fine.
	if n, err := s.NormalizeTabOrder(ctx); err != nil {
		log.Printf("Tab order normalize after shelf create: %v", err)
	} else if n > 0 {
		log.Printf("Tab order: re-canonicalized %d shelf(s)", n)
		// Refresh the copy we return so its tab_order matches the DB.
		if fresh, err := s.store.GetShelfByUUID(ctx, shelf.ShelfUUID); err == nil {
			shelf.TabOrder = fresh.TabOrder
		}
	}

	return shelf, containers, nil
}

// DuplicateShelf creates a one-click hardware copy of an existing shelf
// (backlog item 44): a new shelf row under the NEXT FREE letter (the source's
// letter is never reused) + a 1:1 copy of every container record — grid
// position, span, enable/disable state, physical + canvas-adjusted
// dimensions, canvas geometry, diagonal edge. Display labels are re-derived
// from the new letter.
//
// What does NOT carry over: books + LED strip mappings reference the
// source's container UUIDs and the copies get fresh UUIDs, so the duplicate
// starts empty and unmapped (by construction — no query needed); the
// reference photo is intentionally excluded (user pin 2026-11-22) — the
// duplicate's ImageURL + photo geometry start blank.
//
// Aggregate-canvas placement reuses the create flow's rule
// (SuggestCanvasPosition: right of the existing row, on the dominant floor,
// at the average spacing) so the duplicate appears at the end of the shelf
// row, exactly like a freshly drawn shelf.
func (s *ShelfService) DuplicateShelf(ctx context.Context, sourceUUID string) (*models.Shelf, []models.Container, error) {
	src, err := s.store.GetShelfByUUID(ctx, sourceUUID)
	if err != nil || src == nil {
		return nil, nil, ErrShelfNotFound
	}

	// Next free letter (A–Z, then AA–ZZ). The suggestion is validated before
	// anything is written: the all-702-letters-used fallback ("A") must
	// surface as an error, never as a colliding letter.
	letter := s.SuggestShelfLetter(ctx)
	if err := s.validateShelfLetter(ctx, letter); err != nil {
		return nil, nil, fmt.Errorf("no free shelf letter available: %w", err)
	}

	now := time.Now()
	shelf := &models.Shelf{
		ShelfUUID:       uuid.New().String(),
		Letter:          letter,
		Description:     src.Description,
		Width:           src.Width,
		Height:          src.Height,
		Depth:           src.Depth,
		Ignored:         src.Ignored,
		ImageURL:        "", // no reference photo (user pin 2026-11-22)
		PhotoX:          0,
		PhotoY:          0,
		PhotoW:          0,
		PhotoH:          0,
		FillColour:      src.FillColour,
		GridRows:        src.GridRows,
		GridColumns:     src.GridColumns,
		FillOrder:       src.FillOrder,
		ContainerWidth:  src.ContainerWidth,
		ContainerHeight: src.ContainerHeight,
		ContainerDepth:  src.ContainerDepth,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if shelf.FillColour == "" {
		shelf.FillColour = models.DefaultShelfFillColour
	}
	shelf.CanvasX, shelf.CanvasY = SuggestCanvasPosition(s.store, ctx, shelf)

	if err := s.store.CreateShelf(ctx, shelf); err != nil {
		return nil, nil, fmt.Errorf("create duplicate shelf: %w", err)
	}

	all, err := s.store.ListContainers(ctx)
	if err != nil {
		// The shelf row exists; the containers are the only thing left to copy.
		return shelf, nil, fmt.Errorf("list source containers: %w", err)
	}

	mine := make([]models.Container, 0, len(all))
	for i := range all {
		if all[i].BelongsToShelf == src.ShelfUUID {
			mine = append(mine, all[i])
		}
	}
	// Deterministic copy order (top-left → bottom-right grid order) so the
	// sequential-label fallback is stable.
	sort.SliceStable(mine, func(a, b int) bool {
		if mine[a].GridRow != mine[b].GridRow {
			return mine[a].GridRow < mine[b].GridRow
		}
		return mine[a].GridColumn < mine[b].GridColumn
	})

	// Pre-mint the new UUIDs so SpannedBy back-references (the span-merge
	// "this cell is absorbed by that sibling" pointer) can be re-aimed at
	// the copies instead of the source's containers.
	remap := make(map[string]string, len(mine))
	for i := range mine {
		remap[mine[i].ContainerUUID] = uuid.New().String()
	}

	created := make([]models.Container, 0, len(mine))
	for seq, c := range mine {
		nc := c // value copy: span, dims, adjusted_*, canvas geometry, ignored, diagonal edge all carry over
		nc.ContainerUUID = remap[c.ContainerUUID]
		nc.BelongsToShelf = shelf.ShelfUUID
		nc.DisplayLabel = duplicateDisplayLabel(src.Letter, shelf.Letter, c.DisplayLabel, seq+1)
		if c.SpannedBy != "" {
			if target, ok := remap[c.SpannedBy]; ok {
				nc.SpannedBy = target
			} else {
				nc.SpannedBy = "" // defensive: an unresolvable back-reference is dropped
			}
		}
		nc.CreatedAt = now
		nc.UpdatedAt = now
		nc.Usage = nil // computed at read time; never persisted
		if err := s.store.CreateContainer(ctx, &nc); err != nil {
			// Same non-transactional precedent as CreateShelfWithGrid: the
			// shelf row + already-copied containers remain; the error
			// surfaces to the user.
			return shelf, created, fmt.Errorf("copy container %s: %w", c.DisplayLabel, err)
		}
		created = append(created, nc)
	}

	log.Printf("Shelf duplicated: %s (%s) → %s (%s) with %d containers",
		src.Letter, sourceUUID, shelf.Letter, shelf.ShelfUUID, len(created))

	// Best-effort tab-order canonicalization (same as the create flow): the
	// duplicate was created unassigned (tab_order 0); give it its display
	// position now. A failure is logged, never returned.
	if n, err := s.NormalizeTabOrder(ctx); err != nil {
		log.Printf("Tab order normalize after shelf duplicate: %v", err)
	} else if n > 0 {
		log.Printf("Tab order: re-canonicalized %d shelf(s)", n)
		if fresh, err := s.store.GetShelfByUUID(ctx, shelf.ShelfUUID); err == nil {
			shelf.TabOrder = fresh.TabOrder
		}
	}

	return shelf, created, nil
}

// duplicateDisplayLabel re-derives a container's display label for the new
// shelf letter, preserving the source's numeric suffix so the visual
// numbering order is identical ("C-3" on letter C → "D-3" on letter D).
// A label that does not carry the source letter + digits (hand-edited or
// legacy) falls back to the container's sequential position in the sorted copy.
func duplicateDisplayLabel(srcLetter, newLetter, label string, seq int) string {
	suffix := strings.TrimPrefix(label, srcLetter+"-")
	if suffix != label && suffix != "" && allDigits(suffix) {
		return newLetter + "-" + suffix
	}
	return fmt.Sprintf("%s-%d", newLetter, seq)
}

// allDigits reports whether s is non-empty ASCII digits.
func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// shelfFootprintMM returns a shelf's aggregate-canvas footprint (mm), with the
// same grid-derived fallback the frontend reflow uses when the outer
// dimensions are unset.
func shelfFootprintMM(shelf *models.Shelf) (w, h float64) {
	w = shelf.Width
	if w <= 0 {
		cols := shelf.GridColumns
		if cols <= 0 {
			cols = 1
		}
		cw := shelf.ContainerWidth
		if cw <= 0 {
			cw = 400
		}
		w = float64(cols) * cw
	}
	h = shelf.Height
	if h <= 0 {
		rows := shelf.GridRows
		if rows <= 0 {
			rows = 1
		}
		ch := shelf.ContainerHeight
		if ch <= 0 {
			ch = 250
		}
		h = float64(rows) * ch
	}
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	return w, h
}

// SuggestCanvasPosition picks where a NEW shelf should appear on the aggregate
// canvas: to the RIGHT of the user's existing
// shelves, bottom-aligned on their dominant floor line, with the average
// spacing they are already using between shelves.
//
// Only shelves with a saved (non-sentinel) canvas position are considered —
// those are the deliberately-placed ones; shelves at (0,0) are owned by the
// frontend reflow. When there are none (a fresh, never-arranged library) it
// returns (0,0) so the reflow packs the library uniformly as before.
//
// Spacing: the mean of the gaps between adjacent shelves on the dominant row;
// when no measurable gap exists (a single shelf, or shelves touching) it falls
// back to 25% of the widest shelf on that row — the same padding fraction the
// frontend reflow uses (H_PADDING_FRACTION), so the result matches the
// existing visual language.
//
// Placement is a nicety, never a failure: any error degrades to (0,0).
func SuggestCanvasPosition(store database.Store, ctx context.Context, newShelf *models.Shelf) (float64, float64) {
	shelves, err := store.ListShelves(ctx)
	if err != nil {
		return 0, 0
	}

	type member struct{ x, w, h, floor float64 }
	var placed []member
	for i := range shelves {
		s := shelves[i]
		if s.CanvasX == 0 && s.CanvasY == 0 {
			continue // sentinel: position owned by the frontend reflow
		}
		w, h := shelfFootprintMM(&s)
		placed = append(placed, member{x: s.CanvasX, w: w, h: h, floor: s.CanvasY + h})
	}
	if len(placed) == 0 {
		return 0, 0
	}

	// Cluster shelves into visual rows by their floor (bottom edge). Shelves
	// on the same row share a floor; distinct rows are separated by at least a
	// shelf height, so a tolerance of the shorter member's half-height (floor
	// 50 mm) groups rows without merging them.
	sort.Slice(placed, func(i, j int) bool { return placed[i].floor < placed[j].floor })
	var clusters [][]member
	for _, m := range placed {
		added := false
		for ci := range clusters {
			c := clusters[ci]
			var minH, sumFloor float64
			for j, p := range c {
				sumFloor += p.floor
				if j == 0 || p.h < minH {
					minH = p.h
				}
			}
			tol := 50.0
			if minH/2 > tol {
				tol = minH / 2
			}
			if math.Abs(m.floor-sumFloor/float64(len(c))) <= tol {
				clusters[ci] = append(c, m)
				added = true
				break
			}
		}
		if !added {
			clusters = append(clusters, []member{m})
		}
	}

	// The dominant row: most members (ties keep the top-most, i.e. the first
	// cluster found in floor order).
	dominant := clusters[0]
	for _, c := range clusters {
		if len(c) > len(dominant) {
			dominant = c
		}
	}

	// Right edge + gap along that row.
	sort.Slice(dominant, func(i, j int) bool { return dominant[i].x < dominant[j].x })
	rightEdge, widest, sumFloor := 0.0, 0.0, 0.0
	var gaps []float64
	for i, m := range dominant {
		if edge := m.x + m.w; edge > rightEdge {
			rightEdge = edge
		}
		if m.w > widest {
			widest = m.w
		}
		sumFloor += m.floor
		if i > 0 {
			if gap := m.x - (dominant[i-1].x + dominant[i-1].w); gap > 1 {
				gaps = append(gaps, gap)
			}
		}
	}
	gap := 0.25 * widest // fallback: the reflow's H_PADDING_FRACTION
	if len(gaps) > 0 {
		var sum float64
		for _, g := range gaps {
			sum += g
		}
		gap = sum / float64(len(gaps))
	}

	newH := newShelf.Height
	if newH <= 0 {
		_, newH = shelfFootprintMM(newShelf)
	}

	return rightEdge + gap, sumFloor/float64(len(dominant)) - newH
}

// SuggestCanvasPosition is the ShelfService-bound form of the package helper
// (see above).
func (s *ShelfService) SuggestCanvasPosition(ctx context.Context, newShelf *models.Shelf) (float64, float64) {
	return SuggestCanvasPosition(s.store, ctx, newShelf)
}

// generateContainers creates container records from a shelf's grid layout.
//
// Spans (the wizard's drag-to-merge): a span's ORIGIN cell gets a record
// carrying the span + the UNION of its covered cells' physical dimensions
// (the bounding box of the covered region — the max of the per-row width
// sums / per-column height sums; on a uniform shelf exactly sc×width /
// sr×height, and dimension-source-agnostic so it composes with the
// non-uniform sizing modes). The OTHER covered cells get NO records at all
// (absorbed into the span — the backend's spanned_by pointer and the canvas
// ghost rendering complete the picture post-creation).
//
// Numbering runs over EVERY cell of the full grid (absorbed cells consume
// their number), so the surviving containers' labels never renumber when
// cells merge.
func (s *ShelfService) generateContainers(ctx context.Context, shelf *models.Shelf,
	spans []ContainerSpanSpec, dimOverrides []ContainerDimOverride,
	ignoredCells []ContainerIgnoredSpec) ([]models.Container, error) {
	if shelf.GridRows == 0 || shelf.GridColumns == 0 {
		return []models.Container{}, nil
	}

	// The standard per-cell size (shared with the container config/heal path
	// via standardCellDims): the explicit standard, else the shelf's share
	// per grid cell, else the historical 400×250 for a shelf with no
	// dimensions at all. The share fallback matters for the wizard's "each
	// container sized individually" mode, which can send NEITHER a standard
	// NOR per-cell overrides (blank entries are omitted) — without it, every
	// container would be stored 0×0 (the "shelf renders one
	// column short" bug). With the share, a freshly created shelf's
	// containers tile it exactly.
	stdW, stdH := standardCellDims(shelf)

	// Containers span the shelf's full depth — when the (optional) per-
	// container depth is unset, default to the shelf's so the fit depth rule
	// has a real value to compare against (same root cause as above).
	standardDepth := shelf.ContainerDepth
	if standardDepth <= 0 && shelf.Depth > 0 {
		standardDepth = shelf.Depth
	}

	// The wizard's disabled (reserved) units: the
	// surviving container whose origin coordinate matches gets Ignored=true
	// — reserved (a drawer, a cupboard, décor): no books, no fit
	// suggestions, no LED mapping, ghosted on the canvas. An entry pointing
	// at an absorbed cell is a harmless no-op (that cell gets no record) —
	// the wizard already re-enables absorbed cells when a span is drawn over
	// them, so this only ever hits the unit's own surviving record.
	ignoredSet := make(map[gridCellKey]bool, len(ignoredCells))
	for i := range ignoredCells {
		ignoredSet[gridCellKey{ignoredCells[i].GridRow, ignoredCells[i].GridColumn}] = true
	}

	// dimAt resolves one cell's physical size: the per-cell override (if any)
	// else the standard per-cell size.
	dimAt := func(r, c int) (w, h float64) {
		w, h = stdW, stdH
		for i := range dimOverrides {
			d := &dimOverrides[i]
			if d.GridRow == r && d.GridColumn == c {
				if d.Width > 0 {
					w = d.Width
				}
				if d.Height > 0 {
					h = d.Height
				}
				break
			}
		}
		return w, h
	}

	// The span regions: origin cell → its span + bounding size + covered set.
	type spanRegion struct {
		rows, cols    int
		width, height float64
		covered       map[gridCellKey]bool
	}
	regionAt := make(map[gridCellKey]*spanRegion)
	coveredSet := make(map[gridCellKey]bool)
	for i := range spans {
		sp := &spans[i]
		sr, sc := maxInt(sp.SpanRows, 1), maxInt(sp.SpanCols, 1)
		var w, h float64
		for r := sp.GridRow; r < sp.GridRow+sr; r++ {
			rowW := 0.0
			for c := sp.GridColumn; c < sp.GridColumn+sc; c++ {
				cw, _ := dimAt(r, c)
				rowW += cw
			}
			if rowW > w {
				w = rowW
			}
		}
		for c := sp.GridColumn; c < sp.GridColumn+sc; c++ {
			colH := 0.0
			for r := sp.GridRow; r < sp.GridRow+sr; r++ {
				_, ch := dimAt(r, c)
				colH += ch
			}
			if colH > h {
				h = colH
			}
		}
		region := &spanRegion{rows: sr, cols: sc, width: w, height: h, covered: make(map[gridCellKey]bool)}
		for r := sp.GridRow; r < sp.GridRow+sr; r++ {
			for c := sp.GridColumn; c < sp.GridColumn+sc; c++ {
				region.covered[gridCellKey{r, c}] = true
				coveredSet[gridCellKey{r, c}] = true
			}
		}
		regionAt[gridCellKey{sp.GridRow, sp.GridColumn}] = region
	}

	var containers []models.Container
	totalCells := shelf.GridRows * shelf.GridColumns

	for i := 0; i < totalCells; i++ {
		var row, col int

		switch shelf.FillOrder {
		case "waterfall":
			// Top-to-bottom in each column, then left-to-right across columns
			col = i / shelf.GridRows
			row = i % shelf.GridRows
		default: // "reading" is default
			// Left-to-right in each row, then top-to-bottom across rows
			row = i / shelf.GridColumns
			col = i % shelf.GridColumns
		}

		// Compute display label: "A-1", "B-2", etc. — numbering over EVERY
		// cell, absorbed ones included (see the doc above).
		cellNum := i + 1
		displayLabel := shelf.Letter + "-" + fmt.Sprintf("%d", cellNum)

		key := gridCellKey{row, col}
		region, isSpanOrigin := regionAt[key]
		if !isSpanOrigin && coveredSet[key] {
			continue // absorbed into a span — no record (the wizard's merge)
		}

		container := &models.Container{
			ContainerUUID:  uuid.New().String(),
			BelongsToShelf: shelf.ShelfUUID,
			GridRow:        row,
			GridColumn:     col,
			DisplayLabel:   displayLabel,
			Description:    "", // Can be set later by user
			Depth:          standardDepth,
			Ignored:        ignoredSet[key], // a reserved compartment
			CreatedAt:      time.Now(),
			UpdatedAt:      time.Now(),
		}
		if isSpanOrigin {
			sr, sc := region.rows, region.cols
			container.SpanRows = &sr
			container.SpanCols = &sc
			container.Width = region.width
			container.Height = region.height
		} else {
			container.Width, container.Height = dimAt(row, col)
		}

		if err := s.store.CreateContainer(ctx, container); err != nil {
			return nil, fmt.Errorf("create container %s: %w", displayLabel, err)
		}

		containers = append(containers, *container)
	}

	return containers, nil
}

// validateShelfLetter ensures the letter is unique across all shelves.
func (s *ShelfService) validateShelfLetter(ctx context.Context, letter string) error {
	if len(letter) == 0 {
		return fmt.Errorf("shelf letter is required")
	}

	letter = strings.ToUpper(letter) // Normalize to uppercase (supports A-ZZ)

	shelves, err := s.store.ListShelves(ctx)
	if err != nil {
		return fmt.Errorf("list shelves: %w", err)
	}

	for _, shelf := range shelves {
		if len(shelf.Letter) > 0 && strings.ToUpper(shelf.Letter) == letter {
			return fmt.Errorf("shelf letter %q is already in use", letter)
		}
	}

	return nil
}

// SuggestShelfLetter returns the next available shelf letter (A through ZZ).
func (s *ShelfService) SuggestShelfLetter(ctx context.Context) string {
	shelves, err := s.store.ListShelves(ctx)
	if err != nil {
		return "A" // Default fallback
	}

	// Collect all used letters as strings for comparison
	used := make(map[string]bool)
	for _, shelf := range shelves {
		if len(shelf.Letter) > 0 {
			used[strings.ToUpper(shelf.Letter)] = true
		}
	}

	// Check single letters A-Z first
	for c := rune('A'); c <= 'Z'; c++ {
		letter := string(c)
		if !used[letter] {
			return letter
		}
	}

	// Then check double letters AA-AZ, BA-BZ, ..., ZZ
	for first := rune('A'); first <= 'Z'; first++ {
		for second := rune('A'); second <= 'Z'; second++ {
			letter := string(first) + string(second)
			if !used[letter] {
				return letter
			}
		}
	}

	// All letters used (should be extremely rare with 702 combinations)
	return "A"
}

// canonicalTabSequence assigns each shelf its canonical shelf-tab position
// (1-based, dense): the demo shelf (fixed UUID) first — only if
// present — then every remaining shelf A->Z by letter (case-insensitive),
// with description then UUID as stable tie-breakers for same-letter shelves.
// Both the NormalizeTabOrder write path and the display sort derive from this
// one ordering, so the DB value and the API order can never disagree.
func canonicalTabSequence(shelves []models.Shelf) map[string]int {
	seq := make(map[string]int, len(shelves))
	if len(shelves) == 0 {
		return seq
	}

	sorted := make([]models.Shelf, len(shelves))
	copy(sorted, shelves)
	sort.SliceStable(sorted, func(i, j int) bool {
		demoI := sorted[i].ShelfUUID == DemoShelfUUID
		demoJ := sorted[j].ShelfUUID == DemoShelfUUID
		if demoI != demoJ {
			return demoI // the demo shelf always sorts first
		}
		li, lj := strings.ToLower(sorted[i].Letter), strings.ToLower(sorted[j].Letter)
		if li != lj {
			return li < lj
		}
		if sorted[i].Description != sorted[j].Description {
			return sorted[i].Description < sorted[j].Description
		}
		return sorted[i].ShelfUUID < sorted[j].ShelfUUID
	})

	for i := range sorted {
		seq[sorted[i].ShelfUUID] = i + 1
	}
	return seq
}

// NormalizeTabOrder re-canonicalizes every shelf's tab_order field:
// the demo shelf (if present) takes position 1, the rest take positions 2..N
// A->Z by letter, yielding a dense sequence. Idempotent — a shelf already at
// its canonical position is left untouched (no updated_at churn). Returns the
// number of shelves updated. Callers log failures but never fail the user's
// action over them (a normalization hiccup must not block a create/update/
// delete or an import; the next pass or server boot self-heals).
func (s *ShelfService) NormalizeTabOrder(ctx context.Context) (int, error) {
	shelves, err := s.store.ListShelves(ctx)
	if err != nil {
		return 0, fmt.Errorf("list shelves: %w", err)
	}
	if len(shelves) == 0 {
		return 0, nil
	}

	seq := canonicalTabSequence(shelves)
	changed := 0
	for i := range shelves {
		sh := &shelves[i]
		want := seq[sh.ShelfUUID]
		if sh.TabOrder == want {
			continue
		}
		sh.TabOrder = want
		if err := s.store.UpdateShelf(ctx, sh); err != nil {
			return changed, fmt.Errorf("set tab_order %d on %s: %w", want, sh.Letter, err)
		}
		changed++
	}
	return changed, nil
}

// ListShelves returns all shelves in canonical display order: the demo shelf
// (if present) first, then the assigned tab_order sequence. This is the order
// GET /api/shelves serves, and it is cross-device — every client reads the
// same DB-sourced sequence, while a user's drag-rearrangement of the tabs is
// a LocalStorage overlay in their browser only.
func (s *ShelfService) ListShelves(ctx context.Context) ([]models.Shelf, error) {
	shelves, err := s.store.ListShelves(ctx)
	if err != nil {
		return nil, err
	}
	sortShelvesForDisplay(shelves)
	return shelves, nil
}

// sortShelvesForDisplay sorts the given slice in place into the canonical
// display order (see ListShelves). The demo shelf always sorts first. Then:
// both shelves assigned — the smaller tab_order first; exactly one unassigned
// (0) — the assigned shelf first, i.e. an unassigned shelf sorts LAST, so a
// brand-new shelf mid-normalization never jumps in front of the user's layout;
// both unassigned — letter (case-insensitive), then description, then UUID,
// so the transient all-unassigned order is still deterministic.
func sortShelvesForDisplay(shelves []models.Shelf) {
	sort.SliceStable(shelves, func(i, j int) bool {
		demoI := shelves[i].ShelfUUID == DemoShelfUUID
		demoJ := shelves[j].ShelfUUID == DemoShelfUUID
		if demoI != demoJ {
			return demoI
		}
		toi, toj := shelves[i].TabOrder, shelves[j].TabOrder
		if toi != toj {
			if toi == 0 {
				return false
			}
			if toj == 0 {
				return true
			}
			return toi < toj
		}
		li, lj := strings.ToLower(shelves[i].Letter), strings.ToLower(shelves[j].Letter)
		if li != lj {
			return li < lj
		}
		if shelves[i].Description != shelves[j].Description {
			return shelves[i].Description < shelves[j].Description
		}
		return shelves[i].ShelfUUID < shelves[j].ShelfUUID
	})
}

// UpdateShelf updates an existing shelf's properties.
func (s *ShelfService) UpdateShelf(ctx context.Context, uuid string, letter string, description string,
	width, height, depth float64, gridRows, gridColumns int, fillOrder string,
	containerWidth, containerHeight, containerDepth float64, fillColour string) error {

	shelf, err := s.store.GetShelfByUUID(ctx, uuid)
	if err != nil {
		return fmt.Errorf("shelf not found: %w", err)
	}

	letterChanged := !strings.EqualFold(letter, shelf.Letter)

	// Validate letter change if different from current
	if letterChanged {
		if err := s.validateShelfLetter(ctx, letter); err != nil {
			return fmt.Errorf("shelf letter change: %w", err)
		}
	}

	// Relabel the shelf's containers to follow the renamed prefix, BEFORE
	// persisting the shelf (the ordering rationale lives in
	// relabelContainersForLetter). It re-points every auto letter-number label
	// (in-sync or already stranded) at the new letter; a custom label is left
	// alone.
	if letterChanged {
		if err := s.relabelContainersForLetter(ctx, uuid, letter); err != nil {
			return fmt.Errorf("re-labelling the shelf's containers for letter %q: %w", letter, err)
		}
	}

	// Capture the pre-change footprint: a dimension (or grid) change makes the
	// containers' saved canvas positions stale (see the invalidation below).
	oldWidth, oldHeight := shelf.Width, shelf.Height
	oldGridRows, oldGridColumns := shelf.GridRows, shelf.GridColumns

	shelf.Letter = letter
	shelf.Description = description
	shelf.Width = width
	shelf.Height = height
	shelf.Depth = depth
	shelf.GridRows = gridRows
	shelf.GridColumns = gridColumns
	shelf.FillOrder = fillOrder
	shelf.ContainerWidth = containerWidth
	shelf.ContainerHeight = containerHeight
	shelf.ContainerDepth = containerDepth
	// Empty colour = keep the current one (callers that don't send a colour
	// must not blank it out).
	if fillColour != "" {
		shelf.FillColour = fillColour
	}
	shelf.UpdatedAt = time.Now()

	if err := s.store.UpdateShelf(ctx, shelf); err != nil {
		return err
	}

	// A changed footprint invalidates the containers' SAVED canvas positions
	// (canvas_x/y). Those values are a byproduct of the canvas-adjusted-rect
	// save (which persists the rect's drawn position), not a free-placement
	// feature — and the frontend's layoutContainers prefers a saved position
	// over the reflowed grid, so a resized shelf would leave those containers
	// pinned at their old spots while every other container follows the new
	// grid. Zero them so all containers reflow; the adjusted dimensions
	// (adjusted_*) are the user's and are left untouched.
	if width != oldWidth || height != oldHeight ||
		gridRows != oldGridRows || gridColumns != oldGridColumns {
		if err := s.invalidateContainerCanvasPositions(ctx, uuid); err != nil {
			return fmt.Errorf("shelf updated, but clearing stale container positions failed: %w", err)
		}
	}

	// Best-effort: a letter change moves this shelf's canonical tab position
	// (the A->Z re-sequence), so re-canonicalize for the tab bar.
	if n, err := s.NormalizeTabOrder(ctx); err != nil {
		log.Printf("Tab order normalize after shelf update: %v", err)
	} else if n > 0 {
		log.Printf("Tab order: re-canonicalized %d shelf(s)", n)
	}

	return nil
}

// invalidateContainerCanvasPositions zeroes the saved canvas positions
// (canvas_x/canvas_y) of every container in the shelf. Containers without a
// saved position (0/0) are skipped, as is every other shelf's containers.
func (s *ShelfService) invalidateContainerCanvasPositions(ctx context.Context, shelfUUID string) error {
	containers, err := s.store.ListContainers(ctx)
	if err != nil {
		return fmt.Errorf("list containers: %w", err)
	}
	for i := range containers {
		c := &containers[i]
		if c.BelongsToShelf != shelfUUID || (c.CanvasX == 0 && c.CanvasY == 0) {
			continue
		}
		c.CanvasX = 0
		c.CanvasY = 0
		if err := s.store.UpdateContainer(ctx, c); err != nil {
			return fmt.Errorf("clear container %s: %w", c.DisplayLabel, err)
		}
	}
	return nil
}

// autoLabelRe matches an auto-generated container label: a 1-2 letter shelf
// prefix, a dash, and a numeric fill-order suffix ("E-2", "Aa-14"). The numeric
// suffix is the container's stable identity; the prefix is whatever shelf letter
// was current when the label was last derived. It can be STALE — a shelf renamed
// before the cascade existed leaves its containers on the old prefix — so we
// match on the SHAPE, not on the shelf's current letter, and re-prefix with the
// new letter (preserving the number). That repairs both in-sync and already-
// stranded containers on the next rename.
var autoLabelRe = regexp.MustCompile(`^[A-Za-z]{1,2}-(\d+)$`)

// relabelContainersForLetter re-points the shelf's containers at a renamed
// prefix (e.g. D→E turns "D-2" into "E-2", and repairs stranded "E-2" labels on
// a shelf that is now D). Only labels in the auto letter-number shape are
// rewritten (the number is preserved); a genuinely custom label ("MyShelf",
// "My-Label") has no such shape and is left alone.
//
// Ordering: the caller runs this BEFORE persisting the shelf row. If a container
// write fails the shelf is left unchanged, so a retry re-derives cleanly (the
// shape match is idempotent — an already-relabelled container is a no-op).
func (s *ShelfService) relabelContainersForLetter(ctx context.Context, shelfUUID, newLetter string) error {
	containers, err := s.store.ListContainers(ctx)
	if err != nil {
		return fmt.Errorf("list containers: %w", err)
	}
	for i := range containers {
		c := &containers[i]
		if c.BelongsToShelf != shelfUUID {
			continue
		}
		m := autoLabelRe.FindStringSubmatch(c.DisplayLabel)
		if m == nil {
			continue // custom / non-pattern label — leave alone
		}
		newLabel := newLetter + "-" + m[1]
		if newLabel == c.DisplayLabel {
			continue // already on the new prefix — skip the write
		}
		c.DisplayLabel = newLabel
		if err := s.store.UpdateContainer(ctx, c); err != nil {
			return fmt.Errorf("relabel container %q: %w", newLabel, err)
		}
	}
	return nil
}

// DeleteShelf deletes a shelf (cascading to its containers and LED mappings)
// after re-homing the books that were living in those containers to the Inbox.
//
// Every book whose LastLocation points at one of the shelf's containers loses
// that pointer first — the containers cease to exist, and a dangling home is
// anomalous elsewhere in the codebase too (a stale "Return to …" target whose
// Location enriches to nothing; cf. the demo-data repair pass). The Needs
// Placement flag follows the book's class:
//
//   - PRESENT (checked in, not missing, not already flagged): LastLocation
//     cleared AND NeedsPlacement=true — the book surfaces in the Inbox for
//     the user to re-shelve. These are exactly the books the delete
//     confirmation promises to move, and they make up the return value.
//   - MISSING (a ghost): LastLocation cleared only. It is already in the
//     Inbox via IsMissing; its next check-in re-flags placement.
//   - CHECKED OUT (with a borrower): LastLocation cleared only, the flag
//     untouched — check-in will set NeedsPlacement=true then, and the book
//     (home gone) lands in the Inbox for the placement flow.
//
// Re-homing happens BEFORE DeleteShelfByUUID: if the delete then fails, the
// books sit in the Inbox — a coherent state the user can re-shelve onto a
// surviving shelf — whereas the reverse order could strand dangling home
// pointers. Book writes are NOT best-effort: an error stops the delete.
//
// Returns the number of books newly flagged for the Inbox (the PRESENT ones).
func (s *ShelfService) DeleteShelf(ctx context.Context, uuid string) (int, error) {
	shelf, err := s.store.GetShelfByUUID(ctx, uuid)
	if err != nil {
		return 0, fmt.Errorf("shelf not found: %w", err)
	}

	containers, err := s.store.ListContainers(ctx)
	if err != nil {
		return 0, fmt.Errorf("list containers: %w", err)
	}

	containerSet := make(map[string]bool)
	for _, c := range containers {
		if c.BelongsToShelf == uuid {
			containerSet[c.ContainerUUID] = true
		}
	}

	rehomed := 0
	if len(containerSet) > 0 {
		books, err := s.store.ListBooks(ctx, database.BookFilter{})
		if err != nil {
			return 0, fmt.Errorf("list books: %w", err)
		}
		for i := range books {
			b := &books[i]
			if !containerSet[b.LastLocation] {
				continue
			}
			b.LastLocation = ""
			if b.IsCheckedIn && !b.IsMissing && !b.NeedsPlacement {
				b.NeedsPlacement = true
				rehomed++
			}
			if err := s.store.UpdateBook(ctx, b); err != nil {
				return 0, fmt.Errorf("re-home book %q: %w", b.Title, err)
			}
		}
	}

	if err := s.store.DeleteShelfByUUID(ctx, uuid); err != nil {
		return 0, fmt.Errorf("delete shelf: %w", err)
	}

	if rehomed > 0 {
		log.Printf("Shelf %s deleted: %d book(s) re-homed to the Inbox", shelf.Letter, rehomed)
	}

	// Best-effort: renumber the remaining shelves into the dense canonical
	// sequence so no gaps or stale orders linger.
	if n, err := s.NormalizeTabOrder(ctx); err != nil {
		log.Printf("Tab order normalize after shelf delete: %v", err)
	} else if n > 0 {
		log.Printf("Tab order: re-canonicalized %d shelf(s)", n)
	}

	return rehomed, nil
}

// MapLEDsToContainer creates LED mapping records for a container.
// Supports multiple segments per container (max 8).
func (s *ShelfService) MapLEDsToContainer(ctx context.Context, containerUUID string,
	controllerUUID string, segments []LEDMappingSegment) error {

	// Validate container exists
	if _, err := s.store.GetContainerByUUID(ctx, containerUUID); err != nil {
		return fmt.Errorf("container not found: %w", err)
	}

	// Validate controller exists
	if _, err := s.store.GetLEDControllerByUUID(ctx, controllerUUID); err != nil {
		return fmt.Errorf("controller not found: %w", err)
	}

	// Enforce max segments per container (8)
	if len(segments) > 8 {
		return fmt.Errorf("maximum 8 LED segments per container, got %d", len(segments))
	}

	// Get existing mappings for this container to determine order index
	existing, err := s.store.ListLEDMappingsByContainer(ctx, containerUUID)
	if err != nil {
		return fmt.Errorf("list existing mappings: %w", err)
	}

	baseIndex := len(existing)

	for i, seg := range segments {
		mapping := &models.LEDMapping{
			MappingUUID:        uuid.New().String(),
			BelongsToContainer: containerUUID,
			ControllerUUID:     controllerUUID,
			PixelStart:         seg.PixelStart,
			PixelEnd:           seg.PixelEnd,
			Output:             seg.Output,
			Layout:             seg.Layout,
			OrderIndex:         baseIndex + i,
			PixelPitchMM:       seg.PixelPitchMM,
			StripWidthMM:       seg.StripWidthMM,
			StripHeightMM:      seg.StripHeightMM,
			MountOffsetX:       seg.MountOffsetX,
			MountOffsetY:       seg.MountOffsetY,
			CreatedAt:          time.Now(),
			UpdatedAt:          time.Now(),
		}

		if err := s.store.CreateLEDMapping(ctx, mapping); err != nil {
			return fmt.Errorf("create LED mapping: %w", err)
		}
	}

	// Check for overlaps; warn only, never reject.
	if err := s.checkPixelOverlap(ctx, controllerUUID); err != nil {
		log.Printf("Warning: LED pixel overlap detected on controller %s: %v", controllerUUID, err)
	}

	log.Printf("LED mapping created for container %s: %d segment(s)", containerUUID, len(segments))
	return nil
}

// InsertLEDMapping inserts a new LED mapping between existing ones, shifting downstream pixel ranges.
func (s *ShelfService) InsertLEDMapping(ctx context.Context, containerUUID string,
	controllerUUID string, insertBeforeContainerUUID string, segments []LEDMappingSegment) error {

	// Validate container exists
	if _, err := s.store.GetContainerByUUID(ctx, containerUUID); err != nil {
		return fmt.Errorf("container not found: %w", err)
	}

	// Get all mappings on this controller, ordered by container then order_index
	allMappings, err := s.store.ListLEDMappingsByController(ctx, controllerUUID)
	if err != nil {
		return fmt.Errorf("list controller mappings: %w", err)
	}

	// Find the insertion point (before the specified container's mappings)
	insertIndex := len(allMappings) // Default: append at end
	for i, m := range allMappings {
		if m.BelongsToContainer == insertBeforeContainerUUID {
			insertIndex = i
			break
		}
	}

	// Calculate the pixel shift amount (average segment size)
	pixelShift := 0
	if len(segments) > 0 {
		totalPixels := 0
		for _, seg := range segments {
			totalPixels += (seg.PixelEnd - seg.PixelStart + 1)
		}
		pixelShift = totalPixels / len(segments) // Average per segment for shifting
	}

	// Shift downstream mappings' pixel ranges
	for i := insertIndex; i < len(allMappings); i++ {
		mapping := allMappings[i]
		mapping.PixelStart += pixelShift
		mapping.PixelEnd += pixelShift
		if err := s.store.UpdateLEDMapping(ctx, &mapping); err != nil {
			return fmt.Errorf("shift mapping %s: %w", mapping.MappingUUID, err)
		}
	}

	// Reorder: increment order_index for downstream mappings on the same controller
	for i := insertIndex; i < len(allMappings); i++ {
		mapping := allMappings[i]
		if mapping.BelongsToContainer != containerUUID {
			mapping.OrderIndex++
			if err := s.store.UpdateLEDMapping(ctx, &mapping); err != nil {
				return fmt.Errorf("reorder mapping %s: %w", mapping.MappingUUID, err)
			}
		}
	}

	// Create the new mappings at the insertion point
	for i, seg := range segments {
		mapping := &models.LEDMapping{
			MappingUUID:        uuid.New().String(),
			BelongsToContainer: containerUUID,
			ControllerUUID:     controllerUUID,
			PixelStart:         seg.PixelStart,
			PixelEnd:           seg.PixelEnd,
			Output:             seg.Output,
			Layout:             seg.Layout,
			OrderIndex:         insertIndex + i,
			PixelPitchMM:       seg.PixelPitchMM,
			StripWidthMM:       seg.StripWidthMM,
			StripHeightMM:      seg.StripHeightMM,
			MountOffsetX:       seg.MountOffsetX,
			MountOffsetY:       seg.MountOffsetY,
			CreatedAt:          time.Now(),
			UpdatedAt:          time.Now(),
		}

		if err := s.store.CreateLEDMapping(ctx, mapping); err != nil {
			return fmt.Errorf("create inserted LED mapping: %w", err)
		}
	}

	log.Printf("LED mapping inserted for container %s before %s", containerUUID, insertBeforeContainerUUID)
	return nil
}

// checkPixelOverlap validates that pixel ranges don't overlap on the same controller.
// It logs warnings instead of rejecting overlaps.
func (s *ShelfService) checkPixelOverlap(ctx context.Context, controllerUUID string) error {
	mappings, err := s.store.ListLEDMappingsByController(ctx, controllerUUID)
	if err != nil {
		return fmt.Errorf("list mappings: %w", err)
	}

	for i := 0; i < len(mappings); i++ {
		for j := i + 1; j < len(mappings); j++ {
			a, b := mappings[i], mappings[j]
			if a.PixelStart <= b.PixelEnd && b.PixelStart <= a.PixelEnd {
				return fmt.Errorf("pixel range %d-%d (container %s) overlaps with %d-%d (container %s)",
					a.PixelStart, a.PixelEnd, a.BelongsToContainer,
					b.PixelStart, b.PixelEnd, b.BelongsToContainer)
			}
		}
	}

	return nil
}

// LEDMappingSegment represents a single pixel range segment for mapping.
type LEDMappingSegment struct {
	PixelStart int `json:"pixel_start"`
	PixelEnd   int `json:"pixel_end"`
	// Output is the confirmed WLED output index this range belongs to
	// (0 = let the device route; see LEDMapping.Output).
	Output        int     `json:"output"`
	Layout        string  `json:"layout"`                    // e.g., "horizontal-lefttoright"
	PixelPitchMM  float64 `json:"pixel_pitch_mm,omitempty"`  // mm between adjacent pixels
	StripWidthMM  float64 `json:"strip_width_mm,omitempty"`  // installed strip width (mm)
	StripHeightMM float64 `json:"strip_height_mm,omitempty"` // installed strip height (mm)
	MountOffsetX  float64 `json:"mount_offset_x,omitempty"`  // horizontal offset from container top-left (mm)
	MountOffsetY  float64 `json:"mount_offset_y,omitempty"`  // vertical offset from container top-left (mm)
}

// SuggestPlacement suggests a container location for a book based on sorting rules.
func (s *ShelfService) SuggestPlacement(ctx context.Context, book *models.Book) (*models.Container, error) {
	shelves, err := s.store.ListShelves(ctx)
	if err != nil {
		return nil, fmt.Errorf("list shelves: %w", err)
	}

	for _, shelf := range shelves {
		if shelf.Ignored {
			continue
		}

		// Get containers for this shelf, ordered by grid position
		containers, err := s.store.ListContainers(ctx)
		if err != nil {
			continue
		}

		for _, container := range containers {
			if container.BelongsToShelf != shelf.ShelfUUID || container.Ignored {
				continue
			}

			// Check if the book's spine depth fits within the container depth
			if book.SpineDepth > container.Depth {
				continue
			}

			// Check if the book's spine length fits within the container height (for vertical storage)
			if book.SpineLength > container.Height {
				continue
			}

			return &container, nil
		}
	}

	return nil, fmt.Errorf("no suitable container found for book")
}

// GetContainerByDisplayLabel finds a container by its display label (e.g., "A-1").
func (s *ShelfService) GetContainerByDisplayLabel(ctx context.Context, label string) (*models.Container, error) {
	containers, err := s.store.ListContainers(ctx)
	if err != nil {
		return nil, fmt.Errorf("list containers: %w", err)
	}

	for _, c := range containers {
		if c.DisplayLabel == label {
			return &c, nil
		}
	}

	return nil, fmt.Errorf("container with label %q not found", label)
}

// GetContainersByShelf returns all containers for a given shelf.
func (s *ShelfService) GetContainersByShelf(ctx context.Context, shelfUUID string) ([]models.Container, error) {
	containers, err := s.store.ListContainers(ctx)
	if err != nil {
		return nil, fmt.Errorf("list containers: %w", err)
	}

	var result []models.Container
	for _, c := range containers {
		if c.BelongsToShelf == shelfUUID {
			result = append(result, c)
		}
	}

	if result == nil {
		result = []models.Container{}
	}
	return result, nil
}

// GetLEDControllerMappings returns all LED mappings for a controller with container details.
func (s *ShelfService) GetLEDControllerMappings(ctx context.Context, controllerUUID string) ([]models.LEDMapping, error) {
	return s.store.ListLEDMappingsByController(ctx, controllerUUID)
}

// GetContainerLEDMappings returns all LED mappings for a container.
func (s *ShelfService) GetContainerLEDMappings(ctx context.Context, containerUUID string) ([]models.LEDMapping, error) {
	return s.store.ListLEDMappingsByContainer(ctx, containerUUID)
}

// DeleteLEDMapping removes an LED mapping record.
func (s *ShelfService) DeleteLEDMapping(ctx context.Context, mappingUUID string) error {
	return s.store.DeleteLEDMappingByUUID(ctx, mappingUUID)
}

// UpdateContainerDimensions updates a container's physical dimensions.
func (s *ShelfService) UpdateContainerDimensions(ctx context.Context, containerUUID string,
	width, height, depth float64) error {

	container, err := s.store.GetContainerByUUID(ctx, containerUUID)
	if err != nil {
		return fmt.Errorf("container not found: %w", err)
	}

	container.Width = width
	container.Height = height
	container.Depth = depth
	container.UpdatedAt = time.Now()

	return s.store.UpdateContainer(ctx, container)
}

// UpdateContainerDiagonalEdge sets the diagonal edge JSON for a container.
func (s *ShelfService) UpdateContainerDiagonalEdge(ctx context.Context, containerUUID string, diagonalEdgeJSON string) error {
	container, err := s.store.GetContainerByUUID(ctx, containerUUID)
	if err != nil {
		return fmt.Errorf("container not found: %w", err)
	}

	// Validate JSON format
	var edge map[string]any
	if diagonalEdgeJSON != "" {
		if err := json.Unmarshal([]byte(diagonalEdgeJSON), &edge); err != nil {
			return fmt.Errorf("invalid diagonal edge JSON: %w", err)
		}
	}

	container.DiagonalEdge = diagonalEdgeJSON
	container.UpdatedAt = time.Now()

	return s.store.UpdateContainer(ctx, container)
}
