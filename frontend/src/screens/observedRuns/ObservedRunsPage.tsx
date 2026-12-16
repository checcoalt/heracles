import { useCallback, useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import {
  Button,
  EmptyState,
  FilterBar,
  PageHeader,
  Select,
  Table,
  Tag,
  UsageBar,
  useToast,
  type ActiveFilter,
  type Column,
  type MenuEntry,
  type SelectOption,
  type UsageSegment,
} from '../../components';
import { formatBytes } from '../../format/bytes';
import {
  CopyIcon,
  DownloadIcon,
  ExternalIcon,
  LogIcon,
  RefreshIcon,
  ScenariosIcon,
  TrashIcon,
} from '../../icons';
import { CleanUpRunsDialog, DeleteRunsDialog } from './dialogs';
import { DownloadList, useRunDownloads, type DownloadRun } from './downloads';
import {
  counted,
  durationMs,
  durationText,
  flagsOf,
  matchesOutcome,
  matchesSearch,
  matchesStarted,
  OUTCOME,
  outcomeOf,
  runKey,
  shortId,
  spaceByScenario,
  startedText,
  totalBytes,
  type OutcomeFilter,
} from './runs';
import type { DeleteResult, ObservedRun, RunRef, ScenarioRef } from './types';
import './ObservedRunsPage.css';
import { useQueryFilters } from '../../hooks/useQueryFilters';
import { LoadFailed, StaleNotice } from '../../features/loading/LoadFailed';
import { useResource } from '../../hooks/useResource';
import { NoMatches } from '../../features/lists/NoMatches';

export interface ObservedRunsPageProps {
  /** Lists every scenario's runs (ListObservedRuns with no scenario). */
  load: () => Promise<readonly ObservedRun[]>;
  /** The scenarios, for the names shown next to their runs. */
  scenarios: readonly ScenarioRef[];
  /** Deletes exactly these runs (DeleteObservedRuns with named refs). */
  deleteRuns: (refs: readonly RunRef[]) => Promise<DeleteResult>;
  /** Streams one run as a tar.gz (DownloadObservedRun). */
  downloadRun: DownloadRun;
  /** How often the list refreshes while a run is recording. */
  pollMs?: number;
}

const OUTCOMES: readonly SelectOption[] = [
  { value: '', label: 'Any outcome' },
  { value: 'recording', label: 'Recording' },
  { value: 'clean', label: 'Ended cleanly' },
  { value: 'problems', label: 'With problems' },
];

const STARTED: readonly SelectOption[] = [
  { value: '', label: 'Any time' },
  { value: '1', label: 'Last 24 hours' },
  { value: '7', label: 'Last 7 days' },
  { value: '30', label: 'Last 30 days' },
];

// A type alias, not an interface: the address-backed filters need a plain record of strings.
// eslint-disable-next-line @typescript-eslint/consistent-type-definitions
type Filters = {
  search: string;
  scenario: string;
  outcome: OutcomeFilter;
  started: string;
};

const NO_FILTERS: Filters = { search: '', scenario: '', outcome: '', started: '' };

/** The page of one run. */
export function runPath(r: RunRef): string {
  return `/observed-runs/${encodeURIComponent(r.scenarioId)}/${encodeURIComponent(r.runId)}`;
}

/** The outcome and the flags of a run, as Tags. */
export function OutcomeTags({ run }: { run: ObservedRun }) {
  const o = OUTCOME[outcomeOf(run)];
  return (
    <span className="sc-runs-tags">
      <Tag label={o.label} tone={o.tone} icon={o.icon} />
      {flagsOf(run).map((f) => (
        <Tag key={f.label} label={f.label} tone={f.tone} icon={f.icon} />
      ))}
    </span>
  );
}

/** A run still recording grows: the list is worth reading again while one is. */
function stillRecording(runs: readonly ObservedRun[]): boolean {
  return runs.some((r) => r.inProgress);
}

/**
 * Observed runs: every scenario's recorded runs in one table, newest first, with the space they
 * take by scenario. A run opens its own page; runs download whole, and are deleted one by one, by
 * selection or by age.
 */
export function ObservedRunsPage({
  load,
  scenarios,
  deleteRuns,
  downloadRun,
  pollMs = 5000,
}: ObservedRunsPageProps) {
  const toast = useToast();
  const {
    data: runs = null,
    setData: setRuns,
    status,
    failure,
    stale,
    refreshing,
    reload,
  } = useResource(load, pollMs, stillRecording);
  // The filters live in the address, so a reload, Back or a shared link shows the same list.
  const [filters, setFilters] = useQueryFilters<Filters>(NO_FILTERS);
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
  const [busy, setBusy] = useState<ReadonlySet<string>>(new Set());
  const [deleting, setDeleting] = useState<readonly ObservedRun[] | null>(null);
  const [cleanUp, setCleanUp] = useState(false);
  const { downloads, start, cancel } = useRunDownloads(downloadRun);
  const now = new Date();

  const names = useMemo(() => new Map(scenarios.map((s) => [s.id, s.name])), [scenarios]);
  const nameOf = useCallback((id: string) => names.get(id) ?? id, [names]);

  /** Deletes the runs in one request; their rows show "Deleting" until it answers. */
  const remove = async (targets: readonly ObservedRun[]) => {
    const keys = targets.map(runKey);
    setBusy((b) => new Set([...b, ...keys]));
    try {
      const result = await deleteRuns(targets.map(({ scenarioId, runId }) => ({ scenarioId, runId })));
      const gone = new Set(result.deleted.map(runKey));
      setRuns((cur) => cur?.filter((r) => !gone.has(runKey(r))) ?? cur);
      setSelected(new Set());
      setDeleting(null);
      setCleanUp(false);
      toast({
        tone: 'success',
        text: `Deleted ${counted(result.deleted.length, 'run')}.`,
        detail: `${formatBytes(result.reclaimedBytes)} freed.`,
      });
    } finally {
      setBusy((b) => new Set([...b].filter((k) => !keys.includes(k))));
    }
  };

  const copyId = (r: ObservedRun) => {
    void navigator.clipboard
      .writeText(r.runId)
      .then(() => {
        toast({ text: `Copied ${r.runId}.` });
      })
      .catch(() => {
        toast({
          tone: 'danger',
          text: 'Could not copy the run id.',
          detail: 'The browser refused the clipboard.',
        });
      });
  };

  const header = (
    <PageHeader
      title="Observed runs"
      summary={
        runs
          ? runs.length === 0
            ? 'What the observer recorded for each deploy'
            : `${counted(runs.length, 'run')} in ${counted(new Set(runs.map((r) => r.scenarioId)).size, 'scenario')}, ${formatBytes(totalBytes(runs))}.${stillRecording(runs) ? ` ${counted(runs.filter((r) => r.inProgress).length, 'run')} recording.` : ''}`
          : 'What the observer recorded for each deploy'
      }
      actions={
        status === 'ready' && (
          <>
            <Button label="Refresh" icon={RefreshIcon} busy={refreshing} onClick={reload} />
            {runs && runs.length > 0 && (
              <Button
                label="Clean up"
                icon={TrashIcon}
                onClick={() => {
                  setCleanUp(true);
                }}
              />
            )}
          </>
        )
      }
    />
  );

  if (status === 'failed') {
    return (
      <div className="hs-page">
        {header}
        <LoadFailed what="the observed runs" reason={failure} onRetry={reload} />
      </div>
    );
  }

  const all = runs ?? [];
  const shown = all.filter(
    (r) =>
      matchesSearch(r, nameOf(r.scenarioId), filters.search) &&
      (filters.scenario === '' || r.scenarioId === filters.scenario) &&
      matchesOutcome(r, filters.outcome) &&
      matchesStarted(r, filters.started, now),
  );
  const space = spaceByScenario(all);
  const scenarioOptions: SelectOption[] = [
    { value: '', label: 'All scenarios' },
    ...space.map((s) => ({ value: s.scenarioId, label: nameOf(s.scenarioId) })),
  ];
  const setF = (change: Partial<Filters>) => {
    setFilters(change);
  };
  const clear = () => {
    setFilters(NO_FILTERS);
  };
  const chip = (id: keyof Filters, kind: string, options: readonly SelectOption[]): ActiveFilter[] =>
    filters[id]
      ? [
          {
            id,
            kind,
            label: options.find((o) => o.value === filters[id])?.label ?? '',
            onRemove: () => {
              setF({ [id]: '' });
            },
          },
        ]
      : [];

  const columns: Column<ObservedRun>[] = [
    {
      id: 'started',
      header: 'Started',
      sortValue: (r) => r.started,
      cell: (r) => (
        <span className="sc-runs-named">
          <Link className="sc-runs-open" to={runPath(r)}>
            {startedText(r)}
          </Link>
          <span className="sc-runs-code sc-runs-sub">{r.runId}</span>
        </span>
      ),
    },
    {
      id: 'scenario',
      header: 'Scenario',
      priority: 'medium',
      sortValue: (r) => nameOf(r.scenarioId),
      cell: (r) => (
        <Link className="sc-runs-link" to={`/scenarios/${encodeURIComponent(r.scenarioId)}`}>
          {nameOf(r.scenarioId)}
        </Link>
      ),
    },
    { id: 'outcome', header: 'Outcome', cell: (r) => <OutcomeTags run={r} /> },
    {
      id: 'duration',
      header: 'Duration',
      priority: 'low',
      sortValue: (r) => durationMs(r, now),
      cell: (r) => durationText(r, now),
    },
    {
      id: 'source',
      header: 'Source',
      priority: 'low',
      cell: (r) =>
        r.source ? (
          <span className="sc-runs-named">
            <span className="sc-runs-code">
              {r.source.commit ? shortId(r.source.commit) : `tree ${shortId(r.source.tree)}`}
            </span>
            {r.source.commit ? (
              <Tag
                label={r.source.clean ? 'Clean' : 'Modified'}
                tone={r.source.clean ? 'muted' : 'warning'}
              />
            ) : (
              <Tag label="Not linked" tone="muted" />
            )}
          </span>
        ) : (
          <span className="sc-runs-sub">Not identified</span>
        ),
    },
    {
      id: 'size',
      header: 'Size',
      numeric: true,
      sortValue: (r) => r.sizeBytes,
      cell: (r) => <span className="sc-runs-nowrap">{formatBytes(r.sizeBytes)}</span>,
    },
  ];

  const rowActions = (r: ObservedRun): MenuEntry[] => [
    { kind: 'item', label: 'Open run', icon: ExternalIcon, href: runPath(r) },
    {
      kind: 'item',
      label: 'Download run',
      icon: DownloadIcon,
      description: r.inProgress ? 'What is written so far, as tar.gz' : 'Every file, as tar.gz',
      onSelect: () => {
        start(r);
      },
    },
    {
      kind: 'item',
      label: 'Copy run id',
      icon: CopyIcon,
      onSelect: () => {
        copyId(r);
      },
    },
    {
      kind: 'item',
      label: `Open ${nameOf(r.scenarioId)}`,
      icon: ScenariosIcon,
      href: `/scenarios/${encodeURIComponent(r.scenarioId)}`,
    },
    { kind: 'separator' },
    {
      kind: 'item',
      label: 'Delete run',
      icon: TrashIcon,
      danger: true,
      ...(r.inProgress ? { disabledReason: 'Still recording. Stop the scenario to delete it.' } : {}),
      onSelect: () => {
        setDeleting([r]);
      },
    },
  ];

  const segments: UsageSegment[] = space.map((s) => ({
    id: s.scenarioId,
    label: nameOf(s.scenarioId),
    value: s.bytes,
    detail: `${formatBytes(s.bytes)} in ${counted(s.runs, 'run')}`,
  }));

  const loading = status === 'loading';
  const empty = !loading && all.length === 0;

  return (
    <div className="hs-page">
      {header}
      {stale && (
        <StaleNotice
          what="the list"
          asOf={stale.asOf}
          reason={stale.reason}
          refreshing={refreshing}
          onRetry={reload}
        />
      )}
      <DownloadList downloads={downloads} onCancel={cancel} />
      {empty ? (
        <EmptyState
          icon={LogIcon}
          title="No runs recorded yet"
          actions={
            <Link className="hs-btn hs-btn--primary" to="/scenarios">
              Open scenarios
            </Link>
          }
        >
          A run is recorded when you deploy a scenario with Record run turned on, and for every deploy of a
          scenario with an actor node. Its packets, logs, signals and model calls then appear here.
        </EmptyState>
      ) : (
        <>
          <UsageBar
            label="Space by scenario"
            segments={segments}
            format={formatBytes}
            loading={loading}
            onSelect={(id) => {
              setF({ scenario: id });
            }}
          />
          <div className="sc-runs-panel">
            <FilterBar
              label="Filter runs"
              search={filters.search}
              onSearch={(search) => {
                setF({ search });
              }}
              searchLabel="Search"
              searchPlaceholder="Scenario, run id or commit"
              filters={
                <>
                  <Select
                    label="Scenario"
                    options={scenarioOptions}
                    value={filters.scenario}
                    onChange={(e) => {
                      setF({ scenario: e.target.value });
                    }}
                  />
                  <Select
                    label="Outcome"
                    options={OUTCOMES}
                    value={filters.outcome}
                    onChange={(e) => {
                      setF({ outcome: e.target.value as OutcomeFilter });
                    }}
                  />
                  <Select
                    label="Started"
                    options={STARTED}
                    value={filters.started}
                    onChange={(e) => {
                      setF({ started: e.target.value });
                    }}
                  />
                </>
              }
              active={[
                ...chip('scenario', 'Scenario', scenarioOptions),
                ...chip('outcome', 'Outcome', OUTCOMES),
                ...chip('started', 'Started', STARTED),
              ]}
              onClearAll={clear}
              shown={shown.length}
              total={all.length}
              noun="run"
              countVisible={false}
            />
            <Table
              caption="Observed runs"
              columns={columns}
              rows={shown}
              rowId={runKey}
              rowName={(r) => `run ${r.runId}`}
              defaultSort={{ column: 'started', direction: 'descending' }}
              countLabel={(n) =>
                n === all.length
                  ? `${counted(n, 'run')}, ${formatBytes(totalBytes(all))}`
                  : `Showing ${String(n)} of ${counted(all.length, 'run')}`
              }
              selected={selected}
              onSelectedChange={setSelected}
              bulkActions={(ids) => (
                <Button
                  label={`Delete ${String(ids.size)}`}
                  variant="danger"
                  size="sm"
                  icon={TrashIcon}
                  onClick={() => {
                    setDeleting(shown.filter((r) => ids.has(runKey(r))));
                  }}
                />
              )}
              rowActions={rowActions}
              rowBusy={(r) => (busy.has(runKey(r)) ? 'Deleting' : undefined)}
              state={loading ? 'loading' : 'ready'}
              empty={<NoMatches what="runs" hidden={all.length - shown.length} compact onClear={clear} />}
            />
          </div>
        </>
      )}
      {cleanUp && runs && (
        <CleanUpRunsDialog
          open
          onClose={() => {
            setCleanUp(false);
          }}
          runs={runs}
          scenarios={scenarios}
          nameOf={nameOf}
          onConfirm={remove}
        />
      )}
      {deleting && (
        <DeleteRunsDialog
          open
          onClose={() => {
            setDeleting(null);
          }}
          runs={deleting}
          nameOf={nameOf}
          onConfirm={remove}
        />
      )}
    </div>
  );
}
