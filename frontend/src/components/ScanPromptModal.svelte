<script>
  import './ScanPromptModal.css';
  import MaskedIcon from './icons/MaskedIcon.svelte';
  // App-level scan prompt (owned by App.svelte). When a barcode is scanned
  // *away from* the Add Book modal and the Check In page, the app resolves the
  // code against the library and asks what to do with it:
  //   known book   → [Book Details] [Go to Check-In] [Cancel]
  //   unknown book → [+ Add this Book] [Cancel]
  // `book` is null for unknown ISBNs (only `isbn` is known).
  let {
    open = $bindable(false),
    isbn = '',
    book = null,
    onShowDetails = () => {},
    onGoCheckIn = () => {},
    onAddBook = () => {},
    onCancel = () => {},
  } = $props();

  function handleKeydown(e) {
    if (e.key === 'Escape' && open) onCancel();
  }
</script>

  <svelte:window onkeydown={handleKeydown} />

  {#if open}
  <div class="spm-overlay" role="presentation" onclick={onCancel}>
    <div
      class="spm-dialog"
      role="dialog"
      aria-modal="true"
      aria-label={book ? 'Scanned book found in your library' : 'Scanned book not in your library'}
      tabindex="-1"
      onclick={(e) => e.stopPropagation()}
      onkeydown={handleKeydown}
    >
      <div class="spm-header">
        <h3>
          Book scanned
          <button class="spm-close" aria-label="Close" onclick={onCancel}><MaskedIcon name="close" size="1em" /></button>
        </h3>
        <p class="spm-book">
          {#if book?.cover_url}
            <img src={book.cover_url} alt="" class="spm-cover" />
          {/if}
          <span class="spm-title">
            {#if book?.title}
              {book.title}
            {:else}
              {isbn}
            {/if}
          </span>
          {#if book?.authors}<span class="spm-authors">{book.authors}</span>{/if}
        </p>
      </div>

      {#if book}
        <p class="spm-body">This book is already in your library.</p>
        <div class="spm-actions">
          <button class="spm-btn cancel" onclick={onCancel}>Cancel</button>
          <button class="spm-btn secondary" onclick={onGoCheckIn}>Go to Check-In</button>
          <button class="spm-btn primary" onclick={onShowDetails}>Book Details</button>
        </div>
      {:else}
        <p class="spm-body">This book isn't in your library yet.</p>
        <div class="spm-actions">
          <button class="spm-btn cancel" onclick={onCancel}>Cancel</button>
          <button class="spm-btn primary" onclick={onAddBook}>+ Add this Book</button>
        </div>
      {/if}
    </div>
  </div>
{/if}


