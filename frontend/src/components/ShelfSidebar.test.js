// ShelfSidebar — the docked panel that replaced
// EditShelfModal. The modal's behaviour tests port here almost verbatim
// (photo / letter / save); the panel chrome (no overlay, no focus trap) and
// the new "Grid & containers" section (label / ignored — spans are
// wizard-only) get their own.
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, fireEvent, waitFor } from '@testing-library/svelte/svelte5';

import ShelfSidebar from './ShelfSidebar.svelte';
import {
  updateShelf,
  uploadShelfImage,
  deleteShelfPhoto,
  deleteShelf,
  configureContainer,
  moveBooks,
  unshelveBooks,
} from '../lib/api.js';

vi.mock('../lib/api.js', () => ({
  updateShelf: vi.fn(),
  uploadShelfImage: vi.fn(),
  deleteShelfPhoto: vi.fn(),
  deleteShelf: vi.fn(),
  configureContainer: vi.fn(),
  moveBooks: vi.fn(),
  unshelveBooks: vi.fn(),
}));

// --- Fixtures (the modal's, plus the container editor's) ---
const SHELF = {
  shelf_uuid: 'shelf-c',
  letter: 'C',
  description: 'Brown Bekant Den',
  width: 830,
  height: 1000,
  depth: 330,
  grid_rows: 4,
  grid_columns: 1,
  container_width: 810,
  container_height: 235,
  container_depth: 310,
  fill_colour: '#8B5A2B',
  image_url: '/shelf-photos/C-Brown-Bekant-Den.png',
};

const OTHER = {
  shelf_uuid: 'shelf-g',
  letter: 'G',
  description: 'Black Kallax 3',
  width: 100,
  height: 100,
  depth: 100,
  grid_rows: 1,
  grid_columns: 1,
};

const CONTAINER = {
  container_uuid: 'c-1',
  belongs_to_shelf: 'shelf-c',
  display_label: 'C-1',
  width: 810,
  height: 235,
  depth: 310,
  grid_row: 0,
  grid_column: 0,
};

const BOOK_RESTING = {
  book_uuid: 'b-1',
  isbn13: '9780000000001',
  title: 'A Book',
  is_checked_in: true,
  is_missing: false,
  last_location: 'c-1',
};

function renderSidebar(overrides = {}) {
  const onFlipSide = vi.fn();
  const onToggleEdit = vi.fn();
  const onDataChanged = vi.fn();
  const onDeleteShelf = vi.fn();
  const result = render(ShelfSidebar, {
    shelf: { ...SHELF },
    allShelves: [SHELF, OTHER],
    containers: [{ ...CONTAINER }],
    books: [],
    selectedContainerUUID: null,
    side: 'right',
    onFlipSide,
    onToggleEdit,
    onDataChanged,
    onDeleteShelf,
    ...overrides,
  });
  return { ...result, onFlipSide, onToggleEdit, onDataChanged, onDeleteShelf };
}

const fileOf = (name, bytes = 1024, type = 'image/png') =>
  new File([new ArrayBuffer(bytes)], name, { type });

describe('ShelfSidebar', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  describe('rendering (panel chrome)', () => {
    it('renders a docked region with the shelf title, flip and close controls — no modal', () => {
      const { container } = renderSidebar();
      expect(container.querySelector('.modal-overlay')).toBeNull(); // the modal is gone
      expect(container.querySelector('[role="region"]')).not.toBeNull();
      const h3 = container.querySelector('.sidebar-header h3');
      expect(h3.textContent).toContain("Edit Shelf C's Containers");
      expect(h3.textContent).toContain('Brown Bekant Den');
      const iconButtons = [...container.querySelectorAll('.icon-btn')];
      expect(iconButtons[0].querySelector('[data-icon="reflection"]')).not.toBeNull();
      expect(iconButtons[1].querySelector('[data-icon="close"]')).not.toBeNull();
    });

    it('autofills the letter, description, colour, and dimensions', () => {
      const { container } = renderSidebar();
      const letter = container.querySelector('#edit-letter');
      expect(letter.value).toBe('C');
      expect(container.querySelector('#edit-description').value).toBe('Brown Bekant Den');
      expect(container.querySelector('#edit-hex').value).toBe('#8B5A2B');
      const dims = [...container.querySelectorAll('.dim-grid input')].map((i) => i.value);
      expect(dims).toEqual(['830', '1000', '330']);
    });

    it('shows the stored reference photo preview', () => {
      const { container } = renderSidebar();
      const img = container.querySelector('img.photo-preview');
      expect(img).not.toBeNull();
      expect(img.src).toContain('C-Brown-Bekant-Den.png');
      // Delete is offered when a photo exists; the button says "Replace".
      expect(container.textContent).toContain('Replace Photo');
    });

    it('shows a placeholder and "Upload Photo" when no photo is stored', () => {
      const { container } = renderSidebar({ shelf: { ...SHELF, image_url: '' } });
      expect(container.querySelector('img.photo-preview')).toBeNull();
      expect(container.textContent).toContain('No photo yet');
      expect(container.textContent).toContain('Upload Photo');
      expect(container.textContent).not.toContain('Replace Photo');
    });

    it('falls back to a friendly note when the preview fails to decode (HEIC in Firefox)', async () => {
      const { container } = renderSidebar();
      const img = container.querySelector('img.photo-preview');
      fireEvent.error(img);
      await waitFor(() => expect(container.textContent).toContain('Preview unavailable'));
    });

    it('shows the grid + container dimensions as a read-only line', () => {
      const { container } = renderSidebar();
      const line = container.querySelector('.readonly-line');
      expect(line.textContent).toContain('4 × 1 grid');
      expect(line.textContent).toContain('1 containers');
      expect(line.textContent).toContain('810×235×310mm');
    });

    it('baselines the shelf fields from the shelf prop (the tab-switch re-baseline)', () => {
      // The sidebar stays mounted across a tab switch (the parent re-renders
      // it with a new `shelf` prop while the mode stays on) — the sync $effect
      // keyed on the shelf UUID re-baselines every field; the mount path
      // exercises the identical sync (uuid null → the new shelf).
      const other = { ...OTHER, width: 500, height: 600, depth: 70, fill_colour: '#111111' };
      const { container } = renderSidebar({ shelf: other });
      expect(container.querySelector('#edit-letter').value).toBe('G');
      expect(container.querySelector('#edit-hex').value).toBe('#111111');
      expect(container.querySelector('#edit-description').value).toBe('Black Kallax 3');
      const dims = [...container.querySelectorAll('.dim-grid input')].map((i) => i.value);
      expect(dims).toEqual(['500', '600', '70']);
    });
  });

  describe('letter availability (the live chip)', () => {
    it('accepts the shelf own current letter (✓ available, inside the chip)', () => {
      const { container } = renderSidebar();
      const chip = container.querySelector('.chip');
      expect(chip.className).toContain('chip-ok');
      expect(chip.textContent).toContain('C is available');
      // The badge lives INSIDE the chip (not beside the input — that
      // overflowed the 320px panel and forced horizontal scroll).
      const badge = chip.querySelector('.letter-badge');
      expect(badge).not.toBeNull();
      expect(badge.querySelector('[data-icon="check"]')).not.toBeNull();
      expect(container.querySelector('.letter-row .letter-badge')).toBeNull();
    });

    it('suggests the next-available letters when the field is cleared', async () => {
      const { container } = renderSidebar();
      await fireEvent.input(container.querySelector('#edit-letter'), { target: { value: '' } });
      const chip = container.querySelector('.chip');
      expect(chip.textContent).toContain('Next-available shelf letter(s):');
      // C and G are in use → the suggestions skip both.
      expect(chip.textContent).toContain('A');
      expect(chip.textContent).toContain('B');
      expect(chip.textContent).not.toContain('C,');
      expect(chip.textContent).not.toContain('G');
    });

    it('flags a letter already taken by ANOTHER shelf (✕ inside the chip + who uses it)', async () => {
      const { container } = renderSidebar();
      await fireEvent.input(container.querySelector('#edit-letter'), { target: { value: 'g' } });
      const chip = container.querySelector('.chip');
      expect(chip.className).toContain('chip-warn');
      expect(chip.textContent).toContain('G is not available');
      expect(chip.textContent).toContain('currently used by: Black Kallax 3');
      // The ✕ rides inside the warning chip, not beside the input.
      const badge = chip.querySelector('.letter-badge');
      expect(badge).not.toBeNull();
      expect(badge.querySelector('[data-icon="close"]')).not.toBeNull();
      expect(container.querySelector('.letter-row .letter-badge')).toBeNull();
    });

    it('flags non-letter input as invalid (1–4 letter grammar)', async () => {
      const { container } = renderSidebar();
      await fireEvent.input(container.querySelector('#edit-letter'), { target: { value: 'C2' } });
      const chip = container.querySelector('.chip');
      expect(chip.className).toContain('chip-warn');
      expect(chip.textContent).toContain('one to four letters');
    });
  });

  describe('reference photo actions', () => {
    it('rejects a disallowed format without calling the API', async () => {
      const { container } = renderSidebar();
      const input = container.querySelector('input[type="file"]');
      const file = fileOf('shot.gif', 1024, 'image/gif');
      Object.defineProperty(input, 'files', { value: [file], configurable: true });
      await fireEvent.change(input, { target: { files: [file] } });
      await waitFor(() => expect(container.textContent).toMatch(/only png, jpeg, heic/i));
      expect(uploadShelfImage).not.toHaveBeenCalled();
    });

    it('rejects an over-size photo (10MB limit) without calling the API', async () => {
      const { container } = renderSidebar();
      const input = container.querySelector('input[type="file"]');
      const file = fileOf('huge.png', 11 * 1024 * 1024, 'image/png');
      Object.defineProperty(input, 'files', { value: [file], configurable: true });
      await fireEvent.change(input, { target: { files: [file] } });
      await waitFor(() => expect(container.textContent).toMatch(/limit is 10mb/i));
      expect(uploadShelfImage).not.toHaveBeenCalled();
    });

    it('uploads a valid photo, updates the preview, and refreshes the parent', async () => {
      vi.mocked(uploadShelfImage).mockResolvedValueOnce({
        success: true,
        data: { image_url: '/shelf-photos/C-Brown-Bekant-Den.png' },
        status: 200,
      });
      const { container, onDataChanged } = renderSidebar({ shelf: { ...SHELF, image_url: '' } });
      const input = container.querySelector('input[type="file"]');
      const file = fileOf('photo.png', 1024, 'image/png');
      Object.defineProperty(input, 'files', { value: [file], configurable: true });
      await fireEvent.change(input, { target: { files: [file] } });
      await waitFor(() => expect(uploadShelfImage).toHaveBeenCalledWith('shelf-c', file));
      await waitFor(() => {
        const img = container.querySelector('img.photo-preview');
        expect(img).not.toBeNull();
        expect(img.src).toContain('C-Brown-Bekant-Den.png');
      });
      expect(onDataChanged).toHaveBeenCalled();
    });

    it('deletes the photo and clears the preview', async () => {
      vi.mocked(deleteShelfPhoto).mockResolvedValueOnce({ success: true, status: 200 });
      const { container, onDataChanged } = renderSidebar();
      const deleteBtn = [...container.querySelectorAll('button')].find((b) =>
        b.textContent.includes('Delete Photo')
      );
      await fireEvent.click(deleteBtn);
      await waitFor(() => expect(deleteShelfPhoto).toHaveBeenCalledWith('shelf-c'));
      await waitFor(() => expect(container.querySelector('img.photo-preview')).toBeNull());
      // The empty placeholder's hint swaps in once the in-flight state clears.
      await waitFor(() => expect(container.textContent).toContain('No photo yet'));
      expect(container.textContent).toContain('click here or drop one here to upload');
      expect(onDataChanged).toHaveBeenCalled();
    });
  });

  describe('Grid & containers (the selected container)', () => {
    it('shows a hint when no container is selected', () => {
      const { container } = renderSidebar();
      expect(container.querySelector('#container-label')).toBeNull();
      expect(container.textContent).toContain('Select a container on the canvas');
    });

    it('edits the selected container: label and the ignored switch (no span inputs — wizard-only)', () => {
      const { container } = renderSidebar({ selectedContainerUUID: 'c-1' });
      const edit = container.querySelector('.container-edit');
      expect(edit).not.toBeNull();
      expect(edit.querySelector('.container-edit-title').textContent).toContain('C-1');
      expect(container.querySelector('#container-label').value).toBe('C-1');
      // Spans are configured in the New
      // Shelf wizard, so the sidebar offers no span inputs at all.
      expect(container.querySelector('#container-span-rows')).toBeNull();
      expect(container.querySelector('#container-span-cols')).toBeNull();
      const box = container.querySelector('#container-ignored');
      expect(box.checked).toBe(false);
      expect(box.disabled).toBe(false);
    });

    it('shows a spanning, turned-off container in the title + form (span read-only)', () => {
      const { container } = renderSidebar({
        selectedContainerUUID: 'c-2',
        containers: [
          { ...CONTAINER, container_uuid: 'c-2', display_label: 'C-2', span_rows: 2, span_cols: 3, ignored: true },
        ],
      });
      const edit = container.querySelector('.container-edit');
      expect(edit.querySelector('.container-edit-title').textContent).toContain('C-2');
      expect(edit.querySelector('.container-edit-title').textContent).toContain('turned off');
      expect(container.querySelector('#container-ignored').checked).toBe(true);
      expect(container.querySelector('#container-span-rows')).toBeNull();
    });

    it('opens the decision modal when the ignored switch is turned on with residents present', async () => {
      const { container } = renderSidebar({ selectedContainerUUID: 'c-1', books: [BOOK_RESTING] });
      const box = container.querySelector('#container-ignored');
      expect(box.disabled).toBe(false);
      await fireEvent.click(box); // turning an occupied cell off asks the question
      await waitFor(() => expect(container.querySelector('.decision-modal')).not.toBeNull());
      // The pending toggle stays on while the modal is open.
      expect(container.querySelector('#container-ignored').checked).toBe(true);
      expect(container.querySelector('.decision-modal').textContent).toContain('A Book');
    });

    it('allows re-enabling an already-off cell that has residents (no decision modal)', async () => {
      const { container } = renderSidebar({
        selectedContainerUUID: 'c-1',
        books: [BOOK_RESTING],
        containers: [{ ...CONTAINER, ignored: true }],
      });
      const box = container.querySelector('#container-ignored');
      // Already off: re-enabling is always safe — the modal only guards
      // turning an ON cell off with residents present.
      expect(box.checked).toBe(true);
      expect(box.disabled).toBe(false);
      await fireEvent.click(box); // re-enable
      await waitFor(() => expect(box.checked).toBe(false));
      expect(container.querySelector('.decision-modal')).toBeNull();
      // The resident note still informs the user.
      expect(container.textContent).toMatch(/1 book rests? here/);
    });

    it('renders the Grid & containers section FIRST', () => {
      const { container } = renderSidebar({ selectedContainerUUID: 'c-1' });
      const sections = [...container.querySelectorAll('.sidebar-content section')];
      expect(sections.length).toBeGreaterThanOrEqual(6);
      // The per-container editor is what changes from one container to the
      // next — it sits above the shelf-level fields (photo / letter / …).
      expect(sections[0].querySelector('h4').textContent).toBe('Grid & containers');
      expect(sections[1].querySelector('h4').textContent).toBe('Reference photo');
    });

    it('notes a selected cell that is itself inside another span (absorbed) — and points to the wizard', () => {
      const { container } = renderSidebar({
        selectedContainerUUID: 'c-3',
        shelf: { ...SHELF, grid_columns: 2 },
        containers: [
          { ...CONTAINER, container_uuid: 'c-1', grid_column: 0, span_cols: 2 },
          { ...CONTAINER, container_uuid: 'c-3', display_label: 'C-3', grid_column: 1, ignored: true, spanned_by: 'c-1' },
        ],
      });
      expect(container.textContent).toContain('part of the span of C-1');
      expect(container.textContent).toContain('spans are defined in the New Shelf wizard');
    });

    it('shows no absorption pre-warning (the sidebar cannot change spans)', () => {
      const { container } = renderSidebar({
        selectedContainerUUID: 'c-1',
        shelf: { ...SHELF, grid_columns: 2 },
        containers: [
          { ...CONTAINER, container_uuid: 'c-1', grid_column: 0, span_cols: 2 },
          { ...CONTAINER, container_uuid: 'c-3', display_label: 'C-3', grid_column: 1, ignored: true, spanned_by: 'c-1' },
        ],
      });
      expect(container.textContent).not.toContain('This span covers');
    });
  });

  describe('ignore decision modal (the turn-off decision)', () => {
    const twoContainers = [
      CONTAINER,
      { ...CONTAINER, container_uuid: 'c-2', display_label: 'C-2', grid_column: 1 },
    ];
    const button = (root, text) =>
      [...root.querySelectorAll('button')].find((b) => b.textContent.includes(text));

    it('defers the residents to the Inbox and applies the ignore', async () => {
      vi.mocked(unshelveBooks).mockResolvedValueOnce({
        success: true,
        data: { unshelved: ['b-1'], skipped_missing: [], skipped_not_checked_in: [] },
        status: 200,
      });
      vi.mocked(configureContainer).mockResolvedValueOnce({ success: true, status: 200 });
      const { container, onDataChanged } = renderSidebar({
        selectedContainerUUID: 'c-1',
        books: [BOOK_RESTING],
        containers: twoContainers,
      });
      await fireEvent.click(container.querySelector('#container-ignored'));
      const modal = await waitFor(() => {
        const m = container.querySelector('.decision-modal');
        expect(m).not.toBeNull();
        return m;
      });
      await fireEvent.click(button(modal, 'Defer to Inbox'));
      await waitFor(() => expect(unshelveBooks).toHaveBeenCalledWith(['b-1']));
      await waitFor(() =>
        expect(configureContainer).toHaveBeenCalledWith({ container_uuid: 'c-1', ignored: true })
      );
      await waitFor(() => expect(container.querySelector('.decision-modal')).toBeNull());
      expect(onDataChanged).toHaveBeenCalled();
      // The pending toggle survives the resolution (the refresh re-syncs it).
      expect(container.querySelector('#container-ignored').checked).toBe(true);
    });

    it('moves the residents to the picked destination and applies the ignore', async () => {
      vi.mocked(moveBooks).mockResolvedValueOnce({
        success: true,
        data: { moved: ['b-1'], fit_failures: [], skipped_missing: [] },
        status: 200,
      });
      vi.mocked(configureContainer).mockResolvedValueOnce({ success: true, status: 200 });
      const { container } = renderSidebar({
        selectedContainerUUID: 'c-1',
        books: [BOOK_RESTING],
        containers: twoContainers,
      });
      await fireEvent.click(container.querySelector('#container-ignored'));
      const modal = await waitFor(() => {
        const m = container.querySelector('.decision-modal');
        expect(m).not.toBeNull();
        return m;
      });
      await fireEvent.click(button(modal, 'Move them to'));
      const select = await waitFor(() => {
        const s = modal.querySelector('select');
        expect(s).not.toBeNull();
        return s;
      });
      await fireEvent.change(select, { target: { value: 'c-2' } });
      await fireEvent.click(button(modal, 'Move & turn off'));
      await waitFor(() => expect(moveBooks).toHaveBeenCalledWith('c-2', ['b-1']));
      await waitFor(() =>
        expect(configureContainer).toHaveBeenCalledWith({ container_uuid: 'c-1', ignored: true })
      );
      await waitFor(() => expect(container.querySelector('.decision-modal')).toBeNull());
      expect(container.querySelector('#container-ignored').checked).toBe(true);
    });

    it('surfaces fit failures in a result summary and offers the defer path for the remainder', async () => {
      vi.mocked(moveBooks).mockResolvedValueOnce({
        success: true,
        data: {
          moved: [],
          fit_failures: [{ book_uuid: 'b-1', title: 'A Book', suggestion: { reasons: ['too tall'] } }],
          skipped_missing: [],
        },
        status: 200,
      });
      const { container } = renderSidebar({
        selectedContainerUUID: 'c-1',
        books: [BOOK_RESTING],
        containers: twoContainers,
      });
      await fireEvent.click(container.querySelector('#container-ignored'));
      const modal = await waitFor(() => {
        const m = container.querySelector('.decision-modal');
        expect(m).not.toBeNull();
        return m;
      });
      await fireEvent.click(button(modal, 'Move them to'));
      await fireEvent.change(modal.querySelector('select'), { target: { value: 'c-2' } });
      await fireEvent.click(button(modal, 'Move & turn off'));
      await waitFor(() => {
        expect(modal.textContent).toContain('too tall');
        expect(modal.textContent).toMatch(/Defer the remaining 1 to Inbox/);
      });
      // The ignore has NOT been applied while books still rest in the cell.
      expect(configureContainer).not.toHaveBeenCalled();
    });

    it('cancel reverts the pending toggle', async () => {
      const { container } = renderSidebar({
        selectedContainerUUID: 'c-1',
        books: [BOOK_RESTING],
        containers: twoContainers,
      });
      await fireEvent.click(container.querySelector('#container-ignored'));
      const modal = await waitFor(() => {
        const m = container.querySelector('.decision-modal');
        expect(m).not.toBeNull();
        return m;
      });
      await fireEvent.click(button(modal, 'Cancel'));
      await waitFor(() => expect(container.querySelector('.decision-modal')).toBeNull());
      expect(container.querySelector('#container-ignored').checked).toBe(false);
      expect(configureContainer).not.toHaveBeenCalled();
    });
  });

  describe('save', () => {
    const saveBtn = (container) =>
      [...container.querySelectorAll('.sidebar-footer button')].find((b) =>
        b.textContent.includes('Save')
      );

    it('saves the shelf fields and ends the edit session on success', async () => {
      vi.mocked(updateShelf).mockResolvedValueOnce({ success: true, data: { ...SHELF }, status: 200 });
      const { container, onToggleEdit, onDataChanged } = renderSidebar();
      await fireEvent.input(container.querySelector('#edit-description'), {
        target: { value: 'Cedar Bekant' },
      });
      await fireEvent.click(saveBtn(container));
      await waitFor(() =>
        expect(updateShelf).toHaveBeenCalledWith('shelf-c', {
          letter: 'C',
          description: 'Cedar Bekant',
          fill_colour: '#8B5A2B',
          width: 830,
          height: 1000,
          depth: 330,
        })
      );
      // No container selected → no container config call.
      expect(configureContainer).not.toHaveBeenCalled();
      expect(onDataChanged).toHaveBeenCalled();
      expect(onToggleEdit).toHaveBeenCalled();
    });

    it('also POSTs the selected container when its form is dirty', async () => {
      vi.mocked(updateShelf).mockResolvedValueOnce({ success: true, data: { ...SHELF }, status: 200 });
      vi.mocked(configureContainer).mockResolvedValueOnce({ success: true, data: { container: { ...CONTAINER } }, status: 200 });
      const { container, onToggleEdit } = renderSidebar({ selectedContainerUUID: 'c-1' });
      await fireEvent.input(container.querySelector('#container-label'), { target: { value: 'C-A' } });
      await fireEvent.click(saveBtn(container));
      // No span fields in the payload: spans are wizard-only.
      await waitFor(() =>
        expect(configureContainer).toHaveBeenCalledWith({
          container_uuid: 'c-1',
          display_label: 'C-A',
          ignored: false,
        })
      );
      expect(onToggleEdit).toHaveBeenCalled();
    });

    it('skips the container config call when its form is clean', async () => {
      // Queue discipline (a gotcha): the file's vi.clearAllMocks()
      // beforeEach does NOT drain mockResolvedValueOnce queues on vitest 1.x
      // — every test must queue EXACTLY what it consumes, or later tests
      // inherit the leftovers (a stray 200 silently swallows a queued 409).
      vi.mocked(updateShelf).mockResolvedValueOnce({ success: true, data: { ...SHELF }, status: 200 });
      const { container, onToggleEdit } = renderSidebar({ selectedContainerUUID: 'c-1' });
      // Change only a SHELF field — the container form stays pristine.
      await fireEvent.input(container.querySelector('#edit-description'), {
        target: { value: 'Cedar' },
      });
      await fireEvent.click(saveBtn(container));
      await waitFor(() => expect(updateShelf).toHaveBeenCalledTimes(1));
      expect(configureContainer).not.toHaveBeenCalled();
      expect(onToggleEdit).toHaveBeenCalled();
    });

    it('refuses to save an empty letter (no API calls)', async () => {
      const { container, onToggleEdit } = renderSidebar();
      await fireEvent.input(container.querySelector('#edit-letter'), { target: { value: '' } });
      await fireEvent.click(saveBtn(container));
      await waitFor(() => expect(container.textContent).toContain('letter is required'));
      expect(updateShelf).not.toHaveBeenCalled();
      expect(configureContainer).not.toHaveBeenCalled();
      expect(onToggleEdit).not.toHaveBeenCalled();
    });

    it('surfaces a 409 letter collision (and stays open)', async () => {
      vi.mocked(updateShelf).mockResolvedValueOnce({
        success: false,
        error: 'shelf letter "G" is already in use',
        status: 409,
      });
      const { container, onToggleEdit } = renderSidebar();
      await fireEvent.input(container.querySelector('#edit-letter'), { target: { value: 'G' } });
      await fireEvent.click(saveBtn(container));
      await waitFor(() => expect(container.textContent).toContain('already in use'));
      expect(onToggleEdit).not.toHaveBeenCalled();
    });

    it('surfaces a 409 busy container label (and stays open)', async () => {
      vi.mocked(updateShelf).mockResolvedValueOnce({ success: true, data: { ...SHELF }, status: 200 });
      // The shelf save succeeds, so the container call IS expected — queue
      // exactly the one 409 it will consume (balanced queues: see the
      // queue-discipline note in the save-describe above).
      vi.mocked(configureContainer).mockResolvedValueOnce({
        success: false,
        error: 'Label "C-2" is already used by C-2',
        status: 409,
        data: { container: { ...CONTAINER, display_label: 'C-2' } },
      });
      const { container, onToggleEdit } = renderSidebar({
        selectedContainerUUID: 'c-1',
        containers: [{ ...CONTAINER }, { ...CONTAINER, container_uuid: 'c-2', display_label: 'C-2' }],
      });
      await fireEvent.input(container.querySelector('#container-label'), { target: { value: 'C-2' } });
      await fireEvent.click(saveBtn(container));
      await waitFor(() => expect(container.textContent).toContain('already used'));
      expect(onToggleEdit).not.toHaveBeenCalled();
    });

    it('surfaces a config-endpoint failure (and stays open)', async () => {
      vi.mocked(updateShelf).mockResolvedValueOnce({ success: true, data: { ...SHELF }, status: 200 });
      vi.mocked(configureContainer).mockResolvedValueOnce({
        success: false,
        error: 'the shelf is mid-migration',
        status: 500,
      });
      const { container, onToggleEdit } = renderSidebar({ selectedContainerUUID: 'c-1' });
      await fireEvent.input(container.querySelector('#container-label'), { target: { value: 'C-Z' } });
      await fireEvent.click(saveBtn(container));
      await waitFor(() => expect(container.textContent).toContain('mid-migration'));
      expect(onToggleEdit).not.toHaveBeenCalled();
    });

    it('saves an ignore WITH residents when the user explicitly confirms it (no block after the first attempt)', async () => {
      // Nuance: the checkbox is disabled while the cell has residents and
      // the switch is currently OFF. If the cell is ALREADY off in the DB
      // (saved earlier via another path), toggling it back on is always safe.
      vi.mocked(updateShelf).mockResolvedValueOnce({ success: true, data: { ...SHELF }, status: 200 });
      vi.mocked(configureContainer).mockResolvedValueOnce({ success: true, data: { container: { ...CONTAINER } }, status: 200 });
      const { container } = renderSidebar({
        selectedContainerUUID: 'c-1',
        books: [BOOK_RESTING],
        containers: [{ ...CONTAINER, ignored: true }],
      });
      const box = container.querySelector('#container-ignored');
      await fireEvent.click(box); // un-ignore
      await fireEvent.click(saveBtn(container));
      await waitFor(() =>
        expect(configureContainer).toHaveBeenCalledWith(
          expect.objectContaining({ container_uuid: 'c-1', ignored: false })
        )
      );
    });
  });

  describe('header controls', () => {
    it('the ✕ ends the edit session; the flip button flips the panel side', async () => {
      const { container, onToggleEdit, onFlipSide } = renderSidebar();
      const [flip, close] = [...container.querySelectorAll('.icon-btn')];
      await fireEvent.click(close);
      expect(onToggleEdit).toHaveBeenCalledTimes(1);
      expect(onFlipSide).not.toHaveBeenCalled();
      await fireEvent.click(flip);
      expect(onFlipSide).toHaveBeenCalledTimes(1);
    });
  });

  describe('delete shelf (the affordance moved here from the shelf tabs)', () => {
    const footerDelete = (container) =>
      [...container.querySelectorAll('.sidebar-footer button')].find((b) =>
        b.textContent.includes('Delete Shelf')
      );
    const modalButtons = (container) =>
      [...container.querySelectorAll('.delete-modal button')].map((b) => b.textContent);
    const buttonIn = (container, text) =>
      [...container.querySelectorAll('.delete-modal button')].find((b) =>
        b.textContent.trim() === text
      );

    it('renders a danger-tinted Delete Shelf button in the footer', () => {
      const { container } = renderSidebar();
      const btn = footerDelete(container);
      expect(btn).toBeDefined();
      expect(btn.className).toContain('btn-danger-tinted');
      // No delete affordance anywhere else in the panel.
      expect(container.querySelector('.delete-modal')).toBeNull();
    });

    it('stage 1 warns about the containers and the resident books re-homed to the Inbox', async () => {
      const { container } = renderSidebar({ books: [BOOK_RESTING] });
      await fireEvent.click(footerDelete(container));
      await waitFor(() => expect(container.querySelector('.delete-modal')).not.toBeNull());
      expect(container.textContent).toContain('Delete shelf C');
      expect(container.textContent).toContain('1 container, including all of their LED mappings');
      expect(container.textContent).toContain('1 book currently shelved here will be moved back to the Inbox');
      expect(modalButtons(container)).toEqual(['Cancel', 'Delete Shelf']);
    });

    it('stage 1 says no books are shelved here when the shelf is empty', async () => {
      const { container } = renderSidebar({ books: [] });
      await fireEvent.click(footerDelete(container));
      await waitFor(() => expect(container.querySelector('.delete-modal')).not.toBeNull());
      expect(container.textContent).toContain('No books are currently shelved here');
    });

    it('does not count books that are missing, checked out, or already awaiting placement', async () => {
      const { container } = renderSidebar({
        books: [
          { ...BOOK_RESTING, book_uuid: 'b-m', is_missing: true }, // already in the Inbox
          { ...BOOK_RESTING, book_uuid: 'b-o', is_checked_in: false }, // with a borrower
          { ...BOOK_RESTING, book_uuid: 'b-n', needs_placement: true }, // already flagged
        ],
      });
      await fireEvent.click(footerDelete(container));
      await waitFor(() => expect(container.querySelector('.delete-modal')).not.toBeNull());
      expect(container.textContent).toContain('No books are currently shelved here');
    });

    it('Cancel closes the modal without calling the API', async () => {
      const { container } = renderSidebar({ books: [BOOK_RESTING] });
      await fireEvent.click(footerDelete(container));
      await waitFor(() => expect(container.querySelector('.delete-modal')).not.toBeNull());
      await fireEvent.click(buttonIn(container, 'Cancel'));
      await waitFor(() => expect(container.querySelector('.delete-modal')).toBeNull());
      expect(deleteShelf).not.toHaveBeenCalled();
    });

    it('stage 2 is the final, cannot-be-undone confirmation', async () => {
      const { container } = renderSidebar({ books: [BOOK_RESTING] });
      await fireEvent.click(footerDelete(container));
      await waitFor(() => expect(container.querySelector('.delete-modal')).not.toBeNull());
      await fireEvent.click(buttonIn(container, 'Delete Shelf'));
      await waitFor(() => expect(container.textContent).toContain('cannot be undone'));
      expect(modalButtons(container)).toEqual(['Keep Shelf', 'Yes, Delete Shelf']);
      expect(deleteShelf).not.toHaveBeenCalled();
    });

    it('the final confirm deletes, refreshes the parent, and ends the edit session', async () => {
      vi.mocked(deleteShelf).mockResolvedValueOnce({
        success: true,
        data: { inbox_books: 1 },
        status: 200,
      });
      const { container, onDataChanged, onDeleteShelf } = renderSidebar({ books: [BOOK_RESTING] });
      await fireEvent.click(footerDelete(container));
      await waitFor(() => expect(container.querySelector('.delete-modal')).not.toBeNull());
      await fireEvent.click(buttonIn(container, 'Delete Shelf'));
      await waitFor(() => expect(container.textContent).toContain('cannot be undone'));
      await fireEvent.click(buttonIn(container, 'Yes, Delete Shelf'));
      await waitFor(() => expect(deleteShelf).toHaveBeenCalledWith('shelf-c'));
      await waitFor(() => expect(container.querySelector('.delete-modal')).toBeNull());
      expect(onDataChanged).toHaveBeenCalled();
      expect(onDeleteShelf).toHaveBeenCalledWith('shelf-c');
    });

    it('an API failure keeps the stage-2 modal open with the error', async () => {
      vi.mocked(deleteShelf).mockResolvedValueOnce({
        success: false,
        error: 'cannot delete shelf: mid-migration',
        status: 500,
      });
      const { container } = renderSidebar({ books: [BOOK_RESTING] });
      await fireEvent.click(footerDelete(container));
      await waitFor(() => expect(container.querySelector('.delete-modal')).not.toBeNull());
      await fireEvent.click(buttonIn(container, 'Delete Shelf'));
      await waitFor(() => expect(container.textContent).toContain('cannot be undone'));
      await fireEvent.click(buttonIn(container, 'Yes, Delete Shelf'));
      await waitFor(() => expect(container.textContent).toContain('mid-migration'));
      // Still open (stage 2), retryable.
      expect(container.querySelector('.delete-modal')).not.toBeNull();
      expect(modalButtons(container)).toEqual(['Keep Shelf', 'Yes, Delete Shelf']);
    });
  });

  describe('container multi-selection (the batch block)', () => {
    const TWO = [
      { ...CONTAINER },
      { ...CONTAINER, container_uuid: 'c-2', display_label: 'C-2' },
    ];
    const RESIDENTS = [
      BOOK_RESTING, // in c-1
      { ...BOOK_RESTING, book_uuid: 'b-2', last_location: 'c-2' },
    ];
    const batchBtn = (root, text) =>
      [...root.querySelectorAll('.batch-actions button')].find((b) =>
        b.textContent.includes(text)
      );
    const multiProps = (overrides = {}) => ({
      selectedContainerUUID: 'c-2',
      containerSelection: ['c-1', 'c-2'],
      containers: TWO,
      ...overrides,
    });

    const modalBtn = (root, text) =>
      [...root.querySelectorAll('.batch-modal button')].find((b) =>
        b.textContent.includes(text)
      );

    it('shows the batch block: the turn-off checkbox + [Batch Move Books] / [Send to Inbox] / [Clear selection]', () => {
      const { container } = renderSidebar(multiProps());
      expect(container.querySelector('.batch-selection')).not.toBeNull();
      expect(container.textContent).toContain('2 containers selected');
      expect(container.querySelector('#container-label')).toBeNull(); // the single form is hidden
      const box = container.querySelector('#batch-ignored');
      expect(box).not.toBeNull();
      expect(box.checked).toBe(false); // both cells are on
      expect(box.disabled).toBe(false);
      expect(batchBtn(container, 'Batch Move Books')).not.toBeNull();
      expect(batchBtn(container, 'Send to Inbox')).not.toBeNull();
      expect(batchBtn(container, 'Clear selection')).not.toBeNull();
      expect(container.textContent).not.toContain('Batch ignore');
    });

    it('keeps the single-container form for a single selection', () => {
      const { container } = renderSidebar({
        selectedContainerUUID: 'c-1',
        containerSelection: ['c-1'],
        containers: TWO,
      });
      expect(container.querySelector('.batch-selection')).toBeNull();
      expect(container.querySelector('#container-label')).not.toBeNull();
    });

    it('[Clear selection] asks the parent to clear the canvas selection', async () => {
      const onClearSelection = vi.fn();
      const { container } = renderSidebar(multiProps({ onClearSelection }));
      await fireEvent.click(batchBtn(container, 'Clear selection'));
      expect(onClearSelection).toHaveBeenCalledTimes(1);
    });

    it('reports how many books rest in the selection (present ones only)', () => {
      const { container } = renderSidebar(
        multiProps({
          books: [
            ...RESIDENTS,
            { ...BOOK_RESTING, book_uuid: 'b-3', is_missing: true }, // not a resident
            { ...BOOK_RESTING, book_uuid: 'b-4', last_location: 'c-9' }, // elsewhere
          ],
        })
      );
      expect(container.textContent).toContain('2 books rest in them.');
    });

    it('disables the book actions when no books rest in the selection', () => {
      const { container } = renderSidebar(multiProps({ books: [] }));
      expect(container.textContent).toContain('No books rest in them.');
      expect(batchBtn(container, 'Batch Move Books')).toBeDisabled();
      expect(batchBtn(container, 'Send to Inbox')).toBeDisabled();
    });

    it('disables the turn-off checkbox when every selected cell is already off', async () => {
      const { container } = renderSidebar(
        multiProps({ containers: TWO.map((c) => ({ ...c, ignored: true })) })
      );
      await waitFor(() => expect(container.querySelector('#batch-ignored').disabled).toBe(true));
      expect(container.querySelector('#batch-ignored').checked).toBe(false);
    });

    it('ticking the checkbox with residents opens the decision modal; the checkbox stays on-pending', async () => {
      const { container } = renderSidebar(multiProps({ books: RESIDENTS }));
      await fireEvent.click(container.querySelector('#batch-ignored'));
      await waitFor(() => expect(container.querySelector('.batch-modal')).not.toBeNull());
      // The pending toggle stays on while the modal is open.
      expect(container.querySelector('#batch-ignored').checked).toBe(true);
      const modal = container.querySelector('.batch-modal');
      expect(modal.textContent).toContain('Turn off 2 cells?');
      expect(modal.querySelectorAll('.batch-residents li')).toHaveLength(2);
    });

    it('cancelling the decision modal reverts the checkbox and writes nothing', async () => {
      const { container } = renderSidebar(multiProps({ books: RESIDENTS }));
      await fireEvent.click(container.querySelector('#batch-ignored'));
      await waitFor(() => expect(container.querySelector('.batch-modal')).not.toBeNull());
      await fireEvent.click(modalBtn(container, 'Cancel'));
      await waitFor(() => expect(container.querySelector('.batch-modal')).toBeNull());
      await waitFor(() => expect(container.querySelector('#batch-ignored').checked).toBe(false));
      expect(configureContainer).not.toHaveBeenCalled();
    });

    it('ticking the checkbox with empty cells offers the plain turn-off confirm', async () => {
      vi.mocked(configureContainer).mockResolvedValue({ success: true, status: 200 });
      const { container, onDataChanged } = renderSidebar(multiProps({ books: [] }));
      await fireEvent.click(container.querySelector('#batch-ignored'));
      await waitFor(() => expect(container.querySelector('.batch-modal')).not.toBeNull());
      await fireEvent.click(modalBtn(container, 'Turn off 2 cells'));
      await waitFor(() =>
        expect(configureContainer).toHaveBeenCalledWith({ container_uuid: 'c-1', ignored: true })
      );
      await waitFor(() => expect(onDataChanged).toHaveBeenCalledTimes(1));
    });

    it('the checkbox reverts + stays enabled after a completed flow (never wedges the controls)', async () => {
      vi.mocked(unshelveBooks).mockResolvedValue({
        success: true,
        data: { unshelved: ['b-1', 'b-2'] },
        status: 200,
      });
      vi.mocked(configureContainer).mockResolvedValue({ success: true, status: 200 });
      const { container, onDataChanged } = renderSidebar(multiProps({ books: RESIDENTS }));
      await fireEvent.click(container.querySelector('#batch-ignored'));
      await waitFor(() => expect(container.querySelector('.batch-modal')).not.toBeNull());
      await fireEvent.click(modalBtn(container, 'Defer all to Inbox'));
      await waitFor(() => expect(onDataChanged).toHaveBeenCalledTimes(1));
      // The trigger reverts and the controls are live again — a follow-up
      // click must do something, never hit a wedged disabled state.
      await waitFor(() => expect(container.querySelector('#batch-ignored').checked).toBe(false));
      expect(container.querySelector('#batch-ignored').disabled).toBe(false);
    });

    it('[Batch Move Books] opens the move modal; moving resolves + refreshes (the cells stay on)', async () => {
      vi.mocked(moveBooks).mockResolvedValue({
        success: true,
        data: { moved: ['b-1', 'b-2'], fit_failures: [], skipped_missing: [] },
        status: 200,
      });
      const { container, onDataChanged } = renderSidebar(
        multiProps({
          containers: [...TWO, { ...CONTAINER, container_uuid: 'c-3', display_label: 'C-3' }],
          books: RESIDENTS,
        })
      );
      await fireEvent.click(batchBtn(container, 'Batch Move Books'));
      await waitFor(() => expect(container.querySelector('.batch-modal')).not.toBeNull());
      const select = await waitFor(() => {
        const s = container.querySelector('#batch-destination');
        expect(s).not.toBeNull();
        return s;
      });
      await fireEvent.change(select, { target: { value: 'c-3' } });
      await fireEvent.click(modalBtn(container, 'Move 2'));
      await waitFor(() => expect(moveBooks).toHaveBeenCalledWith('c-3', ['b-1', 'b-2']));
      await waitFor(() => expect(onDataChanged).toHaveBeenCalledTimes(1));
      await waitFor(() => expect(container.querySelector('.batch-modal')).toBeNull());
      expect(configureContainer).not.toHaveBeenCalled(); // the cells stay on
    });

    it('[Send to Inbox] opens the inbox batch modal, and resolving it refreshes the parent + closes', async () => {
      vi.mocked(unshelveBooks).mockResolvedValue({
        success: true,
        data: { unshelved: ['b-1'] },
        status: 200,
      });
      const { container, onDataChanged } = renderSidebar(
        multiProps({ selectedContainerUUID: 'c-1', containerSelection: ['c-1', 'c-2'], books: [BOOK_RESTING] })
      );
      await fireEvent.click(batchBtn(container, 'Send to Inbox'));
      await waitFor(() => expect(container.querySelector('.batch-modal')).not.toBeNull());
      const send = [...container.querySelectorAll('.batch-modal button')].find((b) =>
        b.textContent.includes('Send 1 to Inbox')
      );
      await fireEvent.click(send);
      await waitFor(() => expect(unshelveBooks).toHaveBeenCalledWith(['b-1']));
      await waitFor(() => expect(onDataChanged).toHaveBeenCalledTimes(1));
      await waitFor(() => expect(container.querySelector('.batch-modal')).toBeNull());
    });
  });
});
