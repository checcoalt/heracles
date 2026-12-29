import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';
import { findIcon } from './catalog';

const LIBRARY = join(process.cwd(), '..', 'nodes');

/** The type files of the node library, by path. */
const typeFiles = readdirSync(LIBRARY, { recursive: true, encoding: 'utf8' }).filter((f) =>
  f.endsWith('.yaml'),
);

describe('the icons of the node library', () => {
  it.each(typeFiles)('%s names an icon of the catalog', (file) => {
    const name = /^ {2}icon: (\S+)$/m.exec(readFileSync(join(LIBRARY, file), 'utf8'))?.[1];
    expect(name && findIcon(name)).toBeTruthy();
  });
});
