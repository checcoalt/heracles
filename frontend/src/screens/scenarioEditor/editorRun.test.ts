import { describe, expect, it } from 'vitest';
import { isDeployed, libraryShown, terminalSummary, widthClassFor } from './editorRun';

describe('isDeployed', () => {
  it('holds from starting to stopping, not when stopped or failed', () => {
    expect(
      ['starting', 'running', 'pausing', 'paused', 'stopping'].every((p) => isDeployed(p as never)),
    ).toBe(true);
    expect(isDeployed('stopped')).toBe(false);
    expect(isDeployed('failed')).toBe(false);
  });
});

describe('terminalSummary', () => {
  it('counts nodes while deploying and tabs while running', () => {
    expect(terminalSummary({ phase: 'starting', progress: { done: 3, total: 8 }, record: false }, 1)).toBe(
      'Deploying, 3 of 8 nodes',
    );
    expect(terminalSummary({ phase: 'starting', record: false }, 0)).toBe('Deploying');
    expect(terminalSummary({ phase: 'running', record: false }, 1)).toBe('Running, 1 tab');
    expect(terminalSummary({ phase: 'paused', record: false }, 3)).toBe('Paused, 3 tabs');
  });

  it('says what appears there before the first deploy, and what is left after one', () => {
    expect(terminalSummary({ phase: 'stopped', record: false }, 0)).toMatch(/^No deployment yet/);
    expect(terminalSummary({ phase: 'stopped', record: false }, 2)).toBe('Stopped, 2 tabs from the last run');
  });

  it('names the failure, or a plain deploy failure when none came', () => {
    expect(
      terminalSummary(
        { phase: 'failed', record: false, failure: { title: 'Deploy failed at plc-1.', detail: '' } },
        1,
      ),
    ).toBe('Deploy failed at plc-1. Open the terminal for the log.');
    expect(terminalSummary({ phase: 'failed', record: false }, 1)).toBe(
      'The last run failed. Open the terminal for the log.',
    );
    expect(terminalSummary({ phase: 'stopping', record: false }, 1)).toBe('Stopping');
    expect(terminalSummary({ phase: 'pausing', record: false }, 1)).toBe('Pausing');
  });
});

describe('widthClassFor', () => {
  it('splits at 36, 48 and 68 em of the editor text', () => {
    expect(widthClassFor(575, 16)).toBe('compact');
    expect(widthClassFor(576, 16)).toBe('medium');
    expect(widthClassFor(767, 16)).toBe('medium');
    expect(widthClassFor(768, 16)).toBe('expanded');
    expect(widthClassFor(1087, 16)).toBe('expanded');
    expect(widthClassFor(1088, 16)).toBe('large');
    // At 200% text the same pixels are fewer em.
    expect(widthClassFor(1088, 32)).toBe('compact');
    expect(widthClassFor(1280, 32)).toBe('medium');
  });
});

describe('libraryShown', () => {
  it('shares the room with a panel only on large editors', () => {
    expect(libraryShown('large', true, true)).toBe(true);
    expect(libraryShown('expanded', true, true)).toBe(false);
    expect(libraryShown('medium', true, false)).toBe(true);
    expect(libraryShown('large', false, false)).toBe(false);
  });
});
