// Builds the React + Mantine part of the review page into ../web/dist/app.js and app.css.
// reviewui.go embeds web/ with go:embed and content-hashes every .js and .css itself, so the
// names here are fixed (no Vite hashes) and everything lands in one script and one stylesheet:
// the page's CSP (script-src 'self'; style-src 'self') allows no inline script or style and
// nothing from another origin, so no code splitting, no CSS injected by JS, no CDN.
import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import { fileURLToPath } from 'node:url';

export default defineConfig({
  plugins: [react()],
  publicDir: false,
  // Library mode leaves process.env.NODE_ENV alone; React needs it set to drop dev code.
  define: { 'process.env.NODE_ENV': JSON.stringify('production') },
  build: {
    outDir: fileURLToPath(new URL('../web/dist', import.meta.url)),
    emptyOutDir: true,
    target: 'es2022',
    cssCodeSplit: false,
    sourcemap: false,
    lib: {
      entry: fileURLToPath(new URL('src/main.jsx', import.meta.url)),
      name: 'RVReact',
      formats: ['iife'],
      fileName: () => 'app.js',
      cssFileName: 'app',
    },
  },
});
