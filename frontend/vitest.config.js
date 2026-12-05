import { defineConfig } from 'vitest/config';
import { loadEnv } from 'vite';
import { fileURLToPath } from 'node:url';
import { svelte } from '@sveltejs/vite-plugin-svelte';

// The development bench WLED controller's IP lives in the project .env
// (gitignored) at the repo root — one directory above this frontend/ folder,
// which is Vite's default envDir, so load from the root explicitly and inject
// the value into the test process (config files run in the Node context — a
// vite import inside a jsdom setup file would break esbuild's environment
// invariants). The shared fixtures (src/lib/test-fixtures.js) read it from
// process.env, falling back to a documentation-range IP when unset. (loadEnv
// never overrides a value already exported into the shell.)
const benchIP = loadEnv(
  'development',
  fileURLToPath(new URL('..', import.meta.url)),
  'DEV_WLED_CONTROLLER_IP',
).DEV_WLED_CONTROLLER_IP;

export default defineConfig({
  plugins: [svelte()],
  resolve: {
    alias: [
      // Under vitest's Node/SSR resolution, a bare `svelte` import inside compiled
      // .svelte components would resolve to the server entry (index-server.js),
      // whose lifecycle functions (e.g. onDestroy) require an SSR context.
      // Pin it to the client entry so components mount against the same runtime
      // that @testing-library/svelte/svelte5 uses. (The file is not an exported
      // subpath, hence the absolute path.)
      {
        find: /^svelte$/,
        replacement: fileURLToPath(new URL('./node_modules/svelte/src/index-client.js', import.meta.url)),
      },
    ],
  },
  test: {
    environment: 'jsdom',
    include: ['src/**/*.test.{js,ts}'],
    globals: true,
    setupFiles: ['./src/tests/setup.js'],
    env: benchIP ? { DEV_WLED_CONTROLLER_IP: benchIP } : undefined,
  },
});
