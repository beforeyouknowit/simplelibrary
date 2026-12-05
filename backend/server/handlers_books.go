// HTTP handlers for the books domain (list, create, update, delete, search, OpenLibrary).
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"simplelibrary/database"
	"simplelibrary/models"
	"simplelibrary/services"
)

// bookLocationEnrichment is the response-time location context of one
// container, joined with its parent shelf.
type bookLocationEnrichment struct {
	label       string // container display label, e.g. "A-3"
	shelfLetter string // parent shelf letter, e.g. "A"
	shelfDesc   string // parent shelf description, e.g. "Kallax"
}

// enrichBooks populates each book's location context (the container display
// label + the parent shelf's letter and description) and replaces remote
// cover URLs with locally-cached variants when available. Switched-off
// (ignored) containers contribute no label: the book displays as unlocated,
// matching the canvas ghost. The shelf fields feed the search results' "what
// matched" annotation in the UI.
func (s *HTTPServer) enrichBooks(ctx context.Context, books []models.Book) []models.Book {
	if len(books) == 0 {
		return books
	}

	containers, err := s.store.ListContainers(ctx)
	if err != nil {
		log.Printf("enrichBooks: failed to list containers: %v", err)
		return books
	}
	shelves, err := s.store.ListShelves(ctx)
	if err != nil {
		log.Printf("enrichBooks: failed to list shelves: %v", err)
		return books
	}

	shelrByUUID := make(map[string]models.Shelf, len(shelves))
	for _, sh := range shelves {
		shelrByUUID[sh.ShelfUUID] = sh
	}

	uuidToCtx := make(map[string]bookLocationEnrichment, len(containers))
	for _, c := range containers {
		if c.Ignored {
			continue
		}
		enrichment := bookLocationEnrichment{label: c.DisplayLabel}
		if sh, ok := shelrByUUID[c.BelongsToShelf]; ok {
			enrichment.shelfLetter = sh.Letter
			enrichment.shelfDesc = sh.Description
		}
		uuidToCtx[c.ContainerUUID] = enrichment
	}

	// Enrich each book with its location context and cached cover URL
	for i := range books {
		if books[i].LastLocation != "" {
			if ctx, ok := uuidToCtx[books[i].LastLocation]; ok {
				books[i].Location = ctx.label
				books[i].ShelfLetter = ctx.shelfLetter
				books[i].ShelfDescription = ctx.shelfDesc
			}
		}
		s.enrichCoverURL(&books[i])
	}
	return books
}

// resolveLocationLabel finds a container by its display label and returns its UUID.
func (s *HTTPServer) resolveLocationLabel(ctx context.Context, label string) string {
	if label == "" {
		return ""
	}
	containers, err := s.store.ListContainers(ctx)
	if err != nil {
		log.Printf("resolveLocationLabel: failed to list containers: %v", err)
		return ""
	}
	labelUpper := strings.ToUpper(label)
	for _, c := range containers {
		if strings.ToUpper(c.DisplayLabel) == labelUpper && !c.Ignored {
			return c.ContainerUUID
		}
	}
	return ""
}

// validLocationFormat checks if a location string matches the expected format:
// 1-4 letters, hyphen, 1-2 digits. The letter part covers the A-Z / AA-ZZ
// shelf-letter scaffold plus the multi-letter "DEMO" demo shelf
// whose containers are labelled DEMO-1..DEMO-4. The letters must still
// resolve to a real container (resolveLocationLabel), so this widening cannot
// fabricate locations.
var locationRegex = regexp.MustCompile(`^[A-Z]{1,4}-\d{1,2}$`)

func validLocationFormat(label string) bool {
	return locationRegex.MatchString(strings.ToUpper(label))
}

func (s *HTTPServer) handleListBooks(w http.ResponseWriter, r *http.Request) {
	log.Printf("handleListBooks: method=%s path=%s", r.Method, r.URL.Path)
	switch r.Method {
	case http.MethodGet:
		books, err := s.store.ListBooks(r.Context(), database.BookFilter{})
		if err != nil {
			jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
			return
		}
		if books == nil {
			books = []models.Book{}
		}
		books = s.enrichBooks(r.Context(), books)
		jsonResponse(w, 200, APIResponse{Success: true, Data: books})

	case http.MethodPost:
		s.handleCreateBook(w, r)

	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleCreateBook creates a new book directly in the library (bypasses inbox).
func (s *HTTPServer) handleCreateBook(w http.ResponseWriter, r *http.Request) {
	var book models.Book
	if err := json.NewDecoder(r.Body).Decode(&book); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}

	if book.ISBN13 == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "isbn13 is required"})
		return
	}

	// spine_colour is computed server-side from the cover; ignore any client value.
	book.SpineColour = ""

	// Check for duplicates before creating. The stored field may hold a 13-digit
	// ISBN or an ISBN-10 (the override path), so the check compares canonical
	// forms and also the raw value to catch either stored form.
	if dup, ok := s.bookUsingISBN(r.Context(), "", book.ISBN13); ok {
		jsonResponse(w, 409, APIResponse{Success: false, Error: fmt.Sprintf("book with ISBN %s already exists", book.ISBN13), Data: dup})
		return
	}

	book.IsCheckedIn = true // New books start checked in by default
	if err := s.store.CreateBook(r.Context(), &book); err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}

	// Broadcast updated stats to all connected clients
	if s.wsServer != nil {
		s.wsServer.broadcastStats()
	}

	jsonResponse(w, 201, APIResponse{Success: true, Data: book})
}

// handleUpdateBook updates an existing book's metadata.
func (s *HTTPServer) handleUpdateBook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		models.Book
		// ForceFitOverride signals the user has explicitly chosen to store the book
		// in a container it does not fit (the "Override" button). It is request-scoped
		// and distinct from the persisted FitOverride flag.
		ForceFitOverride bool `json:"force_fit_override"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		log.Printf("handleUpdateBook: invalid JSON: %v", err)
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}

	book := req.Book
	log.Printf("handleUpdateBook: received update for book_uuid=%s, isbn13=%s", book.BookUUID, book.ISBN13)

	// spine_colour is computed server-side from the cover; ignore any client value.
	book.SpineColour = ""

	if book.BookUUID == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "book_uuid is required"})
		return
	}

	existing, err := s.store.GetBookByUUID(r.Context(), book.BookUUID)
	if err != nil {
		log.Printf("handleUpdateBook: book not found: %v", err)
		jsonResponse(w, 404, APIResponse{Success: false, Error: "book not found"})
		return
	}

	// Preserve existing cover_url from DB if not explicitly sent in payload.
	// This prevents the frontend from overwriting a valid cover_url with empty string
	// when it sends undefined (which Go deserializes as "").
	if book.CoverURL == "" && existing.CoverURL != "" {
		book.CoverURL = existing.CoverURL
		log.Printf("handleUpdateBook: preserved existing cover_url=%q", book.CoverURL)
	}

	// Duplicate-ISBN guard: when the ISBN actually changes, reject it if another
	// book already uses that ISBN (409 + that book, so the UI can offer to open
	// the existing copy). The stored field may hold a 13-digit ISBN or an
	// ISBN-10, so the check compares canonical forms and skips when the ISBN is
	// unchanged.
	if book.ISBN13 != "" && normalizeISBN(book.ISBN13) != normalizeISBN(existing.ISBN13) {
		if dup, ok := s.bookUsingISBN(r.Context(), book.BookUUID, book.ISBN13); ok {
			log.Printf("handleUpdateBook: duplicate ISBN collision (%s -> %s)", existing.ISBN13, book.ISBN13)
			jsonResponse(w, 409, APIResponse{Success: false,
				Error: "Another book in your library already uses this ISBN",
				Data:  dup})
			return
		}
	}

	// A book already at an ignored container stays put (the ignore action
	// handled its books); only a DELIBERATE new target at an ignored
	// container is rejected (an ignored container is untargetable).
	if book.LastLocation != "" && book.LastLocation != existing.LastLocation {
		if c, err := s.store.GetContainerByUUID(r.Context(), book.LastLocation); err == nil && c.Ignored {
			jsonResponse(w, 409, APIResponse{Success: false,
				Error: "That container is currently unavailable (turned off)"})
			return
		}
	}

	// Validate location format if provided: 1-4 uppercase letters, hyphen, 1-2 digits
	if book.Location != "" {
		if !validLocationFormat(book.Location) {
			log.Printf("handleUpdateBook: invalid location format %q", book.Location)
			jsonResponse(w, 400, APIResponse{Success: false, Error: "Invalid location format. Use format like A-3 or AB-42."})
			return
		}
		// Resolve display label to container UUID
		uuid := s.resolveLocationLabel(r.Context(), book.Location)
		if uuid == "" {
			log.Printf("handleUpdateBook: location label %q not found in containers", book.Location)
			jsonResponse(w, 400, APIResponse{Success: false, Error: "Location not found. Ensure the container exists and is active."})
			return
		}
		book.LastLocation = uuid
		log.Printf("handleUpdateBook: resolved location %q to container UUID %s", book.Location, uuid)
	}

	// Fit-check: when the book's dimensions or its target container changed, ensure
	// it still physically fits. A book that no longer fits is blocked (409) with
	// ranked suggestions unless the client explicitly requested an override.
	if resp, block := s.applyFitCheck(r.Context(), existing, &book, req.ForceFitOverride); block {
		jsonResponse(w, 409, APIResponse{Success: false,
			Error: "The book does not fit in the selected container", Data: resp})
		return
	}

	if err := s.store.UpdateBook(r.Context(), &book); err != nil {
		log.Printf("handleUpdateBook: UpdateBook failed: %v", err)
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}

	log.Printf("handleUpdateBook: book updated successfully")

	// Re-fetch the saved book: server-managed fields (e.g. spine_colour) are
	// not part of the client payload and should come back from the database.
	if refreshed, err := s.store.GetBookByUUID(r.Context(), book.BookUUID); err == nil {
		book = *refreshed
	}

	// Enrich the returned book with location display label
	enriched := s.enrichBooks(r.Context(), []models.Book{book})
	if len(enriched) > 0 {
		book = enriched[0]
	}

	// Broadcast updated stats to all connected clients
	if s.wsServer != nil {
		s.wsServer.broadcastStats()
	}

	jsonResponse(w, 200, APIResponse{Success: true, Data: book})
}

// dimsChanged reports whether the book's physical dimensions or target container
// differ from the stored baseline. The fit-check only re-runs when one of these
// changes, so editing a title/authors/cover never triggers a spurious overflow
// warning.
func dimsChanged(existing, incoming *models.Book) bool {
	return existing.SpineLength != incoming.SpineLength ||
		existing.SpineWidth != incoming.SpineWidth ||
		existing.SpineDepth != incoming.SpineDepth ||
		existing.LastLocation != incoming.LastLocation
}

// assessMoveFit runs the backend fit-check for a book against a target
// container, mutating the book's FitOverride flag exactly as a location save
// would. It returns (resp, true) when the book does not fit and no override
// was requested (the caller reports resp's ranked suggestions), otherwise
// (nil, false). Shared by the single-book update (applyFitCheck) and the
// batch move (handleMoveBooks) so both paths block/flag identically.
func (s *HTTPServer) assessMoveFit(ctx context.Context, existing, incoming *models.Book, forceOverride bool) (*models.FitSuggestionResponse, bool) {
	res, err := s.fitSvc.CheckFit(ctx, incoming, incoming.LastLocation)
	if err != nil {
		// Non-fatal: a fit-check failure must never block a legitimate save.
		log.Printf("assessMoveFit: CheckFit error: %v", err)
		return nil, false
	}
	if !res.Checked {
		return nil, false // skipped: incomplete dims / no target container
	}
	if res.Fits {
		incoming.FitOverride = false // auto-clear: it now fits, so the override is moot
		return nil, false
	}
	if forceOverride {
		incoming.FitOverride = true
		return nil, false
	}
	resp, err := s.fitSvc.SuggestLocations(ctx, incoming, incoming.LastLocation, 8)
	if err != nil {
		log.Printf("assessMoveFit: SuggestLocations error: %v", err)
	}
	resp.FitsCurrent = false
	resp.Reasons = res.Reasons
	resp.Usage = &res.Usage
	s.annotateSuggestionLED(resp.Suggestions)
	return &resp, true
}

// applyFitCheck runs the backend fit-check for the updated book against its target
// container and keeps book.FitOverride in sync. It returns (resp, true) when the
// book no longer fits and the client did not request an override — the caller should
// return a 409 carrying resp (ranked suggestions). Otherwise it returns
// (nil, false) so the save proceeds. A book that fits in its (new) container clears
// any stale override flag.
func (s *HTTPServer) applyFitCheck(ctx context.Context, existing, incoming *models.Book, forceOverride bool) (*models.FitSuggestionResponse, bool) {
	if !dimsChanged(existing, incoming) {
		return nil, false
	}
	return s.assessMoveFit(ctx, existing, incoming, forceOverride)
}

// fitMoveFailure is one book the batch move could not place: it does not fit
// the destination (and the client did not force an override). Suggestion is
// the standard fit-suggestion response (ranked alternatives) the UI renders
// with its FitSuggestionPanel.
type fitMoveFailure struct {
	BookUUID   string                        `json:"book_uuid"`
	Title      string                        `json:"title,omitempty"`
	Suggestion *models.FitSuggestionResponse `json:"suggestion"`
}

// handleMoveBooks batch-moves books to a destination container —
// the ignore decision modal's [Move them…] path. Each book runs the SAME
// per-book logic as a single location save (dims + fit check + override), so
// the two paths can never diverge. Missing books are skipped SILENTLY (never
// an error): the user's call — ghosts are not physically at their recorded
// location, and they route to the Inbox at their next check-in. Books that
// fit are stored (NeedsPlacement cleared — the move is the placement
// confirmation, same as Store This Book). No batch-size bound.
func (s *HTTPServer) handleMoveBooks(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		Destination string   `json:"destination_container"`
		BookUUIDs   []string `json:"book_uuids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}
	if req.Destination == "" || len(req.BookUUIDs) == 0 {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "destination_container and book_uuids are required"})
		return
	}

	dest, err := s.store.GetContainerByUUID(r.Context(), req.Destination)
	if err != nil {
		jsonResponse(w, 404, APIResponse{Success: false, Error: "destination container not found"})
		return
	}
	if dest.Ignored {
		jsonResponse(w, 409, APIResponse{Success: false, Error: "The destination container is currently unavailable (turned off)"})
		return
	}

	moved := make([]string, 0, len(req.BookUUIDs))
	fitFailures := []fitMoveFailure{}
	skippedMissing := []string{}
	for _, bookUUID := range req.BookUUIDs {
		if bookUUID == "" {
			continue
		}
		book, err := s.store.GetBookByUUID(r.Context(), bookUUID)
		if err != nil {
			continue // unknown books are skipped, not an error (same as the 404-free batch)
		}
		if book.IsMissing {
			skippedMissing = append(skippedMissing, book.BookUUID)
			continue
		}
		existing := *book
		book.LastLocation = dest.ContainerUUID
		if resp, block := s.assessMoveFit(r.Context(), &existing, book, false); block {
			fitFailures = append(fitFailures, fitMoveFailure{
				BookUUID: book.BookUUID, Title: book.Title, Suggestion: resp,
			})
			continue
		}
		book.NeedsPlacement = false // physically stored — the move confirms it
		if err := s.store.UpdateBook(r.Context(), book); err != nil {
			log.Printf("handleMoveBooks: update %s: %v", book.Title, err)
			continue
		}
		moved = append(moved, book.BookUUID)
	}

	if s.wsServer != nil {
		s.wsServer.broadcastStats()
	}
	log.Printf("handleMoveBooks: %d moved, %d fit-failed, %d missing-skipped (to %s)",
		len(moved), len(fitFailures), len(skippedMissing), dest.DisplayLabel)

	jsonResponse(w, 200, APIResponse{Success: true, Data: map[string]any{
		"moved":           moved,
		"fit_failures":    fitFailures,
		"skipped_missing": skippedMissing,
	}})
}

// handleUnshelveBooks batch-clears books' locations — the ignore decision
// modal's [Defer to Inbox] path. Each book stays checked in, loses its
// location pointer, and is flagged NeedsPlacement so it surfaces in the
// Inbox awaiting a new home. Missing books are skipped SILENTLY (they are
// already in the Inbox); books that are not checked in are skipped too (a
// checked-out book's stale location is not a "placement" to defer). No fit
// check: the destination is the Inbox, not a container. No batch-size bound.
func (s *HTTPServer) handleUnshelveBooks(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		BookUUIDs []string `json:"book_uuids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}
	if len(req.BookUUIDs) == 0 {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "book_uuids is required"})
		return
	}

	unshelved := make([]string, 0, len(req.BookUUIDs))
	skippedMissing := []string{}
	skippedCheckedOut := []string{}
	for _, bookUUID := range req.BookUUIDs {
		if bookUUID == "" {
			continue
		}
		book, err := s.store.GetBookByUUID(r.Context(), bookUUID)
		if err != nil {
			continue // unknown books are skipped, not an error (same as the move batch)
		}
		if book.IsMissing {
			skippedMissing = append(skippedMissing, book.BookUUID)
			continue
		}
		if !book.IsCheckedIn {
			skippedCheckedOut = append(skippedCheckedOut, book.BookUUID)
			continue
		}
		book.LastLocation = ""
		book.NeedsPlacement = true // awaiting a new home — surfaces in the Inbox
		if err := s.store.UpdateBook(r.Context(), book); err != nil {
			log.Printf("handleUnshelveBooks: update %s: %v", book.Title, err)
			continue
		}
		unshelved = append(unshelved, book.BookUUID)
	}

	if s.wsServer != nil {
		s.wsServer.broadcastStats()
	}
	log.Printf("handleUnshelveBooks: %d unshelved, %d missing-skipped, %d checked-out-skipped",
		len(unshelved), len(skippedMissing), len(skippedCheckedOut))

	jsonResponse(w, 200, APIResponse{Success: true, Data: map[string]any{
		"unshelved":              unshelved,
		"skipped_missing":        skippedMissing,
		"skipped_not_checked_in": skippedCheckedOut,
	}})
}

// handleToggleMissing flips a book's missing flag. It is a lightweight, dedicated
// operation: it must not touch updated_at (which drives stack ordering) or the
// spine/colour pipeline, so it uses UpdateBookMissing rather than a full update.
func (s *HTTPServer) handleToggleMissing(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		BookUUID  string `json:"book_uuid"`
		IsMissing *bool  `json:"is_missing"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}
	if req.BookUUID == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "book_uuid is required"})
		return
	}

	isMissing := false
	if req.IsMissing != nil {
		isMissing = *req.IsMissing
	}

	if err := s.store.UpdateBookMissing(r.Context(), req.BookUUID, isMissing); err != nil {
		log.Printf("handleToggleMissing: failed for %s: %v", req.BookUUID, err)
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}

	// Reflect the change on all connected clients (canvas spines, stats).
	if s.wsServer != nil {
		s.wsServer.broadcastStats()
	}

	jsonResponse(w, 200, APIResponse{Success: true, Data: map[string]any{
		"book_uuid":  req.BookUUID,
		"is_missing": isMissing,
	}})
}

// handleResolveMissing resolves a missing book from the Inbox ("It's back" flow):
//   - "return": the book is confirmed physically back; IsMissing is cleared and
//     it keeps its location (flag-only write; stack order preserved).
//   - "decide-later": the book is no longer missing and its last location is
//     cleared, so it appears in the Inbox for the "Store This Book" placement
//     flow.
func (s *HTTPServer) handleResolveMissing(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		BookUUID   string `json:"book_uuid"`
		Resolution string `json:"resolution"` // "return" | "decide-later"
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}
	if req.BookUUID == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "book_uuid is required"})
		return
	}
	if req.Resolution != "return" && req.Resolution != "decide-later" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: `resolution must be "return" or "decide-later"`})
		return
	}

	ctx := r.Context()

	book, err := s.store.GetBookByUUID(ctx, req.BookUUID)
	if err != nil {
		jsonResponse(w, 404, APIResponse{Success: false, Error: "book not found"})
		return
	}

	if !book.IsMissing {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "book is not marked missing"})
		return
	}

	switch req.Resolution {
	case "return":
		// Flag-only write: the book's slot (and stack order) is unchanged.
		if err := s.store.UpdateBookMissing(ctx, book.BookUUID, false); err != nil {
			log.Printf("handleResolveMissing: return failed for %s: %v", book.BookUUID, err)
			jsonResponse(w, 500, APIResponse{Success: false, Error: "failed to resolve the book"})
			return
		}
	default: // decide-later
		book.IsMissing = false
		book.LastLocation = ""
		// A returned book still needs a physical home: keep the placement flag so
		// it reads as "Needs shelving" in the Inbox rather than a brand-new "New"
		// book (the two were otherwise field-identical).
		book.NeedsPlacement = true
		if err := s.store.UpdateBook(ctx, book); err != nil {
			log.Printf("handleResolveMissing: decide-later failed for %s: %v", book.BookUUID, err)
			jsonResponse(w, 500, APIResponse{Success: false, Error: "failed to resolve the book"})
			return
		}
	}

	if refreshed, err := s.store.GetBookByUUID(ctx, book.BookUUID); err == nil {
		book = refreshed
	}
	enriched := s.enrichBooks(ctx, []models.Book{*book})

	if s.wsServer != nil {
		s.wsServer.broadcastStats()
	}

	jsonResponse(w, 200, APIResponse{Success: true, Data: enriched[0]})
}

// handleDeleteBook permanently removes a book from the library.
func (s *HTTPServer) handleDeleteBook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		BookUUID string `json:"book_uuid"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}

	if req.BookUUID == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "book_uuid is required"})
		return
	}

	// Get the book first to retrieve ISBN for cover deletion
	book, err := s.store.GetBookByUUID(r.Context(), req.BookUUID)
	if err != nil {
		jsonResponse(w, 404, APIResponse{Success: false, Error: "book not found"})
		return
	}

	if err := s.store.DeleteBook(r.Context(), req.BookUUID); err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}

	// Delete cached cover images if they exist
	if s.coverCache != nil && book.ISBN13 != "" {
		_ = s.coverCache.DeleteCover(book.ISBN13)
	}

	// Broadcast updated stats to all connected clients
	if s.wsServer != nil {
		s.wsServer.broadcastStats()
	}

	jsonResponse(w, 200, APIResponse{Success: true})
}

// handleOpenLibrarySearch queries OpenLibrary for book metadata by ISBN-13.
// Automatically caches cover images locally if the cache is enabled.
func (s *HTTPServer) handleOpenLibrarySearch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	isbn13 := r.URL.Query().Get("isbn")
	if isbn13 == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "missing 'isbn' query parameter"})
		return
	}

	log.Printf("OpenLibrary search requested for ISBN: %s", isbn13)

	olClient := services.NewOpenLibraryClient()
	data, err := olClient.GetBookByISBN(isbn13)
	if err != nil {
		log.Printf("OpenLibrary search failed for ISBN %s: %v", isbn13, err)
		jsonResponse(w, 404, APIResponse{Success: false, Error: fmt.Sprintf("no data found for ISBN %s", isbn13)})
		return
	}

	// Determine the cover URL — either from search results or via covers API
	if data.CoverURL == "" {
		if coverURL, err := olClient.GetCoverURL(isbn13); err == nil {
			data.CoverURL = coverURL
		} else {
			log.Printf("OpenLibrary no cover for %s: %v", isbn13, err)
		}
	}

	// If we have a cover URL and caching is enabled, download and cache it locally.
	// The cached version will be served from /covers/ instead of the remote URL.
	if data.CoverURL != "" && s.coverCache != nil && s.coverCache.IsEnabled() {
		// Check if already cached
		if cachedURL := s.coverCache.GetCachedURL(isbn13, "M"); cachedURL != "" {
			data.CoverURL = cachedURL
			log.Printf("Cover already cached for %s: %s", isbn13, cachedURL)
		} else {
			// Download and cache the large variant, generate S/M variants
			if localURL, err := s.coverCache.CacheCover(isbn13, data.CoverURL); err == nil {
				data.CoverURL = localURL
				log.Printf("Cover cached for %s: %s", isbn13, localURL)
			} else {
				log.Printf("Failed to cache cover for %s: %v", isbn13, err)
			}
		}
	} else if data.CoverURL != "" {
		log.Printf("OpenLibrary cover URL for %s: %s", isbn13, data.CoverURL)
	}

	log.Printf("OpenLibrary result for %s: title=%q, authors=%q, publisher=%q, pages=%d, cover=%q",
		isbn13, data.Title, data.Authors, data.Publisher, data.Pages, data.CoverURL)

	jsonResponse(w, 200, APIResponse{Success: true, Data: data})
}

// handleSearchBooks serves the shared book search (GET /api/books/search).
// ?q is the query (required); ?limit is an optional response cap (defaults
// to the database layer's default, hard-capped at its maximum). The query
// is a plain keyword search: every whitespace token must match at least one
// of title, authors, publisher, release year, ISBN, container label, or
// shelf letter/description (see the database layer for the exact rules), so
// an ISBN typed or scanned by the user runs the same search as any keyword.
func (s *HTTPServer) handleSearchBooks(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	query := r.URL.Query().Get("q")
	if strings.TrimSpace(query) == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "missing query parameter 'q'"})
		return
	}

	limit := 0 // 0 = the layer default
	if limitParam := r.URL.Query().Get("limit"); limitParam != "" {
		n, err := strconv.Atoi(limitParam)
		if err != nil || n < 0 {
			jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid 'limit' parameter"})
			return
		}
		limit = n
	}

	books, err := s.store.SearchBooks(r.Context(), database.NewSearchQuery(query, limit))
	if err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}

	if books == nil {
		books = []models.Book{}
	}

	books = s.enrichBooks(r.Context(), books)
	jsonResponse(w, 200, APIResponse{Success: true, Data: books})
}

func (s *HTTPServer) handleScanISBN(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		ISBN13 string `json:"isbn13"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}

	book, err := s.bookSvc.ScanISBN(r.Context(), req.ISBN13)
	if err != nil {
		if errors.Is(err, services.ErrBookNotFound) {
			jsonResponse(w, 404, APIResponse{Success: false, Error: "Book not found in your library."})
			return
		}
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}

	// Enrich cover URL with cached variant
	s.enrichCoverURL(book)
	jsonResponse(w, 200, APIResponse{Success: true, Data: book})
}
