// ESLint flat config — SimpleLibrary frontend
// Matches agent-notes/agents/code-standards.md §3 (Frontend Svelte) + §5 (Linting).
import js from '@eslint/js';
import svelte from 'eslint-plugin-svelte';
import prettier from 'eslint-config-prettier';
import globals from 'globals';

export default [
  // Ignore build artifacts and node_modules
  { ignores: ['node_modules/**', 'dist/**', '../backend/server/webui/**'] },

  // Base recommended rules + browser globals
  {
    ...js.configs.recommended,
    languageOptions: {
      globals: {
        ...globals.browser,
        ...globals.es2022,
      },
    },
  },

  // Svelte rules (applied to .svelte files)
  ...svelte.configs['flat/recommended'],

  {
    files: ['**/*.svelte'],
    languageOptions: {
      globals: {
        ...globals.browser,
        // Svelte 5 runes
        $state: 'readonly',
        $derived: 'readonly',
        $effect: 'readonly',
        $props: 'readonly',
        $inspect: 'readonly',
      },
    },
    rules: {
      // Svelte compiler warnings (a11y, reactivity) are warnings, not hard errors.
      // Hard compile errors are still caught by the Vite build gate.
      'svelte/valid-compile': 'warn',
      'svelte/prefer-svelte-reactivity': 'warn',
      'svelte/require-each-key': 'warn',
      'svelte/no-dom-manipulating': 'warn',
      'no-console': ['warn', { allow: ['error', 'warn'] }],
      'no-unused-vars': ['warn', { argsIgnorePattern: '^_' }],
    },
  },

  // JS rules (src/**/*.js, excluding tests)
  {
    files: ['src/**/*.js'],
    ignores: ['src/**/*.test.js'],
    languageOptions: {
      globals: { ...globals.browser, ...globals.es2022, ...globals.node },
    },
    rules: {
      'no-var': 'error',
      'prefer-const': 'error',
      eqeqeq: ['error', 'smart'],
      'no-console': ['warn', { allow: ['error', 'warn'] }],
      'no-unused-vars': ['warn', { argsIgnorePattern: '^_' }],
    },
  },

  // Test files: relaxed rules + vitest globals (rule 3.3 — test-aware overrides)
  {
    files: ['src/**/*.test.js'],
    languageOptions: {
      globals: {
        ...globals.browser,
        ...globals.es2022,
        ...globals.node,
        describe: 'readonly',
        it: 'readonly',
        expect: 'readonly',
        vi: 'readonly',
        beforeEach: 'readonly',
        afterEach: 'readonly',
        beforeAll: 'readonly',
        afterAll: 'readonly',
      },
    },
    rules: {
      'no-console': 'off',
      'no-unused-vars': 'warn',
      eqeqeq: 'off',
    },
  },

  // Prettier last: disables any ESLint rules that conflict with Prettier formatting
  prettier,
];
