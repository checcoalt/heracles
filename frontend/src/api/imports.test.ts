import { create } from '@bufbuild/protobuf';
import { timestampFromDate } from '@bufbuild/protobuf/wkt';
import { describe, expect, it } from 'vitest';
import { RecoverySchema } from './generated/heracles/v1/vcs_pb';
import { recoveryFromWire } from './imports';

describe('recoveryFromWire', () => {
  it('maps an archive with its age, size and branches', () => {
    const at = new Date('2026-12-15T10:00:00Z');
    expect(
      recoveryFromWire(
        create(RecoverySchema, {
          name: 'lab-1.tar.gz',
          size: 2048n,
          scenario: 'lab',
          reason: 'unlink',
          createdAt: timestampFromDate(at),
          branches: [{ name: 'main' }, { name: 'tune' }],
        }),
      ),
    ).toEqual({
      name: 'lab-1.tar.gz',
      scenario: 'lab',
      reason: 'unlink',
      createdAt: at,
      sizeBytes: 2048,
      branches: 2,
      damaged: false,
    });
  });

  it('names a damaged archive by its file when the scenario is unknown', () => {
    const r = recoveryFromWire(create(RecoverySchema, { name: 'x.tar.gz', damaged: true }));
    expect(r.scenario).toBe('x.tar.gz');
    expect(r.damaged).toBe(true);
  });
});
