<script>
  import './CoverCachePanel.css';
  import { listBooks, cacheCover as cacheCoverAPI, getCoverStats, clearOLCache, clearUserUploads } from '../lib/api.js';
  import MaskedIcon from './icons/MaskedIcon.svelte';

  let { coverCache = { enabled: false, path: './covers', cached_count: 0, ol_cached_count: 0, user_uploaded_count: 0, total_size_bytes: 0 } } = $props();

  let cachingInProgress = $state(false);
  let clearingCache = $state(false);
  let coversCached = $state(0);
  let totalBooksForCache = $state(0);

  function formatBytes(bytes) {
    if (bytes === 0) return '0 B';
    const k = 1024;
    const sizes = ['B', 'KB', 'MB', 'GB'];
    const i = Math.floor(Math.log(bytes) / Math.log(k));
    return parseFloat((bytes / Math.pow(k, i)).toFixed(1)) + ' ' + sizes[i];
  }

  async function handleCacheAllCovers() {
    cachingInProgress = true;
    coversCached = 0;
    totalBooksForCache = 0;

    try {
      const booksCtrl = new AbortController();
      const booksTimer = setTimeout(() => booksCtrl.abort(), 15000);

      let booksResult;
      try {
        booksResult = await listBooks();
      } finally {
        clearTimeout(booksTimer);
      }

      if (!booksResult.success || !booksResult.data) {
        console.error('Settings: failed to list books for caching');
        return;
      }

      totalBooksForCache = booksResult.data.length;

      for (const book of booksResult.data) {
        if (!book.isbn13) continue;
        // Don't skip books with empty cover_url — backend queries OpenLibrary when needed

        const cacheCtrl = new AbortController();
        const cacheTimer = setTimeout(() => cacheCtrl.abort(), 10000);

        try {
          const result = await cacheCoverAPI(book.isbn13);
          if (result.success) {
            coversCached++;
          }
        } catch (err) {
          console.error(`Settings: failed to cache cover for ${book.isbn13}`, err);
        } finally {
          clearTimeout(cacheTimer);
        }
      }

      const statsCtrl = new AbortController();
      const statsTimer = setTimeout(() => statsCtrl.abort(), 10000);

      try {
        const statsResult = await getCoverStats();
        if (statsResult.success) {
          const d = statsResult.data;
          coverCache.cached_count = d?.cached_count ?? 0;
          coverCache.total_size_bytes = d?.total_size_bytes ?? 0;
        }
      } catch (err) {
        console.error('Settings: failed to refresh cover stats', err);
      } finally {
        clearTimeout(statsTimer);
      }
    } catch (err) {
      console.error('Settings: handleCacheAllCovers error', err);
    } finally {
      cachingInProgress = false;
    }
  }

  async function handleClearOLCache() {
    if (!confirm('Clear all OpenLibrary cached covers? User-uploaded covers will be kept.')) {
      return;
    }

    clearingCache = true;

    try {
      const result = await clearOLCache();
      if (result.success) {
        coverCache.ol_cached_count = 0;
        await refreshStats();
      } else {
        alert(`Clear failed: ${result.error || 'Unknown error'}`);
      }
    } catch (err) {
      console.error('Settings: handleClearOLCache error', err);
      alert(`Clear failed: ${err.message}`);
    } finally {
      clearingCache = false;
    }
  }

  async function handleClearUserUploads() {
    if (!confirm('Clear all user-uploaded covers? OpenLibrary cached covers will be kept.')) {
      return;
    }

    clearingCache = true;

    try {
      const result = await clearUserUploads();
      if (result.success) {
        coverCache.user_uploaded_count = 0;
        await refreshStats();
      } else {
        alert(`Clear failed: ${result.error || 'Unknown error'}`);
      }
    } catch (err) {
      console.error('Settings: handleClearUserUploads error', err);
      alert(`Clear failed: ${err.message}`);
    } finally {
      clearingCache = false;
    }
  }

  async function refreshStats() {
    try {
      const statsResult = await getCoverStats();
      if (statsResult.success) {
        const d = statsResult.data;
        coverCache.cached_count = d?.cached_count ?? 0;
        coverCache.ol_cached_count = d?.ol_cached_count ?? 0;
        coverCache.user_uploaded_count = d?.user_uploaded_count ?? 0;
        coverCache.total_size_bytes = d?.total_size_bytes ?? 0;
      }
    } catch (err) {
      console.error('Settings: failed to refresh cover stats', err);
    }
  }
</script>

<section class="settings-section settings-section--cover-cache-panel">
  <div class="section-header">
    <h3 class="icon-heading"><MaskedIcon name="covers" size="48px" colorVar="--color-text-heading" /> Cover Image Cache</h3>
    <span class="section-description">Cache book cover images locally to reduce OpenLibrary API requests</span>
  </div>

  <div class="info-group">
    <div class="info-row">
      <span class="info-label">Status</span>
      <span class="info-value badge {coverCache.enabled ? 'badge-connected' : 'badge-disconnected'}">
        {coverCache.enabled ? 'Enabled' : 'Disabled'}
      </span>
    </div>
    <div class="info-row">
      <span class="info-label">Cache Directory</span>
      <span class="info-value code-path">{coverCache.path}</span>
    </div>
    <div class="info-row">
      <span class="info-label">Total Cached</span>
      <span class="info-value">{coverCache.cached_count || 0}</span>
    </div>
    <div class="info-row">
      <span class="info-label">OpenLibrary Cached</span>
      <span class="info-value">{coverCache.ol_cached_count || 0}</span>
    </div>
    <div class="info-row">
      <span class="info-label">User Uploaded</span>
      <span class="info-value">{coverCache.user_uploaded_count || 0}</span>
    </div>
    <div class="info-row">
      <span class="info-label">Disk Usage</span>
      <span class="info-value">{formatBytes(coverCache.total_size_bytes || 0)}</span>
    </div>
  </div>

  <p class="info-note">Cover caching is configured via the COVER_CACHE_ENABLED and COVER_CACHE_PATH environment variables. Changes require a restart.</p>

  <div class="form-actions form-actions--cover-cache-panel">
    {#if coverCache.enabled}
      <button class="btn btn--cover-cache-panel btn-secondary" onclick={handleCacheAllCovers} disabled={cachingInProgress}>
        {#if cachingInProgress}
          Caching... ({coversCached}/{totalBooksForCache})
        {:else}
          Cache Book Covers from OpenLibrary
        {/if}
      </button>
      <button class="btn btn--cover-cache-panel btn-warning btn-warning--cover-cache-panel" onclick={handleClearOLCache} disabled={clearingCache || cachingInProgress}>Clear OpenLibrary-Downloaded Covers</button>
      <button class="btn btn--cover-cache-panel btn-danger-clear" onclick={handleClearUserUploads} disabled={clearingCache || cachingInProgress}>Clear User-Uploaded Covers</button>
    {/if}
  </div>
</section>

