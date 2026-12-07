import { defineConfig } from 'vite';
import { svelte } from '@sveltejs/vite-plugin-svelte';
import saylo, { loadProjectConfig } from '@0disoft/saylo-vite';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const manifest = JSON.parse(readFileSync(new URL('../package.json', import.meta.url), 'utf8'));
const localization = loadProjectConfig(fileURLToPath(new URL('./saylo.config.json', import.meta.url)));

export default defineConfig({
  plugins: [svelte(), saylo(localization)],
  define: { __WARIGARI_VERSION__: JSON.stringify(manifest.version) },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    sourcemap: false,
    // Keep fonts on the local origin so the embedded UI's CSP permits them.
    assetsInlineLimit: (filePath) => /\.woff2?$/.test(filePath) ? false : undefined
  },
  server: { host: '127.0.0.1' }
});
