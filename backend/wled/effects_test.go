// Package wled — effects_test.go: the by-name effect resolver.
package wled

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// altTable stands in for a vendor-firmware effect table (the benched vendor
// build's ordering is the vendorEffectTable fixture in neutral_test.go):
// reordered/renamed relative to official WLED so that the same NAME maps to a
// different fx number per build.
var altTable = EffectTable{
	"Solid", "Blink", "Breathe", "Wipe", "Random Colors", "Rainbow", "Running",
}

func TestEffectTableIndexOf(t *testing.T) {
	if idx, ok := altTable.IndexOf("Running"); !ok || idx != 6 {
		t.Errorf("altTable.IndexOf(\"Running\") = %d, %v; want 6, true", idx, ok)
	}
	if idx, ok := altTable.IndexOf("running"); !ok || idx != 6 {
		t.Errorf("case-insensitive: IndexOf(\"running\") = %d, %v; want 6, true", idx, ok)
	}
	// The built-in alias: "Theater" and "Theatre" are the same effect under
	// different spellings.
	if idx, ok := StockEffects.IndexOf("Theater"); !ok || idx != 43 {
		t.Errorf("stock IndexOf(\"Theater\") (alias Theatre) = %d, %v; want 43, true", idx, ok)
	}
	if idx, ok := altTable.IndexOf("Theatre"); ok {
		t.Errorf("altTable.IndexOf(\"Theatre\") = %d, %v; want not found (absent from this table)", idx, ok)
	}
	if _, ok := altTable.IndexOf("NoSuchEffect"); ok {
		t.Error("IndexOf(\"NoSuchEffect\") = found; want not found")
	}
}

func TestIndexOfOrFallbackChain(t *testing.T) {
	// 1. Found on the build's own table (vendor ordering, not stock).
	if got := IndexOfOr(altTable, "Running", 99); got != 6 {
		t.Errorf("table hit: IndexOfOr = %d; want 6 (alt table)", got)
	}
	// 2. Absent from the build's table → the stock table.
	if got := IndexOfOr(altTable, "Theater", 99); got != 43 {
		t.Errorf("stock fallback: IndexOfOr = %d; want 43 (stock)", got)
	}
	// 3. Nowhere → the caller's fallback.
	if got := IndexOfOr(altTable, "NoSuchEffect", 7); got != 7 {
		t.Errorf("final fallback: IndexOfOr = %d; want 7", got)
	}
	// 4. A nil table (fetch failed) still resolves via the stock table.
	if got := IndexOfOr(nil, "Rainbow", 99); got != 4 {
		t.Errorf("nil table: IndexOfOr = %d; want 4 (stock Rainbow)", got)
	}
}

func TestFetchEffectsShapes(t *testing.T) {
	mk := func(t *testing.T, handler http.HandlerFunc) *httptest.Server {
		t.Helper()
		srv := httptest.NewServer(handler)
		t.Cleanup(srv.Close)
		return srv
	}
	client := &http.Client{}
	ctx := context.Background()

	// Bare array (official builds).
	srv := mk(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode([]string{"Solid", "Static", "Running"})
	})
	table, err := FetchEffects(ctx, client, srv.URL)
	if err != nil || len(table) != 3 || table[2] != "Running" {
		t.Errorf("bare array: got %v, %v", table, err)
	}

	// Object wrapper.
	srv = mk(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"effects": []string{"Solid", "Rainbow"}})
	})
	table, err = FetchEffects(ctx, client, srv.URL)
	if err != nil || len(table) != 2 || table[1] != "Rainbow" {
		t.Errorf("wrapped: got %v, %v", table, err)
	}

	// No endpoint at all → error (callers fall back to the stock table).
	srv = mk(t, func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	if _, err := FetchEffects(ctx, client, srv.URL); err == nil {
		t.Error("404: wanted an error, got nil")
	}

	// Unparseable payload → error.
	srv = mk(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("not json")) })
	if _, err := FetchEffects(ctx, client, srv.URL); err == nil {
		t.Error("garbage payload: wanted an error, got nil")
	}
}

func TestClientResolveCachesTheTable(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/json/effects" {
			http.NotFound(w, r)
			return
		}
		hits++
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(altTable)
	}))
	defer srv.Close()

	c := NewWLEDClient(srv.URL, "effects-fake")
	for i := 0; i < 3; i++ {
		if got := c.ResolveEffectIndex("Running", 2); got != 6 {
			t.Fatalf("resolution %d: got %d, want 6", i, got)
		}
	}
	if hits != 1 {
		t.Errorf("/json/effects fetched %d times for 3 resolutions; want 1 (cached)", hits)
	}
}

func TestClientResolveFallsBackToStockWhenNoTable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r) // the build serves no /json/effects
	}))
	defer srv.Close()

	c := NewWLEDClient(srv.URL, "no-table")
	// "Theater" misses nothing in the stock table (via the Theatre alias).
	if got := c.ResolveEffectIndex("Theater", 13); got != 43 {
		t.Errorf("stock fallback resolution = %d; want 43", got)
	}
}

func TestStockEffectsContainsSLEffects(t *testing.T) {
	for _, name := range []string{"Solid", "Theatre", "Rainbow", "Running"} {
		if _, ok := StockEffects.IndexOf(name); !ok {
			t.Errorf("StockEffects does not resolve %q — every effect SimpleLibrary selects by name must", name)
		}
	}
}
