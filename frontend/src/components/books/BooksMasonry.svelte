<script>
  let { books, masonryColumns, masonryMin, masonryMax, onOpenEdit } = $props();
</script>

<div class="masonry-view">
  <div class="masonry-toolbar">
    <label>Columns</label>
    <span class="size-label">{masonryColumns}</span>
    <input type="range" min={masonryMin} max={masonryMax} step="1" bind:value={masonryColumns} class="reversed-slider" />
  </div>

  <div class="masonry-grid" style="--cols: {masonryColumns}">
    {#each books as book (book.book_uuid)}
      <div class="masonry-item" onclick={() => onOpenEdit(book)}>
        {#if book.cover_url}
          <img src={book.cover_url} alt={book.title} class="masonry-cover" />
        {:else}
          <div class="cover-placeholder cover-placeholder--books">No Cover</div>
        {/if}
        <div class="masonry-info">
          <h3>{book.title}</h3>
          <p class="authors">{book.authors || '—'}</p>
        </div>
      </div>
    {/each}
  </div>

  {#if books.length === 0}
    <p class="empty-state empty-state--books">No books found.</p>
  {/if}
</div>
