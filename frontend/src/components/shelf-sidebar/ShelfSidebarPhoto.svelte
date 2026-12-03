<script>
  import { uploadShelfImage, deleteShelfPhoto } from '../../lib/api.js';

  let { shelf, onDataChanged } = $props();

  const PHOTO_MAX_BYTES = 10 * 1024 * 1024;
  const PHOTO_EXT_RE = /\.(png|jpe?g|heic|webp)$/i;

  let imageURL = $state(shelf?.image_url || '');
  let photoPreviewBroken = $state(false);
  let photoBusy = $state(false);
  let photoError = $state('');
  let photoInputRef = $state(null);

  // Re-baseline when the focused shelf changes
  let lastShelfUUID = null;
  $effect(() => {
    const uuid = shelf?.shelf_uuid;
    if (uuid === lastShelfUUID) return;
    lastShelfUUID = uuid;
    imageURL = shelf?.image_url || '';
    photoPreviewBroken = false;
    photoError = '';
  });

  function uploadPhotoFile(file) {
    if (!file || photoBusy) return;
    if (!PHOTO_EXT_RE.test(file.name)) {
      photoError = 'Only PNG, JPEG, HEIC or WEBP photos are allowed.';
      return;
    }
    if (file.size > PHOTO_MAX_BYTES) {
      photoError = `Sorry, that photo is ${(file.size / 1048576).toFixed(1)}MB — the limit is 10MB. Please try a smaller photo file size.`;
      return;
    }
    photoError = '';
    photoBusy = true;
    uploadShelfImage(shelf.shelf_uuid, file)
      .then((res) => {
        if (res.success && res.status === 200) {
          imageURL = res.data?.image_url || '';
          photoPreviewBroken = false;
          onDataChanged();
        } else {
          photoError = res.error || 'Photo upload failed.';
        }
      })
      .catch((err) => { photoError = err.message || 'Photo upload failed.'; })
      .finally(() => { photoBusy = false; });
  }

  function handlePhotoFile(e) {
    const file = e.target.files?.[0];
    e.target.value = '';
    uploadPhotoFile(file);
  }

  function handlePhotoDrop(e) {
    e.preventDefault();
    uploadPhotoFile(e.dataTransfer?.files?.[0]);
  }

  function handlePhotoDelete() {
    if (!imageURL || photoBusy) return;
    photoBusy = true;
    deleteShelfPhoto(shelf.shelf_uuid)
      .then((res) => {
        if (res.success) {
          imageURL = '';
          photoPreviewBroken = false;
          photoError = '';
          onDataChanged();
        } else {
          photoError = res.error || 'Photo deletion failed.';
        }
      })
      .catch((err) => { photoError = err.message || 'Photo deletion failed.'; })
      .finally(() => { photoBusy = false; });
  }
</script>

<section class="form-section">
  <h4>Reference photo</h4>
  <div class="photo-row">
    {#if imageURL}
      {#if photoPreviewBroken}
        <div class="photo-preview photo-preview--shelf-sidebar photo-broken">⚠ Preview unavailable in this browser</div>
      {:else}
        <img class="photo-preview photo-preview--shelf-sidebar" src={imageURL} alt="Shelf reference photo" onerror={() => (photoPreviewBroken = true)} />
      {/if}
    {:else}
      <div
        class="photo-preview photo-preview--shelf-sidebar photo-empty"
        role="button" tabindex="0"
        title="Click or drop a photo here to upload"
        aria-label="Upload a reference photo"
        onclick={() => photoInputRef?.click()}
        onkeydown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); photoInputRef?.click(); } }}
        ondragover={(e) => e.preventDefault()}
        ondrop={handlePhotoDrop}>
        {#if !photoBusy}
          <svg class="photo-dashed-frame" aria-hidden="true">
            <rect x="0.75" y="0.75" width="calc(100% - 1.5px)" height="calc(100% - 1.5px)" rx="10" />
          </svg>
        {/if}
        <img src="/icons/photo-placeholder.svg" alt="" class="photo-placeholder-icon" width="128" height="128" />
        <span>{photoBusy ? 'Uploading…' : 'No photo yet — click here or drop one here to upload'}</span>
      </div>
    {/if}
    <div class="photo-actions">
      <input type="file" accept="image/png,image/jpeg,image/heic,image/webp" class="hidden-file-input" bind:this={photoInputRef} onchange={handlePhotoFile} />
      <button class="btn" onclick={() => photoInputRef?.click()} disabled={photoBusy}>
        {imageURL ? 'Replace Photo' : 'Upload Photo'}
      </button>
      <button class="btn btn-danger btn-danger--shelf-sidebar" onclick={handlePhotoDelete} disabled={!imageURL || photoBusy}>
        Delete Photo
      </button>
      {#if photoBusy}<span class="busy">Working…</span>{/if}
    </div>
  </div>
  {#if photoError}<p class="form-error">{photoError}</p>{/if}
  <p class="form-help form-help--shelf-sidebar">
    Shown behind the shelf on the canvas while Edit Shelves is on. PNG, JPEG, HEIC or WEBP, up to 10MB.
  </p>
</section>
