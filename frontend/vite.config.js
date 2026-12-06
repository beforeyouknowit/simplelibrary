import { defineConfig } from 'vite';
import { svelte } from '@sveltejs/vite-plugin-svelte';
import { copyFileSync, mkdirSync, writeFileSync } from 'fs';
import { resolve } from 'path';

// Copy static assets from public/ to the build output during build
function copyStaticAssets() {
  return {
    name: 'copy-static-assets',
    enforce: 'post',
    closeBundle() {
      const srcDir = resolve(__dirname, 'public/img');
      const destDir = resolve(__dirname, '../backend/server/webui/img');
      mkdirSync(destDir, { recursive: true });
      copyFileSync(
        resolve(srcDir, 'simple-library-logo.svg'),
        resolve(destDir, 'simple-library-logo.svg')
      );
      // emptyOutDir wipes the webui root (it is the go:embed directory, which
      // must never be empty or `go build` fails) — restore the .gitkeep that
      // keeps the directory present in git and in development checkouts.
      writeFileSync(resolve(__dirname, '../backend/server/webui/.gitkeep'), '');
    },
  };
}

// The Go backend the dev server proxies to. Overridable via
// VITE_PROXY_TARGET (the dev-database workflow runs a second Go instance on
// 8081 with backend/simplelibrary-dev.db — see scripts/reset-dev-db.sh),
// defaulting to the usual live instance on 8080.
const proxyTarget = process.env.VITE_PROXY_TARGET || 'http://localhost:8080';

export default defineConfig({
  plugins: [svelte(), copyStaticAssets()],
  build: {
    outDir: '../backend/server/webui',
    emptyOutDir: true,
  },
  server: {
    port: 3000,
    proxy: {
      '/api': proxyTarget,
      '/covers': proxyTarget,
      // Shelf reference photos — the Go server serves them from
      // /shelf-photos/ (backend/shelf-photos/ on disk).
      '/shelf-photos': proxyTarget,
      '/ws': {
        target: proxyTarget,
        ws: true,
      },
    },
  },
});
