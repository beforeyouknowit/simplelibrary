// Package wled — effects_phase2_test.go: the persisted-table seeding path
// (the manager copies the controller row's captured table into the client
// cache, so no runtime fetch is needed for an already-captured box).
package wled

import (
	"testing"
)

func TestClientEffectTableSeeding(t *testing.T) {
	c := NewWLEDClient("http://127.0.0.1:1", "seed-fake") // never dialed in this test

	// A seeded table resolves against the SEED, not the (absent) device:
	// the client must not reach for /json/effects when it already has one.
	c.SetEffectTable(altTable) // "Running" sits at 6 on the alt table
	if got := c.ResolveEffectIndex("Running", 2); got != 6 {
		t.Errorf("seeded resolution = %d, want 6 (alt table, not the stock 2 / fallback)", got)
	}

	// A replacement re-resolves against the replacement.
	c.SetEffectTable(EffectTable{"Solid", "Running"})
	if got := c.ResolveEffectIndex("Running", 2); got != 1 {
		t.Errorf("post-replacement resolution = %d, want 1", got)
	}
}
