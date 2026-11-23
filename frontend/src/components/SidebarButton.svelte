<!-- SidebarButton: gradient button with icon + text, collapsible -->
<script>
  import './SidebarButton.css';
  import Icon from './icons/Icon.svelte';

  let { label = '', iconName = 'dashboard', active = false, collapsed = false, gradientTop = '#bf00bf', gradientBottom = '#550080', onClick = () => {} } = $props();

  const gradientStyle = $derived(`linear-gradient(to bottom, ${gradientTop}, ${gradientBottom})`);
  const opacity = $derived(active ? '1' : '0.75');

  // Icon size: 36px by default; 24px when collapsed on the mobile (≤600px)
  // bucket. Passed as a prop — Icon.svelte applies it as an inline style, and
  // scoped CSS here cannot reach the child component's element, so a CSS rule
  // targeting .icon-img from this component is dead code.
  let isMobile = $state(window.matchMedia('(max-width: 600px)').matches);
  $effect(() => {
    const mq = window.matchMedia('(max-width: 600px)');
    const update = (e) => { isMobile = e.matches; };
    update({ matches: mq.matches });
    mq.addEventListener('change', update);
    return () => mq.removeEventListener('change', update);
  });
  const iconSize = $derived(collapsed && isMobile ? 24 : 36);

  function handleClick() {
    onClick({ label, iconName });
  }
</script>

<button
  class="sidebar-btn"
  class:active={active}
  class:collapsed={collapsed}
  style="background: {gradientStyle}; opacity: {opacity}"
  onclick={handleClick}
  title={label}
>
  <Icon name={iconName} size={iconSize} />
  {#if !collapsed}<span class="btn-label">{label}</span>{/if}
</button>

<style>
  /* Kept scoped: bare element/attribute selectors must stay component-scoped. */
svg {
    flex-shrink: 0;
    fill: currentColor;
}

</style>

