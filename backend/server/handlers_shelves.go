// HTTP handlers for the shelves and containers domain (grid, dimensions, shelf images, canvas positions).
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"simplelibrary/database"
	"simplelibrary/models"
	"simplelibrary/services"
)

// handleShelves handles GET /api/shelves (list all) and DELETE /api/shelves/:uuid
func (s *HTTPServer) handleShelves(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		// Service-layer list: canonical display order (demo shelf first, then
		// the assigned tab_order sequence) — the DB is the source of truth for
		// the shelf-tab sequence across devices.
		shelves, err := s.shelfSvc.ListShelves(r.Context())
		if err != nil {
			jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
			return
		}

		if shelves == nil {
			shelves = []models.Shelf{}
		}

		jsonResponse(w, 200, APIResponse{Success: true, Data: shelves})

	case http.MethodDelete:
		// Extract UUID from path: /api/shelves/<uuid> or /api/shelves/<uuid>/photo
		path := strings.TrimPrefix(r.URL.Path, "/api/shelves/")
		if strings.HasSuffix(path, "/photo") {
			s.handleDeleteShelfPhoto(w, r, strings.TrimSpace(strings.TrimSuffix(path, "/photo")))
			return
		}
		uuid := strings.TrimSpace(path)
		if uuid == "" {
			jsonResponse(w, 400, APIResponse{Success: false, Error: "shelf UUID is required in path"})
			return
		}

		n, err := s.shelfSvc.DeleteShelf(r.Context(), uuid)
		if err != nil {
			jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
			return
		}

		log.Printf("Shelf deleted: %s", uuid)
		if n > 0 {
			log.Printf("Shelf %s: %d book(s) re-homed to the Inbox", uuid, n)
		}
		jsonResponse(w, 200, APIResponse{Success: true, Data: map[string]int{"inbox_books": n}})

	case http.MethodPatch:
		s.handleUpdateShelf(w, r)

	case http.MethodPost:
		// The /api/shelves/ subtree catches /{uuid}/duplicate;
		// any other POST under the subtree is not a route.
		path := strings.TrimPrefix(r.URL.Path, "/api/shelves/")
		if strings.HasSuffix(path, "/duplicate") {
			s.handleDuplicateShelf(w, r, strings.TrimSpace(strings.TrimSuffix(path, "/duplicate")))
			return
		}
		jsonResponse(w, 405, APIResponse{Success: false, Error: "method not allowed"})

	default:
		jsonResponse(w, 405, APIResponse{Success: false, Error: "method not allowed"})
	}
}

// handleDuplicateShelf handles POST /api/shelves/{uuid}/duplicate:
// a one-click hardware copy of the shelf (dims, colour, grid config, and its
// containers with spans / state / adjustments) under the next free letter.
// Books and LED mappings do not follow (the copies get fresh container
// UUIDs); the reference photo does not either.
func (s *HTTPServer) handleDuplicateShelf(w http.ResponseWriter, r *http.Request, shelfUUID string) {
	if shelfUUID == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "shelf UUID is required in path"})
		return
	}

	shelf, containers, err := s.shelfSvc.DuplicateShelf(r.Context(), shelfUUID)
	if err != nil {
		if errors.Is(err, services.ErrShelfNotFound) {
			jsonResponse(w, 404, APIResponse{Success: false, Error: "shelf not found"})
			return
		}
		log.Printf("[DuplicateShelf] failed for %s: %v", shelfUUID, err)
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}

	log.Printf("[DuplicateShelf] shelf %s → letter %s with %d containers", shelfUUID, shelf.Letter, len(containers))
	jsonResponse(w, 201, APIResponse{Success: true, Data: map[string]any{
		"shelf":      shelf,
		"containers": containers,
	}})
}

// handleSuggestShelfLetter handles GET /api/shelves/suggest-letter
func (s *HTTPServer) handleSuggestShelfLetter(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		jsonResponse(w, 405, APIResponse{Success: false, Error: "method not allowed"})
		return
	}

	letter := s.shelfSvc.SuggestShelfLetter(r.Context())
	jsonResponse(w, 200, APIResponse{Success: true, Data: map[string]string{"letter": letter}})
}

// handleCreateShelfGrid handles POST /api/shelves/grid (create shelf + auto-generate containers)
func (s *HTTPServer) handleCreateShelfGrid(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonResponse(w, 405, APIResponse{Success: false, Error: "method not allowed"})
		return
	}

	var req struct {
		Letter          string                          `json:"letter"`
		Description     string                          `json:"description"`
		Width           float64                         `json:"width"`  // overall furniture width (mm)
		Height          float64                         `json:"height"` // overall furniture height (mm)
		Depth           float64                         `json:"depth"`  // overall furniture depth (mm)
		GridRows        int                             `json:"grid_rows"`
		GridColumns     int                             `json:"grid_columns"`
		FillOrder       string                          `json:"fill_order"`      // "reading" or "waterfall"
		ContainerWidth  float64                         `json:"container_width"` // per-container dimensions
		ContainerHeight float64                         `json:"container_height"`
		ContainerDepth  float64                         `json:"container_depth"`
		FillColour      string                          `json:"fill_colour"`    // hex; the shelf body colour on the canvas (optional)
		Spans           []services.ContainerSpanSpec    `json:"spans"`          // the wizard's merged cell regions (optional)
		ContainerDims   []services.ContainerDimOverride `json:"container_dims"` // per-cell sizing overrides (optional)
		IgnoredCells    []services.ContainerIgnoredSpec `json:"ignored_cells"`  // disabled (reserved) compartments (optional)
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		log.Printf("[CreateShelfGrid] JSON decode error: %v", err)
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}

	log.Printf("[CreateShelfGrid] Request: letter=%q desc=%q w=%.0f h=%.0f d=%.0f rows=%d cols=%d fill=%q cw=%.0f ch=%.0f cd=%.0f ignored=%d",
		req.Letter, req.Description, req.Width, req.Height, req.Depth,
		req.GridRows, req.GridColumns, req.FillOrder,
		req.ContainerWidth, req.ContainerHeight, req.ContainerDepth, len(req.IgnoredCells))

	if req.FillOrder == "" {
		req.FillOrder = "reading"
	}

	shelf, containers, err := s.shelfSvc.CreateShelfWithGrid(r.Context(),
		req.Letter, req.Description,
		req.Width, req.Height, req.Depth,
		req.GridRows, req.GridColumns, req.FillOrder,
		req.ContainerWidth, req.ContainerHeight, req.ContainerDepth,
		req.Spans, req.ContainerDims, req.IgnoredCells)

	if err != nil {
		// A malformed grid spec (bad span / dimension override) is a
		// user-input error → 400; anything else is a server fault → 500.
		var specErr *services.GridSpecValidationError
		if errors.As(err, &specErr) {
			jsonResponse(w, 400, APIResponse{Success: false, Error: specErr.Error()})
			return
		}
		log.Printf("[CreateShelfGrid] Service error: %v", err)
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}

	// Optional canvas fill colour — persisted after creation (the service
	// signature predates the field; the store default is #F5F5F5).
	if req.FillColour != "" {
		shelf.FillColour = req.FillColour
		if err := s.store.UpdateShelf(r.Context(), shelf); err != nil {
			log.Printf("[CreateShelfGrid] fill_colour update failed: %v", err)
		}
	}

	log.Printf("[CreateShelfGrid] Success: shelf %s with %d containers", req.Letter, len(containers))

	jsonResponse(w, 201, APIResponse{Success: true, Data: map[string]any{
		"shelf":      shelf,
		"containers": containers,
	}})
}

// handleContainers handles GET /api/containers (list all) and POST /api/containers (update dimensions)
func (s *HTTPServer) handleContainers(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		containers, err := s.store.ListContainers(r.Context())
		if err != nil {
			jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
			return
		}
		if containers == nil {
			containers = []models.Container{}
		}
		// Attach per-container occupancy/usage so every client sees identical space state.
		s.fitSvc.AttachUsage(r.Context(), containers)
		jsonResponse(w, 200, APIResponse{Success: true, Data: containers})

	case http.MethodPost:
		// Update container dimensions or diagonal edge
		var req struct {
			ContainerUUID string  `json:"container_uuid"`
			Width         float64 `json:"width,omitempty"`
			Height        float64 `json:"height,omitempty"`
			Depth         float64 `json:"depth,omitempty"`
			DiagonalEdge  string  `json:"diagonal_edge,omitempty"` // JSON string
		}

		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
			return
		}

		if req.ContainerUUID == "" {
			jsonResponse(w, 400, APIResponse{Success: false, Error: "container_uuid is required"})
			return
		}

		if req.Width != 0 || req.Height != 0 || req.Depth != 0 {
			if err := s.shelfSvc.UpdateContainerDimensions(r.Context(), req.ContainerUUID, req.Width, req.Height, req.Depth); err != nil {
				jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
				return
			}
		}

		if req.DiagonalEdge != "" {
			if err := s.shelfSvc.UpdateContainerDiagonalEdge(r.Context(), req.ContainerUUID, req.DiagonalEdge); err != nil {
				jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
				return
			}
		}

		jsonResponse(w, 200, APIResponse{Success: true})

	default:
		jsonResponse(w, 405, APIResponse{Success: false, Error: "method not allowed"})
	}
}

func (s *HTTPServer) handleListContainers(w http.ResponseWriter, r *http.Request) { //nolint:unused // route not yet registered; kept for the shelves listing endpoint
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	containers, err := s.store.ListContainers(r.Context())
	if err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}

	if containers == nil {
		containers = []models.Container{}
	}

	s.fitSvc.AttachUsage(r.Context(), containers)

	jsonResponse(w, 200, APIResponse{Success: true, Data: containers})
}

// handleBooksByContainer lists books checked in to a specific container.
func (s *HTTPServer) handleBooksByContainer(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	containerUUID := r.URL.Query().Get("container_uuid")
	if containerUUID == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "container_uuid query parameter is required"})
		return
	}

	books, err := s.store.ListBooks(r.Context(), database.BookFilter{CheckedInOnly: true})
	if err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: "failed to list books"})
		return
	}

	// Filter to only books in this container
	var result []models.Book
	for _, b := range books {
		if b.LastLocation == containerUUID {
			result = append(result, b)
		}
	}

	if result == nil {
		result = []models.Book{}
	}

	// Enrich with location labels and cached cover URLs
	result = s.enrichBooks(r.Context(), result)

	jsonResponse(w, 200, APIResponse{Success: true, Data: result})
}

// handleUpdateContainerDimensions updates container physical dimensions and,
// when provided, its description. Description uses a pointer so that a
// deliberate empty string clears the field, while an absent field leaves it
// untouched.
func (s *HTTPServer) handleUpdateContainerDimensions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		ContainerUUID string  `json:"container_uuid"`
		Width         float64 `json:"width"`       // mm
		Height        float64 `json:"height"`      // mm
		Depth         float64 `json:"depth"`       // mm
		Description   *string `json:"description"` // nil = keep existing
		// Force + resolution apply to the shrink-overflow block (409): force
		// acknowledges the overflow and resolution selects how it is resolved
		// ("override" keeps the books flagged; "inbox" moves them to the Inbox).
		Force      bool   `json:"force"`
		Resolution string `json:"resolution"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}

	if req.ContainerUUID == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "container_uuid is required"})
		return
	}

	ctx := r.Context()

	c, err := s.store.GetContainerByUUID(ctx, req.ContainerUUID)
	if err != nil {
		jsonResponse(w, 404, APIResponse{Success: false, Error: "container not found"})
		return
	}

	curW, curH := c.EffectiveWidthMM(), c.EffectiveHeightMM()

	// Working copy with the new physical dimensions applied.
	nc := *c
	if req.Width > 0 {
		nc.Width = req.Width
	}
	if req.Height > 0 {
		nc.Height = req.Height
	}
	if req.Depth > 0 {
		nc.Depth = req.Depth
	}
	if req.Description != nil {
		nc.Description = *req.Description
	}

	// A canvas adjustment can never exceed the physical container: shrinking the
	// physical leaves an oversized adjustment inverted (adjusted > physical), so
	// clamp it back inside the (new) physical rect.
	if nc.Width > 0 && nc.AdjustedWidthMM != nil && *nc.AdjustedWidthMM > nc.Width {
		*nc.AdjustedWidthMM = nc.Width
	}
	if nc.Height > 0 && nc.AdjustedHeightMM != nil && *nc.AdjustedHeightMM > nc.Height {
		*nc.AdjustedHeightMM = nc.Height
	}
	// The virtual rect's anchor must stay within the physical rect (its right/bottom
	// edge at most at the physical edge: maxOffset = physical − effective size).
	clampAdjustmentOffset(&nc.AdjustedXMM, nc.Width-nc.EffectiveWidthMM())
	clampAdjustmentOffset(&nc.AdjustedYMM, nc.Height-nc.EffectiveHeightMM())

	newW, newH := nc.EffectiveWidthMM(), nc.EffectiveHeightMM()

	// A shrink beyond rounding tolerance triggers the overflow assessment — the
	// same guard the canvas-position and reset endpoints carry.
	const eps = 0.5 // mm
	var overflow []models.Book
	if newW < curW-eps || newH < curH-eps {
		overflow, err = s.fitSvc.AssessShrinkOverflow(ctx, req.ContainerUUID, newW, newH)
		if err != nil {
			log.Printf("handleUpdateContainerDimensions: overflow assessment failed for %s: %v", req.ContainerUUID, err)
			jsonResponse(w, 500, APIResponse{Success: false, Error: "could not verify the resize; no changes saved"})
			return
		}
		if len(overflow) > 0 && !req.Force {
			log.Printf("handleUpdateContainerDimensions: physical save of %s would overflow %d book(s); 409 (nothing persisted)", req.ContainerUUID, len(overflow))
			jsonResponse(w, 409, APIResponse{Success: false,
				Error: fmt.Sprintf("This resize no longer fits %d book(s) in the container", len(overflow)),
				Data:  s.shrinkOverflowData(ctx, overflow, newW, newH, curW, curH)})
			return
		}
	}

	// Normalise: an adjustment that equals the physical on both axes with no
	// offset is a no-op — persist null so the database, the canvas indicator and
	// the status pill all agree there is no adjustment.
	if nc.IsAdjusted() {
		offX, offY := 0.0, 0.0
		if nc.AdjustedXMM != nil {
			offX = *nc.AdjustedXMM
		}
		if nc.AdjustedYMM != nil {
			offY = *nc.AdjustedYMM
		}
		if math.Abs(nc.EffectiveWidthMM()-nc.Width) <= eps && math.Abs(nc.EffectiveHeightMM()-nc.Height) <= eps &&
			math.Abs(offX) <= eps && math.Abs(offY) <= eps {
			nc.AdjustedWidthMM = nil
			nc.AdjustedHeightMM = nil
			nc.AdjustedXMM = nil
			nc.AdjustedYMM = nil
		}
	}

	if err := s.store.UpdateContainer(ctx, &nc); err != nil {
		log.Printf("handleUpdateContainerDimensions: failed to update container %s: %v", req.ContainerUUID, err)
		jsonResponse(w, 500, APIResponse{Success: false, Error: "failed to update container"})
		return
	}

	if req.Force && len(overflow) > 0 {
		if err := s.resolveOverflowSet(ctx, overflow, req.Resolution); err != nil {
			log.Printf("handleUpdateContainerDimensions: overflow resolution failed for %s: %v", req.ContainerUUID, err)
			jsonResponse(w, 500, APIResponse{Success: false, Error: "the resize was saved, but resolving the overflow failed"})
			return
		}
		if s.wsServer != nil {
			s.wsServer.broadcastStats()
		}
	}

	// The effective size changed → sweep stale fit-override flags (any book that
	// fits again loses its flag). Best-effort; the change is already persisted.
	if newW < curW-eps || newW > curW+eps || newH < curH-eps || newH > curH+eps {
		if n, err := s.fitSvc.ClearStaleFitOverrides(ctx, req.ContainerUUID); err != nil {
			log.Printf("handleUpdateContainerDimensions: stale-override sweep for %s: %v", req.ContainerUUID, err)
		} else if n > 0 {
			log.Printf("handleUpdateContainerDimensions: cleared %d stale fit-override flag(s) on %s", n, req.ContainerUUID)
			if s.wsServer != nil {
				s.wsServer.broadcastStats()
			}
		}
	}

	s.fitSvc.AttachUsage(ctx, []models.Container{nc})
	jsonResponse(w, 200, APIResponse{Success: true, Data: &nc})
}

// clampAdjustmentOffset bounds a canvas-adjustment anchor (mm, relative to the
// physical rect's top-left) to [0, maxOffset], so the virtual rect can't drift
// outside the physical rect. A non-positive maxOffset clamps the anchor to 0.
// Nil is a no-op (the rect is coincident with the physical one).
func clampAdjustmentOffset(p **float64, maxOffset float64) {
	if p == nil || *p == nil {
		return
	}
	if maxOffset < 0 {
		maxOffset = 0
	}
	v := **p
	if v < 0 {
		v = 0
	}
	if v > maxOffset {
		v = maxOffset
	}
	*p = &v
}

// shelfPhotosDir is where shelf reference photos live (see /shelf-photos/ in
// http.go) — the shared services constant, relative to the app working
// directory: backend/ locally, /app in Docker.
const shelfPhotosDir = services.ShelfPhotosDir

// allowedShelfPhotoExts are the reference-photo formats accepted on upload
// (lowercase, without the dot). HEIC decodes natively in Safari/Chrome but not
// in Firefox-family browsers — the UI degrades gracefully on decode failure.
var allowedShelfPhotoExts = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".heic": "image/heic",
	".webp": "image/webp",
}

// shelfPhotoFilename derives a human-readable filename from the shelf's letter
// and description: "C-Brown-Bekant-Den.png" (capitalized letter, a hyphen,
// then the hyphenated description, then the original extension). A short UUID
// suffix is appended when the name is already taken by ANOTHER shelf.
func shelfPhotoFilename(shelf *models.Shelf, ext string) string {
	// Capitalized letter ("C", or "Aa" for the AA-ZZ scaffold); the letter
	// is ASCII by construction (validateShelfLetter).
	letter := strings.TrimSpace(shelf.Letter)
	capLetter := ""
	if len(letter) > 0 {
		capLetter = strings.ToUpper(letter[:1]) + letter[1:]
	}

	// The description, space-hyphenated and reduced to printable ASCII, with
	// hyphen runs collapsed and no trailing hyphen.
	desc := strings.NewReplacer(" ", "-").Replace(strings.TrimSpace(shelf.Description))
	var db strings.Builder
	for i := 0; i < len(desc); i++ {
		c := desc[i]
		if c == '-' && (db.Len() == 0 || db.String()[db.Len()-1] == '-') {
			continue
		}
		if (c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '-' {
			db.WriteByte(c)
		}
	}
	sanitized := strings.TrimRight(db.String(), "-")

	base := capLetter
	if base != "" && sanitized != "" {
		base += "-"
	}
	base += sanitized
	if base == "" {
		base = "Shelf"
	}
	name := base + ext
	if _, err := os.Stat(filepath.Join(shelfPhotosDir, name)); err == nil &&
		shelf.ImageURL != "/shelf-photos/"+name {
		// Name is taken (by this shelf or another) — disambiguate.
		suffix := shelf.ShelfUUID
		if len(suffix) > 6 {
			suffix = suffix[:6]
		}
		name = base + "-" + suffix + ext
	}
	return name
}

// handleUpdateShelf handles PATCH /api/shelves/:uuid — the Edit Shelf modal's
// save. All fields except the letter are optional: omitted fields keep their
// current values, so a caller may send just the fields it edited.
func (s *HTTPServer) handleUpdateShelf(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPatch {
		jsonResponse(w, 405, APIResponse{Success: false, Error: "method not allowed"})
		return
	}
	uuid := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/shelves/"))
	if uuid == "" || strings.Contains(uuid, "/") {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "shelf UUID is required in path"})
		return
	}
	shelf, err := s.store.GetShelfByUUID(r.Context(), uuid)
	if err != nil {
		jsonResponse(w, 404, APIResponse{Success: false, Error: "shelf not found"})
		return
	}

	var req struct {
		Letter      *string  `json:"letter"`
		Description *string  `json:"description"`
		Width       *float64 `json:"width"`
		Height      *float64 `json:"height"`
		Depth       *float64 `json:"depth"`
		FillColour  *string  `json:"fill_colour"`
		GridRows    *int     `json:"grid_rows"`
		GridColumns *int     `json:"grid_columns"`
		FillOrder   *string  `json:"fill_order"`
		CWidth      *float64 `json:"container_width"`
		CHeight     *float64 `json:"container_height"`
		CDepth      *float64 `json:"container_depth"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}

	letter := shelf.Letter
	if req.Letter != nil {
		letter = strings.TrimSpace(*req.Letter)
	}
	if letter == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "shelf letter is required"})
		return
	}

	description := shelf.Description
	if req.Description != nil {
		description = *req.Description
	}
	width, height, depth := shelf.Width, shelf.Height, shelf.Depth
	if req.Width != nil {
		width = *req.Width
	}
	if req.Height != nil {
		height = *req.Height
	}
	if req.Depth != nil {
		depth = *req.Depth
	}
	gridRows, gridColumns, fillOrder := shelf.GridRows, shelf.GridColumns, shelf.FillOrder
	if req.GridRows != nil {
		gridRows = *req.GridRows
	}
	if req.GridColumns != nil {
		gridColumns = *req.GridColumns
	}
	if req.FillOrder != nil {
		fillOrder = *req.FillOrder
	}
	cWidth, cHeight, cDepth := shelf.ContainerWidth, shelf.ContainerHeight, shelf.ContainerDepth
	if req.CWidth != nil {
		cWidth = *req.CWidth
	}
	if req.CHeight != nil {
		cHeight = *req.CHeight
	}
	if req.CDepth != nil {
		cDepth = *req.CDepth
	}

	// Optional validation (only when the client sent the field)
	if req.FillColour != nil && *req.FillColour != "" &&
		!regexp.MustCompile(`^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`).MatchString(*req.FillColour) {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "fill_colour must be a hex colour (e.g. #F5F5F5)"})
		return
	}

	if err := s.shelfSvc.UpdateShelf(r.Context(), uuid, letter, description, width, height, depth,
		gridRows, gridColumns, fillOrder, cWidth, cHeight, cDepth,
		ptrOr(shelf.FillColour, req.FillColour)); err != nil {
		if strings.Contains(err.Error(), "already in use") {
			jsonResponse(w, 409, APIResponse{Success: false, Error: err.Error()})
			return
		}
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}

	// A letter change bakes the old letter into the stored photo filename, so
	// re-point the file (and ImageURL) at the new letter-convention name.
	// Best-effort: the photo works regardless, so a failure only logs.
	if !strings.EqualFold(letter, shelf.Letter) {
		s.renameShelfPhotoForLetter(r.Context(), shelf, letter, description)
	}

	updated, _ := s.store.GetShelfByUUID(r.Context(), uuid)
	log.Printf("Shelf updated: %s", uuid)
	jsonResponse(w, 200, APIResponse{Success: true, Data: updated})
}

// ptrOr returns p when non-nil, otherwise def.
func ptrOr[T any](def T, p *T) T {
	if p != nil {
		return *p
	}
	return def
}

// renameShelfPhotoForLetter re-points a renamed shelf's reference-photo file at
// the new letter-convention filename (and updates the stored ImageURL) so the
// on-disk name doesn't go stale after a letter change. Best-effort: a failure
// is logged and the old file/URL left in place (the photo keeps working), never
// surfaced to the caller. No-op when the shelf has no photo.
func (s *HTTPServer) renameShelfPhotoForLetter(ctx context.Context, shelf *models.Shelf, newLetter, newDescription string) {
	if !strings.HasPrefix(shelf.ImageURL, "/shelf-photos/") {
		return
	}
	ext := filepath.Ext(shelf.ImageURL)
	// A copy so the caller's struct is untouched; recompute the name with the
	// new letter + description (the collision-suffix logic in
	// shelfPhotoFilename disambiguates against any other shelf's photo).
	c := *shelf
	c.Letter = newLetter
	c.Description = newDescription
	newName := shelfPhotoFilename(&c, ext)
	newURL := "/shelf-photos/" + newName
	if newURL == shelf.ImageURL {
		return // the name didn't actually change — nothing to do
	}
	oldPath := filepath.Join(shelfPhotosDir, filepath.Base(shelf.ImageURL))
	newPath := filepath.Join(shelfPhotosDir, newName)
	if err := os.Rename(oldPath, newPath); err != nil {
		log.Printf("Shelf photo rename skipped (%s → %s): %v", shelf.ImageURL, newURL, err)
		return
	}
	c.ImageURL = newURL
	if err := s.store.UpdateShelf(ctx, &c); err != nil {
		if rbErr := os.Rename(newPath, oldPath); rbErr != nil {
			log.Printf("Shelf photo rename rollback failed: %v", rbErr)
		}
		log.Printf("Shelf photo URL update failed (%s): %v — file reverted", newURL, err)
		return
	}
	log.Printf("Shelf photo renamed for letter change: %s → %s", shelf.ImageURL, newURL)
}

// handleDeleteShelfPhoto handles DELETE /api/shelves/:uuid/photo — removes the
// shelf's reference photo file and clears its image URL + geometry.
func (s *HTTPServer) handleDeleteShelfPhoto(w http.ResponseWriter, r *http.Request, uuid string) {
	if uuid == "" || strings.Contains(uuid, "/") {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "shelf UUID is required"})
		return
	}
	shelf, err := s.store.GetShelfByUUID(r.Context(), uuid)
	if err != nil {
		jsonResponse(w, 404, APIResponse{Success: false, Error: "shelf not found"})
		return
	}
	if shelf.ImageURL != "" {
		// Only remove files inside the photo directory (never a path traversal).
		if strings.HasPrefix(shelf.ImageURL, "/shelf-photos/") {
			if err := os.Remove(filepath.Join(shelfPhotosDir, filepath.Base(shelf.ImageURL))); err != nil && !os.IsNotExist(err) {
				log.Printf("Shelf photo remove warning (%s): %v", shelf.ImageURL, err)
			}
		}
	}
	shelf.ImageURL = ""
	shelf.PhotoX, shelf.PhotoY, shelf.PhotoW, shelf.PhotoH = 0, 0, 0, 0
	if err := s.store.UpdateShelf(r.Context(), shelf); err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}
	log.Printf("Shelf photo deleted: %s", uuid)
	jsonResponse(w, 200, APIResponse{Success: true})
}

// handleUploadShelfImage handles POST /api/shelves/image (upload a reference
// photo for a shelf). Stores the binary in backend/shelf-photos/ under a
// human-readable name (letter-description.ext) and serves it from /shelf-photos/.
func (s *HTTPServer) handleUploadShelfImage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonResponse(w, 405, APIResponse{Success: false, Error: "method not allowed"})
		return
	}

	// The client sends multipart form data; shelf_uuid is a form field.
	// ParseMultipartForm's maxMemory bounds the upload (10MB limit).
	if err := r.ParseMultipartForm(10 << 20); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "file too large (max 10MB)"})
		return
	}

	req := struct {
		ShelfUUID string `json:"shelf_uuid"`
	}{ShelfUUID: r.FormValue("shelf_uuid")}
	if req.ShelfUUID == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "shelf_uuid is required"})
		return
	}

	// Verify shelf exists
	shelf, err := s.store.GetShelfByUUID(r.Context(), req.ShelfUUID)
	if err != nil {
		jsonResponse(w, 404, APIResponse{Success: false, Error: "shelf not found"})
		return
	}

	file, header, err := r.FormFile("image")
	if err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "image file is required"})
		return
	}
	defer file.Close() //nolint:errcheck

	if header.Size > 10<<20 {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "file too large (max 10MB)"})
		return
	}

	// Validate the extension (the content-type header is unreliable for HEIC).
	ext := strings.ToLower(filepath.Ext(header.Filename))
	if _, ok := allowedShelfPhotoExts[ext]; !ok {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "only PNG, JPEG, HEIC or WEBP images are allowed"})
		return
	}

	if err := os.MkdirAll(shelfPhotosDir, 0755); err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: "failed to create shelf-photos directory"})
		return
	}

	filename := shelfPhotoFilename(shelf, ext)
	destPath := filepath.Join(shelfPhotosDir, filename)

	out, err := os.Create(destPath)
	if err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: "failed to save image"})
		return
	}
	if _, err := io.Copy(out, file); err != nil {
		_ = out.Close()
		_ = os.Remove(destPath)
		jsonResponse(w, 500, APIResponse{Success: false, Error: "failed to write image"})
		return
	}
	_ = out.Close()

	// Remove the previous photo file if the new name differs.
	if shelf.ImageURL != "" && strings.HasPrefix(shelf.ImageURL, "/shelf-photos/") {
		old := filepath.Join(shelfPhotosDir, filepath.Base(shelf.ImageURL))
		if old != destPath {
			if err := os.Remove(old); err != nil && !os.IsNotExist(err) {
				log.Printf("Shelf photo cleanup warning (%s): %v", old, err)
			}
		}
	}

	// Persist: new URL + cleared geometry (the photo renders at its upload
	// default — 125% of the shelf rect, centred — until resized on canvas).
	shelf.ImageURL = "/shelf-photos/" + filename
	shelf.PhotoX, shelf.PhotoY, shelf.PhotoW, shelf.PhotoH = 0, 0, 0, 0
	shelf.UpdatedAt = time.Now()
	if err := s.store.UpdateShelf(r.Context(), shelf); err != nil {
		_ = os.Remove(destPath)
		jsonResponse(w, 500, APIResponse{Success: false, Error: "failed to update shelf image"})
		return
	}

	log.Printf("Shelf photo uploaded: %s -> %s", req.ShelfUUID, shelf.ImageURL)
	jsonResponse(w, 200, APIResponse{Success: true, Data: map[string]string{"image_url": shelf.ImageURL}})
}

// handleUpdateCanvasPosition handles POST /api/shelves/canvas-position (update the
// container's canvas pixel position and canvas-adjusted dimensions).
//
// Shrink-overflow guard: when the requested adjusted dimensions shrink the
// container's effective width/height below the space its residents need, the
// change is blocked with a 409 carrying the overflow set and *nothing* is
// persisted. The client re-sends with force=true plus resolution="override"
// (keep the books in place, flagging each with FitOverride) or
// resolution="inbox" (move the overflow books to the Inbox). See
// AssessShrinkOverflow in services/fit_service.go for the removal rules.
func (s *HTTPServer) handleUpdateCanvasPosition(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonResponse(w, 405, APIResponse{Success: false, Error: "method not allowed"})
		return
	}

	var req struct {
		ContainerUUID string  `json:"container_uuid"`
		CanvasX       float64 `json:"canvas_x"`
		CanvasY       float64 `json:"canvas_y"`
		CanvasW       float64 `json:"canvas_w"`
		CanvasH       float64 `json:"canvas_h"`
		// Optional canvas-adjusted dimensions (mm). When present they override the
		// physical width/height for the fit-check (the user has resized the container
		// to reserve space for other objects on the shelf). Nil = leave unchanged.
		AdjustedWMM *float64 `json:"adjusted_width_mm"`
		AdjustedHMM *float64 `json:"adjusted_height_mm"`
		// Optional canvas-adjusted position (mm, relative to the physical rect's
		// top-left). Nil = coincident with the physical rect. The UI clamps the
		// virtual rect inside the physical one; the API only bounds the anchor.
		AdjustedXMM *float64 `json:"adjusted_x_mm"`
		AdjustedYMM *float64 `json:"adjusted_y_mm"`
		// Force + resolution apply to the shrink-overflow block (409): force
		// acknowledges the overflow and resolution selects how it is resolved
		// ("override" keeps the books flagged; "inbox" moves them to the Inbox).
		Force      bool   `json:"force"`
		Resolution string `json:"resolution"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}

	if req.ContainerUUID == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "container_uuid is required"})
		return
	}

	ctx := r.Context()

	c, err := s.store.GetContainerByUUID(ctx, req.ContainerUUID)
	if err != nil {
		jsonResponse(w, 404, APIResponse{Success: false, Error: "container not found"})
		return
	}

	// Working copy with the requested adjustments applied, so the shrink check
	// compares the current effective dimensions against the *new* ones.
	nc := *c
	if req.AdjustedWMM != nil {
		nc.AdjustedWidthMM = req.AdjustedWMM
	}
	if req.AdjustedHMM != nil {
		nc.AdjustedHeightMM = req.AdjustedHMM
	}
	if req.AdjustedXMM != nil {
		nc.AdjustedXMM = req.AdjustedXMM
	}
	if req.AdjustedYMM != nil {
		nc.AdjustedYMM = req.AdjustedYMM
	}

	curW, curH := c.EffectiveWidthMM(), c.EffectiveHeightMM()
	newW, newH := nc.EffectiveWidthMM(), nc.EffectiveHeightMM()

	// A shrink beyond rounding tolerance triggers the overflow assessment.
	const eps = 0.5 // mm
	var overflow []models.Book
	if newW < curW-eps || newH < curH-eps {
		overflow, err = s.fitSvc.AssessShrinkOverflow(ctx, req.ContainerUUID, newW, newH)
		if err != nil {
			// Robustness first: never apply a shrink we could not verify.
			log.Printf("handleUpdateCanvasPosition: overflow assessment failed for %s: %v", req.ContainerUUID, err)
			jsonResponse(w, 500, APIResponse{Success: false, Error: "could not verify the resize; no changes saved"})
			return
		}
		if len(overflow) > 0 && !req.Force {
			log.Printf("handleUpdateCanvasPosition: resize of %s would overflow %d book(s); 409 (nothing persisted)", req.ContainerUUID, len(overflow))
			jsonResponse(w, 409, APIResponse{Success: false,
				Error: fmt.Sprintf("This resize no longer fits %d book(s) in the container", len(overflow)),
				Data:  s.shrinkOverflowData(ctx, overflow, newW, newH, curW, curH)})
			return
		}
	}

	log.Printf("Canvas position update: %s -> x:%.1f y:%.1f w:%.1f h:%.1f (effective %.0fx%.0f -> %.0fx%.0f, overflow=%d, force=%v)",
		req.ContainerUUID, req.CanvasX, req.CanvasY, req.CanvasW, req.CanvasH, curW, curH, newW, newH, len(overflow), req.Force)

	if err := s.store.UpdateCanvasPosition(ctx, req.ContainerUUID, req.CanvasX, req.CanvasY, req.CanvasW, req.CanvasH); err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}

	// Persist the canvas-adjusted (mm) dimensions/position, if the caller provided
	// them, and return the updated container (with usage) so the client can
	// refresh immediately.
	if req.AdjustedWMM != nil || req.AdjustedHMM != nil || req.AdjustedXMM != nil || req.AdjustedYMM != nil {
		// The virtual rect's anchor must stay within the physical rect.
		if err := validateAdjustedBounds(&nc); err != nil {
			jsonResponse(w, 400, APIResponse{Success: false, Error: err.Error()})
			return
		}
		if err := s.store.UpdateContainer(ctx, &nc); err != nil {
			jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
			return
		}
		// Now that the container is shrunk, apply the resolution the user
		// acknowledged with force.
		if req.Force && len(overflow) > 0 {
			if err := s.resolveOverflowSet(ctx, overflow, req.Resolution); err != nil {
				log.Printf("handleUpdateCanvasPosition: overflow resolution failed for %s: %v", req.ContainerUUID, err)
				jsonResponse(w, 500, APIResponse{Success: false, Error: "the resize was saved, but resolving the overflow failed"})
				return
			}
			if s.wsServer != nil {
				s.wsServer.broadcastStats()
			}
		}
		// The effective size changed → sweep the flagged residents: any book that
		// fits again (a re-expansion) loses its stale fit-override flag.
		// Best-effort: the resize is already persisted, so a failed sweep logs only.
		if newW < curW-eps || newW > curW+eps || newH < curH-eps || newH > curH+eps {
			if n, err := s.fitSvc.ClearStaleFitOverrides(ctx, req.ContainerUUID); err != nil {
				log.Printf("handleUpdateCanvasPosition: stale-override sweep for %s: %v", req.ContainerUUID, err)
			} else if n > 0 {
				log.Printf("handleUpdateCanvasPosition: cleared %d stale fit-override flag(s) on %s", n, req.ContainerUUID)
				if s.wsServer != nil {
					s.wsServer.broadcastStats()
				}
			}
		}
		s.fitSvc.AttachUsage(ctx, []models.Container{nc})
		jsonResponse(w, 200, APIResponse{Success: true, Data: &nc})
		return
	}

	jsonResponse(w, 200, APIResponse{Success: true})
}

// validateAdjustedBounds enforces that the virtual (canvas-adjusted) container's
// anchor stays within the physical rect. Size containment (the v1 "virtual rect
// inside the physical rect" rule) is enforced by the UI, which clamps the resize;
// the API stays lenient about size so legacy rows (adjusted > physical, from the
// shelves-canvas resize) keep saving. A container with no physical dimensions has
// nothing to bound.
func validateAdjustedBounds(c *models.Container) error {
	physW, physH := c.Width, c.Height
	if physW <= 0 && physH <= 0 {
		return nil
	}
	offX, offY := 0.0, 0.0
	if c.AdjustedXMM != nil {
		offX = *c.AdjustedXMM
	}
	if c.AdjustedYMM != nil {
		offY = *c.AdjustedYMM
	}
	const eps = 0.5 // mm tolerance for the UI's rounding
	if physW > 0 && (offX < -eps || offX > physW+eps) {
		return fmt.Errorf("adjusted container position is outside the physical rect (width)")
	}
	if physH > 0 && (offY < -eps || offY > physH+eps) {
		return fmt.Errorf("adjusted container position is outside the physical rect (height)")
	}
	return nil
}

// handleResetContainerAdjusted clears the canvas-adjusted dimensions, returning the
// container to its physical size (backing the "Reset to physical size" action).
// Like the canvas-position endpoint, a reset that *shrinks* the container below
// the space its residents need is blocked with a 409 (nothing persisted) unless
// the client re-sends with force + resolution.
func (s *HTTPServer) handleResetContainerAdjusted(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonResponse(w, 405, APIResponse{Success: false, Error: "method not allowed"})
		return
	}

	var req struct {
		ContainerUUID string `json:"container_uuid"`
		// Force + resolution apply to the shrink-overflow block (409); see
		// handleUpdateCanvasPosition.
		Force      bool   `json:"force"`
		Resolution string `json:"resolution"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}
	if req.ContainerUUID == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "container_uuid is required"})
		return
	}

	ctx := r.Context()

	c, err := s.store.GetContainerByUUID(ctx, req.ContainerUUID)
	if err != nil {
		jsonResponse(w, 404, APIResponse{Success: false, Error: "container not found"})
		return
	}

	curW, curH := c.EffectiveWidthMM(), c.EffectiveHeightMM()

	nc := *c
	nc.AdjustedWidthMM = nil
	nc.AdjustedHeightMM = nil
	nc.AdjustedXMM = nil
	nc.AdjustedYMM = nil
	newW, newH := nc.EffectiveWidthMM(), nc.EffectiveHeightMM()

	// Resetting to physical can shrink the container (virtual was enlarged).
	const eps = 0.5 // mm
	var overflow []models.Book
	if newW < curW-eps || newH < curH-eps {
		overflow, err = s.fitSvc.AssessShrinkOverflow(ctx, req.ContainerUUID, newW, newH)
		if err != nil {
			log.Printf("handleResetContainerAdjusted: overflow assessment failed for %s: %v", req.ContainerUUID, err)
			jsonResponse(w, 500, APIResponse{Success: false, Error: "could not verify the reset; no changes saved"})
			return
		}
		if len(overflow) > 0 && !req.Force {
			log.Printf("handleResetContainerAdjusted: reset of %s would overflow %d book(s); 409 (nothing persisted)", req.ContainerUUID, len(overflow))
			jsonResponse(w, 409, APIResponse{Success: false,
				Error: fmt.Sprintf("Resetting to the physical size no longer fits %d book(s) in the container", len(overflow)),
				Data:  s.shrinkOverflowData(ctx, overflow, newW, newH, curW, curH)})
			return
		}
	}

	if err := s.store.UpdateContainer(ctx, &nc); err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}

	if req.Force && len(overflow) > 0 {
		if err := s.resolveOverflowSet(ctx, overflow, req.Resolution); err != nil {
			log.Printf("handleResetContainerAdjusted: overflow resolution failed for %s: %v", req.ContainerUUID, err)
			jsonResponse(w, 500, APIResponse{Success: false, Error: "the reset was saved, but resolving the overflow failed"})
			return
		}
		if s.wsServer != nil {
			s.wsServer.broadcastStats()
		}
	}

	// The reset changed the effective size → sweep stale fit-override flags
	// (best-effort; the reset is already persisted).
	if newW < curW-eps || newW > curW+eps || newH < curH-eps || newH > curH+eps {
		if n, err := s.fitSvc.ClearStaleFitOverrides(ctx, req.ContainerUUID); err != nil {
			log.Printf("handleResetContainerAdjusted: stale-override sweep for %s: %v", req.ContainerUUID, err)
		} else if n > 0 {
			log.Printf("handleResetContainerAdjusted: cleared %d stale fit-override flag(s) on %s", n, req.ContainerUUID)
			if s.wsServer != nil {
				s.wsServer.broadcastStats()
			}
		}
	}

	s.fitSvc.AttachUsage(ctx, []models.Container{nc})

	jsonResponse(w, 200, APIResponse{Success: true, Data: &nc})
}

// shrinkOverflowData builds the 409 payload for a blocked container shrink: the
// overflow set (enriched with display labels and cached covers) plus the
// dimensions before and after, so the UI can render the warning without a refetch.
func (s *HTTPServer) shrinkOverflowData(ctx context.Context, overflow []models.Book, newW, newH, curW, curH float64) map[string]any {
	return map[string]any{
		"overflow_books":    s.enrichBooks(ctx, overflow),
		"new_width_mm":      newW,
		"new_height_mm":     newH,
		"current_width_mm":  curW,
		"current_height_mm": curH,
	}
}

// resolveOverflowSet applies the user's chosen resolution to the overflow books
// after a container shrink. "override" keeps each book in the container and sets
// FitOverride=true (a flag-only write: updated_at is untouched, so the stack
// order is preserved). "inbox" (the default) moves each book to the Inbox: it
// loses its container location and any fit-override flag; checked-in/missing
// state is preserved, per the rule that popping is unconditional.
func (s *HTTPServer) resolveOverflowSet(ctx context.Context, books []models.Book, resolution string) error {
	for i := range books {
		b := books[i]
		switch resolution {
		case "override":
			if err := s.store.UpdateBookFitOverride(ctx, b.BookUUID, true); err != nil {
				return fmt.Errorf("flag %q: %w", b.Title, err)
			}
		default: // "inbox"
			b.LastLocation = ""
			b.FitOverride = false
			if err := s.store.UpdateBook(ctx, &b); err != nil {
				return fmt.Errorf("move %q to inbox: %w", b.Title, err)
			}
		}
	}
	return nil
}

// handleSaveShelfLayout handles POST /api/shelves/save-layout — the aggregate
// canvas' "Save Layout" action. Bulk-persists the shelves' canvas
// positions (mm; the canvas world is mm). (0, 0) clears a shelf's saved
// position, returning it to the computed reflow layout. Entries may also carry
// the shelf's reference-photo geometry (photo_x/y/w/h, mm relative to the
// shelf's top-left; absent fields are left unchanged). Best-effort per shelf:
// a bad UUID or store error is reported without aborting the valid ones, and
// the response carries the saved shelves so the client can refresh in place.
func (s *HTTPServer) handleSaveShelfLayout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonResponse(w, 405, APIResponse{Success: false, Error: "method not allowed"})
		return
	}

	var req struct {
		Positions []struct {
			ShelfUUID string  `json:"shelf_uuid"`
			CanvasX   float64 `json:"canvas_x"`
			CanvasY   float64 `json:"canvas_y"`
			// Optional reference-photo geometry (mm, relative to the shelf's
			// top-left). Nil = leave unchanged; the canvas sends these only
			// for a shelf that has a photo whose geometry the user adjusted.
			PhotoX *float64 `json:"photo_x"`
			PhotoY *float64 `json:"photo_y"`
			PhotoW *float64 `json:"photo_w"`
			PhotoH *float64 `json:"photo_h"`
		} `json:"positions"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}
	if len(req.Positions) == 0 {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "positions is required"})
		return
	}

	ctx := r.Context()
	saved := make([]models.Shelf, 0, len(req.Positions))
	var failures []string

	for _, p := range req.Positions {
		if p.ShelfUUID == "" {
			failures = append(failures, "entry without shelf_uuid")
			continue
		}
		shelf, err := s.store.GetShelfByUUID(ctx, p.ShelfUUID)
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", p.ShelfUUID, err))
			continue
		}
		shelf.CanvasX = p.CanvasX
		shelf.CanvasY = p.CanvasY
		if p.PhotoX != nil {
			shelf.PhotoX = *p.PhotoX
		}
		if p.PhotoY != nil {
			shelf.PhotoY = *p.PhotoY
		}
		if p.PhotoW != nil {
			shelf.PhotoW = *p.PhotoW
		}
		if p.PhotoH != nil {
			shelf.PhotoH = *p.PhotoH
		}
		if err := s.store.UpdateShelf(ctx, shelf); err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", p.ShelfUUID, err))
			continue
		}
		saved = append(saved, *shelf)
	}

	if len(failures) > 0 {
		log.Printf("handleSaveShelfLayout: %d/%d positions saved: %s", len(saved), len(req.Positions), strings.Join(failures, "; "))
		jsonResponse(w, 500, APIResponse{Success: false, Error: fmt.Sprintf("%d of %d positions saved: %s", len(saved), len(req.Positions), strings.Join(failures, "; "))})
		return
	}

	log.Printf("Saved aggregate layout: %d shelf position(s)", len(saved))
	jsonResponse(w, 200, APIResponse{Success: true, Data: saved})
}

// handleContainerConfig applies a container's lifecycle
// configuration: grid span, display label, and the ignored on/off switch.
// Pointer request fields mean "absent = unchanged"; a label collision returns
// 409 (the UI renders it like the shelf-letter chip), and turning a container
// off runs the server-side book-decision rules (present residents are flagged
// needs-placement → the Inbox; the response lists exactly which books were
// affected so the UI can confirm). Re-enabling writes nothing to books.
func (s *HTTPServer) handleContainerConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonResponse(w, 405, APIResponse{Success: false, Error: "method not allowed"})
		return
	}

	var req struct {
		ContainerUUID string `json:"container_uuid"`
		services.ContainerConfigRequest
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}
	if req.ContainerUUID == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "container_uuid is required"})
		return
	}

	res, err := s.containerSvc.ConfigureContainer(r.Context(), req.ContainerUUID, req.ContainerConfigRequest)
	if err != nil {
		if res != nil {
			// The container update landed but the book-flagging step failed;
			// report the (ignored) container with a partial-failure error.
			jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error(), Data: res})
			return
		}
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}

	if res.LabelBusy != "" {
		jsonResponse(w, 409, APIResponse{Success: false,
			Error: fmt.Sprintf("Label %q is already used by %s", res.Container.DisplayLabel, res.LabelBusy)})
		return
	}

	if len(res.Flagged) > 0 {
		log.Printf("handleContainerConfig: container %s turned off — %d book(s) flagged for placement", res.Container.DisplayLabel, len(res.Flagged))
	}
	jsonResponse(w, 200, APIResponse{Success: true, Data: res})
}
