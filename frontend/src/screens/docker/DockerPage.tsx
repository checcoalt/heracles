import { filterChip } from '../../features/lists/filterChip';
import { useCallback, useMemo, useState, type ReactNode } from 'react';
import {
  Button,
  EmptyState,
  Facts,
  FilterBar,
  PageHeader,
  Select,
  Table,
  Tabs,
  UsageBar,
  useToast,
  type ActiveFilter,
  type Column,
  type MenuEntry,
  type SelectOption,
  type UsageSegment,
} from '../../components';
import { formatBytes } from '../../format/bytes';
import { count as plural } from '../../format/plural';
import { BoxesIcon, DockerLogo, RefreshIcon, ScenariosIcon, SearchIcon, TrashIcon } from '../../icons';
import {
  containerColumns,
  IMAGE_COLUMNS,
  networkColumns,
  OWN_IMAGE_COLUMNS,
  VOLUME_COLUMNS,
} from './columns';
import { BulkRemoveDialog, CleanUpDialog, RemoveResourceDialog, type RemoveTarget } from './dialogs';
import {
  imageLabel,
  imageOf,
  isDangling,
  isStopped,
  KIND_TEXT,
  KINDS,
  matches,
  ownedBy,
  runsFor,
  shortDigest,
  summarize,
  type Owner,
} from './inventory';
import {
  DockerUnreachableError,
  type DockerInventory,
  type DockerKind,
  type HostContainer,
  type HostImage,
  type HostNetwork,
  type HostVolume,
  type PruneResult,
  type ScenarioRef,
} from './types';
import './DockerPage.css';
import { errorMessage } from '../../format/errorMessage';
import { LoadFailed, StaleNotice } from '../../features/loading/LoadFailed';
import { useQueryFilters } from '../../hooks/useQueryFilters';
import { useResource } from '../../hooks/useResource';
import { useReturnFocus } from '../../hooks/useReturnFocus';
import { NoMatches } from '../../features/lists/NoMatches';

export interface DockerPageProps {
  /** Lists the host's resources; DockerUnreachableError means the daemon, anything else the backend. */
  load: () => Promise<DockerInventory>;
  /** The scenarios, for the names and run state of Heracles' resources. */
  scenarios: readonly ScenarioRef[];
  /** Prunes one kind. */
  prune: (kind: DockerKind) => Promise<PruneResult>;
  /** Removes one resource. */
  remove: (kind: RemoveTarget['kind'], id: string) => Promise<void>;
}

const DEFAULT_CLEAN_UP: readonly DockerKind[] = ['containers', 'images', 'buildCache'];
const OWNERS: readonly SelectOption[] = [
  { value: '', label: 'All' },
  { value: 'heracles', label: 'Heracles' },
  { value: 'other', label: 'Other' },
];
/** The second filter of each listed kind: its label and choices. */
const STATE_FILTER: Record<RemoveTarget['kind'], { label: string; options: readonly SelectOption[] }> = {
  containers: {
    label: 'State',
    options: [
      { value: '', label: 'Any state' },
      { value: 'running', label: 'Running' },
      { value: 'stopped', label: 'Stopped' },
    ],
  },
  images: {
    label: 'Use',
    options: [
      { value: '', label: 'Any use' },
      { value: 'used', label: 'In use' },
      { value: 'unused', label: 'Unused' },
      { value: 'dangling', label: 'Dangling' },
    ],
  },
  volumes: {
    label: 'Use',
    options: [
      { value: '', label: 'Any use' },
      { value: 'used', label: 'In use' },
      { value: 'unused', label: 'Unused' },
    ],
  },
  networks: {
    label: 'Use',
    options: [
      { value: '', label: 'Any use' },
      { value: 'used', label: 'In use' },
      { value: 'unused', label: 'Unused' },
      { value: 'builtin', label: 'Built in' },
    ],
  },
};

/** The open tab and its filters as the address holds them. */
const FIRST_TAB = { tab: 'containers', q: '', owner: '', state: '' };
const ALLOWED = { tab: KINDS, owner: OWNERS.map((o) => o.value) };
const NONE: ReadonlySet<string> = new Set();

type Status = 'loading' | 'ready' | 'docker' | 'backend';

/**
 * The Docker page: how much space Docker takes on the host and what can be freed, then every
 * container, image, volume and network in its tab, with cleanup by kind or one resource at a time.
 */
export function DockerPage({ load, scenarios, prune, remove }: DockerPageProps) {
  const toast = useToast();
  const list = useResource(load);
  const { data: inv = null, setData: setInv, stale, refreshing, reload, failure } = list;
  // Docker itself being down is told apart from the backend being down.
  const status: Status =
    list.status === 'failed'
      ? list.error instanceof DockerUnreachableError
        ? 'docker'
        : 'backend'
      : list.status;
  // In the address, so a reload, Back or a shared link shows the same list.
  const [query, setQuery] = useQueryFilters(FIRST_TAB, ALLOWED);
  const tab = query.tab as DockerKind;
  /** Opens another kind's tab, without filters; the open one stays as it is. */
  const openTab = (kind: string) => {
    if (kind !== tab) setQuery({ ...FIRST_TAB, tab: kind });
  };
  const [busy, setBusy] = useState<ReadonlySet<string>>(new Set());
  const [selection, setSelection] = useState<Partial<Record<DockerKind, ReadonlySet<string>>>>({});
  const [bulk, setBulk] = useState<readonly RemoveTarget[] | null>(null);
  const [cleanUp, setCleanUp] = useState<readonly DockerKind[] | null>(null);
  const [removing, setRemoving] = useState<RemoveTarget | null>(null);
  const { remember, restore } = useReturnFocus(() =>
    document.querySelector<HTMLElement>('.sc-docker-panel .hs-table-wrap'),
  );

  const summary = useMemo(() => (inv ? summarize(inv) : null), [inv]);
  const byId = useMemo(() => new Map(scenarios.map((s) => [s.id, s])), [scenarios]);
  const running = useMemo(() => new Set(scenarios.filter((s) => s.running).map((s) => s.id)), [scenarios]);
  const scenario = useCallback(
    (id: string | undefined) => (id === undefined ? undefined : byId.get(id)),
    [byId],
  );

  /** Drops a removed resource from the inventory, until the next listing brings the new totals. */
  const drop = (t: RemoveTarget) => {
    setInv((cur) => {
      if (!cur) return cur;
      switch (t.kind) {
        case 'containers':
          return { ...cur, containers: cur.containers.filter((c) => c.id !== t.id) };
        case 'images':
          return { ...cur, images: cur.images.filter((i) => i.id !== t.id) };
        case 'volumes':
          return { ...cur, volumes: cur.volumes.filter((v) => v.name !== t.id) };
        case 'networks':
          return { ...cur, networks: cur.networks.filter((n) => n.id !== t.id) };
      }
    });
  };

  /**
   * Removes the targets one after the other, each row showing "Removing" until its turn ends, then
   * says in one toast what was removed and what was not.
   */
  const removeMany = async (targets: readonly RemoveTarget[]) => {
    setRemoving(null);
    setBulk(null);
    restore();
    const keys = targets.map((t) => `${t.kind}:${t.id}`);
    setBusy((b) => new Set([...b, ...keys]));
    const failed: { t: RemoveTarget; why: string }[] = [];
    for (const t of targets) {
      try {
        await remove(t.kind, t.id);
        drop(t);
      } catch (e) {
        failed.push({ t, why: errorMessage(e) });
      }
      setBusy((b) => {
        const next = new Set(b);
        next.delete(`${t.kind}:${t.id}`);
        return next;
      });
    }
    reload();
    const first = targets[0];
    if (!first) return;
    const { noun } = KIND_TEXT[first.kind];
    const done = targets.length - failed.length;
    const what = targets.length === 1 ? first.label : `${String(targets.length)} ${noun}`;
    const [firstFail] = failed;
    if (!firstFail) {
      toast({ tone: 'success', text: `Removed ${what}.` });
    } else if (targets.length === 1) {
      toast({ tone: 'danger', text: `Could not remove ${first.label}.`, detail: firstFail.why });
    } else {
      toast({
        tone: 'danger',
        text: `Removed ${String(done)} of ${String(targets.length)} ${noun}.`,
        detail: `Not removed: ${failed.map((x) => x.t.label).join(', ')}. ${firstFail.why}`,
      });
    }
  };

  const header = (
    <PageHeader
      title="Docker"
      summary="Every container, image, volume and network on this host"
      actions={
        status === 'ready' && (
          <>
            <Button label="Refresh" icon={RefreshIcon} busy={refreshing} onClick={reload} />
            <Button
              label="Clean up"
              variant="primary"
              icon={TrashIcon}
              onClick={() => {
                remember();
                setCleanUp(DEFAULT_CLEAN_UP);
              }}
            />
          </>
        )
      }
    />
  );

  if (status === 'docker' || status === 'backend') {
    return (
      <div className="hs-page">
        {header}
        <LoadFailed
          what="the Docker resources"
          reason={failure}
          onRetry={reload}
          {...(status === 'docker' && {
            dependency: {
              name: 'Docker',
              icon: DockerLogo,
              remedy: 'Start Docker, or add your user to the docker group, then retry.',
            },
          })}
        />
      </div>
    );
  }

  const loading = status === 'loading';
  /** A kind's list: its filters, its prune, and the table with every data state. */
  function panel<T>(
    kind: RemoveTarget['kind'],
    rows: readonly T[],
    columns: readonly Column<T>[],
    opts: {
      rowId: (r: T) => string;
      rowName: (r: T) => string;
      text: (r: T) => readonly (string | undefined)[];
      /** Whether a Heracles made it; left out for a kind that records no maker. */
      isHeracles?: (r: T) => boolean;
      state: (r: T, value: string) => boolean;
      /** The row as a removal target, with why it cannot be removed when it cannot. */
      target: (r: T) => RemoveTarget;
      /** Row menu entries before Remove. */
      extra?: (r: T) => readonly MenuEntry[];
      sort: string;
    },
  ): ReactNode {
    const { title, noun, one, prunes } = KIND_TEXT[kind];
    const sf = STATE_FILTER[kind];
    const search = kind === tab ? query.q : '';
    const owner = (kind === tab && opts.isHeracles ? query.owner : '') as Owner;
    const state = sf.options.find((o) => kind === tab && o.value === query.state)?.value ?? '';
    const q = search.trim().toLowerCase();
    const shown = rows.filter(
      (r) =>
        matches(q, ...opts.text(r)) &&
        (!opts.isHeracles || ownedBy(owner, opts.isHeracles(r))) &&
        (state === '' || opts.state(r, state)),
    );
    const selected = selection[kind] ?? NONE;
    const clear = () => {
      setQuery({ ...FIRST_TAB, tab: kind });
    };
    const active: ActiveFilter[] = [
      ...filterChip('owner', 'Owner', owner, OWNERS, () => {
        setQuery({ owner: '' });
      }),
      ...filterChip('state', sf.label, state, sf.options, () => {
        setQuery({ state: '' });
      }),
    ];
    return (
      <div className="sc-docker-panel">
        <FilterBar
          label={`Filter ${noun}`}
          search={search}
          onSearch={(next) => {
            setQuery({ q: next });
          }}
          searchLabel="Search"
          searchPlaceholder={kind === 'containers' ? 'Name, image, id or scenario' : 'Name or id'}
          filters={
            <>
              {opts.isHeracles && (
                <Select
                  label="Owner"
                  options={OWNERS}
                  value={owner}
                  onChange={(e) => {
                    setQuery({ owner: e.target.value });
                  }}
                />
              )}
              <Select
                label={sf.label}
                options={sf.options}
                value={state}
                onChange={(e) => {
                  setQuery({ state: e.target.value });
                }}
              />
            </>
          }
          active={active}
          onClearAll={clear}
          shown={shown.length}
          total={rows.length}
          noun={one}
          nounPlural={noun}
          countVisible={false}
        />
        <Table
          caption={title}
          columns={columns}
          rows={shown}
          rowId={opts.rowId}
          rowName={opts.rowName}
          defaultSort={{ column: opts.sort, direction: opts.sort === 'size' ? 'descending' : 'ascending' }}
          countLabel={(n) =>
            n === rows.length
              ? plural(n, one, noun)
              : `Showing ${String(n)} of ${String(rows.length)} ${noun}`
          }
          selected={selected}
          onSelectedChange={(ids) => {
            setSelection((all) => ({ ...all, [kind]: ids }));
          }}
          bulkActions={(ids) => (
            <Button
              label={`Remove ${String(ids.size)}`}
              variant="danger"
              size="sm"
              icon={TrashIcon}
              onClick={() => {
                remember();
                setBulk(shown.filter((r) => ids.has(opts.rowId(r))).map(opts.target));
              }}
            />
          )}
          actions={
            <Button
              label={`Prune ${prunes}`}
              size="sm"
              icon={TrashIcon}
              onClick={() => {
                remember();
                setCleanUp([kind]);
              }}
            />
          }
          rowActions={(r) => {
            const extra = opts.extra?.(r) ?? [];
            return [
              ...extra,
              ...(extra.length > 0 ? [{ kind: 'separator' as const }] : []),
              removeEntry(opts.target(r)),
            ];
          }}
          rowBusy={(r) => (busy.has(`${kind}:${opts.rowId(r)}`) ? 'Removing' : undefined)}
          state={loading ? 'loading' : 'ready'}
          empty={
            rows.length === 0 ? (
              <EmptyState icon={BoxesIcon} compact title={`No ${noun} on this host`} />
            ) : (
              <NoMatches what={noun} hidden={rows.length - shown.length} compact onClear={clear} />
            )
          }
        />
      </div>
    );
  }

  const removeEntry = (t: RemoveTarget): MenuEntry => ({
    kind: 'item',
    label: `Remove ${KIND_TEXT[t.kind].one}`,
    icon: TrashIcon,
    danger: true,
    ...(t.blocked ? { disabledReason: t.blocked } : {}),
    onSelect: () => {
      remember();
      setRemoving(t);
    },
  });

  const data = inv ?? {
    containers: [],
    images: [],
    ownImages: [],
    volumes: [],
    networks: [],
  };

  const containers = panel<HostContainer>('containers', data.containers, containerColumns(scenario), {
    rowId: (c) => c.id,
    rowName: (c) => c.name,
    text: (c) => [c.name, c.image, c.id, scenario(c.scenarioId)?.name, c.node],
    isHeracles: (c) => c.isHeracles,
    state: (c, v) => (v === 'running' ? !isStopped(c.state) : isStopped(c.state)),
    sort: 'size',
    target: (c) => {
      const sc = scenario(c.scenarioId);
      return {
        kind: 'containers',
        id: c.id,
        label: c.name,
        isHeracles: c.isHeracles,
        sizeBytes: c.sizeBytes,
        live: runsFor(c, running),
        ...(sc ? { scenario: sc } : {}),
        ...(c.node ? { node: c.node } : {}),
      };
    },
    extra: (c) => {
      const sc = scenario(c.scenarioId);
      return sc
        ? [{ kind: 'item', label: `Open ${sc.name}`, icon: ScenariosIcon, href: `/scenarios/${sc.id}` }]
        : [];
    },
  });

  // Those Heracles runs its nodes from, built or not, then every image of the host.
  const ownImages = (
    <Table
      caption="Images of Heracles"
      columns={OWN_IMAGE_COLUMNS}
      rows={data.ownImages.map((o) => ({ ...o, image: imageOf(o.ref, data.images) }))}
      rowId={(o) => o.id}
      rowName={(o) => o.ref}
      state={loading ? 'loading' : 'ready'}
    />
  );

  const images = panel<HostImage>('images', data.images, IMAGE_COLUMNS, {
    rowId: (i) => i.id,
    rowName: imageLabel,
    text: (i) => [...i.tags, i.id],
    isHeracles: (i) => i.isHeracles,
    state: (i, v) => (v === 'used' ? i.inUse : v === 'dangling' ? isDangling(i) : !i.inUse),
    sort: 'size',
    target: (i) => ({
      kind: 'images',
      id: i.id,
      label: imageLabel(i),
      isHeracles: i.isHeracles,
      sizeBytes: i.sizeBytes,
      ...(i.inUse ? { blocked: 'A container uses this image. Remove that container first.' } : {}),
    }),
    extra: (i) =>
      i.inUse
        ? [
            {
              kind: 'item',
              label: 'Show containers using it',
              icon: SearchIcon,
              description: 'Opens the Containers tab, searched for this image',
              onSelect: () => {
                setQuery({ ...FIRST_TAB, q: i.tags[0] ?? shortDigest(i.id) });
              },
            },
          ]
        : [],
  });

  const imagesTab = (
    <div className="sc-docker-images">
      {ownImages}
      {images}
    </div>
  );

  const volumes = panel<HostVolume>('volumes', data.volumes, VOLUME_COLUMNS, {
    rowId: (v) => v.name,
    rowName: (v) => v.name,
    text: (v) => [v.name, v.driver],
    state: (v, val) => (val === 'used' ? v.inUse : !v.inUse),
    sort: 'size',
    target: (v) => ({
      kind: 'volumes',
      id: v.name,
      label: v.name,
      sizeBytes: v.sizeBytes,
      ...(v.inUse ? { blocked: 'A container uses this volume. Remove that container first.' } : {}),
    }),
  });

  const networks = panel<HostNetwork>('networks', data.networks, networkColumns(scenario), {
    rowId: (n) => n.id,
    rowName: (n) => n.name,
    text: (n) => [n.name, n.driver, scenario(n.scenarioId)?.name],
    isHeracles: (n) => n.isHeracles,
    state: (n, v) =>
      v === 'builtin' ? n.builtin : v === 'used' ? !n.builtin && n.inUse : !n.builtin && !n.inUse,
    sort: 'name',
    target: (n) => {
      const blocked = n.builtin
        ? "Docker's own network; it cannot be removed."
        : n.inUse
          ? 'A live container is attached to this network. Stop that container first.'
          : n.scenarioId !== undefined && running.has(n.scenarioId)
            ? `${scenario(n.scenarioId)?.name ?? n.scenarioId} is running, and its stopped nodes need this network to start again.`
            : undefined;
      return {
        kind: 'networks',
        id: n.id,
        label: n.name,
        isHeracles: n.isHeracles,
        ...(blocked ? { blocked } : {}),
      };
    },
  });

  const cache = summary?.buildCache;
  const buildCache = (
    <div className="sc-docker-cache">
      <div className="sc-docker-cache__text">
        <Facts
          rows={[
            ['Size', loading || !cache ? 'Loading' : formatBytes(cache.sizeBytes ?? 0)],
            [
              'Reclaimable',
              loading || !cache
                ? 'Loading'
                : `${formatBytes(cache.reclaimableBytes ?? 0)}, what no build uses now`,
            ],
            ['Records', loading || !cache ? 'Loading' : String(cache.count)],
          ]}
        />
        <p className="sc-docker-text sc-docker-sub">
          The builder&apos;s cache is shared by every build on this host, so Heracles&apos; share cannot be
          told apart. Pruning it makes the next build of anything slower.
        </p>
      </div>
      <Button
        label="Prune build cache"
        icon={TrashIcon}
        onClick={() => {
          remember();
          setCleanUp(['buildCache']);
        }}
      />
    </div>
  );

  const segments: UsageSegment[] = summary
    ? [
        {
          id: 'images',
          label: 'Images',
          value: summary.images.sizeBytes,
          reclaimable: summary.images.reclaimableBytes ?? 0,
        },
        {
          id: 'buildCache',
          label: 'Build cache',
          value: summary.buildCache.sizeBytes,
          reclaimable: summary.buildCache.reclaimableBytes ?? 0,
        },
        {
          id: 'volumes',
          label: 'Volumes',
          value: summary.volumes.sizeBytes,
          reclaimable: summary.volumes.reclaimableBytes ?? 0,
        },
        {
          id: 'containers',
          label: 'Containers',
          value: summary.containers.sizeBytes,
          reclaimable: summary.containers.reclaimableBytes ?? 0,
        },
        {
          id: 'networks',
          label: 'Networks',
          value: null,
          detail: `${String(summary.networks.count)}, no disk size`,
        },
      ]
    : (['images', 'buildCache', 'volumes', 'containers', 'networks'] as const).map((k) => ({
        id: k,
        label: KIND_TEXT[k].title,
        value: 0,
      }));

  const count = (k: DockerKind) => (summary && k !== 'buildCache' ? { count: summary[k].count } : {});

  return (
    <div className="hs-page">
      {header}
      {stale && (
        <StaleNotice
          what="the inventory"
          asOf={stale.asOf}
          reason={stale.reason}
          refreshing={refreshing}
          onRetry={reload}
        />
      )}
      <UsageBar
        label="Space used by Docker"
        segments={segments}
        format={formatBytes}
        loading={loading}
        onSelect={openTab}
      />
      <Tabs
        label="Docker resources"
        selected={tab}
        onSelect={openTab}
        tabs={[
          { id: 'containers', label: 'Containers', ...count('containers'), panel: containers },
          { id: 'images', label: 'Images', ...count('images'), panel: imagesTab },
          { id: 'buildCache', label: 'Build cache', panel: buildCache },
          { id: 'volumes', label: 'Volumes', ...count('volumes'), panel: volumes },
          { id: 'networks', label: 'Networks', ...count('networks'), panel: networks },
        ]}
      />
      {cleanUp && summary && (
        <CleanUpDialog
          open
          onClose={() => {
            setCleanUp(null);
            restore();
          }}
          summary={summary}
          initial={cleanUp}
          prune={prune}
          onPruned={reload}
        />
      )}
      {bulk && (
        <BulkRemoveDialog
          open
          onClose={() => {
            setBulk(null);
            restore();
          }}
          targets={bulk}
          onConfirm={(removable) => {
            const kind = removable[0]?.kind;
            if (kind) setSelection((all) => ({ ...all, [kind]: NONE }));
            void removeMany(removable);
          }}
        />
      )}
      {removing && (
        <RemoveResourceDialog
          open
          onClose={() => {
            setRemoving(null);
            restore();
          }}
          target={removing}
          onConfirm={() => {
            void removeMany([removing]);
          }}
        />
      )}
    </div>
  );
}
