// Package services provides business logic for shelf, container, book, and fit
// operations.
package services

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"simplelibrary/database"
	"simplelibrary/models"
)

// FitService computes whether a book physically fits in a container and suggests
// alternative placements. All results are derived from the database, so every
// client observes identical state and a failed client can simply reload to recover.
type FitService struct {
	store database.Store
}

// NewFitService creates a fit service backed by the given store.
func NewFitService(store database.Store) *FitService {
	return &FitService{store: store}
}

// thresholdPct returns the tight-fit clearance threshold (a percentage of a
// container dimension) from the library config, falling back to the default when
// the row is absent or the value is unset.
func (s *FitService) thresholdPct(ctx context.Context) int {
	if cfg, err := s.store.GetLibraryConfig(ctx); err == nil && cfg != nil && cfg.FitClearanceThresholdPct > 0 {
		return cfg.FitClearanceThresholdPct
	}
	return models.DefaultFitClearanceThresholdPct
}

// hasCompleteDims reports whether all three physical dimensions are present and
// positive. Fit-checking is skipped for books without complete dimensions (a book
// with, e.g., no recorded depth cannot be reliably measured for the width rule).
func hasCompleteDims(b *models.Book) bool {
	return b.SpineLength > 0 && b.SpineWidth > 0 && b.SpineDepth > 0
}

// containerOccupancy returns the count and total reserved width (mm) of the books
// assigned to the container, excluding the given book (so a book re-checking its
// own slot is not double-counted). Checked-out and missing books still reserve
// their slot (their space is logically theirs until reassigned); books with no
// recorded depth contribute 0 to the width.
func (s *FitService) containerOccupancy(ctx context.Context, containerUUID, excludeBookUUID string) (int, float64, error) {
	books, err := s.store.ListBooks(ctx, database.BookFilter{})
	if err != nil {
		return 0, 0, fmt.Errorf("list books: %w", err)
	}
	count := 0
	var reserved float64
	for i := range books {
		b := &books[i]
		if b.LastLocation != containerUUID {
			continue
		}
		if excludeBookUUID != "" && b.BookUUID == excludeBookUUID {
			continue
		}
		count++
		reserved += b.SpineDepth
	}
	return count, reserved, nil
}

// occupancyByContainer precomputes per-container occupancy (book count + reserved
// width) in a single pass over the books list, excluding the given book.
func (s *FitService) occupancyByContainer(ctx context.Context, excludeBookUUID string) (map[string]*models.ContainerUsage, error) {
	books, err := s.store.ListBooks(ctx, database.BookFilter{})
	if err != nil {
		return nil, fmt.Errorf("list books: %w", err)
	}
	m := make(map[string]*models.ContainerUsage)
	for i := range books {
		b := &books[i]
		if b.LastLocation == "" || (excludeBookUUID != "" && b.BookUUID == excludeBookUUID) {
			continue
		}
		u := m[b.LastLocation]
		if u == nil {
			u = &models.ContainerUsage{}
			m[b.LastLocation] = u
		}
		u.BookCount++
		u.UsedWidthMM += b.SpineDepth
	}
	return m, nil
}

// AttachUsage populates the transient Usage block on each container (book count and
// used/available width) for list/detail responses. Errors are non-fatal: the
// containers are returned without usage rather than failing the request.
func (s *FitService) AttachUsage(ctx context.Context, containers []models.Container) {
	occ, err := s.occupancyByContainer(ctx, "")
	if err != nil {
		return
	}
	for i := range containers {
		c := &containers[i]
		effW := c.EffectiveWidthMM()
		count := 0
		used := 0.0
		if u := occ[c.ContainerUUID]; u != nil {
			count = u.BookCount
			used = u.UsedWidthMM
		}
		avail := effW - used
		if avail < 0 {
			avail = 0
		}
		c.Usage = &models.ContainerUsage{
			BookCount:        count,
			UsedWidthMM:      used,
			AvailableWidthMM: avail,
			EffectiveWidthMM: effW,
		}
	}
}

// tightFlags records which axes have less than the threshold clearance remaining
// after placing the book (used to decide whether the UI should offer a second,
// safer suggestion).
type tightFlags struct {
	width  bool
	height bool
	depth  bool
	any    bool
}

// nonNeg clamps a float to zero at the lower bound.
func nonNeg(f float64) float64 {
	if f < 0 {
		return 0
	}
	return f
}

// assessFit evaluates the three fit rules for the book against the container and
// returns whether it fits, human-readable failure reasons, and tight-clearance
// flags. The width rule measures the book's thickness against the *free* width
// (effective width minus the space already reserved by other books); height and
// depth compare directly against the container's (effective/physical) dimensions.
// Any axis whose dimension is unknown (zero) is skipped, so a container missing a
// dimension cannot rule the book out on that axis.
func (s *FitService) assessFit(c *models.Container, book *models.Book, reservedMM float64, threshold int) (bool, []string, tightFlags) {
	var reasons []string
	var t tightFlags
	effW := c.EffectiveWidthMM()
	effH := c.EffectiveHeightMM()
	depth := c.Depth

	if effW > 0 && book.SpineDepth > 0 {
		free := effW - reservedMM
		if book.SpineDepth > free {
			reasons = append(reasons, fmt.Sprintf("No room: needs %.0fmm of the %.0fmm free width", book.SpineDepth, nonNeg(free)))
		} else if free-book.SpineDepth < effW*float64(threshold)/100 {
			t.width = true
		}
	}
	if effH > 0 && book.SpineLength > 0 {
		if book.SpineLength > effH {
			reasons = append(reasons, fmt.Sprintf("Too tall: book is %.0fmm, container holds %.0fmm", book.SpineLength, effH))
		} else if effH-book.SpineLength < effH*float64(threshold)/100 {
			t.height = true
		}
	}
	if depth > 0 && book.SpineWidth > 0 {
		if book.SpineWidth > depth {
			reasons = append(reasons, fmt.Sprintf("Too deep: book is %.0fmm deep, container is %.0fmm", book.SpineWidth, depth))
		} else if depth-book.SpineWidth < depth*float64(threshold)/100 {
			t.depth = true
		}
	}

	fits := len(reasons) == 0
	t.any = t.width || t.height || t.depth
	return fits, reasons, t
}

// CheckFit determines whether the book fits in the container, using the container's
// effective (canvas-adjusted, falling back to physical) dimensions. It returns a
// FitResult; when the check is skipped (no container, ignored container, or
// incomplete book dimensions) Checked is false and Fits is true.
func (s *FitService) CheckFit(ctx context.Context, book *models.Book, containerUUID string) (models.FitResult, error) {
	result := models.FitResult{Fits: true}
	if containerUUID == "" {
		return result, nil
	}
	c, err := s.store.GetContainerByUUID(ctx, containerUUID)
	if err != nil {
		return models.FitResult{Fits: true}, fmt.Errorf("get container: %w", err)
	}
	if c.Ignored || !hasCompleteDims(book) {
		return result, nil
	}

	count, reserved, err := s.containerOccupancy(ctx, containerUUID, book.BookUUID)
	if err != nil {
		return models.FitResult{Fits: true}, err
	}

	threshold := s.thresholdPct(ctx)
	fits, reasons, _ := s.assessFit(c, book, reserved, threshold)

	effW := c.EffectiveWidthMM()
	avail := effW - (reserved + book.SpineDepth)
	if avail < 0 {
		avail = 0
	}

	return models.FitResult{
		Checked: true,
		Fits:    fits,
		Reasons: reasons,
		Usage: models.ContainerUsage{
			BookCount:        count,
			UsedWidthMM:      reserved,
			AvailableWidthMM: avail,
			EffectiveWidthMM: effW,
		},
	}, nil
}

// labelNumber extracts the trailing numeric part of a display label ("B-12" -> 12)
// for stable ordering; labels without a numeric part sort first.
func labelNumber(label string) int {
	trimmed := strings.TrimSpace(label)
	for i := len(trimmed) - 1; i >= 0; i-- {
		if trimmed[i] == '-' || trimmed[i] == ' ' {
			n, _ := strconv.Atoi(trimmed[i+1:])
			return n
		}
	}
	return 0
}

// SuggestLocations returns ranked alternative containers for a book's dimensions.
// It prefers containers in the same shelf as the current one (by label number,
// skipping the current container), then the remaining shelves in "A-1" order. Only
// containers that actually fit are returned; each carries tight-clearance flags so
// the UI can decide whether to surface a second, safer option. When nothing fits,
// Suggestions is empty and AnyFitFound is false.
func (s *FitService) SuggestLocations(ctx context.Context, book *models.Book, currentContainerUUID string, limit int) (models.FitSuggestionResponse, error) {
	if limit <= 0 {
		limit = 8
	}
	threshold := s.thresholdPct(ctx)

	containers, err := s.store.ListContainers(ctx)
	if err != nil {
		return models.FitSuggestionResponse{}, fmt.Errorf("list containers: %w", err)
	}
	shelves, err := s.store.ListShelves(ctx)
	if err != nil {
		return models.FitSuggestionResponse{}, fmt.Errorf("list shelves: %w", err)
	}
	letter := make(map[string]string, len(shelves))
	for i := range shelves {
		if !shelves[i].Ignored {
			letter[shelves[i].ShelfUUID] = shelves[i].Letter
		}
	}

	homeShelf := ""
	if currentContainerUUID != "" {
		if c, err := s.store.GetContainerByUUID(ctx, currentContainerUUID); err == nil {
			homeShelf = c.BelongsToShelf
		}
	}

	occ, err := s.occupancyByContainer(ctx, book.BookUUID)
	if err != nil {
		return models.FitSuggestionResponse{}, err
	}

	type candidate struct {
		c   *models.Container
		num int
	}
	var same, other []candidate
	for i := range containers {
		c := &containers[i]
		if c.Ignored || (currentContainerUUID != "" && c.ContainerUUID == currentContainerUUID) {
			continue
		}
		num := labelNumber(c.DisplayLabel)
		if homeShelf != "" && c.BelongsToShelf == homeShelf {
			same = append(same, candidate{c, num})
		} else {
			other = append(other, candidate{c, num})
		}
	}
	byLabel := func(cs []candidate) {
		sort.SliceStable(cs, func(i, j int) bool {
			li, lj := letter[cs[i].c.BelongsToShelf], letter[cs[j].c.BelongsToShelf]
			if li != lj {
				return li < lj
			}
			return cs[i].num < cs[j].num
		})
	}
	byLabel(same)
	byLabel(other)

	resp := models.FitSuggestionResponse{
		BookUUID:      book.BookUUID,
		ContainerUUID: currentContainerUUID,
		Suggestions:   []models.FitSuggestion{},
	}
	for _, cand := range append(append([]candidate{}, same...), other...) {
		if len(resp.Suggestions) >= limit {
			break
		}
		c := cand.c
		reserved := 0.0
		count := 0
		if u := occ[c.ContainerUUID]; u != nil {
			reserved = u.UsedWidthMM
			count = u.BookCount
		}
		fits, _, t := s.assessFit(c, book, reserved, threshold)
		if !fits {
			continue
		}
		availAfter := c.EffectiveWidthMM() - reserved - book.SpineDepth
		resp.Suggestions = append(resp.Suggestions, models.FitSuggestion{
			ContainerUUID:    c.ContainerUUID,
			DisplayLabel:     c.DisplayLabel,
			ShelfLetter:      letter[c.BelongsToShelf],
			Fits:             true,
			IsCurrent:        c.ContainerUUID == currentContainerUUID,
			IsOccupied:       count > 0,
			AvailableWidthMM: math.Round(nonNeg(availAfter)*10) / 10,
			TightWidth:       t.width,
			TightHeight:      t.height,
			TightDepth:       t.depth,
			Tight:            t.any,
		})
	}
	resp.AnyFitFound = len(resp.Suggestions) > 0
	return resp, nil
}

// removalMode returns the configured overflow removal order, defaulting to
// positional when the setting is absent or invalid.
func (s *FitService) removalMode(ctx context.Context) string {
	mode := models.DefaultOverflowRemovalMode
	if cfg, err := s.store.GetLibraryConfig(ctx); err == nil && cfg != nil {
		switch cfg.OverflowRemovalMode {
		case models.OverflowRemovalModePositional, models.OverflowRemovalModePresentFirst:
			mode = cfg.OverflowRemovalMode
		}
	}
	return mode
}

// isPresent reports whether a book is physically in the library (checked in and not
// missing). Not-present books (missing or checked out) yield first under the
// "present-first" removal order.
func isPresent(b *models.Book) bool {
	return b.IsCheckedIn && !b.IsMissing
}

// AssessShrinkOverflow determines which of a container's resident books no
// longer fit after its effective width/height shrink to newW/newH (mm). It
// returns the overflow set — the books that would be removed (then overridden
// or moved to the Inbox by the caller). Depth is intentionally NOT checked (the
// virtual rect is 2-D; container depth stays physical).
func (s *FitService) AssessShrinkOverflow(ctx context.Context, containerUUID string, newW, newH float64) ([]models.Book, error) {
	books, err := s.store.ListBooks(ctx, database.BookFilter{})
	if err != nil {
		return nil, fmt.Errorf("list books: %w", err)
	}
	residents := make([]models.Book, 0)
	for i := range books {
		if books[i].LastLocation == containerUUID {
			residents = append(residents, books[i])
		}
	}
	if len(residents) == 0 {
		return nil, nil
	}
	// Stack order (oldest -> newest = left -> right); the source of truth for the stack.
	sort.SliceStable(residents, func(i, j int) bool {
		return residents[i].UpdatedAt.Before(residents[j].UpdatedAt)
	})
	return s.overflowFor(residents, newW, newH, s.removalMode(ctx)), nil
}

// ClearStaleFitOverrides re-runs the fit check for a container's flagged
// (FitOverride) residents and clears the flag from any book that fits again — the
// container-scope twin of the move-flow auto-clear. It must run after the
// container's new size is persisted (CheckFit reads the stored container); a
// typical trigger is a re-expansion. Books whose check is skipped (incomplete
// dimensions, ignored container) keep their flag: a skipped check proves nothing.
// Returns the number of flags cleared; callers treat errors as non-fatal (the
// resize is already persisted — the sweep is a convenience, not a source of truth).
func (s *FitService) ClearStaleFitOverrides(ctx context.Context, containerUUID string) (int, error) {
	books, err := s.store.ListBooks(ctx, database.BookFilter{})
	if err != nil {
		return 0, fmt.Errorf("list books: %w", err)
	}
	cleared := 0
	for i := range books {
		b := &books[i]
		if b.LastLocation != containerUUID || !b.FitOverride {
			continue
		}
		res, err := s.CheckFit(ctx, b, containerUUID)
		if err != nil {
			return cleared, fmt.Errorf("re-check %q: %w", b.Title, err)
		}
		if res.Checked && res.Fits {
			if err := s.store.UpdateBookFitOverride(ctx, b.BookUUID, false); err != nil {
				return cleared, fmt.Errorf("clear flag on %q: %w", b.Title, err)
			}
			cleared++
		}
	}
	return cleared, nil
}

// overflowFor is the pure overflow computation (unit-testable): given the residents
// of a container, its new effective width/height, and the removal mode, it returns
// the books that no longer fit.
//
//   - Width is a shared-space pack (Σ spine depth, consistent with CheckFit): books
//     are removed, in the removal order, until the remaining pack fits newW.
//     Undimensioned residents (zero depth) consume no width and are never part
//     of the width overflow set.
//   - Height is a per-book dimension: every book taller than newH overflows, listed
//     last-added-first in the removal order (not tallest-first). No width-style
//     budgeting applies to height.
func (s *FitService) overflowFor(residents []models.Book, newW, newH float64, mode string) []models.Book {
	overflow := make([]models.Book, 0)

	if newW > 0 {
		var total float64
		for i := range residents {
			total += residents[i].SpineDepth
		}
		if total > newW {
			running := total
			for _, b := range s.removalOrder(residents, mode) {
				if running <= newW {
					break
				}
				running -= b.SpineDepth
				// A book with no recorded depth (undimensioned placeholder)
				// consumes zero width, so it cannot cause a width overflow and
				// is never stranded by one — it may still overflow on height
				// below.
				if b.SpineDepth > 0 {
					overflow = append(overflow, b)
				}
			}
		}
	}

	inOverflow := make(map[string]bool, len(overflow))
	for i := range overflow {
		inOverflow[overflow[i].BookUUID] = true
	}
	if newH > 0 {
		var tall []models.Book
		for i := range residents {
			if residents[i].SpineLength > newH && !inOverflow[residents[i].BookUUID] {
				tall = append(tall, residents[i])
			}
		}
		// Last-added-first (the removal order, partitioned by the removal mode)
		// rather than tallest-first.
		overflow = append(overflow, s.removalOrder(tall, mode)...)
	}

	return overflow
}

// removalOrder returns the residents in the order they should be removed from the
// container. "positional" is rightmost-first (reverse stack order) regardless of
// state; "present-first" yields not-present books first (rightmost-first among
// themselves), then present books (rightmost-first). The width axis consumes it as
// its removal sequence; the height axis uses it to list the too-tall books
// last-added-first.
func (s *FitService) removalOrder(residents []models.Book, mode string) []models.Book {
	reverse := make([]models.Book, 0, len(residents))
	for i := len(residents) - 1; i >= 0; i-- {
		reverse = append(reverse, residents[i])
	}
	if mode == models.OverflowRemovalModePresentFirst {
		var notPresent, present []models.Book
		for i := range reverse {
			if isPresent(&reverse[i]) {
				present = append(present, reverse[i])
			} else {
				notPresent = append(notPresent, reverse[i])
			}
		}
		return append(notPresent, present...)
	}
	return reverse
}
