// Demo data endpoints: seed / remove the fixed demo
// dataset (one DEMO shelf, 2x2 containers, two books).
package server

import (
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"simplelibrary/services"
)

// handleDemoDataAdd handles POST /api/demo-data/add: seeds the demo dataset
// idempotently. Status "already" means every demo object is present and
// nothing was written (the UI shows the "Already Added" notice for it).
func (s *HTTPServer) handleDemoDataAdd(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	res, err := s.demoSvc.Add(r.Context())
	if err != nil {
		log.Printf("handleDemoDataAdd: %v", err)
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}

	log.Printf("handleDemoDataAdd: demo data %s (%v)", res.Status, res.Created)
	if res.Status == "added" {
		// The demo shelf must sit first in the shelf-tab sequence;
		// re-canonicalize so the tab bar reflects it immediately. Best-effort.
		if n, err := s.shelfSvc.NormalizeTabOrder(r.Context()); err != nil {
			log.Printf("handleDemoDataAdd: tab order normalize: %v", err)
		} else if n > 0 {
			log.Printf("handleDemoDataAdd: tab order re-canonicalized %d shelf(s)", n)
		}
	}
	if s.wsServer != nil {
		s.wsServer.broadcastStats()
	}
	jsonResponse(w, 200, APIResponse{Success: true, Data: res})
}

// handleDemoDataRemove handles POST /api/demo-data/remove: deletes whatever
// demo objects still exist (silently skipping the missing ones).
func (s *HTTPServer) handleDemoDataRemove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if shelf, err := s.store.GetShelfByUUID(r.Context(), services.DemoShelfUUID); err == nil && shelf != nil &&
		strings.HasPrefix(shelf.ImageURL, "/shelf-photos/") {
		// The user attached a reference photo to the demo shelf — remove the
		// file too (only ever files inside the photo directory).
		if err := os.Remove(filepath.Join(shelfPhotosDir, filepath.Base(shelf.ImageURL))); err != nil && !os.IsNotExist(err) {
			log.Printf("Demo data: shelf photo remove warning (%s): %v", shelf.ImageURL, err)
		}
	}

	res, err := s.demoSvc.Remove(r.Context())
	if err != nil {
		log.Printf("handleDemoDataRemove: %v", err)
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}

	log.Printf("handleDemoDataRemove: demo data %s (%v)", res.Status, res.Removed)
	if res.Status == "removed" {
		// Renumber the remaining shelves into the dense canonical sequence.
		// Best-effort.
		if n, err := s.shelfSvc.NormalizeTabOrder(r.Context()); err != nil {
			log.Printf("handleDemoDataRemove: tab order normalize: %v", err)
		} else if n > 0 {
			log.Printf("handleDemoDataRemove: tab order re-canonicalized %d shelf(s)", n)
		}
	}
	if s.wsServer != nil {
		s.wsServer.broadcastStats()
	}
	jsonResponse(w, 200, APIResponse{Success: true, Data: res})
}
