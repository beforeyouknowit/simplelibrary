// HTTP handlers for books and configuration import / export.
package server

import (
	"encoding/csv"
	"io"
	"log"
	"net/http"

	"simplelibrary/services"
)

// handleExportBooks returns all books as a CSV download.
func (s *HTTPServer) handleExportBooks(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	reader, err := s.csvSvc.ExportBooks(r.Context())
	if err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}

	// Set headers for CSV download
	w.Header().Set("Content-Type", "text/csv")
	w.Header().Set("Content-Disposition", `attachment; filename="simplelibrary-books.csv"`)

	// Write CSV directly to response
	cw := csv.NewWriter(w)
	for {
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			log.Printf("Export books read error: %v", err)
			break
		}
		if err := cw.Write(record); err != nil {
			log.Printf("Export books write error: %v", err)
			break
		}
	}
	cw.Flush()
}

// handleExportConfig returns system configuration as a CSV download.
func (s *HTTPServer) handleExportConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	csvData, err := s.csvSvc.ExportConfigCSV(r.Context())
	if err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}

	// Set headers for CSV download
	w.Header().Set("Content-Type", "text/csv")
	w.Header().Set("Content-Disposition", `attachment; filename="simplelibrary-config.csv"`)
	_, _ = w.Write([]byte(csvData))
}

// handleImportBooks reads a CSV file from the request body and imports books.
func (s *HTTPServer) handleImportBooks(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Read CSV from request body — allow variable field counts for flexibility
	reader := csv.NewReader(r.Body)
	reader.FieldsPerRecord = -1 // Allow variable number of fields per record
	defer r.Body.Close()        //nolint:errcheck

	result, err := s.csvSvc.ImportBooks(r.Context(), reader)
	if err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}

	services.LogImportResult(result)
	jsonResponse(w, 200, APIResponse{Success: true, Data: result})
}

// handleImportConfig reads a CSV file from the request body and imports system configuration.
func (s *HTTPServer) handleImportConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Read CSV from request body — allow variable field counts (each section has different columns)
	reader := csv.NewReader(r.Body)
	reader.FieldsPerRecord = -1 // Allow variable number of fields per record
	defer r.Body.Close()        //nolint:errcheck

	result, err := s.csvSvc.ImportConfig(r.Context(), reader)
	if err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}

	services.LogImportResult(result)
	// A config import can write span fields that don't match the imported
	// dimensions (a stale export, or hand-edited CSV): run the same
	// idempotent consistency pass so imported data self-heals.
	if n, err := s.containerSvc.HealSpanConsistency(r.Context()); err != nil {
		log.Printf("Post-import span consistency heal: %v", err)
	} else if n > 0 {
		log.Printf("Post-import span consistency: healed %d container(s)", n)
	}
	// A config import rewrites shelves wholesale; re-canonicalize the shelf-tab
	// sequence (demo first, then A->Z) so the tab bar is consistent after the
	// import, regardless of what the CSV carried in tab_order.
	if n, err := s.shelfSvc.NormalizeTabOrder(r.Context()); err != nil {
		log.Printf("Post-import tab order normalize: %v", err)
	} else if n > 0 {
		log.Printf("Post-import tab order: re-canonicalized %d shelf(s)", n)
	}
	jsonResponse(w, 200, APIResponse{Success: true, Data: result})
}
