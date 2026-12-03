// ledStripTypes.js — the client-side mirror of the per-type LED tables the
// server ships in backend/wled/ratios.go (ratios) + the research round's
// defaults (agent-notes/led-strip-type-defaults.md: densities + currents).
//
// Keep the two in lockstep: the wizard's Strip Ratio step derives its options
// from this table, and the server validates/persists the confirmed ratio —
// a divergence would let the UI offer a choice the backend rejects.
//
// A WLED LED type code names a CHIP, not a physical construction: most
// digital chips are ONE surface-mount element per addressable pixel (1:1),
// the grouped 12/24 V families pack several emitters behind one chip
// (3:1 / 6:1 / 7:1), and independent-white ("RGBW"/"RGBIC") strips put
// separate white element(s) beside the RGB one.

// The era the server's join reports on every output (modern/legacy). An
// output without an era field (a pre-join client) is treated as modern.
export const ERA_MODERN = 'modern';
export const ERA_LEGACY = 'legacy';

// Physical:virtual ratio options per type code, per era. This mirrors
// backend/wled/ratios.go EXACTLY (same codes, same option lists) — codes
// absent here are assumed 1:1 by both sides.
const RATIO_TABLE = {
  [ERA_MODERN]: {
    16: [1, 3], // WS2811 RGB — voltage fork (5 V vs 12 V)
    17: [1, 2], // WS2811 WWA — independent white element(s)
    19: [1, 2], // WS2811 White
    20: [1], // WS2812B — single element
    21: [1, 2], // WS281x WWA — independent white element(s)
    28: [6], // FW1906/WS2811 RGBCCT — 6:1 on 24 V
    30: [1, 3, 6], // SK6812/WS2814 RGBW — single element or grouped
    31: [3, 6], // TM1814 RGBW
    32: [3, 6], // WS2805 RGBCCT
    33: [3, 6, 7], // TM1914 RGB
  },
  [ERA_LEGACY]: {
    2: [1], // WS2812 RGB
    3: [1], // SK6812 RGBW (5 V single element)
    4: [1, 2], // WS2812 WWA — independent white
    5: [1], // WS2801
    11: [1], // APA102
    12: [1], // LPD8806
  },
};

// Common physical LED densities per type (LEDs/m as packaging lists them) +
// a typical max current per ADDRESSABLE pixel (mA) for the estimate readout.
// Values are the research round's table; codes absent from either sub-map
// have no inference (the density fields stay optional-without-default).
const DENSITY_TABLE = {
  [ERA_MODERN]: {
    16: { densities: [30, 60], maxCurrentMA: 60 },
    17: { densities: [30, 60], maxCurrentMA: 60 },
    18: { densities: [30, 60], maxCurrentMA: 60 },
    19: { densities: [30, 60], maxCurrentMA: 60 },
    20: { densities: [30, 60, 144], maxCurrentMA: 60 },
    21: { densities: [30, 60], maxCurrentMA: 60 },
    22: { densities: [30, 60, 144], maxCurrentMA: 60 },
    23: { densities: [30, 60], maxCurrentMA: 60 },
    24: { densities: [30, 60], maxCurrentMA: 60 },
    25: { densities: [30, 60], maxCurrentMA: 60 },
    26: { densities: [30, 60, 144], maxCurrentMA: 50 },
    27: { densities: [60, 144], maxCurrentMA: 50 },
    28: { densities: [60], maxCurrentMA: 60 },
    29: { densities: [30, 60, 144], maxCurrentMA: 60 },
    30: { densities: [60], maxCurrentMA: 67 },
    31: { densities: [60, 72, 84], maxCurrentMA: 80 },
    32: { densities: [60], maxCurrentMA: 67 },
    33: { densities: [30, 60], maxCurrentMA: 60 },
    34: { densities: [30, 60], maxCurrentMA: 12 },
    50: { densities: [30, 60, 144], maxCurrentMA: 60 },
    51: { densities: [60, 144], maxCurrentMA: 50 },
    52: { densities: [30, 60, 144], maxCurrentMA: 60 },
    53: { densities: [30, 60], maxCurrentMA: 60 },
    54: { densities: [30, 60], maxCurrentMA: 60 },
  },
  [ERA_LEGACY]: {
    2: { densities: [30, 60], maxCurrentMA: 60 },
    3: { densities: [30, 60], maxCurrentMA: 60 },
    4: { densities: [30, 60], maxCurrentMA: 60 },
    5: { densities: [30, 60], maxCurrentMA: 60 },
    11: { densities: [60, 144], maxCurrentMA: 50 },
    12: { densities: [30, 60], maxCurrentMA: 60 },
  },
};

// The common packaging densities offered as quick picks (the user's list,
// highest first) — the select's [Custom…] option covers the rest.
export const COMMON_PACKAGING_DENSITIES = [144, 120, 100, 80, 60, 48, 30];
// Virtual (addressable) pixels per metre — the spec's number, typically the
// packaging density divided by the ratio; the tail (20/10) covers the
// grouped families at their usual densities.
export const COMMON_VIRTUAL_DENSITIES = [144, 120, 100, 80, 60, 48, 30, 20, 10];

const ONE = [1];

export function normalizeEra(era) {
  return era === ERA_LEGACY ? ERA_LEGACY : ERA_MODERN;
}

// The plausible ratios for a type code in an era, with a `known` flag
// (false = the table doesn't know the code; both sides assume 1:1).
export function ratioOptions(code, era = ERA_MODERN) {
  const table = RATIO_TABLE[normalizeEra(era)] || {};
  const options = table[code];
  return { options: options && options.length ? options : ONE, known: !!options };
}

// Mirrors backend/wled/ratios.go NeedsRatioConfirmation: the Strip Ratio
// step asks whenever the type is KNOWN and not the simple 1:1 construction
// (a multi-option family or a single non-1 ratio). Unknown types are
// assumed 1:1 and never asked.
export function needsRatioConfirmation(code, era = ERA_MODERN) {
  const { options, known } = ratioOptions(code, era);
  if (!known) return false;
  if (options.length > 1) return true;
  return options[0] !== 1;
}

// The density + current inference for a type (empty when the table has no
// entry — the density fields then have no inferred default).
export function densityInfo(code, era = ERA_MODERN) {
  const table = DENSITY_TABLE[normalizeEra(era)] || {};
  return table[code] || { densities: [], maxCurrentMA: null };
}

// The type name without its channel suffix: "SK6812/WS2814 RGBW" →
// "SK6812/WS2814", for the helper-text subject.
function baseName(typeName) {
  return String(typeName || 'this LED').replace(/\s+(RGBW|RGBCCT|RGB|WWA|White|CCT)\.?$/i, '').trim();
}

// The three helper paragraphs the Strip Ratio step renders (bold runs are
// **marked**; the component splits on the markers). The third line ends at
// the dropdown the wizard renders after it.
export function ratioHelperTexts(typeName, code, era = ERA_MODERN) {
  const base = baseName(typeName);
  const { options } = ratioOptions(code, era);
  const plural = `${base} strips`;

  let line2;
  if (options.includes(1) && options.includes(2) && options.length <= 2) {
    // The independent-white family: one or two physical elements per pixel.
    line2 = `**${base}** strips pair the RGB element with independent white LED element(s) — usually **1** or **2** physical elements per pixel.`;
  } else if (code === 16 || code === 17) {
    // The WS2811 voltage fork earns an explicit supply note.
    line2 = `**${base}** strips run **1** physical LED per virtual pixel on 5 V supplies, or groups of **3** on 12 V.`;
  } else if (options.length > 1) {
    // The user's own wording (2026-11-23): "…typically configured with
    // groups of **3** or **6** physical LEDs per virtual pixel." When 1 is
    // among the options (a single-element build under the same code, e.g.
    // the SK6812 half of the SK6812/WS2814 RGBW type), the groups list
    // drops it and a 5 V note covers it.
    const groups = options.filter((o) => o !== 1);
    line2 = `**${base}** strips are typically configured with groups of **${(groups.length ? groups : options).join('** or **')}** physical LEDs per virtual pixel${options.includes(1) ? ' (or a single LED element on 5 V builds)' : ''}.`;
  } else {
    line2 = `**${base}** strips are configured with **${options[0]}** physical LEDs per virtual pixel.`;
  }

  return {
    line1: `Your WLED output is configured for **${typeName} LEDs.**`,
    line2,
    line3: 'Please inspect your LED strip, and confirm your number of physical LEDs to virtual:',
  };
}

// The confirmed ratio as a number from the step's in-flight choice: the
// dropdown's option string (or 'custom' + the custom entry), validated to
// the 1..64 range WLED accepts. null when no (valid) choice is made yet.
export function parseRatioChoice(selection, customValue) {
  if (!selection) return null;
  const n = selection === 'custom' ? parseInt(customValue, 10) : parseInt(selection, 10);
  return Number.isFinite(n) && n >= 1 && n <= 64 ? n : null;
}

// The ratio the two spec numbers imply (packaging LEDs/m ÷ spec pixels/m),
// rounded — the Strip Ratio step's cross-check against the confirmed choice.
// null when either number is missing.
export function impliedRatio(ledsPerM, pxPerM) {
  if (!Number.isFinite(ledsPerM) || !Number.isFinite(pxPerM) || pxPerM <= 0) return null;
  const r = Math.round(ledsPerM / pxPerM);
  return r > 0 && r <= 64 ? r : null;
}
