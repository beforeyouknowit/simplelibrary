// Handler-level tests for the effect-table endpoints: the adoption capture
// (one /json/effects GET, non-fatal) and the on-demand refresh route the
// LED wizard fires on open.
package server_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	simplelib "simplelibrary/config"
	"simplelibrary/database"
	"simplelibrary/models"
	"simplelibrary/server"
)

// newFakeEffectsDevice serves a WLED identity (/json) plus an /json/effects
// table — the minimal surface the capture/refresh paths read.
func newFakeEffectsDevice(t *testing.T, effectsBody string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/json", "/json/state":
			fmt.Fprint(w, `{"info":{"name":"WLED-Bench","ver":"16.0.1"},"state":{"on":false,"seg":[]}}`)
		case "/json/effects":
			fmt.Fprint(w, effectsBody)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// newLEDControllerTestServer builds a controller-endpoint test server with a
// real store and NO manager (the rows are the subject under test).
func newLEDControllerTestServer(t *testing.T, store database.Store) *httptest.Server {
	t.Helper()
	srv := server.NewHTTPServer(&simplelib.Config{}, store, nil, nil)
	ts := httptest.NewServer(srv.Mux())
	t.Cleanup(func() { ts.Close() })
	return ts
}

// adopt: a reachable device lands its effect table on the row; a device that
// serves no /json/effects endpoint adopts fine with an empty table (the stock
// table stays the resolution fallback).
func TestAdoptCapturesEffectTable(t *testing.T) {
	store := newTestStore(t)
	withTable := newFakeEffectsDevice(t, `["Solid","Blink","Running"]`)
	withoutTable := newFakeControllerDevice(t,
		`{"info":{"name":"WLED-NoFx","ver":"16.0.1"},"state":{"on":false,"seg":[]}}`,
		`{"hw":{"led":{"total":10,"ins":[{"start":0,"len":10,"pin":[16],"type":22}]}}}`)
	ts := newLEDControllerTestServer(t, store)

	for name, url := range map[string]string{"with-table": withTable.URL, "without-table": withoutTable.URL} {
		t.Run(name, func(t *testing.T) {
			status, body := postControllerJSON(t, ts.URL+"/api/led-controllers/adopt",
				fmt.Sprintf(`{"name":"%s Box","lan_url":"%s"}`, name, url))
			if status != 200 {
				t.Fatalf("adopt: status = %d, want 200 (error %q)", status, body.Error)
			}
			uuid, _ := body.Data["controller"].(map[string]any)["controller_uuid"].(string)
			if uuid == "" {
				t.Fatal("adopt response missing the controller uuid")
			}
			ctrl, err := store.GetLEDControllerByUUID(context.Background(), uuid)
			if err != nil {
				t.Fatalf("stored controller: %v", err)
			}
			if name == "with-table" {
				if len(ctrl.EffectTable) != 3 || ctrl.EffectTable[2] != "Running" {
					t.Errorf("stored EffectTable = %v, want the 3-entry table", ctrl.EffectTable)
				}
			} else if len(ctrl.EffectTable) != 0 {
				t.Errorf("stored EffectTable = %v, want empty (endpoint absent → stock fallback)", ctrl.EffectTable)
			}
		})
	}
}

// refresh: a reachable device re-reads and re-persists; an unreachable device
// 502s without touching the stored table; an unknown uuid 404s.
func TestRefreshLEDEffectTable(t *testing.T) {
	store := newTestStore(t)
	ctrl := &models.LEDController{
		Name:           "Bench Box",
		LANURL:         "http://127.0.0.1:1", // dead by default
		ControllerType: models.LEDControllerWLED,
		EffectTable:    []string{"Solid", "Theater"},
	}
	if err := store.CreateLEDController(context.Background(), ctrl); err != nil {
		t.Fatalf("create: %v", err)
	}
	ts := newLEDControllerTestServer(t, store)

	post := func(body string) (int, *controllerAPIResponse) {
		return postControllerJSON(t, ts.URL+"/api/led-controllers/effect-table/refresh", body)
	}
	body := func() (int, *controllerAPIResponse) {
		return post(fmt.Sprintf(`{"controller_uuid":"%s"}`, ctrl.ControllerUUID))
	}

	// Dead device → 502, stored table untouched.
	if status, out := body(); status != 502 {
		t.Fatalf("dead device: status = %d, want 502 (error %q)", status, out.Error)
	}
	if got, _ := store.GetLEDControllerByUUID(context.Background(), ctrl.ControllerUUID); len(got.EffectTable) != 2 {
		t.Errorf("stored table after failed refresh = %v, want the original 2 entries", got.EffectTable)
	}

	// Live device → 200 with the fresh table, persisted on the row.
	device := newFakeEffectsDevice(t, `["Solid","Blink","Breathe","Running"]`)
	ctrl.LANURL = device.URL
	if err := store.UpdateLEDController(context.Background(), ctrl); err != nil {
		t.Fatalf("repoint: %v", err)
	}
	status, out := body()
	if status != 200 {
		t.Fatalf("live device: status = %d, want 200 (error %q)", status, out.Error)
	}
	raw, _ := out.Data["effect_table"].([]any)
	if len(raw) != 4 {
		t.Errorf("response effect_table = %v, want 4 entries", raw)
	}
	if got, _ := store.GetLEDControllerByUUID(context.Background(), ctrl.ControllerUUID); len(got.EffectTable) != 4 {
		t.Errorf("stored table after refresh = %v, want the fresh 4-entry table", got.EffectTable)
	}

	// Unknown uuid → 404; missing uuid → 400.
	if status, _ := post(`{"controller_uuid":"nope"}`); status != 404 {
		t.Errorf("unknown uuid: status = %d, want 404", status)
	}
	if status, _ := post(`{}`); status != 400 {
		t.Errorf("missing uuid: status = %d, want 400", status)
	}
}
