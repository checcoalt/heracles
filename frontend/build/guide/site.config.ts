import react from '@vitejs/plugin-react';
import { fileURLToPath } from 'node:url';
import { defineConfig } from 'vite';
import { heraclesGuide } from './plugin';
import { SITE_ENTRY, sitePages } from './site';

const frontend = fileURLToPath(new URL('../..', import.meta.url));
const repoRoot = fileURLToPath(new URL('../../..', import.meta.url));

/**
 * The public documentation site: the app's Docs page alone, built to target/docs-site/ for GitHub
 * Pages (`npm run docs:build`). HERACLES_DOCS_BASE sets the path it is served under; the default
 * fits https://checcoalt.github.io/heracles/.
 */
export default defineConfig({
  root: frontend,
  base: process.env.HERACLES_DOCS_BASE ?? '/heracles/',
  plugins: [react(), heraclesGuide(repoRoot), sitePages(repoRoot)],
  build: {
    outDir: fileURLToPath(new URL('target/docs-site', `file://${repoRoot}/`)),
    emptyOutDir: true,
    rolldownOptions: { input: fileURLToPath(new URL(SITE_ENTRY, `file://${frontend}/`)) },
  },
  preview: { host: '127.0.0.1', port: 4175, strictPort: true },
});
