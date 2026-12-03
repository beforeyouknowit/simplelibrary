<script>
  import './FullLibraryBackup.css';
  import { backupDownloadUrl, backupUploadUrl, prepareBackupRestore, commitBackupRestore } from '../lib/api.js';
  import MaskedIcon from './icons/MaskedIcon.svelte';
  import { hashFile, uploadBackupFile } from '../lib/backup-upload.js';
  import BackupReconciliation from './backup/BackupReconciliation.svelte';
  import BackupResultSummary from './backup/BackupResultSummary.svelte';

  let { onRestoreComplete = null, hideDownload = false } = $props();

  let backupFormat = $state('zip');
  let backupStarted = $state(false);

  let restorePhase = $state('idle');
  let restoreProgress = $state(0);
  let restoreError = $state(null);
  let restoreResult = $state(null);
  let restoring = $state(false);
  let restoreFileRef = $state(null);

  let restorePrep = $state(null);
  let ignoredShelves = $state([]);
  let ignoredBooks = $state([]);
  let ignoredImages = $state([]);

  function toggleShelf(uuid, ignore) {
    const base = ignore ? ignoredShelves.filter((u) => u !== uuid) : ignoredShelves;
    ignoredShelves = ignore ? [...base, uuid] : base;
  }

  function toggleRow(row, ignore) {
    const key = row.book_uuid || row.path;
    if (row.book_uuid) {
      const base = ignore ? ignoredBooks.filter((u) => u !== key) : ignoredBooks;
      ignoredBooks = ignore ? [...base, key] : base;
    } else {
      const base = ignore ? ignoredImages.filter((p) => p !== key) : ignoredImages;
      ignoredImages = ignore ? [...base, key] : base;
    }
  }

  function togglePhoto(path, ignore) {
    const base = ignore ? ignoredImages.filter((p) => p !== path) : ignoredImages;
    ignoredImages = ignore ? [...base, path] : base;
  }

  function keepAllRecon() {
    ignoredBooks = [];
    ignoredImages = [];
  }

  function ignoreAllHomeless() {
    ignoredBooks = (restorePrep?.books ?? []).filter((r) => r.book_uuid && rowHomeless(r)).map((r) => r.book_uuid);
  }

  function ignoreAllStrayImages() {
    const stray = (restorePrep?.books ?? []).filter((r) => !r.book_uuid).map((r) => r.path);
    ignoredImages = [...new Set([...ignoredImages, ...stray])];
  }

  function ignoreAllPhotos() {
    const photos = (restorePrep?.orphan_photos ?? []).map((i) => i.path);
    ignoredImages = [...new Set([...ignoredImages, ...photos])];
  }

  function rowHomeless(row) {
    if (!row.book_uuid || row.isbn_in_target) return false;
    return row.home_shelf_uuid === '' || ignoredShelves.includes(row.home_shelf_uuid);
  }

  function needsReconciliation() {
    if (!restorePrep) return true;
    return !(
      restorePrep.target_shelves === 0 &&
      (restorePrep.plan?.length ?? 0) === 0 &&
      (restorePrep.books?.length ?? 0) === 0 &&
      (restorePrep.orphan_photos?.length ?? 0) === 0
    );
  }

  async function commitRestore() {
    restorePhase = 'importing';
    restoring = true;
    try {
      restoreResult = await commitBackupRestore({
        sessionId: restorePrep?.session_id,
        ignoredShelfUuids: ignoredShelves,
        ignoredBookUuids: ignoredBooks,
        ignoredImagePaths: ignoredImages,
      });
      restorePhase = 'done';
    } catch (err) {
      restorePhase = 'error';
      restoreError = err.message || String(err);
    } finally {
      restoring = false;
    }
  }

  function handleRestoreFile(event) {
    const file = event.target.files[0];
    event.target.value = '';
    if (!file || restoring) return;

    restoreError = null;
    restoreResult = null;
    restorePrep = null;
    ignoredShelves = [];
    ignoredBooks = [];
    ignoredImages = [];
    restoreProgress = 0;

    (async () => {
      restoring = true;
      try {
        restorePhase = 'scanning';
        const sha = await hashFile(file, {
          onProgress: (sent, total) => {
            restoreProgress = total > 0 ? Math.round((sent / total) * 100) : 100;
          },
        });

        restorePhase = 'uploading';
        restoreProgress = 0;
        const uploadId = await uploadBackupFile(file, {
          endpoint: backupUploadUrl(),
          onProgress: (sent, total) => {
            restoreProgress = total > 0 ? Math.round((sent / total) * 100) : 100;
          },
        });

        restorePhase = 'reconciling';
        restorePrep = await prepareBackupRestore({ sha256: sha, uploadId });

        if (needsReconciliation()) {
          restoring = false;
        } else {
          await commitRestore();
        }
      } catch (err) {
        restorePhase = 'error';
        restoreError = err.message || String(err);
        restoring = false;
      }
    })();
  }

  function handleExportBackup() {
    const a = document.createElement('a');
    a.href = backupDownloadUrl(backupFormat);
    a.download = '';
    document.body.appendChild(a);
    a.click();
    document.body.removeChild(a);
    backupStarted = true;
  }
</script>

<section class="full-library-backup">
  <h4 class="icon-heading"><MaskedIcon name="database-download" size={hideDownload ? '16px' : '48px'} colorVar="--color-text-heading" /> Full Library Backup</h4>
  <p class="form-help form-help--import-export-panel">One single archive of everything in your SimpleLibrary — all configuration, books, cover images, and shelf photos are stored. Use this to create a complete backup you can restore on any SimpleLibrary install.</p>

  {#if !hideDownload}
    <div class="ie-actions">
      <select class="form-select backup-format-select" bind:value={backupFormat} aria-label="Backup file format">
        <option value="zip">.zip</option>
        <option value="targz">.tar.gz</option>
      </select>

      <button class="btn btn-secondary" onclick={handleExportBackup}>
        Download Backup
      </button>
    </div>

    {#if backupStarted}
      <div class="import-result">
        <p>Download started — the archive appears in your browser's download folder when it's done.</p>
      </div>
    {/if}
  {/if}

  <div class="ie-actions">
    <button type="button" class="btn btn-secondary" onclick={() => restoreFileRef?.click()} disabled={restoring}>
      Browse for SimpleLibrary backup file...
    </button>
    <input type="file" accept=".zip,.tar.gz,.gz,application/zip,application/gzip" onchange={handleRestoreFile} style="display:none" bind:this={restoreFileRef} aria-label="Restore backup file" />
  </div>

  {#if restoring}
    <div class="import-result">
      {#if restorePhase === 'scanning'}
        <p>Scanning your file… {restoreProgress}%</p>
      {:else if restorePhase === 'uploading'}
        <p>Uploading backup… {restoreProgress}%</p>
      {:else if restorePhase === 'importing'}
        <p>Importing your library…</p>
        <p class="form-help">This can take a while for a large backup — please keep this tab open.</p>
      {/if}
    </div>
  {:else if restorePhase === 'reconciling' && restorePrep}
    <BackupReconciliation
      {restorePrep}
      {ignoredShelves}
      {ignoredBooks}
      {ignoredImages}
      onToggleShelf={toggleShelf}
      onToggleRow={toggleRow}
      onTogglePhoto={togglePhoto}
      onKeepAll={keepAllRecon}
      onIgnoreAllHomeless={ignoreAllHomeless}
      onIgnoreAllStrayImages={ignoreAllStrayImages}
      onIgnoreAllPhotos={ignoreAllPhotos}
      onCommit={commitRestore}
    />
  {:else}
    <BackupResultSummary
      {restoreResult}
      {restoreError}
      {onRestoreComplete}
    />
  {/if}
</section>
