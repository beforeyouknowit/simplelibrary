<script>
  import './ImportExportPanel.css';
  import { exportBooks, exportConfig, importBooks as importBooksAPI, importConfig as importConfigAPI } from '../lib/api.js';
  import FullLibraryBackup from './FullLibraryBackup.svelte';
  import MaskedIcon from './icons/MaskedIcon.svelte';

  let exportingBooks = $state(false);
  let exportingConfig = $state(false);
  let importBooksResult = $state(null);
  let importConfigResult = $state(null);

  // Hidden file inputs — driven by real <button>s (bind:this + .click()) so the
  // import actions are reachable by keyboard. A <label> wrapping a display:none
  // input cannot receive keyboard focus.
  let booksFileRef = $state(null);
  let configFileRef = $state(null);

  async function handleExportBooks() {
    exportingBooks = true;
    try {
      const blob = await exportBooks();
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = 'simplelibrary-books.csv';
      document.body.appendChild(a);
      a.click();
      document.body.removeChild(a);
      URL.revokeObjectURL(url);
    } catch (err) {
      alert(`Export failed: ${err.message}`);
    }
    exportingBooks = false;
  }

  async function handleExportConfig() {
    exportingConfig = true;
    try {
      const blob = await exportConfig();
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = 'simplelibrary-config.csv';
      document.body.appendChild(a);
      a.click();
      document.body.removeChild(a);
      URL.revokeObjectURL(url);
    } catch (err) {
      alert(`Export failed: ${err.message}`);
    }
    exportingConfig = false;
  }

  async function handleImportBooksFile(event) {
    const file = event.target.files[0];
    if (!file) return;

    try {
      const result = await importBooksAPI(file);
      if (result.success) {
        importBooksResult = result.data;
      } else {
        alert(`Import failed: ${result.error}`);
      }
    } catch (err) {
      alert(`Import failed: ${err.message}`);
    }

    event.target.value = '';
  }

  async function handleImportConfigFile(event) {
    const file = event.target.files[0];
    if (!file) return;

    try {
      const result = await importConfigAPI(file);
      if (result.success) {
        importConfigResult = result.data;
      } else {
        alert(`Import failed: ${result.error}`);
      }
    } catch (err) {
      alert(`Import failed: ${err.message}`);
    }

    event.target.value = '';
  }
</script>

<section class="settings-section import-export-panel">
  <div class="section-header">
    <h3 class="icon-heading"><MaskedIcon name="import-export" size="48px" colorVar="--color-text-heading" /> Import / Export</h3>
    <span class="section-description">Export your data to CSV, import from a backup, or download a full library backup</span>
  </div>

  <!-- Universal Library Backup — the primary backup/restore path (the full
       archive interface: download + the 5-phase restore flow). Shared
       component: the setup wizard's "Import Existing Library" pane renders
       the same one. -->
  <FullLibraryBackup />

  <!-- CSV import/export — the legacy per-CSV fallback, tucked into a
       collapsed-by-default accordion (the same native <details>/<summary>
       idiom as the container-details "Need help?" panel). -->
  <details class="csv-accordion">
    <summary>CSV import/export</summary>

    <!-- Book Library Import/Export -->
    <div class="import-export-group">
      <h4 class="icon-heading"><MaskedIcon name="book-library" size="48px" colorVar="--color-text-heading" /> Book Library</h4>
      <p class="form-help form-help--import-export-panel">Export or import your book collection as CSV. Includes titles, authors, ISBNs, dimensions, and library status.</p>

      <div class="ie-actions">
        <button class="btn btn-secondary" onclick={handleExportBooks} disabled={exportingBooks}>
          {#if exportingBooks}Exporting...{:else}Export Books{/if}
        </button>

        <button type="button" class="btn btn-secondary" onclick={() => booksFileRef?.click()}>
          Import Books
        </button>
        <input type="file" accept=".csv,.tsv,text/csv" onchange={handleImportBooksFile} style="display:none" bind:this={booksFileRef} aria-label="Import books file" />
      </div>

      {#if importBooksResult}
        <div class="import-result {importBooksResult.errors && importBooksResult.errors.length > 0 ? 'has-errors' : ''}">
          <p>Imported: {importBooksResult.imported} books</p>
          {#if importBooksResult.errors && importBooksResult.errors.length > 0}
            <p class="error-count">{importBooksResult.errors.length} errors occurred</p>
            <details>
              <summary>View errors</summary>
              <ul class="error-list">
                {#each importBooksResult.errors.slice(0, 10) as err, i (i)}
                  <li>{err}</li>
                {/each}
              </ul>
            </details>
          {/if}
        </div>
      {/if}
    </div>

    <!-- System Configuration Import/Export -->
    <div class="import-export-group">
      <h4 class="icon-heading"><MaskedIcon name="gear" size="48px" colorVar="--color-text-heading" /> System Configuration</h4>
      <p class="form-help form-help--import-export-panel">Export or import shelves, containers, LED mappings, controllers, and library settings.</p>

      <div class="ie-actions">
        <button class="btn btn-secondary" onclick={handleExportConfig} disabled={exportingConfig}>
          {#if exportingConfig}Exporting...{:else}Export Configuration{/if}
        </button>

        <button type="button" class="btn btn-secondary" onclick={() => configFileRef?.click()}>
          Import Configuration
        </button>
        <input type="file" accept=".csv,.tsv,text/csv" onchange={handleImportConfigFile} style="display:none" bind:this={configFileRef} aria-label="Import configuration file" />
      </div>

      {#if importConfigResult}
        <div class="import-result {importConfigResult.errors && importConfigResult.errors.length > 0 ? 'has-errors' : ''}">
          <p>Shelves: {importConfigResult.shelves_imported} | Containers: {importConfigResult.containers_imported}</p>
          <p>LED Mappings: {importConfigResult.led_mappings_imported} | Controllers: {importConfigResult.controllers_imported}</p>
          <p>Settings updated: {importConfigResult.settings_updated ? 'Yes' : 'No'}</p>
          {#if importConfigResult.errors && importConfigResult.errors.length > 0}
            <p class="error-count">{importConfigResult.errors.length} errors occurred</p>
            <details>
              <summary>View errors</summary>
              <ul class="error-list">
                {#each importConfigResult.errors.slice(0, 10) as err, i (i)}
                  <li>{err}</li>
                {/each}
              </ul>
            </details>
          {/if}
        </div>
      {/if}
    </div>
  </details>
</section>

<style>
  /* Kept scoped: bare element/attribute selectors must stay component-scoped.
     The .import-result prefix keeps this error-details styling from leaking
     onto the CSV accordion's summary. */
.import-result details summary {
    cursor: pointer;
    color: var(--color-info);
    font-size: 0.85rem;
    margin-top: 0.25rem;
}
</style>
