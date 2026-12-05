// HTTP handlers for library / WLED / mDNS settings and destroy-and-reset.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	"simplelibrary/models"
)

// handleGetSettings returns all settings grouped by category.
// This aggregates the DB-stored LibraryConfig with runtime config values.
func (s *HTTPServer) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Get library config from DB
	dbConfig, err := s.store.GetLibraryConfig(r.Context())
	if err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}

	// Legacy rows may lack the removal-mode preference; expose the default so the
	// Settings page always has a concrete value to render.
	overflowMode := dbConfig.OverflowRemovalMode
	if overflowMode == "" {
		overflowMode = models.DefaultOverflowRemovalMode
	}

	// Same for the spine-display preference (pre-aggregate-canvas rows).
	spineDisplay := dbConfig.SpineDisplay
	if spineDisplay == "" {
		spineDisplay = models.DefaultSpineDisplay
	}

	// Build aggregated settings response
	coverStats := map[string]any{
		"enabled": s.cfg.CoverCache.Enabled,
		"path":    s.cfg.CoverCache.Path,
	}
	if s.coverCache != nil {
		stats := s.coverCache.CacheStats()
		coverStats["cached_count"] = stats["cached_count"]
		coverStats["ol_cached_count"] = stats["ol_cached_count"]
		coverStats["user_uploaded_count"] = stats["user_uploaded_count"]
		coverStats["total_size_bytes"] = stats["total_size_bytes"]
	}

	settings := map[string]any{
		"library": map[string]any{
			"name":                        dbConfig.LibraryName,
			"timezone":                    dbConfig.Timezone,
			"sort_by":                     dbConfig.SortBy,
			"setup_complete":              dbConfig.SetupComplete,
			"fit_clearance_threshold_pct": dbConfig.FitClearanceThresholdPct,
			"overflow_removal_mode":       overflowMode,
			"checkin_auto_navigate":       dbConfig.CheckInAutoNavigate,
			"spine_display":               spineDisplay,
		},
		"database": s.databaseSettingsMap(r.Context()),
		"wled":     s.wledSettingsMap(),
		"mdns": map[string]any{
			"enabled":            s.cfg.MDNS.Enabled,
			"instance_name":      s.cfg.MDNS.InstanceName,
			"scan_interval_secs": s.cfg.MDNS.ScanIntervalSecs,
		},
		"home_assistant": map[string]any{
			"host":      s.cfg.HomeAssistant.Host,
			"token_set": s.cfg.HomeAssistant.Token != "",
		},
		"cover_cache": coverStats,
	}

	jsonResponse(w, 200, APIResponse{Success: true, Data: settings})
}

// handleUpdateLibrarySettings updates library name, timezone, and sort preference.
func (s *HTTPServer) handleUpdateLibrarySettings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodPut {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		Name     string `json:"name"`
		Timezone string `json:"timezone"`
		SortBy   string `json:"sort_by"`
		// Pointer so an explicit 0 ("unset") is distinguishable from "not sent".
		FitClearanceThresholdPct *int `json:"fit_clearance_threshold_pct"`
		// Pointer so an absent field keeps the stored value; validated below.
		OverflowRemovalMode *string `json:"overflow_removal_mode"`
		// Pointer so an absent field keeps the stored value (false is meaningful).
		CheckInAutoNavigate *bool `json:"checkin_auto_navigate"`
		// Pointer so an absent field keeps the stored value.
		SpineDisplay *string `json:"spine_display"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}

	cfg, err := s.store.GetLibraryConfig(r.Context())
	if err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}

	if req.Name != "" {
		cfg.LibraryName = req.Name
	}
	if req.Timezone != "" {
		cfg.Timezone = req.Timezone
	}
	if req.SortBy != "" {
		cfg.SortBy = req.SortBy
	}
	if req.FitClearanceThresholdPct != nil {
		cfg.FitClearanceThresholdPct = *req.FitClearanceThresholdPct
	}
	if req.OverflowRemovalMode != nil {
		switch *req.OverflowRemovalMode {
		case models.OverflowRemovalModePositional, models.OverflowRemovalModePresentFirst:
			cfg.OverflowRemovalMode = *req.OverflowRemovalMode
		default:
			jsonResponse(w, 400, APIResponse{Success: false, Error: `overflow_removal_mode must be "positional" or "present-first"`})
			return
		}
	}
	if req.CheckInAutoNavigate != nil {
		cfg.CheckInAutoNavigate = *req.CheckInAutoNavigate
	}
	if req.SpineDisplay != nil {
		switch *req.SpineDisplay {
		case models.SpineDisplayAll, models.SpineDisplaySelected, models.SpineDisplayNone:
			cfg.SpineDisplay = *req.SpineDisplay
		default:
			jsonResponse(w, 400, APIResponse{Success: false, Error: `spine_display must be "all", "selected" or "none"`})
			return
		}
	}
	cfg.UpdatedAt = time.Now()

	if err := s.store.SaveLibraryConfig(r.Context(), cfg); err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}

	jsonResponse(w, 200, APIResponse{Success: true})
}

// wledSettingsMap serialises the current (DB-merged) WLED settings for API
// responses and the wled_settings_updated broadcast — one source of truth for
// the field names the frontend expects.
func (s *HTTPServer) wledSettingsMap() map[string]any {
	return map[string]any{
		"brightness":              s.cfg.WLED.GlobalBrightness,
		"color_locate":            s.cfg.WLED.HighlightColorLocate,
		"color_return":            s.cfg.WLED.HighlightColorReturn,
		"colour_suggested_return": s.cfg.WLED.HighlightColourSuggestedReturn,
		"highlight_duration":      s.cfg.WLED.HighlightDuration,
		"color_missing":           s.cfg.WLED.StatusColorMissing,
		"color_override":          s.cfg.WLED.StatusColorOverride,
	}
}

// handleUpdateWLEDSettings persists WLED settings (database = source of truth),
// applies them at runtime, and notifies connected clients.
func (s *HTTPServer) handleUpdateWLEDSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodPut {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		Brightness            int    `json:"brightness"`
		ColorLocate           string `json:"color_locate"`
		ColorReturn           string `json:"color_return"`
		ColourSuggestedReturn string `json:"colour_suggested_return"`
		HighlightDuration     int    `json:"highlight_duration"`
		ColorMissing          string `json:"color_missing"`
		ColorOverride         string `json:"color_override"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}

	// Merge the request over the current runtime values (empty/zero fields
	// keep the current value), then persist the full row to the database. The
	// runtime config is only updated once the save has succeeded.
	// The mDNS flag lives on this row (owned by the mdns endpoint / setup):
	// carry the stored value through the full-row save so a lighting update
	// never blanks it.
	var mdnsEnabled *bool
	if row, err := s.store.GetWLEDSettings(r.Context()); err == nil && row != nil {
		mdnsEnabled = row.MDNSEnabled
	}

	settings := &models.WLEDSettings{
		ID:                             1,
		GlobalBrightness:               s.cfg.WLED.GlobalBrightness,
		HighlightColorLocate:           s.cfg.WLED.HighlightColorLocate,
		HighlightColorReturn:           s.cfg.WLED.HighlightColorReturn,
		HighlightColourSuggestedReturn: s.cfg.WLED.HighlightColourSuggestedReturn,
		HighlightDuration:              s.cfg.WLED.HighlightDuration,
		StatusColorMissing:             s.cfg.WLED.StatusColorMissing,
		StatusColorOverride:            s.cfg.WLED.StatusColorOverride,
		MDNSEnabled:                    mdnsEnabled,
	}
	if req.Brightness > 0 {
		settings.GlobalBrightness = req.Brightness
	}
	if req.ColorLocate != "" {
		settings.HighlightColorLocate = req.ColorLocate
	}
	if req.ColorReturn != "" {
		settings.HighlightColorReturn = req.ColorReturn
	}
	if req.ColourSuggestedReturn != "" {
		settings.HighlightColourSuggestedReturn = req.ColourSuggestedReturn
	}
	if req.HighlightDuration > 0 {
		settings.HighlightDuration = req.HighlightDuration
	}
	if req.ColorMissing != "" {
		settings.StatusColorMissing = req.ColorMissing
	}
	if req.ColorOverride != "" {
		settings.StatusColorOverride = req.ColorOverride
	}

	if err := s.store.SaveWLEDSettings(r.Context(), settings); err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: "failed to save WLED settings: " + err.Error()})
		return
	}

	prevBrightness := s.cfg.WLED.GlobalBrightness

	// Apply the persisted values at runtime
	s.cfg.WLED.GlobalBrightness = settings.GlobalBrightness
	s.cfg.WLED.HighlightColorLocate = settings.HighlightColorLocate
	s.cfg.WLED.HighlightColorReturn = settings.HighlightColorReturn
	s.cfg.WLED.HighlightColourSuggestedReturn = settings.HighlightColourSuggestedReturn
	s.cfg.WLED.HighlightDuration = settings.HighlightDuration
	s.cfg.WLED.StatusColorMissing = settings.StatusColorMissing
	s.cfg.WLED.StatusColorOverride = settings.StatusColorOverride

	// Push brightness to all controllers only when it actually changed
	// (fire-and-forget; avoids pointless network traffic — and error-log spam
	// from offline controllers — on colour-only saves).
	if s.wled != nil && settings.GlobalBrightness > 0 && prevBrightness != settings.GlobalBrightness {
		go func() {
			s.wled.SetGlobalBrightness(uint8(settings.GlobalBrightness))
		}()
	}

	// Notify connected clients so open canvases pick up the new colours live.
	if s.wsServer != nil {
		s.wsServer.broadcast("wled_settings_updated", s.wledSettingsMap())
	}

	log.Printf("WLED settings updated: brightness=%d, locate=%s, return=%s, suggestedReturn=%s, duration=%ds, missing=%s, override=%s",
		settings.GlobalBrightness, settings.HighlightColorLocate,
		settings.HighlightColorReturn, settings.HighlightColourSuggestedReturn,
		settings.HighlightDuration,
		settings.StatusColorMissing, settings.StatusColorOverride)

	jsonResponse(w, 200, APIResponse{Success: true})
}

// persistMDNSEnabled stores the discovery flag on the wled_settings singleton
// (the database is the source of truth across restarts; the MDNS_ENABLED env
// var only seeds a never-chosen flag), applies it to the runtime config, and
// restarts the discoverer (which also resets the in-memory registry, so
// re-enabling is a fresh sweep). Shared by the Settings toggle and the setup
// wizard. On restart failure both the row and the runtime flag roll back.
func (s *HTTPServer) persistMDNSEnabled(ctx context.Context, enabled bool) error {
	prev := s.cfg.MDNS.Enabled

	var settings *models.WLEDSettings
	if row, err := s.store.GetWLEDSettings(ctx); err != nil {
		return fmt.Errorf("read settings: %w", err)
	} else if row != nil {
		settings = row
	} else {
		// No row yet (a CouchDB database where the WLED panel was never saved):
		// seed the lighting fields from the runtime config so this first save
		// does not blank them.
		settings = &models.WLEDSettings{
			ID:                             1,
			GlobalBrightness:               s.cfg.WLED.GlobalBrightness,
			HighlightColorLocate:           s.cfg.WLED.HighlightColorLocate,
			HighlightColorReturn:           s.cfg.WLED.HighlightColorReturn,
			HighlightColourSuggestedReturn: s.cfg.WLED.HighlightColourSuggestedReturn,
			HighlightDuration:              s.cfg.WLED.HighlightDuration,
			StatusColorMissing:             s.cfg.WLED.StatusColorMissing,
			StatusColorOverride:            s.cfg.WLED.StatusColorOverride,
		}
	}
	prevFlag := settings.MDNSEnabled
	v := enabled
	settings.MDNSEnabled = &v

	if err := s.store.SaveWLEDSettings(ctx, settings); err != nil {
		return fmt.Errorf("save settings: %w", err)
	}

	s.cfg.MDNS.Enabled = enabled
	if s.discoverer != nil {
		if err := s.discoverer.Restart(); err != nil {
			settings.MDNSEnabled = prevFlag
			if serr := s.store.SaveWLEDSettings(ctx, settings); serr != nil {
				log.Printf("mDNS rollback save failed: %v", serr)
			}
			s.cfg.MDNS.Enabled = prev
			return fmt.Errorf("restart mDNS: %w", err)
		}
	}
	return nil
}

// handleUpdateMDNSSettings persists the mDNS discovery flag and applies it at
// runtime.
func (s *HTTPServer) handleUpdateMDNSSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodPut {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		// Pointer: absent means "not sent" (a bare {} must not disable).
		Enabled *bool `json:"enabled"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}
	if req.Enabled == nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "missing enabled"})
		return
	}

	if err := s.persistMDNSEnabled(r.Context(), *req.Enabled); err != nil {
		log.Printf("mDNS update failed: %v", err)
		jsonResponse(w, 500, APIResponse{Success: false, Error: "failed to update mDNS: " + err.Error()})
		return
	}

	log.Printf("mDNS discovery updated: enabled=%v", s.cfg.MDNS.Enabled)

	jsonResponse(w, 200, APIResponse{Success: true})
}

// destroyJob tracks a single in-flight staged database destroy. Only one may
// run at a time (single-writer); progress polls read it via the status route.
type destroyJob struct {
	done      bool
	step      int
	stepCount int
	label     string
	err       error
}

// handleDestroyAndReset wipes all data and returns to the setup wizard.
// A body of {"staged": true} starts an asynchronous staged destroy (202,
// progress via GET /api/settings/destroy/status); the default remains the
// synchronous one-shot.
func (s *HTTPServer) handleDestroyAndReset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodDelete {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var body struct {
		Staged bool `json:"staged"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
			return
		}
	}

	s.destroyJobMu.Lock()
	running := s.destroyJob != nil && !s.destroyJob.done
	s.destroyJobMu.Unlock()
	if running {
		jsonResponse(w, 409, APIResponse{Success: false, Error: "a staged destroy is already running"})
		return
	}

	log.Println("WARNING: Destroy & Reset requested — all data will be permanently erased")

	if body.Staged {
		s.destroyJobMu.Lock()
		job := &destroyJob{}
		s.destroyJob = job
		s.destroyJobMu.Unlock()
		go s.runStagedDestroy(job)
		jsonResponse(w, 202, APIResponse{Success: true, Data: map[string]bool{"started": true}})
		return
	}

	// Wipe all database data and reinitialize with fresh schema
	if err := s.store.Destroy(r.Context()); err != nil {
		log.Printf("Destroy & Reset failed: %v", err)
		jsonResponse(w, 500, APIResponse{Success: false, Error: "failed to destroy database: " + err.Error()})
		return
	}

	log.Println("Database successfully destroyed and reinitialized")

	jsonResponse(w, 200, APIResponse{Success: true})
}

// runStagedDestroy runs the staged destroy off the request context (the
// request ends when the 202 is written; the job must outlive it), reporting
// progress into the job record for status polls.
func (s *HTTPServer) runStagedDestroy(job *destroyJob) {
	err := s.store.DestroyStaged(context.Background(), func(step, total int, label string) {
		s.destroyJobMu.Lock()
		job.step = step
		job.stepCount = total
		job.label = label
		s.destroyJobMu.Unlock()
	})

	s.destroyJobMu.Lock()
	job.err = err
	job.done = true
	s.destroyJobMu.Unlock()
	if err != nil {
		log.Printf("Staged destroy failed: %v", err)
	} else {
		log.Println("Staged destroy completed — database reinitialized")
	}
}

// handleDestroyStatus reports the progress of the in-flight staged destroy.
// With no job started, everything is zero/false.
func (s *HTTPServer) handleDestroyStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Copy the fields under the lock; the destroy goroutine updates them
	// concurrently.
	s.destroyJobMu.Lock()
	data := map[string]any{
		"active":     false,
		"done":       false,
		"step":       0,
		"step_count": 0,
		"label":      "",
	}
	if job := s.destroyJob; job != nil {
		data["active"] = !job.done
		data["done"] = job.done
		data["step"] = job.step
		data["step_count"] = job.stepCount
		data["label"] = job.label
		if job.err != nil {
			data["error"] = job.err.Error()
		}
	}
	s.destroyJobMu.Unlock()
	jsonResponse(w, 200, APIResponse{Success: true, Data: data})
}
