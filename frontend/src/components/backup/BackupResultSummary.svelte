<script>
  import './BackupResultSummary.css';

  let { restoreResult, restoreError, onRestoreComplete } = $props();
</script>

{#if restoreError !== null}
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
          {#each restoreResult.errors.slice(0, 10) as err, i (i)}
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
