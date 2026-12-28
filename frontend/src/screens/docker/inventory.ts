import type { Status } from '../../components';
import type { ContainerState, DockerInventory, DockerKind, HostContainer, HostImage } from './types';

/** How the page names each kind. */
export const KIND_TEXT: Record<DockerKind, { title: string; noun: string; one: string; prunes: string }> = {
  containers: { title: 'Containers', noun: 'containers', one: 'container', prunes: 'stopped containers' },
  images: { title: 'Images', noun: 'images', one: 'image', prunes: 'unused images' },
  buildCache: { title: 'Build cache', noun: 'records', one: 'record', prunes: 'build cache' },
  volumes: { title: 'Volumes', noun: 'volumes', one: 'volume', prunes: 'unused volumes' },
  networks: { title: 'Networks', noun: 'networks', one: 'network', prunes: 'unused networks' },
};

export const KINDS: readonly DockerKind[] = ['containers', 'images', 'buildCache', 'volumes', 'networks'];

/** A container that is not running, paused or restarting. */
export function isStopped(state: ContainerState): boolean {
  return state === 'exited' || state === 'created' || state === 'dead';
}

/** The StatusBadge for a Docker state; Docker's own status text says the rest. */
export function containerStatus(state: ContainerState): Status {
  switch (state) {
    case 'running':
      return 'running';
    case 'paused':
      return 'paused';
    case 'restarting':
      return 'degraded';
    case 'dead':
      return 'failed';
    case 'removing':
      return 'unknown';
    default:
      return 'stopped';
  }
}

/** Untagged, so an image prune takes it even without -a. */
export function isDangling(img: HostImage): boolean {
  return img.tags.length === 0;
}

/** Every `repository:tag` of an image, as lists and messages name it: a removal takes them all. */
export function imageLabel(img: HostImage): string {
  return img.tags.join(', ') || 'Untagged';
}

/** The image a reference names, among those of the host; one without a tag means `latest`, as for Docker. */
export function imageOf(ref: string, images: readonly HostImage[]): HostImage | undefined {
  // Docker lists the images of its own registry without its name.
  const name = ref.replace(/^docker\.io\/(library\/)?/, '');
  const tagged = /:[^/]*$/.test(name) ? name : `${name}:latest`;
  return images.find((i) => i.tags.includes(tagged));
}

/** Docker's short id: the digest without `sha256:`, cut to 12 characters. */
export function shortDigest(id: string): string {
  return id.replace(/^sha256:/, '').slice(0, 12);
}

/** One kind's figures for the usage bar, the tabs and the clean-up dialog. */
export interface KindSummary {
  count: number;
  /** null for networks, which take no disk space. */
  sizeBytes: number | null;
  /** What its prune would free; null when it cannot be told (networks). */
  reclaimableBytes: number | null;
  /** How many resources its prune would remove; null for the build cache. */
  prunable: number | null;
}

/** Every kind's figures: the daemon's totals, and how many of the listed resources a prune takes. */
export function summarize(inv: DockerInventory): Record<DockerKind, KindSummary> {
  return {
    containers: {
      count: inv.containers.length,
      ...inv.containerSpace,
      // A prune keeps what a scenario owns, of this Heracles or of another.
      prunable: inv.containers.filter((c) => isStopped(c.state) && !c.isHeracles).length,
    },
    images: {
      count: inv.images.length,
      ...inv.imageSpace,
      prunable: inv.images.filter((i) => !i.inUse).length,
    },
    buildCache: { count: inv.buildCacheRecords, ...inv.buildCacheSpace, prunable: null },
    volumes: {
      count: inv.volumes.length,
      ...inv.volumeSpace,
      prunable: inv.volumes.filter((v) => !v.inUse).length,
    },
    networks: {
      count: inv.networks.length,
      sizeBytes: null,
      reclaimableBytes: null,
      prunable: inv.networks.filter((n) => !n.builtin && !n.inUse && !n.isHeracles).length,
    },
  };
}

/** Who made a resource, for the Owner filter. */
export type Owner = '' | 'heracles' | 'other';

/** Whether `text` (already lower case) is in any of `fields`. */
export function matches(text: string, ...fields: readonly (string | undefined)[]): boolean {
  return text === '' || fields.some((f) => f?.toLowerCase().includes(text));
}

/** Whether a resource passes the Owner filter. */
export function ownedBy(owner: Owner, isHeracles: boolean): boolean {
  return owner === '' || (owner === 'heracles') === isHeracles;
}

/** Whether a container is a node of a scenario that is running, the node itself stopped or not. */
export function runsFor(c: HostContainer, running: ReadonlySet<string>): boolean {
  return c.scenarioId !== undefined && running.has(c.scenarioId);
}
