import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, fireEvent, waitFor } from '@testing-library/svelte/svelte5';

// Full-replacement mock of the API module: every function the component
// imports must be listed.
vi.mock('../lib/api.js', () => ({
  identifyWLEDController: vi.fn(),
  stopIdentifyLEDController: vi.fn(),
}));

import { identifyWLEDController, stopIdentifyLEDController } from '../lib/api.js';
import WLEDIdentifyButton from './WLEDIdentifyButton.svelte';
import { DEV_WLED_CONTROLLER_URL } from '../lib/test-fixtures.js';

// A hue that never lands within 60° of the previous one (0.99 → hue 357),
// so the min-separation loop in nextHue() terminates deterministically.
const HUE_RANDOM = 0.99; // → floor(0.99 * 360) = 357

describe('WLEDIdentifyButton', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    identifyWLEDController.mockResolvedValue({ success: true, status: 200, data: { duration: 15 } });
    stopIdentifyLEDController.mockResolvedValue({ success: true, status: 200, data: { stopped: true } });
    vi.spyOn(Math, 'random').mockReturnValue(HUE_RANDOM);
  });

  function renderButton(props = {}) {
    return render(WLEDIdentifyButton, {
      label: 'Identify',
      ...props,
    });
  }

  it('renders its label idle', () => {
    const { getByRole } = renderButton();
    expect(getByRole('button').textContent.trim()).toBe('Identify');
  });

  it('sends the adopted controller by uuid with the hue payload (no palette fields)', async () => {
    const { getByRole } = renderButton({ controllerUuid: 'ctrl-77', output: 1 });
    await fireEvent.click(getByRole('button'));
    await waitFor(() => {
      expect(identifyWLEDController).toHaveBeenCalledTimes(1);
    });
    const call = identifyWLEDController.mock.calls[0][0];
    expect(call).toMatchObject({
      controller_uuid: 'ctrl-77',
      output: 1,
      duration_secs: 15,
    });
    // No range given: the pixel fields must be ABSENT (whole-output run).
    // The server rejects 0 — only absence means "whole output".
    expect(call).not.toHaveProperty('pixel_start');
    expect(call).not.toHaveProperty('pixel_end');
    // The identify hue: a 0xRRGGBB int the swatch echoes.
    expect(call.c1).toBeGreaterThan(0);
    expect(call.c1).toBeLessThanOrEqual(0xffffff);
    // The old two-band palette payload is gone (the vendor build drops it).
    expect(call).not.toHaveProperty('c2');
    expect(call).not.toHaveProperty('palette');
    expect(call).not.toHaveProperty('effect');
  });

  it('targets a pre-adopt box by address when no uuid is given', async () => {
    const { getByRole } = renderButton({ lanUrl: DEV_WLED_CONTROLLER_URL, output: -1 });
    await fireEvent.click(getByRole('button'));
    await waitFor(() => {
      expect(identifyWLEDController).toHaveBeenCalledWith(
        expect.objectContaining({ lan_url: DEV_WLED_CONTROLLER_URL, output: -1 }),
      );
    });
    const call = identifyWLEDController.mock.calls[0][0];
    expect(call).not.toHaveProperty('controller_uuid');
  });

  it('counts the run down (from the echoed duration) and returns to the label', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
    try {
      identifyWLEDController.mockResolvedValue({ success: true, status: 200, data: { duration: 2 } });
      const { getByRole } = renderButton();
      await vi.advanceTimersByTimeAsync(0);

      await fireEvent.click(getByRole('button'));
      await vi.advanceTimersByTimeAsync(0);
      expect(getByRole('button').textContent.trim()).toBe('Identifying… 2s');

      await vi.advanceTimersByTimeAsync(1000);
      expect(getByRole('button').textContent.trim()).toBe('Identifying… 1s');

      await vi.advanceTimersByTimeAsync(1100);
      expect(getByRole('button').textContent.trim()).toBe('Identify');
    } finally {
      vi.useRealTimers();
    }
  });

  it('tells its parent when a run starts and ends', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
    try {
      identifyWLEDController.mockResolvedValue({ success: true, status: 200, data: { duration: 1 } });
      const onRunningChange = vi.fn();
      const { getByRole } = renderButton({ onRunningChange });
      await vi.advanceTimersByTimeAsync(0);

      await fireEvent.click(getByRole('button'));
      await vi.advanceTimersByTimeAsync(0);
      expect(onRunningChange).toHaveBeenLastCalledWith(true);

      await vi.advanceTimersByTimeAsync(2100);
      expect(onRunningChange).toHaveBeenLastCalledWith(false);
    } finally {
      vi.useRealTimers();
    }
  });

  it('shows the backend error text when the run fails to start', async () => {
    identifyWLEDController.mockResolvedValueOnce({
      success: false,
      status: 502,
      error: `cannot reach the controller at ${DEV_WLED_CONTROLLER_URL}`,
    });
    const { container, getByRole } = renderButton({
      lanUrl: DEV_WLED_CONTROLLER_URL,
      errorClass: 'wcm-identify-error',
    });
    await fireEvent.click(getByRole('button'));
    await waitFor(() => {
      expect(container.querySelector('.wcm-identify-error')?.textContent).toContain(
        'cannot reach the controller',
      );
    });
  });

  it('honours the disabled prop (no request)', async () => {
    const { getByRole } = renderButton({ disabled: true });
    await fireEvent.click(getByRole('button'));
    await new Promise((r) => setTimeout(r, 5));
    expect(identifyWLEDController).not.toHaveBeenCalled();
  });

  it('re-pressing while a run plays STOPS it (toggle, not supersede)', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
    try {
      const { getByRole } = renderButton({ controllerUuid: 'ctrl-77', output: 1 });
      await vi.advanceTimersByTimeAsync(0);

      await fireEvent.click(getByRole('button'));
      await vi.advanceTimersByTimeAsync(0);
      expect(getByRole('button').textContent).toContain('Identifying…');

      // The 100 ms double-click debounce is wall-clock: advance past it.
      await vi.advanceTimersByTimeAsync(200);
      await fireEvent.click(getByRole('button'));
      await vi.advanceTimersByTimeAsync(0);

      // A stop request — never a second identify run.
      expect(stopIdentifyLEDController).toHaveBeenCalledWith(
        expect.objectContaining({ controller_uuid: 'ctrl-77', output: 1 }),
      );
      expect(identifyWLEDController).toHaveBeenCalledTimes(1);
      expect(getByRole('button').textContent.trim()).toBe('Identify');
    } finally {
      vi.useRealTimers();
    }
  });

  it('stops a held (countless) run on re-press', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
    try {
      const { getByRole } = renderButton({ controllerUuid: 'ctrl-1', countless: true });
      await vi.advanceTimersByTimeAsync(0);
      await fireEvent.click(getByRole('button'));
      await vi.advanceTimersByTimeAsync(0);
      expect(getByRole('button').textContent.trim()).toBe('Identifying…');

      await vi.advanceTimersByTimeAsync(200);
      await fireEvent.click(getByRole('button'));
      await vi.advanceTimersByTimeAsync(0);
      expect(stopIdentifyLEDController).toHaveBeenCalledTimes(1);
      expect(identifyWLEDController).toHaveBeenCalledTimes(1);
      expect(getByRole('button').textContent.trim()).toBe('Identify');
    } finally {
      vi.useRealTimers();
    }
  });

  it('picks a hue at least 60° from the previous run (across stop/start)', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
    try {
      // A random sequence that forces the separation loop: run 1 lands on
      // hue ~119 (green); run 2 first draws two near-neighbours (rejected —
      // <60° away) and then one far away.
      const random = vi.spyOn(Math, 'random');
      random
        .mockReturnValueOnce(0.3333) // 119 → accepted (first press, no baseline)
        .mockReturnValueOnce(0.34) // 122 → rejected (3° away)
        .mockReturnValueOnce(0.35) // 126 → rejected (7° away)
        .mockReturnValueOnce(0.85); // 306 → accepted (173° away)

      const { getByRole } = renderButton();
      await vi.advanceTimersByTimeAsync(0);
      await fireEvent.click(getByRole('button'));
      await vi.advanceTimersByTimeAsync(0);

      await vi.advanceTimersByTimeAsync(200); // past the debounce
      await fireEvent.click(getByRole('button')); // stop
      await vi.advanceTimersByTimeAsync(200);
      await fireEvent.click(getByRole('button')); // fresh run, new hue
      await vi.advanceTimersByTimeAsync(0);
      expect(identifyWLEDController).toHaveBeenCalledTimes(2);

      const [first, second] = identifyWLEDController.mock.calls.map((c) => c[0]);
      const hueOf = (int) => {
        // 0xRRGGBB → hue (the inverse of the module's HSB→int), for the
        // angular-separation assertion.
        const r = (int >> 16) / 255;
        const g = ((int >> 8) & 0xff) / 255;
        const b = (int & 0xff) / 255;
        const max = Math.max(r, g, b);
        const min = Math.min(r, g, b);
        const d = max - min;
        if (d === 0) return 0;
        let h;
        if (max === r) h = 60 * (((g - b) / d) % 6);
        else if (max === g) h = 60 * ((b - r) / d + 2);
        else h = 60 * ((r - g) / d + 4);
        return (h + 360) % 360;
      };
      const a = hueOf(first.c1);
      const z = hueOf(second.c1);
      const dist = Math.min(Math.abs(a - z) % 360, 180);
      expect(dist).toBeGreaterThanOrEqual(60);
    } finally {
      vi.useRealTimers();
    }
  });

  it('stops the run via the identify-stop endpoint on unmount (uuid targets)', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
    try {
      const { getByRole, unmount } = renderButton({ controllerUuid: 'ctrl-77', output: 2 });
      await vi.advanceTimersByTimeAsync(0);
      await fireEvent.click(getByRole('button'));
      await vi.advanceTimersByTimeAsync(0);
      expect(getByRole('button').textContent).toContain('Identifying…');

      unmount();
      expect(stopIdentifyLEDController).toHaveBeenCalledWith(
        expect.objectContaining({ controller_uuid: 'ctrl-77', output: 2 }),
      );
    } finally {
      vi.useRealTimers();
    }
  });

  it('also stops address-only (pre-adopt) runs on unmount', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
    try {
      const { getByRole, unmount } = renderButton({ lanUrl: DEV_WLED_CONTROLLER_URL });
      await vi.advanceTimersByTimeAsync(0);
      await fireEvent.click(getByRole('button'));
      await vi.advanceTimersByTimeAsync(0);
      unmount();
      expect(stopIdentifyLEDController).toHaveBeenCalledWith(
        expect.objectContaining({ lan_url: DEV_WLED_CONTROLLER_URL, output: -1 }),
      );
    } finally {
      vi.useRealTimers();
    }
  });

  it('sends duration 0 (hold) in countless mode, shows no countdown, and never auto-stops', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
    try {
      identifyWLEDController.mockResolvedValue({ success: true, status: 200, data: { duration: 0, hold: true } });
      const { getByRole } = renderButton({ countless: true, controllerUuid: 'ctrl-1' });
      await vi.advanceTimersByTimeAsync(0);

      await fireEvent.click(getByRole('button'));
      await vi.advanceTimersByTimeAsync(0);

      // The request is a hold (no auto-fade), and the display has no
      // seconds countdown.
      expect(identifyWLEDController).toHaveBeenCalledWith(
        expect.objectContaining({ duration_secs: 0 }),
      );
      expect(getByRole('button').textContent.trim()).toBe('Identifying…');

      // Far beyond any old 15 s / 30 min auto-stop: a held run persists.
      await vi.advanceTimersByTimeAsync(30 * 60 * 1000);
      expect(getByRole('button').textContent.trim()).toBe('Identifying…');
    } finally {
      vi.useRealTimers();
    }
  });

  it('re-fires a held run on a committed range change (same hue, new range, debounced)', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
    try {
      identifyWLEDController.mockResolvedValue({ success: true, status: 200, data: { duration: 0, hold: true } });
      const { getByRole, rerender } = renderButton({
        controllerUuid: 'ctrl-1',
        output: 0,
        countless: true,
        pixelStart: 10,
        pixelEnd: 20,
      });
      await vi.advanceTimersByTimeAsync(0);

      await fireEvent.click(getByRole('button'));
      await vi.advanceTimersByTimeAsync(0);
      expect(identifyWLEDController).toHaveBeenCalledTimes(1);
      const first = identifyWLEDController.mock.calls[0][0];
      expect(first).toMatchObject({ pixel_start: 10, pixel_end: 20, duration_secs: 0 });

      // A committed range change while the run holds: the re-fire lands
      // after the debounce, with the SAME hue and the new range.
      await rerender({ pixelStart: 30, pixelEnd: 60 });
      await vi.advanceTimersByTimeAsync(300);
      await vi.advanceTimersByTimeAsync(0);
      expect(identifyWLEDController).toHaveBeenCalledTimes(2);
      const second = identifyWLEDController.mock.calls[1][0];
      expect(second).toMatchObject({ pixel_start: 30, pixel_end: 60, duration_secs: 0 });
      expect(second.c1).toBe(first.c1); // same hue — the swatch still matches
    } finally {
      vi.useRealTimers();
    }
  });

  it('autoStarts once on mount when a target is available (no press needed)', async () => {
    const { getByRole } = renderButton({
      autoStart: true,
      countless: true,
      controllerUuid: 'ctrl-1',
      output: 0,
      pixelStart: 1,
      pixelEnd: 40,
    });
    // No click: the run fires on the first effect tick, over the live range.
    // The button-state assertion sits INSIDE the waitFor (it only becomes
    // true once the mocked response resolves — the call alone lands first).
    await waitFor(() => {
      expect(identifyWLEDController).toHaveBeenCalledTimes(1);
      expect(getByRole('button').textContent).toContain('Identifying…');
    });
    expect(identifyWLEDController.mock.calls[0][0]).toMatchObject({
      controller_uuid: 'ctrl-1',
      output: 0,
      duration_secs: 0, // a held run — no countdown
      pixel_start: 1,
      pixel_end: 40,
    });
  });

  it('does not auto-start without a target (no uuid, no address)', async () => {
    renderButton({ autoStart: true });
    await new Promise((r) => setTimeout(r, 10));
    expect(identifyWLEDController).not.toHaveBeenCalled();
  });

  it('does not auto-start while disabled', async () => {
    renderButton({ autoStart: true, controllerUuid: 'ctrl-1', disabled: true });
    await new Promise((r) => setTimeout(r, 10));
    expect(identifyWLEDController).not.toHaveBeenCalled();
  });

  it('respects a manual stop after an auto-start (no nagging re-fire)', async () => {
    const { getByRole, rerender } = renderButton({
      autoStart: true,
      countless: true,
      controllerUuid: 'ctrl-1',
      output: 0,
      pixelStart: 1,
      pixelEnd: 10,
    });
    await waitFor(() => {
      expect(identifyWLEDController).toHaveBeenCalledTimes(1);
    });

    // Manual stop (the re-press toggle) — the button returns to idle…
    await fireEvent.click(getByRole('button'));
    await waitFor(() => {
      expect(stopIdentifyLEDController).toHaveBeenCalledTimes(1);
      expect(getByRole('button').textContent.trim()).toBe('Identify');
    });
    // …and a subsequent committed range change must NOT re-fire: the run is
    // off (the range-change re-fire only applies while a run holds).
    await rerender({ pixelStart: 5, pixelEnd: 20 });
    await new Promise((r) => setTimeout(r, 400)); // past the 300 ms re-arm debounce
    expect(identifyWLEDController).toHaveBeenCalledTimes(1);
  });

  it('holds a held run through a crossed / out-of-space range change (no re-fire on a mid-edit partial)', async () => {
    identifyWLEDController.mockResolvedValue({ success: true, status: 200, data: { duration: 0, hold: true } });
    const { getByRole, rerender } = renderButton({
      controllerUuid: 'ctrl-1',
      output: 0,
      countless: true,
      maxPixels: 400,
      pixelStart: 10,
      pixelEnd: 20,
    });
    await fireEvent.click(getByRole('button'));
    await waitFor(() => expect(identifyWLEDController).toHaveBeenCalledTimes(1));

    // A typed partial (crossed, and out of the output's space): the re-arm
    // window passes, but the run must keep playing the last valid range —
    // the device is never armed with the partial.
    await rerender({ pixelStart: 41, pixelEnd: 6, maxPixels: 400 });
    await new Promise((r) => setTimeout(r, 400));
    expect(identifyWLEDController).toHaveBeenCalledTimes(1);
    expect(getByRole('button').textContent).toContain('Identifying…');
    expect(getByRole('button').closest('label, div')?.querySelector('.wled-identify-error')).toBeNull();

    // The host's fit lands (the partial corrected): the run re-fires on the
    // corrected range.
    await rerender({ pixelStart: 6, pixelEnd: 6, maxPixels: 400 });
    await waitFor(() => expect(identifyWLEDController).toHaveBeenCalledTimes(2));
    expect(identifyWLEDController.mock.calls[1][0]).toMatchObject({
      pixel_start: 6,
      pixel_end: 6,
    });
  });

  it('autoStart with an invalid range does not arm the device (a local error instead)', async () => {
    const { container, getByRole } = renderButton({
      autoStart: true,
      countless: true,
      controllerUuid: 'ctrl-1',
      output: 0,
      maxPixels: 400,
      pixelStart: 41,
      pixelEnd: 6,
    });
    await new Promise((r) => setTimeout(r, 50));
    expect(identifyWLEDController).not.toHaveBeenCalled();
    expect(getByRole('button').textContent.trim()).toBe('Identify');
    expect(container.querySelector('.wled-identify-error')?.textContent).toContain('not valid');
  });
});
