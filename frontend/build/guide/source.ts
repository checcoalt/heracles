import { existsSync, readFileSync, readdirSync } from 'node:fs';
import { join, relative, resolve, sep } from 'node:path';
import {
  compileGuide,
  MANIFEST_FILE,
  type CompiledGuide,
  type CompileOptions,
  type DocsSource,
} from './compile';
import type { DocsManifest } from './types';

/** Every Markdown file under a folder, as POSIX paths relative to it. */
function markdownUnder(root: string): string[] {
  return readdirSync(root, { recursive: true, withFileTypes: true })
    .filter((e) => e.isFile() && e.name.endsWith('.md'))
    .map((e) => relative(root, join(e.parentPath, e.name)).split(sep).join('/'))
    .sort();
}

/** The documentation of a repository checkout, read from its docs/ folder. */
export function fsSource(repoRoot: string): DocsSource {
  const docsRoot = resolve(repoRoot, 'docs');
  return {
    read: (file) => readFileSync(resolve(docsRoot, file), 'utf8'),
    exists: (path) => existsSync(resolve(repoRoot, path)),
    markdownFiles: () => markdownUnder(docsRoot),
  };
}

/** Reads docs/docs.json and compiles the documentation; throws DocsCheckError on any problem unless lenient. */
export function compileDocs(repoRoot: string, options: CompileOptions = {}): CompiledGuide {
  const manifest = JSON.parse(readFileSync(resolve(repoRoot, 'docs', MANIFEST_FILE), 'utf8')) as DocsManifest;
  return compileGuide(manifest, fsSource(repoRoot), options);
}
