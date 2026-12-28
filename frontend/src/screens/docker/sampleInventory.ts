import { pretend } from '../../api/pretend';
import { summarize } from './inventory';
import type { DockerInventory, DockerKind, PruneResult, ScenarioRef } from './types';

const MIB = 1024 ** 2;
const GIB = 1024 ** 3;
const HOUR = 3_600_000;
const DAY = 24 * HOUR;

/** An ISO time `ms` before now. */
function ago(ms: number): string {
  return new Date(Date.now() - ms).toISOString();
}

/** The scenarios the sample resources belong to. */
export const SAMPLE_SCENARIOS: readonly ScenarioRef[] = [
  { id: 'dam-testbed', name: 'Dam testbed', running: true },
  { id: 'swat-stage1', name: 'SWaT Stage 1', running: false },
];

/**
 * A host with a running scenario, one of its nodes stopped, the leftovers of a crashed one, a
 * network of another Heracles, and other tools' resources.
 */
export const SAMPLE_INVENTORY: DockerInventory = {
  containers: [
    {
      id: 'c1a9e3f07b21',
      name: 'heracles-swat-stage1-historian',
      image: 'heracles/node-runner:latest',
      state: 'exited',
      status: 'Exited (0) 3 days ago',
      createdAt: ago(3 * DAY),
      isHeracles: true,
      sizeBytes: 1.1 * GIB,
      scenarioId: 'swat-stage1',
      node: 'historian',
    },
    {
      id: 'c2b8d4e16a30',
      name: 'heracles-swat-stage1-plc1',
      image: 'heracles/openplc-runner:latest',
      state: 'exited',
      status: 'Exited (137) 3 days ago',
      createdAt: ago(3 * DAY),
      isHeracles: true,
      sizeBytes: 210 * MIB,
      scenarioId: 'swat-stage1',
      node: 'plc1',
    },
    {
      id: 'c3c7a5b25f49',
      name: 'postgres-dev',
      image: 'postgres:16',
      state: 'running',
      status: 'Up 5 days',
      createdAt: ago(5 * DAY),
      isHeracles: false,
      sizeBytes: 64 * MIB,
    },
    {
      id: 'c4d6f6a34e58',
      name: 'heracles-dam-testbed-plc1',
      image: 'heracles/openplc-runner:latest',
      state: 'running',
      status: 'Up 2 hours',
      createdAt: ago(2 * HOUR),
      isHeracles: true,
      sizeBytes: 48.2 * MIB,
      scenarioId: 'dam-testbed',
      node: 'plc1',
    },
    {
      id: 'c5e5a7f43d67',
      name: 'heracles-dam-testbed-hmi',
      image: 'heracles/node-runner:latest',
      state: 'running',
      status: 'Up 2 hours',
      createdAt: ago(2 * HOUR),
      isHeracles: true,
      sizeBytes: 12.1 * MIB,
      scenarioId: 'dam-testbed',
      node: 'hmi',
    },
    {
      id: 'c6f4b8e52c76',
      name: 'heracles-dam-testbed-router1',
      image: 'heracles/network:latest',
      state: 'running',
      status: 'Up 2 hours',
      createdAt: ago(2 * HOUR),
      isHeracles: true,
      sizeBytes: 3.4 * MIB,
      scenarioId: 'dam-testbed',
      node: 'router1',
    },
    {
      id: 'c7a3c9d61b85',
      name: 'portainer',
      image: 'portainer/portainer-ce:2.21',
      state: 'exited',
      status: 'Exited (2) 2 weeks ago',
      createdAt: ago(14 * DAY),
      isHeracles: false,
      sizeBytes: 2.3 * MIB,
    },
    {
      id: 'c8b2d0c70a94',
      name: 'heracles-dam-testbed-attacker',
      image: 'heracles/node-runner:latest',
      state: 'exited',
      status: 'Exited (0) 2 hours ago',
      createdAt: ago(2 * HOUR),
      isHeracles: true,
      sizeBytes: 0,
      scenarioId: 'dam-testbed',
      node: 'attacker',
    },
  ],
  ownImages: [
    { id: 'runner', ref: 'heracles/node-runner:latest' },
    { id: 'openplc', ref: 'heracles/openplc-runner:latest' },
    { id: 'network', ref: 'heracles/network:latest' },
    { id: 'qemu', ref: 'heracles/qemu-runner:latest' },
  ],
  images: [
    {
      id: 'sha256:a41f0c92e7b1d3',
      tags: ['heracles/qemu-runner:latest'],
      sizeBytes: 3.9 * GIB,
      createdAt: ago(4 * DAY),
      isHeracles: true,
      inUse: false,
    },
    {
      id: 'sha256:7c2d19ab03ee5f',
      tags: ['heracles/openplc-runner:latest'],
      sizeBytes: 2.2 * GIB,
      createdAt: ago(4 * DAY),
      isHeracles: true,
      inUse: true,
    },
    {
      id: 'sha256:0be3a87f51c4a2',
      tags: [],
      sizeBytes: 2.1 * GIB,
      createdAt: ago(4 * DAY),
      isHeracles: true,
      inUse: false,
    },
    {
      id: 'sha256:e19a6d07c2b8c1',
      tags: ['heracles/network:latest'],
      sizeBytes: 1.4 * GIB,
      createdAt: ago(4 * DAY),
      isHeracles: true,
      inUse: true,
    },
    {
      id: 'sha256:5d8e2f4a9c31b7',
      tags: ['heracles/node-runner:latest'],
      sizeBytes: 1.2 * GIB,
      createdAt: ago(4 * DAY),
      isHeracles: true,
      inUse: true,
    },
    {
      id: 'sha256:f3c901bd7e22d8',
      tags: ['nvidia/cuda:12.6.2-base'],
      sizeBytes: 1.1 * GIB,
      createdAt: ago(60 * DAY),
      isHeracles: false,
      inUse: false,
    },
    {
      id: 'sha256:9a17e0c3b5d4e6',
      tags: ['postgres:16'],
      sizeBytes: 438 * MIB,
      createdAt: ago(21 * DAY),
      isHeracles: false,
      inUse: true,
    },
    {
      id: 'sha256:2e4c6a8b0d1f39',
      tags: ['portainer/portainer-ce:2.21'],
      sizeBytes: 312 * MIB,
      createdAt: ago(30 * DAY),
      isHeracles: false,
      inUse: true,
    },
  ],
  volumes: [
    { name: 'postgres-dev-data', driver: 'local', sizeBytes: 2.9 * GIB, inUse: true },
    { name: 'grafana-data', driver: 'local', sizeBytes: 410 * MIB, inUse: true },
    { name: '4f1d9a7c2e8b6035a1c7', driver: 'local', sizeBytes: 120 * MIB, inUse: true },
    { name: 'portainer-data', driver: 'local', sizeBytes: 96 * MIB, inUse: false },
    { name: '9b20c7e4d1f8a35c6e02', driver: 'local', sizeBytes: 8 * MIB, inUse: true },
    { name: 'lab-share', driver: 'nfs', sizeBytes: -1, inUse: false },
  ],
  networks: [
    { id: 'n01', name: 'bridge', driver: 'bridge', builtin: true, isHeracles: false, inUse: true },
    { id: 'n02', name: 'host', driver: 'host', builtin: true, isHeracles: false, inUse: false },
    { id: 'n03', name: 'none', driver: 'null', builtin: true, isHeracles: false, inUse: false },
    {
      id: 'n04',
      name: 'heracles-dam-testbed-ot',
      driver: 'bridge',
      builtin: false,
      isHeracles: true,
      inUse: true,
      scenarioId: 'dam-testbed',
    },
    {
      id: 'n05',
      name: 'heracles-dam-testbed-it',
      driver: 'bridge',
      builtin: false,
      isHeracles: true,
      inUse: true,
      scenarioId: 'dam-testbed',
    },
    {
      id: 'n06',
      name: 'heracles-dam-testbed-dmz',
      driver: 'bridge',
      builtin: false,
      isHeracles: true,
      inUse: true,
      scenarioId: 'dam-testbed',
    },
    {
      id: 'n07',
      name: 'heracles-swat-stage1-l1',
      driver: 'bridge',
      builtin: false,
      isHeracles: true,
      inUse: false,
      scenarioId: 'swat-stage1',
    },
    {
      id: 'n08',
      name: 'heracles-9f3c21aa-dam-testbed-net',
      driver: 'bridge',
      builtin: false,
      isHeracles: true,
      inUse: false,
    },
    { id: 'n09', name: 'dev_default', driver: 'bridge', builtin: false, isHeracles: false, inUse: true },
    {
      id: 'n10',
      name: 'portainer_default',
      driver: 'bridge',
      builtin: false,
      isHeracles: false,
      inUse: false,
    },
    { id: 'n11', name: 'kind', driver: 'bridge', builtin: false, isHeracles: false, inUse: false },
  ],
  buildCacheRecords: 412,
  containerSpace: { sizeBytes: 1.42 * GIB, reclaimableBytes: 2.3 * MIB },
  imageSpace: { sizeBytes: 9.8 * GIB, reclaimableBytes: 5.6 * GIB },
  volumeSpace: { sizeBytes: 3.5 * GIB, reclaimableBytes: 96 * MIB },
  buildCacheSpace: { sizeBytes: 14.9 * GIB, reclaimableBytes: 11.1 * GIB },
};

const NO_SPACE = { sizeBytes: 0, reclaimableBytes: 0 };

/** A host where Docker holds nothing yet but its own networks. */
export const EMPTY_INVENTORY: DockerInventory = {
  containers: [],
  images: [],
  ownImages: SAMPLE_INVENTORY.ownImages,
  volumes: [],
  networks: SAMPLE_INVENTORY.networks.filter((n) => n.builtin),
  buildCacheRecords: 0,
  containerSpace: NO_SPACE,
  imageSpace: NO_SPACE,
  volumeSpace: NO_SPACE,
  buildCacheSpace: NO_SPACE,
};

/**
 * Stand-in calls for stories, tests and demos: `inventory` after no wait, a prune that reports
 * what that inventory could free, and a removal that takes a moment and shows in the next listing.
 */
export function sampleDockerCalls(inventory: DockerInventory = SAMPLE_INVENTORY): {
  load: () => Promise<DockerInventory>;
  scenarios: readonly ScenarioRef[];
  prune: (kind: DockerKind) => Promise<PruneResult>;
  remove: (kind: DockerKind, id: string) => Promise<void>;
} {
  const removed = new Set<string>();
  const left = <T extends { id: string }>(rows: readonly T[]) => rows.filter((r) => !removed.has(r.id));
  return {
    load: () =>
      Promise.resolve({
        ...inventory,
        containers: left(inventory.containers),
        images: left(inventory.images),
        volumes: inventory.volumes.filter((v) => !removed.has(v.name)),
        networks: left(inventory.networks),
      }),
    scenarios: SAMPLE_SCENARIOS,
    prune: async (kind) => {
      await pretend(1200);
      const s = summarize(inventory)[kind];
      return { deleted: s.prunable ?? 0, reclaimedBytes: s.reclaimableBytes ?? 0 };
    },
    remove: async (_kind, id) => {
      await pretend(900);
      removed.add(id);
    },
  };
}
