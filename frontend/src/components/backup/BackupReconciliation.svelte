<script>
  import './BackupReconciliation.css';

  let {
    restorePrep,
    ignoredShelves,
    ignoredBooks,
    ignoredImages,
    onToggleShelf,
    onToggleRow,
    onTogglePhoto,
    onKeepAll,
    onIgnoreAllHomeless,
    onIgnoreAllStrayImages,
    onIgnoreAllPhotos,
    onCommit,
  } = $props();

  // Client-side sorting + pagination (transient review surface)
  const reconRows = $derived(restorePrep?.books ?? []);
  let reconSort = $state({ field: 'title', dir: 'asc' });
  let reconPageSize = $state(50);
  let reconPage = $state(1);

  const reconTotalPages = $derived(
    reconPageSize === 'all' ? 1 : Math.max(1, Math.ceil(reconRows.length / reconPageSize))
  );
  $effect(() => {
    if (reconPage > reconTotalPages) reconPage = reconTotalPages;
  });

  function reconSortValue(row, field) {
    switch (field) {
      case 'title': return row.title || '\uffff';
      case 'authors': return row.authors || '\uffff';
      case 'isbn13': return row.isbn13 || '\uffff';
      case 'covers': return (row.cover_s ? 1 : 0) + (row.cover_m ? 1 : 0) + (row.cover_l ? 1 : 0);
      case 'reason': return row.reason || '\uffff';
      default: return rowDestination(row) || '\uffff';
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

  function rowHomeless(row) {
    if (!row.book_uuid || row.isbn_in_target) return false;
    return row.home_shelf_uuid === '' || ignoredShelves.includes(row.home_shelf_uuid);
  }

  function rowDestination(row) {
    if (!row.book_uuid) return '';
    if (row.isbn_in_target) return row.target_location || 'Inbox';
    if (rowHomeless(row)) return 'Inbox';
    return [row.shelf_letter ? `Shelf ${row.shelf_letter}` : '', row.home_container]
      .filter(Boolean)
      .join(' · ');
  }

  function rowKey(row) {
    return row.book_uuid || row.path;
  }

  function rowIsIgnored(row) {
    return row.book_uuid ? ignoredBooks.includes(row.book_uuid) : ignoredImages.includes(row.path);
  }
</script>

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
                <button type="button" class="toggle-btn {!ignoredShelves.includes(shelf.shelf_uuid) ? 'is-active is-positive' : ''}" aria-pressed={!ignoredShelves.includes(shelf.shelf_uuid)} onclick={() => onToggleShelf(shelf.shelf_uuid, false)}>Import</button>
                <button type="button" class="toggle-btn {ignoredShelves.includes(shelf.shelf_uuid) ? 'is-active is-negative' : ''}" aria-pressed={ignoredShelves.includes(shelf.shelf_uuid)} onclick={() => onToggleShelf(shelf.shelf_uuid, true)}>Ignore</button>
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
    <button type="button" class="btn btn-secondary recon-bulk" onclick={onKeepAll}>Keep all</button>
    <button type="button" class="btn btn-secondary recon-bulk" onclick={onIgnoreAllHomeless} disabled={!reconRows.some((r) => r.book_uuid && rowHomeless(r))}>Ignore all without a home</button>
    <button type="button" class="btn btn-danger-tinted recon-bulk" onclick={onIgnoreAllStrayImages} disabled={!reconRows.some((r) => !r.book_uuid)}>Ignore all unmatched images</button>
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
              <button type="button" class="toggle-btn {!rowIsIgnored(row) ? 'is-active is-positive' : ''}" aria-pressed={!rowIsIgnored(row)} onclick={() => onToggleRow(row, false)}>Keep</button>
              <button type="button" class="toggle-btn {rowIsIgnored(row) ? 'is-active is-negative' : ''}" aria-pressed={rowIsIgnored(row)} onclick={() => onToggleRow(row, true)}>Ignore</button>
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
      <button type="button" class="btn btn-danger-tinted recon-bulk" onclick={onIgnoreAllPhotos} disabled={(restorePrep.orphan_photos ?? []).every((i) => ignoredImages.includes(i.path))}>Ignore all</button>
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
                <button type="button" class="toggle-btn {!ignoredImages.includes(image.path) ? 'is-active is-positive' : ''}" aria-pressed={!ignoredImages.includes(image.path)} onclick={() => onTogglePhoto(image.path, false)}>Keep</button>
                <button type="button" class="toggle-btn {ignoredImages.includes(image.path) ? 'is-active is-negative' : ''}" aria-pressed={ignoredImages.includes(image.path)} onclick={() => onTogglePhoto(image.path, true)}>Ignore</button>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}

  <div class="ie-actions">
    <button class="btn btn-secondary" onclick={onCommit}>Confirm restore</button>
  </div>
</div>
