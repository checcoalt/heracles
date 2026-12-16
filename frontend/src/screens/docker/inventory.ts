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

/** A container Docker's prune removes: one that is not running, paused or restarting. */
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
  return img.repository === '<none>' && img.tag === '<none>';
}

/** `repository:tag`, as lists and messages name an image. */
export function imageLabel(img: HostImage): string {
  return `${img.repository}:${img.tag}`;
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

/** Sums of a list's sizes, ignoring unknown (-1) ones. */
function total(sizes: readonly number[]): number {
  return sizes.reduce((s, n) => s + Math.max(0, n), 0);
}

/** Every kind's figures, computed from the inventory alone. */
export function summarize(inv: DockerInventory): Record<DockerKind, KindSummary> {
  const stopped = inv.containers.filter((c) => isStopped(c.state));
  const unusedImages = inv.images.filter((i) => !i.inUse);
  const unusedVolumes = inv.volumes.filter((v) => !v.inUse);
  return {
    containers: {
      count: inv.containers.length,
      sizeBytes: total(inv.containers.map((c) => c.sizeBytes)),
      reclaimableBytes: total(stopped.map((c) => c.sizeBytes)),
      prunable: stopped.length,
    },
    images: {
      count: inv.images.length,
      sizeBytes: total(inv.images.map((i) => i.sizeBytes)),
      reclaimableBytes: total(unusedImages.map((i) => i.sizeBytes)),
      prunable: unusedImages.length,
    },
    buildCache: {
      count: inv.buildCache.records,
      sizeBytes: inv.buildCache.sizeBytes,
      reclaimableBytes: inv.buildCache.reclaimableBytes,
      prunable: null,
    },
    volumes: {
      count: inv.volumes.length,
      sizeBytes: total(inv.volumes.map((v) => v.sizeBytes)),
      reclaimableBytes: total(unusedVolumes.map((v) => v.sizeBytes)),
      prunable: unusedVolumes.length,
    },
    networks: {
      count: inv.networks.length,
      sizeBytes: null,
      reclaimableBytes: null,
      prunable: inv.networks.filter((n) => !n.builtin && !n.inUse).length,
    },
  };
}

/** The inventory after a prune of `kind`, as the next listing would show it. */
export function afterPrune(inv: DockerInventory, kind: DockerKind): DockerInventory {
  switch (kind) {
    case 'containers':
      return { ...inv, containers: inv.containers.filter((c) => !isStopped(c.state)) };
    case 'images':
      return { ...inv, images: inv.images.filter((i) => i.inUse) };
    case 'volumes':
      return { ...inv, volumes: inv.volumes.filter((v) => v.inUse) };
    case 'networks':
      return { ...inv, networks: inv.networks.filter((n) => n.builtin || n.inUse) };
    case 'buildCache':
      return {
        ...inv,
        buildCache: {
          records: inv.buildCache.records,
          sizeBytes: inv.buildCache.sizeBytes - inv.buildCache.reclaimableBytes,
          reclaimableBytes: 0,
        },
      };
  }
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

/** The containers of a scenario that is running, which a removal would degrade. */
export function runsFor(c: HostContainer, running: ReadonlySet<string>): boolean {
  return c.scenarioId !== undefined && running.has(c.scenarioId) && !isStopped(c.state);
}
