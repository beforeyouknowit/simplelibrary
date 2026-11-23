import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, fireEvent } from '@testing-library/svelte/svelte5';
import SidebarButton from './SidebarButton.svelte';

// SidebarButton reads window.matchMedia for the mobile icon size; jsdom
// doesn't implement it (same pattern as Books.test.js).
function mockMatchMedia(matches = false) {
  return {
    matches,
    media: '',
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
    onchange: null,
    dispatchEvent: vi.fn(),
  };
}

describe('SidebarButton', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    window.matchMedia = vi.fn(() => mockMatchMedia(false));
  });
  it('renders button with label and icon', () => {
    const handleClick = vi.fn();
    const { getByText } = render(SidebarButton, {
      label: 'Dashboard',
      iconName: 'dashboard',
      active: false,
      collapsed: false,
      gradientTop: '#bf00bf',
      gradientBottom: '#550080',
      onClick: handleClick,
    });

    expect(getByText('Dashboard')).toBeInTheDocument();
  });

  it('renders empty label text when not collapsed', () => {
    const handleClick = vi.fn();
    const { container } = render(SidebarButton, {
      label: '',
      iconName: 'dashboard',
      active: false,
      collapsed: false,
      onClick: handleClick,
    });

    // When not collapsed, the label span is rendered (even if empty)
    expect(container.querySelector('.btn-label')).toBeInTheDocument();
  });

  it('hides label text when collapsed', () => {
    const handleClick = vi.fn();
    const { container, queryByText } = render(SidebarButton, {
      label: 'Dashboard',
      iconName: 'dashboard',
      active: false,
      collapsed: true,
      onClick: handleClick,
    });

    expect(queryByText('Dashboard')).toBeNull();
    expect(container.querySelector('.btn-label')).toBeNull();
  });

  it('applies active class when active', () => {
    const handleClick = vi.fn();
    const { container } = render(SidebarButton, {
      label: 'Dashboard',
      iconName: 'dashboard',
      active: true,
      collapsed: false,
      onClick: handleClick,
    });

    const btn = container.querySelector('.sidebar-btn');
    expect(btn).toHaveClass('active');
  });

  it('does not apply active class when inactive', () => {
    const handleClick = vi.fn();
    const { container } = render(SidebarButton, {
      label: 'Dashboard',
      iconName: 'dashboard',
      active: false,
      collapsed: false,
      onClick: handleClick,
    });

    const btn = container.querySelector('.sidebar-btn');
    expect(btn).not.toHaveClass('active');
  });

  it('applies collapsed class when collapsed', () => {
    const handleClick = vi.fn();
    const { container } = render(SidebarButton, {
      label: 'Dashboard',
      iconName: 'dashboard',
      active: false,
      collapsed: true,
      onClick: handleClick,
    });

    const btn = container.querySelector('.sidebar-btn');
    expect(btn).toHaveClass('collapsed');
  });

  it('shows label text when not collapsed', () => {
    const handleClick = vi.fn();
    const { getByText } = render(SidebarButton, {
      label: 'Dashboard',
      iconName: 'dashboard',
      active: false,
      collapsed: false,
      onClick: handleClick,
    });

    expect(getByText('Dashboard')).toBeInTheDocument();
  });

  it('calls onClick handler when clicked', async () => {
    const handleClick = vi.fn();
    const { getByText } = render(SidebarButton, {
      label: 'Dashboard',
      iconName: 'dashboard',
      active: false,
      collapsed: false,
      onClick: handleClick,
    });

    await fireEvent.click(getByText('Dashboard'));

    expect(handleClick).toHaveBeenCalledWith({ label: 'Dashboard', iconName: 'dashboard' });
  });

  it('sets gradient background style', () => {
    const handleClick = vi.fn();
    const { container } = render(SidebarButton, {
      label: 'Dashboard',
      iconName: 'dashboard',
      active: false,
      collapsed: false,
      gradientTop: '#FF0000',
      gradientBottom: '#800000',
      onClick: handleClick,
    });

    const btn = container.querySelector('.sidebar-btn');
    // Browsers normalize hex colors to rgb() and may drop 'to bottom' direction
    expect(btn.style.background).toContain('linear-gradient');
  });

  it('sets full opacity when active', () => {
    const handleClick = vi.fn();
    const { container } = render(SidebarButton, {
      label: 'Dashboard',
      iconName: 'dashboard',
      active: true,
      collapsed: false,
      onClick: handleClick,
    });

    const btn = container.querySelector('.sidebar-btn');
    expect(btn.style.opacity).toBe('1');
  });

  it('sets reduced opacity when inactive', () => {
    const handleClick = vi.fn();
    const { container } = render(SidebarButton, {
      label: 'Dashboard',
      iconName: 'dashboard',
      active: false,
      collapsed: false,
      onClick: handleClick,
    });

    const btn = container.querySelector('.sidebar-btn');
    expect(btn.style.opacity).toBe('0.75');
  });

  it('sets title attribute for tooltip', () => {
    const handleClick = vi.fn();
    const { container } = render(SidebarButton, {
      label: 'Dashboard',
      iconName: 'dashboard',
      active: false,
      collapsed: true,
      onClick: handleClick,
    });

    const btn = container.querySelector('.sidebar-btn');
    expect(btn.title).toBe('Dashboard');
  });

  it('renders Icon component inside button', () => {
    const handleClick = vi.fn();
    const { container } = render(SidebarButton, {
      label: 'Settings',
      iconName: 'settings',
      active: false,
      collapsed: false,
      onClick: handleClick,
    });

    // The button should exist and have content (Icon renders inside)
    const btn = container.querySelector('.sidebar-btn');
    expect(btn).toBeInTheDocument();
    // Icon component may render as SVG or other element; check button has children
    expect(btn.childNodes.length).toBeGreaterThan(0);
  });

  it('uses default gradient colors', () => {
    const handleClick = vi.fn();
    const { container } = render(SidebarButton, {
      label: 'Dashboard',
      iconName: 'dashboard',
      active: false,
      collapsed: false,
      onClick: handleClick,
    });

    const btn = container.querySelector('.sidebar-btn');
    // Browsers normalize hex to rgb, so check for the gradient structure
    expect(btn.style.background).toContain('linear-gradient');
  });

  it('renders as a button element', () => {
    const handleClick = vi.fn();
    const { container } = render(SidebarButton, {
      label: 'Dashboard',
      iconName: 'dashboard',
      active: false,
      collapsed: false,
      onClick: handleClick,
    });

    const btn = container.querySelector('.sidebar-btn');
    expect(btn.tagName).toBe('BUTTON');
  });

  describe('active state with highlight', () => {
    it('has active class for white highlight border when active', () => {
      const handleClick = vi.fn();
      const { container } = render(SidebarButton, {
        label: 'Dashboard',
        iconName: 'dashboard',
        active: true,
        collapsed: false,
        onClick: handleClick,
      });

      const btn = container.querySelector('.sidebar-btn');
      // Active buttons get the 'active' class which applies CSS border-right: 3px solid #fff
      expect(btn).toHaveClass('active');
    });

    it('does not have active class when inactive', () => {
      const handleClick = vi.fn();
      const { container } = render(SidebarButton, {
        label: 'Dashboard',
        iconName: 'dashboard',
        active: false,
        collapsed: false,
        onClick: handleClick,
      });

      const btn = container.querySelector('.sidebar-btn');
      expect(btn).not.toHaveClass('active');
    });
  });

  describe('different button configurations', () => {
    it('renders My Library button with red gradient', () => {
      const handleClick = vi.fn();
      const { container } = render(SidebarButton, {
        label: 'My Library',
        iconName: 'book',
        active: false,
        collapsed: false,
        gradientTop: '#BF0000',
        gradientBottom: '#800000',
        onClick: handleClick,
      });

      const btn = container.querySelector('.sidebar-btn');
      expect(btn.style.background).toContain('linear-gradient');
    });

    it('renders Shelves & LEDs button with green gradient', () => {
      const handleClick = vi.fn();
      const { container } = render(SidebarButton, {
        label: 'Shelves & LEDs',
        iconName: 'shelves',
        active: false,
        collapsed: false,
        gradientTop: '#00BF00',
        gradientBottom: '#008000',
        onClick: handleClick,
      });

      const btn = container.querySelector('.sidebar-btn');
      expect(btn.style.background).toContain('linear-gradient');
    });

    it('renders Locate button with orange gradient', () => {
      const handleClick = vi.fn();
      const { container } = render(SidebarButton, {
        label: 'Locate',
        iconName: 'locate',
        active: false,
        collapsed: false,
        gradientTop: '#FFAA00',
        gradientBottom: '#885500',
        onClick: handleClick,
      });

      const btn = container.querySelector('.sidebar-btn');
      expect(btn.style.background).toContain('linear-gradient');
    });

    it('renders Inbox button with blue gradient', () => {
      const handleClick = vi.fn();
      const { container } = render(SidebarButton, {
        label: 'Inbox',
        iconName: 'inbox',
        active: false,
        collapsed: false,
        gradientTop: '#00AAFF',
        gradientBottom: '#005580',
        onClick: handleClick,
      });

      const btn = container.querySelector('.sidebar-btn');
      expect(btn.style.background).toContain('linear-gradient');
    });

    it('renders Check Out button with yellow gradient', () => {
      const handleClick = vi.fn();
      const { container } = render(SidebarButton, {
        label: 'Check Out',
        iconName: 'checkout',
        active: false,
        collapsed: false,
        gradientTop: '#FFDD00',
        gradientBottom: '#806600',
        onClick: handleClick,
      });

      const btn = container.querySelector('.sidebar-btn');
      expect(btn.style.background).toContain('linear-gradient');
    });

    it('renders Check In button with teal gradient', () => {
      const handleClick = vi.fn();
      const { container } = render(SidebarButton, {
        label: 'Check In',
        iconName: 'checkin',
        active: false,
        collapsed: false,
        gradientTop: '#00DDAA',
        gradientBottom: '#006655',
        onClick: handleClick,
      });

      const btn = container.querySelector('.sidebar-btn');
      expect(btn.style.background).toContain('linear-gradient');
    });

    it('renders Settings button with purple gradient', () => {
      const handleClick = vi.fn();
      const { container } = render(SidebarButton, {
        label: 'Settings',
        iconName: 'settings',
        active: false,
        collapsed: false,
        gradientTop: '#5A00BF',
        gradientBottom: '#3B0080',
        onClick: handleClick,
      });

      const btn = container.querySelector('.sidebar-btn');
      expect(btn.style.background).toContain('linear-gradient');
    });
  });

  describe('collapsed state behavior', () => {
    it('hides label span when collapsed', () => {
      const handleClick = vi.fn();
      const { container } = render(SidebarButton, {
        label: 'Dashboard',
        iconName: 'dashboard',
        active: false,
        collapsed: true,
        onClick: handleClick,
      });

      expect(container.querySelector('.btn-label')).toBeNull();
    });

    it('shows label span when not collapsed', () => {
      const handleClick = vi.fn();
      const { container } = render(SidebarButton, {
        label: 'Dashboard',
        iconName: 'dashboard',
        active: false,
        collapsed: false,
        onClick: handleClick,
      });

      expect(container.querySelector('.btn-label')).toBeInTheDocument();
    });

    it('still calls onClick when clicked in collapsed state', async () => {
      const handleClick = vi.fn();
      const { container } = render(SidebarButton, {
        label: 'Dashboard',
        iconName: 'dashboard',
        active: false,
        collapsed: true,
        onClick: handleClick,
      });

      const btn = container.querySelector('.sidebar-btn');
      await fireEvent.click(btn);

      expect(handleClick).toHaveBeenCalled();
    });
  });
});
