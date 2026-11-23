package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	simplelib "simplelibrary/config"
	"simplelibrary/models"
	"simplelibrary/server"
)

func TestSettingsEndpoint(t *testing.T) {
	store := newTestStore(t)

	// Save initial config
	cfg := &models.LibraryConfig{
		LibraryName: "Test Library",
		Timezone:    "UTC",
		SortBy:      "title",
	}

	if err := store.SaveLibraryConfig(context.Background(), cfg); err != nil {
		t.Fatalf("SaveLibraryConfig failed: %v", err)
	}

	// Retrieve config
	retrieved, err := store.GetLibraryConfig(context.Background())
	if err != nil {
		t.Fatalf("GetLibraryConfig failed: %v", err)
	}

	if retrieved.LibraryName != "Test Library" {
		t.Errorf("LibraryName = %q, want 'Test Library'", retrieved.LibraryName)
	}

	if retrieved.Timezone != "UTC" {
		t.Errorf("Timezone = %q, want 'UTC'", retrieved.Timezone)
	}

	if retrieved.SortBy != "title" {
		t.Errorf("SortBy = %q, want 'title'", retrieved.SortBy)
	}

	// Update config
	retrieved.LibraryName = "Updated Library"
	if err := store.SaveLibraryConfig(context.Background(), retrieved); err != nil {
		t.Fatalf("SaveLibraryConfig update failed: %v", err)
	}

	updated, err := store.GetLibraryConfig(context.Background())
	if err != nil {
		t.Fatalf("GetLibraryConfig after update failed: %v", err)
	}

	if updated.LibraryName != "Updated Library" {
		t.Errorf("Updated LibraryName = %q, want 'Updated Library'", updated.LibraryName)
	}
}

// TestWLEDSettingsEndpoint verifies consistency across the whole chain:
// Settings page payload → PUT handler → database row → runtime config → GET
// response. The database is the source of truth; values absent from a PUT
// keep their current values.
func TestWLEDSettingsEndpoint(t *testing.T) {
	store := newTestStore(t)

	cfg := &simplelib.Config{
		WLED: simplelib.WLEDConfig{
			GlobalBrightness:     models.DefaultWLEDBrightness,
			HighlightColorLocate: models.DefaultWLEDColorLocate,
			HighlightColorReturn: models.DefaultWLEDColorReturn,
			HighlightDuration:    models.DefaultWLEDHighlightDuration,
			StatusColorMissing:   models.DefaultWLEDStatusMissing,
			StatusColorOverride:  models.DefaultWLEDStatusOverride,
		},
	}

	srv := server.NewHTTPServer(cfg, store, nil, nil)
	ts := httptest.NewServer(srv.Mux())
	defer ts.Close()

	type settingsBody struct {
		Success bool `json:"success"`
		Data    struct {
			WLED map[string]any `json:"wled"`
		} `json:"data"`
	}

	fetchSettings := func() settingsBody {
		var out settingsBody
		resp, err := http.Get(ts.URL + "/api/settings")
		if err != nil {
			t.Fatalf("GET /api/settings failed: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/settings status = %d, want 200", resp.StatusCode)
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("decode settings response: %v", err)
		}
		return out
	}

	// GET reflects the defaults (the seeded DB row equals the defaults here)
	first := fetchSettings()
	if !first.Success {
		t.Fatal("expected success = true")
	}
	if got := first.Data.WLED["color_locate"]; got != models.DefaultWLEDColorLocate {
		t.Errorf("color_locate = %v, want %q", got, models.DefaultWLEDColorLocate)
	}
	if got := first.Data.WLED["color_missing"]; got != models.DefaultWLEDStatusMissing {
		t.Errorf("color_missing = %v, want %q", got, models.DefaultWLEDStatusMissing)
	}
	if got := first.Data.WLED["color_override"]; got != models.DefaultWLEDStatusOverride {
		t.Errorf("color_override = %v, want %q", got, models.DefaultWLEDStatusOverride)
	}

	// PUT persists to the database and applies at runtime
	putResp, err := http.Post(ts.URL+"/api/settings/wled", "application/json",
		strings.NewReader(`{"color_locate":"#333333","color_missing":"#111111","color_override":"#222222"}`))
	if err != nil {
		t.Fatalf("PUT /api/settings/wled failed: %v", err)
	}
	defer putResp.Body.Close()
	if putResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT status = %d, want 200", putResp.StatusCode)
	}

	// The DB row holds the new values; fields absent from the request keep theirs
	ws, err := store.GetWLEDSettings(context.Background())
	if err != nil {
		t.Fatalf("GetWLEDSettings failed: %v", err)
	}
	if ws.HighlightColorLocate != "#333333" {
		t.Errorf("DB HighlightColorLocate = %q, want #333333", ws.HighlightColorLocate)
	}
	if ws.StatusColorMissing != "#111111" {
		t.Errorf("DB StatusColorMissing = %q, want #111111", ws.StatusColorMissing)
	}
	if ws.StatusColorOverride != "#222222" {
		t.Errorf("DB StatusColorOverride = %q, want #222222", ws.StatusColorOverride)
	}
	if ws.HighlightColorReturn != models.DefaultWLEDColorReturn {
		t.Errorf("DB HighlightColorReturn = %q, want unchanged %q", ws.HighlightColorReturn, models.DefaultWLEDColorReturn)
	}
	if ws.GlobalBrightness != models.DefaultWLEDBrightness {
		t.Errorf("DB GlobalBrightness = %d, want unchanged %d", ws.GlobalBrightness, models.DefaultWLEDBrightness)
	}

	// The runtime config follows the persisted values (GET returns them)
	second := fetchSettings()
	if got := second.Data.WLED["color_locate"]; got != "#333333" {
		t.Errorf("second GET color_locate = %v, want #333333", got)
	}
	if got := second.Data.WLED["color_missing"]; got != "#111111" {
		t.Errorf("second GET color_missing = %v, want #111111", got)
	}
	if got := second.Data.WLED["color_override"]; got != "#222222" {
		t.Errorf("second GET color_override = %v, want #222222", got)
	}
}

// TestLibrarySettings_OverflowRemovalMode verifies the shrink-overflow removal
// preference round-trips: GET exposes the stored value (falling back to the
// default), PUT validates and persists it.
func TestLibrarySettings_OverflowRemovalMode(t *testing.T) {
	store := newTestStore(t)

	srv := server.NewHTTPServer(&simplelib.Config{}, store, nil, nil)
	ts := httptest.NewServer(srv.Mux())
	defer ts.Close()

	getMode := func() (int, any) {
		resp, err := http.Get(ts.URL + "/api/settings")
		if err != nil {
			t.Fatalf("GET /api/settings: %v", err)
		}
		defer resp.Body.Close()
		var out struct {
			Success bool `json:"success"`
			Data    struct {
				Library map[string]any `json:"library"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("decode settings: %v", err)
		}
		return resp.StatusCode, out.Data.Library["overflow_removal_mode"]
	}

	putMode := func(mode string) int {
		body := `{"overflow_removal_mode":"` + mode + `"}`
		resp, err := http.Post(ts.URL+"/api/settings/library", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatalf("PUT /api/settings/library: %v", err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}

	// Fresh store: the seeded row carries the DB default.
	if status, got := getMode(); status != http.StatusOK || got != models.OverflowRemovalModePositional {
		t.Fatalf("initial mode = %v (status %d), want %q", got, status, models.OverflowRemovalModePositional)
	}

	if status := putMode(models.OverflowRemovalModePresentFirst); status != http.StatusOK {
		t.Fatalf("PUT present-first status = %d, want 200", status)
	}
	if status, got := getMode(); status != http.StatusOK || got != models.OverflowRemovalModePresentFirst {
		t.Fatalf("mode after PUT = %v (status %d), want %q", got, status, models.OverflowRemovalModePresentFirst)
	}
	if got, err := store.GetLibraryConfig(context.Background()); err != nil || got.OverflowRemovalMode != models.OverflowRemovalModePresentFirst {
		t.Errorf("DB row = %q (err=%v), want %q", got.OverflowRemovalMode, err, models.OverflowRemovalModePresentFirst)
	}

	// An invalid value is rejected and the stored value is untouched.
	if status := putMode("sideways"); status != http.StatusBadRequest {
		t.Fatalf("PUT invalid status = %d, want 400", status)
	}
	if status, got := getMode(); status != http.StatusOK || got != models.OverflowRemovalModePresentFirst {
		t.Errorf("mode after invalid PUT = %v (status %d), want %q", got, status, models.OverflowRemovalModePresentFirst)
	}
}

// TestLibrarySettings_CheckInAutoNavigate verifies the Display setting
// round-trips: GET exposes the stored boolean, an explicit false/true
// persists (pointer semantics), and an omitted field keeps the stored value.
func TestLibrarySettings_CheckInAutoNavigate(t *testing.T) {
	store := newTestStore(t)

	srv := server.NewHTTPServer(&simplelib.Config{}, store, nil, nil)
	ts := httptest.NewServer(srv.Mux())
	defer ts.Close()

	getFlag := func() (int, any) {
		resp, err := http.Get(ts.URL + "/api/settings")
		if err != nil {
			t.Fatalf("GET /api/settings: %v", err)
		}
		defer resp.Body.Close()
		var out struct {
			Success bool `json:"success"`
			Data    struct {
				Library map[string]any `json:"library"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("decode settings: %v", err)
		}
		return resp.StatusCode, out.Data.Library["checkin_auto_navigate"]
	}

	put := func(body string) int {
		resp, err := http.Post(ts.URL+"/api/settings/library", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatalf("POST /api/settings/library: %v", err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}

	// Fresh store: the display default is off.
	if status, got := getFlag(); status != http.StatusOK || got != false {
		t.Fatalf("initial checkin_auto_navigate = %v (status %d), want false", got, status)
	}

	if status := put(`{"checkin_auto_navigate":true}`); status != http.StatusOK {
		t.Fatalf("PUT true status = %d, want 200", status)
	}
	if status, got := getFlag(); status != http.StatusOK || got != true {
		t.Fatalf("after PUT true = %v (status %d), want true", got, status)
	}
	if got, err := store.GetLibraryConfig(context.Background()); err != nil || !got.CheckInAutoNavigate {
		t.Errorf("DB row CheckInAutoNavigate = %v (err=%v), want true", got.CheckInAutoNavigate, err)
	}

	// An explicit false persists (unlike an omitted field, which keeps the stored value).
	if status := put(`{"checkin_auto_navigate":false}`); status != http.StatusOK {
		t.Fatalf("PUT false status = %d, want 200", status)
	}
	if status, got := getFlag(); status != http.StatusOK || got != false {
		t.Errorf("after PUT false = %v (status %d), want false", got, status)
	}

	if status := put(`{"name":"My Library"}`); status != http.StatusOK {
		t.Fatalf("PUT other field status = %d, want 200", status)
	}
	if status, got := getFlag(); status != http.StatusOK || got != false {
		t.Errorf("after omitting the field = %v (status %d), want false (unchanged)", got, status)
	}
}

// TestLibrarySettings_SpineDisplay covers the Display preference that drives
// how much book-spine detail the Shelves canvas renders (aggregate view).
func TestLibrarySettings_SpineDisplay(t *testing.T) {
	store := newTestStore(t)

	srv := server.NewHTTPServer(&simplelib.Config{}, store, nil, nil)
	ts := httptest.NewServer(srv.Mux())
	defer ts.Close()

	getMode := func() (int, any) {
		resp, err := http.Get(ts.URL + "/api/settings")
		if err != nil {
			t.Fatalf("GET /api/settings: %v", err)
		}
		defer resp.Body.Close()
		var out struct {
			Success bool `json:"success"`
			Data    struct {
				Library map[string]any `json:"library"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("decode settings: %v", err)
		}
		return resp.StatusCode, out.Data.Library["spine_display"]
	}

	put := func(body string) int {
		resp, err := http.Post(ts.URL+"/api/settings/library", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatalf("POST /api/settings/library: %v", err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}

	// Fresh store: the display default is "selected".
	if status, got := getMode(); status != http.StatusOK || got != models.SpineDisplaySelected {
		t.Fatalf("initial spine_display = %v (status %d), want %q", got, status, models.SpineDisplaySelected)
	}

	if status := put(`{"spine_display":"all"}`); status != http.StatusOK {
		t.Fatalf("PUT all status = %d, want 200", status)
	}
	if status, got := getMode(); status != http.StatusOK || got != models.SpineDisplayAll {
		t.Fatalf("after PUT all = %v (status %d), want %q", got, status, models.SpineDisplayAll)
	}
	if got, err := store.GetLibraryConfig(context.Background()); err != nil || got.SpineDisplay != models.SpineDisplayAll {
		t.Errorf("DB row SpineDisplay = %q (err=%v), want %q", got.SpineDisplay, err, models.SpineDisplayAll)
	}

	// An unknown value is rejected and leaves the stored value untouched.
	if status := put(`{"spine_display":"everything"}`); status != http.StatusBadRequest {
		t.Fatalf("PUT invalid status = %d, want 400", status)
	}
	if status, got := getMode(); status != http.StatusOK || got != models.SpineDisplayAll {
		t.Errorf("after invalid PUT = %v (status %d), want %q (unchanged)", got, status, models.SpineDisplayAll)
	}

	// Omitting the field keeps the stored value.
	if status := put(`{"name":"My Library"}`); status != http.StatusOK {
		t.Fatalf("PUT other field status = %d, want 200", status)
	}
	if status, got := getMode(); status != http.StatusOK || got != models.SpineDisplayAll {
		t.Errorf("after omitting the field = %v (status %d), want %q (unchanged)", got, status, models.SpineDisplayAll)
	}
}
