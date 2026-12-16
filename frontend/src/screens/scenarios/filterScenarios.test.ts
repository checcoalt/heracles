import { describe, expect, it } from 'vitest';
import { filterScenarios, type ScenarioQuery } from './filterScenarios';
import { SAMPLE_SCENARIOS } from '../../features/scenarios/sampleScenarios';

const ALL: ScenarioQuery = { search: '', phases: [], types: [], sort: 'updated' };
const ids = (q: Partial<ScenarioQuery>) =>
  filterScenarios(SAMPLE_SCENARIOS, { ...ALL, ...q }).map((s) => s.id);

describe('filterScenarios', () => {
  it('keeps everything with no filter, most recently updated first', () => {
    expect(ids({})).toHaveLength(SAMPLE_SCENARIOS.length);
    expect(ids({})[0]).toBe('swat-stage1');
  });

  it('searches name, id and description, case ignored', () => {
    expect(ids({ search: 'SWAT' })).toEqual(['swat-stage1']);
    expect(ids({ search: 'ospf-routing' })).toEqual(['ospf-routing']);
    expect(ids({ search: 'bottling line' })).toEqual(['mqtt-bottling']);
  });

  it('requires every chosen type, not any of them', () => {
    expect(ids({ types: ['kali'] }).length).toBeGreaterThan(1);
    expect(ids({ types: ['kali', 'scadabr'] })).toEqual(['swat-stage1']);
    expect(ids({ types: ['freeradius', 'openplc'] })).toEqual([]);
  });

  it('filters by phase', () => {
    expect(ids({ phases: ['failed'] })).toEqual(['ospf-routing']);
  });

  it('sorts by name and by node count', () => {
    expect(ids({ sort: 'name' })[0]).toBe('canbus-vehicle');
    expect(ids({ sort: 'nodes' })[0]).toBe('dam-testbed');
  });
});
