<!-- MaskedIcon: renders one of the app's SVG icons through a CSS mask.
     The glyph is painted with `currentColor` by default, so it takes the colour of
     its surrounding text and flips with the active theme automatically. Pass
     `colorVar` (a global colour token, e.g. "--color-text-heading") to decouple the
     glyph from the inherited text colour for a specific accent. `size` is a CSS
     length (a number is treated as px). Purely decorative — always aria-hidden. -->
<script>
  import './MaskedIcon.css';

  let { name = '', size = '14px', colorVar = '' } = $props();

  // `size` accepts either a number (px) or an already-suffixed CSS length
  // (e.g. "1em"), so glyphs can scale with their button/text context.
  const dim = $derived(typeof size === 'number' ? `${size}px` : size);
  const inlineStyle = $derived(`width: ${dim}; height: ${dim};${colorVar ? ` color: var(${colorVar});` : ''}`);
</script>

{#if name}
  <span class="masked-icon" data-icon={name} aria-hidden="true" style={inlineStyle}></span>
{/if}
