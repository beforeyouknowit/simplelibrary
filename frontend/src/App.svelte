<script>
  import './AppShell.css';
  import { onMount, onDestroy } from 'svelte';
  import { stats, connected, wledControllerStatus, addModalOpen, returnConfirmOpen, theme } from './lib/stores.js';
  import { resolveTheme, applyTheme, persistTheme } from './lib/theme.js';
  import { getWLEDStatus, scanISBN } from './lib/api.js';

  // Import View Components
  import Dashboard from './views/Dashboard.svelte';
  import Books from './views/Books.svelte';
  import Inbox from './views/Inbox.svelte';
  import Shelves from './views/Shelves.svelte';
  import CheckOut from './views/CheckOut.svelte';
  import CheckIn from './views/CheckIn.svelte';
  import Locate from './views/Locate.svelte';
  import Settings from './views/Settings.svelte';
  import SetupWizard from './views/SetupWizard.svelte';
  import SidebarButton from './components/SidebarButton.svelte';
  import MaskedIcon from './components/icons/MaskedIcon.svelte';
  import ScanPromptModal from './components/ScanPromptModal.svelte';
  import BookModal from './components/BookModal.svelte';
  import { createScannerDetector, cleanBarcode, convertISBN10to13 } from './lib/barcode-scanner.js';

  let currentView = $state('dashboard');

  // Barcode scanner detection (keyboard wedge). The shared detector buffers
  // and validates the scan, then we re-dispatch it as a window event that
  // pages and the Edit Book modal listen for.
  let scannerActive = $state(false);
  let scannerTimeout = null;
  let scannerDetector = null;
  const SCANNER_INDICATOR_TIMEOUT_MS = 2000; // How long to show scanner active indicator

  function flashScannerActive() {
    scannerActive = true;
    if (scannerTimeout) clearTimeout(scannerTimeout);
    scannerTimeout = setTimeout(() => {
      scannerActive = false;
    }, SCANNER_INDICATOR_TIMEOUT_MS);
  }

  function handleScanDetected(code) {
    console.log('[Scanner] Barcode detected:', code);
    window.dispatchEvent(new CustomEvent('barcode-scanned', { detail: code }));
  }

  // --- App-level scan routing (the scan prompt) ---
  // Registered after the page/modal listeners (App is the root, so its
  // onMount runs last): surfaces that own a scan — an open Add Book modal
  // (addModalOpen), the Check In page, or an open ReturnConfirmationModal
  // awaiting its scan (returnConfirmOpen) — bail before we get here.
  // (Dynamically-mounted modals register their window listeners AFTER us,
  // so they signal ownership via the stores, not propagation order.)
  // For every other scan we resolve the code against the library and ask the
  // user what to do with it:
  //   known book   → [Show Book Details] [Go to Check-In] [Cancel]
  //   unknown book → [+ Add this Book] [Cancel]
  let promptState = $state(null); // { isbn, book } — book is null when unknown
  let promptBookMode = $state('add');
  let showPromptBook = $state(false);
  let promptBook = $state(null); // edit-mode data for the prompt's BookModal
  let promptScanRequest = $state(null); // add-mode scan for the prompt's BookModal

  const promptOpen = $derived(promptState !== null);

  async function handleAppScan(e) {
    if ($addModalOpen) return; // an open Add Book modal owns the scan
    if ($returnConfirmOpen) return; // an open ReturnConfirmationModal owns the scan
    if (currentView === 'checkin') return; // the Check In page owns its scans
    const code = typeof e.detail === 'string' ? cleanBarcode(e.detail) : '';
    if (code.length < 10) return;

    // Known vs new: raw code first (ISBN-10-only records), then the standard
    // 978 conversion for ISBN-10 codes — same convention as BookModal.
    let knownBook = null;
    try {
      const r1 = await scanISBN(code);
      if (r1?.success && r1.data?.book_uuid) knownBook = r1.data;
      if (!knownBook && /^\d{9}[\dX]$/.test(code)) {
        const conv = convertISBN10to13(code);
        if (conv) {
          const r2 = await scanISBN(conv);
          if (r2?.success && r2.data?.book_uuid) knownBook = r2.data;
        }
      }
    } catch (err) {
      console.error('[Scanner] failed to resolve scan against the library:', err);
      return;
    }

    promptState = { isbn: code, book: knownBook };
  }

  function closePrompt() {
    promptState = null;
  }

  function promptShowDetails() {
    if (!promptState?.book) return;
    promptBookMode = 'edit';
    promptBook = { ...promptState.book };
    promptScanRequest = null;
    showPromptBook = true;
    closePrompt();
  }

  function promptGoCheckIn() {
    currentView = 'checkin';
    closePrompt();
  }

  function promptAddBook() {
    promptBookMode = 'add';
    promptBook = null;
    promptScanRequest = { isbn: promptState?.isbn || '', n: Date.now() };
    showPromptBook = true;
    closePrompt();
  }

  function handlePromptBookSaved() {
    showPromptBook = false;
    if (promptBookMode === 'add') {
      // A freshly added book has no location yet, so it now sits in the Inbox
      // waiting to be stored — take the user there to place it.
      currentView = 'inbox';
    }
  }

  // Restore sidebar state from localStorage, defaulting to collapsed on mobile
  let sidebarCollapsed = $state(localStorage.getItem('sidebarCollapsed') === 'true');

  // --- Theme (light / dark) ---
  // main.js already applied the resolved choice to <html> before mount; the
  // store seeds from the same resolution rule (unit tests mount App without
  // main.js, so it is the boot-time source of truth there too).
  theme.set(resolveTheme());

  // The document attribute is what every colour consumer reads — the CSS
  // palettes via their [data-theme] selectors, the canvas colour helpers via
  // activeColourScheme(). Flipping the store flips the whole app.
  $effect(() => {
    applyTheme($theme);
  });

  // The toggle is the ONLY thing that persists a choice — a user who never
  // touches it keeps following their OS (see lib/theme.js).
  function toggleTheme() {
    const next = $theme === 'dark' ? 'light' : 'dark';
    persistTheme(next);
    theme.set(next);
  }

  // On mobile, buttons show icons-only when collapsed, full labels when expanded
  const buttonCollapsed = $derived(sidebarCollapsed);

  function persistSidebarState() {
    localStorage.setItem('sidebarCollapsed', String(sidebarCollapsed));
  }

  function checkMobile() {
    // Only auto-collapse on mobile if user hasn't explicitly set a preference
    const saved = localStorage.getItem('sidebarCollapsed');
    if (saved === null) {
      sidebarCollapsed = window.innerWidth < 600;
    }
  }

  let ws = null;
  let reconnectTimer = null;
  const RECONNECT_INTERVAL = 3000; // ms

  function connect() {
    if (ws && (ws.readyState === WebSocket.CONNECTING || ws.readyState === WebSocket.OPEN)) {
      return;
    }

    const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
    const wsUrl = `${protocol}//${window.location.host}/ws`;

    ws = new WebSocket(wsUrl);

    ws.onopen = () => {
      connected.set(true);
      console.log('WebSocket connected');
    };

    ws.onclose = (event) => {
      connected.set(false);
      console.log(`WebSocket closed (${event.code}). Reconnecting in ${RECONNECT_INTERVAL}ms...`);
      reconnectTimer = setTimeout(connect, RECONNECT_INTERVAL);
    };

    ws.onerror = (err) => {
      console.error('WebSocket error:', err);
    };

    ws.onmessage = (event) => {
      try {
        const msg = JSON.parse(event.data);
        handleMessage(msg);
      } catch (e) {
        console.error('Failed to parse WebSocket message:', e);
      }
    };
  }

  // The backend sends an array of {controller_uuid, name, connected}; the
  // store keeps a uuid → connected map for cheap per-controller lookups.
  function applyWLEDStatus(list) {
    const map = {};
    for (const s of list || []) {
      if (s && s.controller_uuid) map[s.controller_uuid] = !!s.connected;
    }
    wledControllerStatus.set(map);
  }

  function handleMessage(msg) {
    switch (msg.type) {
      case 'stats_updated':
        stats.set(msg.payload);
        break;
      case 'book_updated':
        break;
      case 'inbox_updated':
        break;
      case 'led_highlight_active':
        // Re-emit as a window event; canvases that host a locate animation's
        // container (e.g. the container details modal) listen for these to
        // drive the transient spine status indicator from the real animation
        // lifecycle rather than a client-side timer.
        window.dispatchEvent(
          new CustomEvent('led-highlight-active', { detail: msg.payload })
        );
        break;
      case 'led_highlight_done':
        window.dispatchEvent(
          new CustomEvent('led-highlight-done', { detail: msg.payload })
        );
        break;
      case 'wled_settings_updated':
        // Open canvases (e.g. the container details modal) re-resolve their
        // status-indicator / highlight colours from the new settings live.
        window.dispatchEvent(
          new CustomEvent('wled-settings-updated', { detail: msg.payload })
        );
        break;
      case 'wled_controller_status':
        // Live per-controller connection state (drives the container modal's
        // edge highlight, the devices panel, and the wizard's status dots).
        applyWLEDStatus(msg.payload);
        break;
      case 'wled_discovery_changed':
        // The server's discovery registry changed (a box appeared or moved,
        // was adopted/abandoned, or the registry reset): tell the Settings
        // page to re-fetch its controller lists so the discovered panel and
        // its ghost update live.
        window.dispatchEvent(
          new CustomEvent('wled-discovery-changed', { detail: msg.payload })
        );
        break;
      case 'scan_result':
        break;
      default:
        console.log('Unhandled WebSocket event:', msg.type);
    }
  }

  function send(eventType, payload) {
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(JSON.stringify({ type: eventType, payload }));
    } else {
      console.warn('WebSocket not connected — message dropped:', eventType);
    }
  }

  window.wsSend = send;

  // --- Setup wizard gate + #/wizard hash routing ---
  // The wizard is the only hash-routed view (sidebar navigation is
  // state-only). On a plain page load, an INCOMPLETE library lands on the
  // wizard. A #/wizard ON LOAD is honoured only while the library is still
  // incomplete: a stale hash left behind by a Re-run / Destroy & Reset the
  // user then completed differently (e.g. restored a backup from Settings
  // instead of the wizard) is cleared, and a complete library shows its
  // dashboard — otherwise the wizard re-appears on every reload, because
  // sidebar navigation never clears the hash. In-session hash changes are
  // honoured unconditionally (the "Re-run Setup Wizard" button relies on it).
  //
  // The flag alone is not always trustworthy — a library that predates the
  // wizard (development-era, or built purely via imports) may carry content
  // with a stale setup_complete=false. On a plain load (no hash) with a
  // stale flag, the gate therefore takes a content probe: an EMPTY library
  // is genuinely unwalked → wizard; a POPULATED one is obviously in use →
  // dashboard, plus a best-effort self-heal (POST /api/setup complete:true)
  // so the next boot is canonical and the established-install merge rule (a
  // Settings-page restore keeps the live identity) reads the right state.
  // The hash branch deliberately stays strict: an explicit #/wizard is an
  // intent (the Re-run flow sets it) and must not be overruled by content.
  function applyHashRoute() {
    const h = location.hash.replace(/^#\/?/, '');
    if (h === 'wizard') currentView = 'wizard';
  }

  function clearWizardHash() {
    if (location.hash.replace(/^#\/?/, '') === 'wizard') {
      history.replaceState(null, '', location.pathname);
    }
  }

  onMount(() => {
    window.addEventListener('hashchange', applyHashRoute);
    const h = location.hash.replace(/^#\/?/, '');
    if (h === 'wizard') {
      fetch('/api/config')
        .then((r) => r.json())
        .then((j) => {
          if (j?.success && j.data && !j.data.setup_complete) {
            currentView = 'wizard';
          } else {
            clearWizardHash(); // a stale hash on a complete library
          }
        })
        .catch(() => {
          // The probe failed (server hiccup): honour the explicit hash
          // rather than trapping the user on the dashboard.
          currentView = 'wizard';
        });
      return;
    }
    if (!location.hash) {
      fetch('/api/config')
        .then((r) => r.json())
        .then((j) => {
          if (!j?.success || !j.data) return; // probe failed: leave the default view
          if (j.data.setup_complete) return; // complete → dashboard (the default)
          // Stale flag: decide with a content probe (see the section comment).
          return fetch('/api/stats')
            .then((r) => r.json())
            .then((s) => {
              const d = s?.success ? s.data : null;
              const hasContent = !!d && (d.total_books > 0 || d.total_shelves > 0);
              if (!hasContent) {
                currentView = 'wizard';
                return;
              }
              currentView = 'dashboard';
              fetch('/api/setup', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ complete: true }),
              }).catch(() => {}); // best-effort: a failed write just re-checks next boot
            })
            .catch(() => {
              currentView = 'wizard'; // unverifiable → the gate's primary contract
            });
        })
        .catch(() => {});
    }
  });

  onMount(() => {
    connect();

    checkMobile();
    window.addEventListener('resize', checkMobile);

    scannerDetector = createScannerDetector({
      onScan: handleScanDetected,
      onActivity: flashScannerActive,
    });
    scannerDetector.start();

    window.addEventListener('barcode-scanned', handleAppScan);

    fetch('/api/stats')
      .then(r => r.json())
      .then((data) => {
        if (data.success) {
          stats.set(data.data);
        }
      })
      .catch(console.error);

    // Initial WLED controller connection statuses (live updates arrive via the
    // wled_controller_status WebSocket event in handleMessage).
    getWLEDStatus()
      .then((data) => applyWLEDStatus(data?.data))
      .catch(console.error);
  });

  onDestroy(() => {
    if (reconnectTimer) clearTimeout(reconnectTimer);
    if (ws) ws.close();
    if (scannerTimeout) clearTimeout(scannerTimeout);
    window.removeEventListener('resize', checkMobile);
    window.removeEventListener('barcode-scanned', handleAppScan);
    window.removeEventListener('hashchange', applyHashRoute);
    scannerDetector?.stop();
  });

  function handleNavClick({ iconName }) {
    console.log('[Nav] clicked:', iconName);
    const viewMap = {
      dashboard: 'dashboard',
      library: 'books',       // "My Library" maps to Books
      inbox: 'inbox',
      books: 'shelves',       // "Shelves & LEDs" maps to Shelves
      locate: 'locate',
      checkout: 'checkout',    // Check Out page
      return: 'checkin',       // Check In page
      settings: 'settings'
    };
    const view = viewMap[iconName];
    if (view) {
      currentView = view;
    } else {
      console.log(`[Nav] "${iconName}" not yet implemented`);
    }
  }

  function toggleSidebar() {
    sidebarCollapsed = !sidebarCollapsed;
    persistSidebarState();
  }
</script>

<div class="app-layout">
  <nav class="sidebar" class:collapsed={sidebarCollapsed}>
    <!-- Logo (top) — both SVGs are single-colour, so they render through a
         CSS mask + background fill (an <img> cannot be recoloured from CSS).
         The fill is --color-text-heading, which flips with the theme — the
         fixed white fill was invisible on the light palette's sidebar. -->
    <a href="/" class="logo">
      {#if sidebarCollapsed}
        <span class="logo-svg logo-svg--collapsed" role="img" aria-label="Simple Library"></span>
      {:else}
        <span class="logo-svg logo-svg--expanded" role="img" aria-label="The Simple Library with LED Navigation"></span>
      {/if}
    </a>

    <!-- Navigation Buttons (middle, flex: 1) -->
    <div class="nav-buttons nav-buttons--app" class:nav-collapsed={buttonCollapsed}>
      <SidebarButton
        label="Dashboard"
        iconName="dashboard"
        active={currentView === 'dashboard'}
        collapsed={buttonCollapsed}
        gradientTop="#bf00bf"
        gradientBottom="#550080"
        onClick={handleNavClick}
      />
      <SidebarButton
        label="My Library"
        iconName="library"
        active={currentView === 'books'}
        collapsed={buttonCollapsed}
        gradientTop="#bf0000"
        gradientBottom="#800000"
        onClick={handleNavClick}
      />
      <SidebarButton
        label="Shelves & LEDs"
        iconName="books"
        active={currentView === 'shelves'}
        collapsed={buttonCollapsed}
        gradientTop="#bf4000"
        gradientBottom="#802b00"
        onClick={handleNavClick}
      />
      <SidebarButton
        label="Locate"
        iconName="locate"
        active={currentView === 'locate'}
        collapsed={buttonCollapsed}
        gradientTop="#bf9f00"
        gradientBottom="#806a00"
        onClick={handleNavClick}
      />
      <SidebarButton
        label="Check Out"
        iconName="checkout"
        active={currentView === 'checkout'}
        collapsed={buttonCollapsed}
        gradientTop="#00bf34"
        gradientBottom="#008022"
        onClick={handleNavClick}
      />
      <SidebarButton
        label="Inbox"
        iconName="inbox"
        active={currentView === 'inbox'}
        collapsed={buttonCollapsed}
        gradientTop="#4db8bf"
        gradientBottom="#337b80"
        onClick={handleNavClick}
      />
      <SidebarButton
        label="Check In"
        iconName="return"
        active={currentView === 'checkin'}
        collapsed={buttonCollapsed}
        gradientTop="#0051bf"
        gradientBottom="#003580"
        onClick={handleNavClick}
      />
      <SidebarButton
        label="Settings"
        iconName="settings"
        active={currentView === 'settings'}
        collapsed={buttonCollapsed}
        gradientTop="#5a00bf"
        gradientBottom="#3b0080"
        onClick={handleNavClick}
      />
    </div>

    <!-- Connection Status (bottom area) -->
    <div class="connection-status">
      {#if $connected}
        <span class="status-dot status-dot--app connected"></span>
        {#if !sidebarCollapsed}<span>Live sync active</span>{/if}
      {:else}
        <span class="status-dot status-dot--app disconnected"></span>
        {#if !sidebarCollapsed}<span>Reconnecting...</span>{/if}
      {/if}
    </div>

    <!-- Scanner Status (bottom area) -->
    <div class="scanner-status">
      {#if scannerActive}
        <span class="status-dot status-dot--app scanning"></span>
        {#if !sidebarCollapsed}<span>Scanner active</span>{/if}
      {:else}
        <span class="status-dot status-dot--app idle"></span>
        {#if !sidebarCollapsed}<span>Scanner ready</span>{/if}
      {/if}
    </div>

    <!-- Theme Toggle (bottom area) — the icon/label name the mode you'll
         switch TO (sun / moon icon for the mode you'll be switching to). -->
    <button
      class="theme-toggle"
      onclick={toggleTheme}
      title={$theme === 'dark' ? 'Switch to light theme' : 'Switch to dark theme'}
    >
      <span class="theme-icon" aria-hidden="true">{#if $theme === 'dark'}<MaskedIcon name="sun" size="24px" />{:else}<MaskedIcon name="moon" size="24px" />{/if}</span>
      {#if !sidebarCollapsed}
        <span class="toggle-label toggle-label--app">{$theme === 'dark' ? 'Light mode' : 'Dark mode'}</span>
      {/if}
    </button>

    <!-- Collapse Toggle (bottom area) -->
    <button class="collapse-toggle" onclick={toggleSidebar} title={sidebarCollapsed ? 'Expand sidebar' : 'Collapse sidebar'}>
      <span class="toggle-label toggle-label--app">{sidebarCollapsed ? 'Expand' : 'Collapse'}</span>
    </button>
  </nav>

  <main class="content">
    {#if currentView === 'dashboard'}
      <Dashboard stats={$stats} navigate={(view) => currentView = view || 'dashboard'} />
    {:else if currentView === 'books'}
      <Books navigate={(view) => currentView = view || 'dashboard'} />
    {:else if currentView === 'inbox'}
      <Inbox navigate={(view) => currentView = view || 'dashboard'} />
    {:else if currentView === 'shelves'}
      <Shelves navigate={(view) => currentView = view || 'dashboard'} />
    {:else if currentView === 'checkout'}
      <CheckOut />
    {:else if currentView === 'checkin'}
      <CheckIn navigate={(view) => currentView = view || 'dashboard'} />
    {:else if currentView === 'locate'}
      <Locate />
    {:else if currentView === 'settings'}
      <Settings />
    {:else if currentView === 'wizard'}
      <SetupWizard onComplete={() => { currentView = 'dashboard'; clearWizardHash(); }} />
    {/if}
  </main>

  <!-- App-level scan prompt: the scan-routing UX (see handleAppScan) -->
  <ScanPromptModal
    open={promptOpen}
    isbn={promptState?.isbn || ''}
    book={promptState?.book || null}
    onShowDetails={promptShowDetails}
    onGoCheckIn={promptGoCheckIn}
    onAddBook={promptAddBook}
    onCancel={closePrompt}
  />

  <!-- App-level Book modal, opened by the scan prompt: "Show Book Details"
       (edit mode, data from the scan lookup) or "+ Add this Book" (add mode,
       seeded with the scanned ISBN). Works from any page. -->
  <BookModal
    mode={promptBookMode}
    bind:open={showPromptBook}
    bind:data={promptBook}
    bind:scanRequest={promptScanRequest}
    onSaved={handlePromptBookSaved}
  />
</div>


