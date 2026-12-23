import { create } from '@bufbuild/protobuf';
import { timestampFromDate } from '@bufbuild/protobuf/wkt';
import { describe, expect, it } from 'vitest';
import { SummarySchema } from './generated/heracles/v1/control_pb';
import { RemovalReportSchema } from './generated/heracles/v1/vcs_pb';
import { EditingCanvasState } from './generated/heracles/v1/editing_pb';
import { isLive, removalFromWire, summaryFromWire } from './scenarios';

describe('summaryFromWire', () => {
  it('maps a failed scenario with its mix, its repository and when it changed', () => {
    const s = summaryFromWire(
      create(SummarySchema, {
        id: 'ospf-lab',
        name: 'OSPF routing lab',
        description: 'Three routers.',
        icon: 'Network',
        linkCount: 4,
        revision: 'abc',
        nodeTypes: [{ type: 'frr', category: 'network', count: 3 }],
        phase: 'failed',
        failure: 'Router r2 did not start.',
        updatedAt: timestampFromDate(new Date('2026-12-15T10:00:00Z')),
        githubRepository: { owner: 'heracles-cps', name: 'ospf-lab' },
      }),
    );
    expect(s).toEqual({
      id: 'ospf-lab',
      name: 'OSPF routing lab',
      description: 'Three routers.',
      icon: 'Network',
      nodeTypes: [{ type: 'frr', label: 'frr', category: 'network', count: 3 }],
      links: 4,
      revision: 'abc',
      phase: 'failed',
      updatedAt: '2026-12-15T10:00:00.000Z',
      github: 'heracles-cps/ospf-lab',
      failure: 'Router r2 did not start.',
    });
  });

  it('names a scenario by its id when it has no name, and leaves out what is absent', () => {
    const s = summaryFromWire(create(SummarySchema, { id: 'bare', phase: 'stopped' }));
    expect(s.name).toBe('bare');
    expect(s).not.toHaveProperty('description');
    expect(s).not.toHaveProperty('github');
    expect(s).not.toHaveProperty('failure');
    expect(s).not.toHaveProperty('loadError');
    expect(s.updatedAt).toBe(new Date(0).toISOString());
  });

  it('says why a scenario cannot be read', () => {
    const loadError = 'node "n": unknown type "gone"';
    expect(summaryFromWire(create(SummarySchema, { id: 'x', loadError })).loadError).toBe(loadError);
  });

  it('shows a phase it does not know as stopped', () => {
    expect(summaryFromWire(create(SummarySchema, { id: 'x', phase: 'hibernating' })).phase).toBe('stopped');
  });
});

describe('isLive', () => {
  it('counts every phase that still holds containers, paused included', () => {
    for (const phase of ['starting', 'running', 'pausing', 'paused', 'stopping'])
      expect(isLive(phase)).toBe(true);
    expect(isLive('stopped')).toBe(false);
    expect(isLive('failed')).toBe(false);
  });
});

describe('removalFromWire', () => {
  it('lists unpublished and uncommitted work as what is lost', () => {
    const r = removalFromWire(
      create(RemovalReportSchema, {
        revision: 'r7',
        token: 't',
        linked: true,
        recoveryDir: '/home/u/.heracles/recoveries',
        branches: [{ name: 'main' }, { name: 'experiment', unpublished: 3 }],
        uncommitted: [{ path: 'a' }],
        editingSessions: [{ sessionId: 'mine', requester: true }],
      }),
    );
    expect(r).toEqual({
      risks: [
        { title: 'Unpublished branch', detail: 'experiment has 3 commits that are not published.' },
        { title: 'Uncommitted changes', detail: '1 file changed since the last commit.' },
      ],
      token: 't',
      revision: 'r7',
    });
  });

  it('says why the backend would refuse, most blocking reason first', () => {
    const open = removalFromWire(
      create(RemovalReportSchema, {
        editingSessions: [{ sessionId: 'other', reachable: true }],
        remotePending: true,
      }),
    );
    expect(open.refusal).toMatch(/^1 editing session on another device or tab is open/);
    expect(open.release).toBeUndefined();
    expect(removalFromWire(create(RemovalReportSchema, { remotePending: true })).refusal).toMatch(
      /still being verified/,
    );
    expect(removalFromWire(create(RemovalReportSchema, { linked: true })).refusal).toMatch(
      /No recovery folder/,
    );
    expect(removalFromWire(create(RemovalReportSchema, {})).refusal).toBeUndefined();
  });

  it('offers to release the sessions that no longer answer, saying when unsaved work goes', () => {
    const gone = removalFromWire(
      create(RemovalReportSchema, {
        editingSessions: [
          { sessionId: 'mine', requester: true, reachable: true },
          { sessionId: 'tab-2', generation: 4n, work: { canvas: EditingCanvasState.UNSAVED } },
        ],
      }),
    );
    expect(gone.refusal).toBe(
      '1 editing session on another device or tab no longer answers. Releasing gives up the changes not saved there. Release, then delete.',
    );
    expect(gone.release).toEqual([{ session: 'tab-2', generation: 4n }]);
    const clean = removalFromWire(
      create(RemovalReportSchema, {
        editingSessions: [{ sessionId: 'a', work: { canvas: EditingCanvasState.SAVED } }, { sessionId: 'b' }],
      }),
    );
    expect(clean.refusal).toBe(
      '2 editing sessions on another device or tab no longer answer. Release, then delete.',
    );
    expect(clean.release).toHaveLength(2);
  });
});
