import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';
import { stylesheets } from '../test/stylesheets';

describe('hover transition', () => {
  const root = join(__dirname, '..');
  const own = stylesheets(root).filter((f) => !/styles\/(global|tokens)\.css$/.test(f));

  /** The stylesheets with a declaration that matches. */
  const writing = (declaration: RegExp) =>
    own.filter((f) => declaration.test(readFileSync(f, 'utf8'))).map((f) => f.slice(root.length + 1));

  it('is written once, for every color that changes', () => {
    expect(
      writing(/transition:[^;]*(?<!-)\b(background|background-color|border-color|color) var\(--duration/),
    ).toEqual([]);
  });

  // The duration tokens are already zero for who asks for less motion.
  it('is not switched off again for reduced motion', () => {
    expect(writing(/transition:\s*none/)).toEqual([]);
  });
});
