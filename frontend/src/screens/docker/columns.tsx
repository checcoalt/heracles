import { Link } from 'react-router-dom';
import { Identifier, RelativeTime, StatusBadge, Tag, type Column } from '../../components';
import { formatBytes } from '../../format/bytes';
import { WarningIcon } from '../../icons';
import { containerStatus, imageLabel, isDangling, shortDigest } from './inventory';
import type {
  HostContainer,
  HostImage,
  HostNetwork,
  HostVolume,
  OwnImage,
  OwnImageId,
  ScenarioRef,
} from './types';

/** A machine name with a secondary line under it: a container's image, an image's short id. */
function Named({ name, sub }: { name: string; sub?: string }) {
  return (
    <div className="sc-docker-named">
      <Identifier value={name} copy={false} />
      {sub && <span className="sc-docker-sub">{sub}</span>}
    </div>
  );
}

/** The scenario a resource belongs to, as a link to its editor, and the node; otherwise who made it. */
function ScenarioCell({
  scenario,
  id,
  node,
  isHeracles,
}: {
  scenario: ScenarioRef | undefined;
  id: string | undefined;
  isHeracles: boolean;
  node?: string | undefined;
}) {
  if (id === undefined) return <Tag label={isHeracles ? 'Heracles' : 'Other'} tone="muted" />;
  return (
    <div className="sc-docker-scenario">
      <Link to={`/scenarios/${id}`}>{scenario?.name ?? id}</Link>
      {node && <code className="sc-docker-code sc-docker-sub">{node}</code>}
    </div>
  );
}

/** A size in its binary unit; an unknown one says so. */
function Size({ bytes }: { bytes: number }) {
  return bytes < 0 ? <Tag label="Unknown" tone="muted" /> : <>{formatBytes(bytes)}</>;
}

/** Heracles or another tool, for the Owner column. */
function Owner({ isHeracles }: { isHeracles: boolean }) {
  return isHeracles ? <Tag label="Heracles" /> : <Tag label="Other" tone="muted" />;
}

/** Whether a resource is used: the word, muted when it is not. */
function Use({ inUse }: { inUse: boolean }) {
  return inUse ? <Tag label="In use" /> : <Tag label="Unused" tone="muted" />;
}

type Lookup = (id: string | undefined) => ScenarioRef | undefined;

export function containerColumns(scenario: Lookup): readonly Column<HostContainer>[] {
  return [
    {
      id: 'name',
      header: 'Container',
      cell: (c) => <Named name={c.name} sub={c.image} />,
      sortValue: (c) => c.name,
    },
    {
      id: 'scenario',
      header: 'Scenario and node',
      priority: 'medium',
      cell: (c) => (
        <ScenarioCell
          scenario={scenario(c.scenarioId)}
          id={c.scenarioId}
          node={c.node}
          isHeracles={c.isHeracles}
        />
      ),
      sortValue: (c) => scenario(c.scenarioId)?.name,
    },
    {
      id: 'state',
      header: 'State',
      cell: (c) => (
        <div className="sc-docker-named">
          <StatusBadge status={containerStatus(c.state)} plain />
          <span className="sc-docker-sub">{c.status}</span>
        </div>
      ),
      sortValue: (c) => c.state,
    },
    {
      id: 'size',
      header: 'Size',
      numeric: true,
      cell: (c) => <Size bytes={c.sizeBytes} />,
      sortValue: (c) => c.sizeBytes,
    },
    {
      id: 'created',
      header: 'Created',
      priority: 'low',
      cell: (c) => <RelativeTime value={c.createdAt} />,
      sortValue: (c) => c.createdAt,
    },
  ];
}

export const IMAGE_COLUMNS: readonly Column<HostImage>[] = [
  {
    id: 'name',
    header: 'Image',
    cell: (i) => <Named name={imageLabel(i)} sub={shortDigest(i.id)} />,
    sortValue: imageLabel,
  },
  {
    id: 'use',
    header: 'Use',
    cell: (i) =>
      isDangling(i) ? <Tag label="Dangling" tone="warning" icon={WarningIcon} /> : <Use inUse={i.inUse} />,
    sortValue: (i) => (i.inUse ? 0 : isDangling(i) ? 2 : 1),
  },
  {
    id: 'owner',
    header: 'Owner',
    priority: 'medium',
    cell: (i) => <Owner isHeracles={i.isHeracles} />,
    sortValue: (i) => String(!i.isHeracles),
  },
  {
    id: 'size',
    header: 'Size',
    numeric: true,
    cell: (i) => <Size bytes={i.sizeBytes} />,
    sortValue: (i) => i.sizeBytes,
  },
  {
    id: 'created',
    header: 'Created',
    priority: 'low',
    cell: (i) => <RelativeTime value={i.createdAt} />,
    sortValue: (i) => i.createdAt,
  },
];

/** The nodes each image of Heracles runs. */
const RUNS: Record<OwnImageId, string> = {
  runner: 'Plants and controllers',
  openplc: 'OpenPLC nodes',
  network: 'Switches, routers (FRR), proxies and DNS',
  qemu: 'Virtual machines',
};

/** An image Heracles runs its nodes from, and the one of the host it is, once built. */
export interface OwnImageRow extends OwnImage {
  image: HostImage | undefined;
}

export const OWN_IMAGE_COLUMNS: readonly Column<OwnImageRow>[] = [
  {
    id: 'name',
    header: 'Image',
    cell: (o) => <Named name={o.ref} sub={RUNS[o.id]} />,
    sortValue: (o) => o.ref,
  },
  {
    id: 'state',
    header: 'State',
    cell: (o) =>
      o.image ? (
        <Tag label="Built" />
      ) : (
        <div className="sc-docker-named">
          <Tag label="Not built" tone="muted" />
          <span className="sc-docker-sub">Built by the first deploy that needs it</span>
        </div>
      ),
    sortValue: (o) => String(!o.image),
  },
  {
    id: 'size',
    header: 'Size',
    numeric: true,
    cell: (o) => o.image && <Size bytes={o.image.sizeBytes} />,
    sortValue: (o) => o.image?.sizeBytes,
  },
  {
    id: 'created',
    header: 'Created',
    priority: 'low',
    cell: (o) => o.image && <RelativeTime value={o.image.createdAt} />,
    sortValue: (o) => o.image?.createdAt,
  },
];

export const VOLUME_COLUMNS: readonly Column<HostVolume>[] = [
  { id: 'name', header: 'Volume', cell: (v) => <Named name={v.name} />, sortValue: (v) => v.name },
  {
    id: 'driver',
    header: 'Driver',
    priority: 'low',
    cell: (v) => <code className="sc-docker-code">{v.driver}</code>,
    sortValue: (v) => v.driver,
  },
  { id: 'use', header: 'Use', cell: (v) => <Use inUse={v.inUse} />, sortValue: (v) => String(!v.inUse) },
  {
    id: 'size',
    header: 'Size',
    numeric: true,
    cell: (v) => <Size bytes={v.sizeBytes} />,
    // The driver does not report it.
    sortValue: (v) => (v.sizeBytes < 0 ? undefined : v.sizeBytes),
  },
];

export function networkColumns(scenario: Lookup): readonly Column<HostNetwork>[] {
  return [
    { id: 'name', header: 'Network', cell: (n) => <Named name={n.name} />, sortValue: (n) => n.name },
    {
      id: 'scenario',
      header: 'Scenario',
      priority: 'medium',
      cell: (n) => (
        <ScenarioCell scenario={scenario(n.scenarioId)} id={n.scenarioId} isHeracles={n.isHeracles} />
      ),
      sortValue: (n) => scenario(n.scenarioId)?.name,
    },
    {
      id: 'driver',
      header: 'Driver',
      priority: 'low',
      cell: (n) => <code className="sc-docker-code">{n.driver}</code>,
      sortValue: (n) => n.driver,
    },
    {
      id: 'use',
      header: 'Use',
      cell: (n) => (n.builtin ? <Tag label="Built in" tone="muted" /> : <Use inUse={n.inUse} />),
      sortValue: (n) => (n.builtin ? 2 : n.inUse ? 0 : 1),
    },
  ];
}
