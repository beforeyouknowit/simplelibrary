// Tests for the setup endpoint's re-run semantics: a {complete:false} POST
// must clear the completion flag WITHOUT blanking the library's name and
// timezone (the "Re-run Setup Wizard" button posts exactly that payload).
package server_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	simplelib "simplelibrary/config"
	"simplelibrary/server"
)

func postSetup(t *testing.T, ts *httptest.Server, body string) int {
	t.Helper()
	res, err := http.Post(ts.URL+"/api/setup", "application/json", bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatalf("POST /api/setup: %v", err)
	}
	defer res.Body.Close()
	io.Copy(io.Discard, res.Body)
	return res.StatusCode
}

func TestSetupReRunClearsFlagWithoutClobberingInfo(t *testing.T) {
	store := newTestStore(t)

	cfg := &simplelib.Config{AppEnv: simplelib.AppEnvDevelopment}
	srv := server.NewHTTPServer(cfg, store, nil, nil)
	ts := httptest.NewServer(srv.Mux())
	defer ts.Close()

	ctx := context.Background()

	// Seed the wizard's "Library Details" payload.
	if status := postSetup(t, ts, `{"name":"My Home Library","timezone":"America/Vancouver"}`); status != 200 {
		t.Fatalf("seed basic info: status %d", status)
	}
	// Complete the setup.
	if status := postSetup(t, ts, `{"complete":true}`); status != 200 {
		t.Fatalf("complete: status %d", status)
	}
	if cfg0, _ := store.GetLibraryConfig(ctx); !cfg0.SetupComplete {
		t.Fatal("setup_complete not set after {complete:true}")
	}

	// The button's exact payload: re-run, no name/timezone.
	if status := postSetup(t, ts, `{"complete":false}`); status != 200 {
		t.Fatalf("re-run: status %d", status)
	}

	cfg1, err := store.GetLibraryConfig(ctx)
	if err != nil {
		t.Fatalf("GetLibraryConfig: %v", err)
	}
	if cfg1.SetupComplete {
		t.Error("re-run did not clear setup_complete")
	}
	if cfg1.LibraryName != "My Home Library" {
		t.Errorf("re-run clobbered the library name: %q", cfg1.LibraryName)
	}
	if cfg1.Timezone != "America/Vancouver" {
		t.Errorf("re-run clobbered the timezone: %q", cfg1.Timezone)
	}

	// A partial basic-info payload keeps the other field.
	if status := postSetup(t, ts, `{"name":"Renamed"}`); status != 200 {
		t.Fatalf("rename: status %d", status)
	}
	cfg2, _ := store.GetLibraryConfig(ctx)
	if cfg2.LibraryName != "Renamed" {
		t.Errorf("name = %q, want Renamed", cfg2.LibraryName)
	}
	if cfg2.Timezone != "America/Vancouver" {
		t.Errorf("partial payload clobbered the timezone: %q", cfg2.Timezone)
	}
}
