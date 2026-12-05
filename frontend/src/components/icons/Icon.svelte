<!-- Icon component: renders SVG icons from Sketch exports -->
<script>
  import './Icon.css';
  let { name = 'dashboard', size = 24 } = $props();

  const iconFiles = {
    dashboard: '/icons/dashboard-icon.svg',
    library: '/icons/books-icon.svg',
    books: '/icons/shelves-icon.svg',
    inbox: '/icons/inbox-icon.svg',
    locate: '/icons/locate-icon.svg',
    checkout: '/icons/checkout-icon.svg',
    return: '/icons/return-icon.svg',
    settings: '/icons/settings-icon.svg',
    home: '/icons/house-icon.svg'
  };

  const src = $derived(iconFiles[name] || iconFiles.dashboard);
</script>

<img {src} alt={name} class="icon-img" style="width: {size}px; height: {size}px;" />


