import { readdirSync } from 'node:fs';
import { join } from 'node:path';

/** Every stylesheet under a folder, by path. */
export function stylesheets(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((e) => {
    const p = join(dir, e.name);
    if (e.isDirectory()) return stylesheets(p);
    return e.name.endsWith('.css') ? [p] : [];
  });
}
