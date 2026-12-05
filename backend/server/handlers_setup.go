// HTTP handler for the one-time setup endpoint.
package server

import (
	"encoding/json"
	"log"
	"net/http"
)

func (s *HTTPServer) handleSetup(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		cfg, err := s.setupSvc.GetConfig(r.Context())
		if err != nil {
			jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
			return
		}
		jsonResponse(w, 200, APIResponse{Success: true, Data: cfg})
	case http.MethodPost:
		var req struct {
			Name     string `json:"name"`
			Timezone string `json:"timezone"`
			Complete bool   `json:"complete"`
			// AddDemoData (the setup wizard's "add demo data" checkbox): after setup is
			// finalised, best-effort seed the fixed demo dataset.
			AddDemoData bool `json:"add_demo_data"`
			// The wizard's auto-discovery checkbox. Pointer: absent (a re-run POST) keeps
			// the stored value; present (either way) is persisted so it survives restarts.
			MDNSEnabled *bool `json:"mdns_enabled"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
			return
		}

		if req.Complete {
			// Persist the discovery choice BEFORE marking setup complete: a failed
			// persist fails the whole finalisation (the wizard can retry), rather
			// than completing with a silently dropped flag.
			if req.MDNSEnabled != nil {
				if err := s.persistMDNSEnabled(r.Context(), *req.MDNSEnabled); err != nil {
					log.Printf("Setup: mDNS flag persist failed: %v", err)
					jsonResponse(w, 500, APIResponse{Success: false, Error: "failed to save mDNS discovery setting: " + err.Error()})
					return
				}
			}
			if err := s.setupSvc.MarkSetupComplete(r.Context()); err != nil {
				jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
				return
			}
			if req.AddDemoData {
				// Best-effort: a failed demo seed (e.g. offline) must never
				// block setup completion — log it and carry it in the response.
				if res, err := s.demoSvc.Add(r.Context()); err != nil {
					log.Printf("Setup: demo data seeding failed (non-fatal): %v", err)
				} else {
					jsonResponse(w, 200, APIResponse{Success: true, Data: map[string]any{"demo_data": res}})
					return
				}
			}
		} else {
			// Re-run: clear the completion flag so the wizard surfaces again.
			if err := s.setupSvc.ReRunSetup(r.Context()); err != nil {
				jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
				return
			}
			// Apply basic info only when actually provided — a bare
			// {complete:false} re-run must not blank the library's name /
			// timezone.
			if req.Name != "" || req.Timezone != "" {
				if err := s.setupSvc.UpdateBasicInfo(r.Context(), req.Name, req.Timezone); err != nil {
					jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
					return
				}
			}
		}
		jsonResponse(w, 200, APIResponse{Success: true})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}
