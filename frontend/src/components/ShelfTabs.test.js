import { describe, it, expect, vi } from 'vitest';
import { render, fireEvent, waitFor } from '@testing-library/svelte/svelte5';
import ShelfTabs from './ShelfTabs.svelte';


describe('ShelfTabs', () => {
  const mockShelves = [
    { shelf_uuid: '1', letter: 'A', description: 'Main Bookshelf' },
    { shelf_uuid: '2', letter: 'B', description: 'Side Shelf' },
  ];

  it('renders tabs for each shelf, plus the leading All Shelves tab', () => {
    const { container } = render(ShelfTabs, {
      shelves: mockShelves,
      currentShelfUUID: null,
    });

    const tabs = container.querySelectorAll('.shelf-tab');
    expect(tabs).toHaveLength(3); // All Shelves + A + B
    expect(container.querySelector('.shelf-tab-all')).toBeInTheDocument();
  });

  it('highlights the active tab', () => {
    const { container } = render(ShelfTabs, {
      shelves: mockShelves,
      currentShelfUUID: '1',
    });

    const tabs = container.querySelectorAll('.shelf-tab');
    expect(tabs[0]).not.toHaveClass('active'); // All Shelves
    expect(tabs[1]).toHaveClass('active'); // A
    expect(tabs[2]).not.toHaveClass('active'); // B
  });

  it('highlights the All Shelves tab when no shelf is selected', () => {
    const { container } = render(ShelfTabs, {
      shelves: mockShelves,
      currentShelfUUID: null,
    });

    const allTab = container.querySelector('.shelf-tab-all');
    expect(allTab).toHaveClass('active');
  });

  it('calls onSelectShelf when a shelf tab is clicked', async () => {
    const handleSelect = vi.fn();
    const { container } = render(ShelfTabs, {
      shelves: mockShelves,
      currentShelfUUID: null,
      onSelectShelf: handleSelect,
    });

    const tabs = container.querySelectorAll('.shelf-tab');
    await fireEvent.click(tabs[2]); // B (index shifted by the All Shelves tab)

    expect(handleSelect).toHaveBeenCalledWith('2');
  });

  it('calls onSelectAll when the All Shelves tab is clicked', async () => {
    const handleSelectAll = vi.fn();
    const { container } = render(ShelfTabs, {
      shelves: mockShelves,
      currentShelfUUID: '1',
      onSelectAll: handleSelectAll,
    });

    await fireEvent.click(container.querySelector('.shelf-tab-all'));
    expect(handleSelectAll).toHaveBeenCalledTimes(1);
  });

  it('displays shelf letter and description', () => {
    const { getByText } = render(ShelfTabs, {
      shelves: mockShelves,
      currentShelfUUID: null,
    });

    expect(getByText('A')).toBeInTheDocument();
    expect(getByText('Main Bookshelf')).toBeInTheDocument();
  });

  it('shows "Untitled" when description is missing', () => {
    const shelves = [{ shelf_uuid: '1', letter: 'C' }];
    const { getByText } = render(ShelfTabs, {
      shelves,
      currentShelfUUID: null,
    });

    expect(getByText('Untitled')).toBeInTheDocument();
  });

  it('handles empty shelves array (only the All Shelves tab remains)', () => {
    const { container } = render(ShelfTabs, {
      shelves: [],
      currentShelfUUID: null,
    });

    const tabs = container.querySelectorAll('.shelf-tab');
    expect(tabs).toHaveLength(1);
    expect(tabs[0]).toHaveClass('shelf-tab-all');
  });
});

// jsdom has no layout: give the tabs a stable, known rect per UUID (120px
// wide, 8px gap; the All tab 96px) so the drag hit-test has geometry to
// work with. Mocking per element means the rects survive DOM reordering.
const RECT_LEFT = { '1': 104, '2': 232, '3': 360 };
function mockTabRects(container) {
  for (const el of container.querySelectorAll('.shelf-tab')) {
    const isAll = el.classList.contains('shelf-tab-all');
    const left = isAll ? 0 : RECT_LEFT[el.dataset.shelfUuid] ?? 0;
    const width = isAll ? 96 : 120;
    el.getBoundingClientRect = () => ({
      left, top: 0, right: left + width, bottom: 44, width, height: 44, x: left, y: 0,
    });
  }
}

if (typeof window !== 'undefined' && typeof window.PointerEvent === 'undefined') {
  window.PointerEvent = class PointerEvent extends MouseEvent {
    constructor(type, options = {}) {
      super(type, options);
      this.pointerId = options.pointerId ?? 1;
      this.pointerType = options.pointerType ?? 'mouse';
      this.isPrimary = options.isPrimary ?? true;
    }
  };
}

describe('ShelfTabs drag-to-rearrange (Edit Mode)', () => {
  const threeShelves = [
    { shelf_uuid: '1', letter: 'A', description: 'Alpha' },
    { shelf_uuid: '2', letter: 'B', description: 'Beta' },
    { shelf_uuid: '3', letter: 'C', description: 'Gamma' },
  ];

  // Midpoints from mockTabRects: A=164, B=292, C=420 (all at y 22).
  it('a pointer drag past the threshold reorders and calls onReorderShelves', async () => {
    const handleReorder = vi.fn();
    const { container } = render(ShelfTabs, {
      shelves: threeShelves,
      currentShelfUUID: null,
      editMode: true,
      onReorderShelves: handleReorder,
    });
    mockTabRects(container);
    const row = container.querySelector('.shelf-tabs');
    const tabA = container.querySelectorAll('.shelf-tab:not(.shelf-tab-all)')[0];

    fireEvent.pointerDown(tabA, { clientX: 164, clientY: 22, pointerId: 1, button: 0 });
    // Far past tab C's midpoint (420) → candidate = after C.
    fireEvent.pointerMove(row, { clientX: 500, clientY: 22 });

    // Mid-drag: the dashed drop zone + the ghost are visible. (The DOM
    // flushes on a microtask, so the assertions wait for it.)
    await waitFor(() => expect(container.querySelector('.tab-dropzone')).toBeInTheDocument());
    expect(container.querySelector('.tab-ghost')).toBeInTheDocument();

    fireEvent.pointerUp(row, { clientX: 500, clientY: 22 });
    expect(handleReorder).toHaveBeenCalledWith(['2', '3', '1']);
  });

  it('a sub-threshold movement does NOT reorder (and the click still selects)', async () => {
    const handleSelect = vi.fn();
    const handleReorder = vi.fn();
    const { container } = render(ShelfTabs, {
      shelves: threeShelves,
      currentShelfUUID: null,
      editMode: true,
      onSelectShelf: handleSelect,
      onReorderShelves: handleReorder,
    });
    mockTabRects(container);
    const row = container.querySelector('.shelf-tabs');
    const tabA = container.querySelectorAll('.shelf-tab:not(.shelf-tab-all)')[0];

    fireEvent.pointerDown(tabA, { clientX: 164, clientY: 22, pointerId: 1, button: 0 });
    fireEvent.pointerMove(row, { clientX: 167, clientY: 22 }); // 3px < the 6px threshold
    fireEvent.pointerUp(row, { clientX: 167, clientY: 22 });

    expect(handleReorder).not.toHaveBeenCalled();
    expect(container.querySelector('.tab-ghost')).not.toBeInTheDocument();

    // A plain click (no drag) still selects the shelf.
    fireEvent.click(tabA);
    expect(handleSelect).toHaveBeenCalledWith('1');
  });

  it('does not start a drag outside Edit Mode', async () => {
    const handleReorder = vi.fn();
    const { container } = render(ShelfTabs, {
      shelves: threeShelves,
      currentShelfUUID: null,
      editMode: false, // default
      onReorderShelves: handleReorder,
    });
    mockTabRects(container);
    const row = container.querySelector('.shelf-tabs');
    const tabA = container.querySelectorAll('.shelf-tab:not(.shelf-tab-all)')[0];

    fireEvent.pointerDown(tabA, { clientX: 164, clientY: 22, pointerId: 1, button: 0 });
    fireEvent.pointerMove(row, { clientX: 500, clientY: 22 });
    fireEvent.pointerUp(row, { clientX: 500, clientY: 22 });

    expect(handleReorder).not.toHaveBeenCalled();
    expect(container.querySelector('.tab-ghost')).not.toBeInTheDocument();
    expect(tabA).not.toHaveClass('draggable');
  });

  it('never drags the demo shelf (it stays pinned first)', async () => {
    const handleReorder = vi.fn();
    const shelves = [
      { shelf_uuid: 'demo', letter: 'DEMO', description: 'Demo shelf' },
      ...threeShelves,
    ];
    const { container } = render(ShelfTabs, {
      shelves,
      currentShelfUUID: null,
      editMode: true,
      onReorderShelves: handleReorder,
    });
    mockTabRects(container);
    const row = container.querySelector('.shelf-tabs');
    const demoTab = [...container.querySelectorAll('.shelf-tab')].find((t) =>
      t.textContent.includes('DEMO')
    );
    void row; // the pointer events below fire on the row; keep the ref

    fireEvent.pointerDown(demoTab, { clientX: 30, clientY: 22, pointerId: 1, button: 0 });
    fireEvent.pointerMove(row, { clientX: 500, clientY: 22 });
    fireEvent.pointerUp(row, { clientX: 500, clientY: 22 });

    expect(handleReorder).not.toHaveBeenCalled();
    expect(container.querySelector('.tab-ghost')).not.toBeInTheDocument();
  });

  it('dragging a non-demo tab keeps the demo shelf pinned first', async () => {
    const handleReorder = vi.fn();
    const shelves = [
      { shelf_uuid: 'demo', letter: 'DEMO', description: 'Demo shelf' },
      ...threeShelves,
    ];
    const { container } = render(ShelfTabs, {
      shelves,
      currentShelfUUID: null,
      editMode: true,
      onReorderShelves: handleReorder,
    });
    mockTabRects(container);
    const row = container.querySelector('.shelf-tabs');
    // With the demo pinned first, [0] would be the demo tab — select 'A' by
    // its letter instead.
    const tabA = [...container.querySelectorAll('.shelf-tab:not(.shelf-tab-all)')].find((t) =>
      t.querySelector('.tab-letter')?.textContent === 'A'
    );

    fireEvent.pointerDown(tabA, { clientX: 164, clientY: 22, pointerId: 1, button: 0 });
    fireEvent.pointerMove(row, { clientX: 500, clientY: 22 });
    fireEvent.pointerUp(row, { clientX: 500, clientY: 22 });

    // Only the movable tabs are reported; the parent re-pins the demo.
    expect(handleReorder).toHaveBeenCalledWith(['2', '3', '1']);
  });

  it('swallows the synthesized post-drag click (no accidental shelf selection)', async () => {
    const handleSelect = vi.fn();
    const handleReorder = vi.fn();
    const { container } = render(ShelfTabs, {
      shelves: threeShelves,
      currentShelfUUID: null,
      editMode: true,
      onSelectShelf: handleSelect,
      onReorderShelves: handleReorder,
    });
    mockTabRects(container);
    const row = container.querySelector('.shelf-tabs');
    const tabA = container.querySelectorAll('.shelf-tab:not(.shelf-tab-all)')[0];

    fireEvent.pointerDown(tabA, { clientX: 164, clientY: 22, pointerId: 1, button: 0 });
    fireEvent.pointerMove(row, { clientX: 500, clientY: 22 });
    fireEvent.pointerUp(row, { clientX: 500, clientY: 22 });

    // The pointer release synthesizes a click on the dragged tab — it must
    // be treated as a drag by-product, not a selection.
    fireEvent.click(tabA);
    expect(handleSelect).not.toHaveBeenCalled();
    expect(handleReorder).toHaveBeenCalledTimes(1);
  });

  it('marks movable tabs with the draggable cursor class in Edit Mode only', () => {
    const { container: c1 } = render(ShelfTabs, {
      shelves: threeShelves,
      currentShelfUUID: null,
      editMode: true,
    });
    expect(c1.querySelectorAll('.shelf-tab.draggable')).toHaveLength(3);

    const { container: c2 } = render(ShelfTabs, {
      shelves: threeShelves,
      currentShelfUUID: null,
    });
    expect(c2.querySelectorAll('.shelf-tab.draggable')).toHaveLength(0);
  });
});
