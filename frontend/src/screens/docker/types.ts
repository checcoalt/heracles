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
  /** A Heracles made it: this one, or another that shares the daemon. */
  isHeracles: boolean;
  /** What the container wrote over its image, in bytes. */
  sizeBytes: number;
  /** The scenario of this Heracles, and its node, that it runs for. */
  scenarioId?: string;
  node?: string;
}

export interface HostImage {
  id: string;
  /** Its `repository:tag` references; empty when untagged. */
  tags: readonly string[];
  /** The layers it shares with other images included. */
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
  /** A container, running or stopped, mounts it. */
  inUse: boolean;
}

export interface HostNetwork {
  id: string;
  name: string;
  driver: string;
  /** bridge, host and none: never pruned or removed. */
  builtin: boolean;
  /** A Heracles made it: this one, or another that shares the daemon. */
  isHeracles: boolean;
  /** A live container is attached; a stopped one does not hold its network. */
  inUse: boolean;
  /** The scenario of this Heracles it belongs to. */
  scenarioId?: string;
}

/** The images Heracles builds for its nodes, by their table in the configuration. */
export type OwnImageId = 'runner' | 'openplc' | 'network' | 'qemu';

/** One of them, with the `repository:tag` it is built as and run by. */
export interface OwnImage {
  id: OwnImageId;
  ref: string;
}

/** The disk space one kind takes, as the daemon measures it: a shared layer counts once. */
export interface DiskSpace {
  sizeBytes: number;
  /** What its prune would free. */
  reclaimableBytes: number;
}

/** Everything ListDockerResources returns, and the images this Heracles runs its nodes from. */
export interface DockerInventory {
  containers: readonly HostContainer[];
  images: readonly HostImage[];
  ownImages: readonly OwnImage[];
  volumes: readonly HostVolume[];
  networks: readonly HostNetwork[];
  buildCacheRecords: number;
  containerSpace: DiskSpace;
  imageSpace: DiskSpace;
  volumeSpace: DiskSpace;
  buildCacheSpace: DiskSpace;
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
