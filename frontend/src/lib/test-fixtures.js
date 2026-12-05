// Fixtures shared by the unit-test suite.
//
// This module is imported by test files only — the production build never
// sees it, so it may read process.env (the bench controller's IP is
// injected into the test process by vitest.config.js from the project .env;
// the Go-side equivalent for the Go tests is backend/internal/devctl).

// The development bench WLED controller's base URL (http scheme, no port —
// WLED's default 80). When the .env value is unset the fallback is a
// documentation-range address (RFC 5737, 192.0.2.0/24 — reserved for
// documentation, never routed), so the suite never references a real
// machine. A scheme or trailing slash in the value is tolerated.
const ip =
  (typeof process !== 'undefined' && process.env.DEV_WLED_CONTROLLER_IP) || '192.0.2.50';

export const DEV_WLED_CONTROLLER_URL = `http://${ip.replace(/^https?:\/\//, '').replace(/\/+$/, '')}`;
