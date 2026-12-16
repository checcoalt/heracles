import { resolve } from 'node:path';
import type { Plugin } from 'vite';
import { MANIFEST_FILE, splitGuide, type CompiledGuide } from './compile';
import { compileDocs } from './source';

const GUIDE_ID = 'virtual:heracles-guide';
const SEARCH_ID = 'virtual:heracles-guide-search';
const PAGE_PREFIX = 'virtual:heracles-guide-page:';
const PLACEHOLDER = /"__HERACLES_GUIDE_IMAGE_(\d+)__"/g;

/**
 * Compiles the documentation in docs/ (organized by docs/docs.json) into modules: `virtual:heracles-guide`
 * (the contents, each page's title and a loader per page), one chunk per page's text, and
 * `virtual:heracles-guide-search` (the search sections, loaded on demand). Any problem the compiler
 * finds (Markdown outside the subset, a broken link or heading, a page missing from the manifest)
 * fails the build with its file; the dev server prints it as a warning and serves the rest, so a
 * typo while writing never blanks the page.
 */
export function heraclesGuide(repoRoot: string): Plugin {
  const docsRoot = resolve(repoRoot, 'docs');
  let lenient = false;
  // Compiled once per build, or until a docs file changes in the dev server.
  let compiled: CompiledGuide | null = null;
  const compile = (warn: (message: string) => void) => {
    if (!compiled) {
      compiled = compileDocs(repoRoot, { lenient });
      for (const p of compiled.problems) warn(p);
    }
    return compiled;
  };
  return {
    name: 'heracles-guide',
    configResolved(config) {
      lenient = config.command === 'serve';
    },
    buildStart() {
      compiled = null;
    },
    resolveId(id) {
      return id === GUIDE_ID || id === SEARCH_ID || id.startsWith(PAGE_PREFIX) ? `\0${id}` : undefined;
    },
    load(id) {
      if (!id.startsWith('\0virtual:heracles-guide')) return undefined;
      const { guide, search, images, files } = compile((m) => {
        this.warn(m);
      });
      this.addWatchFile(resolve(docsRoot, MANIFEST_FILE));
      for (const file of files) this.addWatchFile(resolve(docsRoot, file));
      if (id === `\0${SEARCH_ID}`) return `export default ${JSON.stringify(search)};`;
      const { index, bodies } = splitGuide(guide);
      if (id === `\0${GUIDE_ID}`) {
        const loaders = Object.keys(bodies).map(
          (slug) => `  ${JSON.stringify(slug)}: () => import(${JSON.stringify(PAGE_PREFIX + slug)}),`,
        );
        return `export default ${JSON.stringify(index)};\nexport const loaders = {\n${loaders.join('\n')}\n};`;
      }
      // A page's text: each image it shows becomes an import, so the bundler copies it and gives its URL.
      const body = bodies[id.slice(`\0${PAGE_PREFIX}`.length)] ?? { blocks: [], headings: [] };
      const imports: string[] = [];
      const json = JSON.stringify(body).replace(PLACEHOLDER, (_match, n: string) => {
        imports.push(`import image${n} from ${JSON.stringify(resolve(repoRoot, images[Number(n)] ?? ''))};`);
        return `image${n}`;
      });
      return `${imports.join('\n')}\nexport default ${json};`;
    },
    handleHotUpdate({ file, server }) {
      if (!file.startsWith(docsRoot)) return;
      compiled = null;
      for (const mod of server.moduleGraph.idToModuleMap.values()) {
        if (mod.id?.startsWith('\0virtual:heracles-guide')) server.moduleGraph.invalidateModule(mod);
      }
      server.ws.send({ type: 'full-reload' });
    },
  };
}
