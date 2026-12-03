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
    onSetPageSize,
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
        <th class="col-edit">Details</th>
        <th class="col-locate col-locate--books">Locate</th>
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
          <td class="col-cover col-cover--books">
            {#if book.cover_url}
              <img src={book.cover_url} alt={book.title} class="cover-thumb cover-thumb--books" />
            {:else}
              <div class="cover-placeholder cover-placeholder--books">No Cover</div>
            {/if}
          </td>
          <td class="col-title col-title--books">{book.title}</td>
          <td class="col-author col-author--books">{book.authors || '—'}</td>
          {#if dimsExpanded}
            <td class="col-dim col-dim--books">{formatDim(book.spine_length)}</td>
            <td class="col-dim col-dim--books">{formatDim(book.spine_width)}</td>
            <td class="col-dim col-dim--books">{formatDim(book.spine_depth)}</td>
          {/if}
          <td class="col-location col-location--books">{book.location || '—'}</td>
          <td class="col-edit">
            <button class="btn btn--books btn-ghost btn-ghost--books edit-btn" onclick={() => onOpenEdit(book)}>
              <svg class="edit-icon-inline edit-icon-inline--books" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M22.853 15.14l-2-2c-.2-.2-.52-.2-.71 0l-8 8c-.1.09-.15.22-.15.35v2c0 .27.22.5.5.5h2c.13 0 .26-.06.35-.15l5.99-5.997c0-.01 0-.01 0-.01 0-.01 0-.01 0-.01l1.99-2c.19-.2.19-.52 0-.71Zm-8.56 7.85h-1.3v-1.3l5.5-5.5 1.29 1.29-5.5 5.5Zm6.2-6.21l-1.3-1.3 1.29-1.3 1.29 1.29Z"/></svg>
              <span class="btn-text-desktop btn-text-desktop--books">Book Details</span>
              <span class="btn-text-mobile btn-text-mobile--books">Details</span>
            </button>
          </td>
          <td class="col-locate col-locate--books">
            <button class="btn btn--books btn-ghost btn-ghost--books locate-btn locate-btn--books" onclick={() => onLocate(book)}>
              <svg class="locate-icon-inline locate-icon-inline--books" width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                <circle cx="11" cy="11" r="7"/>
                <line x1="16.5" y1="16.5" x2="21" y2="21"/>
              </svg>
              <span class="btn-text-desktop btn-text-desktop--books">Locate Book</span>
              <span class="btn-text-mobile btn-text-mobile--books">Locate</span>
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
