// Shared dev-tooling gate for the SPA.
//
// True in the vite dev server, in `--mode development` builds, and in
// `--mode staging` builds — i.e. everywhere EXCEPT production builds and the
// vitest environment. Staging's documented contract is "production behaviour
// plus the browser debug handles", so staging must stay on the true side.
//
// Why the gate reads MODE (and not DEV): Vite forces NODE_ENV to
// "production" for ANY build and derives `import.meta.env.DEV` from it
// (DEV: !isProduction) — so DEV is false for a `--mode staging` build too.
// MODE is the only core env value that distinguishes the builds
// (it comes straight from the --mode flag).
//
// Why a runtime global (and not an exported const): the svelte plugin
// compiles with its production code path for ANY non-development mode —
// including staging, because it derives isProduction from NODE_ENV. A local
// `const` gate is then resolved (and the `if`-block tree-shaken) by the
// svelte compiler itself, before rollup/Vite ever get to substitute
// `import.meta.env`. Reading through a `globalThis` property is opaque to
// that pass, so the block survives to runtime, where the MODE value decides
// the outcome.
const env = import.meta.env;
globalThis.__slDebugBuild = env.MODE !== 'production' && env.MODE !== 'test';

/**
 * Debug-build gate (see module comment).
 *
 * Trade-off of the globalThis indirection: the svelte compiler can no longer
 * see through the gate, so the `if (IS_DEBUG_BUILD())` blocks are kept in
 * production builds too — INERT, because `globalThis.__slDebugBuild` is
 * `false` there (MODE "production") and nothing else reads the global.
 * Cost: a few KB of dead code in the production bundle. The runtime value is
 * exactly the documented matrix: dev/staging true, production/test false.
 * Call it at each use site (it is a function on purpose).
 */
export const IS_DEBUG_BUILD = () => globalThis.__slDebugBuild === true;
