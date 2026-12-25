import type { LogLine } from '../../components';
import type { DeployLog, ScenarioSummary } from './types';
import { pretend } from '../../api/pretend';
import type { Removal, Risk } from './dialogs/Confirm';
import type { ImportCalls, RepositoryBrowse, TrashedScenario } from './dialogs/repositories';

const MIN = 60_000;
const HOUR = 60 * MIN;
const DAY = 24 * HOUR;

/** A time `ms` before now, as ISO 8601. */
function ago(ms: number): string {
  return new Date(Date.now() - ms).toISOString();
}

/** A failed deploy's log, for the deploy log drawer. */
export const SAMPLE_DEPLOY_LOG: readonly LogLine[] = [
  {
    time: '14:02:30.112',
    level: 'info',
    component: 'orchestration',
    message: 'deploy started',
    attrs: { scenario_id: 'ospf-routing', nodes: '8' },
  },
  {
    time: '14:02:30.418',
    level: 'info',
    component: 'deployment',
    message: 'image built',
    attrs: { image: 'heracles/frr:10.7.1' },
  },
  {
    time: '14:02:31.207',
    level: 'info',
    component: 'deployment',
    message: 'container started',
    attrs: { node: 'r1' },
  },
  {
    time: '14:02:31.640',
    level: 'warn',
    component: 'deployment',
    message: 'slow start',
    attrs: { node: 'r3', waited: '4s' },
  },
  {
    time: '14:02:32.004',
    level: 'error',
    component: 'deployment',
    message: 'container failed to start',
    attrs: { node: 'r2', error: 'bind 0.0.0.0:179: address already in use' },
  },
  {
    time: '14:02:33.551',
    level: 'error',
    component: 'orchestration',
    message: 'deploy failed',
    attrs: { reason: 'Router r2 did not start: port 179 is already in use on the host.' },
  },
];

/** Example scenarios for stories and tests; the names are the tutorials' kind. */
export const SAMPLE_SCENARIOS: readonly ScenarioSummary[] = [
  {
    id: 'swat-stage1',
    name: 'SWaT Stage 1',
    description: 'Raw water intake of the SWaT plant: PLC, HMI, historian and an ENIP attacker.',
    icon: 'Droplet',
    nodeTypes: [
      { type: 'plant', label: 'Plant', category: 'field', count: 3 },
      { type: 'openplc', label: 'OpenPLC', category: 'control', count: 3 },
      { type: 'scadabr', label: 'ScadaBR', category: 'services', count: 2 },
      { type: 'historian', label: 'Historian', category: 'services', count: 2 },
      { type: 'kali', label: 'Kali', category: 'attack', count: 1 },
      { type: 'suricata', label: 'Suricata', category: 'defense', count: 1 },
    ],
    links: 18,
    revision: 'r1',
    phase: 'running',
    updatedAt: ago(12 * MIN),
    github: 'heracles-cps/swat-stage1',
  },
  {
    id: 'dam-testbed',
    name: 'Dam testbed',
    description: 'Hydroelectric dam with spillway control, SCADA and a defended IT segment.',
    icon: 'Zap',
    nodeTypes: [
      { type: 'plant', label: 'Plant', category: 'field', count: 6 },
      { type: 'openplc', label: 'OpenPLC', category: 'control', count: 8 },
      { type: 'frr', label: 'FRR router', category: 'network', count: 4 },
      { type: 'workstation', label: 'Workstation', category: 'endpoints', count: 8 },
      { type: 'kali', label: 'Kali', category: 'attack', count: 3 },
      { type: 'suricata', label: 'Suricata', category: 'defense', count: 4 },
      { type: 'wireshark', label: 'Wireshark', category: 'debugging', count: 3 },
    ],
    links: 52,
    revision: 'r1',
    phase: 'running',
    updatedAt: ago(1 * HOUR + 5 * MIN),
    github: 'heracles-cps/dam-testbed',
  },
  {
    id: 'mqtt-bottling',
    name: 'MQTT bottling plant',
    description: 'Bottling line with an MQTT broker, two PLCs and a cloud dashboard.',
    icon: 'Cpu',
    nodeTypes: [
      { type: 'plant', label: 'Plant', category: 'field', count: 2 },
      { type: 'openplc', label: 'OpenPLC', category: 'control', count: 2 },
      { type: 'mosquitto', label: 'Mosquitto', category: 'services', count: 1 },
      { type: 'grafana', label: 'Grafana', category: 'services', count: 2 },
      { type: 'suricata', label: 'Suricata', category: 'defense', count: 1 },
    ],
    links: 11,
    revision: 'r1',
    phase: 'starting',
    updatedAt: ago(3 * HOUR),
    deploy: { step: 'Building images', done: 3, total: 8 },
  },
  {
    id: 'dnp3-substation',
    name: 'DNP3 substation',
    description: 'Distribution substation with outstations, a master and a protection relay.',
    icon: 'Zap',
    nodeTypes: [
      { type: 'dnp3-outstation', label: 'DNP3 outstation', category: 'control', count: 5 },
      { type: 'plant', label: 'Plant', category: 'field', count: 2 },
      { type: 'dnp3-master', label: 'DNP3 master', category: 'services', count: 2 },
      { type: 'kali', label: 'Kali', category: 'attack', count: 1 },
      { type: 'wireshark', label: 'Wireshark', category: 'debugging', count: 1 },
    ],
    links: 14,
    revision: 'r1',
    phase: 'stopped',
    updatedAt: ago(1 * DAY + 2 * HOUR),
    github: 'heracles-cps/dnp3-substation',
  },
  {
    id: 'ospf-routing',
    name: 'OSPF routing lab',
    description: 'Three FRR routers in OSPF area 0 with a route hijack exercise.',
    icon: 'Network',
    nodeTypes: [
      { type: 'frr', label: 'FRR router', category: 'network', count: 3 },
      { type: 'workstation', label: 'Workstation', category: 'endpoints', count: 2 },
      { type: 'kali', label: 'Kali', category: 'attack', count: 1 },
      { type: 'wireshark', label: 'Wireshark', category: 'debugging', count: 1 },
    ],
    links: 9,
    revision: 'r1',
    phase: 'failed',
    updatedAt: ago(1 * DAY + 6 * HOUR),
    failure: 'Router r2 did not start: port 179 is already in use on the host.',
  },
  {
    id: 'modbus-lab',
    name: 'Modbus lab',
    description: 'One PLC, one HMI and a Modbus TCP fuzzer.',
    icon: 'Cpu',
    nodeTypes: [
      { type: 'openplc', label: 'OpenPLC', category: 'control', count: 1 },
      { type: 'plant', label: 'Plant', category: 'field', count: 1 },
      { type: 'scadabr', label: 'ScadaBR', category: 'services', count: 1 },
      { type: 'fuzzer', label: 'Modbus fuzzer', category: 'attack', count: 1 },
      { type: 'caldera', label: 'Caldera', category: 'custom', count: 1 },
    ],
    links: 4,
    revision: 'r1',
    phase: 'paused',
    updatedAt: ago(3 * DAY),
  },
  {
    id: 'canbus-vehicle',
    name: 'CAN bus vehicle',
    icon: 'Car',
    nodeTypes: [
      { type: 'ecu', label: 'ECU', category: 'control', count: 4 },
      { type: 'can-replay', label: 'CAN replay', category: 'attack', count: 1 },
      { type: 'candump', label: 'candump', category: 'debugging', count: 1 },
    ],
    links: 5,
    revision: 'r1',
    phase: 'stopped',
    updatedAt: ago(5 * DAY),
  },
  {
    id: 'wifi-mesh-field-telemetry-with-a-rogue-access-point',
    name: 'Wi-Fi mesh field telemetry with a rogue access point and a long name',
    description:
      'Remote telemetry units over an 802.11s mesh with a rogue access point, a RADIUS server and a long description that does not fit.',
    icon: 'Wifi',
    nodeTypes: [
      { type: 'rtu', label: 'RTU', category: 'control', count: 3 },
      { type: 'freeradius', label: 'FreeRADIUS', category: 'services', count: 1 },
      { type: 'workstation', label: 'Workstation', category: 'endpoints', count: 1 },
      { type: 'rogue-ap', label: 'Rogue AP', category: 'attack', count: 1 },
      { type: 'suricata', label: 'Suricata', category: 'defense', count: 1 },
    ],
    links: 0,
    revision: 'r1',
    phase: 'stopped',
    updatedAt: ago(16 * DAY),
    github: 'heracles-cps/wifi-mesh',
  },
];

/** The scenarios the sample repositories hold on every branch. */
const REPO_SCENARIOS = ['scenarios/swat-stage2', 'scenarios/modbus-lab', 'labs/canbus'];

/**
 * Stand-in repository reads for stories and tests: any path or owner/name is a repository with
 * main and experiment-2, holding three scenarios; a path or name with "empty" holds none, one
 * with "missing" is not found.
 */
export function sampleRepositoryBrowse(): RepositoryBrowse {
  const missing = (what: string) => {
    if (what.includes('missing')) throw new Error(`${what} is not a Git repository Heracles can read.`);
  };
  const paths = (what: string) => ({ paths: what.includes('empty') ? [] : REPO_SCENARIOS, truncated: false });
  return {
    localRepositories: () =>
      Promise.resolve({ roots: ['/home/you/labs'], repositories: ['/home/you/labs/plants'] }),
    inspectLocal: async (path) => {
      await pretend(300);
      missing(path);
      return { path, head: 'main', branches: ['main', 'experiment-2'] };
    },
    localScenarios: async (path) => {
      await pretend(200);
      return paths(path);
    },
    inspectGitHub: async (owner, name) => {
      await pretend(400);
      missing(name);
      return { owner, name, defaultBranch: 'main', branches: ['main', 'experiment-2'], canPush: true };
    },
    gitHubScenarios: async (_owner, name) => {
      await pretend(200);
      return paths(name);
    },
  };
}

/** The deleted scenarios of the sample. */
const TRASH: readonly TrashedScenario[] = [
  {
    name: 'ospf-routing-20261211T101500Z-0123abcd',
    scenario: 'ospf-routing',
    deletedAt: new Date(Date.now() - 2 * DAY),
  },
  {
    name: 'mqtt-old-20261130T080000Z-4567cdef',
    scenario: 'mqtt-old',
    deletedAt: new Date(Date.now() - 14 * DAY),
  },
];

/**
 * Stand-in import calls: each waits as the backend would and succeeds, `added` records the new
 * scenario. The id "broken" fails, to show a refusal.
 */
export function sampleImportCalls(added: (id: string) => void = () => undefined): ImportCalls {
  const done = async (id: string, ms: number) => {
    await pretend(ms);
    if (id === 'broken')
      throw new Error('The scenarios folder is not writable. Check its permissions, then try again.');
    added(id);
  };
  let trash = TRASH;
  return {
    archiveLimit: () => Promise.resolve(64 * 1024 * 1024),
    importArchive: async (_file, id, progress) => {
      for (let p = 0; p <= 1; p += 0.25) {
        progress(p);
        await pretend(120);
      }
      await done(id, 200);
    },
    importLocal: (_from, id) => done(id, 800),
    importGitHub: (_from, id) => done(id, 1100),
    trash: async () => {
      await pretend(300);
      return trash;
    },
    restore: (_name, id) => done(id, 800),
    purge: async (name) => {
      await pretend(300);
      trash = trash.filter((t) => t.name !== name);
    },
    browse: sampleRepositoryBrowse(),
  };
}

/**
 * Stand-in calls for stories, tests and demos of the Scenarios page: each waits as the backend
 * would and succeeds. Creating the id "broken" fails, to show a refusal.
 */
export function sampleScenarioCalls(initial: readonly ScenarioSummary[] = SAMPLE_SCENARIOS) {
  // Kept between calls, so the list read after an action shows what it did.
  let scenarios = [...initial];
  const fresh = (id: string, name: string, from?: ScenarioSummary): ScenarioSummary => ({
    ...(from ?? { nodeTypes: [], links: 0 }),
    id,
    name,
    revision: 'r1',
    phase: 'stopped',
    updatedAt: new Date().toISOString(),
  });
  const set = (id: string, change: Partial<ScenarioSummary>) => {
    scenarios = scenarios.map((s) => (s.id === id ? { ...s, ...change } : s));
  };
  return {
    load: () => Promise.resolve<readonly ScenarioSummary[]>(scenarios),
    create: async (s: { id: string; name: string; description: string; icon: string }) => {
      await pretend();
      if (s.id === 'broken')
        throw new Error('The scenarios folder is not writable. Check its permissions, then try again.');
      scenarios = [
        {
          ...fresh(s.id, s.name),
          ...(s.description && { description: s.description }),
          ...(s.icon && { icon: s.icon }),
        },
        ...scenarios,
      ];
    },
    edit: async (s: Pick<ScenarioSummary, 'id'>, v: { description: string; icon: string }) => {
      await pretend(700);
      set(s.id, v);
    },
    duplicate: async (s: Pick<ScenarioSummary, 'id'>, copy: { id: string; name: string }) => {
      await pretend();
      const from = scenarios.find((x) => x.id === s.id);
      scenarios = [fresh(copy.id, copy.name, from), ...scenarios];
    },
    inspectRemoval: async (id: string): Promise<Removal> => {
      await pretend(800);
      const github = scenarios.find((s) => s.id === id)?.github;
      return { risks: sampleRisks(id, github), token: 't1', revision: 'r1' };
    },
    releaseSessions: () => pretend(300),
    remove: async (id: string) => {
      await pretend();
      scenarios = scenarios.filter((s) => s.id !== id);
    },
    exportArchive: () => pretend(1200),
    deploy: async (s: Pick<ScenarioSummary, 'id'>) => {
      await pretend(1500);
      set(s.id, { phase: 'running' });
    },
    stop: async (id: string) => {
      await pretend(700);
      set(id, { phase: 'stopped' });
    },
    resume: async (id: string) => {
      await pretend(300);
      set(id, { phase: 'running' });
    },
    /** A failed scenario has a log; the others have none yet. */
    deployLog: async (id: string): Promise<DeployLog | undefined> => {
      await pretend(300);
      if (scenarios.find((s) => s.id === id)?.phase !== 'failed') return undefined;
      return { text: '', lines: SAMPLE_DEPLOY_LOG };
    },
    saveDeployLog: () => undefined,
    imports: sampleImportCalls((id) => {
      if (!scenarios.some((s) => s.id === id)) scenarios = [fresh(id, id), ...scenarios];
    }),
  };
}

/** The risks of replacing or deleting `id` in the samples, from what the row knows. */
function sampleRisks(id: string, github?: string): Risk[] {
  const risks: Risk[] = [];
  if (github)
    risks.push({
      title: 'Unpublished branch',
      detail: `experiment-2 has 3 commits that are not on ${github}.`,
    });
  if (id.length % 2 === 0)
    risks.push({ title: 'Uncommitted changes', detail: '4 files changed since the last commit.' });
  if (id.includes('dam'))
    risks.push({
      title: 'Open in another browser',
      detail: 'An editing session on another device holds unsaved edits.',
    });
  return risks;
}
