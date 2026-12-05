<script>
  let {
    pageBooks,
    booksLength,
    multiSelect,
    selectedUUIDs,
    dimsExpanded,
    sortBy,
    sortDir,
    pageSize,
    effectivePage,
    totalPages,
    onSort,
    onToggleSelect,
    onToggleMultiSelect,
    onToggleDims,
    onOpenEdit,
    onLocate,
    onPrevPage,
    onNextPage,
  } = $props();

  function getSortArrow(field) {
    if (sortBy === field) return sortDir === 'asc' ? '▲' : '▼';
    return '';
  }

  function isSortActive(field) {
    return sortBy === field;
  }

  function formatDim(val) {
    if (!val || val === 0) return '—';
    return `${Math.round(val)}mm`;
  }
</script>

<div class="list-view">
  {#if booksLength > 0}
    <div class="list-toolbar">
      <label class="multi-select-toggle">
        <input type="checkbox" checked={multiSelect} onchange={onToggleMultiSelect} />
        Multi-select
      </label>
      {#if selectedUUIDs.size > 0}
        <span class="selection-count">{selectedUUIDs.size} selected</span>
      {/if}
    </div>
  {/if}

  <table class="books-table">
    <thead>
      <tr>
        <th class="col-checkbox" style="--visible: {multiSelect ? 1 : 0}">
          <span class="col-header-text">#</span>
        </th>
        <th class="col-cover col-cover--books">Cover</th>
        <th class="col-title col-title--books" class:sort-active={isSortActive('title')} onclick={() => onSort('title')}>
          Title {getSortArrow('title')}
        </th>
        <th class="col-author col-author--books" class:sort-active={isSortActive('authors')} onclick={() => onSort('authors')}>
          Author(s) {getSortArrow('authors')}
        </th>
        <th class="col-dimensions" colspan={dimsExpanded ? 3 : 1}>
          <button class="dims-toggle" onclick={onToggleDims} title="{dimsExpanded ? 'Hide' : 'Show'} dimension columns">
            Dimensions {dimsExpanded ? '▾' : '▸'}
          </button>
        </th>
        <th class="col-location col-location--books" class:sort-active={isSortActive('location')} onclick={() => onSort('location')}>Location {getSortArrow('location')}</th>
        <th class="col-locate col-locate--books">Locate</th>
        <th class="col-edit">Details</th>
      </tr>
      {#if dimsExpanded}
        <tr class="dim-subheader">
          <th></th><th></th><th></th><th></th>
          <th class="col-dim col-dim--books" class:sort-active={isSortActive('spine_length')} onclick={() => onSort('spine_length')}>
            Height {getSortArrow('spine_length')}
          </th>
          <th class="col-dim col-dim--books" class:sort-active={isSortActive('spine_width')} onclick={() => onSort('spine_width')}>
            Width {getSortArrow('spine_width')}
          </th>
          <th class="col-dim col-dim--books" class:sort-active={isSortActive('spine_depth')} onclick={() => onSort('spine_depth')}>
            Depth {getSortArrow('spine_depth')}
          </th>
          <th class="col-location col-location--books" class:sort-active={isSortActive('location')} onclick={() => onSort('location')}>Location {getSortArrow('location')}</th>
          <th></th><th></th>
        </tr>
      {/if}
    </thead>
    <tbody>
      {#each pageBooks as book (book.book_uuid)}
        <tr class="book-row book-row--books" class:selected={selectedUUIDs.has(book.book_uuid)}>
          <td class="col-checkbox" style="--visible: {multiSelect ? 1 : 0}">
            <input type="checkbox" checked={selectedUUIDs.has(book.book_uuid)} onchange={(e) => onToggleSelect(book.book_uuid, e)} />
          </td>
          <td class="col-cover col-cover--books row-cell-clickable" title="Book details" onclick={() => onOpenEdit(book)}>
            {#if book.cover_url}
              <img src={book.cover_url} alt={book.title} class="cover-thumb cover-thumb--books" />
            {:else}
              <div class="cover-placeholder cover-placeholder--books">No Cover</div>
            {/if}
          </td>
          <td class="col-title col-title--books row-cell-clickable" title="Book details" onclick={() => onOpenEdit(book)}>{book.title}</td>
          <td class="col-author col-author--books row-cell-clickable" title="Book details" onclick={() => onOpenEdit(book)}>{book.authors || '—'}</td>
          {#if dimsExpanded}
            <td class="col-dim col-dim--books row-cell-clickable" title="Book details" onclick={() => onOpenEdit(book)}>{formatDim(book.spine_length)}</td>
            <td class="col-dim col-dim--books row-cell-clickable" title="Book details" onclick={() => onOpenEdit(book)}>{formatDim(book.spine_width)}</td>
            <td class="col-dim col-dim--books row-cell-clickable" title="Book details" onclick={() => onOpenEdit(book)}>{formatDim(book.spine_depth)}</td>
          {/if}
          <td class="col-location col-location--books row-cell-clickable" title="Book details" onclick={() => onOpenEdit(book)}>{book.location || '—'}</td>
          <td class="col-locate col-locate--books">
            <button class="btn btn-ghost locate-btn locate-btn--books" onclick={() => onLocate(book)}>
              <svg class="locate-icon-inline locate-icon-inline--books" width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                <circle cx="11" cy="11" r="7"/>
                <line x1="16.5" y1="16.5" x2="21" y2="21"/>
              </svg>
              <span class="btn-text-desktop btn-text-desktop--books">Locate Book</span>
              <span class="btn-text-mobile btn-text-mobile--books">Locate</span>
            </button>
          </td>
          <td class="col-edit">
            <button class="btn btn-ghost book-details-btn book-details-btn--books" onclick={() => onOpenEdit(book)}>
              <svg class="edit-icon-inline edit-icon-inline--books" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg" fill="currentColor"><path d="M22.853,15.146l-2-2c-0.195-0.195-0.512-0.195-0.707,0l-8,8C12.053,21.24,12,21.367,12,21.5v2c0,0.276,0.224,0.5,0.5,0.5 h2c0.133,0,0.26-0.053,0.353-0.147l5.997-5.997c0.001-0.001,0.002-0.001,0.003-0.002s0.001-0.002,0.002-0.003l1.998-1.998 C23.048,15.658,23.048,15.341,22.853,15.146z M14.293,23H13v-1.293l5.5-5.5l1.293,1.293L14.293,23z M20.5,16.793L19.207,15.5 l1.293-1.293l1.293,1.293L20.5,16.793z M10.5,21h-7C2.673,21,2,20.327,2,19.5V4.487C2.42,4.805,2.935,5,3.5,5H17v9 c0,0.276,0.224,0.5,0.5,0.5S18,14.276,18,14V4.5c0-0.018-0.008-0.032-0.01-0.049c-0.001-0.01-0.004-0.019-0.006-0.029 c-0.013-0.078-0.042-0.148-0.086-0.209c-0.006-0.009-0.005-0.021-0.012-0.03C17.882,4.178,17.5,3.678,17.5,2.5 c0-1.175,0.379-1.675,0.379-1.675c0.128-0.147,0.156-0.356,0.075-0.534C17.873,0.113,17.695,0,17.5,0h-14C2.122,0,1,1.121,1,2.5 v17C1,20.879,2.122,22,3.5,22h7c0.276,0,0.5-0.224,0.5-0.5S10.776,21,10.5,21z M3.5,1h13.209c-0.082,0.26-0.139,0.611-0.174,1.007 C16.523,2.006,16.513,2,16.5,2h-13C3.224,2,3,2.224,3,2.5S3.224,3,3.5,3h13c0.013,0,0.023-0.006,0.035-0.007 C16.57,3.389,16.628,3.74,16.709,4H3.5C2.673,4,2,3.327,2,2.5C2,1.673,2.673,1,3.5,1z"/></svg>
              <span class="btn-text-desktop btn-text-desktop--books">Book Details</span>
              <span class="btn-text-mobile btn-text-mobile--books">Details</span>
            </button>
          </td>
        </tr>
      {/each}
    </tbody>
  </table>

  {#if booksLength === 0}
    <p class="empty-state empty-state--books">No books found.</p>
  {:else if pageSize !== 'all' && totalPages > 1}
    <div class="list-pagination list-pagination--books">
      <button class="toggle-btn toggle-btn--books" disabled={effectivePage <= 1} onclick={onPrevPage} title="Previous page">← Prev</button>
      <span class="page-indicator">Page {effectivePage} of {totalPages}</span>
      <button class="toggle-btn toggle-btn--books" disabled={effectivePage >= totalPages} onclick={onNextPage} title="Next page">Next →</button>
    </div>
  {/if}
</div>
