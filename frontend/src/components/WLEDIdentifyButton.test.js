import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, fireEvent, waitFor } from '@testing-library/svelte/svelte5';

// Full-replacement mock of the API module: every function the component (or
// anything it imports) uses must be listed.
vi.mock('../lib/api.js', () => ({
  identifyWLEDController: vi.fn(),
  stopAllAnimations: vi.fn(),
}));

import { identifyWLEDController, stopAllAnimations } from '../lib/api.js';
import WLEDIdentifyButton from './WLEDIdentifyButton.svelte';

// A hue that never lands within 60° of the previous one (0.99 → hue 357),
// so the min-separation loop in nextHue() terminates deterministically.
const HUE_RANDOM = 0.99; // → floor(0.99 * 360) = 357

describe('WLEDIdentifyButton', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    identifyWLEDController.mockResolvedValue({ success: true, status: 200, data: { duration: 15 } });
    stopAllAnimations.mockResolvedValue({ success: true });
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

  it('sends the adopted controller by uuid with the two-band palette payload', async () => {
    const { getByRole } = renderButton({ controllerUuid: 'ctrl-77', output: 1 });
    await fireEvent.click(getByRole('button'));
    await waitFor(() => {
      expect(identifyWLEDController).toHaveBeenCalledTimes(1);
    });
    const call = identifyWLEDController.mock.calls[0][0];
    expect(call).toMatchObject({
      controller_uuid: 'ctrl-77',
      output: 1,
      effect: 'Rainbow',
      palette: 2,
      duration_secs: 15,
    });
    // The two-brightness band: both colours are 0xRRGGBB ints, c2 the
    // darker of the two.
    expect(call.c1).toBeGreaterThan(0);
    expect(call.c2).toBeGreaterThan(0);
    expect(call.c1).toBeLessThanOrEqual(0xffffff);
    expect(call.c2).toBeLessThan(call.c1);
  });

  it('targets a pre-adopt box by address when no uuid is given', async () => {
    const { getByRole } = renderButton({ lanUrl: 'http://<DEV_CONTROLLER_IP>', output: -1 });
    await fireEvent.click(getByRole('button'));
    await waitFor(() => {
      expect(identifyWLEDController).toHaveBeenCalledWith(
        expect.objectContaining({ lan_url: 'http://<DEV_CONTROLLER_IP>', output: -1 }),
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
      error: 'cannot reach the controller at http://<DEV_CONTROLLER_IP>',
    });
    const { container, getByRole } = renderButton({
      lanUrl: 'http://<DEV_CONTROLLER_IP>',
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

  it('picks a hue at least 60° from the previous press (the strip must read differently)', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
    try {
      // A random sequence that forces the separation loop: press 1 lands on
      // hue ~119 (green); press 2 first draws two near-neighbours (rejected
      // — <60° away) and then one far away.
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
      expect(identifyWLEDController).toHaveBeenCalledTimes(1);

      // The 100 ms double-click debounce is wall-clock: advance past it
      // before the re-press (re-press-while-running is the sanctioned path).
      await vi.advanceTimersByTimeAsync(200);
      await fireEvent.click(getByRole('button'));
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

  it('stops the animation on unmount while a run is in flight (uuid targets only)', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
    try {
      const { getByRole, unmount } = renderButton({ controllerUuid: 'ctrl-77' });
      await vi.advanceTimersByTimeAsync(0);
      await fireEvent.click(getByRole('button'));
      await vi.advanceTimersByTimeAsync(0);
      expect(getByRole('button').textContent).toContain('Identifying…');

      unmount();
      expect(stopAllAnimations).toHaveBeenCalledWith('ctrl-77');
    } finally {
      vi.useRealTimers();
    }
  });

  it('does not attempt a manager stop for address-only (pre-adopt) runs', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
    try {
      const { getByRole, unmount } = renderButton({ lanUrl: 'http://<DEV_CONTROLLER_IP>' });
      await vi.advanceTimersByTimeAsync(0);
      await fireEvent.click(getByRole('button'));
      await vi.advanceTimersByTimeAsync(0);
      unmount();
      expect(stopAllAnimations).not.toHaveBeenCalled();
    } finally {
      vi.useRealTimers();
    }
  });

  it('with countless=true, shows "Identifying…" with no seconds countdown', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
    try {
      identifyWLEDController.mockResolvedValue({ success: true, status: 200, data: { duration: 1800 } });
      const { getByRole } = renderButton({ countless: true, durationSecs: 1800, controllerUuid: 'ctrl-1' });
      await vi.advanceTimersByTimeAsync(0);

      await fireEvent.click(getByRole('button'));
      await vi.advanceTimersByTimeAsync(0);
      // No seconds countdown — just the ellipsis.
      expect(getByRole('button').textContent.trim()).toBe('Identifying…');

      // After the backstop duration elapses, it returns to the label.
      await vi.advanceTimersByTimeAsync(1800 * 1000);
      expect(getByRole('button').textContent.trim()).toBe('Identify');
    } finally {
      vi.useRealTimers();
    }
  });
});
