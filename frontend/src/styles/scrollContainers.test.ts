import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';

/** Every stylesheet of the app, by path. */
function stylesheets(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((e) => {
    const p = join(dir, e.name);
    if (e.isDirectory()) return stylesheets(p);
    return e.name.endsWith('.css') ? [p] : [];
  });
}

describe('scroll containers', () => {
  // A scroll container that is not positioned lets absolutely positioned content (a hidden native
  // checkbox, a visually hidden label) take an outer box as its reference: past the bottom of the
  // container, it makes that outer box scroll too, and a second scrollbar appears.
  it('are positioned, so their content scrolls with them', () => {
    const root = join(__dirname, '..');
    const loose: string[] = [];
    for (const file of stylesheets(root)) {
      const css = readFileSync(file, 'utf8');
      for (const [, selector = '', body = ''] of css.matchAll(/([^{}]+)\{([^{}]*)\}/g))
        if (
          /overflow(-y)?:\s*(auto|scroll)/.test(body) &&
          !/position:\s*(relative|absolute|fixed|sticky)/.test(body)
        )
          loose.push(`${file.slice(root.length + 1)}: ${selector.trim().split('\n').at(-1) ?? ''}`);
    }
    expect(loose).toEqual([]);
  });
});
