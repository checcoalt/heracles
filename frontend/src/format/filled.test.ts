import { expect, it } from 'vitest';
import { filled } from './filled';

it('trims the entries of a list and leaves out the blank ones', () => {
  expect(filled([' a ', '', '  ', 'b\nc '])).toEqual(['a', 'b\nc']);
  expect(filled([])).toEqual([]);
});
