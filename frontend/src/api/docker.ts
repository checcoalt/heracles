import {
  DockerUnreachableError,
  type ContainerState,
  type DiskSpace,
  type DockerInventory,
  type DockerKind,
  type OwnImageId,
  type PruneResult,
} from '../screens/docker/types';
import { ConnectError } from '@connectrpc/connect';
import { controlClient } from './client';
import { call, toApiError } from './errors';
import {
  Dependency,
  DependencyUnavailableSchema,
  DockerResourceKind,
  type DockerSpace,
  type ListDockerResourcesResponse,
} from './generated/heracles/v1/control_pb';

const STATES: readonly ContainerState[] = [
  'created',
  'running',
  'paused',
  'restarting',
  'removing',
  'exited',
  'dead',
];

const KIND: Record<DockerKind, DockerResourceKind> = {
  containers: DockerResourceKind.CONTAINERS,
  images: DockerResourceKind.IMAGES,
  buildCache: DockerResourceKind.BUILD_CACHE,
  volumes: DockerResourceKind.VOLUMES,
  networks: DockerResourceKind.NETWORKS,
};

/** The images Heracles builds, in the order the page lists them. */
const OWN_IMAGES: readonly OwnImageId[] = ['runner', 'openplc', 'network', 'qemu'];

/** A Docker timestamp, in seconds since the epoch, as ISO 8601. */
function isoSeconds(seconds: bigint): string {
  return new Date(Number(seconds) * 1000).toISOString();
}

/** The space one kind takes; an absent message is no space. */
function spaceFromWire(s: DockerSpace | undefined): DiskSpace {
  return { sizeBytes: Number(s?.sizeBytes ?? 0n), reclaimableBytes: Number(s?.reclaimableBytes ?? 0n) };
}

/**
 * The host's Docker resources as the page reads them. A resource names its scenario, and a
 * container its node, only when it belongs to one of this Heracles: an empty name stays absent. `config`
 * is the running configuration, which names the images Heracles builds.
 */
export function inventoryFromWire(
  r: ListDockerResourcesResponse,
  config: Readonly<Record<string, string>>,
): DockerInventory {
  return {
    containers: r.containers.map((c) => ({
      id: c.id,
      name: c.name,
      image: c.image,
      // A state this client does not know is shown as stopped rather than as running.
      state: STATES.find((s) => s === c.state) ?? 'exited',
      status: c.status,
      createdAt: isoSeconds(c.createdAt),
      isHeracles: c.isHeracles,
      sizeBytes: Number(c.sizeBytes),
      ...(c.scenarioId && { scenarioId: c.scenarioId }),
      ...(c.node && { node: c.node }),
    })),
    images: r.images.map((i) => ({
      id: i.id,
      tags: i.tags,
      sizeBytes: Number(i.sizeBytes),
      createdAt: isoSeconds(i.createdAt),
      isHeracles: i.isHeracles,
      inUse: i.inUse,
    })),
    ownImages: OWN_IMAGES.flatMap((id) => {
      const ref = config[`deployment.images.${id}.image`];
      return ref ? [{ id, ref }] : [];
    }),
    volumes: r.volumes.map((v) => ({
      name: v.name,
      driver: v.driver,
      sizeBytes: Number(v.sizeBytes),
      inUse: v.inUse,
    })),
    networks: r.networks.map((n) => ({
      id: n.id,
      name: n.name,
      driver: n.driver,
      builtin: n.builtin,
      isHeracles: n.isHeracles,
      inUse: n.inUse,
      ...(n.scenarioId && { scenarioId: n.scenarioId }),
    })),
    buildCacheRecords: r.buildCacheRecords,
    containerSpace: spaceFromWire(r.containerSpace),
    imageSpace: spaceFromWire(r.imageSpace),
    volumeSpace: spaceFromWire(r.volumeSpace),
    buildCacheSpace: spaceFromWire(r.buildCacheSpace),
  };
}

/** True for the error the backend sends when it could not reach the Docker daemon. */
export function dockerIsDown(e: unknown): e is ConnectError {
  return (
    e instanceof ConnectError &&
    e.findDetails(DependencyUnavailableSchema).some((d) => d.dependency === Dependency.DOCKER)
  );
}

/** The calls of the Docker page, as its props name them. */
export const dockerApi = {
  /**
   * Lists the host's resources. The backend marks a Docker daemon it could not reach with a
   * DependencyUnavailable detail; anything else is the backend's own failure.
   * @throws DockerUnreachableError for the daemon, ApiError for everything else.
   */
  load: async (): Promise<DockerInventory> => {
    try {
      const [resources, settings] = await Promise.all([
        controlClient.listDockerResources({}),
        controlClient.getConfig({}),
      ]);
      return inventoryFromWire(resources, settings.config?.running?.values ?? {});
    } catch (e) {
      if (dockerIsDown(e)) throw new DockerUnreachableError(e.rawMessage);
      throw toApiError(e);
    }
  },
  /** Prunes one kind and says what it freed. */
  prune: (kind: DockerKind): Promise<PruneResult> =>
    call(async () => {
      const r = await controlClient.pruneDocker({ kind: KIND[kind] });
      return { deleted: r.deleted, reclaimedBytes: Number(r.spaceReclaimedBytes) };
    }),
  /** Removes one resource; a volume goes by its name, the others by their id. */
  remove: (kind: Exclude<DockerKind, 'buildCache'>, id: string): Promise<void> =>
    call(async () => {
      await controlClient.removeDockerResource({ kind: KIND[kind], id });
    }),
};
