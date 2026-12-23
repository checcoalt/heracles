import { describe, expect, it } from 'vitest';
import type { SettingDef } from './types';
import { checkDuration, checkSetting } from './validate';

const LIST: SettingDef = { key: 'a.c', label: 'Modules', description: '', kind: 'list' };

describe('checkDuration', () => {
  it('accepts positive durations and names what is wrong with the rest', () => {
    expect(checkDuration('500ms')).toBeUndefined();
    expect(checkDuration('1h30m')).toBeUndefined();
    expect(checkDuration('abc')).toBe('Enter a duration such as 500ms, 5s or 2m.');
    expect(checkDuration('0s')).toBe('Enter a duration above zero.');
  });
});

describe('checkSetting on a list', () => {
  it('accepts any text, but no empty entry', () => {
    expect(checkSetting(LIST, ['vcan', 'can_raw'])).toBeUndefined();
    expect(checkSetting(LIST, ['', 'abc'])).toBe('Fill in or remove the empty entries.');
  });
});
