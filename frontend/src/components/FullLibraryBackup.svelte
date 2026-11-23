<script>
  import './FullLibraryBackup.css';
  import { backupDownloadUrl, backupUploadUrl, prepareBackupRestore, commitBackupRestore } from '../lib/api.js';
  import MaskedIcon from './icons/MaskedIcon.svelte';
  import { hashFile, uploadBackupFile } from '../lib/backup-upload.js';

  // onRestoreComplete (optional): called when the user presses [Finish Setup]
  // on the Done screen. The Settings page passes nothing (the flow ends at
  // the summary); the setup wizard passes its completion handler, because a
  // successful universal restore IS setup completion — the backup's settings
  // were applied and every remaining step is skipped.
  //
  // hideDownload (optional): the setup-wizard pane is the RESTORE half of the
  // backup system, so it hides the format select + [Download Backup] (the
  // Settings panel renders both, host unchanged).
  let { onRestoreComplete = null, hideDownload = false } = $props();

  let backupFormat = $state('zip');
  let backupStarted = $state(false);

  // The restore flow: a small phase machine (Scanning → Uploading →
  // Reconciling → Importing → Done) over the hash + tus upload + the
  // prepare/commit endpoints. `restoring` is true only in the BUSY phases —
  // in Reconciling the flow pauses for the user's decisions, so the
  // decision buttons stay live.
  let restorePhase = $state('idle'); // idle | scanning | uploading | reconciling | importing | done | error
  let restoreProgress = $state(0);
  let restoreError = $state('');
  let restoreResult = $state(null);
  let restoring = $state(false);
  let restoreFileRef = $state(null);

  // The reconciliation decisions against the prepared backup. The server
  // validates each entry against the archive itself, so a stale or stray
  // entry is a no-op, never a deletion.
  let restorePrep = $state(null); // { session_id, target_shelves, plan, books, orphan_photos }
  let ignoredShelves = $state([]); // shelf UUIDs the user chose NOT to import (cascades)
  let ignoredBooks = $state([]); // book UUIDs the user chose NOT to import (any reconciliation row)
  let ignoredImages = $state([]); // stray image archive paths the user chose NOT to import (never copied)

  // The consolidated books-and-covers table: one row per backup book, then
  // one row per stray cover file. The rows arrive complete in the prepare
  // payload, so sorting and pagination are client-side — the same scheme
  // the Books view uses (not persisted: this is a transient review surface).
  const reconRows = $derived(restorePrep?.books ?? []);
  let reconSort = $state({ field: 'title', dir: 'asc' });
  let reconPageSize = $state(50); // 50 | 100 | 150 | 200 | 'all'
  let reconPage = $state(1);

  const reconTotalPages = $derived(
    reconPageSize === 'all' ? 1 : Math.max(1, Math.ceil(reconRows.length / reconPageSize))
  );
  $effect(() => {
    if (reconPage > reconTotalPages) reconPage = reconTotalPages;
  });

  function reconSortValue(row, field) {
    switch (field) {
      case 'title':
        return row.title || '\uffff';
      case 'authors':
        return row.authors || '\uffff';
      case 'isbn13':
        return row.isbn13 || '\uffff';
      case 'covers':
        return (row.cover_s ? 1 : 0) + (row.cover_m ? 1 : 0) + (row.cover_l ? 1 : 0);
      case 'reason':
        return row.reason || '\uffff';
      default:
        return rowDestination(row) || '\uffff';
    }
  }

  const sortedReconRows = $derived.by(() => {
    const { field, dir } = reconSort;
    return [...reconRows].sort((a, b) => {
      const va = reconSortValue(a, field);
      const vb = reconSortValue(b, field);
      if (typeof va === 'number' && typeof vb === 'number') {
        return dir === 'asc' ? va - vb : vb - va;
      }
      return dir === 'asc' ? String(va).localeCompare(String(vb)) : String(vb).localeCompare(String(va));
    });
  });

  const reconPageRows = $derived(
    reconPageSize === 'all'
      ? sortedReconRows
      : sortedReconRows.slice((reconPage - 1) * reconPageSize, reconPage * reconPageSize)
  );

  function toggleReconSort(field) {
    reconSort = reconSort.field === field
      ? { field, dir: reconSort.dir === 'asc' ? 'desc' : 'asc' }
      : { field, dir: 'asc' };
  }

  function reconSortArrow(field) {
    if (reconSort.field !== field) return '';
    return reconSort.dir === 'asc' ? '▲' : '▼';
  }

  // A backup book is "without a home" under the current shelf decisions
  // when its ISBN is not already in the library and its home does not
  // resolve (unlocated in the source, or the user ignored its shelf).
  function rowHomeless(row) {
    if (!row.book_uuid || row.isbn_in_target) return false;
    return row.home_shelf_uuid === '' || ignoredShelves.includes(row.home_shelf_uuid);
  }

  // Where the row will land: its current location when it already lives in
  // the library, its backup home when that shelf comes back, and the
  // awaiting-attention Inbox when it has no home. Stray cover rows have no
  // destination — their file lands in the cover cache or is never copied.
  function rowDestination(row) {
    if (!row.book_uuid) return '';
    if (row.isbn_in_target) return row.target_location || 'Inbox';
    if (rowHomeless(row)) return 'Inbox';
    return [row.shelf_letter ? `Shelf ${row.shelf_letter}` : '', row.home_container]
      .filter(Boolean)
      .join(' · ');
  }

  // One row's decision key: a book row is decided by its UUID, a stray cover
  // row by its archive path.
  function rowKey(row) {
    return row.book_uuid || row.path;
  }

  function rowIsIgnored(row) {
    return row.book_uuid ? ignoredBooks.includes(row.book_uuid) : ignoredImages.includes(row.path);
  }

  function toggleShelf(uuid, ignore) {
    const base = ignore ? ignoredShelves.filter((u) => u !== uuid) : ignoredShelves;
    ignoredShelves = ignore ? [...base, uuid] : base;
  }

  function toggleRow(row, ignore) {
    const key = rowKey(row);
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

  // Bulk actions over the table (large libraries have hundreds of rows).
  function keepAllRecon() {
    ignoredBooks = [];
    ignoredImages = [];
  }

  function ignoreAllHomeless() {
    ignoredBooks = reconRows.filter((r) => r.book_uuid && rowHomeless(r)).map((r) => r.book_uuid);
  }

  function ignoreAllStrayImages() {
    const stray = reconRows.filter((r) => !r.book_uuid).map((r) => r.path);
    ignoredImages = [...new Set([...ignoredImages, ...stray])];
  }

  function ignoreAllPhotos() {
    const photos = (restorePrep?.orphan_photos ?? []).map((i) => i.path);
    ignoredImages = [...new Set([...ignoredImages, ...photos])];
  }

  // A fresh install with nothing to decide (no shelves anywhere, no
  // reconciliation rows, no orphaned photos) skips the decision UI and
  // imports straight away — everything lands, nothing is ignored.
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
    // `restoring` alone is the guard: in the busy phases (scanning / uploading
    // / importing) an in-flight flow must not be interrupted mid-transfer, but
    // in Reconciling / Done a re-pick is exactly what the button offers — it
    // resets the review and starts over (safe: the prior prepare wrote
    // nothing to the library).
    if (!file || restoring) return;

    restoreError = '';
    restoreResult = null;
    restorePrep = null;
    ignoredShelves = [];
    ignoredBooks = [];
    ignoredImages = [];
    reconSort = { field: 'title', dir: 'asc' };
    reconPage = 1;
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
          restoring = false; // the decision UI takes over until the user confirms
        } else {
          await commitRestore(); // a fresh install with nothing to decide imports straight away
        }
      } catch (err) {
        restorePhase = 'error';
        restoreError = err.message || String(err);
        restoring = false;
      }
    })();
  }

  function handleExportBackup() {
    // A programmatic <a download> click: the browser handles the (potentially
    // multi-GB) transfer natively without leaving the page.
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
  <!-- In the setup wizard (hideDownload) the pane keeps the standard header
       size; the Settings section header is the larger one. -->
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
    <!-- The chooser stays available in every non-busy phase (the flow pauses
         in Reconciling and rests on Done): picking a different archive simply
         restarts the flow — the previous prepare wrote nothing, and its
         server session reclaims itself. -->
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
    <div class="import-result recon">
      <p>Review the backup before importing — <strong>nothing has changed yet</strong>.</p>

      {#if restorePrep.plan?.length}
        <h5 class="recon-heading">Shelves in the backup ({restorePrep.plan.length})</h5>
        {#if restorePrep.target_shelves > 0}
          <p class="form-help">Shelves already in your library update in place; new ones are added. Ignoring a shelf skips it, its containers, and its LED mappings — its books become orphans, and are sent to the Inbox.</p>
        {:else}
          <p class="form-help">This library has no shelves yet — every backup shelf will be added unless you ignore it.</p>
        {/if}
        <div class="orphan-scroll">
          <table class="recon-table">
            <thead>
              <tr><th>Letter</th><th>Description</th><th>Containers</th><th>Books</th><th>Status</th><th></th></tr>
            </thead>
            <tbody>
              {#each restorePrep.plan as shelf (shelf.shelf_uuid)}
                <tr class={ignoredShelves.includes(shelf.shelf_uuid) ? 'recon-row-ignored' : ''}>
                  <td>{shelf.letter || '—'}</td>
                  <td>{shelf.description || '—'}</td>
                  <td>{shelf.containers}</td>
                  <td>{shelf.books}</td>
                  <td>{#if shelf.in_target}In your library{:else if shelf.letter_conflict}⚠ Letter in use{:else}New{/if}</td>
                  <td class="row-actions">
                    <button type="button" class="toggle-btn {!ignoredShelves.includes(shelf.shelf_uuid) ? 'is-active is-positive' : ''}" aria-pressed={!ignoredShelves.includes(shelf.shelf_uuid)} onclick={() => toggleShelf(shelf.shelf_uuid, false)}>Import</button>
                    <button type="button" class="toggle-btn {ignoredShelves.includes(shelf.shelf_uuid) ? 'is-active is-negative' : ''}" aria-pressed={ignoredShelves.includes(shelf.shelf_uuid)} onclick={() => toggleShelf(shelf.shelf_uuid, true)}>Ignore</button>
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      {/if}

      <h5 class="recon-heading">Books &amp; covers in the backup ({reconRows.length})</h5>
      <p class="form-help">
        <strong>[Keep]</strong> imports the book (or updates the existing one) and copies its covers; <strong>[Ignore]</strong> skips it.
        A row with a blank title is a cover file that matches no book — ignoring it leaves the file un-copied.
        Destination updates live as you decide on the shelves above.
      </p>
      <div class="ie-actions recon-bulk-row">
        <button type="button" class="btn btn-secondary recon-bulk" onclick={keepAllRecon}>Keep all</button>
        <button type="button" class="btn btn-secondary recon-bulk" onclick={ignoreAllHomeless} disabled={!reconRows.some((r) => r.book_uuid && rowHomeless(r))}>Ignore all without a home</button>
        <button type="button" class="btn btn-danger-tinted recon-bulk" onclick={ignoreAllStrayImages} disabled={!reconRows.some((r) => !r.book_uuid)}>Ignore all unmatched images</button>
      </div>
      <div class="orphan-scroll recon-scroll">
        <table class="recon-table recon-books">
          <thead>
            <tr>
              <th class="sortable" onclick={() => toggleReconSort('title')}>Title {reconSortArrow('title')}</th>
              <th class="sortable" onclick={() => toggleReconSort('authors')}>Author(s) {reconSortArrow('authors')}</th>
              <th class="sortable" onclick={() => toggleReconSort('isbn13')}>ISBN {reconSortArrow('isbn13')}</th>
              <th class="sortable" onclick={() => toggleReconSort('covers')}>Covers (S/M/L) {reconSortArrow('covers')}</th>
              <th class="sortable" onclick={() => toggleReconSort('reason')}>Reason {reconSortArrow('reason')}</th>
              <th class="sortable" onclick={() => toggleReconSort('destination')}>Destination {reconSortArrow('destination')}</th>
              <th></th>
            </tr>
          </thead>
          <tbody>
            {#each reconPageRows as row (rowKey(row))}
              <tr class={rowIsIgnored(row) ? 'recon-row-ignored' : ''}>
                <td>{row.title || ''}</td>
                <td>{row.authors || ''}</td>
                <td>{row.book_uuid ? row.isbn13 || '' : ''}</td>
                <td class="covers-cell">
                  <span class="cov {row.cover_s ? '' : 'off'}" title="Small cover">{row.cover_s ? '✅' : '❌'}</span>
                  <span class="cov {row.cover_m ? '' : 'off'}" title="Medium cover">{row.cover_m ? '✅' : '❌'}</span>
                  <span class="cov {row.cover_l ? '' : 'off'}" title="Large cover">{row.cover_l ? '✅' : '❌'}</span>
                </td>
                <td>{row.reason || ''}</td>
                <td class="recon-dest">{rowDestination(row) || ''}</td>
                <td class="row-actions">
                  <button type="button" class="toggle-btn {!rowIsIgnored(row) ? 'is-active is-positive' : ''}" aria-pressed={!rowIsIgnored(row)} onclick={() => toggleRow(row, false)}>Keep</button>
                  <button type="button" class="toggle-btn {rowIsIgnored(row) ? 'is-active is-negative' : ''}" aria-pressed={rowIsIgnored(row)} onclick={() => toggleRow(row, true)}>Ignore</button>
                </td>
              </tr>
            {/each}
            {#if reconRows.length === 0}
              <tr><td colspan="7">No books or cover files in this backup.</td></tr>
            {/if}
          </tbody>
        </table>
      </div>
      <div class="recon-pagination">
        <select class="form-select recon-page-size" bind:value={reconPageSize} aria-label="Rows per page">
          <option value={50}>50</option>
          <option value={100}>100</option>
          <option value={150}>150</option>
          <option value={200}>200</option>
          <option value="all">All</option>
        </select>
        <button type="button" class="btn btn-secondary recon-pager" onclick={() => (reconPage = Math.max(1, reconPage - 1))} disabled={reconPage <= 1}>←</button>
        <span>Page {reconPage} of {reconTotalPages} · {reconRows.length} rows</span>
        <button type="button" class="btn btn-secondary recon-pager" onclick={() => (reconPage = Math.min(reconTotalPages, reconPage + 1))} disabled={reconPage >= reconTotalPages}>→</button>
      </div>

      {#if (restorePrep.orphan_photos?.length ?? 0) > 0}
        <h5 class="recon-heading">Orphaned images ({restorePrep.orphan_photos.length})</h5>
        <p class="form-help">
          Shelf photos that reference no shelf in the restored library. They are <strong>kept</strong> on disk by default (inert cache files);
          <strong>[Ignore]</strong> leaves the file un-copied.
        </p>
        <div class="ie-actions recon-bulk-row">
          <button type="button" class="btn btn-danger-tinted recon-bulk" onclick={ignoreAllPhotos} disabled={(restorePrep.orphan_photos ?? []).every((i) => ignoredImages.includes(i.path))}>Ignore all</button>
        </div>
        <div class="orphan-scroll">
          <table class="recon-table">
            <thead>
              <tr><th>File</th><th>Reason</th><th></th></tr>
            </thead>
            <tbody>
              {#each restorePrep.orphan_photos as image (image.path)}
                <tr class={ignoredImages.includes(image.path) ? 'recon-row-ignored' : ''}>
                  <td class="recon-path">{image.path}</td>
                  <td>{image.reason}</td>
                  <td class="row-actions">
                    <button type="button" class="toggle-btn {!ignoredImages.includes(image.path) ? 'is-active is-positive' : ''}" aria-pressed={!ignoredImages.includes(image.path)} onclick={() => togglePhoto(image.path, false)}>Keep</button>
                    <button type="button" class="toggle-btn {ignoredImages.includes(image.path) ? 'is-active is-negative' : ''}" aria-pressed={ignoredImages.includes(image.path)} onclick={() => togglePhoto(image.path, true)}>Ignore</button>
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      {/if}

      <div class="ie-actions">
        <button class="btn btn-secondary" onclick={commitRestore}>
          Confirm restore
        </button>
      </div>
    </div>
  {:else if restorePhase === 'error'}
    <div class="import-result has-errors">
      <p>Restore failed: {restoreError}</p>
    </div>
  {:else if restoreResult}
    <div class="import-result {restoreResult.errors && restoreResult.errors.length ? 'has-errors' : ''}">
      <p>
        Shelves: {restoreResult.config_import?.shelves_imported ?? 0} ·
        Containers: {restoreResult.config_import?.containers_imported ?? 0} ·
        Books: {restoreResult.books_import?.imported ?? 0}
      </p>
      <p>
        Cover files: {restoreResult.cover_files_copied} ·
        Shelf photos: {restoreResult.shelf_photos_copied}
      </p>
      {#if restoreResult.books_ignored > 0}
        <p>{restoreResult.books_ignored} book(s) were skipped by your [Ignore] choices</p>
      {/if}
      {#if restoreResult.images_ignored > 0}
        <p>{restoreResult.images_ignored} image file(s) were not imported by your [Ignore] choices</p>
      {/if}
      {#if restoreResult.orphan_books?.length}
        <p class="error-count">{restoreResult.orphan_books.length} book(s) had no home in this library — they are in your Inbox</p>
        <details>
          <summary>Review these books</summary>
          <table class="orphan-table">
            <thead>
              <tr><th>Title</th><th>Authors</th><th>ISBN</th><th>Was in</th></tr>
            </thead>
            <tbody>
              {#each restoreResult.orphan_books as book (book.book_uuid)}
                <tr>
                  <td>{book.title || book.isbn13}</td>
                  <td>{book.authors}</td>
                  <td>{book.isbn13}</td>
                  <td>{book.source_location || '—'}</td>
                </tr>
              {/each}
            </tbody>
          </table>
        </details>
      {/if}
      {#if restoreResult.orphan_photos?.length}
        <p class="error-count">{restoreResult.orphan_photos.length} orphaned image file(s) were kept on disk (they reference nothing)</p>
        <details>
          <summary>Review these images</summary>
          <ul class="error-list">
            {#each restoreResult.orphan_photos as image (image.path)}
              <li>{image.path} — {image.reason}</li>
            {/each}
          </ul>
        </details>
      {/if}
      {#if restoreResult.orphan_cover_images?.length}
        <p class="error-count">{restoreResult.orphan_cover_images.length} cover file(s) match no book in this library (kept on disk)</p>
        <details>
          <summary>Review these covers</summary>
          <ul class="error-list">
            {#each restoreResult.orphan_cover_images as image (image.path)}
              <li>{image.path} — {image.reason}</li>
            {/each}
          </ul>
        </details>
      {/if}
      {#if restoreResult.errors?.length}
        <p class="error-count">{restoreResult.errors.length} warning(s) during restore</p>
        <details>
          <summary>View warnings</summary>
          <ul class="error-list">
            {#each restoreResult.errors.slice(0, 10) as err}
              <li>{err}</li>
            {/each}
          </ul>
        </details>
      {/if}
      {#if onRestoreComplete}
        <div class="ie-actions finish-actions">
          <button class="btn btn-primary" onclick={onRestoreComplete}>Finish Setup</button>
        </div>
      {/if}
    </div>
  {/if}
</section>
