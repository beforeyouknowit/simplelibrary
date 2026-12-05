<script>
  import './ShelfTabs.css';
  import { SvelteMap } from 'svelte/reactivity';
  // Deleting a shelf lives in the Edit Shelf sidebar (the docked panel), not
  // on the tabs — the tabs are selection/navigation only.
  import { isDemoShelf } from '../lib/shelf-tab-order.js';

  let {
    shelves = [],
    currentShelfUUID = null,
    onSelectShelf = () => {},
    onSelectAll = () => {},
    editMode = false,
    onReorderShelves = () => {},
  } = $props();

  // ---- Drag-to-rearrange (Edit Mode only) ----
  // Pointer-drag a shelf tab to a candidate slot: the other tabs slide
  // apart (local:fly on the reordered each), a dashed placeholder marks the
  // drop zone, and a fixed ghost follows the pointer. On drop, the new
  // movable-tab order is reported to the parent, which persists it in
  // LocalStorage only — NEVER to the database (the DB keeps the canonical
  // A->Z sequence, demo shelf first). The All Shelves tab and the demo
  // shelf are pinned and can never be dragged. Keyboard behaviour is
  // unchanged: Tab / Shift+Tab / Enter select, but never move.
  const DRAG_THRESHOLD_PX = 6;
  let rowEl = $state(null);
  let dragState = $state(null); // { uuid, startX, startY, x, y, width, height, activated, candidateIndex }
  let justReordered = $state(false); // swallows the synthesized post-drag click
  let justReorderedTimer = null;

  const draggedShelf = $derived(
    dragState ? shelves.find((s) => s.shelf_uuid === dragState.uuid) || null : null
  );

  // The render order of the tabs. While an activated drag is in flight the
  // dragged tab sits at its candidate position (an index into the other
  // movable tabs, "rest"), which makes the rest slide; otherwise the prop
  // order (canonical sequence + the parent's LocalStorage overlay) holds.
  const displayOrder = $derived.by(() => {
    if (!dragState?.activated) return shelves;
    const dragged = shelves.find((s) => s.shelf_uuid === dragState.uuid);
    if (!dragged) return shelves;
    const demos = shelves.filter((s) => isDemoShelf(s));
    const rest = shelves.filter((s) => !isDemoShelf(s) && s.shelf_uuid !== dragState.uuid);
    const idx = Math.max(0, Math.min(dragState.candidateIndex ?? 0, rest.length));
    return [...demos, ...rest.slice(0, idx), dragged, ...rest.slice(idx)];
  });

  // The dragged tab's own index among the movable tabs — its insertion
  // position into "rest" (the drop that changes nothing).
  function initialCandidateIndex(shelf) {
    return shelves
      .filter((s) => !isDemoShelf(s))
      .findIndex((s) => s.shelf_uuid === shelf.shelf_uuid);
  }

  function onTabPointerDown(e, shelf) {
    if (!editMode) return; // dragging is an Edit Mode tool
    if (isDemoShelf(shelf)) return; // pinned to the far left, never draggable
    if (e.pointerType === 'mouse' && e.button !== 0) return; // primary button only
    const rect = e.currentTarget.getBoundingClientRect();
    dragState = {
      uuid: shelf.shelf_uuid,
      startX: e.clientX,
      startY: e.clientY,
      x: e.clientX,
      y: e.clientY,
      width: rect.width || 120,
      height: rect.height || 56,
      activated: false,
      candidateIndex: initialCandidateIndex(shelf),
    };
    try {
      e.currentTarget.setPointerCapture(e.pointerId);
    } catch {
      // Capture unavailable (older engines / test envs) — the row-level
      // handlers plus the window fallback below keep the drag alive.
    }
  }

  // Row-level move/up: with pointer capture the events retarget to the
  // captured tab and bubble up to the row; without it they arrive here
  // directly while the pointer is inside the row.
  function onRowPointerMove(e) {
    const drag = dragState;
    if (!drag) return;
    drag.x = e.clientX;
    drag.y = e.clientY;
    if (!drag.activated) {
      if (Math.hypot(e.clientX - drag.startX, e.clientY - drag.startY) < DRAG_THRESHOLD_PX) return;
      drag.activated = true;
    }
    drag.candidateIndex = candidateIndexAt(e.clientX, drag.uuid);
  }

  function onRowPointerUp() {
    const drag = dragState;
    if (!drag) return;
    if (drag.activated) commitReorder(drag);
    dragState = null;
  }

  // Count the tabs whose horizontal midpoint (all but the dragged one) lies
  // left of the pointer. Read LIVE so the hit-test stays correct while the
  // other tabs are mid-slide of their fly transition.
  function candidateIndexAt(clientX, draggedUUID) {
    const row = rowEl;
    if (!row) return 0;
    let idx = 0;
    for (const el of row.querySelectorAll('.shelf-tab:not(.shelf-tab-all)')) {
      if (el.dataset.shelfUuid === draggedUUID) continue; // the placeholder slot
      const r = el.getBoundingClientRect();
      if ((r.left + r.right) / 2 < clientX) idx++;
    }
    return idx;
  }

  function commitReorder(drag) {
    const rest = shelves
      .filter((s) => !isDemoShelf(s))
      .filter((s) => s.shelf_uuid !== drag.uuid)
      .map((s) => s.shelf_uuid);
    const idx = Math.max(0, Math.min(drag.candidateIndex ?? 0, rest.length));
    onReorderShelves([...rest.slice(0, idx), drag.uuid, ...rest.slice(idx)]);
    // The pointer release synthesizes a click on the dragged tab — swallow it
    // so a drag is never mistaken for a shelf selection.
    justReordered = true;
    if (justReorderedTimer) clearTimeout(justReorderedTimer);
    justReorderedTimer = setTimeout(() => (justReordered = false), 500);
  }

  // Safety net: if pointer capture failed and the pointer was released OUTSIDE
  // the row, the row never sees pointerup — a window listener finishes the
  // drag instead of leaving a stranded ghost.
  $effect(() => {
    if (!dragState?.activated) return;
    const onWindowUp = () => onRowPointerUp();
    window.addEventListener('pointerup', onWindowUp);
    window.addEventListener('pointercancel', onWindowUp);
    return () => {
      window.removeEventListener('pointerup', onWindowUp);
      window.removeEventListener('pointercancel', onWindowUp);
    };
  });

  function handleSelect(shelfUUID) {
    if (justReordered) {
      justReordered = false;
      return; // by-product of a drag, not a deliberate tap
    }
    onSelectShelf(shelfUUID);
  }

  // ---- "Slide apart" (FLIP) ----
  // Svelte 5 (5.57) has no keyed-each reorder animation, so when the tab row's
  // DOM order changes (the drag's candidate slot moves) we measure the
  // before/after rect of every tab and tween the delta with a CSS transform.
  // In environments without layout (jsdom tests) the rects are all zero and
  // this is a harmless no-op.
  // Deliberately NOT $state: this is FLIP bookkeeping, not UI state. A
  // tracked value written by this very effect would loop (read + write).
  let prevTabRects = null; // Map<uuid|'all', {left, top}> from the last settle

  $effect(() => {
    const order = displayOrder; // tracked: the effect re-runs on any reorder
    const row = rowEl;
    if (!row) return;

    if (prevTabRects) {
      for (const el of row.querySelectorAll('.shelf-tab')) {
        const key = el.dataset.shelfUuid ?? 'all';
        const before = prevTabRects.get(key);
        if (!before) continue;
        const after = el.getBoundingClientRect();
        const dx = before.left - after.left;
        const dy = before.top - after.top;
        if (!dx && !dy) continue;
        el.classList.add('flipping');
        el.style.transform = `translate(${dx}px, ${dy}px)`;
        void el.offsetWidth; // commit the start position, then release
        el.style.transform = '';
        const done = () => {
          el.classList.remove('flipping');
          el.removeEventListener('transitionend', done);
        };
        el.addEventListener('transitionend', done);
        setTimeout(done, 250); // fallback in case transitionend never fires
      }
    }

    const rects = new SvelteMap();
    for (const el of row.querySelectorAll('.shelf-tab')) {
      const r = el.getBoundingClientRect();
      rects.set(el.dataset.shelfUuid ?? 'all', { left: r.left, top: r.top });
    }
    prevTabRects = rects;
    void order; // the derived is read above for reactivity; silence the linter
  });

</script>

<div class="shelf-tabs" role="presentation" bind:this={rowEl} onpointermove={onRowPointerMove} onpointerup={onRowPointerUp}>
  <!-- "All Shelves" (replaces the old canvas-toolbar button): the aggregate
       view, styled like a shelf tab — house icon in place of the letter, no
       delete, active while the canvas shows all shelves. Pinned, never
       draggable. -->
  <div
    class="shelf-tab shelf-tab-all {currentShelfUUID === null ? 'active' : ''}"
    role="button"
    tabindex={0}
    title="Zoom out to all shelves"
    onclick={() => onSelectAll()}
    onkeydown={(e) => {
      if (e.key === 'Enter' || e.key === ' ') {
        e.preventDefault();
        onSelectAll();
      }
    }}
  >
    <!-- The house SVG is single-colour, so it renders through a CSS mask +
         background fill (an <img> cannot be recoloured from CSS). The fill
         is --color-text-heading — the same token the sidebar logo uses — so
         it flips with the theme (the fixed white fill was invisible on the
         light palette's neutral tab). Same 24px geometry as the old Icon. -->
    <span class="home-icon" role="img" aria-label="All shelves"></span>
    <span class="tab-desc">All Shelves</span>
  </div>
  {#each displayOrder as shelf (shelf.shelf_uuid)}
    {@const draggable = editMode && !isDemoShelf(shelf)}
    {#if dragState?.activated && shelf.shelf_uuid === dragState.uuid}
      <!-- Drop zone: the dragged tab's dashed silhouette at the candidate
           slot; the other tabs fly apart around it. -->
      <div
        class="tab-dropzone"
        data-shelf-uuid={shelf.shelf_uuid}
        style={`width: ${dragState.width}px; height: ${dragState.height}px;`}
      ></div>
    {:else}
      <div
        class="shelf-tab {draggable ? 'draggable' : ''} {currentShelfUUID === shelf.shelf_uuid ? 'active' : ''}"
        role="button"
        tabindex={0}
        data-shelf-uuid={shelf.shelf_uuid}
        onclick={() => handleSelect(shelf.shelf_uuid)}
        onkeydown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); handleSelect(shelf.shelf_uuid); } }}
        onpointerdown={(e) => onTabPointerDown(e, shelf)}
      >
        <span class="tab-letter">{shelf.letter}</span>
        <span class="tab-desc">{shelf.description || 'Untitled'}</span>
      </div>
    {/if}
  {/each}
</div>

<!-- Drag ghost: the dragged tab, out of flow, following the pointer. -->
{#if dragState?.activated && draggedShelf}
  <div
    class="tab-ghost shelf-tabs"
    style={`left: ${dragState.x - dragState.width / 2}px; top: ${dragState.y - dragState.height / 2}px; width: ${dragState.width}px; height: ${dragState.height}px;`}
  >
    <span class="tab-letter">{draggedShelf.letter}</span>
    <span class="tab-desc">{draggedShelf.description || 'Untitled'}</span>
  </div>
{/if}


