import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { render, waitFor, fireEvent } from '@testing-library/svelte/svelte5';
import App from './App.svelte';

// App only imports these two from the API client.
vi.mock('../lib/api.js', () => ({
  getWLEDStatus: vi.fn().mockResolvedValue({ success: true, data: [] }),
  scanISBN: vi.fn().mockResolvedValue({ success: false }),
}));

// App opens a live WebSocket on mount — stub it so tests never dial out.
class FakeWebSocket {
  static CONNECTING = 0;
  static OPEN = 1;
  static instances = [];
  readyState = 1;
  addEventListener() {}
  removeEventListener() {}
  close() {}
  send() {}
  constructor() {
    FakeWebSocket.instances.push(this);
  }
}

// Stubbed /api responses. The setup gate reads /api/config (and, only for a
// stale flag, a content probe on /api/stats). statsData defaults to null =
// { success: false }, which reads as "no content" to the gate.
function stubFetch(configComplete, statsData = null) {
  const fetchMock = vi.fn((url) => {
    const respond = (obj) =>
      Promise.resolve({ ok: true, json: () => Promise.resolve(obj) });
    const u = String(url);
    if (u.includes('/api/config')) {
      return respond({
        success: true,
        data: { setup_complete: configComplete, library_name: 'Test', timezone: 'UTC' },
      });
    }
    if (u.includes('/api/stats')) {
      return respond(
        statsData === null
          ? { success: false } // keep the store's defaults
          : { success: true, data: statsData }
      );
    }
    return respond({ success: false });
  });
  vi.stubGlobal('fetch', fetchMock);
  return fetchMock;
}

describe('App — setup wizard gate + #/wizard routing', () => {
  beforeEach(() => {
    vi.stubGlobal('WebSocket', FakeWebSocket);
    // jsdom has no matchMedia (SidebarButton's mobile check).
    vi.stubGlobal('matchMedia', (query) => ({
      matches: false,
      media: query,
      addEventListener: () => {},
      removeEventListener: () => {},
      addListener: () => {},
      removeListener: () => {},
      dispatchEvent: () => false,
    }));
    window.location.hash = '';
  });

  afterEach(() => {
    window.location.hash = '';
    vi.unstubAllGlobals();
  });

  it('lands on the wizard when the library is not set up (plain page load)', async () => {
    const fetchMock = stubFetch(false);
    const { queryByText } = render(App);

    await waitFor(() => {
      expect(queryByText(/Setup Wizard/)).toBeInTheDocument();
    });
    // The gate must have asked the server.
    expect(fetchMock.mock.calls.some((c) => String(c[0]).includes('/api/config'))).toBe(true);
  });

  it('stays on the dashboard when setup is complete', async () => {
    stubFetch(true);
    const { queryByText, getByText } = render(App);

    // Let any async boot fetches settle, then assert the wizard never appeared.
    await new Promise((r) => setTimeout(r, 50));
    expect(queryByText(/Setup Wizard/)).not.toBeInTheDocument();
  });

  it('lands on the dashboard (and self-heals the flag) when the flag is stale but the library has content', async () => {
    // A development-era / pre-fix library: populated, but its setup_complete
    // flag was never set. The gate must not trap the user on the wizard.
    const fetchMock = stubFetch(false, {
      total_books: 9, total_shelves: 1, total_containers: 2,
      checked_in: 9, checked_out: 0, missing: 0, inbox_count: 0,
    });
    const { queryByText } = render(App);

    // Let the gate's content probe settle, then assert the wizard never appeared.
    await new Promise((r) => setTimeout(r, 50));
    expect(queryByText(/Setup Wizard/)).not.toBeInTheDocument();
    // The gate verified content…
    expect(fetchMock.mock.calls.some((c) => String(c[0]).includes('/api/stats'))).toBe(true);
    // …and self-healed it, so the next boot (and the established-install
    // merge rule) reads the canonical state.
    expect(fetchMock.mock.calls.some((c) => String(c[0]).includes('/api/setup'))).toBe(true);
  });

  it('lands on the wizard when the flag is stale and the library is empty', async () => {
    const fetchMock = stubFetch(false, {
      total_books: 0, total_shelves: 0, total_containers: 0,
      checked_in: 0, checked_out: 0, missing: 0, inbox_count: 0,
    });
    const { queryByText } = render(App);

    await waitFor(() => {
      expect(queryByText(/Setup Wizard/)).toBeInTheDocument();
    });
    // No self-heal for a genuinely empty library — the wizard is its home.
    expect(fetchMock.mock.calls.some((c) => String(c[0]).includes('/api/setup'))).toBe(false);
  });

  it('honours an explicit #/wizard hash on load when setup is incomplete', async () => {
    window.location.hash = '#/wizard';
    stubFetch(false);
    const { queryByText } = render(App);

    await waitFor(() => {
      expect(queryByText(/Setup Wizard/)).toBeInTheDocument();
    });
  });

  it('ignores a stale #/wizard hash on load when setup is complete (and clears it)', async () => {
    // A Destroy & Reset / Re-run sets this hash and then the user completed
    // setup differently (e.g. restored a backup): a reload must show the
    // library, not the wizard — and must clear the stale hash so the next
    // reload is clean too.
    window.location.hash = '#/wizard';
    stubFetch(true);
    const { queryByText } = render(App);

    await new Promise((r) => setTimeout(r, 50));
    expect(queryByText(/Setup Wizard/)).not.toBeInTheDocument();
    expect(window.location.hash).toBe('');
  });

  it('switches to the wizard when the hash changes (the Re-run Setup flow)', async () => {
    stubFetch(true);
    const { queryByText } = render(App);
    await new Promise((r) => setTimeout(r, 50));
    expect(queryByText(/Setup Wizard/)).not.toBeInTheDocument();

    window.location.hash = '#/wizard';
    window.dispatchEvent(new HashChangeEvent('hashchange'));

    await waitFor(() => {
      expect(queryByText(/Setup Wizard/)).toBeInTheDocument();
    });
  });
});

describe('App — theme toggle', () => {
  beforeEach(() => {
    vi.stubGlobal('WebSocket', FakeWebSocket);
    // jsdom has no matchMedia — stub an OS that prefers dark (SidebarButton
    // also queries it for its mobile check; the theme query is the only one
    // App itself makes).
    vi.stubGlobal('matchMedia', (query) => ({
      matches: false,
      media: query,
      addEventListener: () => {},
      removeEventListener: () => {},
      addListener: () => {},
      removeListener: () => {},
      dispatchEvent: () => false,
    }));
    localStorage.removeItem('theme');
    document.documentElement.removeAttribute('data-theme');
    window.location.hash = '';
  });

  afterEach(() => {
    window.location.hash = '';
    localStorage.removeItem('theme');
    document.documentElement.removeAttribute('data-theme');
    vi.unstubAllGlobals();
  });

  it('resolves to dark when no choice is saved and the OS prefers dark', async () => {
    stubFetch(true);
    render(App);
    await new Promise((r) => setTimeout(r, 50));
    expect(document.documentElement.dataset.theme).toBe('dark');
  });

  it('resolves to light when no choice is saved and the OS prefers light', async () => {
    vi.stubGlobal('matchMedia', (query) => ({
      matches: String(query).includes('light'),
      media: query,
      addEventListener: () => {},
      removeEventListener: () => {},
    }));
    stubFetch(true);
    render(App);
    await new Promise((r) => setTimeout(r, 50));
    expect(document.documentElement.dataset.theme).toBe('light');
  });

  it('prefers a saved choice over the OS preference on load', async () => {
    localStorage.setItem('theme', 'dark');
    vi.stubGlobal('matchMedia', (query) => ({
      matches: String(query).includes('light'),
      media: query,
      addEventListener: () => {},
      removeEventListener: () => {},
    }));
    stubFetch(true);
    render(App);
    await new Promise((r) => setTimeout(r, 50));
    expect(document.documentElement.dataset.theme).toBe('dark');
  });

  it('flips the document theme and persists the choice when clicked', async () => {
    stubFetch(true);
    const { getByTitle } = render(App);
    await new Promise((r) => setTimeout(r, 50));

    // Dark by default → the button offers the switch to light.
    expect(getByTitle('Switch to light theme')).toBeInTheDocument();

    fireEvent.click(getByTitle('Switch to light theme'));
    await new Promise((r) => setTimeout(r, 50));

    expect(document.documentElement.dataset.theme).toBe('light');
    expect(localStorage.getItem('theme')).toBe('light');
    // The button now offers the flip back.
    expect(getByTitle('Switch to dark theme')).toBeInTheDocument();

    fireEvent.click(getByTitle('Switch to dark theme'));
    await new Promise((r) => setTimeout(r, 50));

    expect(document.documentElement.dataset.theme).toBe('dark');
    expect(localStorage.getItem('theme')).toBe('dark');
  });
});

describe('App — live WLED discovery nudge', () => {
  beforeEach(() => {
    vi.stubGlobal('WebSocket', FakeWebSocket);
    FakeWebSocket.instances = [];
    vi.stubGlobal('matchMedia', (query) => ({
      matches: false,
      media: query,
      addEventListener: () => {},
      removeEventListener: () => {},
      addListener: () => {},
      removeListener: () => {},
      dispatchEvent: () => false,
    }));
    window.location.hash = '';
  });

  afterEach(() => {
    window.location.hash = '';
    vi.unstubAllGlobals();
  });

  it('re-emits wled_discovery_changed as a window event for the Settings page', async () => {
    stubFetch(true);
    render(App);
    await new Promise((r) => setTimeout(r, 50));

    expect(FakeWebSocket.instances.length).toBeGreaterThan(0);

    let received = null;
    const onNudge = (e) => {
      received = e.detail;
    };
    window.addEventListener('wled-discovery-changed', onNudge);

    // The backend broadcasts a reason-only nudge when its discovery registry changes.
    FakeWebSocket.instances[0].onmessage({
      data: JSON.stringify({ type: 'wled_discovery_changed', payload: { reason: 'discovered' } }),
    });

    expect(received).toEqual({ reason: 'discovered' });
    window.removeEventListener('wled-discovery-changed', onNudge);
  });
});
