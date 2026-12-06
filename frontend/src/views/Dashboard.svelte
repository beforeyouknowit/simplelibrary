<script>
  import './Dashboard.css';
  import { onMount } from 'svelte';
  import { stats as libraryStats } from '../lib/stores.js';
  import { getStats, stopAllAnimations } from '../lib/api.js';
  import BarcodeScanner from '../components/BarcodeScanner.svelte';
  import BookModal from '../components/BookModal.svelte';

  let { navigate = () => {} } = $props();

  // Fetch stats on mount so the dashboard shows real numbers immediately.
  // WebSocket updates from App.svelte will also update $libraryStats automatically.
  onMount(async () => {
    try {
      const data = await getStats();
      if (data.success && data.data) {
        libraryStats.set(data.data);
      }
    } catch (err) {
      console.error('Dashboard: failed to load stats:', err);
    }
  });

  // Add Book Modal state (the + Add Book button; app-wide scans are routed by
  // App.svelte's scan prompt instead of opening this modal directly).
  let showAddBookModal = $state(false);

  function openAddBookModal() {
    showAddBookModal = true;
  }

  function handleBookSaved() {
    // Modal auto-closes and resets; stats will be refreshed via WebSocket
  }

  // Dev-only bench kill switch (vite dev / non-test builds — same gate as the
  // BookModal circulation pair): settles EVERY registered WLED controller to
  // the neutral resting state (every effect stopped, all segments off, the
  // box rests black). Useful when a stuck pulse or a hand-armed WLED effect
  // is hiding the bench strips.
  // Dev-only (the vite dev server / development builds). Vite's DEV flag
  // is true for every non-production mode, so gate on MODE instead:
  // a staging build must not show a button that powers the user's strips.
  const DEV = import.meta.env.MODE === 'development';
  let stoppingLeds = $state(false);
  let ledsStatus = $state('');
  let ledsStatusKind = $state('');

  async function stopAllLeds() {
    if (stoppingLeds) return;
    stoppingLeds = true;
    ledsStatus = '';
    ledsStatusKind = '';
    try {
      const res = await stopAllAnimations('');
      if (res?.success) {
        ledsStatusKind = 'ok';
        ledsStatus = 'All controllers settled to the neutral rest (strips off).';
      } else {
        ledsStatusKind = 'err';
        ledsStatus = res?.error || 'Sorry, the controllers did not respond.';
      }
    } catch (err) {
      ledsStatusKind = 'err';
      ledsStatus = err?.message || 'Sorry, the controllers did not respond.';
    } finally {
      stoppingLeds = false;
    }
  }
</script>

<div class="dashboard dashboard-page">
  <h2>Dashboard</h2>

  <!-- Barcode Scanner Section -->
  <BarcodeScanner />

  <!-- Stats Grid -->
  <div class="stats-grid">
    <div class="stat-card">
      <span class="stat-value">{$libraryStats.total_shelves}</span>
      <span class="stat-label">Shelves</span>
    </div>
    <div class="stat-card">
      <span class="stat-value">{$libraryStats.total_books}</span>
      <span class="stat-label">Total Books</span>
    </div>
    <div class="stat-card">
      <span class="stat-value">{$libraryStats.checked_in}</span>
      <span class="stat-label">Checked In</span>
    </div>
    <div class="stat-card">
      <span class="stat-value">{$libraryStats.checked_out}</span>
      <span class="stat-label">Checked Out</span>
    </div>
    <div class="stat-card">
      <span class="stat-value">{$libraryStats.missing}</span>
      <span class="stat-label">Missing</span>
    </div>
    <button class="stat-card stat-card--clickable" onclick={() => navigate('inbox')}>
      <span class="stat-value">{$libraryStats.inbox_count}</span>
      <span class="stat-label">In Inbox</span>
    </button>
  </div>

  <!-- Quick Actions -->
  <section class="quick-actions">
    <h3>Quick Actions</h3>
    <div class="action-buttons">
      <button class="btn btn--dashboard btn-primary btn-primary--dashboard" onclick={openAddBookModal}>+ Add Book</button>
      <button class="btn btn--dashboard" onclick={() => navigate('checkin')}>Check In</button>
      <button class="btn btn--dashboard" onclick={() => navigate('inbox')}>Go to Inbox</button>
      <button class="btn btn--dashboard" onclick={() => navigate('checkout')}>Check Out</button>
      <button class="btn btn--dashboard" onclick={() => navigate('shelves')}>Manage Shelves & LEDs</button>
    </div>
  </section>

  {#if DEV}
    <!-- Dev-only (vite dev / non-test builds): settle every registered WLED
         controller to the neutral resting state. -->
    <section class="dev-actions">
      <button class="btn btn--dashboard dev-stop-leds" disabled={stoppingLeds} onclick={stopAllLeds}>
        Stop all LED strip animations
      </button>
      {#if ledsStatus}<span class="dev-actions-status {ledsStatusKind}">{ledsStatus}</span>{/if}
    </section>
  {/if}

  <!-- Add Book Modal -->
  <BookModal
    mode="add"
    bind:open={showAddBookModal}
    {navigate}
    onSaved={handleBookSaved}
  />
</div>


