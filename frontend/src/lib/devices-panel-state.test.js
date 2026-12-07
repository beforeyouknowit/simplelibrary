import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import {
  DEVICES_PANEL_OPEN_KEY,
  readDevicesPanelOpen,
  persistDevicesPanelOpen,
} from './devices-panel-state.js';

// The accordion defaults open (adoption is its main job); a deliberate
// choice then wins across reloads. jsdom supplies localStorage; the
// unavailable-storage case is simulated with a throwing stub.
describe('devices-panel-state — accordion expanded/collapsed persistence', () => {
  beforeEach(() => {
    localStorage.clear();
    vi.unstubAllGlobals();
  });

  afterEach(() => {
    // Unstub first — the unavailable-storage stub has no clear().
    vi.unstubAllGlobals();
    localStorage.clear();
  });

  it('defaults to open when nothing is saved', () => {
    expect(readDevicesPanelOpen()).toBe(true);
  });

  it('honours a saved collapsed choice', () => {
    localStorage.setItem(DEVICES_PANEL_OPEN_KEY, 'false');
    expect(readDevicesPanelOpen()).toBe(false);
  });

  it('honours a saved open choice', () => {
    localStorage.setItem(DEVICES_PANEL_OPEN_KEY, 'true');
    expect(readDevicesPanelOpen()).toBe(true);
  });

  it('ignores an unrecognised saved value (falls back to open)', () => {
    localStorage.setItem(DEVICES_PANEL_OPEN_KEY, 'yes');
    expect(readDevicesPanelOpen()).toBe(true);
  });

  it('persistDevicesPanelOpen stores the boolean as a string', () => {
    persistDevicesPanelOpen(false);
    expect(localStorage.getItem(DEVICES_PANEL_OPEN_KEY)).toBe('false');
    persistDevicesPanelOpen(true);
    expect(localStorage.getItem(DEVICES_PANEL_OPEN_KEY)).toBe('true');
  });

  it('round-trips a deliberate toggle sequence', () => {
    expect(readDevicesPanelOpen()).toBe(true); // a fresh user lands open
    persistDevicesPanelOpen(false); // the user collapses it
    expect(readDevicesPanelOpen()).toBe(false);
    persistDevicesPanelOpen(true); // …then expands it again
    expect(readDevicesPanelOpen()).toBe(true);
  });

  it('survives unavailable storage (read defaults, persist no-ops)', () => {
    vi.stubGlobal('localStorage', {
      getItem: () => { throw new Error('storage unavailable'); },
      setItem: () => { throw new Error('storage unavailable'); },
    });
    expect(readDevicesPanelOpen()).toBe(true);
    expect(() => persistDevicesPanelOpen(false)).not.toThrow();
  });
});
