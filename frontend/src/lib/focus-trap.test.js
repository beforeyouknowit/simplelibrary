import { describe, it, expect, afterEach } from 'vitest';
import { trapFocus, getFocusableElements } from './focus-trap.js';

// Unit tests for the shared modal focus-trap helper (pure DOM, no Svelte).
// jsdom does not implement native Tab movement, so these tests assert what the
// trap itself controls: which element receives focus and whether the Tab event
// is intercepted (preventDefault).

let host = null;

function setup(html) {
  host = document.createElement('div');
  host.innerHTML = html;
  document.body.appendChild(host);
  return host;
}

function pressTab(shift = false) {
  // Returns false if any handler called preventDefault (i.e. the trap wrapped focus)
  return document.dispatchEvent(
    new KeyboardEvent('keydown', { key: 'Tab', shiftKey: shift, bubbles: true, cancelable: true })
  );
}

afterEach(() => {
  host?.remove();
  host = null;
  document.activeElement?.blur?.();
});

describe('getFocusableElements', () => {
  it('returns focusable controls in DOM order and skips disabled / tabindex="-1" elements', () => {
    const el = setup(`
      <button id="a">A</button>
      <button id="b" disabled>B</button>
      <input id="c" />
      <span id="d" tabindex="-1">D</span>
      <span id="e" tabindex="0">E</span>
      <input id="f" disabled />
      <a id="g" href="#">G</a>
    `);
    const ids = getFocusableElements(el).map((n) => n.id);
    expect(ids).toEqual(['a', 'c', 'e', 'g']);
  });
});

describe('trapFocus — activation', () => {
  it('moves focus to the first focusable element inside the container', () => {
    const el = setup('<div id="c"><button id="x">X</button><button id="y">Y</button></div>');
    trapFocus(document.getElementById('c'));

    expect(document.activeElement.id).toBe('x');
  });
});

describe('trapFocus — Tab wrapping', () => {
  it('wraps Tab from the last element to the first', () => {
    const el = setup('<div id="c"><button id="x">X</button><button id="y">Y</button></div>');
    const c = document.getElementById('c');
    trapFocus(c);

    document.getElementById('y').focus();
    expect(pressTab()).toBe(false); // intercepted
    expect(document.activeElement.id).toBe('x');
  });

  it('wraps Shift+Tab from the first element to the last', () => {
    const el = setup('<div id="c"><button id="x">X</button><button id="y">Y</button></div>');
    const c = document.getElementById('c');
    trapFocus(c);

    document.getElementById('x').focus();
    expect(pressTab(true)).toBe(false); // intercepted
    expect(document.activeElement.id).toBe('y');
  });

  it('does not intercept Tab in the middle of the list (native order applies)', () => {
    const el = setup('<div id="c"><button id="a">A</button><button id="b">B</button><button id="c3">C</button></div>');
    const c = document.getElementById('c');
    trapFocus(c);

    document.getElementById('b').focus();
    expect(pressTab()).toBe(true); // not intercepted
    expect(document.activeElement.id).toBe('b'); // jsdom: native move is a no-op
  });
});

describe('trapFocus — focus escape', () => {
  it('pulls focus back into the container when it escapes', () => {
    const el = setup(`
      <button id="outside">Outside</button>
      <div id="c"><button id="x">X</button><button id="y">Y</button></div>
    `);
    const c = document.getElementById('c');
    trapFocus(c);

    document.getElementById('outside').focus();
    expect(pressTab()).toBe(false); // intercepted
    expect(document.activeElement.id).toBe('x');
  });
});

describe('trapFocus — cleanup', () => {
  it('restores focus to the previously focused element', () => {
    const el = setup(`
      <button id="trigger">Trigger</button>
      <div id="c"><button id="x">X</button></div>
    `);
    const trigger = document.getElementById('trigger');
    trigger.focus();

    const cleanup = trapFocus(document.getElementById('c'));
    expect(document.activeElement.id).toBe('x');

    cleanup();
    expect(document.activeElement.id).toBe('trigger');
  });

  it('does not throw if the previously focused element was removed', () => {
    const el = setup(`
      <button id="trigger">Trigger</button>
      <div id="c"><button id="x">X</button></div>
    `);
    const trigger = document.getElementById('trigger');
    trigger.focus();

    const cleanup = trapFocus(document.getElementById('c'));
    trigger.remove();

    expect(() => cleanup()).not.toThrow();
  });
});

describe('trapFocus — stacked (nested) traps', () => {
  // Mirrors the LED strip edit panel (inner) living inside a modal (outer):
  // the innermost trap whose boundary matches the active element wins.
  it('wraps at the inner panel boundary, not the outer modal boundary', () => {
    const el = setup(`
      <div id="outer">
        <button id="o1">O1</button>
        <div id="inner">
          <input id="i1" />
          <button id="i2">I2</button>
        </div>
        <button id="o2">O2</button>
      </div>
    `);
    const outer = document.getElementById('outer');
    const inner = document.getElementById('inner');

    trapFocus(outer); // focuses o1
    trapFocus(inner); // focuses i1 (innermost wins on activation)
    expect(document.activeElement.id).toBe('i1');

    // Tab at the panel's last element wraps to the panel's first (not o2)
    document.getElementById('i2').focus();
    expect(pressTab()).toBe(false);
    expect(document.activeElement.id).toBe('i1');

    // Shift+Tab at the panel's first element wraps to the panel's last (not o1)
    document.getElementById('i1').focus();
    expect(pressTab(true)).toBe(false);
    expect(document.activeElement.id).toBe('i2');
  });

  it('cleaning up the inner trap leaves the outer trap in charge', () => {
    const el = setup(`
      <div id="outer">
        <button id="o1">O1</button>
        <div id="inner"><input id="i1" /><button id="i2">I2</button></div>
        <button id="o2">O2</button>
      </div>
    `);
    const outer = document.getElementById('outer');
    const inner = document.getElementById('inner');

    trapFocus(outer);
    const innerCleanup = trapFocus(inner);

    innerCleanup();
    expect(document.activeElement).not.toBe(document.getElementById('i1'));

    // Outer boundary wrapping still works
    document.getElementById('o2').focus();
    expect(pressTab()).toBe(false);
    expect(document.activeElement.id).toBe('o1');
  });
});
