// Canvas store: centralized Konva canvas state and operations for the Shelves page
import Konva from 'konva';
import { wheelZoomFactor } from './wheel-zoom.js';

export function createCanvasStore() {
  let stage = null;
  let layer = null;
  let transformer = null;

  // Reactive-like state — callers pass callbacks to observe changes
  const listeners = [];

  function notify() {
    for (const fn of listeners) fn();
  }

  return {
    get stage() { return stage; },
    get layer() { return layer; },
    get transformer() { return transformer; },

    subscribe(fn) {
      listeners.push(fn);
      return () => { listeners.splice(listeners.indexOf(fn), 1); };
    },

    init(stageEl) {
      if (!stageEl || stage) return;

      stage = new Konva.Stage({
        container: stageEl,
        width: stageEl.clientWidth,
        height: stageEl.clientHeight,
      });

      layer = new Konva.Layer();
      stage.add(layer);

      // Transformer for resizing shapes — created but NOT added to any container yet.
      transformer = new Konva.Transformer({
        enabledAnchors: ['top-left', 'top-right', 'bottom-left', 'bottom-right'],
        anchorSize: 10,
        borderStroke: '#4a90d9',
        borderStrokeWidth: 2,
        anchorStroke: '#4a90d9',
        anchorFill: '#fff',
      });
      transformer.visible(false);

      // Deselect when clicking on empty canvas background
      stage.on('mousedown touchstart', (e) => {
        if (e.target === stage || e.target.getClassName() === 'Stage') {
          transformer.nodes([]);
          transformer.visible(false);
        }
      });

      // Enable drag-based panning on the stage background
      stage.draggable(true);

      // Zoom with scroll wheel, centred on the pointer. Granularity is
      // PROPORTIONAL to the scroll amount (wheel-zoom.js): one notch streams
      // a burst of wheel events, so the old fixed 3%-per-event jumped the
      // camera past the intended target.
      stage.on('wheel', (e) => {
        e.evt.preventDefault();

        const zoomFactor = wheelZoomFactor(e.evt, stage.height());
        const oldScale = stage.scaleX();
        let newScale = e.evt.deltaY > 0 ? oldScale / zoomFactor : oldScale * zoomFactor;
        newScale = Math.max(0.05, Math.min(10, newScale));

        const pointerPos = stage.getPointerPosition();
        if (!pointerPos) return;

        // Calculate the point in world coordinates under the pointer (before zoom)
        const worldX = (pointerPos.x - stage.x()) / oldScale;
        const worldY = (pointerPos.y - stage.y()) / oldScale;

        // Apply new scale and adjust position so the world point stays under the pointer
        stage.scale({ x: newScale, y: newScale });
        stage.position({
          x: pointerPos.x - worldX * newScale,
          y: pointerPos.y - worldY * newScale,
        });

        notify(); // trigger UI updates (zoom percentage display)
      });

      notify();
    },

    destroy() {
      if (stage) {
        try { stage.destroy(); } catch { /* already destroyed */ }
        stage = null;
      }
      layer = null;
      transformer = null;
    },

    resize(stageEl) {
      if (stage && stageEl) {
        stage.width(stageEl.clientWidth);
        stage.height(stageEl.clientHeight);
      }
    },

    // Get current scale from the stage
    getCurrentScale() {
      if (!stage) return 1;
      return stage.scaleX();
    },

    // Reset view: center and scale to fit the shelf at 80% of viewport
    resetView(shelfWidthMM, shelfHeightMM) {
      if (!stage) return;
      const stageW = stage.width();
      const stageH = stage.height();
      const padding = 60;
      const availW = stageW - padding * 2;
      const availH = stageH - padding * 2;
      const fitScale = Math.min(availW / shelfWidthMM, availH / shelfHeightMM);
      const targetScale = fitScale * 0.8;

      stage.scale({ x: targetScale, y: targetScale });
      const centerX = (stageW - shelfWidthMM * targetScale) / 2;
      const centerY = (stageH - shelfHeightMM * targetScale) / 2;
      stage.position({ x: centerX, y: centerY });

      notify();
    },

    // Zoom in/out centered on viewport center
    zoom(factor) {
      if (!stage) return;
      const oldScale = stage.scaleX();
      const ns = Math.max(0.05, Math.min(10, oldScale * factor));
      const stageW = stage.width();
      const stageH = stage.height();
      const center = { x: stageW / 2, y: stageH / 2 };
      const worldX = (center.x - stage.x()) / oldScale;
      const worldY = (center.y - stage.y()) / oldScale;
      stage.scale({ x: ns, y: ns });
      stage.position({
        x: center.x - worldX * ns,
        y: center.y - worldY * ns,
      });
      notify();
    },

    // Clear all shapes from the layer (keeps transformer reference)
    clearLayer() {
      if (!layer) return;
      const children = layer.children.slice();
      for (const child of children) {
        child.destroy();
      }
    },

    // Re-add transformer to layer (after clearing)
    resetTransformer() {
      if (!layer || !transformer) return;
      layer.add(transformer);
      transformer.nodes([]);
      transformer.visible(false);
    },

    // Add a shape to the layer
    addShape(shape) {
      if (layer) layer.add(shape);
    },

    // Batch draw the layer
    batchDraw() {
      if (layer) layer.batchDraw();
    },

    // Select a shape for transformation
    selectShape(shape) {
      if (!transformer || !shape) return;
      transformer.nodes([shape]);
      transformer.visible(true);
    },

    // Deselect all shapes
    deselectAll() {
      if (!transformer) return;
      transformer.nodes([]);
      transformer.visible(false);
    },

    // Disable/enable stage dragging (used during container drag)
    setStageDraggable(enabled) {
      if (stage) stage.draggable(enabled);
    },

    // Check if canvas is ready
    isReady() {
      return !!(stage && layer && transformer);
    },
  };
}
