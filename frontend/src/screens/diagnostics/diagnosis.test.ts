import { describe, expect, it } from 'vitest';
import { busiestCore, cpuStreak, impactOf, joinWords, split, toItem, verdictOf } from './diagnosis';
import { PASSING_REPORT, SAMPLE_REPORT, sampleUsage } from './sampleDiagnostics';
import type { CheckResult } from './types';

const byId = (id: string): CheckResult => {
  const r = SAMPLE_REPORT.find((x) => x.id === id);
  if (!r) throw new Error(id);
  return r;
};

describe('diagnosis', () => {
  it('joins words as a sentence does', () => {
    expect(joinWords([])).toBe('');
    expect(joinWords(['a'])).toBe('a');
    expect(joinWords(['a', 'b'])).toBe('a and b');
    expect(joinWords(['a', 'b', 'c'])).toBe('a, b and c');
  });

  it('puts errors before warnings, and passing and info apart', () => {
    const { attention, passing } = split(SAMPLE_REPORT);
    expect(attention.map((r) => r.id)).toEqual(['net_admin', 'disk_space', 'kvm', 'wireless']);
    expect(passing).toHaveLength(8);
  });

  it('says what each outcome blocks, from the level and the scope', () => {
    expect(impactOf(byId('net_admin'))).toBe('Blocks every deploy.');
    expect(impactOf(byId('kvm'))).toBe('Blocks only scenarios with vm nodes.');
    expect(impactOf(byId('wireless'))).toBe('Blocks only wifi scenarios.');
    expect(impactOf(byId('disk_space'))).toMatch(/^Deploys still run/);
    expect(impactOf(byId('docker'))).toBeUndefined();
  });

  it('names the first error and the scoped warnings in the verdict', () => {
    expect(verdictOf(SAMPLE_REPORT)).toEqual({
      tone: 'danger',
      title: '1 problem blocks every deploy',
      text: 'Fix Host network privilege first. Scenarios with vm nodes and wifi scenarios also need attention and Free disk space warns.',
    });
  });

  it('is ready except the scoped warnings when nothing fails', () => {
    const v = verdictOf(SAMPLE_REPORT.filter((r) => r.status !== 'error' && r.id !== 'disk_space'));
    expect(v.tone).toBe('warning');
    expect(v.title).toBe('Ready, except scenarios with vm nodes and wifi scenarios');
  });

  it('is ready to deploy when everything passed, counting the informational checks', () => {
    expect(verdictOf(PASSING_REPORT)).toEqual({
      tone: 'success',
      title: 'Ready to deploy',
      text: 'Every node kind can run on this host. 10 checks passed, 2 informational.',
    });
  });

  it('drops the informational scope tag and shows a running check as checking', () => {
    expect(toItem(byId('images'), false).scope).toBeUndefined();
    expect(toItem(byId('kvm'), false).scope).toBe('vm nodes');
    const running = toItem(byId('net_admin'), true);
    expect(running.status).toBe('checking');
    expect(running.remedy).toBeDefined();
  });

  it('counts CPU samples above the threshold in a row', () => {
    const high = { ...sampleUsage(1), cpuPercent: 95 };
    const low = { ...sampleUsage(1), cpuPercent: 20 };
    expect(cpuStreak(cpuStreak(0, high), high)).toBe(2);
    expect(cpuStreak(2, low)).toBe(0);
  });

  it('finds the busiest core', () => {
    expect(busiestCore([3, 9, 4])).toEqual({ index: 1, percent: 9 });
    expect(busiestCore([])).toBeUndefined();
  });
});
