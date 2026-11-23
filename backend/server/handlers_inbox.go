// HTTP handlers for the awaiting-attention inbox (GET /api/inbox/awaiting).
package server

import (
	"net/http"

	"simplelibrary/database"
	"simplelibrary/models"
)

// handleListInboxAwaiting handles GET /api/inbox/awaiting: the books the Inbox
// page shows — books that need the user's attention: no container location
// (LastLocation empty), marked missing, or checked-in and awaiting shelving
// (NeedsPlacement). Books that are simply checked out (home known, physically
// elsewhere, not awaiting) do NOT appear. Backs the Books-style Inbox table.
func (s *HTTPServer) handleListInboxAwaiting(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	books, err := s.store.ListBooks(r.Context(), database.BookFilter{})
	if err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: "failed to list books"})
		return
	}

	awaiting := make([]models.Book, 0)
	for i := range books {
		if books[i].LastLocation == "" || books[i].IsMissing || books[i].NeedsPlacement {
			awaiting = append(awaiting, books[i])
		}
	}

	awaiting = s.enrichBooks(r.Context(), awaiting)

	jsonResponse(w, 200, APIResponse{Success: true, Data: awaiting})
}
