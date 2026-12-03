<script>
  let { books, tileSize, onTileSizeChange, onOpenEdit } = $props();
</script>

<div class="icon-view">
  <div class="icon-toolbar">
    <label>Tile Size</label>
    <input type="range" min="140" max="500" bind:value={tileSize} onchange={onTileSizeChange} />
    <span class="size-label">{tileSize}px</span>
  </div>

  <div class="icon-grid" style="--tile-size: {tileSize}px">
    {#each books as book (book.book_uuid)}
      <div class="icon-tile">
        {#if book.cover_url}
          <img src={book.cover_url} alt={book.title} class="icon-cover" />
        {:else}
          <div class="cover-placeholder cover-placeholder--books">No Cover</div>
        {/if}
        <div class="icon-info">
          <h3>{book.title}</h3>
          <p class="authors">{book.authors || '—'}</p>
        </div>
        <div class="icon-actions">
          <button class="btn btn--books btn-ghost btn-ghost--books edit-btn" onclick={() => onOpenEdit(book)}>
            <svg class="edit-icon-inline edit-icon-inline--books" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M22.853 15.14l-2-2c-.2-.2-.52-.2-.71 0l-8 8c-.1.09-.15.22-.15.35v2c0 .27.22.5.5.5h2c.13 0 .26-.06.35-.15l5.99-5.997c0-.01 0-.01 0-.01 0-.01 0-.01 0-.01l1.99-2c.19-.2.19-.52 0-.71Zm-8.56 7.85h-1.3v-1.3l5.5-5.5 1.29 1.29-5.5 5.5Zm6.2-6.21l-1.3-1.3 1.29-1.3 1.29 1.29Z"/></svg>
            Edit
          </button>
        </div>
      </div>
    {/each}
  </div>

  {#if books.length === 0}
    <p class="empty-state empty-state--books">No books found.</p>
  {/if}
</div>
