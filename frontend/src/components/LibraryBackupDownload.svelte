<!-- LibraryBackupDownload — the "save a copy first" block of the universal
     library backup: a format select (.zip / .tar.gz) + [Download Backup] +
     the started note. Shared by the Settings Import/Export panel, the setup
     wizard's import pane, and the destroy modal. -->
<script>
  import './LibraryBackupDownload.css';
  import { backupDownloadUrl } from '../lib/api.js';

  let backupFormat = $state('zip');
  let backupStarted = $state(false);

  function handleExportBackup() {
    const a = document.createElement('a');
    a.href = backupDownloadUrl(backupFormat);
    a.download = '';
    document.body.appendChild(a);
    a.click();
    document.body.removeChild(a);
    backupStarted = true;
  }
</script>

<div class="backup-download">
  <div class="backup-download-actions">
    <select class="form-select backup-format-select" bind:value={backupFormat} aria-label="Backup file format">
      <option value="zip">.zip</option>
      <option value="targz">.tar.gz</option>
    </select>

    <button class="btn btn-secondary" onclick={handleExportBackup}>
      Download Backup
    </button>
  </div>

  {#if backupStarted}
    <div class="backup-download-note">
      <p>Download started — the archive appears in your browser's download folder when it's done.</p>
    </div>
  {/if}
</div>
