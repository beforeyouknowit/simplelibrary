import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, fireEvent, waitFor } from '@testing-library/svelte/svelte5';

import EditLEDStripModal from './EditLEDStripModal.svelte';

// The modal is a pure props-driven component (no api.js import), so there is
// nothing to mock — onSave / onCancel are the seams.

function makeMapping(overrides = {}) {
  return {
    mapping_uuid: 'map-1',
    controller_uuid: 'ctrl-1',
    container_uuid: 'container-1',
    pixel_start: 0,
    pixel_end: 9,
    pixel_pitch_mm: 10,
    strip_width_mm: 12,
    strip_height_mm: 3,
    mount_offset_x: 5,
    mount_offset_y: 0,
    position: 'top',
    layout: 'horizontal', // the short form the canvas transformer writes
    ...overrides,
  };
}

const controller = {
  controller_uuid: 'ctrl-1',
  name: 'Living Room WLED',
  pixel_count: 60,
  connected: true,
};

function renderModal(overrides = {}) {
  const onSave = vi.fn().mockResolvedValue(true);
  const onCancel = vi.fn();
  const onDelete = vi.fn().mockResolvedValue(true);
  const result = render(EditLEDStripModal, {
    mapping: makeMapping(),
    controller,
    // The physical footprint the offset anchors convert against (300×200 mm
    // — the same fallbacks the canvas render uses).
    container: { container_uuid: 'container-1', display_label: 'A-1', width: 300, height: 200, depth: 150 },
    open: true,
    onSave,
    onCancel,
    onDelete,
    ...overrides,
  });
  return {
    ...result,
    onSave,
    onCancel,
    onDelete,
    form: () => result.container.querySelector('form'),
    overlay: () => result.container.querySelector('.esm-overlay'),
    modal: () => result.container.querySelector('.esm-modal'),
    confirmOverlay: () => result.container.querySelector('.esm-confirm-overlay'),
  };
}

describe('EditLEDStripModal', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  describe('Rendering', () => {
    it('renders the title with the controller name and a close button', () => {
      const { getByText, container } = renderModal();
      expect(getByText('Edit LED Strip — Living Room WLED')).toBeInTheDocument();
      expect(container.querySelector('.close-btn')).not.toBeNull();
      expect(container.querySelector('[role="dialog"]')).toBeInTheDocument();
    });

    it('renders a plain title when no controller is provided', () => {
      const { getByText } = renderModal({ controller: null });
      expect(getByText('Edit LED Strip')).toBeInTheDocument();
    });

    it('renders nothing when closed', () => {
      const { container } = renderModal({ open: false });
      expect(container.querySelector('.esm-overlay')).toBeNull();
    });

    it('renders nothing when there is no mapping', () => {
      const { container } = renderModal({ mapping: null });
      expect(container.querySelector('.esm-overlay')).toBeNull();
    });

    it('pre-fills every field from the mapping', () => {
      const { getByLabelText, getByText } = renderModal();
      // The info line shows the span (and the controller ceiling)
      expect(getByText('10 pixels')).toBeInTheDocument();
      expect(getByText('of 60 on this controller')).toBeInTheDocument();

      expect(getByLabelText('Pixel Start')).toHaveValue(0);
      expect(getByLabelText('Pixel End')).toHaveValue(9);
      // The pitch is a read-only derivation of the stored pitch (no density
      // to derive from in the fixture).
      expect(getByLabelText('Pixel Pitch (mm)')).toHaveValue(10);
      expect(getByLabelText('Pixel Pitch (mm)').readOnly).toBe(true);
      expect(getByLabelText('Strip Width (mm)')).toHaveValue(12);
      expect(getByLabelText('Strip Thickness (mm)')).toHaveValue(3);
      // No stored length → the field seeds BLANK; the one model's derivation
      // (10 pixels × the 10 mm stored pitch) shows as its placeholder.
      expect(getByLabelText('Strip Length (mm)').value).toBe('');
      expect(getByLabelText('Strip Length (mm)').placeholder).toBe('100.0');
      // The stored top-left (5, 0) is shown edge-anchored: the top edge's X
      // is from the horizontal centre — the strip's docked home is 100mm
      // from the left ((300−100)/2), so the stored 5 reads as −95.
      expect(getByLabelText('Offset X (mm)').value).toBe('-95');
      // A stored zero is rendered as '0' (only a missing value renders '' )
      expect(getByLabelText('Offset Y (mm)')).toHaveValue(0);

      expect(getByLabelText('Position')).toHaveValue('top');
      // The canvas' short form is normalised to the explicit orientation
      expect(getByLabelText('Orientation (pixel direction)')).toHaveValue('horizontal-lefttoright');
    });

    it('offers all four axis-aligned orientations for a custom (floating) position', () => {
      const { getByLabelText } = renderModal({
        mapping: makeMapping({ position: 'custom' }),
      });
      const values = [...getByLabelText('Orientation (pixel direction)').options].map((o) => o.value);
      expect(values).toEqual([
        'horizontal-lefttoright',
        'horizontal-righttoleft',
        'vertical-toptobottom',
        'vertical-bottomtotop',
      ]);
    });

    it('constrains the orientation options to the horizontal family for a top edge', () => {
      const { getByLabelText } = renderModal(); // makeMapping: position 'top'
      const values = [...getByLabelText('Orientation (pixel direction)').options].map((o) => o.value);
      expect(values).toEqual(['horizontal-lefttoright', 'horizontal-righttoleft']);
    });

    it('constrains the orientation options to the vertical family for a left edge', () => {
      const { getByLabelText } = renderModal({
        mapping: makeMapping({ position: 'left', layout: 'vertical' }),
      });
      const values = [...getByLabelText('Orientation (pixel direction)').options].map((o) => o.value);
      expect(values).toEqual(['vertical-toptobottom', 'vertical-bottomtotop']);
    });

    it('normalises the vertical short form to top → bottom (while floating)', () => {
      const { getByLabelText } = renderModal({
        mapping: makeMapping({ layout: 'vertical', position: 'custom' }),
      });
      expect(getByLabelText('Orientation (pixel direction)')).toHaveValue('vertical-toptobottom');
    });

    it('adds an "Other" option for a non-axis-aligned stored layout while floating', () => {
      const { getByLabelText } = renderModal({
        mapping: makeMapping({ layout: 'zigzag', position: 'custom' }),
      });
      const values = [...getByLabelText('Orientation (pixel direction)').options].map((o) => o.value);
      expect(values).toContain('zigzag');
      expect(values).toContain('horizontal-lefttoright');
    });

    it('forces a non-axis-aligned layout axis-aligned on an edge position (no Other option)', async () => {
      const { getByLabelText } = renderModal({
        mapping: makeMapping({ layout: 'zigzag' }), // position 'top'
      });
      const select = getByLabelText('Orientation (pixel direction)');
      const values = [...select.options].map((o) => o.value);
      expect(values).toEqual(['horizontal-lefttoright', 'horizontal-righttoleft']);
      await waitFor(() => {
        expect(select.value).toBe('horizontal-lefttoright');
      });
    });

    it('re-normalises the orientation when the position switches to a perpendicular edge', async () => {
      const { getByLabelText } = renderModal(); // position 'top', layout → horizontal-lefttoright
      const orientation = getByLabelText('Orientation (pixel direction)');

      await fireEvent.change(getByLabelText('Position'), { target: { value: 'left' } });
      await waitFor(() => {
        expect(orientation.value).toBe('vertical-toptobottom'); // forward direction preserved
      });
    });

    it('maps a reversed horizontal orientation to a reversed vertical one on a position switch', async () => {
      const { getByLabelText } = renderModal({
        mapping: makeMapping({ layout: 'horizontal-righttoleft' }), // position 'top'
      });
      const orientation = getByLabelText('Orientation (pixel direction)');

      await fireEvent.change(getByLabelText('Position'), { target: { value: 'right' } });
      await waitFor(() => {
        expect(orientation.value).toBe('vertical-bottomtotop');
      });
    });

    it('opens a legacy mismatched mapping (left edge + horizontal) normalised', async () => {
      const { getByLabelText } = renderModal({
        mapping: makeMapping({ position: 'left', layout: 'horizontal' }),
      });
      const select = getByLabelText('Orientation (pixel direction)');
      await waitFor(() => {
        expect(select.value).toBe('vertical-toptobottom');
      });
    });

    it('persists the position-compatible orientation on save', async () => {
      const { getByLabelText, form, onSave } = renderModal({
        mapping: makeMapping({ position: 'left', layout: 'horizontal' }),
      });
      await waitFor(() => {
        expect(getByLabelText('Orientation (pixel direction)').value).toBe('vertical-toptobottom');
      });
      fireEvent.submit(form());
      await waitFor(() => {
        expect(onSave).toHaveBeenCalledWith(
          expect.objectContaining({ position: 'left', layout: 'vertical-toptobottom' })
        );
      });
    });
  });

  describe('Validation', () => {
    it('rejects a pixel start greater than the end', async () => {
      const { getByLabelText, form, overlay, onSave } = renderModal();
      fireEvent.input(getByLabelText('Pixel Start'), { target: { value: '20' } });
      fireEvent.submit(form());

      expect(onSave).not.toHaveBeenCalled();
      await waitFor(() => {
        expect(overlay()).not.toBeNull();
        expect(overlay().textContent).toContain('Pixel Start must be ≤ Pixel End');
      });
    });

    it('rejects a pixel end at or above the controller pixel count', async () => {
      const { getByLabelText, form, overlay, onSave } = renderModal();
      fireEvent.input(getByLabelText('Pixel End'), { target: { value: '60' } });
      fireEvent.submit(form());

      expect(onSave).not.toHaveBeenCalled();
      await waitFor(() => {
        expect(overlay().textContent).toContain('Pixel End must be below 60');
      });
    });

    it('renders the pitch as a read-only derivation (there is no user input to validate)', () => {
      const { getByLabelText, container } = renderModal();
      const pitch = getByLabelText('Pixel Pitch (mm)');
      expect(pitch.readOnly).toBe(true);
      // The one model explains itself under the field.
      expect(container.querySelector('#esm-pitch-hint')).not.toBeNull();
      expect(container.querySelector('#esm-pitch-hint').textContent).toContain('read-only');
    });

    it('accepts a negative offset (an outboard mounting) and saves the converted value', async () => {
      const { getByLabelText, form, onSave } = renderModal();
      fireEvent.input(getByLabelText('Offset Y (mm)'), { target: { value: '-2' } });
      fireEvent.submit(form());

      await waitFor(() => {
        expect(onSave).toHaveBeenCalledTimes(1);
      });
      const saved = onSave.mock.calls[0][0];
      // The seeded −95 converts back to the stored 5 (the top edge's dock
      // home is 100mm from the left); the −2 stays −2 (0 at the edge, −
      // outside it).
      expect(saved.mount_offset_x).toBe(5);
      expect(saved.mount_offset_y).toBe(-2);
    });

    it('still rejects a negative strip width (only the offsets may be negative)', async () => {
      const { getByLabelText, form, overlay, onSave } = renderModal();
      fireEvent.input(getByLabelText('Strip Width (mm)'), { target: { value: '-3' } });
      fireEvent.submit(form());

      expect(onSave).not.toHaveBeenCalled();
      await waitFor(() => {
        expect(overlay().textContent).toContain('Strip Width must be 0 or more');
      });
    });
  });

  describe('Saving', () => {
    it('calls onSave with the full parsed mapping and closes on success', async () => {
      const mapping = makeMapping();
      const { getByLabelText, form, onSave, overlay } = renderModal({ mapping });

      fireEvent.input(getByLabelText('Pixel End'), { target: { value: '15' } });
      fireEvent.input(getByLabelText('Offset Y (mm)'), { target: { value: '7' } });
      fireEvent.submit(form());

      await waitFor(() => {
        expect(onSave).toHaveBeenCalledTimes(1);
      });
      const saved = onSave.mock.calls[0][0];
      expect(saved).toMatchObject({
        mapping_uuid: 'map-1',
        controller_uuid: 'ctrl-1',
        pixel_start: 0,
        pixel_end: 15,
        pixel_pitch_mm: 10,
        strip_width_mm: 12,
        strip_height_mm: 3,
        // The seeded −95 re-anchors against the new 160mm length (16×10):
        // the dock home is now 70mm from the left, so (70, 7).
        mount_offset_x: -25,
        mount_offset_y: 7,
        position: 'top',
        // The normalised orientation is what gets persisted
        layout: 'horizontal-lefttoright',
      });
      await waitFor(() => {
        expect(overlay()).toBeNull();
      });
    });

    it('keeps stored values for cleared optional fields', async () => {
      const { getByLabelText, form, onSave } = renderModal();
      fireEvent.input(getByLabelText('Strip Thickness (mm)'), { target: { value: '' } });
      fireEvent.input(getByLabelText('Offset Y (mm)'), { target: { value: '' } });
      fireEvent.submit(form());

      await waitFor(() => {
        expect(onSave).toHaveBeenCalledTimes(1);
      });
      const saved = onSave.mock.calls[0][0];
      // 3 / 0 are the stored mapping values (numStr rendered them as '' / '')
      expect(saved.strip_height_mm).toBe(3);
      expect(saved.mount_offset_y).toBe(0);
    });

    it('stays open with an error banner when onSave reports failure', async () => {
      const { form, overlay, onCancel } = renderModal({
        onSave: vi.fn().mockResolvedValue(false),
      });
      fireEvent.submit(form());

      await waitFor(() => {
        expect(overlay().textContent).toContain('the LED strip failed to save');
      });
      expect(overlay()).not.toBeNull();
      expect(onCancel).not.toHaveBeenCalled();
    });

    it('shows the same error banner when onSave throws', async () => {
      const { form, overlay } = renderModal({
        onSave: vi.fn().mockRejectedValue(new Error('network')),
      });
      fireEvent.submit(form());

      await waitFor(() => {
        expect(overlay().textContent).toContain('the LED strip failed to save');
      });
    });
  });

  describe('Offset conversion (edge-anchored view)', () => {
    // The 300×200 container + the fixture strip (10×10mm = 100mm long, 12mm
    // thick) put the dock homes at: top/bottom x = (300−100)/2 = 100, left/
    // right y = (200−100)/2 = 50, flush against their edge.

    it('shows 0/0 for a docked sentinel and for missing keys', () => {
      let view = renderModal({
        mapping: makeMapping({ mount_offset_x: 0, mount_offset_y: 0 }),
      });
      expect(view.getByLabelText('Offset X (mm)').value).toBe('0');
      expect(view.getByLabelText('Offset Y (mm)').value).toBe('0');
      view.unmount();

      view = renderModal({
        mapping: makeMapping({ mount_offset_x: undefined, mount_offset_y: undefined }),
      });
      expect(view.getByLabelText('Offset X (mm)').value).toBe('0');
      expect(view.getByLabelText('Offset Y (mm)').value).toBe('0');
    });

    it('saves the top edge view (X from centre, Y from the edge into the container)', async () => {
      const { getByLabelText, form, onSave } = renderModal();
      fireEvent.input(getByLabelText('Offset X (mm)'), { target: { value: '10' } });
      fireEvent.input(getByLabelText('Offset Y (mm)'), { target: { value: '3' } });
      fireEvent.submit(form());

      await waitFor(() => expect(onSave).toHaveBeenCalledTimes(1));
      const saved = onSave.mock.calls[0][0];
      expect(saved.mount_offset_x).toBe(110); // (300−100)/2 + 10
      expect(saved.mount_offset_y).toBe(3); // 3mm into the container from the top edge
    });

    it('saves the bottom edge with the mirrored Y (positive still into the container)', async () => {
      const { getByLabelText, form, onSave } = renderModal({
        mapping: makeMapping({ position: 'bottom' }),
      });
      fireEvent.input(getByLabelText('Offset X (mm)'), { target: { value: '10' } });
      fireEvent.input(getByLabelText('Offset Y (mm)'), { target: { value: '3' } });
      fireEvent.submit(form());

      await waitFor(() => expect(onSave).toHaveBeenCalledTimes(1));
      const saved = onSave.mock.calls[0][0];
      expect(saved.mount_offset_x).toBe(110);
      expect(saved.mount_offset_y).toBe(185); // (200−12) − 3: 3mm up from the bottom edge
    });

    it('saves the left edge view (X into the container, Y from the vertical centre)', async () => {
      const { getByLabelText, form, onSave } = renderModal({
        mapping: makeMapping({ position: 'left' }),
      });
      fireEvent.input(getByLabelText('Offset X (mm)'), { target: { value: '2' } });
      fireEvent.input(getByLabelText('Offset Y (mm)'), { target: { value: '-4' } });
      fireEvent.submit(form());

      await waitFor(() => expect(onSave).toHaveBeenCalledTimes(1));
      const saved = onSave.mock.calls[0][0];
      expect(saved.mount_offset_x).toBe(2); // 2mm into the container from the left edge
      expect(saved.mount_offset_y).toBe(46); // (200−100)/2 − 4: 4mm above the vertical centre
    });

    it('saves the right edge with the mirrored X (positive into the container)', async () => {
      const { getByLabelText, form, onSave } = renderModal({
        mapping: makeMapping({ position: 'right' }),
      });
      fireEvent.input(getByLabelText('Offset X (mm)'), { target: { value: '2' } });
      fireEvent.input(getByLabelText('Offset Y (mm)'), { target: { value: '4' } });
      fireEvent.submit(form());

      await waitFor(() => expect(onSave).toHaveBeenCalledTimes(1));
      const saved = onSave.mock.calls[0][0];
      expect(saved.mount_offset_x).toBe(286); // (300−12) − 2: 2mm inboard from the right edge
      expect(saved.mount_offset_y).toBe(54); // 50 + 4
    });

    it('round-trips: a stored value of a previously saved top offset re-opens as the entered view', () => {
      // (110, 3) is exactly what the top-edge save above produced.
      const { getByLabelText } = renderModal({
        mapping: makeMapping({ mount_offset_x: 110, mount_offset_y: 3 }),
      });
      expect(getByLabelText('Offset X (mm)').value).toBe('10');
      expect(getByLabelText('Offset Y (mm)').value).toBe('3');
    });

    it('keeps the raw top-left view for a custom (floating) position', async () => {
      const { getByLabelText, form, onSave } = renderModal({
        mapping: makeMapping({ position: 'custom', mount_offset_x: 5, mount_offset_y: 0 }),
      });
      expect(getByLabelText('Offset X (mm)').value).toBe('5');
      expect(getByLabelText('Offset Y (mm)').value).toBe('0');

      fireEvent.input(getByLabelText('Offset X (mm)'), { target: { value: '8' } });
      fireEvent.input(getByLabelText('Offset Y (mm)'), { target: { value: '2' } });
      fireEvent.submit(form());

      await waitFor(() => expect(onSave).toHaveBeenCalledTimes(1));
      const saved = onSave.mock.calls[0][0];
      expect(saved.mount_offset_x).toBe(8);
      expect(saved.mount_offset_y).toBe(2);
    });

    it('re-derives the offsets when the position changes (the anchor moved)', async () => {
      const { getByLabelText } = renderModal(); // top; stored (5, 0) seeded as −95/0
      expect(getByLabelText('Offset X (mm)').value).toBe('-95');

      await fireEvent.change(getByLabelText('Position'), { target: { value: 'left' } });
      // Left edge: the dock home is (0, (200−100)/2) — the stored (5, 0)
      // reads as (5 − 0, 0 − 50).
      await waitFor(() => {
        expect(getByLabelText('Offset X (mm)').value).toBe('5');
      });
      expect(getByLabelText('Offset Y (mm)').value).toBe('-50');
    });

    it('shows the per-edge anchor hint under the offset fields', async () => {
      const { container, getByLabelText } = renderModal();
      const hint = () => container.querySelector('.esm-offset-hint').textContent;
      expect(hint()).toContain('from the top edge');

      await fireEvent.change(getByLabelText('Position'), { target: { value: 'right' } });
      await waitFor(() => expect(hint()).toContain('from the right edge'));
    });
  });

  describe('Strip Length (auto-estimate)', () => {
    it('shows the derived length (range × pitch) as the placeholder when no length is stored', () => {
      // default mapping: 10 pixels × 10mm = 100mm → "100.0" as the
      // placeholder; the field itself stays blank (a blank save re-derives).
      const { getByLabelText } = renderModal();
      const len = getByLabelText('Strip Length (mm)');
      expect(len.value).toBe('');
      expect(len.placeholder).toBe('100.0');
    });

    it('prefers a stored length over a fresh estimate on open', () => {
      const { getByLabelText } = renderModal({
        mapping: makeMapping({ strip_length_mm: 250.5 }),
      });
      expect(getByLabelText('Strip Length (mm)').value).toBe('250.5');
    });

    it('re-derives the placeholder length when the user changes the pixel count', async () => {
      const { getByLabelText } = renderModal();
      const len = getByLabelText('Strip Length (mm)');
      expect(len.placeholder).toBe('100.0');

      // widen the span: 0..19 = 20 pixels × 10mm = 200.0
      fireEvent.input(getByLabelText('Pixel End'), { target: { value: '19' } });
      await waitFor(() => {
        expect(len.placeholder).toBe('200.0');
        expect(len.value).toBe(''); // a blank field stays blank; only the model updates
      });
    });

    it('ignores writes to the read-only pitch (the model owns the pitch)', async () => {
      const { getByLabelText } = renderModal();
      const len = getByLabelText('Strip Length (mm)');
      expect(len.placeholder).toBe('100.0');

      // The pitch input is read-only; a (test-)typed value never feeds the
      // model, so the derived length is untouched.
      fireEvent.input(getByLabelText('Pixel Pitch (mm)'), { target: { value: '5' } });
      await waitFor(() => {
        expect(len.placeholder).toBe('100.0');
      });
    });

    it('keeps a manually-entered length; a count change flexes nothing else', async () => {
      const { getByLabelText } = renderModal();
      const len = getByLabelText('Strip Length (mm)');
      // a manual edit survives (the count change does not touch it)…
      fireEvent.input(len, { target: { value: '77' } });
      await waitFor(() => {
        expect(len.value).toBe('77');
        expect(len.placeholder).toBe(''); // no placeholder while a value is present
      });
      // …and the read-only pitch does NOT follow the length: the one model
      // derives the pitch from the density (or the stored value), never from
      // length ÷ span.
      fireEvent.input(getByLabelText('Pixel End'), { target: { value: '19' } });
      await waitFor(() => {
        expect(len.value).toBe('77');
        expect(getByLabelText('Pixel Pitch (mm)')).toHaveValue(10);
      });
    });

    it('saves the strip length onto the mapping', async () => {
      const { getByLabelText, form, onSave } = renderModal();
      fireEvent.input(getByLabelText('Strip Length (mm)'), { target: { value: '42.5' } });
      fireEvent.submit(form());
      await waitFor(() => {
        expect(onSave).toHaveBeenCalledTimes(1);
      });
      expect(onSave.mock.calls[0][0].strip_length_mm).toBe(42.5);
    });
  });

  describe('Button styling', () => {
    it('renders the Cancel button with the shared action-button modifier', () => {
      const { container } = renderModal();
      const cancel = container.querySelector('.btn-cancel');
      expect(cancel).not.toBeNull();
      expect(cancel.className).toContain('btn-cancel--edit-ledstrip-modal');
    });
  });

  describe('Closing', () => {
    it('cancels when the Cancel button is clicked', async () => {
      const { getByText, onCancel, overlay } = renderModal();
      fireEvent.click(getByText('Cancel'));
      expect(onCancel).toHaveBeenCalledTimes(1);
      await waitFor(() => {
        expect(overlay()).toBeNull();
      });
    });

    it('cancels when the header close (✕) button is clicked', async () => {
      const { getByLabelText, onCancel, overlay } = renderModal();
      fireEvent.click(getByLabelText('Close'));
      expect(onCancel).toHaveBeenCalledTimes(1);
      await waitFor(() => {
        expect(overlay()).toBeNull();
      });
    });

    it('cancels when the overlay background is clicked', async () => {
      const { overlay, onCancel } = renderModal();
      fireEvent.click(overlay());
      expect(onCancel).toHaveBeenCalledTimes(1);
      await waitFor(() => {
        expect(overlay()).toBeNull();
      });
    });

    it('cancels on Escape', async () => {
      const { modal, onCancel, overlay } = renderModal();
      fireEvent.keyDown(modal(), { key: 'Escape' });
      expect(onCancel).toHaveBeenCalledTimes(1);
      await waitFor(() => {
        expect(overlay()).toBeNull();
      });
    });

    it('submits on Enter in a field (the old panel keyboard contract)', async () => {
      const { getByLabelText, onSave } = renderModal();
      fireEvent.keyDown(getByLabelText('Pixel Start'), { key: 'Enter' });
      await waitFor(() => {
        expect(onSave).toHaveBeenCalledTimes(1);
      });
    });

    it('does not double-fire when a save is already in flight', async () => {
      let resolveSave;
      const onSave = vi.fn(
        () =>
          new Promise((resolve) => {
            resolveSave = resolve;
          }),
      );
      const { form } = renderModal({ onSave });
      fireEvent.submit(form());
      await waitFor(() => expect(onSave).toHaveBeenCalledTimes(1));
      fireEvent.submit(form()); // ignored while `saving`
      expect(onSave).toHaveBeenCalledTimes(1);
      resolveSave(true);
    });
  });

  describe('Delete this mapping (double-confirm)', () => {
    it('renders the delete button at the left of the footer', () => {
      const { container } = renderModal();
      const btns = [...container.querySelectorAll('.esm-actions button')];
      expect(btns[0].textContent).toContain('Delete this mapping');
    });

    it('opening then cancelling the confirm never deletes and keeps the modal', async () => {
      const { container, onDelete } = renderModal();
      const del = [...container.querySelectorAll('.esm-actions button')].find((b) => b.textContent.includes('Delete this mapping'));
      fireEvent.click(del);
      await waitFor(() => expect(container.querySelector('.esm-confirm-overlay')).not.toBeNull());
      const cancel = [...container.querySelectorAll('.esm-confirm-dialog button')].find((b) => b.textContent.includes('Cancel'));
      fireEvent.click(cancel);
      await waitFor(() => expect(container.querySelector('.esm-confirm-overlay')).toBeNull());
      expect(onDelete).not.toHaveBeenCalled();
      expect(container.querySelector('.esm-overlay')).not.toBeNull();
    });

    it('confirming calls onDelete with the mapping and closes the modal', async () => {
      const { container, onDelete } = renderModal();
      const del = [...container.querySelectorAll('.esm-actions button')].find((b) => b.textContent.includes('Delete this mapping'));
      fireEvent.click(del);
      const confirm = await waitFor(() => {
        const b = [...container.querySelectorAll('.esm-confirm-dialog button')].find((x) => x.textContent.includes('Yes, delete'));
        expect(b).toBeTruthy();
        return b;
      });
      fireEvent.click(confirm);
      await waitFor(() => {
        expect(onDelete).toHaveBeenCalledWith(expect.objectContaining({ mapping_uuid: 'map-1' }));
        expect(container.querySelector('.esm-overlay')).toBeNull();
      });
    });

    it('cancels the confirm on Escape without deleting', async () => {
      const { container, onDelete } = renderModal();
      const del = [...container.querySelectorAll('.esm-actions button')].find((b) => b.textContent.includes('Delete this mapping'));
      fireEvent.click(del);
      const dialog = await waitFor(() => {
        const d = container.querySelector('.esm-confirm-dialog');
        expect(d).not.toBeNull();
        return d;
      });
      fireEvent.keyDown(dialog, { key: 'Escape' });
      await waitFor(() => expect(container.querySelector('.esm-confirm-overlay')).toBeNull());
      expect(onDelete).not.toHaveBeenCalled();
    });
  });

  describe('Density fields', () => {
    it('pre-fills the density fields from the mapping', async () => {
      const { getByLabelText } = renderModal({
        mapping: makeMapping({ leds_per_m: 60, px_per_m: 20 }),
      });
      await waitFor(() => expect(getByLabelText('LED count per meter (packaging)').value).toBe('60'));
      await waitFor(() => expect(getByLabelText('Pixels per meter (spec)').value).toBe('20'));
    });

    it('shows blank density fields when the mapping has none (unknown = 0)', async () => {
      const { getByLabelText } = renderModal(); // the fixture carries no densities
      await waitFor(() => expect(getByLabelText('LED count per meter (packaging)').value).toBe(''));
      expect(getByLabelText('Pixels per meter (spec)').value).toBe('');
    });

    it('saves the densities the user enters', async () => {
      const { getByLabelText, form, onSave } = renderModal();
      await waitFor(() => expect(getByLabelText('LED count per meter (packaging)')).not.toBeNull());
      fireEvent.input(getByLabelText('LED count per meter (packaging)'), { target: { value: '60' } });
      fireEvent.input(getByLabelText('Pixels per meter (spec)'), { target: { value: '20' } });
      fireEvent.submit(form());
      await waitFor(() => expect(onSave).toHaveBeenCalledTimes(1));
      expect(onSave.mock.calls[0][0]).toMatchObject({ leds_per_m: 60, px_per_m: 20 });
    });

    it('sends 0 for blanked fields (the server keeps the stored density)', async () => {
      const { getByLabelText, form, onSave } = renderModal({
        mapping: makeMapping({ leds_per_m: 60, px_per_m: 20 }),
      });
      await waitFor(() => expect(getByLabelText('LED count per meter (packaging)').value).toBe('60'));
      fireEvent.input(getByLabelText('LED count per meter (packaging)'), { target: { value: '' } });
      fireEvent.input(getByLabelText('Pixels per meter (spec)'), { target: { value: '' } });
      fireEvent.submit(form());
      await waitFor(() => expect(onSave).toHaveBeenCalledTimes(1));
      expect(onSave.mock.calls[0][0]).toMatchObject({ leds_per_m: 0, px_per_m: 0 });
    });

    it('rejects a non-numeric density without saving', async () => {
      const { getByLabelText, form, overlay, onSave } = renderModal();
      await waitFor(() => expect(getByLabelText('LED count per meter (packaging)')).not.toBeNull());
      const input = getByLabelText('LED count per meter (packaging)');
      // jsdom sanitises non-numeric values on type="number"; write around it.
      Object.defineProperty(input, 'value', { configurable: true, writable: true, value: 'abc' });
      fireEvent.input(input);
      fireEvent.submit(form());
      await waitFor(() => expect(overlay().textContent).toContain('LED count per meter must be a number.'));
      expect(onSave).not.toHaveBeenCalled();
    });
  });

  describe('Pitch derivation (the one model)', () => {
    it('derives the pitch from the confirmed density — it beats length ÷ span (D5)', async () => {
      // 280 mm over 40 px reads like a 7 mm pitch, but the confirmed 144 px/m
      // spec density implies 1000 ÷ 144 ≈ 6.94 mm — the density wins (a stale
      // length ÷ span / stored pitch must not contradict the density).
      const { container } = renderModal({
        mapping: makeMapping({ pixel_end: 39, pixel_pitch_mm: 0, strip_length_mm: 280, px_per_m: 144 }),
      });
      await waitFor(() => expect(container.querySelector('#esm-pitch').value).toBe('6.94'));
      await waitFor(() => expect(container.querySelector('#esm-pitch-hint').textContent).toContain('144'));
    });

    it('derives the pitch from the spec density when no density is in the draft yet', async () => {
      // 144 px/m implies a 1000 ÷ 144 ≈ 6.94 mm pitch.
      const { container } = renderModal({
        mapping: makeMapping({ pixel_pitch_mm: 0, px_per_m: 144 }),
      });
      await waitFor(() => expect(container.querySelector('#esm-pitch').value).toBe('6.94'));
    });

    it('falls back to the stored pitch when the draft has no density', async () => {
      const { container } = renderModal({
        mapping: makeMapping({ pixel_end: 39, pixel_pitch_mm: 10, strip_length_mm: 400, px_per_m: 0 }),
      });
      await waitFor(() => expect(container.querySelector('#esm-pitch').value).toBe('10'));
    });

    it('holds the pitch when the user re-measures the length (read-only, no flexing)', async () => {
      const { container, form, onSave } = renderModal({
        mapping: makeMapping({ pixel_end: 39, pixel_pitch_mm: 10, strip_length_mm: 400, px_per_m: 0 }),
      });
      await waitFor(() => expect(container.querySelector('#esm-pitch').value).toBe('10'));
      // The user re-measures the strip: the length takes 280; the pitch does
      // NOT flex — it is a derivation, not an input.
      const len = container.querySelector('#esm-length');
      await fireEvent.input(len, { target: { value: '280' } });
      await waitFor(() => expect(container.querySelector('#esm-pitch').value).toBe('10'));
      fireEvent.submit(form());
      await waitFor(() => expect(onSave).toHaveBeenCalledTimes(1));
      expect(onSave.mock.calls[0][0].strip_length_mm).toBe(280);
      expect(onSave.mock.calls[0][0].pixel_pitch_mm).toBe(10);
    });

    it('the read-only pitch follows a density edit (and the placeholder re-derives)', async () => {
      const { getByLabelText, container } = renderModal();
      expect(container.querySelector('#esm-pitch').value).toBe('10');
      fireEvent.input(getByLabelText('Pixels per meter (spec)'), { target: { value: '144' } });
      await waitFor(() => {
        expect(container.querySelector('#esm-pitch').value).toBe('6.94');
        // 10 px × 6.94 mm ≈ 69.44 mm — the placeholder tracks the model.
        expect(getByLabelText('Strip Length (mm)').placeholder).toBe('69.44');
      });
    });

    it('a blank length save re-derives from range × the derived pitch (D4)', async () => {
      // No stored length; 10 px span × the 10 mm stored pitch = 100 mm.
      const { form, onSave } = renderModal();
      fireEvent.submit(form());
      await waitFor(() => expect(onSave).toHaveBeenCalledTimes(1));
      expect(onSave.mock.calls[0][0].strip_length_mm).toBe(100);
    });

    it('a blank save self-heals a stale stored pitch from the confirmed density (the C-2 case)', async () => {
      // 144 px/m confirmed, a stale 10 mm stored pitch, no stored length:
      // the save carries the derived pitch (6.94) and length (40 × 6.9444).
      const { form, onSave } = renderModal({
        mapping: makeMapping({ pixel_end: 39, pixel_pitch_mm: 10, strip_length_mm: 0, px_per_m: 144 }),
      });
      fireEvent.submit(form());
      await waitFor(() => expect(onSave).toHaveBeenCalledTimes(1));
      expect(onSave.mock.calls[0][0].pixel_pitch_mm).toBe(6.94);
      expect(onSave.mock.calls[0][0].strip_length_mm).toBe(277.78);
    });
  });
});
