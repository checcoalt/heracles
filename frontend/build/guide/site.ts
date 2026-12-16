import { mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import type { Plugin } from 'vite';
import { slugOf } from './compile';
import { compileDocs } from './source';

/** The site's entry page as Vite builds it; it becomes index.html and one copy per address. */
export const SITE_ENTRY = 'docs-site.html';

/**
 * Turns the built entry page into a static site GitHub Pages can serve: index.html at the root,
 * a copy at docs/<page>/index.html for every page (so an address opened directly, or reloaded,
 * finds the app), 404.html for anything else, and .nojekyll so Pages serves the files as they are.
 */
export function sitePages(repoRoot: string): Plugin {
  return {
    name: 'heracles-docs-site',
    apply: 'build',
    writeBundle(options) {
      const outDir = options.dir ?? '';
      const entry = resolve(outDir, SITE_ENTRY);
      const html = readFileSync(entry, 'utf8');
      rmSync(entry);
      const write = (file: string, text: string) => {
        const path = resolve(outDir, file);
        mkdirSync(dirname(path), { recursive: true });
        writeFileSync(path, text);
      };
      write('index.html', html);
      write('404.html', html);
      write('.nojekyll', '');
      write('docs/index.html', html);
      for (const file of compileDocs(repoRoot).files) write(`docs/${slugOf(file)}/index.html`, html);
    },
  };
}
