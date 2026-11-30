import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import { cpSync, mkdirSync } from 'node:fs';
import { resolve } from 'node:path';
export default defineConfig({
  plugins: [react(), {name: 'local-pdf-assets', configResolved() {
    const target = resolve('public/pdfjs'); mkdirSync(target, {recursive: true});
    for (const name of ['cmaps', 'standard_fonts', 'wasm']) cpSync(resolve('node_modules/pdfjs-dist', name), resolve(target, name), {recursive: true});
  }}],
  base: './',
  server: { host: '127.0.0.1', port: 5187, strictPort: true },
  build: { target: 'es2022', chunkSizeWarningLimit: 1600 },
});
