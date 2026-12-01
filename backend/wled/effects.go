// Package wled — effects.go: effect selection BY NAME, per build.
//
// Vendor WLED builds reorder and rename the effect list relative to official
// WLED: "Running" is registration 2 on official WLED but 15 on the vendor
// builds we have benched, whose table starts Blink/Breathe/Wipe/... A baked-in
// fx number therefore selects a DIFFERENT effect on different hardware (the
// old locate code shipped fx 13 thinking "color wave" — on the vendor table
// 13 is Theater). Every effect SimpleLibrary selects is looked up by name
// against the controller's own /json/effects table, with the stock WLED table
// and a final index fallback covering builds the lookup cannot resolve.
package wled

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// EffectTable is a controller's effect list in registration order — index i
// is the fx number effect i registers under on THAT build.
type EffectTable []string

// StockEffects is the official WLED effect list prefix, used as the fallback
// table when a build serves no /json/effects endpoint of its own. (It covers
// everything SimpleLibrary selects by name; vendor tables never need it.)
var StockEffects = EffectTable{
	"Solid", "Static", "Running", "Static Random", "Rainbow", "Rainbow Mix",
	"Rainbow Modes", "Rainbow Stripe", "Mime", "Twinkle", "Twinkle Random",
	"Flicker", "Blinks", "Blinks PS", "Christmas", "Snow", "Smoke", "Plasma",
	"Plasma+", "Marquee", "Marquee2", "Cyclone", "Bounce", "Fire", "Firewalk",
	"3D Fire", "Matrix", "1D Fire", "2D Fire", "Fire 2012", "1010", "Hyperion",
	"Hyperion2", "Scan", "Dual Scan", "Dual Tails", "Multi Tails", "Tails",
	"Fireworks", "Fireworks f2", "New Fireworks", "1010 + Fireworks", "Glitch",
	"Theatre", "Theatre+", "Bouncing Black", "Bouncing Black 2", "Pixels",
	"Pixel Rain", "Pixel Ripples", "Fireworks f3", "Laser Beams", "Pac-Man",
}

// effectAliases maps a canonical effect name (lower-case) to the alternative
// spellings builds use for the same visual effect.
var effectAliases = map[string][]string{
	"theater": {"theatre"},
}

// IndexOf returns the registration index of name on this table, matching
// case-insensitively against the name, any caller-supplied aliases, and the
// built-in alias set.
func (t EffectTable) IndexOf(name string, aliases ...string) (int, bool) {
	want := make(map[string]bool, 2+len(aliases))
	add := func(s string) {
		if s = strings.ToLower(strings.TrimSpace(s)); s != "" {
			want[s] = true
		}
	}
	add(name)
	for _, a := range aliases {
		add(a)
	}
	for canonical, alts := range effectAliases {
		if want[canonical] {
			for _, a := range alts {
				add(a)
			}
		}
	}
	for i, entry := range t {
		if want[strings.ToLower(entry)] {
			return i, true
		}
	}
	return 0, false
}

// IndexOfOr resolves name on table, then on StockEffects, then yields
// fallback. This is the one-stop lookup call sites use.
func IndexOfOr(table EffectTable, name string, fallback int, aliases ...string) int {
	if idx, ok := table.IndexOf(name, aliases...); ok {
		return idx
	}
	if idx, ok := StockEffects.IndexOf(name, aliases...); ok {
		return idx
	}
	return fallback
}

// FetchEffects reads the build's effect list from /json/effects. Official
// builds serve a bare array; some builds wrap it in an object.
func FetchEffects(ctx context.Context, httpClient *http.Client, baseURL string) (EffectTable, error) {
	body, err := getJSON(ctx, httpClient, strings.TrimSuffix(baseURL, "/")+"/json/effects")
	if err != nil {
		return nil, err
	}
	var bare []string
	if err := json.Unmarshal(body, &bare); err == nil {
		return bare, nil
	}
	var wrapped struct {
		Effects []string `json:"effects"`
	}
	if err := json.Unmarshal(body, &wrapped); err != nil {
		return nil, fmt.Errorf("unrecognised /json/effects payload from %s", baseURL)
	}
	if len(wrapped.Effects) == 0 {
		return nil, fmt.Errorf("empty effect table from %s", baseURL)
	}
	return wrapped.Effects, nil
}

// effectTable returns this client's cached effect table, fetching it from the
// controller on first use. A build that serves no table (or an unparseable
// one) is remembered as StockEffects so the endpoint is not hammered on every
// later lookup.
func (c *WLEDClient) effectTable() EffectTable {
	c.instance.effectMu.Lock()
	defer c.instance.effectMu.Unlock()
	if c.instance.effectTable == nil {
		if table, err := FetchEffects(context.Background(), c.httpClient, c.instance.URL); err == nil {
			c.instance.effectTable = table
		} else {
			c.instance.effectTable = StockEffects
		}
	}
	return c.instance.effectTable
}

// ResolveEffectIndex resolves an effect NAME to the fx number this controller
// registers it under (own table → stock table → fallback).
func (c *WLEDClient) ResolveEffectIndex(name string, fallback int) int {
	return IndexOfOr(c.effectTable(), name, fallback)
}
