/** The five kinds of host Docker resource, in the order the page lists them. */
export type DockerKind = 'containers' | 'images' | 'buildCache' | 'volumes' | 'networks';

/** Docker's container states, as the daemon reports them. */
export type ContainerState = 'created' | 'running' | 'paused' | 'restarting' | 'removing' | 'exited' | 'dead';

export interface HostContainer {
  id: string;
  name: string;
  /** The image reference, or its digest when the image is untagged. */
  image: string;
  state: ContainerState;
  /** Docker's own words: "Up 2 hours", "Exited (137) 3 days ago". */
  status: string;
  createdAt: string;
  isHeracles: boolean;
  /** What the container wrote over its image, in bytes. */
  sizeBytes: number;
  /** The scenario and node it runs for, from its Heracles labels (planned API fields). */
  scenarioId?: string;
  node?: string;
}

export interface HostImage {
  id: string;
  repository: string;
  tag: string;
  sizeBytes: number;
  createdAt: string;
  isHeracles: boolean;
  /** A container, running or stopped, uses it. */
  inUse: boolean;
}

export interface HostVolume {
  name: string;
  driver: string;
  /** -1 when the driver does not report it. */
  sizeBytes: number;
  inUse: boolean;
  isHeracles: boolean;
  scenarioId?: string;
}

export interface HostNetwork {
  id: string;
  name: string;
  driver: string;
  /** bridge, host and none: never pruned or removed. */
  builtin: boolean;
  isHeracles: boolean;
  /** A container is attached (planned API field). */
  inUse: boolean;
  scenarioId?: string;
}

export interface BuildCache {
  records: number;
  sizeBytes: number;
  reclaimableBytes: number;
}

/** Everything ListDockerResources returns. */
export interface DockerInventory {
  containers: readonly HostContainer[];
  images: readonly HostImage[];
  volumes: readonly HostVolume[];
  networks: readonly HostNetwork[];
  buildCache: BuildCache;
}

/** The scenarios the page joins to Heracles' resources, for their name and whether they run. */
export interface ScenarioRef {
  id: string;
  name: string;
  running: boolean;
}

/** What a prune reclaimed. */
export interface PruneResult {
  deleted: number;
  reclaimedBytes: number;
}

/** The daemon itself cannot be reached, though the backend answers. */
export class DockerUnreachableError extends Error {
  override name = 'DockerUnreachableError';
}
