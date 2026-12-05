<!-- CouchDBDestroyProgress — the verbose staged-destroy progress for the
     CouchDB flavour: a one-line description of the step the server is
     working on (one per database, then the reinitialise) + a bar. Pure
     display; the parent owns the polling. -->
<script>
  import './CouchDBDestroyProgress.css';

  let { step = 0, stepCount = 0, label = '', error = null, active = false } = $props();

  const pct = $derived(stepCount > 0 ? Math.min(100, Math.round((step / stepCount) * 100)) : 0);
  const showBar = $derived(active || step > 0 || !!error);
</script>

{#if showBar}
  <div class="destroy-progress" aria-live="polite">
    <div class="destroy-progress-label">
      {#if error}
        <span class="destroy-progress-error">✗ {error}</span>
      {:else if label}
        {label}
        {#if stepCount > 0}
          <span class="destroy-progress-count"> ({step}/{stepCount})</span>
        {/if}
      {:else}
        Starting…
      {/if}
    </div>
    <div
      class="destroy-progress-track"
      role="progressbar"
      aria-valuemin="0"
      aria-valuemax="100"
      aria-valuenow={pct}
    >
      <div class="destroy-progress-fill" style="width: {pct}%"></div>
    </div>
  </div>
{/if}
