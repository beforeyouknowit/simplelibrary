<script>
  let { books, tileSize, onTileSizeChange, onOpenEdit } = $props();
</script>

<div class="icon-view">
  <div class="icon-toolbar">
    <label for="icon-tile-size">Tile Size</label>
    <input id="icon-tile-size" type="range" min="140" max="500" bind:value={tileSize} onchange={onTileSizeChange} />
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
            <svg class="edit-icon-inline edit-icon-inline--books" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg" fill="currentColor"><path d="M22.853,15.146l-2-2c-0.195-0.195-0.512-0.195-0.707,0l-8,8C12.053,21.24,12,21.367,12,21.5v2c0,0.276,0.224,0.5,0.5,0.5 h2c0.133,0,0.26-0.053,0.353-0.147l5.997-5.997c0.001-0.001,0.002-0.001,0.003-0.002s0.001-0.002,0.002-0.003l1.998-1.998 C23.048,15.658,23.048,15.341,22.853,15.146z M14.293,23H13v-1.293l5.5-5.5l1.293,1.293L14.293,23z M20.5,16.793L19.207,15.5 l1.293-1.293l1.293,1.293L20.5,16.793z M10.5,21h-7C2.673,21,2,20.327,2,19.5V4.487C2.42,4.805,2.935,5,3.5,5H17v9 c0,0.276,0.224,0.5,0.5,0.5S18,14.276,18,14V4.5c0-0.018-0.008-0.032-0.01-0.049c-0.001-0.01-0.004-0.019-0.006-0.029 c-0.013-0.078-0.042-0.148-0.086-0.209c-0.006-0.009-0.005-0.021-0.012-0.03C17.882,4.178,17.5,3.678,17.5,2.5 c0-1.175,0.379-1.675,0.379-1.675c0.128-0.147,0.156-0.356,0.075-0.534C17.873,0.113,17.695,0,17.5,0h-14C2.122,0,1,1.121,1,2.5 v17C1,20.879,2.122,22,3.5,22h7c0.276,0,0.5-0.224,0.5-0.5S10.776,21,10.5,21z M3.5,1h13.209c-0.082,0.26-0.139,0.611-0.174,1.007 C16.523,2.006,16.513,2,16.5,2h-13C3.224,2,3,2.224,3,2.5S3.224,3,3.5,3h13c0.013,0,0.023-0.006,0.035-0.007 C16.57,3.389,16.628,3.74,16.709,4H3.5C2.673,4,2,3.327,2,2.5C2,1.673,2.673,1,3.5,1z"/></svg>
            Details
          </button>
        </div>
      </div>
    {/each}
  </div>

  {#if books.length === 0}
    <p class="empty-state empty-state--books">No books found.</p>
  {/if}
</div>
