// HTTP handlers for circulation (check-out, location suggestions, check-in).
package server

import (
	"encoding/json"
	"log"
	"net/http"
	"strconv"

	"simplelibrary/models"
)

// handleCheckOutBook marks a book as checked out (is_checked_in = false).
func (s *HTTPServer) handleCheckOutBook(w http.ResponseWriter, r *http.Request) {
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

	book, err := s.store.GetBookByUUID(r.Context(), req.BookUUID)
	if err != nil {
		jsonResponse(w, 404, APIResponse{Success: false, Error: "book not found"})
		return
	}

	if !book.IsCheckedIn {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "book is already checked out"})
		return
	}

	book.IsCheckedIn = false
	book.NeedsPlacement = false // no longer checked in, so it is not "awaiting shelving"
	if err := s.store.UpdateBook(r.Context(), book); err != nil {
		log.Printf("handleCheckOutBook: failed to update book %s: %v", req.BookUUID, err)
		jsonResponse(w, 500, APIResponse{Success: false, Error: "failed to check out book"})
		return
	}

	log.Printf("Book checked out: %s (%s)", book.Title, req.BookUUID)

	// Broadcast updated stats
	if s.wsServer != nil {
		s.wsServer.broadcastStats()
	}

	jsonResponse(w, 200, APIResponse{Success: true, Data: book})
}

// handleSuggestLocation returns ranked alternative containers for a book, delegating
// to the fit engine. It accepts optional book_uuid / last_location so the engine can
// use the book's stored dimensions and prefer the book's own shelf. The 200 body's
// Data is the full FitSuggestionResponse wrapper (data.suggestions ranked array +
// any_fit_found) — the same shape the 409 fit-block bodies carry, so clients read
// res.data.suggestions on both paths. (Earlier builds returned the bare suggestions
// array; the frontend accepts both shapes for compatibility.)
func (s *HTTPServer) handleSuggestLocation(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		BookUUID     string  `json:"book_uuid"`
		LastLocation string  `json:"last_location"`
		SpineLength  float64 `json:"spine_length"` // mm (book height on shelf)
		SpineWidth   float64 `json:"spine_width"`  // mm (book width on shelf)
		SpineDepth   float64 `json:"spine_depth"`  // mm (book depth from shelf)
	}

	if r.Method == http.MethodPost {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
			return
		}
	} else {
		q := r.URL.Query()
		req.SpineLength = parseDim(q.Get("spine_length"))
		req.SpineWidth = parseDim(q.Get("spine_width"))
		req.SpineDepth = parseDim(q.Get("spine_depth"))
		req.BookUUID = q.Get("book_uuid")
		req.LastLocation = q.Get("last_location")
	}

	book := &models.Book{
		BookUUID:     req.BookUUID,
		LastLocation: req.LastLocation,
		SpineLength:  req.SpineLength,
		SpineWidth:   req.SpineWidth,
		SpineDepth:   req.SpineDepth,
	}

	// Prefer the stored dimensions when the caller identified a concrete book but
	// omitted (or zeroed) the physical values.
	if req.BookUUID != "" {
		if stored, err := s.store.GetBookByUUID(r.Context(), req.BookUUID); err == nil {
			if book.SpineLength <= 0 {
				book.SpineLength = stored.SpineLength
			}
			if book.SpineWidth <= 0 {
				book.SpineWidth = stored.SpineWidth
			}
			if book.SpineDepth <= 0 {
				book.SpineDepth = stored.SpineDepth
			}
			if book.LastLocation == "" {
				book.LastLocation = stored.LastLocation
			}
		}
	}

	// A book with incomplete dimensions passes the fit check against EVERY
	// container (unknown axes are skipped by the engine), so the normal 8-item
	// cap would hide most of the library — list them all (bounded for sanity).
	limit := 8
	if book.SpineLength <= 0 || book.SpineWidth <= 0 || book.SpineDepth <= 0 {
		limit = 10_000
	}

	resp, err := s.fitSvc.SuggestLocations(r.Context(), book, req.LastLocation, limit)
	if err != nil {
		log.Printf("handleSuggestLocation: %v", err)
		jsonResponse(w, 500, APIResponse{Success: false, Error: "failed to compute suggestions"})
		return
	}

	s.annotateSuggestionLED(resp.Suggestions)

	jsonResponse(w, 200, APIResponse{Success: true, Data: resp})
}

// annotateSuggestionLED marks each suggestion with whether an LED strip is
// mapped to its container, so the UI can show which candidates are physically
// mappable (and will light up in the held-highlight flow).
func (s *HTTPServer) annotateSuggestionLED(suggestions []models.FitSuggestion) {
	if s.wled == nil || len(suggestions) == 0 {
		return
	}
	for i := range suggestions {
		suggestions[i].LedMapped = s.wled.HasLEDMapping(suggestions[i].ContainerUUID)
	}
}

// parseDim parses a millimetre dimension string, returning 0 for empty or invalid
// input (a missing dimension is treated as "unknown" and skipped by the fit engine).
func parseDim(s string) float64 {
	f, _ := strconv.ParseFloat(s, 64)
	return f
}

// handleCheckInBook marks a book as checked in and optionally assigns a location.
func (s *HTTPServer) handleCheckInBook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		BookUUID    string `json:"book_uuid"`
		Location    string `json:"location,omitempty"` // ContainerUUID
		FitOverride bool   `json:"fit_override"`       // user chose to check in regardless of fit
		// ClearLocation: check the book in but drop its home pointer (the Check
		// In page's fit-blocked fallback — the book is present, its home no
		// longer holds it, so it lands in the Inbox for the placement flow).
		ClearLocation bool `json:"clear_location"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}

	if req.BookUUID == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "book_uuid is required"})
		return
	}

	book, err := s.store.GetBookByUUID(r.Context(), req.BookUUID)
	if err != nil {
		jsonResponse(w, 404, APIResponse{Success: false, Error: "book not found"})
		return
	}

	if book.IsCheckedIn {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "book is already checked in"})
		return
	}

	existing := *book // snapshot of the pre-check-in state (checked out, old slot)
	book.IsCheckedIn = true
	// Checked in: surface the book in the Inbox until the user confirms it is
	// physically shelved ("Store This Book"). LastLocation keeps the home
	// pointer — unless the client explicitly asked to clear it (the fit-blocked
	// fallback above; the stale fit-override is cleared too, matching the
	// overflow-to-Inbox semantics).
	book.NeedsPlacement = true
	if req.ClearLocation {
		book.LastLocation = ""
		book.FitOverride = false
	} else if req.Location != "" {
		book.LastLocation = req.Location
	}

	// Fit-check the chosen location. A book returning to a container that no longer
	// fits is blocked (409) with ranked suggestions unless the client explicitly
	// requested an override; a book that fits clears any stale override flag.
	if resp, block := s.applyFitCheck(r.Context(), &existing, book, req.FitOverride); block {
		jsonResponse(w, 409, APIResponse{Success: false,
			Error: "The book does not fit in the selected container", Data: resp})
		return
	}

	if err := s.store.UpdateBook(r.Context(), book); err != nil {
		log.Printf("handleCheckInBook: failed to update book %s: %v", req.BookUUID, err)
		jsonResponse(w, 500, APIResponse{Success: false, Error: "failed to check in book"})
		return
	}

	log.Printf("Book checked in: %s (%s) -> location=%s", book.Title, req.BookUUID, req.Location)

	// Broadcast updated stats
	if s.wsServer != nil {
		s.wsServer.broadcastStats()
	}

	jsonResponse(w, 200, APIResponse{Success: true, Data: book})
}
