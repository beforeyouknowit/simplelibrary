// HTTP handler for the library stats endpoint.
package server

import (
	"net/http"
)

func (s *HTTPServer) handleStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	stats, err := s.store.GetLibraryStats(r.Context())
	if err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}

	jsonResponse(w, 200, APIResponse{Success: true, Data: stats})
}
