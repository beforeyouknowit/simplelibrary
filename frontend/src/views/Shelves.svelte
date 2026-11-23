<script>
  import './Shelves.css';
  import { onMount } from 'svelte';
  import {
    listShelves,
    listContainers,
    listBooks,
    listLEDMappings,
    getSettings,
    suggestShelfLetter,
    createShelfGrid,
    uploadShelfImage,
  } from '../lib/api.js';
  import ShelfTabs from '../components/ShelfTabs.svelte';
  import ShelvesCanvas from '../components/ShelvesCanvas.svelte';
  import ShelfSidebar from '../components/ShelfSidebar.svelte';
  import ShelfWizardModal from '../components/ShelfWizardModal.svelte';
  import { consumeShelfWizard } from '../lib/shelf-wizard-intent.js';
  import {
    readSavedTabOrder,
    writeSavedTabOrder,
    applyTabOrder,
  } from '../lib/shelf-tab-order.js';

  // The app-level view switcher (App.svelte) — used by in-modal links such as
  // the empty-container "Go to the Inbox." CTA.
  let { navigate = () => {} } = $props();

  // Page state
  let shelves = $state([]);
  let containers = $state([]);
  let books = $state([]);
  let ledMappings = $state([]);
  let spineDisplay = $state('selected'); // "all" | "selected" | "none" (Settings > Display)
  let loading = $state(true);
  // Whether data has loaded at least once. The spinner (and the canvas
  // unmount it implies) is FIRST-LOAD only: every background refresh
  // (container-modal close, wizard save, shelf delete) re-runs loadData()
  // and a toggling spinner would unmount/remount the canvas, silently
  // resetting its local state — unsaved layout overrides, undo history,
  // selection, lock. Refreshes must be non-destructive.
  let hasLoaded = $state(false);

  // Canvas state — `view` is the canvas' two-way camera target: "all" (the
  // aggregate, all-shelves view) or the selected shelf's UUID (zoomed in).
  let view = $state('all');
  let canvasRef = $state(null);
  let pendingShelfSwitch = $state(null); // UUID waiting for save/discard to complete

  // The canvas' unified edit mode (Edit Shelves /
  // Edit Containers) + the container selection in the zoomed view: the
  // multi-selection set + its primary (the last container touched, which
  // the sidebar's form edits). Both are owned here so the sidebar can
  // appear / read them next to the canvas.
  let editMode = $state(false);
  let selectedContainerUUID = $state(null);
  let containerSelection = $state([]);
  // The sidebar's docked edge (the flip control in its header; persisted).
  const SIDEBAR_SIDE_KEY = 'shelves.sidebar.side.v1';
  let sidebarSide = $state(
    (() => {
      try {
        return localStorage.getItem(SIDEBAR_SIDE_KEY) === 'left' ? 'left' : 'right';
      } catch {
        return 'right';
      }
    })()
  );
  function flipSidebarSide() {
    sidebarSide = sidebarSide === 'left' ? 'right' : 'left';
    try {
      localStorage.setItem(SIDEBAR_SIDE_KEY, sidebarSide);
    } catch {
      // Storage unavailable (private mode) — the preference just won't persist.
    }
  }

  // The shelf-tab order overlay: the API returns the canonical
  // sequence (demo shelf first, then A->Z; the DB is the source of truth
  // across devices), and this browser's drag-rearrangement is layered on
  // top, persisted in LocalStorage only (never sent to the server). The
  // canvas itself keeps the canonical {shelves} order — the tabs are a
  // presentation concern.
  let savedTabOrder = $state(readSavedTabOrder());
  const orderedShelves = $derived(applyTabOrder(shelves, savedTabOrder));

  function handleTabReorder(uuids) {
    savedTabOrder = uuids;
    writeSavedTabOrder(uuids);
  }

  // The sidebar renders ONLY in the zoomed view while edit is on (and only
  // for a shelf that still exists).
  const focusedShelf = $derived(
    view === 'all' ? null : shelves.find((s) => s.shelf_uuid === view) || null
  );
  const sidebarVisible = $derived(editMode && !!focusedShelf);

  // Enter (with a container selected) moves keyboard focus into the
  // sidebar's Grid & containers control — the label field for a single
  // selection, the batch "turn off" checkbox for a multi. The branch mirrors
  // the sidebar's own multiSelected derivation (selection UUIDs that still
  // exist in the current data).
  function focusSidebarGridControl() {
    const real = containerSelection.filter((u) =>
      containers.some((c) => c.container_uuid === u)
    );
    document.getElementById(real.length > 1 ? 'batch-ignored' : 'container-label')?.focus();
  }

  // The sidebar's top edge must sit just
  // BELOW the canvas toolbar — but the toolbar flex-wraps, so its height is
  // viewport-dependent (a static offset overlapped it). Measure the toolbar's
  // bottom edge (relative to the canvas area) and pass it through a CSS
  // custom property; a ResizeObserver re-measures on any wrap/unwrap.
  let canvasAreaRef = $state(null);
  let sidebarTop = $state(96);
  $effect(() => {
    const area = canvasAreaRef;
    if (!area || typeof ResizeObserver === 'undefined') return; // jsdom/tests
    const toolbar = area.querySelector('.canvas-toolbar');
    const measure = () => {
      const t = toolbar?.getBoundingClientRect();
      const a = area.getBoundingClientRect();
      if (t && a) sidebarTop = Math.max(0, Math.round(t.bottom - a.top) + 8);
    };
    measure();
    const ro = new ResizeObserver(measure);
    if (toolbar) ro.observe(toolbar);
    ro.observe(area);
    return () => ro.disconnect();
  });

  // Wizard defaults (the span / per-row / per-column / per-cell arrays are
  // the grid features; the wizard normalises them to the grid size).
  const WIZARD_DEFAULTS = () => ({
    shelfLetter: 'A',
    description: '',
    gridRows: 3,
    gridColumns: 2,
    fillOrder: 'reading',
    uniformity: 'same',
    outerWidth: 0,
    outerHeight: 0,
    outerDepth: 0,
    containerWidth: 0,
    containerHeight: 0,
    containerDepth: 0,
    fillColour: '#F5F5F5',
    imageFile: null,
    uploadedImageURL: '',
    spans: [],
    rowHeights: [],
    colWidths: [],
    cellDims: [],
    disabledCells: [], // "r,c" keys of the disabled (reserved) compartments
  });
  let wizardOpen = $state(false);
  let wizardStep = $state(0);
  let wizardData = $state(WIZARD_DEFAULTS());

  onMount(async () => {
    await loadData();
    // Cross-view intent: the Check-In "no space" state's Add Shelf button asks
    // for the wizard to open as soon as this page is ready.
    if (consumeShelfWizard()) startWizard();
  });

  async function loadData() {
    if (!hasLoaded) loading = true;
    try {
      const [shelvesData, containersData, booksData, ledData, settingsData] =
        await Promise.all([
          listShelves(),
          listContainers(),
          listBooks(),
          listLEDMappings(),
          getSettings(),
        ]);
      if (shelvesData.success) shelves = shelvesData.data;
      if (containersData.success) containers = containersData.data;
      if (booksData.success) books = booksData.data;
      if (ledData.success) ledMappings = ledData.data || [];
      if (settingsData.success) {
        spineDisplay = settingsData.data?.library?.spine_display || 'selected';
      }
    } catch (err) {
      console.error('Shelves: failed to load data', err);
    } finally {
      loading = false;
      hasLoaded = true;
    }
  }

  function selectShelf(shelfUUID) {
    if (view === shelfUUID) return;

    // Check for unsaved changes before switching shelves (the canvas' guard —
    // it prompts before the switch proceeds).
    if (canvasRef && canvasRef.hasUnsavedChanges) {
      // Store the pending switch so onDiscarded can complete it
      pendingShelfSwitch = shelfUUID;
      const allow = canvasRef.promptUnsavedChanges();
      if (!allow) return; // User chose to save/discard, shelf will switch after
    }

    pendingShelfSwitch = null;
    view = shelfUUID;
  }

  // Duplicate a shelf (item 44): the canvas' [Duplicate] reports the copy's
  // UUID back; re-load (the copy lands at the end of the shelf row) and
  // focus it — the same landing behaviour as a freshly drawn shelf.
  async function handleShelfDuplicated(newShelfUUID) {
    await loadData();
    if (newShelfUUID) selectShelf(newShelfUUID);
  }

  // The tab row's "All Shelves" button (replaces the old canvas-toolbar
  // button): the same unsaved-changes guard as shelf switching, then the
  // canvas' own goToAll (deselect + camera) with the view as fallback.
  function selectAllShelves() {
    if (view === 'all') return;
    if (canvasRef && canvasRef.hasUnsavedChanges) {
      pendingShelfSwitch = 'all';
      const allow = canvasRef.promptUnsavedChanges();
      if (!allow) return; // User chose to save/discard; completes on discard
    }
    pendingShelfSwitch = null;
    if (canvasRef && canvasRef.goToAll) canvasRef.goToAll();
    view = 'all';
  }

  function startWizard() {
    wizardStep = 0;

    // Reset form data, then open the modal.
    // Setting wizardOpen AFTER the letter resolves ensures the effect
    // syncs localData with the correct suggested letter.
    suggestShelfLetter().then((d) => {
      // API returns { success: true, data: { letter: "B" } }
      const letter = d.success ? (d.data?.letter || 'A') : 'A';
      console.log('[Shelves] startWizard: API returned letter', letter);

      // Reset ALL wizard data, not just the letter.
      // This ensures stale values from a previous session don't persist.
      wizardData = {
        ...WIZARD_DEFAULTS(),
        shelfLetter: letter,
      };

      console.log('[Shelves] startWizard: wizardData is now', JSON.stringify({
        shelfLetter: wizardData.shelfLetter,
        gridRows: wizardData.gridRows,
      }));

      wizardOpen = true;
    }).catch((err) => {
      console.error('[Shelves] startWizard: API error', err);
      wizardData = WIZARD_DEFAULTS();
      wizardOpen = true;
    });
  }

  function closeWizard() {
    wizardOpen = false;
    wizardStep = 0;
  }

  function handleWizardStepChange(step) {
    wizardStep = step;
  }

  function handleWizardImageUpload(file) {
    wizardData.imageFile = file;
  }

  function handleCanvasDiscarded() {
    // After the canvas discards changes, complete any pending shelf switch
    if (pendingShelfSwitch) {
      view = pendingShelfSwitch;
      pendingShelfSwitch = null;
    }
  }

  async function finishWizard(data) {
    console.log('[Shelves] finishWizard received:', JSON.stringify({
      shelfLetter: data?.shelfLetter,
      description: data?.description,
      gridRows: data?.gridRows,
    }));
    // Use the wizard's local data (passed from modal), not parent's wizardData
    const d = data || wizardData;

    try {
      const result = await createShelfGrid({
        letter: d.shelfLetter,
        description: d.description,
        width: d.outerWidth,
        height: d.outerHeight,
        depth: d.outerDepth,
        grid_rows: d.gridRows,
        grid_columns: d.gridColumns,
        fill_order: d.fillOrder,
        container_width: d.containerWidth,
        container_height: d.containerHeight,
        container_depth: d.containerDepth,
        fill_colour: d.fillColour,
        // The wizard's grid features: merged cell regions +
        // the non-uniform sizing overrides ('same' sends an empty array).
        spans: d.spans || [],
        container_dims: d.containerDims || [],
        ignored_cells: d.ignoredCells || [],
      });

      if (!result.success) {
        alert(`Failed to create shelf: ${result.error}`);
        closeWizard();
        return;
      }

      // Upload image if provided
      if (d.imageFile && result.data?.shelf) {
        const uploadResult = await uploadShelfImage(result.data.shelf.shelf_uuid, d.imageFile);
        if (uploadResult.success) {
          wizardData.uploadedImageURL = uploadResult.data.image_url;
        }
      }

      // Reload data and zoom to the new shelf
      await loadData();
      closeWizard();

      if (result.data?.shelf) {
        selectShelf(result.data.shelf.shelf_uuid);
      }
    } catch (err) {
      console.error('Shelves: finishWizard error', err);
      alert(`Failed to create shelf: ${err.message}`);
      closeWizard();
    }
  }

  function getContainersForShelf(shelfUUID) {
    return containers.filter((c) => c.belongs_to_shelf === shelfUUID);
  }

  async function handleDeleteShelf(deletedUUID) {
    // Reload data after deletion
    await loadData();

    // The sidebar only exists while a shelf is focused, so the deleted shelf
    // is always the focused one: fall back to the aggregate view and end the
    // edit session (which collapses the sidebar itself).
    if (view === deletedUUID) {
      view = 'all';
      editMode = false;
    }
  }
</script>

<div class="shelves-page">
  <div class="page-header page-header--shelves">
    <h2>My Shelves</h2>
    <button class="btn btn-primary btn-primary--shelves" onclick={startWizard}>+ Add Shelf</button>
  </div>

  {#if loading}
    <div class="loading-state loading-state--shelves">
      <div class="spinner spinner--shelves"></div>
      <p>Loading shelves...</p>
    </div>
  {:else}

    <!-- Canvas Area (includes toolbar and canvas) -->
    <div class="canvas-area" bind:this={canvasAreaRef}>
      {#if shelves.length === 0}
        <div class="empty-canvas">
          <p>No shelves configured yet. Click <strong>+ Add Shelf</strong> to get started.</p>
          <p class="hint">You'll be guided through a wizard to configure your bookshelf layout.</p>
        </div>
      {:else}
        <!-- Shelf Selector Tabs (the canvas' `view` drives which is "active").
             `orderedShelves` = canonical API order + the LocalStorage drag
             overlay; editMode enables the drag-to-rearrange. -->
        <ShelfTabs
          shelves={orderedShelves}
          currentShelfUUID={view === 'all' ? null : view}
          onSelectShelf={selectShelf}
          onSelectAll={selectAllShelves}
          editMode={editMode}
          onReorderShelves={handleTabReorder}
        />

        <!-- All-shelves Konva canvas (includes toolbar) -->
        <ShelvesCanvas
          bind:this={canvasRef}
          {shelves}
          {containers}
          {books}
          {ledMappings}
          {spineDisplay}
          bind:view
          bind:editMode
          bind:selectedContainerUUID
          bind:containerSelection
          sidebarVisible={sidebarVisible}
          sidebarSide={sidebarSide}
          onFocusSidebar={focusSidebarGridControl}
          {navigate}
          onDataChanged={loadData}
          onDiscarded={handleCanvasDiscarded}
          onDuplicated={handleShelfDuplicated}
        />

        <!-- The docked sidebar: the retired Edit Shelf
             modal's fields + the selected container's Grid & containers
             editor. It OVERLAYS the canvas edge — the stage size (and the
             camera) is untouched by it. -->
        {#if sidebarVisible}
          <!-- sidebarTop = the measured toolbar-bottom offset (the $effect above);
               ShelfSidebar applies it to its own root as --sidebar-top. -->
          <ShelfSidebar
            shelf={focusedShelf}
            allShelves={shelves}
            {containers}
            {books}
            {selectedContainerUUID}
            containerSelection={containerSelection}
            onClearSelection={() => {
              selectedContainerUUID = null;
              containerSelection = [];
            }}
            side={sidebarSide}
            onFlipSide={flipSidebarSide}
            onToggleEdit={() => (editMode = false)}
            onDataChanged={loadData}
            onDeleteShelf={handleDeleteShelf}
            sidebarTop={sidebarTop}
          />
        {/if}
      {/if}
    </div>

    <!-- Add Shelf Wizard Modal -->
    <ShelfWizardModal
      {wizardOpen}
      {wizardStep}
      {wizardData}
      onClose={closeWizard}
      onStepChange={handleWizardStepChange}
      onImageUpload={handleWizardImageUpload}
      onFinish={finishWizard}
    />

  {/if}
</div>


