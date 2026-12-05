// Test setup file for Vitest + Svelte 5
import { vi, beforeEach } from 'vitest';
import '@testing-library/jest-dom'; // Add matchers like toBeInTheDocument
import { JSDOM } from 'jsdom';

// Note: DEV_WLED_CONTROLLER_IP (the development bench WLED controller's IP,
// from the project .env) is injected into the test process by
// vitest.config.js — the vite import must stay out of this jsdom setup file.

// --- Web Storage compatibility (Node >= 23) ---------------------------------
// Modern Node ships its own experimental `localStorage` / `sessionStorage`
// globals, which return `undefined` unless the process is started with
// --localstorage-file. Vitest's jsdom environment only overrides window keys
// that do NOT already exist on the Node global, and `localStorage` is not in
// its override list — so on newer Node versions the tests see `undefined`
// storage (every `localStorage.clear()` in a beforeEach throws).
// When the current binding is unusable, rebind both to a working in-memory
// jsdom Storage. On older Node (no such globals) the binding already works
// and this is a no-op.
if (typeof window !== 'undefined') {
  const storageBroken = (name) => {
    try {
      const s = globalThis[name];
      return !s || typeof s.setItem !== 'function' || typeof s.clear !== 'function';
    } catch {
      return true;
    }
  };
  if (storageBroken('localStorage') || storageBroken('sessionStorage')) {
    const fresh = new JSDOM('<!doctype html>', { url: 'http://localhost/' });
    const bind = (name, value) =>
      Object.defineProperty(globalThis, name, { value, writable: true, configurable: true });
    if (storageBroken('localStorage')) bind('localStorage', fresh.window.localStorage);
    if (storageBroken('sessionStorage')) bind('sessionStorage', fresh.window.sessionStorage);
  }
}

// Mock fetch for all tests
global.fetch = vi.fn();

// Set a default mock implementation that returns success
// Individual tests can override this with fetch.mockResolvedValue(...)
global.fetch.mockResolvedValue({
  ok: true,
  json: () => Promise.resolve({}),
});

// Mock FileReader for import/export tests
class MockFileReader {
  constructor() {
    this.onload = null;
    this.onerror = null;
  }

  readAsText(file) {
    // Simulate async reading
    setTimeout(() => {
      this.result = file.content || '';
      if (this.onload) this.onload({ target: { result: this.result } });
    }, 0);
  }
}

global.FileReader = MockFileReader;

// Mock URL.createObjectURL and revokeObjectURL for download tests
global.URL.createObjectURL = vi.fn(() => 'blob:test-url');
global.URL.revokeObjectURL = vi.fn();

// Mock document.createElement for download tests
const originalCreateElement = document.createElement.bind(document);
document.createElement = vi.fn((...args) => {
  const el = originalCreateElement(...args);
  if (args[0] === 'a') {
    el.click = vi.fn();
  }
  return el;
});

// Reset mocks before each test — only clear calls, preserve implementations
beforeEach(() => {
  vi.clearAllMocks();
  // Re-establish the default fetch mock after clearAllMocks (which clears .mockResolvedValue)
  global.fetch.mockResolvedValue({
    ok: true,
    json: () => Promise.resolve({}),
  });
});
