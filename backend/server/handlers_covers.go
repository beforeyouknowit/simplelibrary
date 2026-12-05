// HTTP handlers for the cover image cache and cover URL enrichment.
package server

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"simplelibrary/database"
	"simplelibrary/models"
	"simplelibrary/services"
)

// enrichCoverURL replaces a remote cover URL with the best available local variant.
// Priority: 1) User upload, 2) OL cached M-variant, 3) trigger async OL download.
func (s *HTTPServer) enrichCoverURL(book *models.Book) {
	if s.coverCache == nil || !s.coverCache.IsEnabled() {
		return
	}

	// Keep the computed spine colour consistent with the cover file on disk
	// (backfill when missing, clear when the cover is gone / re-downloading).
	s.syncSpineColour(book)

	// If the cover URL is already local, verify it exists on disk and try to upgrade to M
	if book.CoverURL != "" && strings.HasPrefix(book.CoverURL, "/covers/") {
		// Check if the current local file actually exists on disk
		localPath := filepath.Join(s.coverCache.Cfg.Path, strings.TrimPrefix(book.CoverURL, "/covers/"))
		if _, err := os.Stat(localPath); err != nil {
			// File doesn't exist (e.g., cache was cleared) — clear URL and fall through to rebuild
			log.Printf("enrichCoverURL: %s local file missing (%s), clearing and falling through", book.ISBN13, book.CoverURL)
			book.CoverURL = ""
		} else {
			// File exists — try to upgrade to M variant by checking disk directly
			if book.ISBN13 != "" {
				ext := filepath.Ext(localPath)
				mFile := book.ISBN13 + "-" + "M" + ext
				mPath := filepath.Join(s.coverCache.Cfg.Path, mFile)
				if _, err := os.Stat(mPath); err == nil {
					log.Printf("enrichCoverURL: %s upgrading local %s → /covers/%s", book.ISBN13, book.CoverURL, mFile)
					book.CoverURL = "/covers/" + mFile
				} else {
					log.Printf("enrichCoverURL: %s keeping local %s (M variant not on disk)", book.ISBN13, book.CoverURL)
				}
			}
			log.Printf("enrichCoverURL: %s final=%s", book.ISBN13, book.CoverURL)
			return
		}
	}

	if book.ISBN13 == "" {
		log.Printf("enrichCoverURL: %s has no ISBN, skipping", book.BookUUID)
		return
	}

	log.Printf("enrichCoverURL: %s cover_url=%q (non-local)", book.ISBN13, book.CoverURL)

	// Priority 1: Check for user upload first
	if userURL := s.coverCache.GetUserUploadURL(book.ISBN13); userURL != "" {
		log.Printf("enrichCoverURL: %s → user upload %s", book.ISBN13, userURL)
		book.CoverURL = userURL
		return
	}

	// Priority 2: Check OL cache for M-variant
	if cachedURL := s.coverCache.GetCachedURL(book.ISBN13, "M"); cachedURL != "" {
		log.Printf("enrichCoverURL: %s → cached M %s", book.ISBN13, cachedURL)
		book.CoverURL = cachedURL
		return
	}

	// Priority 3: If there's a remote cover URL, trigger async download
	if book.CoverURL != "" {
		log.Printf("enrichCoverURL: %s keeping remote %s, triggering async cache", book.ISBN13, book.CoverURL)
		go func() {
			if _, err := s.coverCache.CacheCover(book.ISBN13, book.CoverURL); err != nil {
				log.Printf("Cover cache: failed to download for %s: %v", book.ISBN13, err)
			}
		}()
		return
	}

	// Priority 4: No cached variant and no remote URL in DB — construct OpenLibrary URL as fallback
	book.CoverURL = "https://covers.openlibrary.org/b/isbn/" + book.ISBN13 + "-M.jpg"
	log.Printf("enrichCoverURL: %s → OL fallback (DB empty)", book.ISBN13)

	// Trigger async cache download in background
	go func() {
		if _, err := s.coverCache.CacheCover(book.ISBN13, book.CoverURL); err != nil {
			log.Printf("Cover cache: failed to download for %s: %v", book.ISBN13, err)
		}
	}()
}

// syncSpineColour keeps a book's computed spine colour consistent with the
// cover file on disk. It runs on every enrichment pass so any client can
// recover consistent state by simply reloading:
//
// cover file present + colour empty
// -> compute asynchronously and persist
// cover file gone (deleted / cleared / re-downloading) + stale colour
// -> clear synchronously and persist
func (s *HTTPServer) syncSpineColour(book *models.Book) {
	if book == nil || book.ISBN13 == "" {
		return
	}
	if s.coverCache == nil || !s.coverCache.IsEnabled() {
		return
	}

	if s.coverCache.HasCoverFile(book.ISBN13) {
		if book.SpineColour == "" {
			s.recomputeSpineColour(book.ISBN13, book.BookUUID)
		}
		return
	}

	if book.SpineColour != "" {
		book.SpineColour = ""
		if err := s.store.UpdateBookSpineColour(context.Background(), book.BookUUID, ""); err != nil {
			log.Printf("Spine colour: failed to clear stale colour for %s: %v", book.ISBN13, err)
		}
	}
}

// recomputeSpineColour (re)computes the spine colour in the background and
// persists the result. The cover file must exist on disk. Concurrent calls
// for the same ISBN collapse into a single computation (see
// ComputeSpineColourAsync).
func (s *HTTPServer) recomputeSpineColour(isbn13, bookUUID string) {
	if s.coverCache == nil || !s.coverCache.IsEnabled() || isbn13 == "" || bookUUID == "" {
		return
	}
	s.coverCache.ComputeSpineColourAsync(isbn13, func(hex string) {
		if hex == "" {
			return
		}
		if err := s.store.UpdateBookSpineColour(context.Background(), bookUUID, hex); err != nil {
			log.Printf("Spine colour: failed to persist for %s: %v", isbn13, err)
		}
	})
}

// resyncAllSpineColours reconciles every book's spine colour with the cover
// files on disk after a cache clear. It runs sequentially in the background:
// large libraries take a while, but the work is invisible to the client. A
// book whose cover file is gone gets its colour cleared; a book whose
// dominant cover source changed gets it recomputed from the new source.
func (s *HTTPServer) resyncAllSpineColours() {
	if s.coverCache == nil || !s.coverCache.IsEnabled() {
		return
	}
	ctx := context.Background()
	books, err := s.store.ListBooks(ctx, database.BookFilter{})
	if err != nil {
		log.Printf("Spine colour: resync list failed: %v", err)
		return
	}
	for i := range books {
		book := &books[i]
		if book.SpineColour == "" || book.ISBN13 == "" {
			continue
		}
		hex, err := s.coverCache.AverageCoverColour(book.ISBN13)
		if err != nil {
			hex = ""
		}
		if err := s.store.UpdateBookSpineColour(ctx, book.BookUUID, hex); err != nil {
			log.Printf("Spine colour: resync persist failed for %s: %v", book.ISBN13, err)
		}
	}
	log.Printf("Spine colour: resync complete (%d books checked)", len(books))
}

// handleCacheCover triggers caching of a cover image for a specific ISBN.
func (s *HTTPServer) handleCacheCover(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		ISBN13 string `json:"isbn13"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		log.Printf("handleCacheCover: invalid JSON for isbn13=%s: %v", req.ISBN13, err)
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}

	if req.ISBN13 == "" {
		log.Printf("handleCacheCover: isbn13 is empty")
		jsonResponse(w, 400, APIResponse{Success: false, Error: "isbn13 is required"})
		return
	}

	if s.coverCache == nil || !s.coverCache.IsEnabled() {
		log.Printf("handleCacheCover: cache disabled for isbn13=%s", req.ISBN13)
		jsonResponse(w, 400, APIResponse{Success: false, Error: "cover cache is disabled"})
		return
	}

	log.Printf("handleCacheCover: processing isbn13=%s", req.ISBN13)

	// Get the book to find its cover URL
	book, err := s.store.GetBookByISBN13(r.Context(), req.ISBN13)
	if err != nil {
		log.Printf("handleCacheCover: book not found in DB for isbn13=%s", req.ISBN13)
		jsonResponse(w, 404, APIResponse{Success: false, Error: "book not found"})
		return
	}

	log.Printf("handleCacheCover: found book isbn13=%s, cover_url=%q", req.ISBN13, book.CoverURL)

	// If cover_url is already a local path, just ensure variants exist — no download needed
	if strings.HasPrefix(book.CoverURL, "/covers/") {
		log.Printf("handleCacheCover: cover_url already local (%s), ensuring variants", book.CoverURL)
		path, err := s.coverCache.CacheCover(req.ISBN13, book.CoverURL)
		if err != nil {
			log.Printf("handleCacheCover: CacheCover failed for isbn13=%s, url=%s: %v", req.ISBN13, book.CoverURL, err)
			jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
			return
		}
		log.Printf("handleCacheCover: ensured variants for isbn13=%s at %s", req.ISBN13, path)
		s.recomputeSpineColour(req.ISBN13, book.BookUUID)
		jsonResponse(w, 200, APIResponse{Success: true, Data: map[string]string{
			"isbn13":      req.ISBN13,
			"cached_path": path,
		}})
		return
	}

	if book.CoverURL == "" {
		log.Printf("handleCacheCover: cover_url empty, querying OpenLibrary for isbn13=%s", req.ISBN13)
		olClient := services.NewOpenLibraryClient()
		data, err3 := olClient.GetBookByISBN(req.ISBN13)
		if err3 != nil || data.CoverURL == "" {
			log.Printf("handleCacheCover: OpenLibrary returned no cover for isbn13=%s", req.ISBN13)
			jsonResponse(w, 404, APIResponse{Success: false, Error: "no cover URL available"})
			return
		}
		book.CoverURL = data.CoverURL
	}

	path, err := s.coverCache.CacheCover(req.ISBN13, book.CoverURL)
	if err != nil {
		log.Printf("handleCacheCover: CacheCover failed for isbn13=%s, url=%s: %v", req.ISBN13, book.CoverURL, err)
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}

	log.Printf("handleCacheCover: cached isbn13=%s at %s", req.ISBN13, path)
	s.recomputeSpineColour(req.ISBN13, book.BookUUID)
	jsonResponse(w, 200, APIResponse{Success: true, Data: map[string]string{
		"isbn13":      req.ISBN13,
		"cached_path": path,
	}})
}

// handleCoverStats returns cover cache statistics.
func (s *HTTPServer) handleCoverStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if s.coverCache == nil {
		jsonResponse(w, 200, APIResponse{Success: true, Data: map[string]any{
			"enabled": false,
		}})
		return
	}

	stats := s.coverCache.CacheStats()
	jsonResponse(w, 200, APIResponse{Success: true, Data: stats})
}

// handleClearOLCache removes only OpenLibrary cached covers.
func (s *HTTPServer) handleClearOLCache(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if s.coverCache == nil || !s.coverCache.IsEnabled() {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "cover cache is disabled"})
		return
	}

	if err := s.coverCache.ClearOLCache(); err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}

	// Covers were deleted: reconcile every book's spine colour in the
	// background (clear where the cover is gone, recompute where the
	// dominant source changed).
	go s.resyncAllSpineColours()

	jsonResponse(w, 200, APIResponse{Success: true})
}

// handleClearUserUploads removes only user-uploaded covers.
func (s *HTTPServer) handleClearUserUploads(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if s.coverCache == nil || !s.coverCache.IsEnabled() {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "cover cache is disabled"})
		return
	}

	if err := s.coverCache.ClearUserUploads(); err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}

	// User uploads were deleted: reconcile every book's spine colour in the
	// background (clear where the cover is gone, recompute where the
	// dominant source changed).
	go s.resyncAllSpineColours()

	jsonResponse(w, 200, APIResponse{Success: true})
}

// handleDeleteCover removes cached cover images for a specific ISBN.
func (s *HTTPServer) handleDeleteCover(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if s.coverCache == nil || !s.coverCache.IsEnabled() {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "cover cache is disabled"})
		return
	}

	var req struct {
		ISBN13 string `json:"isbn13"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}

	if req.ISBN13 == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "isbn13 is required"})
		return
	}

	if err := s.coverCache.DeleteCover(req.ISBN13); err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}

	jsonResponse(w, 200, APIResponse{Success: true})
}

// handleUploadCover accepts a user-uploaded image and stores it as the cover for an ISBN.
func (s *HTTPServer) handleUploadCover(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if s.coverCache == nil || !s.coverCache.IsEnabled() {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "cover cache is disabled"})
		return
	}

	// Parse multipart form (max 10MB for the image)
	if err := r.ParseMultipartForm(10 << 20); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "file too large (max 10MB)"})
		return
	}

	isbn13 := r.FormValue("isbn13")
	if isbn13 == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "isbn13 form field is required"})
		return
	}

	file, header, err := r.FormFile("cover")
	if err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "cover file is required"})
		return
	}
	defer file.Close() //nolint:errcheck

	// Validate file size (max 10MB)
	if header.Size > 10<<20 {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "file too large (max 10MB)"})
		return
	}

	url, err := s.coverCache.UploadCover(isbn13, file)
	if err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}

	// The upload replaced the cover: clear any stale spine colour
	// synchronously (so the next reload is consistent), then recompute.
	if book, err := s.store.GetBookByISBN13(r.Context(), isbn13); err == nil && book != nil {
		if book.SpineColour != "" {
			if err := s.store.UpdateBookSpineColour(r.Context(), book.BookUUID, ""); err != nil {
				log.Printf("Spine colour: failed to clear after upload for %s: %v", isbn13, err)
			}
		}
		s.recomputeSpineColour(isbn13, book.BookUUID)
	}

	jsonResponse(w, 200, APIResponse{Success: true, Data: map[string]string{"cover_url": url}})
}

// --- Import/Export Handlers ---
