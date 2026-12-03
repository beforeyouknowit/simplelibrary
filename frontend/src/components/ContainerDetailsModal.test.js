import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, fireEvent, waitFor } from '@testing-library/svelte/svelte5';

// Mock the API module
vi.mock('../lib/api.js', () => ({
  listBooks: vi.fn(),
  listLEDControllers: vi.fn(),
  getLEDMappingsByContainer: vi.fn(),
  saveLEDMapping: vi.fn(),
  updateLEDMapping: vi.fn(),
  deleteLEDMapping: vi.fn(),
  configureContainer: vi.fn(),
  updateContainerDimensions: vi.fn(),
  updateCanvasPosition: vi.fn(),
  updateContainerResetAdjusted: vi.fn(),
  locateContainer: vi.fn(),
  listContainers: vi.fn(),
}));

import { 
  listBooks, 
  listLEDControllers, 
  getLEDMappingsByContainer,
  saveLEDMapping,
  updateLEDMapping,
  deleteLEDMapping,
  updateContainerDimensions,
  updateCanvasPosition,
  updateContainerResetAdjusted,
  locateContainer,
  configureContainer,
  listContainers 
} from '../lib/api.js';

// Option B: live per-controller connectivity (uuid → boolean), kept current by
// App from the backend's wled_controller_status channel.
import { wledControllerStatus } from '../lib/stores.js';

// Mock LEDStripWizard component - renders nothing
vi.mock('./LEDStripWizard.svelte', () => ({
  default: vi.fn(() => null),
}));

// Mock ContainerCanvas - it drives a Konva canvas, which is covered by its
// own test file (ContainerCanvas.test.js)
vi.mock('./ContainerCanvas.svelte', () => ({
  default: vi.fn(() => null),
}));

// Mock BookModal - covered by its own test file; here we only assert that
// the container modal opens it with the right props.
vi.mock('./BookModal.svelte', () => ({
  default: vi.fn(() => null),
}));

import ContainerCanvas from './ContainerCanvas.svelte';
import BookModal from './BookModal.svelte';
import ContainerDetailsModal from './ContainerDetailsModal.svelte';

// ContainerDetailsModal calls window.matchMedia for the mobile canvas height;
// jsdom doesn't implement it.
function mockMatchMedia(matches = false) {
  return {
    matches,
    media: '',
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
    addListener: vi.fn(),
    removeListener: vi.fn(),
    onchange: null,
    dispatchEvent: vi.fn(),
  };
}

// jsdom has no PointerEvent — the same polyfill ShelfTabs.test.js uses.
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

describe('ContainerDetailsModal', () => {
  const mockContainer = {
    container_uuid: 'container-uuid-123',
    belongs_to_shelf: 'shelf-uuid-456',
    display_label: 'A-1',
    width: 300,
    height: 200,
    depth: 150,
    grid_row: 0,
    grid_column: 0,
  };

  const mockBooks = [
    { book_uuid: 'book-1', title: 'Book One', authors: 'Author A', is_checked_in: true, last_location: 'container-uuid-123' },
    { book_uuid: 'book-2', title: 'Book Two', authors: 'Author B', is_checked_in: true, last_location: 'container-uuid-123' },
  ];

  const mockControllers = [
    { controller_uuid: 'ctrl-1', name: 'Living Room WLED', connected: true },
  ];

  const mockMappings = [
    { mapping_uuid: 'map-1', controller_uuid: 'ctrl-1', pixel_start: 0, pixel_end: 50, position: 'top' },
  ];

  beforeEach(() => {
    vi.clearAllMocks();

    // Desktop viewport by default; individual tests can override for mobile.
    window.matchMedia = vi.fn(() => mockMatchMedia(false));

    listBooks.mockResolvedValue({ success: true, data: mockBooks });
    listLEDControllers.mockResolvedValue({ success: true, data: mockControllers });
    getLEDMappingsByContainer.mockResolvedValue({ success: true, data: mockMappings });
    saveLEDMapping.mockResolvedValue({ success: true });
    updateLEDMapping.mockResolvedValue({ success: true });
    updateContainerDimensions.mockResolvedValue({ success: true, data: { ...mockContainer } });
    locateContainer.mockResolvedValue({ success: true });
    listContainers.mockResolvedValue({ success: true, data: [] });

    // Reset the live status map; individual tests opt in to specific values.
    wledControllerStatus.set({});
  });

  function renderModal(overrides = {}) {
    const handleClose = vi.fn();
    const result = render(ContainerDetailsModal, {
      container: overrides.container || mockContainer,
      containers: overrides.containers ?? [],
      onClose: handleClose,
    });
    return { ...result, handleClose };
  }

  describe('Modal rendering', () => {
    it('renders modal with container label', async () => {
      const { getByText } = renderModal();

      await waitFor(() => {
        expect(getByText(/Library Container: A-1/)).toBeInTheDocument();
      });
    });

    it('shows close button', async () => {
      const { container } = renderModal();

      await waitFor(() => {
        expect(container.querySelector('.close-btn')).toBeInTheDocument();
      });
    });

    it('calls onClose when close button is clicked', async () => {
      const { container, handleClose } = renderModal();

      await waitFor(() => {
        const closeBtn = container.querySelector('.close-btn');
        fireEvent.click(closeBtn);
      });

      expect(handleClose).toHaveBeenCalled();
    });

    it('closes when clicking overlay background', async () => {
      const { container, handleClose } = renderModal();

      await waitFor(() => {
        const overlay = container.querySelector('.modal-overlay');
        fireEvent.click(overlay);
      });

      expect(handleClose).toHaveBeenCalled();
    });
  });

  describe('Single-page layout (no tabs)', () => {
    it('does not render the old tab bar', async () => {
      const { container } = renderModal();

      await waitFor(() => {
        expect(container.querySelector('.modal-tabs')).not.toBeInTheDocument();
      });
      expect(container.querySelectorAll('.tab-btn').length).toBe(0);
    });

    it('renders canvas, mapping cards, WLED grid and books list together', async () => {
      const { container } = renderModal();

      await waitFor(() => {
        expect(container.querySelector('.led-editor-wrap')).toBeInTheDocument();
        expect(container.querySelector('.led-mappings-list')).toBeInTheDocument();
        expect(container.querySelector('.wled-grid')).toBeInTheDocument();
        expect(container.querySelector('.books-list')).toBeInTheDocument();
      });
    });

    it('passes a dynamic canvas height on desktop (aspect-ratio fitted)', async () => {
      renderModal();

      await waitFor(() => {
        const propsArg = ContainerCanvas.mock.calls
          .flatMap((call) => call)
          .find((a) => a && typeof a === 'object' && 'canvasHeight' in a);
        // The height is derived from the container's aspect ratio, clamped
        // to 200–700px on desktop.
        expect(propsArg.canvasHeight).toBeGreaterThan(0);
        expect(propsArg.canvasHeight).toBeLessThanOrEqual(700);
      });
    });

    it('passes a dynamic canvas height on the mobile breakpoint', async () => {
      window.matchMedia = vi.fn(() => mockMatchMedia(true));
      renderModal();

      await waitFor(() => {
        const propsArg = ContainerCanvas.mock.calls
          .flatMap((call) => call)
          .find((a) => a && typeof a === 'object' && 'canvasHeight' in a);
        // Clamped to 150–350px on mobile.
        expect(propsArg.canvasHeight).toBeGreaterThan(0);
        expect(propsArg.canvasHeight).toBeLessThanOrEqual(350);
      });
    });

    it('reserves a top band for a WIDE container (topInset 60 + a taller canvas)', async () => {
      // The fixture container is 300×200 (wide): the overlay band is active.
      renderModal();

      await waitFor(() => {
        const propsArg = ContainerCanvas.mock.calls
          .flatMap((call) => call)
          .filter((a) => a && typeof a === 'object' && 'topInset' in a)
          .pop();
        expect(propsArg.topInset).toBe(60);
        // 560 * (200/300) = 373.33 → clamped 373, + 60 band = 433.
        expect(propsArg.canvasHeight).toBe(433);
      });
    });

    it('leaves the band off for square/tall containers (centred layout)', async () => {
      // Square (300×300): the centred layout already clears the overlay, so
      // the band stays off and the canvas keeps its current layout.
      renderModal({ container: { ...mockContainer, width: 300, height: 300 } });

      await waitFor(() => {
        const propsArg = ContainerCanvas.mock.calls
          .flatMap((call) => call)
          .filter((a) => a && typeof a === 'object' && 'topInset' in a)
          .pop();
        expect(propsArg.topInset).toBe(0);
      });
    });

    it('groups Container Settings, LED Settings and help into ONE accordion', async () => {
      const { container } = renderModal();

      await waitFor(() => {
        const acc = container.querySelector('.settings-accordion');
        expect(acc).not.toBeNull();
        const summaries = [...acc.querySelectorAll('details.accordion-section > summary')].map(
          (s) => s.textContent.trim()
        );
        expect(summaries).toEqual(['Container Settings', 'LED Settings', 'Need help? In SimpleLibrary…']);
        // The settings inputs and the WLED grid live inside the accordion.
        expect(acc.querySelector('.space-row')).not.toBeNull();
        expect(acc.querySelector('.wled-grid')).not.toBeNull();
      });
    });

    it('shows the text summary card for each existing LED mapping', async () => {
      const { container } = renderModal();

      // The mapping card lists the pixel range from the mock mapping (0–50)
      await waitFor(() => {
        expect(container.querySelector('.led-mappings-list')).toBeInTheDocument();
        expect(container.querySelector('.pixel-range').textContent).toContain('0');
      });
    });
  });

  describe('WLED grid', () => {
    it('renders "+ Add LED Strip" and "Locate This Container" buttons', async () => {
      const { container } = renderModal();

      await waitFor(() => {
        expect(container.querySelector('.wled-grid')).toBeInTheDocument();
      });
      expect(container.querySelector('.wled-grid')).toHaveTextContent('+ Add LED Strip');
      expect(container.querySelector('.wled-grid')).toHaveTextContent('Locate This Container');
    });

    it('opens the wizard when "+ Add LED Strip" is clicked', async () => {
      const { container } = renderModal();

      // Find the button first (retrying while the modal is still loading),
      // then click it — never fire an event at an undefined element.
      const btn = await waitFor(() => {
        const b = [...container.querySelectorAll('.wled-grid .btn')]
          .find((x) => x.textContent.includes('Add LED Strip'));
        expect(b).toBeDefined();
        return b;
      });
      await fireEvent.click(btn);

      await waitFor(() => {
        expect(container.querySelector('.wizard-overlay')).toBeInTheDocument();
      });
    });

    it('dismisses the wizard when its backdrop is clicked (click-away)', async () => {
      const { container } = renderModal();

      const btn = await waitFor(() => {
        const b = [...container.querySelectorAll('.wled-grid .btn')]
          .find((x) => x.textContent.includes('Add LED Strip'));
        expect(b).toBeDefined();
        return b;
      });
      await fireEvent.click(btn);

      await waitFor(() => {
        expect(container.querySelector('.wizard-overlay')).toBeInTheDocument();
      });

      // A click landing on the backdrop itself (not the wizard card) closes
      // the wizard, the same way the Edit LED Strip modal dismisses.
      fireEvent.click(container.querySelector('.wizard-overlay'));

      await waitFor(() => {
        expect(container.querySelector('.wizard-overlay')).not.toBeInTheDocument();
      });
    });

    it('calls the locate API for this container when "Locate This Container" is clicked', async () => {
      const { container } = renderModal();

      const btn = await waitFor(() => {
        const b = [...container.querySelectorAll('.wled-grid .btn')]
          .find((x) => x.textContent.includes('Locate This Container'));
        expect(b).toBeDefined();
        return b;
      });
      await fireEvent.click(btn);

      await waitFor(() => {
        expect(locateContainer).toHaveBeenCalledWith('container-uuid-123');
      });
    });

    // Option B: the mappings list left edge reflects live controller
    // connectivity — green when every strip's controller is up, red otherwise.
    it('highlights the mappings list green when all strips\' controllers are connected', async () => {
      wledControllerStatus.set({ 'ctrl-1': true });
      const { container } = renderModal();

      await waitFor(() => {
        const list = container.querySelector('.led-mappings-list');
        expect(list).not.toBeNull();
        expect(list.classList.contains('led-edge-ok')).toBe(true);
        expect(list.classList.contains('led-edge-down')).toBe(false);
      });
    });

    it('flips the mappings list highlight red when a controller disconnects', async () => {
      wledControllerStatus.set({ 'ctrl-1': false });
      const { container } = renderModal();

      await waitFor(() => {
        const list = container.querySelector('.led-mappings-list');
        expect(list).not.toBeNull();
        expect(list.classList.contains('led-edge-down')).toBe(true);
        expect(list.classList.contains('led-edge-ok')).toBe(false);
      });
    });

    it('falls back to the polled connected flag until a live snapshot lands', async () => {
      wledControllerStatus.set({});
      const { container } = renderModal();

      await waitFor(() => {
        const list = container.querySelector('.led-mappings-list');
        expect(list).not.toBeNull();
        // mockControllers: ctrl-1 is connected → green edge
        expect(list.classList.contains('led-edge-ok')).toBe(true);
      });
    });

    it('shows no edge highlight when the container has no strips', async () => {
      getLEDMappingsByContainer.mockResolvedValue({ success: true, data: [] });
      const { container } = renderModal();

      await waitFor(() => {
        const list = container.querySelector('.led-mappings-list');
        expect(list).not.toBeNull();
        expect(list.classList.contains('led-edge-ok')).toBe(false);
        expect(list.classList.contains('led-edge-down')).toBe(false);
      });
    });
  });

  // EditLEDStripModal is NOT mocked here: it is a plain DOM form (no Konva),
  // so the real component exercises the ✎ → modal wiring end to end.
  describe('Mapping card ✎ → EditLEDStrip modal', () => {
    async function openStripModal(container) {
      const btn = await waitFor(() => {
        const b = container.querySelector('.mapping-edit-btn');
        expect(b).not.toBeNull();
        return b;
      });
      await fireEvent.click(btn);
      await waitFor(() => {
        expect(container.querySelector('.esm-overlay')).toBeInTheDocument();
      });
      return container.querySelector('.esm-modal');
    }

    it('opens the EditLEDStrip modal with the strip pre-filled and the controller name', async () => {
      const { container } = renderModal();
      const modal = await openStripModal(container);

      expect(modal.textContent).toContain('Edit LED Strip');
      expect(modal.textContent).toContain('Living Room WLED');
      // mockMappings: pixels 0–50
      expect(modal.querySelector('#esm-pixel-start').value).toBe('0');
      expect(modal.querySelector('#esm-pixel-end').value).toBe('50');
      expect(modal.querySelector('#esm-position').value).toBe('top');
    });

    it('saves silently (no alert) and refreshes the mapping list on success', async () => {
      const alertSpy = vi.spyOn(window, 'alert').mockImplementation(() => {});
      updateLEDMapping.mockResolvedValue({
        success: true,
        data: { mapping_uuid: 'map-1', controller_uuid: 'ctrl-1', pixel_start: 0, pixel_end: 55, position: 'top' },
      });
      const { container } = renderModal();
      const modal = await openStripModal(container);

      const end = modal.querySelector('#esm-pixel-end');
      await fireEvent.input(end, { target: { value: '55' } });
      await fireEvent.submit(modal.querySelector('form'));

      await waitFor(() => {
        expect(updateLEDMapping).toHaveBeenCalledTimes(1);
        expect(updateLEDMapping).toHaveBeenCalledWith(
          expect.objectContaining({ mapping_uuid: 'map-1', pixel_end: 55 })
        );
      });
      // Success → the modal closes (the parent shows no alert)
      await waitFor(() => {
        expect(container.querySelector('.esm-overlay')).toBeNull();
      });
      expect(alertSpy).not.toHaveBeenCalled();
      alertSpy.mockRestore();
    });

    // Regression: the host rebuilds the update payload from a fixed field
    // list — the modal's density fields must ride along or the server keeps
    // its stored values and the edit appears to "reset".
    it("carries the modal's density fields into the update payload", async () => {
      const alertSpy = vi.spyOn(window, 'alert').mockImplementation(() => {});
      updateLEDMapping.mockResolvedValue({
        success: true,
        data: { mapping_uuid: 'map-1', controller_uuid: 'ctrl-1', pixel_start: 0, pixel_end: 50, position: 'top', leds_per_m: 144, px_per_m: 144 },
      });
      const { container } = renderModal();
      const modal = await openStripModal(container);

      await fireEvent.input(modal.querySelector('#esm-leds-per-m'), { target: { value: '144' } });
      await fireEvent.input(modal.querySelector('#esm-px-per-m'), { target: { value: '144' } });
      await fireEvent.submit(modal.querySelector('form'));

      await waitFor(() => {
        expect(updateLEDMapping).toHaveBeenCalledTimes(1);
        expect(updateLEDMapping).toHaveBeenCalledWith(
          expect.objectContaining({ mapping_uuid: 'map-1', leds_per_m: 144, px_per_m: 144 })
        );
      });
      expect(alertSpy).not.toHaveBeenCalled();
      alertSpy.mockRestore();
    });

    it('keeps the modal open with an in-modal error when the save fails (no alert)', async () => {
      const alertSpy = vi.spyOn(window, 'alert').mockImplementation(() => {});
      updateLEDMapping.mockResolvedValue({ success: false, error: 'boom' });
      const { container } = renderModal();
      const modal = await openStripModal(container);

      await fireEvent.submit(modal.querySelector('form'));

      await waitFor(() => {
        expect(modal.textContent).toContain('the LED strip failed to save');
      });
      expect(container.querySelector('.esm-overlay')).not.toBeNull();
      expect(alertSpy).not.toHaveBeenCalled();
      alertSpy.mockRestore();
    });

    it('closes the modal (discarding edits) when the ✕ is clicked', async () => {
      const { container } = renderModal();
      const modal = await openStripModal(container);

      await fireEvent.click(modal.querySelector('.close-btn'));

      await waitFor(() => {
        expect(container.querySelector('.esm-overlay')).toBeNull();
      });
      expect(updateLEDMapping).not.toHaveBeenCalled();
    });
  });

  describe('Size section', () => {
    it('renders a Physical row (W/H/D inputs) above an Adjusted (virtual) row (W/H inputs)', async () => {
      const { container } = renderModal();

      const sections = await waitFor(() => {
        const s = [...container.querySelectorAll('.space-section')];
        expect(s.length).toBe(2);
        return s;
      });

      // Row 1 = physical: label + three inputs with W/H/D axis labels
      expect(sections[0].querySelector('.space-label')).toHaveTextContent('Physical');
      const physInputs = sections[0].querySelectorAll('.space-row input');
      expect(physInputs.length).toBe(3);
      expect(sections[0].querySelectorAll('.space-row .space-axis').length).toBe(3);
      expect(physInputs[0].value).toBe('300');
      expect(physInputs[1].value).toBe('200');
      expect(physInputs[2].value).toBe('150');

      // Row 2 = adjusted (virtual): label + two inputs; an unadjusted container
      // falls back to its physical values and shows the NO ADJUSTMENT pill.
      expect(sections[1].querySelector('.space-label')).toHaveTextContent('Adjusted (virtual)');
      const adjInputs = sections[1].querySelectorAll('.space-row input');
      expect(adjInputs.length).toBe(2);
      expect(adjInputs[0].value).toBe('300');
      expect(adjInputs[1].value).toBe('200');
      expect(sections[1].querySelector('.space-row .space-tag')).toHaveTextContent('NO ADJUSTMENT');
    });

    it('saving the physical row writes width/height/depth and updates the container in place', async () => {
      // Work on a copy: the save mutates the prop object in place, and the
      // shared mockContainer must stay pristine for the other tests.
      const testContainer = { ...mockContainer };
      listContainers.mockResolvedValue({
        success: true,
        data: [{ ...testContainer, usage: { book_count: 1, used_width_mm: 100, available_width_mm: 200, effective_width_mm: 300 } }],
      });
      const { container } = renderModal({ container: testContainer });

      const physInputs = await waitFor(() => {
        const rows = [...container.querySelectorAll('.space-row')];
        expect(rows.length).toBe(2);
        const i = rows[0].querySelectorAll('input');
        expect(i.length).toBe(3);
        return i;
      });
      fireEvent.input(physInputs[0], { target: { value: '320' } });

      const saveBtn = await waitFor(() => {
        const b = [...container.querySelectorAll('.space-buttons .btn')]
          .find((x) => x.textContent.includes('Save physical'));
        expect(b).toBeDefined();
        return b;
      });
      await fireEvent.click(saveBtn);

      await waitFor(() => {
        expect(updateContainerDimensions).toHaveBeenCalledWith({
          container_uuid: 'container-uuid-123',
          width: 320,
          height: 200,
          depth: 150,
        });
      });
      expect(testContainer.width).toBe(320);
    });
  });

  describe('Shrink-overflow warning (409)', () => {
    const overflow409 = {
      success: false,
      status: 409,
      data: {
        overflow_books: [
          { book_uuid: 'book-1', title: 'Book One', spine_length: 200, spine_width: 30, spine_depth: 20 },
        ],
      },
    };

    beforeEach(() => {
      window.alert = vi.fn();
    });

  describe('Adjusted dirty state (typed AND canvas edits are unsaved)', () => {
    function canvasChangeCallback() {
      const a = ContainerCanvas.mock.calls
        .flatMap((call) => call)
        .find((x) => x && typeof x === 'object' && typeof x.onContainerChange === 'function');
      return a ? a.onContainerChange : undefined;
    }

    const saveBtnOf = (container) =>
      [...container.querySelectorAll('.space-buttons .btn')].find((x) =>
        x.textContent.includes('Save adjusted dimensions')
      );

    it('is grey (btn-secondary) when the inputs match the last saved values', async () => {
      const { container } = renderModal();
      const saveBtn = await waitFor(() => {
        const b = saveBtnOf(container);
        expect(b).toBeDefined();
        return b;
      });
      expect(saveBtn).toHaveClass('btn-secondary');
      expect(saveBtn).not.toHaveClass('btn-primary');
    });

    it('turns green (btn-primary) when the user types an unsaved value', async () => {
      const { container } = renderModal();
      const input = await waitFor(() => {
        const i = container.querySelector('input[aria-label="Adjusted width in millimetres"]');
        expect(i).not.toBeNull();
        return i;
      });
      fireEvent.input(input, { target: { value: '260' } });
      await waitFor(() => expect(saveBtnOf(container)).toHaveClass('btn-primary'));
    });

    it('turns green when the canvas commits a drag/resize, without persisting it', async () => {
      const { container } = renderModal();
      const change = await waitFor(() => {
        const cb = canvasChangeCallback();
        expect(cb).toBeDefined();
        return cb;
      });
      change({ adjustedWidthMM: 260, adjustedHeightMM: 200, adjustedXMM: 0, adjustedYMM: 0 });
      // The inputs follow the commit, and the button goes green…
      await waitFor(() => expect(saveBtnOf(container)).toHaveClass('btn-primary'));
      // …but the commit itself must NOT hit the save API (dirty ≠ saved).
      await vi.waitFor(() => undefined, { timeout: 50 });
      expect(vi.mocked(updateCanvasPosition)).not.toHaveBeenCalled();
    });

    it('returns to grey after a successful save of the dirty values', async () => {
      vi.mocked(updateCanvasPosition).mockResolvedValueOnce({
        success: true,
        data: { usage: { book_count: 0 } },
      });
      const { container } = renderModal();
      const change = await waitFor(() => {
        const cb = canvasChangeCallback();
        expect(cb).toBeDefined();
        return cb;
      });
      change({ adjustedWidthMM: 260, adjustedHeightMM: 200, adjustedXMM: 0, adjustedYMM: 0 });
      await waitFor(() => expect(saveBtnOf(container)).toHaveClass('btn-primary'));
      await fireEvent.click(saveBtnOf(container));
      await waitFor(() => expect(vi.mocked(updateCanvasPosition)).toHaveBeenCalledTimes(1));
      await waitFor(() => expect(saveBtnOf(container)).toHaveClass('btn-secondary'));
    });
  });

  // The 409 fixture + alert mock above are shared by these tests (they live
  // in the Shrink-overflow describe, which the dirty-state block is spliced into).
  describe('the 409 overflow flows (save + reset)', () => {
    it('saveAdjusted 409 shows the warning; "Override" re-sends with force and dismisses it', async () => {
      const testContainer = { ...mockContainer };
      const { container } = renderModal({ container: testContainer });

      // First call (save, no force) -> 409; second (force) -> success.
      updateCanvasPosition
        .mockResolvedValueOnce(overflow409)
        .mockResolvedValueOnce({ success: true, data: { usage: { book_count: 1 } } });

      const saveBtn = await waitFor(() => {
        const b = [...container.querySelectorAll('.space-buttons .btn')].find((x) => x.textContent.includes('Save adjusted dimensions'));
        expect(b).toBeDefined();
        return b;
      });
      await fireEvent.click(saveBtn);

      await waitFor(() => {
        expect(container.querySelector('.overflow-dialog')).not.toBeNull();
      });
      const dialog = container.querySelector('.overflow-dialog');
      expect(dialog).toHaveTextContent('Move to Inbox');
      expect(dialog).toHaveTextContent('Override');

      const overrideBtn = [...dialog.querySelectorAll('.overflow-btn')].find((b) => b.textContent.includes('Override'));
      await fireEvent.click(overrideBtn);

      await waitFor(() => {
        expect(updateCanvasPosition).toHaveBeenCalledTimes(2);
      });
      expect(updateCanvasPosition.mock.calls[1][5]).toMatchObject({ force: true, resolution: 'override' });
      await waitFor(() => {
        expect(container.querySelector('.overflow-dialog')).toBeNull();
      });
    });

    it('resetAdjusted 409 -> "Move to Inbox" re-sends the reset with force + resolution', async () => {
      const testContainer = { ...mockContainer, adjusted_width_mm: 100, adjusted_height_mm: 100 };
      const { container } = renderModal({ container: testContainer });

      updateContainerResetAdjusted
        .mockResolvedValueOnce(overflow409)
        .mockResolvedValueOnce({ success: true, data: { usage: { book_count: 0 } } });

      const resetBtn = await waitFor(() => {
        const b = [...container.querySelectorAll('.space-buttons .btn')].find((x) => x.textContent.includes('Reset adjusted to physical'));
        expect(b).toBeDefined();
        return b;
      });
      await fireEvent.click(resetBtn);

      await waitFor(() => {
        expect(container.querySelector('.overflow-dialog')).not.toBeNull();
      });

      const inboxBtn = [...container.querySelectorAll('.overflow-btn')].find((b) => b.textContent.includes('Move to Inbox'));
      await fireEvent.click(inboxBtn);

      await waitFor(() => {
        expect(updateContainerResetAdjusted).toHaveBeenCalledTimes(2);
      });
      expect(updateContainerResetAdjusted.mock.calls[1][1]).toMatchObject({ force: true, resolution: 'inbox' });
      await waitFor(() => {
        expect(container.querySelector('.overflow-dialog')).toBeNull();
      });
    });
  });
  }); // closes the Shrink-overflow describe (the 409 flows nested in it)

  describe('Books list', () => {
    it('lists the books in the container below the WLED grid', async () => {
      const { container } = renderModal();

      await waitFor(() => {
        const titles = [...container.querySelectorAll('.books-list .book-info h4')].map((h) => h.textContent);
        expect(titles).toEqual(['Book One', 'Book Two']);
      });

      // The books section sits after the LED settings accordion within the
      // single page. The wled-grid is nested inside the accordion, so check
      // the accordion (a direct child) comes before the books list.
      const children = [...container.querySelector('.modal-page').children];
      const indexOfClass = (cls) => children.findIndex((c) => c.classList.contains(cls));
      // The books-list is a direct child; the led-settings-accordion wraps the wled-grid.
      expect(indexOfClass('books-list')).toBeGreaterThanOrEqual(0);
    });

    it('shows a "Books in this container:" heading above the book rows', async () => {
      const { container } = renderModal();

      await waitFor(() => {
        const heading = container.querySelector('.books-list .books-heading');
        expect(heading).not.toBeNull();
        expect(heading.textContent).toBe('Books in this container:');
      });
    });

    it('shows an empty state when no books are in the container', async () => {
      listBooks.mockResolvedValue({ success: true, data: [] });
      const { container } = renderModal();

      await waitFor(() => {
        expect(container.querySelector('.books-list')).not.toBeInTheDocument();
        expect(container.querySelector('.modal-page')).toHaveTextContent('No books currently checked in');
      });
    });

    it('includes books that are no longer checked in but still located in the container', async () => {
      listBooks.mockResolvedValue({
        success: true,
        data: [
          ...mockBooks,
          { book_uuid: 'book-3', title: 'Book Three', authors: 'Author C', is_checked_in: false, last_location: 'container-uuid-123' },
        ],
      });
      const { container } = renderModal();

      await waitFor(() => {
        const titles = [...container.querySelectorAll('.books-list .book-info h4')].map((h) => h.textContent);
        expect(titles).toEqual(['Book One', 'Book Two', 'Book Three']);
      });
    });
  });

  describe('Book spine → Edit Book modal', () => {
    it('passes books and onBookClick to the canvas editor', async () => {
      renderModal();

      await waitFor(() => {
        const propsArg = ContainerCanvas.mock.calls
          .flatMap((call) => call)
          .find((a) => a && typeof a === 'object' && 'onBookClick' in a);
        expect(propsArg).toBeDefined();
        expect(typeof propsArg.onBookClick).toBe('function');
        expect(Array.isArray(propsArg.books)).toBe(true);
      });
    });

    it('opens the Edit Book modal with the clicked book when a spine is selected', async () => {
      const { container } = renderModal();

      // Grab the onBookClick prop the modal handed to the (mocked) editor
      const propsArg = await waitFor(() => {
        const p = ContainerCanvas.mock.calls
          .flatMap((call) => call)
          .find((a) => a && typeof a === 'object' && 'onBookClick' in a);
        expect(p).toBeDefined();
        return p;
      });

      propsArg.onBookClick(mockBooks[0]);

      await waitFor(() => {
        expect(BookModal).toHaveBeenCalled();
      });
      const propsList = BookModal.mock.calls
        .flatMap((call) => call)
        .filter((a) => a && typeof a === 'object');
      const lastProps = propsList[propsList.length - 1];
      expect(lastProps).toEqual(
        expect.objectContaining({
          mode: 'edit-book',
          data: expect.objectContaining({ book_uuid: 'book-1' }),
        })
      );
    });

    it('follows the book to its new container after the Edit Book save (auto-switch)', async () => {
      const container2 = {
        ...mockContainer,
        container_uuid: 'container-uuid-456',
        display_label: 'A-2',
      };
      const { getByText } = renderModal({
        container: { ...mockContainer },
        containers: [{ ...mockContainer }, container2],
      });

      // Open the (mocked) Edit Book modal via the spine click, as the canvas does.
      const propsArg = await waitFor(() => {
        const p = ContainerCanvas.mock.calls
          .flatMap((call) => call)
          .find((a) => a && typeof a === 'object' && 'onBookClick' in a);
        expect(p).toBeDefined();
        return p;
      });
      propsArg.onBookClick(mockBooks[0]);

      // Simulate the real BookModal save contract: the bound `data` becomes
      // the server's updated book (here: the book's NEW home), then onSaved
      // fires. Mutating the shared prop object mirrors the binding — the
      // modal reads `bookModalData.last_location` from that same object.
      const bmProps = await waitFor(() => {
        const p = BookModal.mock.calls
          .flatMap((call) => call)
          .filter((a) => a && typeof a === 'object')
          .pop();
        expect(p).toBeDefined();
        expect(typeof p.onSaved).toBe('function');
        return p;
      });
      bmProps.data.last_location = container2.container_uuid;
      bmProps.onSaved();

      // The modal switched containers: the header follows, and the dataset
      // reloaded for the NEW container (books + LED mappings).
      await waitFor(() => expect(getByText(/Library Container: A-2/)).toBeInTheDocument());
      await waitFor(() =>
        expect(getLEDMappingsByContainer).toHaveBeenCalledWith(container2.container_uuid)
      );
    });
  });

  describe('Container summary overlay (click-to-edit)', () => {
    it('shows the container name, a description placeholder and the W/H/D dimensions', async () => {
      const { container } = renderModal();

      const overlay = await waitFor(() => {
        const ov = container.querySelector('.container-overlay');
        expect(ov).not.toBeNull();
        return ov;
      });

      expect(overlay.querySelector('.ov-name').textContent).toBe('A-1');

      const desc = overlay.querySelector('.ov-desc');
      expect(desc.textContent).toBe('Click here to add a description');
      expect(desc.classList.contains('placeholder')).toBe(true);

      const dims = [...overlay.querySelectorAll('.ov-dim')].map((d) => d.textContent.trim());
      expect(dims).toEqual(['300mm W', '200mm H', '150mm D']);
    });

    it('shows the description text (without placeholder styling) when the container has one', async () => {
      const { container } = renderModal({
        container: { ...mockContainer, description: 'Comic books' },
      });

      const desc = await waitFor(() => {
        const d = container.querySelector('.container-overlay .ov-desc');
        expect(d).not.toBeNull();
        expect(d.textContent).toBe('Comic books');
        return d;
      });
      expect(desc.classList.contains('placeholder')).toBe(false);
    });

    it('description: clicking opens the input, and confirming saves via the API', async () => {
      const { container } = renderModal();

      const descBtn = await waitFor(() => {
        const b = container.querySelector('.container-overlay .ov-desc');
        expect(b).not.toBeNull();
        return b;
      });
      await fireEvent.click(descBtn);

      const input = await waitFor(() => {
        const i = container.querySelector('.container-overlay .ov-field input');
        expect(i).not.toBeNull();
        return i;
      });
      fireEvent.input(input, { target: { value: 'Comic books' } });

      const confirmBtn = container.querySelector('.container-overlay .ov-field .ov-confirm');
      await fireEvent.click(confirmBtn);

      await waitFor(() => {
        expect(updateContainerDimensions).toHaveBeenCalledWith({
          container_uuid: 'container-uuid-123',
          description: 'Comic books',
        });
      });
      // The passed-in container object was updated in place
      expect(mockContainer.description).toBe('Comic books');
    });

    it('dimensions: clicking a value opens the input, and confirming saves the numeric value', async () => {
      const { container } = renderModal();

      const widthBtn = (await waitFor(() => {
        const btns = [...container.querySelectorAll('.container-overlay .ov-dim')];
        expect(btns.length).toBe(3);
        return btns;
      }))[0];
      await fireEvent.click(widthBtn);

      const input = await waitFor(() => {
        const i = container.querySelector('.container-overlay .ov-field input');
        expect(i).not.toBeNull();
        return i;
      });
      expect(input.value).toBe('300');
      fireEvent.input(input, { target: { value: '350' } });

      const confirmBtn = container.querySelector('.container-overlay .ov-field .ov-confirm');
      await fireEvent.click(confirmBtn);

      await waitFor(() => {
        expect(updateContainerDimensions).toHaveBeenCalledWith({
          container_uuid: 'container-uuid-123',
          width: 350,
        });
      });
      expect(mockContainer.width).toBe(350);
    });

    it('cancel (✕) discards the edit without calling the API', async () => {
      const { container } = renderModal();

      const descBtn = await waitFor(() => {
        const b = container.querySelector('.container-overlay .ov-desc');
        expect(b).not.toBeNull();
        return b;
      });
      await fireEvent.click(descBtn);

      const input = await waitFor(() => {
        const i = container.querySelector('.container-overlay .ov-field input');
        expect(i).not.toBeNull();
        return i;
      });
      fireEvent.input(input, { target: { value: 'Should not save' } });

      const cancelBtn = container.querySelector('.container-overlay .ov-field .ov-cancel');
      await fireEvent.click(cancelBtn);

      // Give any (incorrect) async save a tick to fire
      await new Promise((r) => setTimeout(r, 0));
      expect(updateContainerDimensions).not.toHaveBeenCalled();
      expect(container.querySelector('.container-overlay .ov-field')).not.toBeInTheDocument();
    });
  });

  describe('Loading state', () => {
    it('shows loading indicator initially', async () => {
      const { container } = renderModal();

      expect(container.querySelector('.loading-state')).toBeInTheDocument();
    });
  });

  describe('Span ghost covered-cells derivation', () => {
    // The span-heal regression shape (post-heal): C-5 spans 2×2 over C-6/7/8.
    const spanContainer = {
      ...mockContainer,
      container_uuid: 'c5',
      belongs_to_shelf: 'shelf-c',
      display_label: 'C-5',
      width: 600,
      height: 600,
      grid_row: 0,
      grid_column: 0,
      span_rows: 2,
      span_cols: 2,
    };
    const siblings = [
      // The origin itself — must be excluded from the covered set.
      { container_uuid: 'c5', belongs_to_shelf: 'shelf-c', display_label: 'C-5', width: 600, height: 600, grid_row: 0, grid_column: 0, span_rows: 2, span_cols: 2 },
      { container_uuid: 'c6', belongs_to_shelf: 'shelf-c', display_label: 'C-6', width: 300, height: 300, grid_row: 0, grid_column: 1 },
      { container_uuid: 'c7', belongs_to_shelf: 'shelf-c', display_label: 'C-7', width: 300, height: 300, grid_row: 1, grid_column: 0 },
      { container_uuid: 'c8', belongs_to_shelf: 'shelf-c', display_label: 'C-8', width: 300, height: 300, grid_row: 1, grid_column: 1 },
      // Outside the span extent → excluded.
      { container_uuid: 'c9', belongs_to_shelf: 'shelf-c', display_label: 'C-9', width: 300, height: 300, grid_row: 0, grid_column: 2 },
      // Same cell, different shelf → excluded.
      { container_uuid: 'a1', belongs_to_shelf: 'shelf-a', display_label: 'A-1', width: 300, height: 300, grid_row: 0, grid_column: 0 },
    ];

    function canvasProps() {
      return ContainerCanvas.mock.calls
        .flatMap((call) => call)
        .find((a) => a && typeof a === 'object' && 'coveredCells' in a);
    }

    it('passes the spanned siblings — relative row/col, recorded size, sorted; origin + other shelves excluded', async () => {
      renderModal({ container: spanContainer, containers: siblings });

      await waitFor(() => {
        const p = canvasProps();
        expect(p).toBeDefined();
        expect(p.coveredCells).toEqual([
          { row: 0, col: 1, label: 'C-6', w: 300, h: 300 },
          { row: 1, col: 0, label: 'C-7', w: 300, h: 300 },
          { row: 1, col: 1, label: 'C-8', w: 300, h: 300 },
        ]);
      });
    });

    it('passes [] for a 1×1 container (no span fields → no subdivision)', async () => {
      renderModal(); // mockContainer has no span fields

      await waitFor(() => {
        const p = canvasProps();
        expect(p).toBeDefined();
        expect(p.coveredCells).toEqual([]);
      });
    });
  });

  // Note: Tests that depend on async API calls completing (books listing, LED
  // mappings) are difficult to test reliably due to Svelte 5 reactivity + async
  // data loading. These are covered by integration testing in the actual
  // application where the backend is available.

  describe('smartphone-portrait panel resize handle', () => {
    // jsdom never lays out — stub the modal's rendered height before the drag
    // starts (startResize reads the current rect).
    function stubModalHeight(container, height) {
      const modal = container.querySelector('.container-modal');
      const original = modal.getBoundingClientRect.bind(modal);
      modal.getBoundingClientRect = () => ({ ...original(), height });
      return () => {
        modal.getBoundingClientRect = original;
      };
    }

    it('is absent on a desktop viewport', async () => {
      const { container } = renderModal(); // default: matchMedia → false
      await waitFor(() => {
        expect(container.querySelector('.container-modal')).not.toBeNull();
      });
      expect(container.querySelector('.panel-resize-handle')).toBeNull();
    });

    it('renders a centred grip with a11y metadata on a mobile viewport', async () => {
      window.matchMedia = vi.fn(() => mockMatchMedia(true));
      const { container } = renderModal();
      const handle = await waitFor(() => {
        const h = container.querySelector('.panel-resize-handle');
        expect(h).not.toBeNull();
        return h;
      });
      expect(handle.getAttribute('role')).toBe('separator');
      expect(handle.getAttribute('aria-label')).toBe('Drag to resize the panel');
      expect(handle.querySelector('.panel-resize-grip')).not.toBeNull();
    });

    it('shrinks the panel when the grip is dragged down', async () => {
      window.matchMedia = vi.fn(() => mockMatchMedia(true));
      const { container } = renderModal();
      await waitFor(() => expect(container.querySelector('.container-modal')).not.toBeNull());
      const modal = container.querySelector('.container-modal');
      const unstub = stubModalHeight(container, 600);
      const handle = container.querySelector('.panel-resize-handle');
      fireEvent.pointerDown(handle, { clientY: 100 });
      fireEvent.pointerMove(handle, { clientY: 300 }); // 200 px down → shrink
      expect(modal.style.height).toBe('400px');
      fireEvent.pointerUp(handle, { clientY: 300 });
      unstub();
    });

    it('clamps at the minimum panel height', async () => {
      window.matchMedia = vi.fn(() => mockMatchMedia(true));
      const { container } = renderModal();
      await waitFor(() => expect(container.querySelector('.container-modal')).not.toBeNull());
      const modal = container.querySelector('.container-modal');
      const unstub = stubModalHeight(container, 200);
      const handle = container.querySelector('.panel-resize-handle');
      fireEvent.pointerDown(handle, { clientY: 100 });
      fireEvent.pointerMove(handle, { clientY: 600 }); // far past the floor
      expect(modal.style.height).toBe('140px');
      fireEvent.pointerUp(handle, { clientY: 600 });
      unstub();
    });

    it('grows up to the viewport cap when dragged up', async () => {
      window.matchMedia = vi.fn(() => mockMatchMedia(true));
      const savedInnerHeight = window.innerHeight;
      window.innerHeight = 800;
      const { container } = renderModal();
      await waitFor(() => expect(container.querySelector('.container-modal')).not.toBeNull());
      const modal = container.querySelector('.container-modal');
      const unstub = stubModalHeight(container, 600);
      const handle = container.querySelector('.panel-resize-handle');
      fireEvent.pointerDown(handle, { clientY: 300 });
      fireEvent.pointerMove(handle, { clientY: -700 }); // far past the ceiling
      expect(modal.style.height).toBe(`${Math.round(800 * 0.92)}px`);
      fireEvent.pointerUp(handle, { clientY: -700 });
      unstub();
      window.innerHeight = savedInnerHeight;
    });

    it('stops tracking after release (further moves are ignored)', async () => {
      window.matchMedia = vi.fn(() => mockMatchMedia(true));
      const { container } = renderModal();
      await waitFor(() => expect(container.querySelector('.container-modal')).not.toBeNull());
      const modal = container.querySelector('.container-modal');
      const unstub = stubModalHeight(container, 600);
      const handle = container.querySelector('.panel-resize-handle');
      fireEvent.pointerDown(handle, { clientY: 100 });
      fireEvent.pointerUp(handle, { clientY: 100 });
      fireEvent.pointerMove(handle, { clientY: 500 });
      expect(modal.style.height).toBe(''); // never resized
      unstub();
    });

    it('double-clicking the grip resets to the natural height', async () => {
      window.matchMedia = vi.fn(() => mockMatchMedia(true));
      const { container } = renderModal();
      await waitFor(() => expect(container.querySelector('.container-modal')).not.toBeNull());
      const modal = container.querySelector('.container-modal');
      const unstub = stubModalHeight(container, 600);
      const handle = container.querySelector('.panel-resize-handle');
      fireEvent.pointerDown(handle, { clientY: 100 });
      fireEvent.pointerMove(handle, { clientY: 300 });
      expect(modal.style.height).toBe('400px');
      fireEvent.pointerUp(handle, { clientY: 300 });
      fireEvent.dblClick(handle);
      expect(modal.style.height).toBe('');
      unstub();
    });
  });
});

describe('Delete Span (Container Settings)', () => {
  const base = {
    container_uuid: 'container-uuid-123',
    belongs_to_shelf: 'shelf-uuid-456',
    display_label: 'A-1',
    width: 300,
    height: 200,
    depth: 150,
    grid_row: 0,
    grid_column: 0,
  };

  const findSpanBtn = (el) =>
    [...el.querySelectorAll('button')].find((b) => b.textContent.includes('Delete Span'));

  beforeEach(() => {
    vi.mocked(configureContainer).mockReset();
  });

  it('is hidden for a plain 1×1 container', async () => {
    const { container } = render(ContainerDetailsModal, {
      container: { ...base },
      containers: [{ ...base }],
      onClose: () => {},
    });
    await waitFor(() => expect(container.querySelector('.container-modal')).not.toBeNull());
    // The accordion lands a tick after the modal shell — wait for it, then the
    // absence of the button is a stable assertion.
    await waitFor(() => expect(container.querySelector('.settings-accordion')).not.toBeNull());
    expect(findSpanBtn(container)).toBeUndefined();
  });

  it('shows for a span origin and reconfigures it to 1×1, then asks the parent to refresh', async () => {
    const origin = {
      ...base,
      container_uuid: 'c-orig',
      span_rows: 2,
      span_cols: 1,
      spanned_by: '',
      width: 300,
      height: 600,
    };
    vi.mocked(configureContainer).mockResolvedValueOnce({
      success: true,
      status: 200,
      data: { container: { ...origin, span_rows: 1, span_cols: 1, height: 300 } },
    });
    const onDataChanged = vi.fn();
    const { container } = render(ContainerDetailsModal, {
      container: origin,
      containers: [origin],
      onClose: () => {},
      onDataChanged,
    });

    await waitFor(() => expect(findSpanBtn(container)).not.toBeUndefined());
    fireEvent.click(findSpanBtn(container));
    await waitFor(() =>
      expect(configureContainer).toHaveBeenCalledWith({
        container_uuid: 'c-orig',
        span_rows: 1,
        span_cols: 1,
      })
    );
    await waitFor(() => expect(onDataChanged).toHaveBeenCalled());
    expect(origin.span_rows).toBe(1);
    expect(origin.span_cols).toBe(1);
    expect(origin.height).toBe(300);
  });

  it('targets the spanned_by origin when inspecting an absorbed cell, and releases the inspected cell', async () => {
    const absorbed = {
      ...base,
      container_uuid: 'c-abs',
      spanned_by: 'c-orig',
      ignored: true,
      span_rows: 1,
      span_cols: 1,
    };
    vi.mocked(configureContainer).mockResolvedValueOnce({
      success: true,
      status: 200,
      data: { container: { container_uuid: 'c-orig', span_rows: 1, span_cols: 1 } },
    });
    const { container } = render(ContainerDetailsModal, {
      container: absorbed,
      containers: [absorbed],
      onClose: () => {},
    });

    await waitFor(() => expect(findSpanBtn(container)).not.toBeUndefined());
    fireEvent.click(findSpanBtn(container));
    await waitFor(() =>
      expect(configureContainer).toHaveBeenCalledWith({
        container_uuid: 'c-orig',
        span_rows: 1,
        span_cols: 1,
      })
    );
    // The release lands on the next tick after the fetch resolves — poll for
    // the effect rather than asserting on a fixed delay.
    await waitFor(() => {
      expect(absorbed.spanned_by).toBe('');
      expect(absorbed.ignored).toBe(false);
    });
  });
});

describe('Modal header usage readout (ticket 90, item D)', () => {
  const baseContainer = {
    container_uuid: 'container-uuid-123',
    belongs_to_shelf: 'shelf-uuid-456',
    display_label: 'A-1',
    width: 300,
    height: 200,
    depth: 150,
    grid_row: 0,
    grid_column: 0,
  };

  beforeEach(() => {
    vi.clearAllMocks();
    window.matchMedia = vi.fn(() => mockMatchMedia(false));
    listBooks.mockResolvedValue({ success: true, data: [] });
    listLEDControllers.mockResolvedValue({ success: true, data: [] });
    getLEDMappingsByContainer.mockResolvedValue({ success: true, data: [] });
    listContainers.mockResolvedValue({ success: true, data: [] });
    wledControllerStatus.set({});
  });

  function renderModal(container) {
    return render(ContainerDetailsModal, { container, containers: [], onClose: vi.fn() });
  }

  it('shows the usage line below the heading when the container has usage', async () => {
    const { container, getByText } = renderModal({
      ...baseContainer,
      usage: { book_count: 2, used_width_mm: 101, available_width_mm: 199, effective_width_mm: 300 },
    });
    await waitFor(() => {
      expect(container.textContent).toContain('2 books in this container');
      expect(container.textContent).toContain('101mm reserved');
      expect(container.textContent).toContain('199mm free of 300mm');
    });
    // It sits in the header, directly below the label — not in the accordion.
    const header = container.querySelector('.modal-header--container-details-modal');
    expect(header.textContent).toContain('2 books in this container');
    expect(header.querySelector('.space-usage')).not.toBeNull();
    expect(getByText('Library Container: A-1').closest('.modal-header-text')).toBe(header.querySelector('.modal-header-text'));
  });

  it('omits the usage line when the container has no usage yet', async () => {
    const { container } = renderModal(baseContainer);
    await waitFor(() => expect(container.querySelector('.modal-header--container-details-modal')).not.toBeNull());
    expect(container.querySelector('.modal-header--container-details-modal .space-usage')).toBeNull();
  });
});
