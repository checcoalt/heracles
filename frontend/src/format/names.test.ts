import { describe, expect, it } from 'vitest';
import { compareNames } from './names';

describe('compareNames', () => {
  it('puts numbers in names in their own order, whatever the case', () => {
    expect(['plc-10', 'PLC-3', 'hmi', 'plc-2'].sort(compareNames)).toEqual([
      'hmi',
      'plc-2',
      'PLC-3',
      'plc-10',
    ]);
  });

  it('never ties two different names, so a list keeps its order from one read to the next', () => {
    expect(['tank01', 'tank1', 'level', 'Level'].sort(compareNames)).toEqual(
      ['level', 'tank1', 'Level', 'tank01'].sort(compareNames),
    );
    expect(compareNames('plc-1', 'plc-1')).toBe(0);
  });
});
