import { describe, expect, it } from 'vitest';
import { filterNodeTypes } from './filterNodeTypes';
import { SAMPLE_NODE_TYPES } from '../../features/nodeTypes/sampleNodeTypes';
import { toYaml } from '../../features/nodeTypes/yaml';

const all = { search: '', runtime: '' as const, category: '' };

describe('filterNodeTypes', () => {
  it('sorts by name and filters by runtime and function', () => {
    const names = filterNodeTypes(SAMPLE_NODE_TYPES, all).map((t) => t.name);
    expect(names).toEqual([...names].sort((a, b) => a.localeCompare(b)));
    expect(filterNodeTypes(SAMPLE_NODE_TYPES, { ...all, runtime: 'image' })).toHaveLength(3);
    expect(filterNodeTypes(SAMPLE_NODE_TYPES, { ...all, category: 'control' }).map((t) => t.id)).toEqual([
      'rtems',
      'zephyr',
    ]);
  });
  it('searches every word in names, ids and descriptions', () => {
    expect(filterNodeTypes(SAMPLE_NODE_TYPES, { ...all, search: 'ssh brute' }).map((t) => t.id)).toEqual([
      'weak-ssh-host',
    ]);
    expect(filterNodeTypes(SAMPLE_NODE_TYPES, { ...all, search: 'mikrotik_chr' })).toHaveLength(1);
    expect(filterNodeTypes(SAMPLE_NODE_TYPES, { ...all, search: 'nothing' })).toHaveLength(0);
  });
});

describe('toYaml', () => {
  it('writes a Dockerfile as a block and leaves empty fields out', () => {
    const t = SAMPLE_NODE_TYPES.find((x) => x.id === 'weak-ssh-host');
    if (!t) throw new Error('sample missing');
    const y = toYaml(t);
    expect(y).toContain('  dockerfile: |\n    FROM debian:12-slim\n');
    expect(y).toContain('published_ports:\n  - "2222:22/tcp"');
    expect(y).not.toContain('cmd:');
    expect(y).not.toContain('url:');
  });
  it('writes a logo icon by its stored name', () => {
    const t = SAMPLE_NODE_TYPES.find((x) => x.id === 'engineering-workstation');
    if (!t) throw new Error('sample missing');
    expect(toYaml(t)).toContain('  icon: si:debian\n');
  });
  it('quotes values that YAML would misread', () => {
    const t = SAMPLE_NODE_TYPES.find((x) => x.id === 'dvwa');
    if (!t) throw new Error('sample missing');
    expect(toYaml(t)).toContain('label: "DVWA (Damn Vulnerable Web App)"');
    // A port pair starting with a digit would read as a number in YAML 1.1.
    expect(toYaml(t)).toContain('  - "8080:80/tcp"');
  });
});
