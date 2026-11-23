// Shared keyboard focus-trap helper for modal surfaces.
//
// Usage (Svelte 5):
//   import { trapFocus } from '../lib/focus-trap.js';
//
//   let dialogEl = $state(null);
//   $effect(() => {
//     const el = dialogEl;
//     if (open && el) return trapFocus(el); // returned fn runs as cleanup
//   });
//
// Behaviour:
//   - On activation: focus moves to the first focusable element inside the
//     container (or the container itself if it has tabindex="-1").
//   - While active: Tab / Shift+Tab wrap at the container's boundaries and
//     are pulled back in if focus ever escapes (e.g. the focused element was
//     removed from the DOM).
//   - On cleanup: focus is restored to whatever element had focus before
//     activation (if it is still in the document).
//
// Multiple traps can be stacked (e.g. the LED strip edit panel inside the
// container modal): each trap only wraps focus when the active element is at
// *its own* boundary or outside its container, so the innermost trap with a
// matching boundary wins without the outer trap interfering.
//
// Note: Konva canvases are intentionally out of scope — only real DOM
// controls are traversed.

const FOCUSABLE_SELECTOR = [
  'a[href]',
  'button:not([disabled])',
  'input:not([disabled])',
  'select:not([disabled])',
  'textarea:not([disabled])',
  '[tabindex]:not([tabindex="-1"])',
].join(', ');

/** All keyboard-focusable elements inside `container`, in DOM order. */
export function getFocusableElements(container) {
  return [...container.querySelectorAll(FOCUSABLE_SELECTOR)];
}

/**
 * Trap keyboard focus inside `container`.
 *
 * @param {HTMLElement} container - The dialog/panel element to trap within.
 * @param {{ restoreFocus?: boolean }} [options]
 * @returns {() => void} cleanup — remove listeners and restore previous focus.
 */
export function trapFocus(container, { restoreFocus = true } = {}) {
  if (!container) return () => {};

  const previouslyFocused =
    document.activeElement && document.activeElement !== document.body
      ? document.activeElement
      : null;

  // Move focus into the container on activation.
  const initial = getFocusableElements(container)[0] ?? (container.tabIndex >= 0 ? container : null);
  initial?.focus();

  function handleKeydown(e) {
    if (e.key !== 'Tab') return;

    // Self-disable if the container was removed without a cleanup call.
    if (!document.contains(container)) {
      cleanup();
      return;
    }

    const focusable = getFocusableElements(container);
    const active = document.activeElement;

    // Focus escaped the container (e.g. element was removed) — pull it back.
    if (!focusable.length || !container.contains(active)) {
      e.preventDefault();
      (focusable[0] ?? (container.tabIndex >= 0 ? container : null))?.focus();
      return;
    }

    const first = focusable[0];
    const last = focusable[focusable.length - 1];

    if (e.shiftKey && active === first) {
      e.preventDefault();
      last.focus();
    } else if (!e.shiftKey && active === last) {
      e.preventDefault();
      first.focus();
    }
  }

  document.addEventListener('keydown', handleKeydown, true);

  let disposed = false;
  function cleanup() {
    if (disposed) return;
    disposed = true;
    document.removeEventListener('keydown', handleKeydown, true);
    if (restoreFocus && previouslyFocused && document.contains(previouslyFocused)) {
      previouslyFocused.focus();
    }
  }

  return cleanup;
}
