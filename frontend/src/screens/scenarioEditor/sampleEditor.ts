import {
  ActivityIcon,
  BoxesIcon,
  CpuIcon,
  DropletIcon,
  MonitorIcon,
  NetworkIcon,
  ServerIcon,
  StorageIcon,
  WifiIcon,
  ZapIcon,
} from '../../icons';
import type { EditorActions, LibraryType } from './types';
import type { HostUsage } from '../../hooks/useHostUsage';
import { pretend } from '../../api/pretend';
import type { EditingCalls } from '../../api/editing';
import type { OpenScenario } from '../../api/topology';
import { SAMPLE_SCENARIOS } from '../../features/scenarios/sampleScenarios';
import type { ScenarioSummary } from '../../features/scenarios/types';
import { SAMPLE_MODEL } from './canvas/sampleModel';
import { SourceRevisions } from '../../api/sourceRevisions';
import { SAMPLE_PROTOCOLS, sampleType, type SampleType } from './config/sampleConfig';

const ETH0 = { name: 'eth0', medium: 'ethernet' } as const;

const TYPES: readonly SampleType[] = [
  {
    id: 'level-sensor',
    name: 'Level sensor',
    category: 'field',
    icon: DropletIcon,
    description: 'A simulated tank level transmitter that serves its reading over Modbus TCP.',
    runtime: 'container',
    source: { label: 'Image', value: 'node-runner:3.14' },
    interfaces: [ETH0],
  },
  { id: 'pump', name: 'Pump', category: 'field', icon: ZapIcon },
  { id: 'flow-meter', name: 'Flow meter', category: 'field', icon: ActivityIcon },
  {
    id: 'openplc',
    name: 'OpenPLC',
    category: 'control',
    icon: CpuIcon,
    description:
      'An IEC 61131-3 soft PLC running OpenPLC, with a Modbus TCP server and a program you upload.',
    runtime: 'container',
    source: { label: 'Image', value: 'openplc-runner:3.0' },
    interfaces: [ETH0],
  },
  { id: 'modbus-plc', name: 'Modbus PLC', category: 'control', icon: CpuIcon },
  { id: 'router', name: 'Router', category: 'network', icon: NetworkIcon },
  { id: 'switch', name: 'Switch', category: 'network', icon: NetworkIcon },
  {
    id: 'access-point',
    name: 'Access point',
    category: 'network',
    icon: WifiIcon,
    description: 'A Wi-Fi access point on a simulated radio, bridged to its wired uplink.',
    runtime: 'container',
    source: { label: 'Build', value: 'runners/node-runner' },
    interfaces: [ETH0, { name: 'wlan0', medium: 'wifi', role: 'ap' }],
  },
  { id: 'lab-router', name: 'Lab router', category: 'network', icon: NetworkIcon, custom: true },
  { id: 'historian', name: 'Historian', category: 'services', icon: StorageIcon },
  { id: 'dns', name: 'DNS server', category: 'services', icon: ServerIcon },
  { id: 'hmi', name: 'HMI', category: 'engineering', icon: MonitorIcon },
  {
    id: 'eng-ws',
    name: 'Engineering workstation',
    category: 'engineering',
    icon: MonitorIcon,
    description: 'A full desktop virtual machine for the engineering tools that need one.',
    runtime: 'vm',
    source: { label: 'Disk image', value: 'eng-workstation.qcow2' },
    interfaces: [ETH0],
  },
  { id: 'kali', name: 'Kali attacker', category: 'attack', icon: BoxesIcon },
  { id: 'suricata', name: 'Suricata IDS', category: 'defense', icon: ActivityIcon },
  {
    id: 'caldera',
    name: 'Caldera',
    category: '',
    icon: BoxesIcon,
    custom: true,
    runtime: 'container',
    source: { label: 'Image', value: 'caldera:5.1' },
    interfaces: [ETH0],
  },
];

/** A slice of the built-in library plus two types of the user's own, for stories and tests. */
export const SAMPLE_LIBRARY: readonly LibraryType[] = TYPES.map(sampleType);

/** The nodes of the sample scenario per type, as the card's "In this scenario" reads them. */
export const SAMPLE_USAGE: Readonly<Record<string, readonly string[]>> = {
  openplc: ['openplc-1', 'openplc-2'],
  'level-sensor': ['level-sensor-1'],
};

/** The terminal samples, shared with the terminal dock's own stories. */
export { DEPLOYING_TABS, FAILED_TABS, RUNNING_TABS } from './terminal/sampleTerminal';

/** Actions that do nothing, for stories that show one state. */
export const NO_ACTIONS: EditorActions = {
  onBuild: () => undefined,
  onDeploy: () => undefined,
  onCancelDeploy: () => undefined,
  onPause: () => undefined,
  onResume: () => undefined,
  onStop: () => undefined,
  onRecordChange: () => undefined,
  onRetryConnection: () => undefined,
};

const GiB = 1024 ** 3;

/** A host that always reads the same, for stories and tests. */
export const SAMPLE_HOST = (): Promise<HostUsage> =>
  Promise.resolve({
    cpuPercent: 23,
    cores: [4, 11, 6, 71].map((percent, i) => ({ index: i + 2, percent })),
    memUsedBytes: 11 * GiB,
    memTotalBytes: 32 * GiB,
  });

/**
 * A stand-in for the editor's load, for stories, tests and demos: the sample canvas and library
 * for any scenario of the list, saved nowhere.
 */
export function sampleEditorLoad(scenarios: readonly ScenarioSummary[] = SAMPLE_SCENARIOS) {
  return (id: string): Promise<OpenScenario | undefined> => {
    const s = scenarios.find((x) => x.id === id);
    return Promise.resolve(s && sampleOpened(s));
  };
}

/** A scenario opened on the sample canvas, saved nowhere and changed by nobody else. */
export function sampleOpened(
  scenario: Pick<ScenarioSummary, 'id' | 'name' | 'phase' | 'failure'>,
): OpenScenario {
  return {
    scenario,
    run: scenario,
    session: scenario.id,
    revisions: new SourceRevisions(),
    revision: () => Promise.resolve('r1'),
    saveType: () => Promise.resolve(undefined),
    library: [...SAMPLE_LIBRARY],
    protocols: [...SAMPLE_PROTOCOLS],
    model: SAMPLE_MODEL,
    signals: () => Promise.resolve(new Map()),
    save: () => pretend(300),
    latest: () => Promise.resolve(undefined),
    rebase: (model) => ({ model, pending: false, changed: false }),
    watch: () => () => undefined,
  };
}

/** Editing-session calls that answer and record nothing, for stories and tests. */
export const SAMPLE_EDITING: EditingCalls = {
  open: () => Promise.resolve(),
  update: () => Promise.resolve(),
  touch: () => Promise.resolve(),
  close: () => Promise.resolve(),
};
