import { defineConfig } from 'vitest/config';
import { fileURLToPath } from 'node:url';
import { svelte } from '@sveltejs/vite-plugin-svelte';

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
  },
});
