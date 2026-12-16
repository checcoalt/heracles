import { describe, expect, it } from 'vitest';
import { parseRepository, scenarioName } from './repositories';

describe('parseRepository', () => {
  it('reads owner/name and the github.com address', () => {
    expect(parseRepository('octo-lab/labs')).toEqual({ owner: 'octo-lab', name: 'labs' });
    expect(parseRepository(' https://github.com/octo-lab/labs.git ')).toEqual({
      owner: 'octo-lab',
      name: 'labs',
    });
  });

  it('refuses anything else', () => {
    expect(parseRepository('labs')).toBeUndefined();
    expect(parseRepository('a/b/c')).toBeUndefined();
    expect(parseRepository('')).toBeUndefined();
  });
});

describe('scenarioName', () => {
  it('takes the last folder, or the fallback for the root', () => {
    expect(scenarioName('scenarios/water', 'x')).toBe('water');
    expect(scenarioName('.', 'labs')).toBe('labs');
  });
});
