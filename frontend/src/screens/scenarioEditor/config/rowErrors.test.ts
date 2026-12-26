import { describe, expect, it } from 'vitest';
import { isBlank, rowErrors } from './rowErrors';

const COLUMNS = [
  { key: 'name', required: 'Enter the name.', unique: true },
  { key: 'port', number: 65535 },
  { key: 'ids', number: 9, list: true },
];
const check = (...rows: Record<string, string>[]) => rowErrors('t', COLUMNS, rows);

describe('rowErrors', () => {
  it('asks for what a row lacks, unless every cell of it is empty', () => {
    expect(check({ name: '', port: ' ' })).toEqual({});
    expect(check({ name: '', port: '80' })).toEqual({ 't.0.name': 'Enter the name.' });
    expect(check({ name: 'a', port: '', ids: '' })).toEqual({});
  });

  it('refuses a name another row has', () => {
    expect(check({ name: 'a' }, { name: 'b' }, { name: ' a ' })).toEqual({
      't.2.name': 'Another row has this value.',
    });
  });

  it('takes one whole number in range in a number cell, and several only in a list', () => {
    for (const good of ['1', ' 80 ', '65535']) expect(check({ name: 'a', port: good })).toEqual({});
    for (const bad of ['abc', '10x', '1.5', '-1', '0', '1e3', '65536', '80,443', '80 443'])
      expect(check({ name: 'a', port: bad })).toEqual({
        't.0.port': 'Enter a whole number from 1 to 65535.',
      });
    expect(check({ name: 'a', ids: '1, 2' })).toEqual({});
    expect(check({ name: 'a', ids: '1,x' })).toEqual({ 't.0.ids': 'Enter a whole number from 1 to 9.' });
  });
});

describe('isBlank', () => {
  it('is a row with nothing in it', () => {
    expect(isBlank({ a: '', b: ' ' })).toBe(true);
    expect(isBlank({ a: '', b: '1' })).toBe(false);
  });
});
