package server_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	simplelib "simplelibrary/config"
	"simplelibrary/database"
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

// TestSettingsEndpoint_DatabaseObject covers the setup wizard's pre-fill
// object: the live backend badge value, the resolved SQLite path (only when
// the live backend is sqlite), the host/port/user pre-fill (persisted
// choice when it points at couchdb, else the environment), the presence-only
// password mask, and the server charset.
func TestSettingsEndpoint_DatabaseObject(t *testing.T) {
	store := newTestStore(t)

	cfg := &simplelib.Config{
		AppEnv: simplelib.AppEnvDevelopment,
		Database: simplelib.DatabaseConfig{
			Type:   "sqlite",
			SQLite: simplelib.SQLiteConfig{Path: "/var/lib/simplelibrary/simplelibrary.db"},
			CouchDB: simplelib.CouchDBConfig{
				Host:     "192.0.2.5",
				Port:     5984,
				User:     "envuser",
				Password: "envpass",
			},
			Charset: "utf-8",
		},
	}
	srv := server.NewHTTPServer(cfg, store, nil, nil)
	ts := httptest.NewServer(srv.Mux())
	defer ts.Close()
	ctx := context.Background()

	getDatabase := func() map[string]any {
		resp, err := http.Get(ts.URL + "/api/settings")
		if err != nil {
			t.Fatalf("GET /api/settings: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/settings status = %d, want 200", resp.StatusCode)
		}
		var out struct {
			Data map[string]any `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("decode settings: %v", err)
		}
		db, ok := out.Data["database"].(map[string]any)
		if !ok {
			t.Fatalf("settings.data.database missing or wrong type: %v", out.Data["database"])
		}
		return db
	}

	// No stored choice: the environment pre-fills; the live backend is the
	// badge; the password is masked, never cleartext.
	db := getDatabase()
	if db["type"] != "sqlite" {
		t.Errorf("type = %v, want sqlite (live backend)", db["type"])
	}
	if db["path"] != "/var/lib/simplelibrary/simplelibrary.db" {
		t.Errorf("path = %v, want the resolved SQLite path", db["path"])
	}
	if db["host"] != "192.0.2.5" || db["port"] != float64(5984) || db["user"] != "envuser" {
		t.Errorf("env pre-fill = host %v / port %v / user %v, want 192.0.2.5 / 5984 / envuser", db["host"], db["port"], db["user"])
	}
	if db["pass"] != "••••••" || db["pass_set"] != true {
		t.Errorf("masked pass = %v / pass_set %v, want •••••• / true", db["pass"], db["pass_set"])
	}
	if db["charset"] != "utf-8" {
		t.Errorf("charset = %v, want utf-8", db["charset"])
	}

	// A stored couchdb choice wins the pre-fill (DB wins over env); the live
	// backend is still sqlite, so the path stays.
	if err := store.SaveCouchDBConfig(ctx, &models.CouchDBConfig{
		Type: "couchdb", Host: "db.example", Port: 1234, User: "wizuser", Password: "wizpass",
	}); err != nil {
		t.Fatalf("SaveCouchDBConfig: %v", err)
	}
	db = getDatabase()
	if db["type"] != "sqlite" {
		t.Errorf("type = %v, want sqlite (the live backend doesn't change at runtime)", db["type"])
	}
	if db["host"] != "db.example" || db["port"] != float64(1234) || db["user"] != "wizuser" {
		t.Errorf("stored pre-fill = host %v / port %v / user %v, want the row's values", db["host"], db["port"], db["user"])
	}
	if db["pass"] != "••••••" || db["pass_set"] != true {
		t.Errorf("masked pass = %v / pass_set %v, want •••••• / true", db["pass"], db["pass_set"])
	}

	// The switch-back row (type sqlite) drops out of the pre-fill: the
	// environment values return (its password still masks).
	if err := store.SaveCouchDBConfig(ctx, &models.CouchDBConfig{Type: "sqlite"}); err != nil {
		t.Fatalf("SaveCouchDBConfig (switch-back): %v", err)
	}
	db = getDatabase()
	if db["host"] != "192.0.2.5" || db["user"] != "envuser" {
		t.Errorf("env pre-fill after switch-back = host %v / user %v, want the env values", db["host"], db["user"])
	}
	if db["pass"] != "••••••" || db["pass_set"] != true {
		t.Errorf("pass = %v / pass_set %v, want •••••• / true (the env's password)", db["pass"], db["pass_set"])
	}

	// A stored couchdb row with an empty password pre-fills an unmasked
	// (empty) field — the wizard will then ask for one.
	if err := store.SaveCouchDBConfig(ctx, &models.CouchDBConfig{
		Type: "couchdb", Host: "db2.example", Port: 9999, User: "wizuser2",
	}); err != nil {
		t.Fatalf("SaveCouchDBConfig (blank pass): %v", err)
	}
	db = getDatabase()
	if db["host"] != "db2.example" || db["port"] != float64(9999) || db["user"] != "wizuser2" {
		t.Errorf("pre-fill = host %v / port %v / user %v, want the row's values", db["host"], db["port"], db["user"])
	}
	if db["pass"] != "" || db["pass_set"] != false {
		t.Errorf("pass = %v / pass_set %v, want empty / false (no stored password)", db["pass"], db["pass_set"])
	}
}

// --- Staged destroy (the wizard's "Destroy old, start new") ---

// stagedDestroyFakeStore serves only the two methods the destroy endpoints
// touch: the WLED-settings merge at construction and the staged destroy
// itself (sleep + optional error make the in-flight window testable).
type stagedDestroyFakeStore struct {
	database.Store
	destroySleep time.Duration
	destroyErr   error
}

func (f *stagedDestroyFakeStore) GetWLEDSettings(ctx context.Context) (*models.WLEDSettings, error) {
	return nil, nil
}

func (f *stagedDestroyFakeStore) DestroyStaged(ctx context.Context, report func(step int, total int, label string)) error {
	if f.destroySleep > 0 {
		time.Sleep(f.destroySleep)
	}
	if f.destroyErr != nil {
		return f.destroyErr
	}
	report(1, 2, "Dropping the Books database")
	report(2, 2, "Reinitializing the library")
	return nil
}

func newStagedDestroyServer(t *testing.T, store database.Store) *httptest.Server {
	t.Helper()
	cfg := &simplelib.Config{
		AppEnv:   simplelib.AppEnvDevelopment,
		Database: simplelib.DatabaseConfig{Type: "sqlite", Charset: "utf-8"},
	}
	srv := server.NewHTTPServer(cfg, store, nil, nil)
	ts := httptest.NewServer(srv.Mux())
	t.Cleanup(ts.Close)
	return ts
}

func getJSONData(t *testing.T, url string) map[string]any {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	var out struct {
		Success bool           `json:"success"`
		Data    map[string]any `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode %s: %v", url, err)
	}
	return out.Data
}

// TestDestroyStatus_Idle: before any staged destroy, the status is all zeros.
func TestDestroyStatus_Idle(t *testing.T) {
	ts := newStagedDestroyServer(t, &stagedDestroyFakeStore{})

	data := getJSONData(t, ts.URL+"/api/settings/destroy/status")
	if data["active"] != false || data["done"] != false || data["step"] != float64(0) || data["step_count"] != float64(0) {
		t.Errorf("idle status = %v, want active=false done=false step=0", data)
	}
}

// TestDestroyStaged_Lifecycle: 202 start, 409 while running, then the poll
// surface reaches the final (reinitialize) step.
func TestDestroyStaged_Lifecycle(t *testing.T) {
	ts := newStagedDestroyServer(t, &stagedDestroyFakeStore{destroySleep: 150 * time.Millisecond})

	status, data, errMsg := postDatabaseJSON(t, ts, "/api/settings/destroy", `{"staged":true}`)
	if status != http.StatusAccepted || data["started"] != true {
		t.Fatalf("staged start = %d %v %q, want 202 {started:true}", status, data, errMsg)
	}

	status, _, errMsg = postDatabaseJSON(t, ts, "/api/settings/destroy", `{"staged":true}`)
	if status != http.StatusConflict {
		t.Errorf("second staged start while running = %d (%s), want 409", status, errMsg)
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		data = getJSONData(t, ts.URL+"/api/settings/destroy/status")
		if data["done"] == true {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("staged destroy did not finish: %v", data)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if data["step"] != float64(2) || data["step_count"] != float64(2) || data["label"] != "Reinitializing the library" {
		t.Errorf("final status = %v, want step 2/2 \"Reinitializing the library\"", data)
	}
}

// TestDestroyStaged_ErrorSurfaces: a failed destroy ends the job with the
// error visible to the progress poller.
func TestDestroyStaged_ErrorSurfaces(t *testing.T) {
	ts := newStagedDestroyServer(t, &stagedDestroyFakeStore{
		destroySleep: 50 * time.Millisecond,
		destroyErr:   fmt.Errorf("couchdb unreachable"),
	})

	if status, _, _ := postDatabaseJSON(t, ts, "/api/settings/destroy", `{"staged":true}`); status != http.StatusAccepted {
		t.Fatalf("staged start = %d, want 202", status)
	}

	deadline := time.Now().Add(5 * time.Second)
	var data map[string]any
	for {
		data = getJSONData(t, ts.URL+"/api/settings/destroy/status")
		if data["done"] == true {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("staged destroy did not finish: %v", data)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if data["error"] != "couchdb unreachable" {
		t.Errorf("status error = %v, want the destroy error", data)
	}
}

// TestMDNSSettingsEndpoint verifies the persistence chain for the discovery
// flag: POST → database row → runtime config → GET. The database is the
// source of truth across restarts; a bare {} must not disable.
func TestMDNSSettingsEndpoint(t *testing.T) {
	os.Setenv("APP_ENV", "development")
	os.Setenv("MDNS_ENABLED", "true")
	t.Cleanup(func() {
		os.Unsetenv("APP_ENV")
		os.Unsetenv("MDNS_ENABLED")
	})
	cfg, err := simplelib.NewConfig()
	if err != nil {
		t.Fatalf("NewConfig failed: %v", err)
	}

	store := newTestStore(t)
	srv := server.NewHTTPServer(cfg, store, nil, nil)
	ts := httptest.NewServer(srv.Mux())
	defer ts.Close()

	postMDNS := func(body string) int {
		resp, err := http.Post(ts.URL+"/api/settings/mdns", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatalf("POST /api/settings/mdns failed: %v", err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}

	getMDNSEnabled := func() (any, bool) {
		resp, err := http.Get(ts.URL + "/api/settings")
		if err != nil {
			t.Fatalf("GET /api/settings failed: %v", err)
		}
		defer resp.Body.Close()
		var out struct {
			Data struct {
				MDNS map[string]any `json:"mdns"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("decode settings: %v", err)
		}
		v, ok := out.Data.MDNS["enabled"]
		return v, ok
	}

	// The env var seeds the initial runtime value (the DB row is still unset).
	if got, _ := getMDNSEnabled(); got != true {
		t.Errorf("initial mdns.enabled = %v, want true (env-seeded)", got)
	}

	// A bare {} must not disable, and must not create a stored value.
	if got := postMDNS(`{}`); got != http.StatusBadRequest {
		t.Errorf("bare POST status = %d, want 400", got)
	}
	ws, err := store.GetWLEDSettings(context.Background())
	if err != nil {
		t.Fatalf("GetWLEDSettings failed: %v", err)
	}
	if ws.MDNSEnabled != nil {
		t.Errorf("MDNSEnabled = %v, want nil (a bare POST must not store)", *ws.MDNSEnabled)
	}

	// false is a meaningful value: it persists and flips the GET response.
	if got := postMDNS(`{"enabled":false}`); got != http.StatusOK {
		t.Fatalf("POST enabled=false status = %d, want 200", got)
	}
	ws, err = store.GetWLEDSettings(context.Background())
	if err != nil {
		t.Fatalf("GetWLEDSettings failed: %v", err)
	}
	if ws.MDNSEnabled == nil || *ws.MDNSEnabled {
		t.Errorf("DB MDNSEnabled = %v, want false", ws.MDNSEnabled)
	}
	if got, _ := getMDNSEnabled(); got != false {
		t.Errorf("mdns.enabled = %v, want false after the toggle", got)
	}

	// A WLED lighting save must carry the stored flag through, not blank it.
	putResp, err := http.Post(ts.URL+"/api/settings/wled", "application/json", strings.NewReader(`{"color_locate":"#123456"}`))
	if err != nil {
		t.Fatalf("POST /api/settings/wled failed: %v", err)
	}
	putResp.Body.Close()
	if putResp.StatusCode != http.StatusOK {
		t.Fatalf("wled POST status = %d, want 200", putResp.StatusCode)
	}
	ws, err = store.GetWLEDSettings(context.Background())
	if err != nil {
		t.Fatalf("GetWLEDSettings failed: %v", err)
	}
	if ws.MDNSEnabled == nil || *ws.MDNSEnabled {
		t.Errorf("MDNSEnabled after a lighting save = %v, want false (carried through)", ws.MDNSEnabled)
	}

	// Re-enabling flips the stored value back.
	if got := postMDNS(`{"enabled":true}`); got != http.StatusOK {
		t.Fatalf("POST enabled=true status = %d, want 200", got)
	}
	ws, err = store.GetWLEDSettings(context.Background())
	if err != nil {
		t.Fatalf("GetWLEDSettings failed: %v", err)
	}
	if ws.MDNSEnabled == nil || !*ws.MDNSEnabled {
		t.Errorf("DB MDNSEnabled = %v, want true after re-enable", ws.MDNSEnabled)
	}
}
