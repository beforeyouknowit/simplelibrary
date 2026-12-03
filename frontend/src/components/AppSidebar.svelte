<script>
  import SidebarButton from './SidebarButton.svelte';
  import MaskedIcon from './icons/MaskedIcon.svelte';

  let {
    collapsed,
    buttonCollapsed,
    connected,
    scannerActive,
    theme,
    currentView,
    onNavClick,
    onToggleTheme,
    onToggleSidebar,
  } = $props();
</script>

<nav class="sidebar" class:collapsed>
  <a href="/" class="logo">
    {#if collapsed}
      <span class="logo-svg logo-svg--collapsed" role="img" aria-label="Simple Library"></span>
    {:else}
      <span class="logo-svg logo-svg--expanded" role="img" aria-label="The Simple Library with LED Navigation"></span>
    {/if}
  </a>

  <div class="nav-buttons nav-buttons--app" class:nav-collapsed={buttonCollapsed}>
    <SidebarButton label="Dashboard" iconName="dashboard" active={currentView === 'dashboard'} collapsed={buttonCollapsed} gradientTop="#bf00bf" gradientBottom="#550080" onClick={onNavClick} />
    <SidebarButton label="My Library" iconName="library" active={currentView === 'books'} collapsed={buttonCollapsed} gradientTop="#bf0000" gradientBottom="#800000" onClick={onNavClick} />
    <SidebarButton label="Shelves & LEDs" iconName="books" active={currentView === 'shelves'} collapsed={buttonCollapsed} gradientTop="#bf4000" gradientBottom="#802b00" onClick={onNavClick} />
    <SidebarButton label="Locate" iconName="locate" active={currentView === 'locate'} collapsed={buttonCollapsed} gradientTop="#bf9f00" gradientBottom="#806a00" onClick={onNavClick} />
    <SidebarButton label="Check Out" iconName="checkout" active={currentView === 'checkout'} collapsed={buttonCollapsed} gradientTop="#00bf34" gradientBottom="#008022" onClick={onNavClick} />
    <SidebarButton label="Inbox" iconName="inbox" active={currentView === 'inbox'} collapsed={buttonCollapsed} gradientTop="#4db8bf" gradientBottom="#337b80" onClick={onNavClick} />
    <SidebarButton label="Check In" iconName="return" active={currentView === 'checkin'} collapsed={buttonCollapsed} gradientTop="#0051bf" gradientBottom="#003580" onClick={onNavClick} />
    <SidebarButton label="Settings" iconName="settings" active={currentView === 'settings'} collapsed={buttonCollapsed} gradientTop="#5a00bf" gradientBottom="#3b0080" onClick={onNavClick} />
  </div>

  <div class="connection-status">
    {#if connected}
      <span class="status-dot status-dot--app connected"></span>
      {#if !collapsed}<span>Live sync active</span>{/if}
    {:else}
      <span class="status-dot status-dot--app disconnected"></span>
      {#if !collapsed}<span>Reconnecting...</span>{/if}
    {/if}
  </div>

  <div class="scanner-status">
    {#if scannerActive}
      <span class="status-dot status-dot--app scanning"></span>
      {#if !collapsed}<span>Scanner active</span>{/if}
    {:else}
      <span class="status-dot status-dot--app idle"></span>
      {#if !collapsed}<span>Scanner ready</span>{/if}
    {/if}
  </div>

  <button class="theme-toggle" onclick={onToggleTheme} title={theme === 'dark' ? 'Switch to light theme' : 'Switch to dark theme'}>
    <span class="theme-icon" aria-hidden="true">{#if theme === 'dark'}<MaskedIcon name="sun" size="24px" />{:else}<MaskedIcon name="moon" size="24px" />{/if}</span>
    {#if !collapsed}
      <span class="toggle-label toggle-label--app">{theme === 'dark' ? 'Light mode' : 'Dark mode'}</span>
    {/if}
  </button>

  <button class="collapse-toggle" onclick={onToggleSidebar} title={collapsed ? 'Expand sidebar' : 'Collapse sidebar'}>
    <span class="toggle-label toggle-label--app">{collapsed ? 'Expand' : 'Collapse'}</span>
  </button>
</nav>
