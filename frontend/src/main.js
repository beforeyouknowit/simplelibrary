import './colour-schemes.css';
import './app.css';
import { mount } from 'svelte';
import App from './App.svelte';
import { resolveTheme, applyTheme } from './lib/theme.js';

// Apply the theme before the app renders: a light-preference user must not
// see a flash of the dark palette on load (the attribute drives every CSS
// token + the canvas colour helpers).
applyTheme(resolveTheme());

const app = mount(App, {
  target: document.getElementById('app'),
});

export default app;
