<script>
  import './InboxTable.css';

  let {
    books = $bindable([]),
    multiSelect = $bindable(false),
    selectedUUIDs = $bindable(new Set()),
    sortBy = $bindable('title'),
    sortDir = $bindable('asc'),
    onToggleSelect = () => {},
    onSort = () => {},
    onEdit = () => {},
    onStore = () => {},
    onReturn = () => {},
    onConfirmPlacement = () => {},
  } = $props();

  function formatDim(mm) {
    if (!mm || mm <= 0) return '—';
    return `${Math.round(mm)} mm`;
  }

  function statusKey(book) {
    if (book.is_missing) return 'missing';
    if (book.needs_placement) return 'needs-shelving';
    return 'new';
  }

  function statusLabel(book) {
    if (book.is_missing) return 'Missing';
    if (book.needs_placement) return 'Needs shelving';
    return 'New';
  }

  function getSortArrow(field) {
    if (sortBy === field) return sortDir === 'asc' ? '▲' : '▼';
    return '';
  }

  function isSortActive(field) {
    return sortBy === field;
  }
</script>

<table class="inbox-table">
  <thead>
    <tr>
      <th class="col-checkbox" style="--visible: {multiSelect ? 1 : 0}">
        <span class="col-header-text">#</span>
      </th>
      <th class="col-cover col-cover--inbox">Cover</th>
      <th class="col-title col-title--inbox" class:sort-active={isSortActive('title')} onclick={() => onSort('title')}>
        Title {getSortArrow('title')}
      </th>
      <th class="col-author col-author--inbox" class:sort-active={isSortActive('authors')} onclick={() => onSort('authors')}>
        Author(s) {getSortArrow('authors')}
      </th>
      <th class="col-dimensions" colspan="3">Dimensions</th>
      <th class="col-location col-location--inbox" class:sort-active={isSortActive('location')} onclick={() => onSort('location')}>
        Location {getSortArrow('location')}
      </th>
      <th class="col-flag" class:sort-active={isSortActive('status')} onclick={() => onSort('status')}>
        Status {getSortArrow('status')}
      </th>
      <th class="col-flag" class:sort-active={isSortActive('missing')} onclick={() => onSort('missing')}>
        Missing {getSortArrow('missing')}
      </th>
      <th class="col-edit">Details</th>
    </tr>
    <tr class="dim-subheader dim-subheader--inbox">
      <th></th><th></th><th></th><th></th>
      <th class="col-dim col-dim--inbox" class:sort-active={isSortActive('spine_length')} onclick={() => onSort('spine_length')}>
        Height {getSortArrow('spine_length')}
      </th>
      <th class="col-dim col-dim--inbox" class:sort-active={isSortActive('spine_width')} onclick={() => onSort('spine_width')}>
        Width {getSortArrow('spine_width')}
      </th>
      <th class="col-dim col-dim--inbox" class:sort-active={isSortActive('spine_depth')} onclick={() => onSort('spine_depth')}>
        Depth {getSortArrow('spine_depth')}
      </th>
      <th></th><th></th><th></th><th></th>
    </tr>
  </thead>
  <tbody>
    {#each books as book (book.book_uuid)}
      <tr class="book-row" class:row-missing={book.is_missing} class:selected={selectedUUIDs.has(book.book_uuid)}>
        <td class="col-checkbox" style="--visible: {multiSelect ? 1 : 0}">
          <input
            type="checkbox"
            checked={selectedUUIDs.has(book.book_uuid)}
            onchange={() => onToggleSelect(book.book_uuid)}
          />
        </td>
        <td class="col-cover col-cover--inbox">
          {#if book.cover_url}
            <img src={book.cover_url} alt={book.title} class="cover-thumb cover-thumb--inbox" />
          {:else}
            <div class="cover-placeholder cover-placeholder--inbox">No Cover</div>
          {/if}
        </td>
        <td class="col-title col-title--inbox">{book.title || 'Unknown title'}</td>
        <td class="col-author col-author--inbox">{book.authors || '—'}</td>
        <td class="col-dim col-dim--inbox">{formatDim(book.spine_length)}</td>
        <td class="col-dim col-dim--inbox">{formatDim(book.spine_width)}</td>
        <td class="col-dim col-dim--inbox">{formatDim(book.spine_depth)}</td>
        <td class="col-location col-location--inbox">
          {#if book.needs_placement && book.last_location}
            <button
              class="btn-return-home"
              title="Confirm the book is physically shelved at {book.location || book.last_location}"
              onclick={() => onConfirmPlacement(book)}
            >
              Return to {book.location || book.last_location}
            </button>
          {:else if !book.last_location}
            <button class="btn-store" onclick={() => onStore(book)}>
              <svg class="store-icon" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                <path d="M3 21h18"/>
                <path d="M5 21V7l7-4 7 4v14"/>
                <path d="M9 21v-6h6v6"/>
              </svg>
              <span class="btn-text-desktop">Store This Book</span>
              <span class="btn-text-mobile">Store</span>
            </button>
          {:else}
            <span>{book.location || book.last_location}</span>
          {/if}
        </td>
        <td class="col-flag">
          <span class="status-badge status-badge--{statusKey(book)}">{statusLabel(book)}</span>
        </td>
        <td class="col-flag">
          {#if book.is_missing}
            <button class="btn-return" title="Confirm the book is back" onclick={() => onReturn(book)}>
              It's back
            </button>
          {:else}
            <span class="flag flag-null">—</span>
          {/if}
        </td>
        <td class="col-edit">
          <button class="btn-edit" onclick={() => onEdit(book)}>
            <svg class="edit-icon-inline edit-icon-inline--inbox" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M22.853 15.14l-2-2c-.2-.2-.52-.2-.71 0l-8 8c-.1.09-.15.22-.15.35v2c0 .27.22.5.5.5h2c.13 0 .26-.06.35-.15l5.99-5.997c0-.01 0-.01 0-.01 0-.01 0-.01 0-.01l1.99-2c.19-.2.19-.52 0-.71Zm-8.56 7.85h-1.3v-1.3l5.5-5.5 1.29 1.29-5.5 5.5Zm6.2-6.21l-1.3-1.3 1.29-1.3 1.29 1.29z"/></svg>
            <span class="btn-text-desktop">Book Details</span>
            <span class="btn-text-mobile">Details</span>
          </button>
        </td>
      </tr>
    {/each}
  </tbody>
</table>
