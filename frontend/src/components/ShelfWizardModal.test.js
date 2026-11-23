import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, fireEvent, waitFor } from '@testing-library/svelte/svelte5';

import ShelfWizardModal from './ShelfWizardModal.svelte';

// Deep clone helper to prevent test pollution
const clone = (obj) => structuredClone(obj);

describe('ShelfWizardModal', () => {
  const baseWizardData = {
    shelfLetter: 'A',
    description: 'Test Shelf',
    gridRows: 3,
    gridColumns: 2,
    fillOrder: 'reading',
    uniformity: 'same',
    outerWidth: 1200,
    outerHeight: 1800,
    outerDepth: 300,
    containerWidth: 400,
    containerHeight: 250,
    containerDepth: 300,
    imageFile: null,
    uploadedImageURL: '',
    // The wizard grid features.
    spans: [],
    rowHeights: [],
    colWidths: [],
    cellDims: [],
    // The per-cell disable toggle.
    disabledCells: [],
  };

  function renderModal(overrides = {}) {
    const handleClose = vi.fn();
    const handleStepChange = vi.fn();
    const handleFinish = vi.fn();
    const handleImageUpload = vi.fn();

    const result = render(ShelfWizardModal, {
      wizardOpen: true,
      wizardStep: 0,
      wizardData: clone(baseWizardData),
      onClose: handleClose,
      onStepChange: handleStepChange,
      onFinish: handleFinish,
      onImageUpload: handleImageUpload,
      ...overrides,
    });

    return {
      ...result,
      handleClose,
      handleStepChange,
      handleFinish,
      handleImageUpload,
    };
  }

  // --- Shared grid-preview gesture helpers (hoisted these out of the
  // grid-features describe so the disabled-compartments describe can reuse
  // them) ---

  // Pointer-drag a rectangular region of the preview: down on one cell,
  // move to another, up. (jsdom has no geometry, but the handler resolves
  // the cell from e.target's data-cell attribute, so this exercises the
  // real logic end-to-end.) The .trim() matters: the cells are multi-line
  // markup, so textContent carries leading whitespace around the label.
  function dragRegion(container, fromLabel, toLabel) {
    const cells = [...container.querySelectorAll('.grid-cell')];
    const from = cells.find((c) => c.textContent.trim().startsWith(fromLabel));
    const to = cells.find((c) => c.textContent.trim().startsWith(toLabel)) || from;
    fireEvent.pointerDown(from);
    fireEvent.pointerMove(to);
    fireEvent.pointerUp(to);
  }

  // Click the Create button (the component renders at the given step from
  // its props; Svelte 5 has no mid-mount prop changes, so payload tests
  // mount directly at step 5 with the state they want to verify).
  function clickCreate(result) {
    const buttons = [...result.container.querySelectorAll('button')];
    const create = buttons.find((b) => b.textContent.includes('Create Shelf'));
    fireEvent.click(create);
  }

  describe('Conditional rendering', () => {
    it('does not render when wizardOpen is false', () => {
      const { container } = render(ShelfWizardModal, {
        wizardOpen: false,
        wizardStep: 0,
        wizardData: clone(baseWizardData),
      });

      expect(container.querySelector('.wizard-modal')).toBeNull();
    });

    it('renders the modal when wizardOpen is true', () => {
      const { getByText } = renderModal();

      expect(getByText(/Add New Shelf/)).toBeInTheDocument();
    });
  });

  describe('Progress bar', () => {
    it('displays current step number', () => {
      const { getByText } = renderModal({ wizardStep: 2 });

      expect(getByText(/Step 3 of 6/)).toBeInTheDocument();
    });

    it('renders progress bar with all steps', () => {
      const { container } = renderModal();

      const steps = container.querySelectorAll('.progress-step');
      expect(steps).toHaveLength(6);
    });

    it('highlights current step in progress bar', () => {
      const { container } = renderModal({ wizardStep: 2 });

      const steps = container.querySelectorAll('.progress-step');
      expect(steps[2]).toHaveClass('current');
    });

    it('marks completed steps as active', () => {
      const { container } = renderModal({ wizardStep: 3 });

      const steps = container.querySelectorAll('.progress-step');
      expect(steps[0]).toHaveClass('active');
      expect(steps[1]).toHaveClass('active');
      expect(steps[2]).toHaveClass('active');
    });
  });

  describe('Close button', () => {
    it('calls onClose when X button is clicked', () => {
      const { container, handleClose } = renderModal();

      const closeButton = container.querySelector('.btn-close');
      fireEvent.click(closeButton);

      expect(handleClose).toHaveBeenCalled();
    });

    it('calls onClose when overlay is clicked', () => {
      const { container, handleClose } = renderModal();

      const overlay = container.querySelector('.modal-overlay');
      fireEvent.click(overlay);

      expect(handleClose).toHaveBeenCalled();
    });
  });

  describe('Navigation buttons', () => {
    it('calls onStepChange when Next is clicked', () => {
      const { container, handleStepChange } = renderModal({ wizardStep: 0 });

      const buttons = container.querySelectorAll('button');
      for (const btn of buttons) {
        if (btn.textContent.includes('Next')) {
          fireEvent.click(btn);
          break;
        }
      }

      expect(handleStepChange).toHaveBeenCalledWith(1);
    });

    it('calls onStepChange when Previous is clicked', () => {
      const { container, handleStepChange } = renderModal({ wizardStep: 2 });

      const buttons = container.querySelectorAll('button');
      for (const btn of buttons) {
        if (btn.textContent.includes('Previous')) {
          fireEvent.click(btn);
          break;
        }
      }

      expect(handleStepChange).toHaveBeenCalledWith(1);
    });

    it('disables Previous button on first step', () => {
      const { getByText } = renderModal({ wizardStep: 0 });

      const prevButton = getByText('← Previous');
      expect(prevButton).toBeDisabled();
    });

    it('shows Create button on last step', () => {
      const { getByText } = renderModal({ wizardStep: 5 });

      expect(getByText('Create Shelf')).toBeInTheDocument();
    });

    it('calls onFinish when Create is clicked', () => {
      const wizardData = clone(baseWizardData);
      const { container, handleFinish } = renderModal({ wizardStep: 5, wizardData });

      const buttons = container.querySelectorAll('button');
      for (const btn of buttons) {
        if (btn.textContent.includes('Create Shelf')) {
          fireEvent.click(btn);
          break;
        }
      }

      expect(handleFinish).toHaveBeenCalled();
    });
  });

  describe('Step 1: Photo Upload', () => {
    it('renders photo upload step content', () => {
      const { getByText } = renderModal({ wizardStep: 1 });

      expect(getByText(/Shelf Photo/)).toBeInTheDocument();
    });

    it('calls onImageUpload when file is selected', () => {
      const mockFile = new File(['image-data'], 'shelf.jpg', { type: 'image/jpeg' });

      const { container, handleImageUpload } = renderModal({ wizardStep: 1 });

      const fileInput = container.querySelector('input[type="file"]');
      fireEvent.change(fileInput, { target: { files: [mockFile] } });

      expect(handleImageUpload).toHaveBeenCalledWith(mockFile);
    });

    it('shows optional note', () => {
      const { getByText } = renderModal({ wizardStep: 1 });

      expect(getByText(/optional/)).toBeInTheDocument();
    });
  });

  describe('Step 0: Description & Letter', () => {
    it('renders description and letter fields', () => {
      const { getByText } = renderModal({ wizardStep: 0 });

      expect(getByText(/Description & Letter/)).toBeInTheDocument();
    });

    it('accepts up to 4 letters (the 1–4 letter grammar, e.g. DEMO)', () => {
      const { container } = renderModal({ wizardStep: 0 });
      expect(container.querySelector('#wizard-letter').getAttribute('maxlength')).toBe('4');
    });

    it('updates local state when letter is typed', () => {
      const { container } = renderModal({ wizardStep: 0 });

      const letterInput = container.querySelector('#wizard-letter');
      fireEvent.input(letterInput, { target: { value: 'B' } });

      expect(letterInput.value).toBe('B');
    });

    it('updates local state when description is typed', () => {
      const { container } = renderModal({ wizardStep: 0 });

      const descInput = container.querySelector('#wizard-description');
      fireEvent.input(descInput, { target: { value: 'New Description' } });

      expect(descInput.value).toBe('New Description');
    });
  });

  describe('Step 3: Grid Layout', () => {
    it('renders grid layout step content', () => {
      const { getByText } = renderModal({ wizardStep: 3 });

      expect(getByText(/Grid Layout/)).toBeInTheDocument();
    });

    it('renders grid preview with correct number of cells', () => {
      const { container } = renderModal({ wizardStep: 3 });

      const cells = container.querySelectorAll('.grid-cell');
      expect(cells).toHaveLength(6); // 3 rows x 2 columns
    });

    it('updates local state when grid dimensions change', () => {
      const { container } = renderModal({ wizardStep: 3 });

      const rowsInput = container.querySelector('#wizard-rows');
      fireEvent.input(rowsInput, { target: { value: 4 } });

      expect(rowsInput.value).toBe('4');
    });

    it('updates local state when fill order changes', () => {
      const { container } = renderModal({ wizardStep: 3 });

      const select = container.querySelector('#wizard-fill-order');
      fireEvent.change(select, { target: { value: 'waterfall' } });

      expect(select.value).toBe('waterfall');
    });
  });

  describe('Step 4: Container Sizing', () => {
    it('renders container sizing step content', () => {
      const { getByText } = renderModal({ wizardStep: 4 });

      expect(getByText(/Container Sizing/)).toBeInTheDocument();
    });

    it('updates local state when dimension inputs change', () => {
      const { container } = renderModal({ wizardStep: 4 });

      const widthInput = container.querySelector('#wizard-cw');
      fireEvent.input(widthInput, { target: { value: 500 } });

      expect(widthInput.value).toBe('500');
    });
  });

  describe('Step 2: Outer Dimensions', () => {
    it('renders outer dimensions step content', () => {
      const { getByText } = renderModal({ wizardStep: 2 });

      expect(getByText(/Overall Shelf Dimensions/)).toBeInTheDocument();
    });

    it('updates local state when outer dimensions change', () => {
      const { container } = renderModal({ wizardStep: 2 });

      const heightInput = container.querySelector('#wizard-oh');
      fireEvent.input(heightInput, { target: { value: 2000 } });

      expect(heightInput.value).toBe('2000');
    });
  });

  describe('Grid features (spans + non-uniform sizing)', () => {
    it('renders the interactive preview (each cell is addressable)', () => {
      const { container } = renderModal({ wizardStep: 3 });
      const cells = container.querySelectorAll('.grid-cell');
      expect(cells).toHaveLength(6); // 3×2
      expect(cells[0].dataset.cell).toBe('0,0');
      expect(cells[1].dataset.cell).toBe('0,1');
    });

    it('merges a dragged region into one spanned cell (horizontal)', async () => {
      const { container } = renderModal({ wizardStep: 3 });
      dragRegion(container, 'A-1', 'A-2');
      await waitFor(() => expect(container.querySelectorAll('.grid-cell')).toHaveLength(5));
      const merged = container.querySelector('.grid-cell-merged');
      expect(merged).not.toBeNull();
      expect(merged.textContent).toContain('A-1');
      expect(merged.textContent).toContain('incl. A-2');
    });

    it('merges a dragged region vertically (rows)', async () => {
      const { container } = renderModal({ wizardStep: 3 });
      // A-1 (0,0) + A-3 (1,0) = a 2-row span.
      dragRegion(container, 'A-1', 'A-3');
      await waitFor(() => expect(container.querySelectorAll('.grid-cell')).toHaveLength(5));
      const merged = container.querySelector('.grid-cell-merged');
      expect(merged.textContent).toContain('incl. A-3');
    });

    it('splits a merged cell back on a plain click', async () => {
      const { container } = renderModal({ wizardStep: 3 });
      dragRegion(container, 'A-1', 'A-2');
      await waitFor(() => expect(container.querySelectorAll('.grid-cell')).toHaveLength(5));
      const merged = container.querySelector('.grid-cell-merged');
      fireEvent.pointerDown(merged);
      fireEvent.pointerUp(merged);
      await waitFor(() => expect(container.querySelectorAll('.grid-cell')).toHaveLength(6));
      expect(container.querySelector('.grid-cell-merged')).toBeNull();
    });

    it('resets merges when the grid size changes (a span cannot survive a different grid)', async () => {
      const { container } = renderModal({ wizardStep: 3 });
      dragRegion(container, 'A-1', 'A-2');
      await waitFor(() => expect(container.querySelectorAll('.grid-cell')).toHaveLength(5));
      const rowsInput = container.querySelector('#wizard-rows');
      await fireEvent.input(rowsInput, { target: { value: 4 } });
      // 4×2 = 8 cells, all split.
      await waitFor(() => expect(container.querySelectorAll('.grid-cell')).toHaveLength(8));
      expect(container.querySelector('.grid-cell-merged')).toBeNull();
    });

    it('renders one height input per row in the vary-height mode', () => {
      const wizardData = { ...clone(baseWizardData), uniformity: 'vary-height' };
      const { container } = renderModal({ wizardStep: 4, wizardData });
      const inputs = container.querySelectorAll('.per-axis-inputs input');
      expect(inputs).toHaveLength(3); // 3 rows
      expect(container.textContent).toContain('Row 1');
      expect(container.textContent).toContain('Row 3');
    });

    it('renders one width input per column in the vary-width mode', () => {
      const wizardData = { ...clone(baseWizardData), uniformity: 'vary-width' };
      const { container } = renderModal({ wizardStep: 4, wizardData });
      const inputs = container.querySelectorAll('.per-axis-inputs input');
      expect(inputs).toHaveLength(2); // 2 columns
      expect(container.textContent).toContain('Col 1');
    });

    it('renders a width + height input per cell in the all-different mode', () => {
      const wizardData = { ...clone(baseWizardData), uniformity: 'all-different' };
      const { container } = renderModal({ wizardStep: 4, wizardData });
      const inputs = container.querySelectorAll('.cell-dims-inputs input');
      expect(inputs).toHaveLength(12); // 6 cells × (W + H)
    });

    it('sends per-row height overrides in the finish payload (vary-height)', () => {
      // vary-height with a height for row 1 only — the other rows stay blank
      // (the standard height applies to them), so only row 0's cells override.
      const wizardData = {
        ...clone(baseWizardData),
        uniformity: 'vary-height',
        rowHeights: [123, 0, 0],
      };
      const result = renderModal({ wizardStep: 5, wizardData });
      clickCreate(result);
      expect(result.handleFinish).toHaveBeenCalledWith(
        expect.objectContaining({
          spans: [],
          containerDims: [
            { grid_row: 0, grid_column: 0, height: 123 },
            { grid_row: 0, grid_column: 1, height: 123 },
          ],
        })
      );
    });

    it('sends per-column width overrides in the finish payload (vary-width)', () => {
      const wizardData = {
        ...clone(baseWizardData),
        uniformity: 'vary-width',
        colWidths: [0, 555],
      };
      const result = renderModal({ wizardStep: 5, wizardData });
      clickCreate(result);
      expect(result.handleFinish).toHaveBeenCalledWith(
        expect.objectContaining({
          spans: [],
          containerDims: [
            { grid_row: 0, grid_column: 1, width: 555 },
            { grid_row: 1, grid_column: 1, width: 555 },
            { grid_row: 2, grid_column: 1, width: 555 },
          ],
        })
      );
    });

    it('sends per-cell size overrides in the finish payload (all-different)', () => {
      const wizardData = {
        ...clone(baseWizardData),
        uniformity: 'all-different',
        cellDims: Array.from({ length: 3 }, () =>
          Array.from({ length: 2 }, () => ({ w: 0, h: 0 })),
        ),
      };
      wizardData.cellDims[0][0] = { w: 400, h: 200 };
      const result = renderModal({ wizardStep: 5, wizardData });
      clickCreate(result);
      expect(result.handleFinish).toHaveBeenCalledWith(
        expect.objectContaining({
          spans: [],
          containerDims: [{ grid_row: 0, grid_column: 0, width: 400, height: 200 }],
        })
      );
    });

    it('sends the merged spans in the finish payload', () => {
      const wizardData = {
        ...clone(baseWizardData),
        spans: [{ grid_row: 0, grid_col: 0, span_rows: 1, span_cols: 2 }],
      };
      const result = renderModal({ wizardStep: 5, wizardData });
      clickCreate(result);
      expect(result.handleFinish).toHaveBeenCalledWith(
        expect.objectContaining({
          // The backend contract key is grid_COLUMN (the wizard's internal
          // shape is grid_col) — a regression here is the silent column-0
          // misplacement behind the original "spans overlap" report.
          spans: [{ grid_row: 0, grid_column: 0, span_rows: 1, span_cols: 2 }],
          // Merged cells + an untouched mode default the mode
          // to per-cell; with every per-cell value blank, no overrides result.
          uniformity: 'all-different',
          containerDims: [],
        })
      );
    });

    it('step 5 reports the merged cell count', () => {
      const wizardData = {
        ...clone(baseWizardData),
        spans: [{ grid_row: 0, grid_col: 0, span_rows: 1, span_cols: 2 }],
      };
      const { container } = renderModal({ wizardStep: 5, wizardData });
      const stepDesc = container.querySelector('.step-description');
      expect(stepDesc.textContent).toContain('6 cells');
      expect(stepDesc.textContent).toContain('1 merged into 1 larger container');
      expect(stepDesc.textContent).toContain('5 containers');
    });

    // --- Grid-step layout + sizing-mode auto-default ---

    it('puts the rows + columns sliders on one row', () => {
      const { container } = renderModal({ wizardStep: 3 });
      const row = container.querySelector('.slider-row');
      expect(row).not.toBeNull();
      expect(row.querySelector('#wizard-rows')).not.toBeNull();
      expect(row.querySelector('#wizard-columns')).not.toBeNull();
    });

    it('renders "Container Grid" as a step heading (matching "Grid Layout")', () => {
      const { container } = renderModal({ wizardStep: 3 });
      const headings = [...container.querySelectorAll('.wizard-step h4')].map((h) => h.textContent);
      expect(headings).toContain('Container Grid');
      expect(headings.some((h) => h.includes('Grid Layout'))).toBe(true);
    });

    it('shows the drag/click instruction in a green-tinted box below the description', () => {
      const { container } = renderModal({ wizardStep: 3 });
      const hint = container.querySelector('.merge-hint');
      expect(hint).not.toBeNull();
      expect(hint.textContent).toContain('Drag');
      expect(hint.textContent).toContain('click a merged cell to split');
    });

    it('shows a merged-count status line once cells are merged', async () => {
      const { container } = renderModal({ wizardStep: 3 });
      expect(container.querySelector('.merged-count')).toBeNull();
      dragRegion(container, 'A-1', 'A-2');
      await waitFor(() => expect(container.querySelector('.merged-count')).not.toBeNull());
      expect(container.querySelector('.merged-count').textContent).toContain('absorbed');
      // The [Clear all merges] button moved to the action row (paired
      // with [Re-enable all containers]).
      expect(container.querySelector('.grid-actions').textContent).toContain('Clear all merges');
    });

    it('defaults the sizing mode to per-cell when cells are merged', async () => {
      const wizardData = {
        ...clone(baseWizardData),
        spans: [{ grid_row: 0, grid_col: 0, span_rows: 1, span_cols: 2 }],
      };
      const { container } = renderModal({ wizardStep: 4, wizardData });
      const perCell = container.querySelector('input[name="uniformity-d"]');
      await waitFor(() => expect(perCell.checked).toBe(true));
    });

    it('never overrides a non-default sizing mode when cells are merged', async () => {
      // The user picked vary-height (a non-default mode) — the auto-default
      // must not fight their explicit choice.
      const wizardData = {
        ...clone(baseWizardData),
        uniformity: 'vary-height',
        spans: [{ grid_row: 0, grid_col: 0, span_rows: 2, span_cols: 1 }],
      };
      const { container } = renderModal({ wizardStep: 4, wizardData });
      const varyHeight = container.querySelector('input[name="uniformity-b"]');
      const perCell = container.querySelector('input[name="uniformity-d"]');
      await waitFor(() => expect(varyHeight.checked).toBe(true));
      expect(perCell.checked).toBe(false);
    });

    it('hides the common width/height inputs in the per-cell mode but keeps depth', () => {
      const wizardData = { ...clone(baseWizardData), uniformity: 'all-different' };
      const { container } = renderModal({ wizardStep: 4, wizardData });
      expect(container.querySelector('#wizard-cw')).toBeNull();
      expect(container.querySelector('#wizard-ch')).toBeNull();
      expect(container.querySelector('#wizard-cd')).not.toBeNull();
    });

    it('lays out vary-height row inputs one per line', () => {
      const wizardData = { ...clone(baseWizardData), uniformity: 'vary-height' };
      const { container } = renderModal({ wizardStep: 4, wizardData });
      const wrap = container.querySelector('.per-axis-inputs.per-axis-vertical');
      expect(wrap).not.toBeNull();
      expect(wrap.querySelectorAll('.per-axis-input')).toHaveLength(3);
    });
  });

  describe('Step 5: Ready to Create', () => {
    it('renders summary with shelf letter and container count', () => {
      const wizardData = clone(baseWizardData);

      const { getByText, container } = renderModal({ wizardStep: 5, wizardData });

      const stepDesc = container.querySelector('.step-description');
      expect(stepDesc).toHaveTextContent('A');
      expect(getByText(/6 containers/)).toBeInTheDocument(); // 3x2 = 6
    });

    it('renders canvas hints', () => {
      const { getByText } = renderModal({ wizardStep: 5 });

      expect(getByText(/After creation/)).toBeInTheDocument();
    });
  });

  describe('Progress bar step labels', () => {
    it('renders the six short labels under the progress steps, in order', () => {
      const { container } = renderModal({ wizardStep: 2 });

      const labels = [...container.querySelectorAll('.progress-step-label')].map((el) => el.textContent);
      expect(labels).toEqual(['Description', 'Photo', 'Dimensions', 'Grid', 'Containers', 'Finish']);
    });

    it('keeps the step numbers above the bars', () => {
      const { container } = renderModal();

      const nums = [...container.querySelectorAll('.progress-step-num')].map((el) => el.textContent);
      expect(nums).toEqual(['1', '2', '3', '4', '5', '6']);
    });

    it('still marks the current + completed steps on the column wrappers', () => {
      const { container } = renderModal({ wizardStep: 2 });

      const steps = container.querySelectorAll('.progress-step');
      expect(steps[0]).toHaveClass('active');
      expect(steps[1]).toHaveClass('active');
      expect(steps[2]).toHaveClass('current');
      expect(steps[3]).not.toHaveClass('active');
    });
  });

  describe('Grid preview label sizing', () => {
    it('gives the container name the larger main-label element (plain + merged)', () => {
      const wizardData = {
        ...clone(baseWizardData),
        spans: [{ grid_row: 0, grid_col: 0, span_rows: 2, span_cols: 2 }],
      };
      const { container } = renderModal({ wizardStep: 3, wizardData });

      // A merged region: only the origin number is the main (larger) label;
      // the absorbed list stays the small sub-label.
      const merged = container.querySelector('.grid-cell-merged');
      expect(merged).not.toBeNull();
      expect(merged.querySelector('.grid-cell-main').textContent).toBe('A-1');
      expect(merged.querySelector('.grid-cell-sub').textContent).toContain('incl. A-2');

      // Plain (non-merged) cells get the main label too.
      const mains = container.querySelectorAll('.grid-cell-main');
      expect(mains.length).toBeGreaterThan(1);
    });
  });

  describe('Narrow per-cell inputs — [Set] button + modal', () => {
    // Stubs the grid's rendered width (jsdom measures 0) and re-measures via
    // the resize listener the component registers on this step.
    function stubGridWidth(container, width) {
      const grid = container.querySelector('.cell-dims-grid');
      expect(grid).not.toBeNull();
      Object.defineProperty(grid, 'clientWidth', { configurable: true, value: width });
      window.dispatchEvent(new Event('resize'));
    }

    function mountSizing({ cols = 12, width = null, spans = [] } = {}) {
      const wizardData = {
        ...clone(baseWizardData),
        gridColumns: cols,
        gridRows: 3,
        uniformity: 'all-different',
        spans,
      };
      const rendered = renderModal({ wizardStep: 4, wizardData });
      if (width != null) stubGridWidth(rendered.container, width);
      return rendered;
    }

    // The width is measured in a $effect (async flush) — wait for the swap.
    async function expectButtons(container, n) {
      await waitFor(() => expect(container.querySelectorAll('.cell-set-btn')).toHaveLength(n));
    }

    it('swaps the per-cell W/H inputs for [Set] buttons when a column is under 200px', async () => {
      const { container } = mountSizing({ cols: 12, width: 400 }); // ≈ 33px per column

      await expectButtons(container, 36); // 3×12
      expect(container.querySelectorAll('.cell-dims-inputs')).toHaveLength(0);
    });

    it('keeps the inline W/H inputs when columns are wide enough', async () => {
      const { container } = mountSizing({ cols: 2, width: 1200 }); // 600px per column

      await waitFor(() => expect(container.querySelectorAll('.cell-dims-inputs')).toHaveLength(6)); // 3×2
      expect(container.querySelectorAll('.cell-set-btn')).toHaveLength(0);
    });

    it('keeps the inline inputs when the width cannot be measured (jsdom 0-width)', async () => {
      const { container } = mountSizing({ cols: 12, width: null }); // never stubbed

      await waitFor(() => expect(container.querySelectorAll('.cell-dims-inputs')).toHaveLength(36));
      expect(container.querySelectorAll('.cell-set-btn')).toHaveLength(0);
    });

    it('measures a spanned region at its full span width', async () => {
      // 12 cols at 1200px → 100px per column: single cells narrow, but the
      // 2-col span (200px) is NOT under the threshold.
      const { container } = mountSizing({
        cols: 12,
        width: 1200,
        spans: [{ grid_row: 0, grid_col: 0, span_rows: 1, span_cols: 2 }],
      });

      // 36 cells − 1 absorbed = 35 rendered: 1 spanned (200px = at the
      // threshold, so inline) + 34 single (buttons).
      await expectButtons(container, 34);
      expect(container.querySelectorAll('.cell-dims-inputs')).toHaveLength(1);
    });

    it('opens the W × H modal from [Set] and saves the values into the cell', async () => {
      const { container } = mountSizing({ cols: 12, width: 400 });

      await expectButtons(container, 36);
      const btns = container.querySelectorAll('.cell-set-btn');
      fireEvent.click(btns[0]); // A-1

      // Svelte 5 flushes state updates async — wait for the modal.
      const modal = await waitFor(() => {
        const m = container.querySelector('.cell-modal');
        expect(m).not.toBeNull();
        return m;
      });
      expect(modal.querySelector('h4').textContent).toContain('A-1');

      const inputs = modal.querySelectorAll('input');
      expect(inputs).toHaveLength(2);
      fireEvent.input(inputs[0], { target: { value: '321' } });
      fireEvent.input(inputs[1], { target: { value: '654' } });

      const [save] = [...modal.querySelectorAll('button')].filter((b) => /Save/.test(b.textContent));
      fireEvent.click(save);

      await waitFor(() => expect(container.querySelector('.cell-modal')).toBeNull());
      // The value landed in the cell — the button now shows it.
      await waitFor(() => expect(container.querySelector('.cell-set-dims')?.textContent).toBe('321 × 654'));
    });

    it('sends modal-saved values in the finish payload (step 5)', () => {
      const wizardData = {
        ...clone(baseWizardData),
        gridColumns: 12,
        uniformity: 'all-different',
        cellDims: Array.from({ length: 3 }, () =>
          Array.from({ length: 12 }, () => ({ w: 0, h: 0 })),
        ),
      };
      wizardData.cellDims[0][0] = { w: 321, h: 654 };
      const result = renderModal({ wizardStep: 5, wizardData });

      const create = [...result.container.querySelectorAll('button')].find((b) => b.textContent.includes('Create Shelf'));
      fireEvent.click(create);

      expect(result.handleFinish).toHaveBeenCalledWith(
        expect.objectContaining({
          containerDims: [{ grid_row: 0, grid_column: 0, width: 321, height: 654 }],
        })
      );
    });

    it('closes without saving on Cancel', async () => {
      const { container } = mountSizing({ cols: 12, width: 400 });

      await expectButtons(container, 36);
      fireEvent.click(container.querySelectorAll('.cell-set-btn')[0]);
      const modal = await waitFor(() => {
        const m = container.querySelector('.cell-modal');
        expect(m).not.toBeNull();
        return m;
      });
      fireEvent.input(modal.querySelectorAll('input')[0], { target: { value: '999' } });

      const [cancel] = [...modal.querySelectorAll('button')].filter((b) => /Cancel/.test(b.textContent));
      fireEvent.click(cancel);

      await waitFor(() => expect(container.querySelector('.cell-modal')).toBeNull());
      // Nothing was saved — the button still shows the unset summary.
      expect(container.querySelector('.cell-set-dims')?.textContent).toBe('— × —');
    });

    it('prefills the modal from previously-saved cell values', async () => {
      const wizardData = {
        ...clone(baseWizardData),
        gridColumns: 12,
        gridRows: 3,
        uniformity: 'all-different',
        cellDims: Array.from({ length: 3 }, () =>
          Array.from({ length: 12 }, () => ({ w: 0, h: 0 }))),
      };
      wizardData.cellDims[1][4] = { w: 300, h: 450 };
      const rendered = renderModal({ wizardStep: 4, wizardData });
      stubGridWidth(rendered.container, 400);

      // Row 1, column 4 (0-based) in reading order with 12 columns is A-17.
      let btn;
      await waitFor(() => {
        btn = [...rendered.container.querySelectorAll('.cell-set-btn')].find((b) =>
          b.getAttribute('aria-label')?.startsWith('Set dimensions for A-17')
        );
        // toBeDefined (not toBeNull!) — a missing button is undefined, which
        // would otherwise let waitFor resolve on the first (pre-flush) poll.
        expect(btn).toBeDefined();
      });
      expect(btn.querySelector('.cell-set-dims')?.textContent).toBe('300 × 450');
      fireEvent.click(btn);

      const modal = await waitFor(() => {
        const m = rendered.container.querySelector('.cell-modal');
        expect(m).not.toBeNull();
        return m;
      });
      const [w, h] = modal.querySelectorAll('input');
      expect(w.value).toBe('300');
      expect(h.value).toBe('450');
    });
  });

  describe('Disabled (reserved) compartments', () => {
    // The cell whose MAIN label is exactly `label` (a span's main label is
    // its origin's number, so this finds spans too).
    function cellByLabel(container, label) {
      return [...container.querySelectorAll('.grid-cell')].find((c) =>
        c.querySelector('.grid-cell-main')?.textContent === label
      );
    }

    it('renders one disable checkbox per rendered cell (a span is ONE unit)', async () => {
      const wizardData = {
        ...clone(baseWizardData),
        spans: [{ grid_row: 0, grid_col: 0, span_rows: 1, span_cols: 2 }],
      };
      const { container } = renderModal({ wizardStep: 3, wizardData });
      // 5 rendered cells (one absorbed into the span) → 5 checkboxes, and
      // the merged region carries exactly one (on its origin).
      await waitFor(() => expect(container.querySelectorAll('.cell-disable-toggle')).toHaveLength(5));
      const merged = container.querySelector('.grid-cell-merged');
      expect(merged.querySelectorAll('.cell-disable-toggle')).toHaveLength(1);
    });

    it('ticking the corner checkbox disables the cell (red state + X); un-ticking restores it', async () => {
      const { container } = renderModal({ wizardStep: 3 });
      const cell = cellByLabel(container, 'A-1');
      const box = cell.querySelector('.cell-disable-toggle');

      fireEvent.click(box);
      await waitFor(() => {
        expect(cell.classList.contains('cell-disabled')).toBe(true);
        expect(cell.querySelector('.cell-x')).not.toBeNull();
        expect(box.checked).toBe(true);
      });

      fireEvent.click(box);
      await waitFor(() => {
        expect(cell.classList.contains('cell-disabled')).toBe(false);
        expect(cell.querySelector('.cell-x')).toBeNull();
        expect(box.checked).toBe(false);
      });
    });

    it('the checkbox never starts a merge drag or splits a merged unit', async () => {
      const { container } = renderModal({ wizardStep: 3 });
      dragRegion(container, 'A-1', 'A-2');
      await waitFor(() => expect(container.querySelectorAll('.grid-cell')).toHaveLength(5));
      const merged = container.querySelector('.grid-cell-merged');
      const box = merged.querySelector('.cell-disable-toggle');

      // The full real-world gesture: pointer down, up, click — the stops
      // must keep the span un-split while still toggling the checkbox.
      fireEvent.pointerDown(box);
      fireEvent.pointerUp(box);
      fireEvent.click(box);

      await waitFor(() => expect(merged.classList.contains('cell-disabled')).toBe(true));
      expect(container.querySelectorAll('.grid-cell')).toHaveLength(5); // still merged
      expect(merged.querySelector('.grid-cell-main').textContent).toBe('A-1');
    });

    it('merging over a disabled cell re-enables it (absorbed cells discard their state)', async () => {
      const wizardData = { ...clone(baseWizardData), disabledCells: ['0,1'] };
      const { container } = renderModal({ wizardStep: 3, wizardData });
      // A-2 (0,1) starts disabled...
      await waitFor(() => expect(container.querySelector('.cell-disabled')).not.toBeNull());

      dragRegion(container, 'A-1', 'A-2');
      await waitFor(() => {
        const merged = container.querySelector('.grid-cell-merged');
        expect(merged).not.toBeNull();
        expect(merged.classList.contains('cell-disabled')).toBe(false);
      });
      expect(container.querySelector('.cell-disabled')).toBeNull();
    });

    it('splitting a disabled span re-disables the cells it covered', async () => {
      const wizardData = {
        ...clone(baseWizardData),
        spans: [{ grid_row: 0, grid_col: 0, span_rows: 1, span_cols: 2 }],
        disabledCells: ['0,0'],
      };
      const { container } = renderModal({ wizardStep: 3, wizardData });
      const merged = container.querySelector('.grid-cell-merged');
      expect(merged).not.toBeNull();
      fireEvent.pointerDown(merged);
      fireEvent.pointerUp(merged);
      await waitFor(() => {
        expect(container.querySelectorAll('.grid-cell')).toHaveLength(6);
        // Both covered cells (A-1 + A-2) inherited the reservation.
        expect(container.querySelectorAll('.cell-disabled')).toHaveLength(2);
      });
    });

    it('a replacement merge re-emerges the old span\'s cells, then re-absorbs the new rect', async () => {
      const wizardData = {
        ...clone(baseWizardData),
        // A vertical 2×1 span: A-1 over A-3 (cells (0,0) + (1,0)), disabled.
        spans: [{ grid_row: 0, grid_col: 0, span_rows: 2, span_cols: 1 }],
        disabledCells: ['0,0'],
      };
      const { container } = renderModal({ wizardStep: 3, wizardData });
      await waitFor(() => expect(container.querySelectorAll('.grid-cell')).toHaveLength(5));

      // A horizontal merge across (0,0)-(0,1): it intersects the vertical
      // span (cascade its reservation to (0,0) + (1,0)), then absorbs
      // (0,0) + (0,1) — so only A-3 (1,0) keeps the reservation.
      dragRegion(container, 'A-1', 'A-2');
      await waitFor(() => {
        const disabled = [...container.querySelectorAll('.cell-disabled')];
        expect(disabled).toHaveLength(1);
        expect(disabled[0].querySelector('.grid-cell-main').textContent).toBe('A-3');
      });
    });

    it('shows the action buttons only when there is something to reset', async () => {
      const { container } = renderModal({ wizardStep: 3 });
      expect(container.querySelector('.grid-actions')).toBeNull();

      dragRegion(container, 'A-1', 'A-2');
      await waitFor(() => expect(container.querySelector('.grid-actions')).not.toBeNull());
      expect(container.querySelector('.grid-actions').textContent).toContain('Clear all merges');
      expect(container.querySelector('.grid-actions').textContent).not.toContain('Re-enable');

      const cell3 = cellByLabel(container, 'A-3');
      fireEvent.click(cell3.querySelector('.cell-disable-toggle'));
      await waitFor(() =>
        expect(container.querySelector('.grid-actions').textContent).toContain('Re-enable all containers')
      );
    });

    it('[Re-enable all containers] clears every disabled unit (and the row disappears)', async () => {
      const wizardData = { ...clone(baseWizardData), disabledCells: ['0,0', '1,1', '2,0'] };
      const { container } = renderModal({ wizardStep: 3, wizardData });
      await waitFor(() => expect(container.querySelectorAll('.cell-disabled')).toHaveLength(3));

      const reenable = [...container.querySelectorAll('.grid-actions button')].find((b) =>
        b.textContent.includes('Re-enable')
      );
      fireEvent.click(reenable);
      await waitFor(() => expect(container.querySelectorAll('.cell-disabled')).toHaveLength(0));
      expect(container.querySelector('.grid-actions')).toBeNull();
    });

    it('[Clear all merges] cascades a disabled span onto the re-emerged cells', async () => {
      const wizardData = {
        ...clone(baseWizardData),
        // 2×2 span at (1,0): covers A-3..A-6 (the bottom two rows), disabled.
        spans: [{ grid_row: 1, grid_col: 0, span_rows: 2, span_cols: 2 }],
        disabledCells: ['1,0'],
      };
      const { container } = renderModal({ wizardStep: 3, wizardData });
      await waitFor(() => expect(container.querySelectorAll('.grid-cell')).toHaveLength(3));

      const clear = [...container.querySelectorAll('.grid-actions button')].find((b) =>
        b.textContent.includes('Clear all merges')
      );
      fireEvent.click(clear);
      await waitFor(() => {
        expect(container.querySelectorAll('.grid-cell')).toHaveLength(6);
        // All four covered cells inherited the reservation.
        expect(container.querySelectorAll('.cell-disabled')).toHaveLength(4);
      });
    });

    it('resets the disabled state when the grid size changes', async () => {
      const wizardData = { ...clone(baseWizardData), disabledCells: ['0,0'] };
      const { container } = renderModal({ wizardStep: 3, wizardData });
      await waitFor(() => expect(container.querySelector('.cell-disabled')).not.toBeNull());

      const rowsInput = container.querySelector('#wizard-rows');
      await fireEvent.input(rowsInput, { target: { value: 4 } });
      await waitFor(() => expect(container.querySelector('.cell-disabled')).toBeNull());
    });

    it('the grid step shows a merged + disabled legend and a reserve-the-cell hint', () => {
      const { container } = renderModal({ wizardStep: 3 });
      const legend = container.querySelector('.wizard-grid-legend');
      expect(legend).not.toBeNull();
      expect(legend.textContent).toContain('Merged (span)');
      expect(legend.textContent).toContain('Disabled (reserved)');
      expect(legend.querySelector('.cell-legend-swatch-disabled')).not.toBeNull();
      expect(container.querySelector('.merge-hint').textContent.toLowerCase()).toContain('disable');
    });

    it('step 5 marks disabled cells (red state, dimmed label) but keeps the sizing inputs', () => {
      const wizardData = { ...clone(baseWizardData), uniformity: 'all-different', disabledCells: ['0,0'] };
      const { container } = renderModal({ wizardStep: 4, wizardData });
      const disabled = [...container.querySelectorAll('.cell-dims')].find((c) =>
        c.classList.contains('cell-disabled')
      );
      expect(disabled).toBeDefined();
      // jsdom measures 0 width → the inline W/H inputs render, and they stay
      // usable on a disabled cell (the reservation is not a size lock).
      expect(disabled.querySelectorAll('.cell-dims-inputs input')).toHaveLength(2);
    });

    it('the step 5 legend explains the purple merged + red disabled states', () => {
      const wizardData = { ...clone(baseWizardData), uniformity: 'all-different' };
      const { container } = renderModal({ wizardStep: 4, wizardData });
      const legend = container.querySelector('.cell-legend');
      expect(legend.textContent).toContain('Merged (span)');
      expect(legend.textContent).toContain('Disabled (reserved)');
      expect(legend.querySelector('.cell-legend-swatch-disabled')).not.toBeNull();
    });

    it('sends the disabled units in the finish payload (backend grid_row / grid_column keys)', () => {
      const wizardData = {
        ...clone(baseWizardData),
        spans: [{ grid_row: 0, grid_col: 0, span_rows: 1, span_cols: 2 }],
        disabledCells: ['0,0', '2,1'],
      };
      const result = renderModal({ wizardStep: 5, wizardData });
      clickCreate(result);
      expect(result.handleFinish).toHaveBeenCalledWith(
        expect.objectContaining({
          spans: [{ grid_row: 0, grid_column: 0, span_rows: 1, span_cols: 2 }],
          // One entry per disabled UNIT (the span origin + a plain cell).
          ignoredCells: [
            { grid_row: 0, grid_column: 0 },
            { grid_row: 2, grid_column: 1 },
          ],
        })
      );
    });

    it('the ready step reports the disabled count', () => {
      const wizardData = { ...clone(baseWizardData), disabledCells: ['0,0', '1,0'] };
      const { container } = renderModal({ wizardStep: 5, wizardData });
      const descs = [...container.querySelectorAll('.step-description')].map((d) => d.textContent);
      expect(descs.some((t) => t.includes('2 of 6 compartments disabled'))).toBe(true);
    });
  });
});
