import { defineConfig } from 'vite';
import { svelte } from '@sveltejs/vite-plugin-svelte';
import { fileURLToPath } from 'node:url';
import path from 'node:path';

const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, '../../..');

export default defineConfig({
  root: here,
  base: './',
  plugins: [svelte()],
  resolve: {
    alias: {
      '$lib': path.join(repo, 'components/core/frontend/src/lib'),
      '$app/navigation': path.join(here, 'shims/navigation.js'),
      '$app/environment': path.join(here, 'shims/environment.js'),
      '@xterm/xterm': path.join(here, 'node_modules/@xterm/xterm'),
      '@xterm/addon-fit': path.join(here, 'node_modules/@xterm/addon-fit')
    }
  },
  build: {
    target: 'es2020',
    outDir: path.join(here, 'build'),
    emptyOutDir: true,
    sourcemap: false,
    // Keep the HTML application entry and expose the same entry as a real
    // module entry. Core's loader imports the packaged asset and calls the
    // exported mountModule function; an HTML-only Rollup entry tree-shakes
    // that export because the page itself does not consume it.
    rollupOptions: {
      input: {
        index: path.join(here, 'index.html'),
        module: path.join(here, 'module-entry.js')
      },
      output: { minifyInternalExports: false }
    }
  }
});
