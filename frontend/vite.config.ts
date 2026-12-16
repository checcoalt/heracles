import react from '@vitejs/plugin-react';
import { fileURLToPath } from 'node:url';
import { defineConfig } from 'vite';
import { backendProxy } from './build/backend/proxy';
import { heraclesGuide } from './build/guide/plugin';

// The backend calls go to the address config.toml names, on the page's own origin.
const proxy = backendProxy(fileURLToPath(new URL('../config.toml', import.meta.url)));

// Port 5174, so the new app runs beside the old one (5173) until the swap.
export default defineConfig({
  // The user guide in ../docs/guide compiles into the app for /docs.
  plugins: [react(), heraclesGuide(fileURLToPath(new URL('..', import.meta.url)))],
  server: { host: '127.0.0.1', port: 5174, strictPort: true, proxy },
  preview: { host: '127.0.0.1', port: 4174, strictPort: true, proxy },
});
