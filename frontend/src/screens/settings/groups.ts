import {
  ActivityIcon,
  CpuIcon,
  DeployIcon,
  ExperimentIcon,
  MonitorIcon,
  NetworkIcon,
  GitHubLogo,
  ServerIcon,
  StorageIcon,
  type IconComponent,
} from '../../icons';
import { SETTINGS } from './settingsSchema';
import type { SettingDef } from './types';

/** A part of a group drawn by its own component, not from SETTINGS. */
export type GroupPart = 'browser' | 'pins' | 'hardware' | 'github';

export interface SectionDef {
  /** The config.toml table, such as observer.model_proxy. */
  table: string;
  /** Its heading in the group; none for the group's main table. */
  title?: string;
  /** Explains the table, under its heading. */
  note?: string;
  settings: readonly SettingDef[];
}

export interface GroupDef {
  id: string;
  label: string;
  icon: IconComponent;
  /** One line under the group's heading. */
  summary: string;
  /** Drawn first, before the sections. */
  parts: readonly GroupPart[];
  sections: readonly SectionDef[];
}

/** The settings of one table, without the keys of its sub-tables. */
function table(name: string, title?: string, note?: string): SectionDef {
  const depth = name.split('.').length + 1;
  const settings = SETTINGS.filter((s) => s.key.startsWith(`${name}.`) && s.key.split('.').length === depth);
  return { table: name, settings, ...(title && { title }), ...(note && { note }) };
}

/** The page's groups, in navigation order. */
export const GROUPS: readonly GroupDef[] = [
  {
    id: 'interface',
    label: 'Interface',
    icon: MonitorIcon,
    summary: 'How this browser shows Heracles.',
    parts: ['browser'],
    sections: [],
  },
  {
    id: 'experiments',
    label: 'Experiments',
    icon: ExperimentIcon,
    summary: 'What the observer records during a run, and the model proxy actor nodes call.',
    parts: [],
    sections: [
      table('observer'),
      table(
        'observer.model_proxy',
        'Model proxy',
        'Actor nodes reach their model providers through this proxy. The providers and their failover order belong to each actor node: set them in the node inspector.',
      ),
    ],
  },
  {
    id: 'deployment',
    label: 'Deployment',
    icon: DeployIcon,
    summary: 'Node images, timeouts and limits, and the pinned inputs of the images Heracles builds.',
    parts: ['pins'],
    sections: [
      table('deployment'),
      table('deployment.images.runner', 'Node runner image'),
      table('deployment.images.qemu', 'QEMU image'),
      table('deployment.images.frr', 'FRR router image'),
      table('deployment.images.openplc', 'OpenPLC image'),
    ],
  },
  {
    id: 'media',
    label: 'Network media',
    icon: NetworkIcon,
    summary: 'Wireless, CAN, Ethernet conditioning and the signal loop.',
    parts: [],
    sections: [
      table('wireless', 'Wireless'),
      table('can', 'CAN bus'),
      table('ethernet', 'Ethernet'),
      table('signal', 'Signal loop'),
    ],
  },
  {
    id: 'hardware',
    label: 'Hardware in the loop',
    icon: CpuIcon,
    summary: 'The real ports and devices of this host that a scenario may attach.',
    parts: ['hardware'],
    sections: [table('hardware')],
  },
  {
    id: 'vcs',
    label: 'Git and GitHub',
    icon: GitHubLogo,
    summary: 'Local repositories, your GitHub account and the GitHub App that publishes scenarios.',
    parts: ['github'],
    sections: [table('vcs', 'Version control'), table('github', 'GitHub')],
  },
  {
    id: 'server',
    label: 'Server',
    icon: ServerIcon,
    summary: 'The API address, logging and the backend process.',
    parts: [],
    sections: [
      table('api', 'API'),
      table('logging', 'Logging'),
      table('orchestration', 'Orchestration'),
      table('shell', 'Terminals'),
      table('display', 'VM displays'),
    ],
  },
  {
    id: 'storage',
    label: 'Storage and limits',
    icon: StorageIcon,
    summary: 'Where Heracles keeps its files, and the size limits of imports and uploads.',
    parts: [],
    sections: [table('paths', 'Directories'), table('management', 'Imports and uploads')],
  },
  {
    id: 'diagnostics',
    label: 'Diagnostics',
    icon: ActivityIcon,
    summary: 'What the host checks look for, and how host usage is sampled.',
    parts: [],
    sections: [table('diagnostics', 'Host checks'), table('host_usage', 'Host usage')],
  },
];

/** The group a dotted key belongs to, for the search results and the save error. */
export function groupOfKey(key: string): GroupDef | undefined {
  if (key.startsWith('deployment.images.')) return GROUPS.find((g) => g.id === 'deployment');
  if (key.startsWith('hardware.')) return GROUPS.find((g) => g.id === 'hardware');
  return GROUPS.find((g) => g.sections.some((s) => s.settings.some((d) => d.key === key)));
}

/** The definition of a key, when it is a plain setting. */
export function settingOf(key: string): SettingDef | undefined {
  return SETTINGS.find((s) => s.key === key);
}
