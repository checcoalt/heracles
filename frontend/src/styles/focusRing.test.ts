import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';
import { stylesheets } from '../test/stylesheets';

const RING = /outline:\s*var\(--size-/;

describe('focus ring', () => {
  const root = join(__dirname, '..');

  // An element that has focus gets the ring of global.css; a rule of its own draws it only on
  // another element: the box beside a hidden input, the row around its title.
  it('is drawn in one place for the element that has focus', () => {
    expect(readFileSync(join(root, 'styles/global.css'), 'utf8')).toMatch(
      /:where\(:focus-visible\)\s*\{\s*outline:/,
    );
    const own: string[] = [];
    for (const file of stylesheets(root)) {
      if (file.endsWith('global.css')) continue;
      const css = readFileSync(file, 'utf8').replace(/\/\*.*?\*\//gs, '');
      for (const [, selectors = '', body = ''] of css.matchAll(/([^{}]+)\{([^{}]*)\}/g))
        if (RING.test(body) && selectors.split(',').some((s) => s.trim().endsWith(':focus-visible')))
          own.push(`${file.slice(root.length + 1)}: ${selectors.trim()}`);
    }
    // The type card draws the ring on its own edge, notch included: an outline would cut the notch off.
    expect(own).toEqual(['screens/scenarioEditor/TypeCard.css: .sc-ed-tcard:focus-visible']);
  });
});
