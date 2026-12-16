import { describe, expect, it } from 'vitest';
import type { SettingDef } from './types';
import { checkDuration, checkSetting } from './validate';

const LIST: SettingDef = { key: 'a.b', label: 'Backoff', description: '', kind: 'list', entries: 'duration' };
const PLAIN: SettingDef = { key: 'a.c', label: 'Modules', description: '', kind: 'list' };

describe('checkDuration', () => {
  it('accepts positive durations and names what is wrong with the rest', () => {
    expect(checkDuration('500ms')).toBeUndefined();
    expect(checkDuration('1h30m')).toBeUndefined();
    expect(checkDuration('abc')).toBe('Enter a duration such as 500ms, 5s or 2m.');
    expect(checkDuration('0s')).toBe('Enter a duration above zero.');
  });
});

describe('checkSetting on a list', () => {
  it('checks every entry of a list of durations and names the first wrong one', () => {
    expect(checkSetting(LIST, ['600ms', '1500ms'])).toBeUndefined();
    expect(checkSetting(LIST, ['600ms', 'abc'])).toBe('Entry 2: Enter a duration such as 500ms, 5s or 2m.');
  });

  it('asks to fill or remove an empty entry before anything else', () => {
    expect(checkSetting(LIST, ['', 'abc'])).toBe('Fill in or remove the empty entries.');
  });

  it('accepts any text in a list without an entry kind', () => {
    expect(checkSetting(PLAIN, ['vcan', 'can_raw'])).toBeUndefined();
  });
});
