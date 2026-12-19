import { defineConfig } from 'vite';
import solid from 'vite-plugin-solid';

export default defineConfig({
  plugins: [solid()],
  resolve: { alias: { '@': '/src' } },
  build: { target: 'es2022', outDir: 'dist', emptyOutDir: false, sourcemap: false },
  server: { proxy: { '/api': { target: 'http://127.0.0.1:3021', ws: true } } },
});
